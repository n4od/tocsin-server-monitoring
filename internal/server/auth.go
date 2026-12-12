package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/auth"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

const (
	sessionCookieName = "tocsin_session"
	maxAuthBodyBytes  = 64 << 10
	totpPendingPrefix = "auth.totp_pending."
	totpPendingTTL    = 10 * time.Minute
	totpIssuer        = "Tocsin"
)

type sessionContextKey struct{}

// authSession returns the authenticated session stored by requireAuth.
func authSession(r *http.Request) *store.Session {
	sess, _ := r.Context().Value(sessionContextKey{}).(*store.Session)
	return sess
}

func authUser(r *http.Request) *store.User {
	user, _ := r.Context().Value(userContextKey{}).(*store.User)
	return user
}

type userContextKey struct{}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	users, err := s.store.CountUsers(r.Context())
	if err != nil {
		s.log.Error("auth status: count users", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read auth state"})
		return
	}

	resp := map[string]any{
		"authenticated":       false,
		"setup_required":      users == 0,
		"bootstrap_available": users == 0 && auth.BootstrapAvailable(r.Context(), s.store, s.cfg.Auth.BootstrapTTL.Duration()),
	}

	sess, user, err := s.sessionFromRequest(r)
	if err == nil {
		resp["authenticated"] = true
		resp["csrf_token"] = sess.CSRFToken
		resp["user"] = userPayload(user)
	} else if !errors.Is(err, store.ErrNotFound) {
		s.log.Error("auth status: session lookup", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read session"})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

type setupRequest struct {
	Token    string `json:"token"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleAuthSetup redeems the one-time journal token and creates the first
// administrator account, then signs that account in.
func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	users, err := s.store.CountUsers(r.Context())
	if err != nil {
		s.log.Error("setup: count users", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read auth state"})
		return
	}
	if users > 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this hub is already initialised"})
		return
	}

	var req setupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	username := strings.ToLower(strings.TrimSpace(req.Username))
	if !validUsername(username) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "username must be 3-32 characters: letters, digits, dot, dash or underscore"})
		return
	}
	if err := auth.ValidatePassword(req.Password); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	key := "setup|" + clientIP(r)
	if ok, retry := s.limiter.Check(key); !ok {
		s.audit(r, "", "auth.setup_locked", username, "setup rate limited", "")
		writeRetry(w, retry)
		return
	}
	if err := auth.ConsumeBootstrap(r.Context(), s.store, strings.TrimSpace(req.Token), s.cfg.Auth.BootstrapTTL.Duration()); err != nil {
		s.limiter.Fail(key)
		s.audit(r, username, "auth.setup_failed", username, "invalid setup token", "")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": auth.ErrInvalidBootstrap.Error()})
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.log.Error("setup: hash password", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create account"})
		return
	}
	user, err := s.store.CreateUser(r.Context(), username, hash)
	if err != nil {
		s.log.Error("setup: create user", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create account"})
		return
	}
	sess, err := s.startSession(r.Context(), w, r, user)
	if err != nil {
		s.log.Error("setup: create session", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create session"})
		return
	}
	s.audit(r, user.Username, "admin.bootstrap", user.Username, "first administrator created", clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{
		"user":       userPayload(user),
		"csrf_token": sess.CSRFToken,
	})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	TOTP     string `json:"totp"`
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	var req loginRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	username := strings.ToLower(strings.TrimSpace(req.Username))
	ip := clientIP(r)
	key := "login|" + ip + "|" + username
	// A second, per-address bucket prevents an attacker from rotating
	// usernames to get a fresh budget for each guess.
	ipKey := "login-ip|" + ip

	for _, k := range []string{key, ipKey} {
		if ok, retry := s.limiter.Check(k); !ok {
			s.audit(r, username, "auth.login_locked", username, "too many failed attempts", "")
			writeRetry(w, retry)
			return
		}
	}

	fail := func(reason string) {
		s.limiter.Fail(key)
		s.limiter.Fail(ipKey)
		s.audit(r, username, "auth.login_failed", username, reason, "")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid username or password"})
	}

	user, err := s.store.UserByUsername(r.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		// Spend comparable time so response latency does not reveal whether
		// the account exists.
		auth.VerifyDummy(req.Password)
		fail("unknown username")
		return
	}
	if err != nil {
		s.log.Error("login: find user", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not sign in"})
		return
	}

	ok, err := auth.VerifyPassword(user.PasswordHash, req.Password)
	if err != nil {
		s.log.Error("login: malformed password hash", "user", user.Username, "error", err)
		fail("malformed password hash")
		return
	}
	if !ok {
		fail("wrong password")
		return
	}

	if user.TOTPEnabled() {
		if strings.TrimSpace(req.TOTP) == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":        "enter the 6-digit code from your authenticator app",
				"mfa_required": true,
			})
			return
		}
		step, ok := auth.VerifyTOTP(user.TOTPSecret, req.TOTP, time.Now(), 1)
		if !ok {
			fail("wrong totp code")
			return
		}
		accepted, err := s.store.AcceptTOTPStep(r.Context(), user.ID, step)
		if err != nil {
			s.log.Error("login: record totp step", "user", user.Username, "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not sign in"})
			return
		}
		if !accepted {
			fail("replayed totp code")
			return
		}
	}

	// Rotate any session this browser already had before minting a new one.
	s.deleteCookieSession(r)
	sess, err := s.startSession(r.Context(), w, r, user)
	if err != nil {
		s.log.Error("login: create session", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not sign in"})
		return
	}
	if err := s.store.TouchLastLogin(r.Context(), user.ID); err != nil {
		s.log.Warn("login: touch last login", "error", err)
	}
	s.limiter.Reset(key)
	s.limiter.Reset(ipKey)
	s.audit(r, user.Username, "auth.login", user.Username, "signed in", clientIP(r))

	writeJSON(w, http.StatusOK, map[string]any{
		"user":       userPayload(user),
		"csrf_token": sess.CSRFToken,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	sess := authSession(r)
	user := authUser(r)
	if sess != nil {
		if err := s.store.DeleteSession(r.Context(), sess.ID); err != nil {
			s.log.Error("logout: delete session", "error", err)
		}
	}
	if user != nil {
		s.audit(r, user.Username, "auth.logout", user.Username, "signed out", clientIP(r))
	}
	s.clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

type passwordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) handlePasswordChange(w http.ResponseWriter, r *http.Request) {
	user := authUser(r)

	var req passwordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	key := "password|" + user.ID + "|" + clientIP(r)
	if ok, retry := s.limiter.Check(key); !ok {
		writeRetry(w, retry)
		return
	}
	ok, err := auth.VerifyPassword(user.PasswordHash, req.CurrentPassword)
	if err != nil || !ok {
		s.limiter.Fail(key)
		s.audit(r, user.Username, "account.password_failed", user.Username, "wrong current password", clientIP(r))
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "current password is incorrect"})
		return
	}
	if err := auth.ValidatePassword(req.NewPassword); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		s.log.Error("password change: hash", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update password"})
		return
	}
	if err := s.store.UpdateUserPassword(r.Context(), user.ID, hash); err != nil {
		s.log.Error("password change: update", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update password"})
		return
	}

	// Sign out every other browser, then rotate this session's token.
	if err := s.store.DeleteSessionsForUser(r.Context(), user.ID, ""); err != nil {
		s.log.Warn("password change: delete sessions", "error", err)
	}
	newSess, err := s.startSession(r.Context(), w, r, user)
	if err != nil {
		s.log.Error("password change: rotate session", "error", err)
		s.clearSessionCookie(w, r)
		writeJSON(w, http.StatusOK, map[string]any{"password_changed": true})
		return
	}
	s.limiter.Reset(key)
	s.audit(r, user.Username, "account.password_changed", user.Username, "password rotated", clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"password_changed": true,
		"csrf_token":       newSess.CSRFToken,
	})
}

func (s *Server) handleTOTPStart(w http.ResponseWriter, r *http.Request) {
	user := authUser(r)
	if user.TOTPEnabled() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "two-factor authentication is already enabled"})
		return
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		s.log.Error("totp start: generate secret", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start enrollment"})
		return
	}
	value := fmt.Sprintf("%s|%d", secret, time.Now().Unix())
	if err := s.store.SetSetting(r.Context(), totpPendingPrefix+user.ID, value); err != nil {
		s.log.Error("totp start: store pending secret", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start enrollment"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":      secret,
		"otpauth_url": auth.OTPAuthURL(totpIssuer, user.Username, secret),
		"issuer":      totpIssuer,
	})
}

type totpCodeRequest struct {
	Code string `json:"code"`
}

type totpDisableRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	user := authUser(r)
	if user.TOTPEnabled() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "two-factor authentication is already enabled"})
		return
	}
	var req totpCodeRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	key := totpPendingPrefix + user.ID
	pending, err := s.store.GetSetting(r.Context(), key)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "start enrollment again"})
		return
	}
	if err != nil {
		s.log.Error("totp enable: read pending secret", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not enable two-factor authentication"})
		return
	}
	secret, createdRaw, ok := strings.Cut(pending, "|")
	if !ok {
		_ = s.store.DeleteSetting(r.Context(), key)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "start enrollment again"})
		return
	}
	created, _ := strconv.ParseInt(createdRaw, 10, 64)
	if time.Since(time.Unix(created, 0)) > totpPendingTTL {
		_ = s.store.DeleteSetting(r.Context(), key)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "enrollment expired; start again"})
		return
	}

	step, ok := auth.VerifyTOTP(secret, req.Code, time.Now(), 1)
	if !ok {
		s.audit(r, user.Username, "account.totp_failed", user.Username, "wrong enrollment code", clientIP(r))
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that code is not valid"})
		return
	}
	if err := s.store.SetTOTPSecret(r.Context(), user.ID, secret, step); err != nil {
		s.log.Error("totp enable: store secret", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not enable two-factor authentication"})
		return
	}
	_ = s.store.DeleteSetting(r.Context(), key)
	s.audit(r, user.Username, "account.totp_enabled", user.Username, "two-factor enabled", clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"totp_enabled": true})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	user := authUser(r)
	if !user.TOTPEnabled() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "two-factor authentication is not enabled"})
		return
	}
	var req totpDisableRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ok, err := auth.VerifyPassword(user.PasswordHash, req.Password)
	if err != nil || !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "password is incorrect"})
		return
	}
	if _, ok := auth.VerifyTOTP(user.TOTPSecret, req.Code, time.Now(), 1); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that code is not valid"})
		return
	}
	if err := s.store.SetTOTPSecret(r.Context(), user.ID, "", 0); err != nil {
		s.log.Error("totp disable: update", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not disable two-factor authentication"})
		return
	}
	s.audit(r, user.Username, "account.totp_disabled", user.Username, "two-factor disabled", clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"totp_enabled": false})
}

// requireAuth resolves the session cookie and puts the session and user in
// the request context. API callers get JSON 401s; browsers receive the same
// response and the SPA shows its login screen.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, user, err := s.sessionFromRequest(r)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}
		if err != nil {
			s.log.Error("auth middleware: session lookup", "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not verify session"})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		ctx := context.WithValue(r.Context(), sessionContextKey{}, sess)
		ctx = context.WithValue(ctx, userContextKey{}, user)
		next(w, r.WithContext(ctx))
	}
}

// requireCSRF implements the synchronizer-token check for unsafe methods.
func (s *Server) requireCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := authSession(r)
		header := r.Header.Get("X-CSRF-Token")
		if sess == nil || header == "" ||
			subtle.ConstantTimeCompare([]byte(header), []byte(sess.CSRFToken)) != 1 {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "invalid or missing CSRF token"})
			return
		}
		next(w, r)
	}
}

// requireSameOrigin blocks cross-site form posts to unauthenticated endpoints
// such as login and setup. Requests without an Origin header (curl, agents)
// are allowed.
func (s *Server) requireSameOrigin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next(w, r)
			return
		}
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" ||
			(!strings.EqualFold(u.Host, r.Host) && !s.allowedHost(u.Host)) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request rejected"})
			return
		}
		next(w, r)
	}
}

func (s *Server) allowedHost(host string) bool {
	if strings.EqualFold(host, s.cfg.Listen) {
		return true
	}
	if hostOnly, _, err := net.SplitHostPort(s.cfg.Listen); err == nil && strings.EqualFold(host, hostOnly) {
		return true
	}
	if s.cfg.PublicURL != "" {
		if u, err := url.Parse(s.cfg.PublicURL); err == nil && strings.EqualFold(host, u.Host) {
			return true
		}
	}
	return false
}

func (s *Server) sessionFromRequest(r *http.Request) (*store.Session, *store.User, error) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return nil, nil, store.ErrNotFound
	}
	return s.store.SessionByTokenHash(r.Context(),
		auth.HashSessionToken(cookie.Value), time.Now().Unix())
}

func (s *Server) startSession(ctx context.Context, w http.ResponseWriter, r *http.Request, user *store.User) (*store.Session, error) {
	token, err := auth.NewSessionToken()
	if err != nil {
		return nil, err
	}
	csrf, err := auth.NewCSRFToken()
	if err != nil {
		return nil, err
	}
	ttl := s.cfg.Auth.SessionTTL.Duration()
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	expires := time.Now().Add(ttl)
	sess, err := s.store.CreateSession(ctx, user.ID, auth.HashSessionToken(token), csrf,
		expires.Unix(), clientIP(r), r.UserAgent())
	if err != nil {
		return nil, err
	}
	s.setSessionCookie(w, r, token, ttl)
	return sess, nil
}

func (s *Server) deleteCookieSession(r *http.Request) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return
	}
	sess, _, err := s.store.SessionByTokenHash(r.Context(),
		auth.HashSessionToken(cookie.Value), time.Now().Unix())
	if err == nil && sess != nil {
		_ = s.store.DeleteSession(r.Context(), sess.ID)
	}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// secureRequest reports whether the browser reached us over TLS, including a
// TLS-terminating proxy that forwards X-Forwarded-Proto.
func (s *Server) secureRequest(r *http.Request) bool {
	if s.cfg.TLS.Enabled || r.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func userPayload(u *store.User) map[string]any {
	return map[string]any{
		"id":            u.ID,
		"username":      u.Username,
		"totp_enabled":  u.TOTPEnabled(),
		"created_at":    u.CreatedAt,
		"last_login_at": u.LastLoginAt,
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || (!peer.IsLoopback() && !peer.IsPrivate()) {
		return host
	}
	// Behind a local reverse proxy (Caddy, nginx, a Docker bridge) the direct
	// peer is loopback or private, so trust the first forwarded hop. Direct
	// public clients cannot spoof this because their peer address is public.
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if ip, err := netip.ParseAddr(strings.TrimSpace(first)); err == nil {
			return ip.Unmap().String()
		}
	}
	if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); real != "" {
		if ip, err := netip.ParseAddr(real); err == nil {
			return ip.Unmap().String()
		}
	}
	return host
}

func writeRetry(w http.ResponseWriter, d time.Duration) {
	secs := int(d.Seconds())
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error":       "too many attempts; try again later",
		"retry_after": secs,
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxAuthBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large"})
			return false
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unexpected data after JSON body"})
		return false
	}
	return true
}

func (s *Server) audit(r *http.Request, actor, action, target, detail, ip string) {
	if ip == "" {
		ip = clientIP(r)
	}
	if err := s.store.Audit(r.Context(), actor, action, target, detail, ip); err != nil {
		s.log.Warn("audit write failed", "action", action, "error", err)
	}
}
