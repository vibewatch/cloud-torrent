package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jpillora/cloud-torrent/internal/netpolicy"
	"golang.org/x/net/proxy"
)

type outboundProxyStatus struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source"` // "saved" | "env" | "none"
	Preview    string `json:"preview,omitempty"`
}

func validateOutboundProxyURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 512 {
		return "", errors.New("outbound proxy URL is too long")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("invalid outbound proxy URL")
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return "", errors.New("outbound proxy must use http://, https://, socks5://, or socks5h://")
	}
	if parsed.Hostname() == "" || parsed.Port() == "" {
		return "", errors.New("outbound proxy URL must include host and port")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", errors.New("outbound proxy URL must not include a path")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("outbound proxy URL must not include query or fragment")
	}
	parsed.Scheme = scheme
	parsed.Path = ""
	return parsed.String(), nil
}

func maskOutboundProxyPreview(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "••••"
	}
	if parsed.User != nil {
		user := parsed.User.Username()
		if _, hasPass := parsed.User.Password(); hasPass {
			parsed.User = url.UserPassword(user, "••••")
		}
	}
	return parsed.String()
}

func outboundProxyStatusFrom(saved, env string) outboundProxyStatus {
	if s := strings.TrimSpace(saved); s != "" {
		return outboundProxyStatus{Configured: true, Source: "saved", Preview: maskOutboundProxyPreview(s)}
	}
	if e := strings.TrimSpace(env); e != "" {
		return outboundProxyStatus{Configured: true, Source: "env", Preview: maskOutboundProxyPreview(e)}
	}
	return outboundProxyStatus{Configured: false, Source: "none"}
}

func (s *Server) effectiveOutboundProxy() string {
	cfg := s.getIntegrations()
	if p := strings.TrimSpace(cfg.OutboundProxy); p != "" {
		return p
	}
	return strings.TrimSpace(os.Getenv("OUTBOUND_PROXY"))
}

func newRemoteHTTPClient(proxyRaw string) (*http.Client, error) {
	cleanProxy, err := validateOutboundProxyURL(proxyRaw)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		DialContext:           netpolicy.DialContext,
	}
	if cleanProxy != "" {
		parsed, err := url.Parse(cleanProxy)
		if err != nil {
			return nil, err
		}
		baseDialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
		switch parsed.Scheme {
		case "http", "https":
			transport.Proxy = http.ProxyURL(parsed)
			// Allow dialing the admin-configured proxy endpoint (which may be on loopback/LAN).
			transport.DialContext = baseDialer.DialContext
		case "socks5", "socks5h":
			var auth *proxy.Auth
			if parsed.User != nil {
				pw, _ := parsed.User.Password()
				auth = &proxy.Auth{
					User:     parsed.User.Username(),
					Password: pw,
				}
			}
			dialer, err := proxy.SOCKS5("tcp", parsed.Host, auth, baseDialer)
			if err != nil {
				return nil, fmt.Errorf("invalid SOCKS5 proxy: %w", err)
			}
			if cd, ok := dialer.(proxy.ContextDialer); ok {
				transport.DialContext = cd.DialContext
			} else {
				transport.DialContext = func(_ context.Context, network, addr string) (net.Conn, error) {
					return dialer.Dial(network, addr)
				}
			}
		}
	}
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 || req.URL.User != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
				return errors.New("invalid redirect")
			}
			return nil
		},
	}, nil
}

func (s *Server) httpClient() *http.Client {
	s.remoteMu.RLock()
	client := s.remote
	s.remoteMu.RUnlock()
	if client != nil {
		return client
	}
	return remoteClient()
}

func (s *Server) applyOutboundProxy() {
	proxyURL := s.effectiveOutboundProxy()
	nextClient, err := newRemoteHTTPClient(proxyURL)
	if err != nil {
		return
	}
	s.remoteMu.Lock()
	oldClient := s.remote
	// Preserve custom/mock transports installed by unit tests.
	if oldClient != nil && oldClient.Transport != nil {
		if _, isStd := oldClient.Transport.(*http.Transport); !isStd {
			s.remoteMu.Unlock()
			return
		}
	}
	s.remote = nextClient
	s.remoteMu.Unlock()

	if oldClient != nil {
		oldClient.CloseIdleConnections()
	}
	s.clearProviderCooldowns()
	s.clearChineseMetadataFailures()
}

func (s *Server) clearProviderCooldowns() {
	s.providerHealthMu.Lock()
	defer s.providerHealthMu.Unlock()
	for host, state := range s.providerHealth {
		state.consecutiveFailures = 0
		state.cooldownUntil = time.Time{}
		s.providerHealth[host] = state
	}
}
