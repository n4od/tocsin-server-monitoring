package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/alerts"
	"github.com/n4od/tocsin-server-monitoring/internal/auth"
	"github.com/n4od/tocsin-server-monitoring/internal/config"
	"github.com/n4od/tocsin-server-monitoring/internal/server"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

// testEnv is a hub with a bootstrapped administrator and a cookie-jar client.
type testEnv struct {
	ts         *httptest.Server
	st         *store.Store
	client     *http.Client
	csrf       string
	username   string
	password   string
	setupToken string
}

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	return newEnv(t).ts
}

func newEnv(t *testing.T, mutate ...func(*config.Config)) *testEnv {
	t.Helper()
	e := newBareEnv(t, mutate...)
	e.setup(t)
	return e
}

func newBareEnv(t *testing.T, mutate ...func(*config.Config)) *testEnv {
	t.Helper()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "tocsin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Mode = config.ModeHub
	cfg.DataDir = dir
	cfg.Listen = "127.0.0.1:0"
	for _, fn := range mutate {
		fn(cfg)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := alerts.New(st, log, alerts.Options{
		OfflineAfter: cfg.Hub.OfflineAfter.Duration(),
	})
	srv := server.New(cfg, log, st, nil, engine)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	token, _, err := auth.EnsureBootstrap(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &testEnv{
		ts:         ts,
		st:         st,
		client:     &http.Client{Jar: jar},
		setupToken: token,
		username:   "admin",
		password:   "correct-horse-battery",
	}
}

func (e *testEnv) setup(t *testing.T) {
	t.Helper()
	status, _, body := e.request(t, http.MethodPost, "/api/v1/auth/setup", map[string]any{
		"token":    e.setupToken,
		"username": e.username,
		"password": e.password,
	}, false)
	if status != http.StatusCreated {
		t.Fatalf("setup status = %d, body = %s", status, body)
	}
	var resp struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.CSRFToken == "" {
		t.Fatal("setup returned empty csrf token")
	}
	e.csrf = resp.CSRFToken
}

func (e *testEnv) login(t *testing.T) {
	t.Helper()
	status, _, body := e.request(t, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": e.username,
		"password": e.password,
	}, false)
	if status != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", status, body)
	}
	var resp struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatal(err)
	}
	e.csrf = resp.CSRFToken
}

func (e *testEnv) get(t *testing.T, path string) (int, http.Header, []byte) {
	t.Helper()
	return e.request(t, http.MethodGet, path, nil, false)
}

func (e *testEnv) request(t *testing.T, method, path string, payload any, withCSRF bool) (int, http.Header, []byte) {
	t.Helper()

	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.ts.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if withCSRF {
		req.Header.Set("X-CSRF-Token", e.csrf)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, raw
}

func get(t *testing.T, url string) (int, http.Header, []byte) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, body
}

func decode(t *testing.T, body []byte, dst any) {
	t.Helper()
	if err := json.Unmarshal(body, dst); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
}

func TestHealthz(t *testing.T) {
	ts := newTestServer(t)

	status, _, body := get(t, ts.URL+"/healthz")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	var payload struct {
		Status   string `json:"status"`
		Database string `json:"database"`
		Schema   string `json:"schema"`
	}
	decode(t, body, &payload)
	if payload.Status != "ok" || payload.Database != "ok" {
		t.Fatalf("unexpected health payload: %+v", payload)
	}
	if payload.Schema != "0007_alert_delivery" {
		t.Fatalf("schema = %q", payload.Schema)
	}
}

func TestMeta(t *testing.T) {
	ts := newTestServer(t)

	status, headers, body := get(t, ts.URL+"/api/v1/meta")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if ct := headers.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type = %q", ct)
	}
	var payload map[string]any
	decode(t, body, &payload)
	if payload["name"] != "tocsin" {
		t.Fatalf("name = %v", payload["name"])
	}
	if payload["mode"] != "hub" {
		t.Fatalf("mode = %v", payload["mode"])
	}
}

func TestHostWithoutAgent(t *testing.T) {
	e := newEnv(t)

	status, _, body := e.get(t, "/api/v1/host")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	var payload struct {
		Available bool `json:"available"`
	}
	decode(t, body, &payload)
	if payload.Available {
		t.Fatal("expected available=false in hub mode")
	}
}

func TestDashboardAndSecurityHeaders(t *testing.T) {
	ts := newTestServer(t)

	status, headers, body := get(t, ts.URL+"/")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(string(body), "Tocsin") {
		t.Fatal("dashboard HTML missing title")
	}
	if got := headers.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	if got := headers.Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") {
		t.Errorf("CSP = %q", got)
	}
	if headers.Get("X-Request-Id") == "" {
		t.Error("missing X-Request-Id header")
	}
}

func TestSPAFallback(t *testing.T) {
	ts := newTestServer(t)

	status, _, body := get(t, ts.URL+"/nodes/web-1")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(string(body), "Tocsin") {
		t.Fatal("expected index.html fallback")
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	ts := newTestServer(t)

	status, _, body := get(t, ts.URL+"/api/v1/nope")
	if status != http.StatusNotFound {
		t.Fatalf("status = %d", status)
	}
	if !strings.Contains(string(body), `"error":"not found"`) {
		t.Fatalf("body = %s", body)
	}
}

func TestEventsStreamsFleetSnapshot(t *testing.T) {
	e := newEnv(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.ts.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content type = %q", ct)
	}

	reader := bufio.NewReader(resp.Body)
	var event, data string
	for i := 0; i < 20; i++ {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read event: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		case line == "" && data != "":
			if event != "nodes" {
				t.Fatalf("event = %q, want nodes", event)
			}
			var payload struct {
				Nodes []json.RawMessage `json:"nodes"`
			}
			if err := json.Unmarshal([]byte(data), &payload); err != nil {
				t.Fatalf("bad event data %q: %v", data, err)
			}
			return
		}
	}
	t.Fatal("no complete SSE event received")
}
