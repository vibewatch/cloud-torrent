package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Server) handleTelegramCommand(ctx context.Context, rawText string) string {
	text := strings.TrimSpace(rawText)
	if text == "" {
		return ""
	}
	cmd, arg, _ := strings.Cut(text, " ")
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	if at := strings.IndexByte(cmd, '@'); at > 0 {
		cmd = cmd[:at]
	}
	arg = strings.TrimSpace(arg)

	switch cmd {
	case "/start", "/help":
		return "Cloud Torrent Bot commands:\n/status — active downloads & disk space\n/find <title> — search 1080p x265 movies\n/add <magnet|ed2k|url> — queue download\n/import — auto-import completed downloads"
	case "/status":
		if s.engine == nil {
			return "Engine is not running."
		}
		summaries := s.engine.GetTorrentSummaries()
		active, queued := 0, 0
		var rate float64
		for _, t := range summaries {
			if t == nil {
				continue
			}
			if t.Active {
				active++
				rate += float64(t.DownloadRate)
			} else if t.Queued {
				queued++
			}
		}
		_, freeB, _, _ := statFilesystem(s.engine.Config().DownloadDirectory)
		return fmt.Sprintf("Cloud Torrent %s\nActive: %d | Queued: %d | Total: %d\nSpeed: %.2f MiB/s\nDisk Free: %.1f GiB",
			s.version, active, queued, len(summaries), rate/1048576.0, float64(freeB)/float64(1<<30))
	case "/add":
		if arg == "" {
			return "Usage: /add <magnet:?...|ed2k://...|https://...>"
		}
		proto, err := s.addSmartURL(ctx, arg, false)
		if err != nil {
			return "Add failed: " + err.Error()
		}
		return fmt.Sprintf("Queued (%s) successfully.", proto)
	case "/find":
		if arg == "" {
			return "Usage: /find <Movie Title (Year)>"
		}
		films := parseFilmListText(arg)
		if len(films) == 0 {
			return "Include release year, e.g.: /find Anora (2024)"
		}
		f := films[0]
		rules := batchSearchRules{
			Quality: "1080p", Codec: "x265", MaxSizeGiB: 3.0, MinSizeMiB: 400,
			PreferYTS: true, ExcludeForeignDubs: true,
		}
		best := s.searchBestForFilm(ctx, f.Title, f.Year, rules, nil)
		if best == nil {
			return fmt.Sprintf("No 1080p x265 (<3 GiB) source found for %s (%d).", f.Title, f.Year)
		}
		return fmt.Sprintf("Best match for %s (%d):\n%s\n%.2f GiB · Seeds: %d · %s\nSend:\n/add %s",
			f.Title, f.Year, best.Name, float64(best.Size)/float64(1<<30), best.Seeders, best.Provider, best.Magnet)
	case "/import":
		n := s.runAutoPipelineForNewDownloads(ctx)
		return fmt.Sprintf("Triggered auto-import pipeline (%d item(s) queued for import).", n)
	default:
		return "Unknown command. Send /help for available commands."
	}
}

func (s *Server) sendTelegramBotReply(ctx context.Context, token, chatID, text string) {
	if token == "" || chatID == "" || text == "" {
		return
	}
	payload, _ := json.Marshal(map[string]any{"chat_id": chatID, "text": text})
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	client := s.remote
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

func (s *Server) runTelegramBotWorker(ctx context.Context) {
	var offset int64
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		cfg := s.getIntegrations()
		token := strings.TrimSpace(cfg.Notifications.TelegramBotToken)
		allowedChat := strings.TrimSpace(cfg.Notifications.TelegramChatID)
		if !cfg.Notifications.Enabled || token == "" || allowedChat == "" {
			select {
			case <-ctx.Done():
				return
			case <-time.After(15 * time.Second):
				continue
			}
		}
		pollCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
		endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/getUpdates?timeout=25&offset=%d", token, offset)
		req, err := http.NewRequestWithContext(pollCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			cancel()
			time.Sleep(5 * time.Second)
			continue
		}
		client := s.remote
		if client == nil {
			client = &http.Client{Timeout: 35 * time.Second}
		}
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
				continue
			}
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		cancel()

		var parsed struct {
			OK     bool `json:"ok"`
			Result []struct {
				UpdateID int64 `json:"update_id"`
				Message  *struct {
					Chat struct {
						ID int64 `json:"id"`
					} `json:"chat"`
					Text string `json:"text"`
				} `json:"message"`
			} `json:"result"`
		}
		if json.Unmarshal(data, &parsed) != nil || !parsed.OK {
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
				continue
			}
		}
		for _, upd := range parsed.Result {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			if upd.Message == nil || strings.TrimSpace(upd.Message.Text) == "" {
				continue
			}
			// Strictly enforce authorized chat ID only!
			if strconv.FormatInt(upd.Message.Chat.ID, 10) != allowedChat {
				continue
			}
			reply := s.handleTelegramCommand(ctx, upd.Message.Text)
			if reply != "" {
				s.sendTelegramBotReply(ctx, token, allowedChat, reply)
			}
		}
	}
}
