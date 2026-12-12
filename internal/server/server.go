// Package server implements the Tocsin HTTP hub.
package server

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"github.com/n4od/tocsin-server-monitoring/internal/agent"
	"github.com/n4od/tocsin-server-monitoring/internal/alerts"
	"github.com/n4od/tocsin-server-monitoring/internal/auth"
	"github.com/n4od/tocsin-server-monitoring/internal/config"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
	"github.com/n4od/tocsin-server-monitoring/internal/version"
	"github.com/n4od/tocsin-server-monitoring/internal/web"
)

// Server is the hub HTTP application.
type Server struct {
	cfg     *config.Config
	log     *slog.Logger
	store   *store.Store
	agent   *agent.Agent
	alerts  *alerts.Engine
	started time.Time
	limiter *auth.Limiter
	handler http.Handler
	httpSrv *http.Server
}

// New wires the HTTP routes. ag may be nil in hub-only mode; eng may be nil in
// tests that do not exercise alert delivery.
func New(cfg *config.Config, log *slog.Logger, st *store.Store, ag *agent.Agent, eng *alerts.Engine) *Server {
	s := &Server{
		cfg:     cfg,
		log:     log,
		store:   st,
		agent:   ag,
		alerts:  eng,
		started: time.Now().UTC(),
		limiter: auth.NewLimiter(cfg.Auth.LoginMaxAttempts,
			cfg.Auth.LoginWindow.Duration(), cfg.Auth.Lockout.Duration()),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /api/v1/meta", s.handleMeta)

	// Public status page and JSON snapshot. Both return 404 unless explicitly
	// enabled in configuration.
	mux.HandleFunc("GET /status", s.handleStatusPage)
	mux.HandleFunc("GET /api/v1/status", s.handleStatusJSON)

	// Dashboard authentication. Login and setup are public but same-origin
	// protected; the rest require a session, and unsafe methods also require
	// the session's synchronizer token.
	mux.HandleFunc("GET /api/v1/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/v1/auth/setup", s.requireSameOrigin(s.handleAuthSetup))
	mux.HandleFunc("POST /api/v1/auth/login", s.requireSameOrigin(s.handleAuthLogin))
	mux.HandleFunc("POST /api/v1/auth/logout",
		s.requireAuth(s.requireCSRF(s.handleAuthLogout)))
	mux.HandleFunc("POST /api/v1/auth/password",
		s.requireAuth(s.requireCSRF(s.handlePasswordChange)))
	mux.HandleFunc("POST /api/v1/auth/totp/start",
		s.requireAuth(s.requireCSRF(s.handleTOTPStart)))
	mux.HandleFunc("POST /api/v1/auth/totp/enable",
		s.requireAuth(s.requireCSRF(s.handleTOTPEnable)))
	mux.HandleFunc("POST /api/v1/auth/totp/disable",
		s.requireAuth(s.requireCSRF(s.handleTOTPDisable)))

	mux.HandleFunc("POST /api/v1/ingest", s.handleIngest)
	mux.HandleFunc("GET /api/v1/host", s.requireAuth(s.handleHost))
	mux.HandleFunc("GET /api/v1/nodes", s.requireAuth(s.handleNodes))
	mux.HandleFunc("POST /api/v1/nodes", s.requireAuth(s.requireCSRF(s.handleNodeCreate)))
	mux.HandleFunc("GET /api/v1/nodes/{id}", s.requireAuth(s.handleNode))
	mux.HandleFunc("GET /api/v1/nodes/{id}/series", s.requireAuth(s.handleNodeSeries))
	mux.HandleFunc("POST /api/v1/nodes/{id}/token", s.requireAuth(s.requireCSRF(s.handleNodeToken)))
	mux.HandleFunc("DELETE /api/v1/nodes/{id}", s.requireAuth(s.requireCSRF(s.handleNodeDelete)))
	mux.HandleFunc("GET /api/v1/events", s.requireAuth(s.handleEvents))
	mux.HandleFunc("GET /api/v1/audit", s.requireAuth(s.handleAudit))

	// Alerts: rules, incidents, delivery channels and maintenance windows.
	mux.HandleFunc("GET /api/v1/alerts/summary", s.requireAuth(s.handleAlertSummary))
	mux.HandleFunc("GET /api/v1/rules", s.requireAuth(s.handleRules))
	mux.HandleFunc("POST /api/v1/rules", s.requireAuth(s.requireCSRF(s.handleRuleCreate)))
	mux.HandleFunc("GET /api/v1/rules/{id}", s.requireAuth(s.handleRule))
	mux.HandleFunc("PUT /api/v1/rules/{id}", s.requireAuth(s.requireCSRF(s.handleRuleUpdate)))
	mux.HandleFunc("DELETE /api/v1/rules/{id}", s.requireAuth(s.requireCSRF(s.handleRuleDelete)))
	mux.HandleFunc("GET /api/v1/incidents", s.requireAuth(s.handleIncidents))
	mux.HandleFunc("GET /api/v1/incidents/{id}", s.requireAuth(s.handleIncident))
	mux.HandleFunc("POST /api/v1/incidents/{id}/ack", s.requireAuth(s.requireCSRF(s.handleIncidentAck)))
	mux.HandleFunc("POST /api/v1/incidents/{id}/resolve", s.requireAuth(s.requireCSRF(s.handleIncidentResolve)))
	mux.HandleFunc("GET /api/v1/channels", s.requireAuth(s.handleChannels))
	mux.HandleFunc("POST /api/v1/channels", s.requireAuth(s.requireCSRF(s.handleChannelCreate)))
	mux.HandleFunc("PUT /api/v1/channels/{id}", s.requireAuth(s.requireCSRF(s.handleChannelUpdate)))
	mux.HandleFunc("DELETE /api/v1/channels/{id}", s.requireAuth(s.requireCSRF(s.handleChannelDelete)))
	mux.HandleFunc("POST /api/v1/channels/{id}/test", s.requireAuth(s.requireCSRF(s.handleChannelTest)))
	mux.HandleFunc("GET /api/v1/maintenance", s.requireAuth(s.handleMaintenance))
	mux.HandleFunc("POST /api/v1/maintenance", s.requireAuth(s.requireCSRF(s.handleMaintenanceCreate)))
	mux.HandleFunc("DELETE /api/v1/maintenance/{id}", s.requireAuth(s.requireCSRF(s.handleMaintenanceDelete)))

	mux.HandleFunc("GET /api/", s.handleAPINotFound)
	mux.Handle("GET /", web.Handler())

	s.handler = s.middleware(mux)
	return s
}

// Handler exposes the fully wrapped handler (used by tests).
func (s *Server) Handler() http.Handler { return s.handler }

// Run listens until ctx is cancelled or the server fails.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", s.cfg.Listen, err)
	}

	s.httpSrv = &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// WriteTimeout is deliberately unset: SSE responses are long-lived.
		// Per-request work is bounded by handlers and the read deadline.
		IdleTimeout: 120 * time.Second,
		ErrorLog:    slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}

	useTLS := s.cfg.TLS.Enabled
	if useTLS {
		tlsCfg, err := s.tlsConfig()
		if err != nil {
			_ = ln.Close()
			return err
		}
		s.httpSrv.TLSConfig = tlsCfg
	}

	s.log.Info("http server listening",
		"addr", ln.Addr().String(),
		"mode", s.cfg.Mode.String(),
		"tls", useTLS,
	)
	if s.cfg.PublicURL != "" {
		s.log.Info("public url", "url", s.cfg.PublicURL)
	}

	errCh := make(chan error, 1)
	go func() {
		if useTLS {
			errCh <- s.httpSrv.ServeTLS(ln, "", "")
			return
		}
		errCh <- s.httpSrv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		s.log.Info("shutting down")
		if err := s.httpSrv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return nil
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	}
}

func (s *Server) tlsConfig() (*tls.Config, error) {
	cfg := &tls.Config{
		MinVersion: minTLSVersion(s.cfg.TLS.MinVersion),
	}

	if s.cfg.TLS.ACME {
		manager := s.acmeManager()
		cfg = manager.TLSConfig()
		cfg.MinVersion = minTLSVersion(s.cfg.TLS.MinVersion)

		go s.serveACME(manager)
		s.log.Info("automatic TLS enabled", "domain", s.cfg.TLS.Domain, "staging", s.cfg.TLS.ACMEStaging)
		return cfg, nil
	}

	cert, err := tls.LoadX509KeyPair(s.cfg.TLS.CertFile, s.cfg.TLS.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load TLS certificate: %w", err)
	}
	cfg.Certificates = []tls.Certificate{cert}
	return cfg, nil
}

// acmeManager builds the autocert manager. The staging directory is used when
// tls.acme_staging is set so operators can validate DNS, ports and the HTTP-01
// challenge without burning Let's Encrypt production rate limits.
func (s *Server) acmeManager() *autocert.Manager {
	cacheDir := "acme"
	if s.cfg.TLS.ACMEStaging {
		// Keep staging certificates away from the production cache: autocert
		// reuses a cached certificate until renewal, so sharing the directory
		// would leave a staging certificate in place after switching back.
		cacheDir = "acme-staging"
	}
	manager := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		HostPolicy: autocert.HostWhitelist(s.cfg.TLS.Domain),
		Cache:      autocert.DirCache(filepath.Join(s.cfg.DataDir, cacheDir)),
		Email:      s.cfg.TLS.Email,
	}
	if s.cfg.TLS.ACMEStaging {
		manager.Client = &acme.Client{DirectoryURL: acmeStagingURL}
	}
	return manager
}

// acmeStagingURL is Let's Encrypt's staging directory. Certificates from it
// are not trusted by browsers, which is the point: it exercises the same
// protocol without production rate limits.
const acmeStagingURL = "https://acme-staging-v02.api.letsencrypt.org/directory"

func (s *Server) serveACME(manager *autocert.Manager) {
	srv := &http.Server{
		Addr:              ":80",
		Handler:           manager.HTTPHandler(nil),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	s.log.Info("acme http-01 listener started", "addr", ":80")
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		s.log.Warn("acme http listener stopped; TLS-ALPN challenge may still work", "error", err)
	}
}

func minTLSVersion(v string) uint16 {
	if v == "1.3" {
		return tls.VersionTLS13
	}
	return tls.VersionTLS12
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	type response struct {
		Status        string `json:"status"`
		Version       string `json:"version"`
		UptimeSeconds int64  `json:"uptime_seconds"`
		Database      string `json:"database"`
		Schema        string `json:"schema,omitempty"`
	}

	resp := response{
		Status:        "ok",
		Version:       version.Version,
		UptimeSeconds: int64(time.Since(s.started).Seconds()),
		Database:      "ok",
	}
	status := http.StatusOK

	if err := s.store.Ping(ctx); err != nil {
		resp.Status = "degraded"
		resp.Database = "unreachable"
		status = http.StatusServiceUnavailable
		s.log.Error("health check: database unreachable", "error", err)
	} else if v, err := s.store.SchemaVersion(ctx); err == nil {
		resp.Schema = v
	}

	writeJSON(w, status, resp)
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	info := version.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"name":       "tocsin",
		"version":    info.Version,
		"commit":     info.Commit,
		"build_date": info.BuildDate,
		"go_version": info.GoVersion,
		"os":         info.OS,
		"arch":       info.Arch,
		"mode":       s.cfg.Mode.String(),
		"started_at": s.started,
	})
}

func (s *Server) handleHost(w http.ResponseWriter, r *http.Request) {
	if s.agent == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"available": false,
			"reason":    "hub mode does not run a local collector",
		})
		return
	}
	snap, err := s.agent.Latest()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"available": false,
			"reason":    err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// middleware composes the cross-cutting HTTP behaviour.
func (s *Server) middleware(next http.Handler) http.Handler {
	return s.recoverer(s.accessLog(s.securityHeaders(next)))
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy",
			"default-src 'self'; base-uri 'none'; form-action 'self'; "+
				"frame-ancestors 'none'; img-src 'self' data:; "+
				"style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'")
		if s.cfg.TLS.Enabled {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := newRequestID()
		w.Header().Set("X-Request-Id", reqID)

		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)

		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"status", sw.status,
			"bytes", sw.bytes,
			"duration_ms", float64(time.Since(start).Microseconds()) / 1000,
			"remote", r.RemoteAddr,
			"request_id", reqID,
		}
		if r.URL.Path == "/healthz" {
			s.log.Debug("http request", attrs...)
			return
		}
		s.log.Info("http request", attrs...)
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic serving request",
					"panic", rec,
					"path", r.URL.Path,
					"stack", string(debug.Stack()),
				)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

// Flush keeps streaming responses (SSE in M2) working through the wrapper.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}
