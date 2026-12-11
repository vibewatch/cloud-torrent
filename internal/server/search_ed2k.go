package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jpillora/cloud-torrent/internal/ed2k"
	"github.com/jpillora/cloud-torrent/internal/netpolicy"
)

const ed2kMockSearchHost = "ed2k-index.local"

var ed2kEpisodeRe = regexp.MustCompile(`(?i)\b(?:S\d{1,2}E\d{1,3}|\d{1,2}x\d{2}|EP?\d{2,3})\b`)

func ed2kFileTypeCategories(fileType, fileName string) []int {
	var cats []int
	ft := strings.ToLower(strings.TrimSpace(fileType))
	ext := strings.ToLower(path.Ext(fileName))
	switch {
	case ft == "video" || isVideoExtForED2K(ext):
		cats = addSearchCategory(cats, 9000)
		if ed2kEpisodeRe.MatchString(fileName) {
			cats = addSearchCategory(cats, 5000)
		} else {
			cats = addSearchCategory(cats, 2000)
		}
	case ft == "audio" || isAudioExtForED2K(ext):
		cats = addSearchCategory(cats, 3000)
	case ft == "pro" || ext == ".iso" || ext == ".exe" || ext == ".dmg" || ext == ".deb" || ext == ".rpm" || ext == ".apk":
		cats = addSearchCategory(cats, 4000)
	case ft == "doc" || ext == ".pdf" || ext == ".epub" || ext == ".mobi" || ext == ".azw3":
		cats = addSearchCategory(cats, 7000)
	case ft == "image" || ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp":
		cats = addSearchCategory(cats, 10000)
	default:
		cats = addSearchCategory(cats, 8000)
	}
	return cats
}

func isVideoExtForED2K(ext string) bool {
	switch ext {
	case ".mkv", ".mp4", ".avi", ".mov", ".wmv", ".ts", ".m2ts", ".webm", ".flv", ".mpg", ".mpeg", ".rmvb":
		return true
	default:
		return false
	}
}

func isAudioExtForED2K(ext string) bool {
	switch ext {
	case ".mp3", ".flac", ".aac", ".m4a", ".ogg", ".opus", ".wav", ".ape", ".wma":
		return true
	default:
		return false
	}
}

func (s *Server) ed2kClientUserHash() [16]byte {
	if s.engine != nil {
		return s.engine.ED2KUserHash()
	}
	seed := "cloud-torrent-ed2k-search:" + s.ConfigPath
	sum := sha256.Sum256([]byte(seed))
	var id [16]byte
	copy(id[:], sum[:16])
	id[5] = 14
	id[14] = 111
	return id
}

func (s *Server) usesMockHTTPTransport() bool {
	if s.ed2kDialer != nil {
		return false
	}
	client := s.httpClient()
	if client == nil || client.Transport == nil {
		return false
	}
	_, isStd := client.Transport.(*http.Transport)
	return !isStd
}

func (s *Server) searchED2K(ctx context.Context, query string, page int) ([]searchResult, bool, error) {
	return s.cachedProviderSearch(ctx, "ed2k", query, page, 5*time.Minute, func(opCtx context.Context) ([]searchResult, bool, error) {
		all, err := s.fetchED2KSearchResults(opCtx, query)
		if err != nil {
			return nil, false, err
		}
		paged, more := paginateSearchResults(all, page)
		return paged, more, nil
	})
}

func (s *Server) fetchED2KSearchResults(ctx context.Context, query string) ([]searchResult, error) {
	if s.usesMockHTTPTransport() {
		return s.fetchMockED2KSearchResults(ctx, query)
	}

	release, err := s.acquireProviderRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	var rawServers []ed2k.ServerEntry
	var listenPort uint16 = 4662
	if s.engine != nil {
		rawServers = s.engine.ED2KServersForQuery(16)
		if p := s.engine.ED2KListenPort(); p > 0 && p <= 65535 {
			listenPort = uint16(p)
		}
	}
	if len(rawServers) == 0 {
		rawServers = ed2k.DefaultBootstrapServers
	}
	var servers []ed2k.ServerEntry
	for _, entry := range rawServers {
		// Skip servers that mandate RC4 protocol obfuscation on their TCP port.
		if entry.TCPFlags&0x1000 != 0 {
			continue
		}
		servers = append(servers, entry)
		if len(servers) >= 4 {
			break
		}
	}
	if len(servers) == 0 {
		servers = rawServers
		if len(servers) > 4 {
			servers = servers[:4]
		}
	}

	dial := s.ed2kDialer
	if dial == nil {
		dial = netpolicy.DialContext
	}
	userHash := s.ed2kClientUserHash()

	type srvOutcome struct {
		addr  string
		files []ed2k.SearchFile
		rtt   time.Duration
		err   error
	}
	ch := make(chan srvOutcome, len(servers))
	var wg sync.WaitGroup
	for _, srv := range servers {
		wg.Add(1)
		go func(entry ed2k.ServerEntry) {
			defer wg.Done()
			// Public lugdunum eD2K servers perform a ~6.5-8.5s TCP callback probe for NAT/LowID clients before OP_IDCHANGE.
			started := time.Now()
			sCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			files, err := ed2k.SearchServerTCPWithPort(sCtx, dial, entry.Addr, userHash, listenPort, query)
			ch <- srvOutcome{addr: entry.Addr, files: files, rtt: time.Since(started), err: err}
		}(srv)
	}
	wg.Wait()
	close(ch)

	type mergedEntry struct {
		file ed2k.SearchFile
	}
	byHash := make(map[[16]byte]mergedEntry)
	var order [][16]byte
	anySuccess := false
	var lastErr error

	for out := range ch {
		if out.err != nil {
			if s.engine != nil && ctx.Err() == nil {
				s.engine.RecordED2KServerOutcome(out.addr, false, 0, false)
			}
			lastErr = out.err
			continue
		}
		if s.engine != nil {
			s.engine.RecordED2KServerOutcome(out.addr, true, out.rtt, false)
		}
		anySuccess = true
		for _, f := range out.files {
			if f.Name == "" || f.Size <= 0 {
				continue
			}
			if cur, exists := byHash[f.Hash]; exists {
				if f.Sources > cur.file.Sources {
					cur.file.Sources = f.Sources
				}
				if f.CompleteSources > cur.file.CompleteSources {
					cur.file.CompleteSources = f.CompleteSources
				}
				if cur.file.FileType == "" && f.FileType != "" {
					cur.file.FileType = f.FileType
				}
				for _, ps := range f.PeerSources {
					if len(cur.file.PeerSources) < 8 && !slices.Contains(cur.file.PeerSources, ps) {
						cur.file.PeerSources = append(cur.file.PeerSources, ps)
					}
				}
				byHash[f.Hash] = cur
				continue
			}
			byHash[f.Hash] = mergedEntry{file: f}
			order = append(order, f.Hash)
		}
	}

	if !anySuccess {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("no eD2K servers available")
	}

	slices.SortStableFunc(order, func(a, b [16]byte) int {
		fa, fb := byHash[a].file, byHash[b].file
		if fa.Sources != fb.Sources {
			if fa.Sources > fb.Sources {
				return -1
			}
			return 1
		}
		if fa.Size > fb.Size {
			return -1
		}
		if fa.Size < fb.Size {
			return 1
		}
		return 0
	})

	results := make([]searchResult, 0, len(order))
	for _, h := range order {
		entry := byHash[h].file
		lnk := entry.Link()
		sources := max(entry.Sources, 0)
		complete := max(entry.CompleteSources, 0)
		if complete > sources && sources > 0 {
			complete = sources
		}
		incomplete := max(sources-complete, 0)
		results = append(results, searchResult{
			ed2kHash:        lnk.TransferID(),
			Name:            boundedSearchValue(lnk.Name, 500),
			ED2K:            lnk.String(),
			Provider:        "eD2K Network",
			Protocol:        "ed2k",
			Protocols:       []string{"ed2k"},
			Size:            entry.Size,
			Seeders:         &sources,
			Leechers:        &incomplete,
			Sources:         &sources,
			CompleteSources: &complete,
			Categories:      ed2kFileTypeCategories(entry.FileType, lnk.Name),
		})
	}
	return results, nil
}

func (s *Server) fetchMockED2KSearchResults(ctx context.Context, query string) ([]searchResult, error) {
	target := "https://" + ed2kMockSearchHost + "/search?q=" + url.QueryEscape(query)
	data, _, status, err := s.fetchProviderData(ctx, target, maxSearchResponseBytes, ed2kMockSearchHost)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, errors.New("eD2K search unavailable")
	}
	if len(data) == 0 {
		return nil, nil
	}
	var payload struct {
		Files []struct {
			ED2K            string `json:"ed2k"`
			FileType        string `json:"fileType"`
			Sources         int    `json:"sources"`
			CompleteSources int    `json:"completeSources"`
		} `json:"files"`
	}
	if json.Unmarshal(data, &payload) == nil && len(payload.Files) > 0 {
		results := make([]searchResult, 0, len(payload.Files))
		for _, item := range payload.Files {
			link, pErr := parseED2KFileLink(item.ED2K)
			if pErr != nil {
				continue
			}
			sources := max(item.Sources, 0)
			complete := max(item.CompleteSources, 0)
			leechers := max(sources-complete, 0)
			results = append(results, searchResult{
				ed2kHash:        link.TransferID(),
				Name:            boundedSearchValue(link.Name, 500),
				ED2K:            link.String(),
				Provider:        "eD2K Network",
				Protocol:        "ed2k",
				Protocols:       []string{"ed2k"},
				Size:            link.Size,
				Seeders:         &sources,
				Leechers:        &leechers,
				Sources:         &sources,
				CompleteSources: &complete,
				Categories:      ed2kFileTypeCategories(item.FileType, link.Name),
			})
		}
		return results, nil
	}
	rawLinks := ed2k.ExtractLinks(strings.NewReader(string(data)), 64)
	results := make([]searchResult, 0, len(rawLinks))
	for _, link := range rawLinks {
		if link.Kind != ed2k.KindFile {
			continue
		}
		sources := 1
		complete := 0
		leechers := 0
		results = append(results, searchResult{
			ed2kHash:        link.TransferID(),
			Name:            boundedSearchValue(link.Name, 500),
			ED2K:            link.String(),
			Provider:        "eD2K Network",
			Protocol:        "ed2k",
			Protocols:       []string{"ed2k"},
			Size:            link.Size,
			Seeders:         &sources,
			Leechers:        &leechers,
			Sources:         &sources,
			CompleteSources: &complete,
			Categories:      ed2kFileTypeCategories("", link.Name),
		})
	}
	return results, nil
}
