package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/auth"
	"github.com/n4od/tocsin-server-monitoring/internal/config"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func TestSetupIsOneShotAndCreatesSession(t *testing.T) {
	e := newBareEnv(t)

	status, _, _ := e.request(t, http.MethodPost, "/api/v1/auth/setup", map[string]any{
		"token": "setup_wrong", "username": "admin", "password": "correct-horse-battery",
	}, false)
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong setup token status = %d", status)
	}

	status, headers, body := e.request(t, http.MethodPost, "/api/v1/auth/setup", map[string]any{
		"token": e.setupToken, "username": "Admin", "password": "correct-horse-battery",
	}, false)
	if status != http.StatusCreated {
		t.Fatalf("setup status = %d, body = %s", status, body)
	}
	setCookie := strings.Join(headers.Values("Set-Cookie"), "\n")
	if !strings.Contains(setCookie, "tocsin_session=") ||
		!strings.Contains(setCookie, "HttpOnly") ||
		!strings.Contains(setCookie, "SameSite=Lax") {
		t.Fatalf("session cookie = %q", setCookie)
	}

	var resp struct {
		CSRFToken string `json:"csrf_token"`
		User      struct {
			Username string `json:"username"`
		} `json:"user"`
	}
	decode(t, body, &resp)
	if resp.CSRFToken == "" || resp.User.Username != "admin" {
		t.Fatalf("setup response = %+v", resp)
	}
	e.csrf = resp.CSRFToken

	status, _, _ = e.request(t, http.MethodPost, "/api/v1/auth/setup", map[string]any{
		"token": e.setupToken, "username": "other", "password": "another-good-password",
	}, false)
	if status != http.StatusConflict {
		t.Fatalf("second setup status = %d", status)
	}

	status, _, body = e.get(t, "/api/v1/auth/status")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	var state struct {
		Authenticated bool   `json:"authenticated"`
		SetupRequired bool   `json:"setup_required"`
		CSRFToken     string `json:"csrf_token"`
	}
	decode(t, body, &state)
	if !state.Authenticated || state.SetupRequired || state.CSRFToken != e.csrf {
		t.Fatalf("auth state = %+v", state)
	}

	entries, err := e.st.ListAudit(context.Background(), 20)
	if err != nil {
		t.Fatal(err)
	}
	if !hasAudit(entries, "admin.bootstrap") || !hasAudit(entries, "auth.setup_failed") {
		t.Fatalf("audit entries = %+v", entries)
	}
}

func TestProtectedEndpointsRequireSession(t *testing.T) {
	e := newBareEnv(t)

	for _, path := range []string{
		"/api/v1/nodes", "/api/v1/nodes/x", "/api/v1/nodes/x/series",
		"/api/v1/host", "/api/v1/events", "/api/v1/audit",
	} {
		status, _, _ := e.get(t, path)
		if status != http.StatusUnauthorized {
			t.Errorf("GET %s status = %d, want 401", path, status)
		}
	}
	if status, _, _ := e.get(t, "/"); status != http.StatusOK {
		t.Errorf("dashboard status = %d", status)
	}
	if status, _, _ := e.get(t, "/api/v1/meta"); status != http.StatusOK {
		t.Errorf("meta status = %d", status)
	}
	if status, _, _ := e.get(t, "/healthz"); status != http.StatusOK {
		t.Errorf("health status = %d", status)
	}
}

func TestLoginLogoutAndAudit(t *testing.T) {
	e := newEnv(t)

	status, _, _ := e.request(t, http.MethodPost, "/api/v1/auth/logout", nil, true)
	if status != http.StatusNoContent {
		t.Fatalf("logout status = %d", status)
	}
	status, _, body := e.get(t, "/api/v1/auth/status")
	var state struct {
		Authenticated bool `json:"authenticated"`
	}
	decode(t, body, &state)
	if status != http.StatusOK || state.Authenticated {
		t.Fatalf("state after logout = %+v", state)
	}
	if status, _, _ := e.get(t, "/api/v1/nodes"); status != http.StatusUnauthorized {
		t.Fatalf("nodes after logout = %d", status)
	}

	e.password = "wrong-password"
	status, _, _ = e.request(t, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": e.username, "password": e.password,
	}, false)
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong login status = %d", status)
	}

	e.password = "correct-horse-battery"
	e.login(t)
	if status, _, _ := e.get(t, "/api/v1/nodes"); status != http.StatusOK {
		t.Fatalf("nodes after login = %d", status)
	}

	entries, err := e.st.ListAudit(context.Background(), 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"auth.logout", "auth.login_failed", "auth.login"} {
		if !hasAudit(entries, want) {
			t.Errorf("missing audit action %q in %+v", want, entries)
		}
	}
}

func TestCSRFAndSameOrigin(t *testing.T) {
	e := newEnv(t)

	status, _, _ := e.request(t, http.MethodPost, "/api/v1/nodes",
		map[string]any{"name": "web-1"}, false)
	if status != http.StatusForbidden {
		t.Fatalf("missing csrf status = %d", status)
	}

	good := e.csrf
	e.csrf = "wrong"
	status, _, _ = e.request(t, http.MethodPost, "/api/v1/nodes",
		map[string]any{"name": "web-1"}, true)
	if status != http.StatusForbidden {
		t.Fatalf("wrong csrf status = %d", status)
	}
	e.csrf = good

	status, _, body := e.request(t, http.MethodPost, "/api/v1/nodes",
		map[string]any{"name": "web-1", "labels": map[string]string{"role": "web"}}, true)
	if status != http.StatusCreated {
		t.Fatalf("create node status = %d, body = %s", status, body)
	}

	// Cross-site posts are rejected before they reach login.
	req, err := http.NewRequest(http.MethodPost, e.ts.URL+"/api/v1/auth/login",
		strings.NewReader(`{"username":"admin","password":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin login status = %d", resp.StatusCode)
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t, func(cfg *config.Config) {
		cfg.Auth.LoginMaxAttempts = 3
	})
	_, _, _ = e.request(t, http.MethodPost, "/api/v1/auth/logout", nil, true)

	for i := 0; i < 3; i++ {
		status, _, _ := e.request(t, http.MethodPost, "/api/v1/auth/login", map[string]any{
			"username": e.username, "password": "wrong-password",
		}, false)
		if status != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d", i+1, status)
		}
	}
	status, headers, body := e.request(t, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": e.username, "password": e.password,
	}, false)
	if status != http.StatusTooManyRequests {
		t.Fatalf("locked login status = %d, body = %s", status, body)
	}
	if headers.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	entries, _ := e.st.ListAudit(context.Background(), 20)
	if !hasAudit(entries, "auth.login_locked") {
		t.Fatal("missing auth.login_locked audit entry")
	}
}

func TestTOTPEnrollmentAndLogin(t *testing.T) {
	e := newEnv(t)

	status, _, body := e.request(t, http.MethodPost, "/api/v1/auth/totp/start", nil, true)
	if status != http.StatusOK {
		t.Fatalf("totp start = %d, body = %s", status, body)
	}
	var start struct {
		Secret     string `json:"secret"`
		OTPAuthURL string `json:"otpauth_url"`
	}
	decode(t, body, &start)
	if start.Secret == "" || !strings.HasPrefix(start.OTPAuthURL, "otpauth://totp/") {
		t.Fatalf("totp start = %+v", start)
	}

	now := time.Now()
	// Enrol with the previous step so the current step is still fresh when
	// the test signs in immediately afterwards.
	code, err := auth.TOTPCode(start.Secret, now.Add(-auth.TOTPStep))
	if err != nil {
		t.Fatal(err)
	}
	status, _, body = e.request(t, http.MethodPost, "/api/v1/auth/totp/enable",
		map[string]any{"code": code}, true)
	if status != http.StatusOK {
		t.Fatalf("totp enable = %d, body = %s", status, body)
	}

	_, _, body = e.get(t, "/api/v1/auth/status")
	var state struct {
		User struct {
			TOTPEnabled bool `json:"totp_enabled"`
		} `json:"user"`
	}
	decode(t, body, &state)
	if !state.User.TOTPEnabled {
		t.Fatal("totp_enabled = false after enrollment")
	}

	_, _, _ = e.request(t, http.MethodPost, "/api/v1/auth/logout", nil, true)
	status, _, body = e.request(t, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": e.username, "password": e.password,
	}, false)
	if status != http.StatusUnauthorized {
		t.Fatalf("password-only login = %d, body = %s", status, body)
	}
	var mfa struct {
		MFARequired bool `json:"mfa_required"`
	}
	decode(t, body, &mfa)
	if !mfa.MFARequired {
		t.Fatalf("mfa_required missing: %s", body)
	}

	code, _ = auth.TOTPCode(start.Secret, time.Now())
	status, _, body = e.request(t, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": e.username, "password": e.password, "totp": code,
	}, false)
	if status != http.StatusOK {
		t.Fatalf("totp login = %d, body = %s", status, body)
	}
	var loggedIn struct {
		CSRFToken string `json:"csrf_token"`
	}
	decode(t, body, &loggedIn)
	e.csrf = loggedIn.CSRFToken

	_, _, _ = e.request(t, http.MethodPost, "/api/v1/auth/logout", nil, true)
	status, _, _ = e.request(t, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": e.username, "password": e.password, "totp": code,
	}, false)
	if status != http.StatusUnauthorized {
		t.Fatalf("replayed totp login = %d", status)
	}
}

func TestPasswordChangeRotatesSession(t *testing.T) {
	e := newEnv(t)
	oldCSRF := e.csrf

	status, _, _ := e.request(t, http.MethodPost, "/api/v1/auth/password", map[string]any{
		"current_password": "wrong", "new_password": "another-good-password",
	}, true)
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong current password status = %d", status)
	}

	status, _, body := e.request(t, http.MethodPost, "/api/v1/auth/password", map[string]any{
		"current_password": e.password, "new_password": "another-good-password",
	}, true)
	if status != http.StatusOK {
		t.Fatalf("password change = %d, body = %s", status, body)
	}
	var resp struct {
		CSRFToken string `json:"csrf_token"`
	}
	decode(t, body, &resp)
	if resp.CSRFToken == "" || resp.CSRFToken == oldCSRF {
		t.Fatalf("csrf did not rotate: %+v", resp)
	}
	e.csrf = resp.CSRFToken
	e.password = "another-good-password"

	if status, _, _ := e.get(t, "/api/v1/nodes"); status != http.StatusOK {
		t.Fatalf("session after rotation = %d", status)
	}
	if status, _, _ := e.request(t, http.MethodPost, "/api/v1/nodes",
		map[string]any{"name": "web-1"}, true); status != http.StatusCreated {
		t.Fatalf("new csrf create = %d", status)
	}
	e.csrf = oldCSRF
	status, _, _ = e.request(t, http.MethodPost, "/api/v1/nodes",
		map[string]any{"name": "web-2"}, true)
	if status != http.StatusForbidden {
		t.Fatalf("old csrf status = %d", status)
	}
	e.csrf = resp.CSRFToken

	_, _, _ = e.request(t, http.MethodPost, "/api/v1/auth/logout", nil, true)
	status, _, _ = e.request(t, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": e.username, "password": "correct-horse-battery",
	}, false)
	if status != http.StatusUnauthorized {
		t.Fatalf("old password login = %d", status)
	}
	status, _, _ = e.request(t, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": e.username, "password": "another-good-password",
	}, false)
	if status != http.StatusOK {
		t.Fatalf("new password login = %d", status)
	}
}

func TestExpiredSessionIsRejected(t *testing.T) {
	e := newEnv(t)
	if _, err := e.st.DB().Exec(`UPDATE sessions SET expires_at = ?`, time.Now().Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := e.get(t, "/api/v1/nodes"); status != http.StatusUnauthorized {
		t.Fatalf("expired session status = %d", status)
	}
	status, _, body := e.get(t, "/api/v1/auth/status")
	var state struct {
		Authenticated bool `json:"authenticated"`
	}
	decode(t, body, &state)
	if status != http.StatusOK || state.Authenticated {
		t.Fatalf("expired status = %+v", state)
	}
}

func TestNodeEnrollmentRotateAndDelete(t *testing.T) {
	e := newEnv(t)

	status, _, body := e.request(t, http.MethodPost, "/api/v1/nodes", map[string]any{
		"name": "web-1", "labels": map[string]string{"role": "web", "region": "eu"},
	}, true)
	if status != http.StatusCreated {
		t.Fatalf("create = %d, body = %s", status, body)
	}
	var created struct {
		Node struct {
			ID     string            `json:"id"`
			Name   string            `json:"name"`
			Labels map[string]string `json:"labels"`
		} `json:"node"`
		Token  string `json:"token"`
		Config string `json:"config"`
		HubURL string `json:"hub_url"`
	}
	decode(t, body, &created)
	if created.Node.Name != "web-1" || created.Node.ID == "" || created.Node.Labels["role"] != "web" {
		t.Fatalf("created = %+v", created)
	}
	if !auth.ValidToken(created.Token) {
		t.Fatalf("invalid token %q", created.Token)
	}
	if !strings.Contains(created.Config, "hub_url:") || !strings.Contains(created.Config, created.Token) {
		t.Fatalf("config snippet = %q", created.Config)
	}

	status, _, _ = e.request(t, http.MethodPost, "/api/v1/nodes",
		map[string]any{"name": "web-1"}, true)
	if status != http.StatusConflict {
		t.Fatalf("duplicate node = %d", status)
	}
	status, _, _ = e.request(t, http.MethodPost, "/api/v1/nodes",
		map[string]any{"name": "bad name"}, true)
	if status != http.StatusBadRequest {
		t.Fatalf("invalid node name = %d", status)
	}

	status, _, body = e.request(t, http.MethodPost, "/api/v1/nodes/web-1/token", nil, true)
	if status != http.StatusOK {
		t.Fatalf("rotate = %d, body = %s", status, body)
	}
	var rotated struct {
		Token string `json:"token"`
	}
	decode(t, body, &rotated)
	if rotated.Token == created.Token || !auth.ValidToken(rotated.Token) {
		t.Fatalf("rotated token = %q", rotated.Token)
	}
	if _, err := e.st.NodeByTokenHash(context.Background(), auth.HashToken(created.Token)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old token lookup = %v", err)
	}
	if _, err := e.st.NodeByTokenHash(context.Background(), auth.HashToken(rotated.Token)); err != nil {
		t.Fatalf("new token lookup = %v", err)
	}

	status, _, _ = e.request(t, http.MethodDelete, "/api/v1/nodes/web-1", nil, true)
	if status != http.StatusNoContent {
		t.Fatalf("delete = %d", status)
	}
	status, _, _ = e.get(t, "/api/v1/nodes/web-1")
	if status != http.StatusNotFound {
		t.Fatalf("get deleted node = %d", status)
	}

	status, _, body = e.get(t, "/api/v1/audit")
	if status != http.StatusOK {
		t.Fatalf("audit = %d", status)
	}
	var audit struct {
		Entries []store.AuditEntry `json:"entries"`
	}
	decode(t, body, &audit)
	for _, action := range []string{"node.created", "node.token_rotated", "node.removed"} {
		if !hasAudit(audit.Entries, action) {
			t.Errorf("missing %q in audit", action)
		}
	}
}

func TestAuthStatusShowsSetupRequired(t *testing.T) {
	e := newBareEnv(t)
	status, _, body := e.get(t, "/api/v1/auth/status")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	var state struct {
		Authenticated      bool `json:"authenticated"`
		SetupRequired      bool `json:"setup_required"`
		BootstrapAvailable bool `json:"bootstrap_available"`
	}
	if err := json.Unmarshal(body, &state); err != nil {
		t.Fatal(err)
	}
	if state.Authenticated || !state.SetupRequired || !state.BootstrapAvailable {
		t.Fatalf("state = %+v", state)
	}
}

func hasAudit(entries []store.AuditEntry, action string) bool {
	for _, e := range entries {
		if e.Action == action {
			return true
		}
	}
	return false
}
