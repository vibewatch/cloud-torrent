package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type integrationsFile struct {
	Version                int                               `json:"version"`
	TMDBAPIKey             string                            `json:"tmdbApiKey,omitempty"`
	OMDbAPIKey             string                            `json:"omdbApiKey,omitempty"`
	OpenSubtitlesAPIKey    string                            `json:"openSubtitlesApiKey,omitempty"`
	OpenSubtitlesUserAgent string                            `json:"openSubtitlesUserAgent,omitempty"`
	ASSRTAPIToken          string                            `json:"assrtApiToken,omitempty"`
	OutboundProxy          string                            `json:"outboundProxy,omitempty"`
	PreferHardwareAccel    *bool                             `json:"preferHardwareAccel,omitempty"`
	PreferDirectStream     *bool                             `json:"preferDirectStream,omitempty"`
	AutoImportCatalog      bool                              `json:"autoImportCatalog,omitempty"`
	AutoImportAllMedia     bool                              `json:"autoImportAllMedia,omitempty"`
	AutoFetchChineseSubs   bool                              `json:"autoFetchChineseSubs,omitempty"`
	RateSchedule           rateScheduleSettings              `json:"rateSchedule,omitempty"`
	Notifications          notificationSettings              `json:"notifications,omitempty"`
	IndexerOverrides       map[string]builtinIndexerOverride `json:"indexerOverrides,omitempty"`
	CustomIndexers         []customIndexerDefinition         `json:"customIndexers,omitempty"`
}

type keyCredentialStatus struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source"` // "saved" | "env" | "none"
	Preview    string `json:"preview,omitempty"`
}

type integrationsResponse struct {
	TMDB                   keyCredentialStatus      `json:"tmdb"`
	OMDb                   keyCredentialStatus      `json:"omdb"`
	OpenSubtitles          keyCredentialStatus      `json:"openSubtitles"`
	OpenSubtitlesUserAgent string                   `json:"openSubtitlesUserAgent"`
	ASSRT                  keyCredentialStatus      `json:"assrt"`
	OutboundProxy          outboundProxyStatus      `json:"outboundProxy"`
	PreferHardwareAccel    bool                     `json:"preferHardwareAccel"`
	PreferDirectStream     bool                     `json:"preferDirectStream"`
	AutoImportCatalog      bool                     `json:"autoImportCatalog"`
	AutoImportAllMedia     bool                     `json:"autoImportAllMedia"`
	AutoFetchChineseSubs   bool                     `json:"autoFetchChineseSubs"`
	RateSchedule           rateScheduleSettings     `json:"rateSchedule"`
	RateLimitRuntime       rateLimitRuntimeState    `json:"rateLimitRuntime"`
	Notifications          notificationPublicStatus `json:"notifications"`
	HardwareEncoder        string                   `json:"hardwareEncoder,omitempty"`
	BuiltinIndexers        []builtinIndexerStatus   `json:"builtinIndexers"`
	CustomIndexers         []customIndexerPublic    `json:"customIndexers"`
}

type integrationsUpdateRequest struct {
	TMDBAPIKey             *string                           `json:"tmdbApiKey,omitempty"`
	ClearTMDBAPIKey        bool                              `json:"clearTmdbApiKey,omitempty"`
	OMDbAPIKey             *string                           `json:"omdbApiKey,omitempty"`
	ClearOMDbAPIKey        bool                              `json:"clearOmdbApiKey,omitempty"`
	OpenSubtitlesAPIKey    *string                           `json:"openSubtitlesApiKey,omitempty"`
	ClearOpenSubtitlesKey  bool                              `json:"clearOpenSubtitlesApiKey,omitempty"`
	OpenSubtitlesUserAgent *string                           `json:"openSubtitlesUserAgent,omitempty"`
	ASSRTAPIToken          *string                           `json:"assrtApiToken,omitempty"`
	ClearASSRTAPIToken     bool                              `json:"clearAssrtApiToken,omitempty"`
	OutboundProxy          *string                           `json:"outboundProxy,omitempty"`
	ClearOutboundProxy     bool                              `json:"clearOutboundProxy,omitempty"`
	PreferHardwareAccel    *bool                             `json:"preferHardwareAccel,omitempty"`
	PreferDirectStream     *bool                             `json:"preferDirectStream,omitempty"`
	AutoImportCatalog      *bool                             `json:"autoImportCatalog,omitempty"`
	AutoImportAllMedia     *bool                             `json:"autoImportAllMedia,omitempty"`
	AutoFetchChineseSubs   *bool                             `json:"autoFetchChineseSubs,omitempty"`
	RateSchedule           *rateScheduleSettings             `json:"rateSchedule,omitempty"`
	Notifications          *notificationSettingsUpdate       `json:"notifications,omitempty"`
	IndexerOverrides       map[string]builtinIndexerOverride `json:"indexerOverrides,omitempty"`
	UpsertCustomIndexer    *customIndexerUpsert              `json:"upsertCustomIndexer,omitempty"`
	DeleteCustomIndexerID  string                            `json:"deleteCustomIndexerId,omitempty"`
}

func stateDirectory(configPath string) string {
	if strings.TrimSpace(configPath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(configPath), "state")
}

func writeJSONResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (s *Server) integrationsFilePath() string {
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "integrations.json")
}

func (s *Server) ensureIntegrationsLoadedLocked() {
	if s.integrationsLoaded {
		return
	}
	s.integrationsLoaded = true
	filePath := s.integrationsFilePath()
	if filePath == "" {
		return
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return
	}
	var parsed integrationsFile
	if json.Unmarshal(data, &parsed) == nil {
		s.integrations = parsed
	}
}

func cloneBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneIntegrations(in integrationsFile) integrationsFile {
	out := in
	out.PreferHardwareAccel = cloneBoolPtr(in.PreferHardwareAccel)
	out.PreferDirectStream = cloneBoolPtr(in.PreferDirectStream)
	out.RateSchedule.DaysOfWeek = slices.Clone(in.RateSchedule.DaysOfWeek)
	out.Notifications = cloneNotificationSettings(in.Notifications)
	if in.IndexerOverrides != nil {
		out.IndexerOverrides = make(map[string]builtinIndexerOverride, len(in.IndexerOverrides))
		for k, v := range in.IndexerOverrides {
			v.Enabled = cloneBoolPtr(v.Enabled)
			out.IndexerOverrides[k] = v
		}
	}
	if in.CustomIndexers != nil {
		out.CustomIndexers = make([]customIndexerDefinition, len(in.CustomIndexers))
		for i, c := range in.CustomIndexers {
			c.Categories = slices.Clone(c.Categories)
			out.CustomIndexers[i] = c
		}
	}
	return out
}

func (s *Server) getIntegrations() integrationsFile {
	s.integrationsMu.Lock()
	defer s.integrationsMu.Unlock()
	s.ensureIntegrationsLoadedLocked()
	return cloneIntegrations(s.integrations)
}

func (s *Server) saveIntegrationsLocked() error {
	filePath := s.integrationsFilePath()
	if filePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(filePath), 0700); err != nil {
		return err
	}
	s.integrations.Version = 1
	data, err := json.MarshalIndent(s.integrations, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(filePath), ".integrations-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmpName, filePath)
}

func maskSecretPreview(secret string) string {
	trimmed := strings.TrimSpace(secret)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) <= 4 {
		return "••••"
	}
	return "••••" + string(runes[len(runes)-4:])
}

func credentialStatus(saved, env string) keyCredentialStatus {
	if s := strings.TrimSpace(saved); s != "" {
		return keyCredentialStatus{Configured: true, Source: "saved", Preview: maskSecretPreview(s)}
	}
	if e := strings.TrimSpace(env); e != "" {
		return keyCredentialStatus{Configured: true, Source: "env", Preview: maskSecretPreview(e)}
	}
	return keyCredentialStatus{Configured: false, Source: "none"}
}

func (s *Server) tmdbAPIKey() string {
	cfg := s.getIntegrations()
	if key := strings.TrimSpace(cfg.TMDBAPIKey); key != "" {
		return key
	}
	return strings.TrimSpace(os.Getenv("TMDB_API_KEY"))
}

func (s *Server) omdbAPIKey() string {
	cfg := s.getIntegrations()
	if key := strings.TrimSpace(cfg.OMDbAPIKey); key != "" {
		return key
	}
	return strings.TrimSpace(os.Getenv("OMDB_API_KEY"))
}

func (s *Server) openSubtitlesAPIKey() string {
	cfg := s.getIntegrations()
	if key := strings.TrimSpace(cfg.OpenSubtitlesAPIKey); key != "" {
		return key
	}
	return strings.TrimSpace(os.Getenv("OPENSUBTITLES_API_KEY"))
}

func (s *Server) effectiveOpenSubtitlesUA() string {
	cfg := s.getIntegrations()
	if ua := strings.TrimSpace(cfg.OpenSubtitlesUserAgent); ua != "" {
		return ua
	}
	if ua := strings.TrimSpace(os.Getenv("OPENSUBTITLES_USER_AGENT")); ua != "" {
		return ua
	}
	return defaultOpenSubtitlesUA
}

func (s *Server) preferHardwareAccel() bool {
	cfg := s.getIntegrations()
	if cfg.PreferHardwareAccel != nil {
		return *cfg.PreferHardwareAccel
	}
	return true
}

func (s *Server) preferDirectStream() bool {
	cfg := s.getIntegrations()
	if cfg.PreferDirectStream != nil {
		return *cfg.PreferDirectStream
	}
	return true
}

func (s *Server) assrtAPIToken() string {
	cfg := s.getIntegrations()
	if key := strings.TrimSpace(cfg.ASSRTAPIToken); key != "" {
		return key
	}
	return strings.TrimSpace(os.Getenv("ASSRT_API_TOKEN"))
}

func (s *Server) autoImportCatalogEnabled() bool {
	return s.getIntegrations().AutoImportCatalog
}

func (s *Server) autoImportAllMediaEnabled() bool {
	return s.getIntegrations().AutoImportAllMedia
}

func (s *Server) autoFetchChineseSubsEnabled() bool {
	return s.getIntegrations().AutoFetchChineseSubs
}

func (s *Server) buildIntegrationsResponse() integrationsResponse {
	cfg := s.getIntegrations()
	hwEncoder := ""
	if s.media != nil {
		hwEncoder = s.media.detectedHardwareEncoder()
	}
	preferHW := true
	if cfg.PreferHardwareAccel != nil {
		preferHW = *cfg.PreferHardwareAccel
	}
	preferDirect := true
	if cfg.PreferDirectStream != nil {
		preferDirect = *cfg.PreferDirectStream
	}
	sched := cfg.RateSchedule
	if sched.StartTime == "" {
		sched.StartTime = "00:00"
	}
	if sched.EndTime == "" {
		sched.EndTime = "07:00"
	}
	return integrationsResponse{
		TMDB:                   credentialStatus(cfg.TMDBAPIKey, os.Getenv("TMDB_API_KEY")),
		OMDb:                   credentialStatus(cfg.OMDbAPIKey, os.Getenv("OMDB_API_KEY")),
		OpenSubtitles:          credentialStatus(cfg.OpenSubtitlesAPIKey, os.Getenv("OPENSUBTITLES_API_KEY")),
		OpenSubtitlesUserAgent: cmp.Or(strings.TrimSpace(cfg.OpenSubtitlesUserAgent), strings.TrimSpace(os.Getenv("OPENSUBTITLES_USER_AGENT")), defaultOpenSubtitlesUA),
		ASSRT:                  credentialStatus(cfg.ASSRTAPIToken, os.Getenv("ASSRT_API_TOKEN")),
		OutboundProxy:          outboundProxyStatusFrom(cfg.OutboundProxy, os.Getenv("OUTBOUND_PROXY")),
		PreferHardwareAccel:    preferHW,
		PreferDirectStream:     preferDirect,
		AutoImportCatalog:      cfg.AutoImportCatalog,
		AutoImportAllMedia:     cfg.AutoImportAllMedia,
		AutoFetchChineseSubs:   cfg.AutoFetchChineseSubs,
		RateSchedule:           sched,
		RateLimitRuntime:       s.activeRateLimitState(),
		Notifications:          buildNotificationPublicStatus(cfg.Notifications),
		HardwareEncoder:        hwEncoder,
		BuiltinIndexers:        s.buildBuiltinIndexerStatuses(),
		CustomIndexers:         s.buildCustomIndexersPublic(cfg.CustomIndexers),
	}
}

func (s *Server) serveIntegrations(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSONResponse(w, http.StatusOK, s.buildIntegrationsResponse())
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		defer r.Body.Close()
		var req integrationsUpdateRequest
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			http.Error(w, "Invalid integrations settings payload", http.StatusBadRequest)
			return
		}

		// Pre-validate built-in indexer overrides and custom indexer payloads before mutating state.
		knownBuiltin := make(map[string]struct{}, 32)
		for _, p := range s.builtinSearchProviders() {
			knownBuiltin[p.id] = struct{}{}
		}
		cleanedOverrides := make(map[string]builtinIndexerOverride, len(req.IndexerOverrides))
		for id, ov := range req.IndexerOverrides {
			if _, ok := knownBuiltin[id]; !ok {
				http.Error(w, "Unknown built-in indexer: "+id, http.StatusBadRequest)
				return
			}
			host, err := validateMirrorHostname(ov.MirrorHost)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			boost := ov.WeightBoost
			if boost != 0 {
				boost = clampFloat(boost, 0.25, 3.0)
			}
			cleanedOverrides[id] = builtinIndexerOverride{
				Enabled:     ov.Enabled,
				MirrorHost:  host,
				WeightBoost: boost,
			}
		}

		var validatedCustomURL string
		var validatedCustomKind string
		if req.UpsertCustomIndexer != nil {
			up := req.UpsertCustomIndexer
			if strings.TrimSpace(up.Name) == "" {
				http.Error(w, "Custom indexer name is required", http.StatusBadRequest)
				return
			}
			validatedCustomKind = strings.ToLower(strings.TrimSpace(up.Kind))
			var err error
			validatedCustomURL, err = validateCustomIndexerURL(up.URL, validatedCustomKind)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}

		var validatedOutboundProxy string
		outboundProxyChanged := false
		if req.ClearOutboundProxy {
			outboundProxyChanged = true
		} else if req.OutboundProxy != nil {
			cleaned, err := validateOutboundProxyURL(*req.OutboundProxy)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			validatedOutboundProxy = cleaned
			outboundProxyChanged = true
		}

		var validatedRateSchedule *rateScheduleSettings
		if req.RateSchedule != nil {
			sched, err := validateRateSchedule(*req.RateSchedule)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			validatedRateSchedule = &sched
		}
		var validatedWebhookURL, validatedBarkURL, validatedFeishuURL, validatedWeComURL string
		if req.Notifications != nil {
			n := req.Notifications
			var err error
			if n.WebhookURL != nil && strings.TrimSpace(*n.WebhookURL) != "" {
				if validatedWebhookURL, err = validateNotificationURL(*n.WebhookURL, "webhookUrl"); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
			}
			if n.BarkURL != nil && strings.TrimSpace(*n.BarkURL) != "" {
				if validatedBarkURL, err = validateNotificationURL(*n.BarkURL, "barkUrl"); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
			}
			if n.FeishuWebhookURL != nil && strings.TrimSpace(*n.FeishuWebhookURL) != "" {
				if validatedFeishuURL, err = validateNotificationURL(*n.FeishuWebhookURL, "feishuWebhookUrl"); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
			}
			if n.WeComWebhookURL != nil && strings.TrimSpace(*n.WeComWebhookURL) != "" {
				if validatedWeComURL, err = validateNotificationURL(*n.WeComWebhookURL, "wecomWebhookUrl"); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
			}
			if n.LowDiskThresholdGB != nil && (*n.LowDiskThresholdGB < 1 || *n.LowDiskThresholdGB > 100000) {
				http.Error(w, "lowDiskThresholdGb must be between 1 and 100000", http.StatusBadRequest)
				return
			}
		}

		s.integrationsMu.Lock()
		s.ensureIntegrationsLoadedLocked()
		prev := cloneIntegrations(s.integrations)

		if req.ClearTMDBAPIKey {
			s.integrations.TMDBAPIKey = ""
		} else if req.TMDBAPIKey != nil && strings.TrimSpace(*req.TMDBAPIKey) != "" {
			s.integrations.TMDBAPIKey = boundedSearchValue(strings.TrimSpace(*req.TMDBAPIKey), 256)
		}
		if req.ClearOMDbAPIKey {
			s.integrations.OMDbAPIKey = ""
		} else if req.OMDbAPIKey != nil && strings.TrimSpace(*req.OMDbAPIKey) != "" {
			s.integrations.OMDbAPIKey = boundedSearchValue(strings.TrimSpace(*req.OMDbAPIKey), 256)
		}
		if req.ClearOpenSubtitlesKey {
			s.integrations.OpenSubtitlesAPIKey = ""
		} else if req.OpenSubtitlesAPIKey != nil && strings.TrimSpace(*req.OpenSubtitlesAPIKey) != "" {
			s.integrations.OpenSubtitlesAPIKey = boundedSearchValue(strings.TrimSpace(*req.OpenSubtitlesAPIKey), 256)
		}
		if req.OpenSubtitlesUserAgent != nil {
			ua := boundedSearchValue(strings.TrimSpace(*req.OpenSubtitlesUserAgent), 120)
			if ua == defaultOpenSubtitlesUA {
				ua = ""
			}
			s.integrations.OpenSubtitlesUserAgent = ua
		}
		if req.ClearASSRTAPIToken {
			s.integrations.ASSRTAPIToken = ""
		} else if req.ASSRTAPIToken != nil && strings.TrimSpace(*req.ASSRTAPIToken) != "" {
			s.integrations.ASSRTAPIToken = boundedSearchValue(strings.TrimSpace(*req.ASSRTAPIToken), 256)
		}
		if req.ClearOutboundProxy {
			s.integrations.OutboundProxy = ""
		} else if req.OutboundProxy != nil {
			s.integrations.OutboundProxy = validatedOutboundProxy
		}
		if req.PreferHardwareAccel != nil {
			val := *req.PreferHardwareAccel
			s.integrations.PreferHardwareAccel = &val
		}
		if req.PreferDirectStream != nil {
			val := *req.PreferDirectStream
			s.integrations.PreferDirectStream = &val
		}
		if req.AutoImportCatalog != nil {
			s.integrations.AutoImportCatalog = *req.AutoImportCatalog
		}
		if req.AutoImportAllMedia != nil {
			s.integrations.AutoImportAllMedia = *req.AutoImportAllMedia
		}
		if req.AutoFetchChineseSubs != nil {
			s.integrations.AutoFetchChineseSubs = *req.AutoFetchChineseSubs
		}
		if validatedRateSchedule != nil {
			s.integrations.RateSchedule = *validatedRateSchedule
		}
		if req.Notifications != nil {
			u := req.Notifications
			dst := &s.integrations.Notifications
			if u.Enabled != nil {
				dst.Enabled = *u.Enabled
			}
			if u.ClearWebhookURL {
				dst.WebhookURL = ""
			} else if validatedWebhookURL != "" {
				dst.WebhookURL = validatedWebhookURL
			}
			if u.ClearWebhookSecret {
				dst.WebhookSecret = ""
			} else if u.WebhookSecret != nil && strings.TrimSpace(*u.WebhookSecret) != "" {
				dst.WebhookSecret = boundedSearchValue(strings.TrimSpace(*u.WebhookSecret), 256)
			}
			if u.ClearTelegramBotToken {
				dst.TelegramBotToken = ""
			} else if u.TelegramBotToken != nil && strings.TrimSpace(*u.TelegramBotToken) != "" {
				dst.TelegramBotToken = boundedSearchValue(strings.TrimSpace(*u.TelegramBotToken), 256)
			}
			if u.TelegramChatID != nil {
				dst.TelegramChatID = boundedSearchValue(strings.TrimSpace(*u.TelegramChatID), 128)
			}
			if u.ClearBarkURL {
				dst.BarkURL = ""
			} else if validatedBarkURL != "" {
				dst.BarkURL = validatedBarkURL
			}
			if u.ClearFeishuWebhookURL {
				dst.FeishuWebhookURL = ""
			} else if validatedFeishuURL != "" {
				dst.FeishuWebhookURL = validatedFeishuURL
			}
			if u.ClearWeComWebhookURL {
				dst.WeComWebhookURL = ""
			} else if validatedWeComURL != "" {
				dst.WeComWebhookURL = validatedWeComURL
			}
			if u.OnDownloadDone != nil {
				v := *u.OnDownloadDone
				dst.OnDownloadDone = &v
			}
			if u.OnImportDone != nil {
				v := *u.OnImportDone
				dst.OnImportDone = &v
			}
			if u.OnWatchlistMatch != nil {
				v := *u.OnWatchlistMatch
				dst.OnWatchlistMatch = &v
			}
			if u.OnLowDisk != nil {
				v := *u.OnLowDisk
				dst.OnLowDisk = &v
			}
			if u.LowDiskThresholdGB != nil {
				dst.LowDiskThresholdGB = *u.LowDiskThresholdGB
			}
		}
		var invalidatedProviders []string
		if req.IndexerOverrides != nil {
			if s.integrations.IndexerOverrides == nil {
				s.integrations.IndexerOverrides = make(map[string]builtinIndexerOverride)
			}
			for id, ov := range cleanedOverrides {
				invalidatedProviders = append(invalidatedProviders, id)
				isDefault := (ov.Enabled == nil || *ov.Enabled) && ov.MirrorHost == "" && (ov.WeightBoost == 0 || ov.WeightBoost == 1.0)
				if isDefault {
					delete(s.integrations.IndexerOverrides, id)
				} else {
					s.integrations.IndexerOverrides[id] = ov
				}
			}
		}
		if delID := strings.TrimSpace(req.DeleteCustomIndexerID); delID != "" {
			filtered := make([]customIndexerDefinition, 0, len(s.integrations.CustomIndexers))
			for _, existing := range s.integrations.CustomIndexers {
				if existing.ID != delID {
					filtered = append(filtered, existing)
				} else {
					invalidatedProviders = append(invalidatedProviders, existing.providerID(), existing.ID)
				}
			}
			s.integrations.CustomIndexers = filtered
		}
		if req.UpsertCustomIndexer != nil {
			up := req.UpsertCustomIndexer
			targetID := strings.TrimSpace(up.ID)
			foundIdx := -1
			for i, existing := range s.integrations.CustomIndexers {
				if existing.ID == targetID && targetID != "" {
					foundIdx = i
					break
				}
			}
			if foundIdx < 0 && len(s.integrations.CustomIndexers) >= maxCustomIndexers {
				s.integrations = prev
				s.integrationsMu.Unlock()
				http.Error(w, "Maximum number of custom indexers reached", http.StatusBadRequest)
				return
			}
			var entry customIndexerDefinition
			originChanged := false
			if foundIdx >= 0 {
				entry = s.integrations.CustomIndexers[foundIdx]
				originChanged = !sameCustomIndexerOrigin(entry.URL, validatedCustomURL)
			} else {
				entry.ID = newCustomIndexerID()
			}
			if originChanged {
				// Never carry stored credentials across a scheme/host/port change.
				entry.APIKey = ""
				entry.Cookie = ""
			}
			entry.Name = boundedSearchValue(strings.TrimSpace(up.Name), 80)
			entry.Kind = validatedCustomKind
			entry.URL = validatedCustomURL
			entry.Categories = sanitizeCustomCategories(up.Categories)
			entry.Enabled = up.Enabled
			if up.ClearAPIKey {
				entry.APIKey = ""
			} else if up.APIKey != nil && strings.TrimSpace(*up.APIKey) != "" {
				entry.APIKey = boundedSearchValue(strings.TrimSpace(*up.APIKey), 256)
			}
			if up.ClearCookie {
				entry.Cookie = ""
			} else if up.Cookie != nil && strings.TrimSpace(*up.Cookie) != "" {
				entry.Cookie = boundedSearchValue(strings.TrimSpace(*up.Cookie), 2048)
			}
			if foundIdx >= 0 {
				s.integrations.CustomIndexers[foundIdx] = entry
			} else {
				s.integrations.CustomIndexers = append(s.integrations.CustomIndexers, entry)
			}
			invalidatedProviders = append(invalidatedProviders, entry.providerID(), entry.ID)
		}

		if err := s.saveIntegrationsLocked(); err != nil {
			s.integrations = prev
			s.integrationsMu.Unlock()
			http.Error(w, "Unable to save integration settings", http.StatusInternalServerError)
			return
		}
		s.integrationsMu.Unlock()

		if len(invalidatedProviders) > 0 {
			s.invalidateProviderSearchCache(invalidatedProviders...)
		}

		if validatedRateSchedule != nil {
			s.applyEffectiveRateLimits()
		}
		if outboundProxyChanged {
			s.applyOutboundProxy()
		}

		if ((req.AutoImportCatalog != nil && *req.AutoImportCatalog) || (req.AutoImportAllMedia != nil && *req.AutoImportAllMedia)) && s.mediaLibrary != nil {
			select {
			case s.mediaLibrary.reconcileWake <- struct{}{}:
			default:
			}
		}
		writeJSONResponse(w, http.StatusOK, s.buildIntegrationsResponse())
	default:
		methodError(w, "GET, POST")
	}
}

func (s *Server) serveIntegrationsTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodError(w, "POST")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	defer r.Body.Close()
	var req struct {
		Provider  string `json:"provider"`
		ID        string `json:"id,omitempty"`
		Name      string `json:"name,omitempty"`
		Kind      string `json:"kind,omitempty"`
		APIKey    string `json:"apiKey,omitempty"`
		Cookie    string `json:"cookie,omitempty"`
		URL       string `json:"url,omitempty"`
		UserAgent string `json:"userAgent,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid test request", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(withBypassProviderCooldown(r.Context()), 15*time.Second)
	defer cancel()

	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	switch provider {
	case "tmdb":
		key := cmp.Or(strings.TrimSpace(req.APIKey), s.tmdbAPIKey())
		if key == "" {
			http.Error(w, "Enter a TMDB API key first", http.StatusBadRequest)
			return
		}
		var cfgResp struct {
			Images struct {
				SecureBaseURL string `json:"secure_base_url"`
			} `json:"images"`
		}
		if err := s.fetchTMDBMetadataJSON(ctx, "configuration", key, url.Values{}, &cfgResp); err != nil || cfgResp.Images.SecureBaseURL == "" {
			http.Error(w, "TMDB API key check failed", http.StatusBadGateway)
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "provider": "tmdb", "detail": "TMDB API v3 connected"})
	case "omdb":
		key := cmp.Or(strings.TrimSpace(req.APIKey), s.omdbAPIKey())
		if key == "" {
			http.Error(w, "Enter an OMDb API key first", http.StatusBadRequest)
			return
		}
		q := url.Values{"apikey": {key}, "i": {"tt0133093"}}
		data, err := s.fetchProviderBytes(ctx, "https://www.omdbapi.com/?"+q.Encode(), 64<<10, "www.omdbapi.com")
		if err != nil {
			http.Error(w, "OMDb connection failed", http.StatusBadGateway)
			return
		}
		var omdbResp struct {
			Response string `json:"Response"`
			Title    string `json:"Title"`
			Error    string `json:"Error"`
		}
		if json.Unmarshal(data, &omdbResp) != nil || !strings.EqualFold(omdbResp.Response, "True") {
			msg := cmp.Or(strings.TrimSpace(omdbResp.Error), "OMDb rejected API key")
			http.Error(w, msg, http.StatusBadGateway)
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "provider": "omdb", "detail": "OMDb verified (" + omdbResp.Title + ")"})
	case "opensubtitles":
		key := cmp.Or(strings.TrimSpace(req.APIKey), s.openSubtitlesAPIKey())
		if key == "" {
			http.Error(w, "Enter an OpenSubtitles API key first", http.StatusBadRequest)
			return
		}
		ua := cmp.Or(strings.TrimSpace(req.UserAgent), s.effectiveOpenSubtitlesUA())
		reqHTTP, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.opensubtitles.com/api/v1/infos/languages", nil)
		if err != nil {
			http.Error(w, "Invalid OpenSubtitles request", http.StatusBadRequest)
			return
		}
		reqHTTP.Header.Set("Api-Key", key)
		reqHTTP.Header.Set("User-Agent", ua)
		reqHTTP.Header.Set("Accept", "application/json")
		resp, err := providerHTTPClient(s.httpClient(), "api.opensubtitles.com").Do(reqHTTP)
		if err != nil {
			http.Error(w, "OpenSubtitles connection failed", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			http.Error(w, fmt.Sprintf("OpenSubtitles returned HTTP %d", resp.StatusCode), http.StatusBadGateway)
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "provider": "opensubtitles", "detail": "OpenSubtitles REST API v1 connected"})
	case "proxy":
		rawProxy := strings.TrimSpace(req.URL)
		if rawProxy == "" {
			rawProxy = s.effectiveOutboundProxy()
		}
		if rawProxy == "" {
			http.Error(w, "Enter an outbound proxy URL first", http.StatusBadRequest)
			return
		}
		testClient, err := newRemoteHTTPClient(rawProxy)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer testClient.CloseIdleConnections()
		probeReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.wikidata.org/robots.txt", nil)
		if err != nil {
			http.Error(w, "Invalid proxy probe request", http.StatusBadRequest)
			return
		}
		probeReq.Header.Set("User-Agent", providerUserAgent)
		started := time.Now()
		probeResp, err := testClient.Do(probeReq)
		if err != nil {
			msg := "Proxy connection test failed"
			if errors.Is(err, context.DeadlineExceeded) {
				msg = "Proxy connection test timed out"
			}
			http.Error(w, msg, http.StatusBadGateway)
			return
		}
		defer probeResp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(probeResp.Body, 4<<10))
		if probeResp.StatusCode < 200 || probeResp.StatusCode >= 400 {
			http.Error(w, fmt.Sprintf("Proxy probe returned HTTP %d", probeResp.StatusCode), http.StatusBadGateway)
			return
		}
		latencyMs := time.Since(started).Milliseconds()
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":        true,
			"provider":  "proxy",
			"latencyMs": latencyMs,
			"detail":    fmt.Sprintf("Proxy connected (%d ms)", latencyMs),
		})
	case "assrt":
		token := cmp.Or(strings.TrimSpace(req.APIKey), s.assrtAPIToken())
		if token == "" {
			http.Error(w, "Enter an ASSRT API token first", http.StatusBadRequest)
			return
		}
		q := url.Values{"token": {token}, "q": {"Inception"}, "cnt": {"1"}}
		data, err := s.fetchProviderBytes(ctx, "https://api.assrt.net/v1/sub/search?"+q.Encode(), 64<<10, "api.assrt.net")
		if err != nil {
			http.Error(w, "ASSRT connection failed", http.StatusBadGateway)
			return
		}
		var assrtResp struct {
			Status int    `json:"status"`
			ErrMsg string `json:"errmsg"`
		}
		if json.Unmarshal(data, &assrtResp) != nil || assrtResp.Status != 0 {
			msg := cmp.Or(strings.TrimSpace(assrtResp.ErrMsg), "ASSRT rejected API token")
			http.Error(w, msg, http.StatusBadGateway)
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "provider": "assrt", "detail": "ASSRT API connected"})
	case "builtin-indexer":
		targetID := strings.TrimSpace(req.ID)
		var found *searchProvider
		all := s.builtinSearchProviders()
		for i := range all {
			if all[i].id == targetID {
				found = &all[i]
				break
			}
		}
		if found == nil {
			http.Error(w, "Unknown built-in indexer", http.StatusBadRequest)
			return
		}
		probeQuery := cmp.Or(providerProfiles[targetID].probeQuery, "2024")
		bypassCtx := context.WithValue(ctx, bypassSearchCacheContextKey{}, true)
		start := time.Now()
		results, _, err := found.search(bypassCtx, probeQuery, 1)
		rtt := time.Since(start)
		s.recordProviderOutcome(targetID, rtt, len(results), true, err)
		if err != nil {
			http.Error(w, fmt.Sprintf("%s probe failed: %v", found.name, err), http.StatusBadGateway)
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":        true,
			"provider":  targetID,
			"latencyMs": max(int(rtt.Milliseconds()), 1),
			"results":   len(results),
			"detail":    fmt.Sprintf("%s OK (%d results in %dms)", found.name, len(results), max(int(rtt.Milliseconds()), 1)),
		})
	case "custom-indexer", "custom":
		var def customIndexerDefinition
		if strings.TrimSpace(req.URL) != "" {
			kind := strings.ToLower(strings.TrimSpace(req.Kind))
			validURL, err := validateCustomIndexerURL(req.URL, kind)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			def = customIndexerDefinition{
				ID:      cmp.Or(strings.TrimSpace(req.ID), "custom-test"),
				Name:    cmp.Or(strings.TrimSpace(req.Name), "Custom Indexer"),
				Kind:    kind,
				URL:     validURL,
				APIKey:  strings.TrimSpace(req.APIKey),
				Cookie:  strings.TrimSpace(req.Cookie),
				Enabled: true,
			}
			// Preserve stored credentials only when testing the same saved origin (scheme/host/port).
			if strings.TrimSpace(req.ID) != "" && (def.APIKey == "" || def.Cookie == "") {
				for _, saved := range s.getIntegrations().CustomIndexers {
					if saved.ID == strings.TrimSpace(req.ID) {
						if sameCustomIndexerOrigin(saved.URL, def.URL) {
							if def.APIKey == "" {
								def.APIKey = saved.APIKey
							}
							if def.Cookie == "" {
								def.Cookie = saved.Cookie
							}
						}
						break
					}
				}
			}
		} else if strings.TrimSpace(req.ID) != "" {
			for _, saved := range s.getIntegrations().CustomIndexers {
				if saved.ID == strings.TrimSpace(req.ID) {
					def = saved
					break
				}
			}
			if def.URL == "" {
				http.Error(w, "Custom indexer not found", http.StatusNotFound)
				return
			}
		} else {
			http.Error(w, "Specify custom indexer URL or ID", http.StatusBadRequest)
			return
		}
		start := time.Now()
		results, _, err := s.runCustomIndexerDirect(ctx, def, "2024", 1)
		rtt := time.Since(start)
		if def.ID != "custom-test" {
			s.recordProviderOutcome(def.providerID(), rtt, len(results), true, err)
		}
		if err != nil {
			var ue *url.Error
			if errors.As(err, &ue) {
				http.Error(w, "Custom indexer test failed", http.StatusBadGateway)
				return
			}
			http.Error(w, fmt.Sprintf("Custom indexer test failed: %v", err), http.StatusBadGateway)
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":        true,
			"provider":  def.ID,
			"latencyMs": max(int(rtt.Milliseconds()), 1),
			"results":   len(results),
			"detail":    fmt.Sprintf("%s OK (%d results in %dms)", def.Name, len(results), max(int(rtt.Milliseconds()), 1)),
		})
	default:
		http.Error(w, "Unsupported integration provider", http.StatusBadRequest)
	}
}
