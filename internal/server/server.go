package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jpillora/cloud-torrent/internal/engine"
	"github.com/jpillora/cloud-torrent/web"
	"golang.org/x/time/rate"
)

type Server struct {
	Title                      string `help:"Title of this instance" opts:"env=TITLE"`
	Port                       int    `help:"Listening port" opts:"env=PORT"`
	Host                       string `help:"Listening interface (defaults to 127.0.0.1 when auth is disabled, or all interfaces when auth is enabled)" opts:"env=HOST"`
	Auth                       string `help:"Optional basic auth in form 'user:password' or 'user:pbkdf2-sha256$...'" opts:"env=AUTH"`
	AuthFile                   string `help:"Optional path to a 0600 credentials file containing 'user:password' or PBKDF2 hash" opts:"env=AUTH_FILE"`
	StateKeyFile               string `help:"Optional path to a master key file for AES-256-GCM encryption of state secrets" opts:"env=STATE_KEY_FILE"`
	AllowedStorageRoots        string `help:"Optional comma-separated allowed base directories for downloads and media locations" opts:"env=ALLOWED_STORAGE_ROOTS"`
	LockStoragePaths           bool   `help:"Prevent changing download or media directory paths through the web API" opts:"env=LOCK_STORAGE_PATHS"`
	AllowPrivateFleet          string `help:"Optional comma-separated private CIDRs allowed for Fleet peer nodes (loopback and link-local remain blocked)" opts:"env=ALLOW_PRIVATE_FLEET"`
	TrustedProxies             string `help:"Comma-separated reverse proxy CIDRs trusted for X-Forwarded-* headers (default 127.0.0.1/32,::1/128; use 'none' to disable)" opts:"env=TRUSTED_PROXIES"`
	PublicURL                  string `help:"Canonical external base URL (e.g. https://cinema.example.com) for OAuth callbacks, M3U playlists, and pairing QR" opts:"env=PUBLIC_URL"`
	AuthProxyHeader            string `help:"Trusted reverse-proxy Forward-Auth user header (e.g. Remote-User)" opts:"env=AUTH_PROXY_HEADER"`
	AuthProxyGroupsHeader      string `help:"Optional reverse-proxy groups header (e.g. Remote-Groups)" opts:"env=AUTH_PROXY_GROUPS_HEADER"`
	AuthProxySecret            string `help:"Optional shared secret verified via X-Proxy-Secret on Forward-Auth requests" opts:"env=AUTH_PROXY_SECRET"`
	AuthProxyLogoutURL         string `help:"Optional reverse-proxy SSO logout URL" opts:"env=AUTH_PROXY_LOGOUT_URL"`
	CFAccessTeamDomain         string `help:"Cloudflare Access team domain (e.g. https://team.cloudflareaccess.com) for JWT verification" opts:"env=CF_ACCESS_TEAM_DOMAIN"`
	CFAccessAudience           string `help:"Cloudflare Access Application Audience (AUD) tag" opts:"env=CF_ACCESS_AUDIENCE"`
	OIDCProvider               string `help:"OAuth/OIDC provider preset (oidc, google, github)" opts:"env=OIDC_PROVIDER"`
	OIDCIssuer                 string `help:"OIDC issuer URL for /.well-known/openid-configuration discovery" opts:"env=OIDC_ISSUER"`
	OIDCClientID               string `help:"OAuth/OIDC client ID" opts:"env=OIDC_CLIENT_ID"`
	OIDCClientSecret           string `help:"OAuth/OIDC client secret" opts:"env=OIDC_CLIENT_SECRET"`
	OIDCAllowedEmails          string `help:"Comma-separated allowed OAuth/proxy emails (optional :role suffix, e.g. a@x.com:admin)" opts:"env=OIDC_ALLOWED_EMAILS"`
	OIDCAllowedDomains         string `help:"Comma-separated allowed email domains for viewer access" opts:"env=OIDC_ALLOWED_DOMAINS"`
	OIDCAdminGroups            string `help:"Comma-separated OIDC/proxy groups mapped to admin role" opts:"env=OIDC_ADMIN_GROUPS"`
	OIDCMemberGroups           string `help:"Comma-separated OIDC/proxy groups mapped to member role" opts:"env=OIDC_MEMBER_GROUPS"`
	OIDCViewerGroups           string `help:"Comma-separated OIDC/proxy groups mapped to viewer role" opts:"env=OIDC_VIEWER_GROUPS"`
	DisableLocalAuth           bool   `help:"Disable local username/password authentication (use with OIDC or Forward-Auth)" opts:"env=DISABLE_LOCAL_AUTH"`
	SetupMode                  bool   `help:"Enable first-run browser onboarding with a one-time setup token when no users exist" opts:"env=SETUP_MODE"`
	AllowUnauthenticatedPublic bool   `help:"Allow binding to all interfaces without authentication (not recommended)" opts:"env=ALLOW_UNAUTHENTICATED_PUBLIC"`
	ConfigPath                 string `help:"Configuration file path (stored as an absolute path)" opts:"env=CONFIG_PATH"`
	DownloadDirectory          string `help:"Initial download directory (saved settings take precedence)" opts:"env=DOWNLOAD_DIRECTORY"`
	MediaDirectory             string `help:"Initial media directory (saved settings take precedence)" opts:"env=MEDIA_DIRECTORY"`
	CatalogPath                string `help:"Local media catalog path (default config directory or user cache)"`
	KeyPath                    string `help:"TLS key file path"`
	CertPath                   string `help:"TLS certificate file path" opts:"short=r"`
	Log                        bool   `help:"Enable request logging"`
	LogLevel                   string `help:"Log level (debug, info, warn, error)" opts:"env=LOG_LEVEL"`
	LogFormat                  string `help:"Log format (json or text)" opts:"env=LOG_FORMAT"`
	Open                       bool   `help:"Open now with your default browser"`

	engine                   *engine.Engine
	static                   http.Handler
	media                    *mediaManager
	mediaLibrary             *mediaLibraryManager
	remoteMu                 sync.RWMutex
	remote                   *http.Client
	ed2kDialer               func(ctx context.Context, network, addr string) (net.Conn, error)
	opMu                     sync.Mutex
	cleanupMu                sync.Mutex
	cleanupRetries           map[string]struct{}
	statsMu                  sync.RWMutex
	system                   stats
	healthMu                 sync.Mutex
	healthCache              healthReport
	healthAt                 time.Time
	healthRoot, healthConfig string
	libraryOnce              sync.Once
	librarySlots             chan struct{}
	knabenOnce               sync.Once
	knaben                   *knabenProvider
	torlockOnce              sync.Once
	torlockLimiter           *rate.Limiter
	bitSearchOnce            sync.Once
	bitSearchLimiter         *rate.Limiter
	bitSearchMu              sync.Mutex
	bitSearchQuotaKnown      bool
	bitSearchLimit           int
	bitSearchRemaining       int
	bitSearchReset           time.Time
	catalogMu                sync.Mutex
	catalogs                 map[string]*catalogProvider
	searchCacheMu            sync.Mutex
	searchCaches             map[string]*providerSearchCache
	searchSlotsOnce          sync.Once
	searchSlots              chan struct{}
	providerSlotsOnce        sync.Once
	providerSlots            chan struct{}
	catalogProviderSlotsOnce sync.Once
	catalogProviderSlots     chan struct{}
	providerHealthMu         sync.Mutex
	providerHealthSaveMu     sync.Mutex
	providerHealth           map[string]providerHostHealth
	providerMetrics          map[string]providerHealthRecord
	providerHealthSavedAt    time.Time
	providerProbeMu          sync.Mutex
	providerProbeRunning     bool
	providerProbeDone        chan struct{}
	trackerHealthMu          sync.Mutex
	trackerMetrics           map[string]trackerHealthRecord
	publicMetadataFallback   bool
	multiSourceCatalog       bool
	catalogDownloadsMu       sync.Mutex
	catalogDownloadsCache    map[string]catalogDownloadsCacheEntry
	catalogDownloadsFlights  map[string]*catalogDownloadsFlight
	moviesMu                 sync.Mutex
	posterMu                 sync.Mutex
	posterFallbacks          map[string]moviePosterSource
	posterFlights            map[string]*moviePosterFlight
	candidatePosters         map[string]string
	candidatePosterOrder     []string
	catalogRefreshMu         sync.Mutex
	catalogSavePending       bool
	catalogScheduleMu        sync.Mutex
	catalogWake              chan traceContext
	catalogWorkerDone        <-chan struct{}
	catalogRefreshState      catalogRefreshState
	movies                   []movieRelease
	moviesUpdated            time.Time
	series                   []movieRelease
	seriesUpdated            time.Time
	seriesNextPage           int
	chineseMetadataMu        sync.Mutex
	chineseMetadata          *chineseMetadataCache
	subtitleCacheMu          sync.Mutex
	subtitleSearchCache      map[string]cachedSubtitleDownload
	watchlistMu              sync.Mutex
	watchlistLoaded          bool
	watchlist                map[string]watchlistItem
	integrationsMu           sync.Mutex
	integrationsLoaded       bool
	integrations             integrationsFile
	watchHistoryMu           sync.Mutex
	watchHistoryLoaded       bool
	watchHistory             map[string]watchHistoryItem
	profileWatchHistories    map[string]map[string]watchHistoryItem
	profilesMu               sync.Mutex
	profilesLoaded           bool
	profiles                 map[string]userProfile
	shareLinksMu             sync.Mutex
	shareLinksLoaded         bool
	shareLinks               map[string]mediaShareLink
	trickplayMu              sync.Mutex
	trickplayFlights         map[string]*trickplayFlight
	castMu                   sync.Mutex
	castDevices              map[string]castDevice
	syncMu                   sync.Mutex
	syncConfigLoaded         bool
	syncConfig               syncProvidersConfig
	fleetMu                  sync.Mutex
	fleetLoaded              bool
	fleetNodes               map[string]fleetNode
	authSecMu                sync.Mutex
	sessionKey               []byte
	sessionsLoaded           bool
	sessionRecords           map[string]authSessionRecord
	activeSessions           map[string]int64
	authFailures             map[string][]time.Time
	profilePinFailures       map[string][]time.Time
	usersMu                  sync.Mutex
	usersLoaded              bool
	users                    map[string]authUser
	tokensMu                 sync.Mutex
	tokensLoaded             bool
	authTokens               map[string]authTokenRecord
	pairingMu                sync.Mutex
	pendingPairings          map[string]pendingDevicePairing
	setupMu                  sync.Mutex
	setupTokenHash           string
	setupExpiresAt           time.Time
	oidcMu                   sync.Mutex
	oidcDoc                  oidcDiscoveryDoc
	oidcDocIssuer            string
	oidcDocFetchedAt         time.Time
	oauthPending             map[string]oauthPendingState
	jwks                     jwksStore
	authOutboundClient       *http.Client
	secretKeyMu              sync.Mutex
	secretKey                []byte
	trustedProxyMu           sync.Mutex
	trustedProxyRaw          string
	trustedProxyParsed       bool
	trustedProxyNets         []netip.Prefix
	shareRateMu              sync.Mutex
	shareRateByIP            map[string][]time.Time
	shareInvalidByIP         map[string][]time.Time
	shareViewLeases          map[string]time.Time
	fleetDialer              func(ctx context.Context, network, addr string) (net.Conn, error)
	castDialer               func(ctx context.Context, network, addr string) (net.Conn, error)
	offlinePackSemOnce       sync.Once
	offlinePackSem           chan struct{}
	trickplaySemOnce         sync.Once
	trickplaySem             chan struct{}
	auditMu                  sync.Mutex
	auditLoaded              bool
	auditLog                 []auditEvent
	diskWarnMu               sync.Mutex
	diskAutoPausedWarning    string
	autoReplaceMu            sync.Mutex
	autoReplaceState         map[string]autoReplaceRecord
	swapRecordsMu            sync.Mutex
	swapRecords              map[string]sourceSwapRecord
	savedViewsMu             sync.Mutex
	savedViewsLoaded         bool
	savedViews               map[string][]savedFilterView
	transferHistoryMu        sync.Mutex
	transferHistoryLoaded    bool
	transferHistory          []transferHistoryEntry
	enrichMu                 sync.Mutex
	enrichStatus             batchEnrichStatus
	offlinePackMu            sync.Mutex
	offlinePacks             map[string]*offlinePackJob
	notifyOnce               sync.Once
	notifyCh                 chan notificationEvent
	notifyMu                 sync.Mutex
	notifySent               map[string]time.Time
	subscriptionsMu          sync.Mutex
	subscriptionsLoaded      bool
	subscriptions            map[string]subscriptionRule
	version                  string
	started                  time.Time
	eventLog                 *slog.Logger
	requests                 requestMetrics
	metrics                  metricsRegistry
	telemetry                telemetryStore
	healthCatalog            string
}

func (s *Server) effectiveListenHost() (string, bool) {
	if strings.TrimSpace(s.Host) != "" {
		return strings.TrimSpace(s.Host), false
	}
	if !s.authRequired() && !s.AllowUnauthenticatedPublic {
		return "127.0.0.1", true
	}
	return "", false
}

func (s *Server) Run(version string) error {
	if (s.CertPath == "") != (s.KeyPath == "") {
		return errors.New("provide both TLS key and certificate paths")
	}
	if s.Port < 1 || s.Port > 65535 {
		return errors.New("listening port must be between 1 and 65535")
	}
	if s.Auth == "" && strings.TrimSpace(s.AuthFile) != "" {
		loaded, err := loadAuthFromFile(s.AuthFile)
		if err != nil {
			return err
		}
		s.Auth = loaded
	}
	if s.Auth != "" {
		user, password, ok := strings.Cut(s.Auth, ":")
		if !ok || user == "" || password == "" {
			return errors.New("auth must contain a nonempty user:password")
		}
	}
	if err := s.validateAuthProxyConfig(); err != nil {
		return err
	}
	if _, err := parseAllowedStorageRoots(s.AllowedStorageRoots); err != nil {
		return err
	}
	s.initSetupMode()
	s.version, s.started = version, time.Now()
	s.publicMetadataFallback = true
	s.multiSourceCatalog = true
	logger, logLevel, err := newEventLogger(s.LogLevel, s.LogFormat, version, os.Stderr)
	if err != nil {
		return err
	}
	s.eventLog = logger
	slog.SetDefault(logger)
	log.SetFlags(0)
	log.SetOutput(&stdLogBridge{logger: logger})
	s.static = web.FileSystemHandler()
	s.remote = remoteClient()
	s.applyOutboundProxy()
	s.engine = engine.New()
	defer func() {
		if err := s.engine.Close(); err != nil {
			log.Printf("Save torrent state during shutdown: %v", err)
		}
	}()
	c, err := s.initialConfiguration()
	if err != nil {
		return err
	}
	if err := s.reconfigure(c); err != nil {
		return fmt.Errorf("initial configuration: %w", err)
	}
	s.engine.StartP2PBootstrap()
	s.media, err = newMediaManagerWithCacheRoot(s.mediaCacheRoot())
	if err != nil {
		return err
	}
	defer s.media.close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s.CatalogPath = s.releaseCatalogPath()
	log.Printf("Local media catalog: %s", s.CatalogPath)
	if err := probeWritableDirectory(filepath.Dir(s.CatalogPath)); err != nil {
		return fmt.Errorf("catalog storage: %w", err)
	}
	if err := s.loadReleaseCatalog(); err != nil {
		return fmt.Errorf("load local media catalog: %w", err)
	}
	s.mediaLibrary, err = newMediaLibraryManager(s)
	if err != nil {
		return fmt.Errorf("initialize media library: %w", err)
	}
	var workers sync.WaitGroup
	workers.Go(func() { s.mediaLibrary.run(ctx) })
	workers.Go(func() { s.runReleaseCatalog(ctx) })
	workers.Go(func() { s.runProviderHealthProber(ctx) })
	workers.Go(func() { s.runTrackerHealthProber(ctx) })
	workers.Go(func() { s.collectStats(ctx) })
	workers.Go(func() { s.runNotificationWorker(ctx) })
	workers.Go(func() { s.runRateScheduleWorker(ctx) })
	workers.Go(func() { s.runSubscriptionsWorker(ctx) })
	workers.Go(func() { s.runDiskWatchdog(ctx) })
	workers.Go(func() { s.runAutoReplaceStalledWorker(ctx) })
	workers.Go(func() { s.runTelegramBotWorker(ctx) })
	defer func() {
		stop()
		workers.Wait()
		if c := s.httpClient(); c != nil {
			c.CloseIdleConnections()
		}
	}()
	listenHost, loopbackDefault := s.effectiveListenHost()
	addr := net.JoinHostPort(listenHost, strconv.Itoa(s.Port))
	h := s.handler()
	server := &http.Server{
		Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	proto := "http"
	if s.CertPath != "" {
		proto = "https"
	}
	logFormat := strings.ToLower(strings.TrimSpace(s.LogFormat))
	if logFormat == "" {
		logFormat = "json"
	}
	s.eventLog.LogAttrs(context.Background(), slog.LevelInfo, "server_started",
		slog.String("protocol", proto),
		slog.String("listen_addr", addr),
		slog.Bool("auth_enabled", s.authRequired()),
		slog.Bool("oidc_enabled", s.oidcEnabled()),
		slog.Bool("proxy_auth_enabled", s.authProxyEnabled()),
		slog.Bool("ffmpeg_available", s.media.available),
		slog.String("log_level", logLevel.String()),
		slog.String("log_format", logFormat),
		slog.Int64("gomemlimit_bytes", debug.SetMemoryLimit(-1)),
	)
	if loopbackDefault {
		s.eventLog.Warn("Authentication is disabled; defaulting listen address to 127.0.0.1 for safety (set --auth/--auth-file, --setup-mode, OIDC, or --allow-unauthenticated-public to expose on all interfaces)")
	} else if !s.authRequired() {
		s.eventLog.Warn("Authentication is disabled; use --auth/--auth-file, --setup-mode, OIDC, or a trusted authenticated reverse proxy before exposing this server")
	}
	if !s.media.available {
		s.eventLog.Warn("FFmpeg/ffprobe not found: native playback is available; install both for compatible playback and track selection")
	}
	if s.Open {
		host := s.Host
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "localhost"
		}
		go openBrowser(proto + "://" + net.JoinHostPort(host, strconv.Itoa(s.Port)))
	}
	err = serveUntilShutdown(ctx, server, func() error {
		if s.CertPath != "" {
			return server.ListenAndServeTLS(s.CertPath, s.KeyPath)
		}
		return server.ListenAndServe()
	})
	s.eventLog.LogAttrs(context.Background(), slog.LevelInfo, "server_shutdown_complete",
		slog.Int64("uptime_seconds", max(0, int64(time.Since(s.started).Seconds()))),
		slog.Bool("clean", err == nil),
	)
	return err
}

func decodeConfiguration(data []byte, config *engine.Config) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("configuration must be a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(config); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected one configuration object")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return err
	}
	for key, value := range fields {
		if strings.EqualFold(key, "MediaDirectories") && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return errors.New("MediaDirectories must be an array of paths")
		}
	}
	return nil
}

func serveUntilShutdown(ctx context.Context, server *http.Server, serve func() error) error {
	stopped, shutdownDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(shutdownDone)
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := server.Shutdown(shutdown); err != nil {
				log.Printf("HTTP shutdown: %v", err)
				_ = server.Close()
			}
		case <-stopped:
		}
	}()
	err := serve()
	close(stopped)
	// Closing the listener returns from Serve before active handlers finish.
	<-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func openBrowser(address string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", address)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	default:
		cmd = exec.Command("xdg-open", address)
	}
	if err := cmd.Run(); err != nil {
		log.Printf("Open browser: %v", err)
	}
}

func (s *Server) reconfigure(c engine.Config) error {
	return s.reconfigureWithSource(c, false)
}

func (s *Server) reconfigureFromAPI(c engine.Config) error {
	return s.reconfigureWithSource(c, true)
}

func (s *Server) reconfigureWithSource(c engine.Config, fromAPI bool) error {
	if strings.TrimSpace(c.DownloadDirectory) == "" {
		return errors.New("download directory cannot be empty")
	}
	dir, err := filepath.Abs(c.DownloadDirectory)
	if err != nil {
		return fmt.Errorf("download directory: %w", err)
	}
	c.DownloadDirectory = dir
	c.StateDirectory = filepath.Join(filepath.Dir(s.ConfigPath), "state")
	if err := c.Validate(); err != nil {
		return err
	}
	if err := s.enforceStoragePathPolicy(c, fromAPI); err != nil {
		return err
	}
	if err := normalizeMediaDirectories(&c, filepath.Dir(s.ConfigPath)); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	previous, readErr := os.ReadFile(s.ConfigPath)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return fmt.Errorf("read configuration: %w", readErr)
	}
	old := s.engine.Config()
	// Commit the file before applying a configuration that may restore another
	// directory's torrents; switching that live engine back is not always safe.
	if err := s.writeConfiguration(data); err != nil {
		return fmt.Errorf("save configuration: %w", err)
	}
	if err := s.engine.Configure(c); err != nil {
		var rollbackErr error
		if errors.Is(readErr, os.ErrNotExist) {
			rollbackErr = os.Remove(s.ConfigPath)
		} else {
			rollbackErr = s.writeConfiguration(previous)
		}
		if rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("restore previous configuration file: %w", rollbackErr))
		}
		return err
	}
	s.applyEffectiveRateLimits()
	if s.media != nil && (old.DownloadDirectory != c.DownloadDirectory || !slices.Equal(old.MediaRoots(), c.MediaRoots())) {
		s.media.cancelBackgroundSubtitles()
		s.media.cancelAll()
		s.media.clearProbeCache()
	}
	if s.mediaLibrary != nil {
		if !slices.Equal(old.MediaDirectories, c.MediaDirectories) {
			select {
			case s.mediaLibrary.discoveryWake <- struct{}{}:
			default:
			}
		}
		select {
		case s.mediaLibrary.reconcileWake <- struct{}{}:
		default:
		}
	}
	if err := cleanupQuarantinedDownloads(c.DownloadDirectory); err != nil {
		log.Printf("Clean quarantined downloads: %v", err)
		s.scheduleQuarantineCleanup(c.DownloadDirectory)
	}
	s.invalidateHealth()
	return nil
}

func (s *Server) writeConfiguration(data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(s.ConfigPath), ".cloud-torrent-config-*")
	if err != nil {
		return fmt.Errorf("save configuration: %w", err)
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err = temp.Write(data); err == nil {
		err = temp.Sync()
	}
	closeErr := temp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, s.ConfigPath)
}

func (s *Server) handler() http.Handler {
	return s.observeHTTP(withRequestBodyDeadline(s.routes(), 30*time.Second))
}

func (s *Server) routes() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		if s.isRequestHTTPS(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self' blob:; worker-src 'self' blob:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'")
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			s.serveHealth(w, r)
			return
		}
		if r.URL.Path == "/login" {
			s.serveLoginPage(w, r)
			return
		}
		if r.URL.Path == "/login.js" {
			s.serveLoginScript(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/share/") {
			s.servePublicSharePage(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/share/") {
			s.servePublicShareAPI(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/auth/") {
			w.Header().Set("Cache-Control", "no-store")
			sub := strings.TrimPrefix(r.URL.Path, "/api/auth/")
			if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
				http.Error(w, "Cross-origin changes are not allowed", http.StatusForbidden)
				return
			}
			// Public authentication endpoints (do not require an existing session).
			switch sub {
			case "status", "login", "logout", "setup", "invite/info", "invite/accept", "device/exchange", "oauth/start", "oauth/callback":
				s.serveAuthAPI(w, r, sub)
				return
			}
		}

		// Authenticate via unified chain (Session Cookie -> Bearer Token -> Forward-Auth Proxy -> Signed Media URL -> Basic Auth).
		if s.authRequired() {
			principal, authed, rateLimited, retryAfter := s.authenticateRequest(r)
			if rateLimited {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				http.Error(w, "Too many failed authentication attempts; try again later", http.StatusTooManyRequests)
				return
			}
			if !authed {
				if r.Method == http.MethodGet &&
					!strings.HasPrefix(r.URL.Path, "/api/") &&
					!strings.HasPrefix(r.URL.Path, "/download/") &&
					!strings.HasPrefix(r.URL.Path, "/media/") &&
					strings.Contains(r.Header.Get("Accept"), "text/html") {
					http.Redirect(w, r, "/login", http.StatusFound)
					return
				}
				if !s.DisableLocalAuth && r.Header.Get("Sec-Fetch-Mode") == "" {
					w.Header().Set("WWW-Authenticate", `Basic realm="Cloud Torrent", charset="UTF-8"`)
				}
				http.Error(w, "Authentication required", http.StatusUnauthorized)
				return
			}
			r = r.WithContext(withPrincipal(r.Context(), principal))
		} else {
			// When auth is disabled, still honor an optional Bearer token or Forward-Auth
			// header if explicitly supplied (e.g., testing or staged migration).
			if p, ok := s.authenticateBearerToken(r); ok {
				r = r.WithContext(withPrincipal(r.Context(), p))
			}
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			http.Error(w, "Cross-origin changes are not allowed", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/auth/") {
			w.Header().Set("Cache-Control", "no-store")
			s.serveAuthAPI(w, r, strings.TrimPrefix(r.URL.Path, "/api/auth/"))
			return
		}
		if r.URL.Path == "/metrics" {
			if !s.enforceCapability(w, r, capMetricsRead) {
				return
			}
			s.servePrometheusMetrics(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			if r.URL.Path == "/api/search/options" {
				s.serveSearchOptions(w, r)
			} else {
				s.serveAPI(w, r)
			}
		} else if strings.HasPrefix(r.URL.Path, "/download/") {
			s.serveFiles(w, r)
		} else if strings.HasPrefix(r.URL.Path, "/media/") {
			s.serveMedia(w, r)
		} else if r.Method == http.MethodGet || r.Method == http.MethodHead {
			s.static.ServeHTTP(w, r)
		} else {
			methodError(w, "GET, HEAD")
		}
	})
}

func sameOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin != "" {
		return matchesRequestOrigin(origin, r.Host, true)
	}
	if referer := r.Header.Get("Referer"); referer != "" {
		return matchesRequestOrigin(referer, r.Host, false)
	}
	return true // Non-browser clients still support the command-line API.
}

func matchesRequestOrigin(value, host string, requireOriginOnly bool) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") &&
		u.User == nil && (!requireOriginOnly || u.Path == "" && u.RawQuery == "" && u.Fragment == "") &&
		strings.EqualFold(u.Host, host)
}

func methodError(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("Write JSON response: %v", err)
	}
}
