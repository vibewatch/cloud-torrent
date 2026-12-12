package server

import (
	"cmp"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

const (
	shooterSubAPIEndpoint = "https://www.shooter.cn/api/subapi.php"
	assrtAPIBase          = "https://api.assrt.net/v1/sub"
)

// computeShooterHash calculates the standard SVPlayer/Shooter 4×4KB MD5 video
// fingerprint (`offset 4096`, `size/3*2`, `size/3`, `size-8192`) separated by `;`.
func computeShooterHash(r io.ReadSeeker, size int64) (string, error) {
	if size < 8192 {
		return "", errors.New("file too small for shooter hash")
	}
	offsets := [4]int64{4096, size / 3 * 2, size / 3, size - 8192}
	buf := make([]byte, 4096)
	parts := make([]string, 0, 4)
	for _, off := range offsets {
		if _, err := r.Seek(off, io.SeekStart); err != nil {
			return "", err
		}
		n, err := io.ReadFull(r, buf)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return "", err
		}
		if n == 0 {
			return "", errors.New("empty shooter hash chunk")
		}
		sum := md5.Sum(buf[:n])
		parts = append(parts, hex.EncodeToString(sum[:]))
	}
	return strings.Join(parts, ";"), nil
}

func validShooterDownloadURL(raw string) (string, string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return "", ""
	}
	host := strings.ToLower(u.Hostname())
	allowed := host == "shooter.cn" || strings.HasSuffix(host, ".shooter.cn") ||
		host == "splayer.org" || strings.HasSuffix(host, ".splayer.org")
	if !allowed {
		return "", ""
	}
	return u.String(), host
}

// searchShooterSubtitles queries Shooter's SVPlayer file-hash API (zero API key).
func (s *Server) searchShooterSubtitles(ctx context.Context, shooterHash, fileName string) ([]onlineSubtitleResult, error) {
	if strings.TrimSpace(shooterHash) == "" {
		return nil, nil
	}
	bypassCooldown, _ := ctx.Value(bypassProviderCooldownKey{}).(bool)
	if !bypassCooldown && s.providerHostCoolingDown("www.shooter.cn") {
		return nil, errProviderCooldown
	}
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	form := url.Values{
		"filehash": {shooterHash},
		"pathinfo": {cmp.Or(path.Base(fileName), "video.mkv")},
		"format":   {"json"},
		"lang":     {"Chn"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, shooterSubAPIEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "SPlayer Build 1543")

	started := time.Now()
	resp, err := providerHTTPClient(s.httpClient(), "www.shooter.cn").Do(req)
	rtt := time.Since(started)
	if err != nil {
		if !errors.Is(err, errInvalidProviderRedirect) && shouldRecordProviderTransportFailure(ctx, rtt) {
			s.recordProviderHostFailure("www.shooter.cn")
		}
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp.StatusCode >= 500 {
			s.recordProviderHostFailure("www.shooter.cn")
		}
		return nil, errors.New("shooter subtitle lookup failed")
	}
	s.recordProviderHostSuccess("www.shooter.cn", rtt)

	// Shooter returns "\xff" or empty body when no subtitle matches.
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed[0] != '[' {
		return nil, nil
	}
	var payload []struct {
		Desc  string `json:"Desc"`
		Delay int    `json:"Delay"`
		Files []struct {
			Ext  string `json:"Ext"`
			Link string `json:"Link"`
		} `json:"Files"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return nil, nil
	}

	var results []onlineSubtitleResult
	baseStem := strings.TrimSuffix(path.Base(fileName), path.Ext(fileName))
	idx := 0
	for _, entry := range payload {
		for _, f := range entry.Files {
			ext := strings.ToLower(strings.TrimSpace(f.Ext))
			if ext != "srt" && ext != "ass" && ext != "ssa" && ext != "vtt" {
				continue
			}
			dlURL, host := validShooterDownloadURL(f.Link)
			if dlURL == "" {
				continue
			}
			idx++
			label := cmp.Or(strings.TrimSpace(entry.Desc), baseStem+" #"+strconv.Itoa(idx))
			token := s.registerSubtitleDownloadToken(dlURL, ext, host)
			results = append(results, onlineSubtitleResult{
				ID:          token,
				Name:        boundedSearchValue(label, 160),
				Language:    "简体中文",
				LangCode:    "zh-CN",
				Format:      ext,
				HashMatched: true,
				Provider:    "Shooter",
			})
			if len(results) >= 6 {
				return results, nil
			}
		}
	}
	return results, nil
}

func allowedASSRTDownloadURL(raw string) (*url.URL, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" || parsed.Host == "" {
		return nil, false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "assrt.net" || strings.HasSuffix(host, ".assrt.net") ||
		host == "assrt.org" || strings.HasSuffix(host, ".assrt.org") {
		return parsed, true
	}
	return nil, false
}

// searchASSRTSubtitles queries ASSRT (伪射手) when an optional API token is configured.
func (s *Server) searchASSRTSubtitles(ctx context.Context, queryText string) ([]onlineSubtitleResult, error) {
	token := s.assrtAPIToken()
	q := strings.TrimSpace(queryText)
	if token == "" || len([]rune(q)) < 2 {
		return nil, nil
	}
	bypassCooldown, _ := ctx.Value(bypassProviderCooldownKey{}).(bool)
	if !bypassCooldown && s.providerHostCoolingDown("api.assrt.net") {
		return nil, errProviderCooldown
	}
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	params := url.Values{
		"token":    {token},
		"q":        {q},
		"cnt":      {"8"},
		"no_muxer": {"1"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assrtAPIBase+"/search?"+params.Encode(), nil)
	if err != nil {
		return nil, errors.New("invalid assrt search request")
	}
	req.Header.Set("User-Agent", providerUserAgent)
	started := time.Now()
	resp, err := providerHTTPClient(s.httpClient(), "api.assrt.net").Do(req)
	rtt := time.Since(started)
	if err != nil {
		if !errors.Is(err, errInvalidProviderRedirect) && shouldRecordProviderTransportFailure(ctx, rtt) {
			s.recordProviderHostFailure("api.assrt.net")
		}
		return nil, errors.New("assrt search failed")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp.StatusCode >= 500 {
			s.recordProviderHostFailure("api.assrt.net")
		}
		return nil, errors.New("assrt search failed")
	}
	s.recordProviderHostSuccess("api.assrt.net", rtt)

	var parsed struct {
		Status int `json:"status"`
		Sub    struct {
			Subs []struct {
				ID          int64  `json:"id"`
				NativeName  string `json:"native_name"`
				VideoName   string `json:"videoname"`
				Subtype     string `json:"subtype"`
				VoteScore   int    `json:"vote_score"`
				Lang        struct {
					Desc string `json:"desc"`
				} `json:"lang"`
			} `json:"subs"`
		} `json:"sub"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil || parsed.Status != 0 {
		return nil, nil
	}

	var results []onlineSubtitleResult
	for _, item := range parsed.Sub.Subs {
		if item.ID <= 0 {
			continue
		}
		format := strings.ToLower(strings.TrimSpace(item.Subtype))
		switch {
		case strings.Contains(format, "ass"):
			format = "ass"
		case strings.Contains(format, "ssa"):
			format = "ssa"
		case strings.Contains(format, "vtt"):
			format = "vtt"
		default:
			format = "srt"
		}
		langDesc := strings.TrimSpace(item.Lang.Desc)
		langCode, langLabel := "zh-CN", "简体中文"
		switch {
		case strings.Contains(langDesc, "双语") || (strings.Contains(langDesc, "简") && strings.Contains(langDesc, "英")):
			langCode, langLabel = "zh", "简英双语"
		case strings.Contains(langDesc, "繁") && !strings.Contains(langDesc, "简"):
			langCode, langLabel = "zh-TW", "繁體中文"
		case strings.Contains(langDesc, "英") && !strings.Contains(langDesc, "简") && !strings.Contains(langDesc, "繁"):
			langCode, langLabel = "en", "English"
		}
		display := boundedSearchValue(cmp.Or(strings.TrimSpace(item.NativeName), strings.TrimSpace(item.VideoName), "ASSRT #"+strconv.FormatInt(item.ID, 10)), 160)
		dlToken := s.registerSubtitleDownloadToken("assrt:"+strconv.FormatInt(item.ID, 10), format, "api.assrt.net")
		results = append(results, onlineSubtitleResult{
			ID:       dlToken,
			Name:     display,
			Language: langLabel,
			LangCode: langCode,
			Format:   format,
			Rating:   float64(item.VoteScore),
			Provider: "ASSRT",
		})
	}
	return results, nil
}

func (s *Server) downloadASSRTSubtitle(ctx context.Context, subID string) ([]byte, string, error) {
	token := s.assrtAPIToken()
	if token == "" {
		return nil, "", errors.New("ASSRT API token not configured")
	}
	if _, err := strconv.ParseInt(strings.TrimSpace(subID), 10, 64); err != nil {
		return nil, "", errors.New("invalid ASSRT subtitle id")
	}
	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, "", err
	}
	defer release()

	params := url.Values{"token": {token}, "id": {strings.TrimSpace(subID)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assrtAPIBase+"/detail?"+params.Encode(), nil)
	if err != nil {
		return nil, "", errors.New("invalid assrt detail request")
	}
	req.Header.Set("User-Agent", providerUserAgent)
	resp, err := providerHTTPClient(s.httpClient(), "api.assrt.net").Do(req)
	if err != nil {
		return nil, "", errors.New("assrt detail fetch failed")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, "", errors.New("assrt detail fetch failed")
	}
	var detail struct {
		Status int `json:"status"`
		Sub    struct {
			Subs []struct {
				URL      string `json:"url"`
				FileList []struct {
					URL string `json:"url"`
					F   string `json:"f"`
				} `json:"filelist"`
			} `json:"subs"`
		} `json:"sub"`
	}
	if err := json.Unmarshal(data, &detail); err != nil || detail.Status != 0 || len(detail.Sub.Subs) == 0 {
		return nil, "", errors.New("assrt detail missing download url")
	}
	sub := detail.Sub.Subs[0]
	var chosenURL, chosenExt string
	bestScore := -1000
	for _, f := range sub.FileList {
		ext := supportedSidecarExt(f.F)
		if ext == "" || ext == "sup" || strings.TrimSpace(f.URL) == "" {
			continue
		}
		score := scoreSubtitleCandidateName(f.F, ext)
		if chosenURL == "" || score > bestScore {
			chosenURL = strings.TrimSpace(f.URL)
			chosenExt = ext
			bestScore = score
		}
	}
	if chosenURL == "" {
		chosenURL = strings.TrimSpace(sub.URL)
	}
	if chosenURL == "" {
		return nil, "", errors.New("assrt download url unavailable")
	}
	parsed, ok := allowedASSRTDownloadURL(chosenURL)
	if !ok {
		return nil, "", errors.New("disallowed assrt download host")
	}
	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, "", errors.New("invalid assrt download request")
	}
	dlReq.Header.Set("User-Agent", providerUserAgent)
	dlResp, err := providerHTTPClient(s.httpClient(), parsed.Hostname()).Do(dlReq)
	if err != nil {
		return nil, "", errors.New("assrt subtitle download failed")
	}
	defer dlResp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(dlResp.Body, maxSubtitleBytes+1))
	if err != nil || len(raw) > maxSubtitleBytes || dlResp.StatusCode != http.StatusOK {
		return nil, "", errors.New("assrt subtitle download failed")
	}
	return raw, chosenExt, nil
}
