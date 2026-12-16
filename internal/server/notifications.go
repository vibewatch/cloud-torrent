package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jpillora/cloud-torrent/internal/netpolicy"
)

const (
	defaultLowDiskThresholdGB = 10
	lowDiskNotifyCooldown     = 6 * time.Hour
	notificationQueueSize     = 64
)

type notificationSettings struct {
	Enabled            bool   `json:"enabled,omitempty"`
	WebhookURL         string `json:"webhookUrl,omitempty"`
	WebhookSecret      string `json:"webhookSecret,omitempty"`
	TelegramBotToken   string `json:"telegramBotToken,omitempty"`
	TelegramChatID     string `json:"telegramChatId,omitempty"`
	BarkURL            string `json:"barkUrl,omitempty"`
	FeishuWebhookURL   string `json:"feishuWebhookUrl,omitempty"`
	WeComWebhookURL    string `json:"wecomWebhookUrl,omitempty"`
	OnDownloadDone     *bool  `json:"onDownloadDone,omitempty"`
	OnImportDone       *bool  `json:"onImportDone,omitempty"`
	OnWatchlistMatch   *bool  `json:"onWatchlistMatch,omitempty"`
	OnLowDisk          *bool  `json:"onLowDisk,omitempty"`
	LowDiskThresholdGB int    `json:"lowDiskThresholdGb,omitempty"`
}

type notificationPublicStatus struct {
	Enabled            bool                `json:"enabled"`
	WebhookURL         keyCredentialStatus `json:"webhookUrl"`
	WebhookSecret      keyCredentialStatus `json:"webhookSecret"`
	TelegramBotToken   keyCredentialStatus `json:"telegramBotToken"`
	TelegramChatID     string              `json:"telegramChatId,omitempty"`
	BarkURL            keyCredentialStatus `json:"barkUrl"`
	FeishuWebhookURL   keyCredentialStatus `json:"feishuWebhookUrl"`
	WeComWebhookURL    keyCredentialStatus `json:"wecomWebhookUrl"`
	OnDownloadDone     bool                `json:"onDownloadDone"`
	OnImportDone       bool                `json:"onImportDone"`
	OnWatchlistMatch   bool                `json:"onWatchlistMatch"`
	OnLowDisk          bool                `json:"onLowDisk"`
	LowDiskThresholdGB int                 `json:"lowDiskThresholdGb"`
}

type notificationSettingsUpdate struct {
	Enabled               *bool   `json:"enabled,omitempty"`
	WebhookURL            *string `json:"webhookUrl,omitempty"`
	ClearWebhookURL       bool    `json:"clearWebhookUrl,omitempty"`
	WebhookSecret         *string `json:"webhookSecret,omitempty"`
	ClearWebhookSecret    bool    `json:"clearWebhookSecret,omitempty"`
	TelegramBotToken      *string `json:"telegramBotToken,omitempty"`
	ClearTelegramBotToken bool    `json:"clearTelegramBotToken,omitempty"`
	TelegramChatID        *string `json:"telegramChatId,omitempty"`
	BarkURL               *string `json:"barkUrl,omitempty"`
	ClearBarkURL          bool    `json:"clearBarkUrl,omitempty"`
	FeishuWebhookURL      *string `json:"feishuWebhookUrl,omitempty"`
	ClearFeishuWebhookURL bool    `json:"clearFeishuWebhookUrl,omitempty"`
	WeComWebhookURL       *string `json:"wecomWebhookUrl,omitempty"`
	ClearWeComWebhookURL  bool    `json:"clearWeComWebhookUrl,omitempty"`
	OnDownloadDone        *bool   `json:"onDownloadDone,omitempty"`
	OnImportDone          *bool   `json:"onImportDone,omitempty"`
	OnWatchlistMatch      *bool   `json:"onWatchlistMatch,omitempty"`
	OnLowDisk             *bool   `json:"onLowDisk,omitempty"`
	LowDiskThresholdGB    *int    `json:"lowDiskThresholdGb,omitempty"`
}

type notificationEvent struct {
	Event     string `json:"event"` // download_complete | import_complete | watchlist_match | subscription_match | low_disk | test
	Title     string `json:"title"`
	Message   string `json:"message"`
	DedupKey  string `json:"-"`
	Timestamp string `json:"timestamp"`
}

type notificationChannelResult struct {
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}

func cloneNotificationSettings(in notificationSettings) notificationSettings {
	out := in
	out.OnDownloadDone = cloneBoolPtr(in.OnDownloadDone)
	out.OnImportDone = cloneBoolPtr(in.OnImportDone)
	out.OnWatchlistMatch = cloneBoolPtr(in.OnWatchlistMatch)
	out.OnLowDisk = cloneBoolPtr(in.OnLowDisk)
	return out
}

func notificationBoolDefaultTrue(p *bool) bool {
	if p == nil {
		return true
	}
	return *p
}

func buildNotificationPublicStatus(n notificationSettings) notificationPublicStatus {
	thresh := n.LowDiskThresholdGB
	if thresh <= 0 {
		thresh = defaultLowDiskThresholdGB
	}
	return notificationPublicStatus{
		Enabled:            n.Enabled,
		WebhookURL:         credentialStatus(n.WebhookURL, ""),
		WebhookSecret:      credentialStatus(n.WebhookSecret, ""),
		TelegramBotToken:   credentialStatus(n.TelegramBotToken, ""),
		TelegramChatID:     strings.TrimSpace(n.TelegramChatID),
		BarkURL:            credentialStatus(n.BarkURL, ""),
		FeishuWebhookURL:   credentialStatus(n.FeishuWebhookURL, ""),
		WeComWebhookURL:    credentialStatus(n.WeComWebhookURL, ""),
		OnDownloadDone:     notificationBoolDefaultTrue(n.OnDownloadDone),
		OnImportDone:       notificationBoolDefaultTrue(n.OnImportDone),
		OnWatchlistMatch:   notificationBoolDefaultTrue(n.OnWatchlistMatch),
		OnLowDisk:          notificationBoolDefaultTrue(n.OnLowDisk),
		LowDiskThresholdGB: thresh,
	}
}

func validateNotificationURL(raw, fieldName string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 512 {
		return "", fmt.Errorf("%s exceeds maximum URL length", fieldName)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", fmt.Errorf("%s must be a valid http:// or https:// URL", fieldName)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("%s must not embed credentials in URL", fieldName)
	}
	return parsed.String(), nil
}

func (s *Server) ensureNotificationQueue() chan notificationEvent {
	s.notifyOnce.Do(func() {
		s.notifyCh = make(chan notificationEvent, notificationQueueSize)
	})
	return s.notifyCh
}

func (s *Server) runNotificationWorker(ctx context.Context) {
	ch := s.ensureNotificationQueue()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-ch:
			cfg := s.getIntegrations().Notifications
			if !cfg.Enabled {
				continue
			}
			sendCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			results := s.deliverNotification(sendCtx, cfg, ev)
			cancel()
			for _, res := range results {
				if !res.OK {
					log.Printf("[notify] channel=%s event=%s failed: %s", res.Channel, ev.Event, res.Error)
				}
			}
		}
	}
}

func (s *Server) enqueueNotification(ev notificationEvent) {
	cfg := s.getIntegrations().Notifications
	if !cfg.Enabled {
		return
	}
	switch ev.Event {
	case "download_complete":
		if !notificationBoolDefaultTrue(cfg.OnDownloadDone) {
			return
		}
	case "import_complete":
		if !notificationBoolDefaultTrue(cfg.OnImportDone) {
			return
		}
	case "watchlist_match", "subscription_match":
		if !notificationBoolDefaultTrue(cfg.OnWatchlistMatch) {
			return
		}
	case "low_disk":
		if !notificationBoolDefaultTrue(cfg.OnLowDisk) {
			return
		}
	}
	if ev.DedupKey != "" {
		now := time.Now()
		s.notifyMu.Lock()
		if s.notifySent == nil {
			s.notifySent = make(map[string]time.Time)
		}
		if prev, ok := s.notifySent[ev.DedupKey]; ok {
			ttl := 24 * time.Hour
			if ev.Event == "low_disk" {
				ttl = lowDiskNotifyCooldown
			}
			if now.Sub(prev) < ttl {
				s.notifyMu.Unlock()
				return
			}
		}
		if len(s.notifySent) >= 512 {
			clear(s.notifySent)
		}
		s.notifySent[ev.DedupKey] = now
		s.notifyMu.Unlock()
	}
	if ev.Timestamp == "" {
		ev.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	ch := s.ensureNotificationQueue()
	select {
	case ch <- ev:
	default:
	}
}

func (s *Server) notifyDownloadComplete(hash, name string) {
	if strings.TrimSpace(name) == "" {
		return
	}
	s.enqueueNotification(notificationEvent{
		Event:    "download_complete",
		Title:    "Download completed",
		Message:  boundedSearchValue(name, 200),
		DedupKey: "dl:" + strings.TrimSpace(hash),
	})
}

func (s *Server) notifyImportComplete(itemID, title string) {
	if strings.TrimSpace(title) == "" {
		return
	}
	s.enqueueNotification(notificationEvent{
		Event:    "import_complete",
		Title:    "Imported to Media Library",
		Message:  boundedSearchValue(title, 200),
		DedupKey: "imp:" + strings.TrimSpace(itemID),
	})
}

func (s *Server) notifyWatchlistMatch(kind, title, releaseName string) {
	s.enqueueNotification(notificationEvent{
		Event:    kind,
		Title:    "Auto-grabbed release",
		Message:  boundedSearchValue(strings.TrimSpace(title)+" — "+strings.TrimSpace(releaseName), 240),
		DedupKey: "grab:" + strings.TrimSpace(releaseName),
	})
}

func (s *Server) checkLowDiskNotification(freeBytes int64, dir string) {
	if freeBytes <= 0 {
		return
	}
	cfg := s.getIntegrations().Notifications
	if !cfg.Enabled || !notificationBoolDefaultTrue(cfg.OnLowDisk) {
		return
	}
	threshGB := cfg.LowDiskThresholdGB
	if threshGB <= 0 {
		threshGB = defaultLowDiskThresholdGB
	}
	thresholdBytes := int64(threshGB) << 30
	if freeBytes < thresholdBytes {
		freeGB := float64(freeBytes) / float64(1<<30)
		s.enqueueNotification(notificationEvent{
			Event:    "low_disk",
			Title:    "Low disk space warning",
			Message:  fmt.Sprintf("Only %.2f GB free in %s (threshold: %d GB)", freeGB, dir, threshGB),
			DedupKey: "lowdisk:" + dir,
		})
	}
}

func (s *Server) deliverNotification(ctx context.Context, cfg notificationSettings, ev notificationEvent) []notificationChannelResult {
	if ev.Timestamp == "" {
		ev.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	var results []notificationChannelResult

	if strings.TrimSpace(cfg.WebhookURL) != "" {
		err := s.sendGenericWebhook(ctx, cfg.WebhookURL, cfg.WebhookSecret, ev)
		results = append(results, notificationChannelResult{Channel: "webhook", OK: err == nil, Error: errString(err)})
	}
	if strings.TrimSpace(cfg.TelegramBotToken) != "" && strings.TrimSpace(cfg.TelegramChatID) != "" {
		err := s.sendTelegramNotification(ctx, cfg.TelegramBotToken, cfg.TelegramChatID, ev)
		results = append(results, notificationChannelResult{Channel: "telegram", OK: err == nil, Error: errString(err)})
	}
	if strings.TrimSpace(cfg.BarkURL) != "" {
		err := s.sendBarkNotification(ctx, cfg.BarkURL, ev)
		results = append(results, notificationChannelResult{Channel: "bark", OK: err == nil, Error: errString(err)})
	}
	if strings.TrimSpace(cfg.FeishuWebhookURL) != "" {
		err := s.sendFeishuNotification(ctx, cfg.FeishuWebhookURL, ev)
		results = append(results, notificationChannelResult{Channel: "feishu", OK: err == nil, Error: errString(err)})
	}
	if strings.TrimSpace(cfg.WeComWebhookURL) != "" {
		err := s.sendWeComNotification(ctx, cfg.WeComWebhookURL, ev)
		results = append(results, notificationChannelResult{Channel: "wecom", OK: err == nil, Error: errString(err)})
	}
	return results
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func sanitizeNotificationTransportError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("request timed out")
	case errors.Is(err, context.Canceled):
		return errors.New("request canceled")
	case errors.Is(err, netpolicy.ErrDisallowedDestination):
		return errors.New("only public internet addresses are allowed")
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return errors.New("DNS lookup failed")
	}
	var uaErr x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var certErr x509.CertificateInvalidError
	var tlsRecErr tls.RecordHeaderError
	if errors.As(err, &uaErr) || errors.As(err, &hostErr) || errors.As(err, &certErr) || errors.As(err, &tlsRecErr) {
		return errors.New("TLS verification failed")
	}
	return errors.New("connection failed")
}

func (s *Server) postNotificationJSON(ctx context.Context, targetURL string, payload []byte, extraHeaders map[string]string) error {
	cleanURL, err := validateNotificationURL(targetURL, "notification URL")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cleanURL, bytes.NewReader(payload))
	if err != nil {
		return errors.New("invalid notification request")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "CloudTorrent-Notify/1.0")
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	base := s.httpClient()
	client := &http.Client{
		Transport: base.Transport,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return sanitizeNotificationTransportError(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *Server) sendGenericWebhook(ctx context.Context, targetURL, secret string, ev notificationEvent) error {
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	headers := map[string]string{"X-CloudTorrent-Event": ev.Event}
	if sec := strings.TrimSpace(secret); sec != "" {
		mac := hmac.New(sha256.New, []byte(sec))
		mac.Write(body)
		headers["X-CloudTorrent-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	return s.postNotificationJSON(ctx, targetURL, body, headers)
}

func (s *Server) sendTelegramNotification(ctx context.Context, token, chatID string, ev notificationEvent) error {
	token = strings.TrimSpace(token)
	chatID = strings.TrimSpace(chatID)
	if strings.ContainsAny(token, "/?#@ \t\r\n") {
		return errors.New("invalid Telegram bot token")
	}
	endpoint := "https://api.telegram.org/bot" + token + "/sendMessage"
	payload, _ := json.Marshal(map[string]any{
		"chat_id":                  chatID,
		"text":                     ev.Title + "\n" + ev.Message,
		"disable_web_page_preview": true,
	})
	return s.postNotificationJSON(ctx, endpoint, payload, nil)
}

func (s *Server) sendBarkNotification(ctx context.Context, barkURL string, ev notificationEvent) error {
	base := strings.TrimRight(strings.TrimSpace(barkURL), "/")
	payload, _ := json.Marshal(map[string]any{
		"title": ev.Title,
		"body":  ev.Message,
		"group": "CloudTorrent",
	})
	return s.postNotificationJSON(ctx, base, payload, nil)
}

func (s *Server) sendFeishuNotification(ctx context.Context, hookURL string, ev notificationEvent) error {
	payload, _ := json.Marshal(map[string]any{
		"msg_type": "text",
		"content": map[string]string{
			"text": "[CloudTorrent] " + ev.Title + "\n" + ev.Message,
		},
	})
	return s.postNotificationJSON(ctx, hookURL, payload, nil)
}

func (s *Server) sendWeComNotification(ctx context.Context, hookURL string, ev notificationEvent) error {
	payload, _ := json.Marshal(map[string]any{
		"msgtype": "text",
		"text": map[string]string{
			"content": "[CloudTorrent] " + ev.Title + "\n" + ev.Message,
		},
	})
	return s.postNotificationJSON(ctx, hookURL, payload, nil)
}

func (s *Server) serveNotificationsTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	if !s.enforceAdminProfile(w, r) {
		return
	}
	cfg := s.getIntegrations().Notifications
	ev := notificationEvent{
		Event:     "test",
		Title:     "Cloud Torrent test notification",
		Message:   "Your notification channel is configured and working.",
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	results := s.deliverNotification(ctx, cfg, ev)
	if len(results) == 0 {
		http.Error(w, "Configure and save at least one notification channel first", http.StatusBadRequest)
		return
	}
	allOK := true
	for _, res := range results {
		if !res.OK {
			allOK = false
		}
	}
	status := http.StatusOK
	if !allOK {
		status = http.StatusBadGateway
	}
	writeJSONResponse(w, status, map[string]any{
		"ok":      allOK,
		"results": results,
	})
}
