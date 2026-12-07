package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// User is a dashboard account. Password and TOTP secrets never leave the
// store except through the fields below; they are tagged so a careless JSON
// encoder cannot leak them.
type User struct {
	ID            string `json:"id"`
	Username      string `json:"username"`
	PasswordHash  string `json:"-"`
	TOTPSecret    string `json:"-"`
	TOTPLastUsed  int64  `json:"-"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	LastLoginAt   *int64 `json:"last_login_at,omitempty"`
	PasswordSetAt *int64 `json:"-"`
}

// TOTPEnabled reports whether the account has a confirmed TOTP secret.
func (u *User) TOTPEnabled() bool { return strings.TrimSpace(u.TOTPSecret) != "" }

const userColumns = `id, username, password_hash, coalesce(totp_secret, ''),
	totp_last_used, created_at, updated_at, last_login_at, password_changed_at`

func scanUser(sc rowScanner) (*User, error) {
	var (
		u         User
		lastLogin sql.NullInt64
		changed   sql.NullInt64
	)
	if err := sc.Scan(
		&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecret, &u.TOTPLastUsed,
		&u.CreatedAt, &u.UpdatedAt, &lastLogin, &changed,
	); err != nil {
		return nil, err
	}
	if lastLogin.Valid {
		v := lastLogin.Int64
		u.LastLoginAt = &v
	}
	if changed.Valid {
		v := changed.Int64
		u.PasswordSetAt = &v
	}
	return &u, nil
}

// CountUsers returns the number of dashboard accounts.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return n, nil
}

// CreateUser creates a dashboard account. Usernames are normalised to lower
// case so login is not case-sensitive.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash string) (*User, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if username == "" {
		return nil, errors.New("username must not be empty")
	}
	if strings.TrimSpace(passwordHash) == "" {
		return nil, errors.New("password hash must not be empty")
	}

	now := time.Now().Unix()
	id, err := newID("u_")
	if err != nil {
		return nil, err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO users(id, username, password_hash, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?)`,
		id, username, passwordHash, now, now,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("user %q: %w", username, ErrConflict)
		}
		return nil, fmt.Errorf("create user: %w", err)
	}
	return &User{ID: id, Username: username, PasswordHash: passwordHash, CreatedAt: now, UpdatedAt: now}, nil
}

// UserByUsername looks up an account by normalised username.
func (s *Store) UserByUsername(ctx context.Context, username string) (*User, error) {
	return s.userWhere(ctx, `username = ?`, strings.ToLower(strings.TrimSpace(username)))
}

// UserByID looks up an account by id.
func (s *Store) UserByID(ctx context.Context, id string) (*User, error) {
	return s.userWhere(ctx, `id = ?`, id)
}

func (s *Store) userWhere(ctx context.Context, where string, arg any) (*User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE `+where+` LIMIT 1`, arg)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user: %w", err)
	}
	return u, nil
}

// UpdateUserPassword replaces the password hash.
func (s *Store) UpdateUserPassword(ctx context.Context, id, passwordHash string) error {
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, password_changed_at = ?, updated_at = ? WHERE id = ?`,
		passwordHash, now, now, id,
	)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetTOTPSecret enables, replaces or disables (empty secret) TOTP.
func (s *Store) SetTOTPSecret(ctx context.Context, id, secret string, lastUsed int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET totp_secret = NULLIF(?, ''), totp_last_used = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(secret), lastUsed, time.Now().Unix(), id,
	)
	if err != nil {
		return fmt.Errorf("set totp secret: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set totp secret: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// AcceptTOTPStep records a successful TOTP time step. It fails when the step
// was already used, which prevents replay within the validity window.
func (s *Store) AcceptTOTPStep(ctx context.Context, id string, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET totp_last_used = ?, updated_at = ?
		 WHERE id = ? AND totp_last_used < ?`,
		step, time.Now().Unix(), id, step,
	)
	if err != nil {
		return false, fmt.Errorf("record totp step: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("record totp step: %w", err)
	}
	return n > 0, nil
}

// TouchLastLogin records a successful sign-in.
func (s *Store) TouchLastLogin(ctx context.Context, id string) error {
	now := time.Now().Unix()
	if _, err := s.db.ExecContext(ctx,
		`UPDATE users SET last_login_at = ?, updated_at = ? WHERE id = ?`,
		now, now, id,
	); err != nil {
		return fmt.Errorf("update last login: %w", err)
	}
	return nil
}

// Session is a browser login. Only the SHA-256 hash of the cookie token is
// stored. CSRFToken is a synchronizer token returned to same-origin scripts
// and required on state-changing requests.
type Session struct {
	ID        string `json:"id"`
	UserID    string `json:"user_id"`
	TokenHash []byte `json:"-"`
	CSRFToken string `json:"csrf_token"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	IP        string `json:"ip,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
}

// CreateSession stores a new session and returns it.
func (s *Store) CreateSession(ctx context.Context, userID string, tokenHash []byte, csrfToken string, expiresAt int64, ip, userAgent string) (*Session, error) {
	if len(tokenHash) == 0 {
		return nil, errors.New("session token hash must not be empty")
	}
	if strings.TrimSpace(csrfToken) == "" {
		return nil, errors.New("csrf token must not be empty")
	}
	id, err := newID("s_")
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO sessions(id, user_id, token_hash, csrf_token, created_at, expires_at, ip, user_agent)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, tokenHash, csrfToken, now, expiresAt, ip, userAgent,
	)
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	return &Session{
		ID: id, UserID: userID, TokenHash: tokenHash, CSRFToken: csrfToken,
		CreatedAt: now, ExpiresAt: expiresAt, IP: ip, UserAgent: userAgent,
	}, nil
}

// SessionByTokenHash resolves a live session and its account.
func (s *Store) SessionByTokenHash(ctx context.Context, tokenHash []byte, now int64) (*Session, *User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT s.id, s.user_id, s.token_hash, s.csrf_token, s.created_at, s.expires_at,
		        s.ip, s.user_agent,
		        u.id, u.username, u.password_hash, coalesce(u.totp_secret, ''),
		        u.totp_last_used, u.created_at, u.updated_at, u.last_login_at,
		        u.password_changed_at
		 FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash, now,
	)
	var (
		sess      Session
		u         User
		lastLogin sql.NullInt64
		changed   sql.NullInt64
	)
	err := row.Scan(
		&sess.ID, &sess.UserID, &sess.TokenHash, &sess.CSRFToken, &sess.CreatedAt, &sess.ExpiresAt,
		&sess.IP, &sess.UserAgent,
		&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecret,
		&u.TOTPLastUsed, &u.CreatedAt, &u.UpdatedAt, &lastLogin, &changed,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("find session: %w", err)
	}
	if lastLogin.Valid {
		v := lastLogin.Int64
		u.LastLoginAt = &v
	}
	if changed.Valid {
		v := changed.Int64
		u.PasswordSetAt = &v
	}
	return &sess, &u, nil
}

// DeleteSession removes one session.
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteSessionsForUser removes every session for a user, optionally keeping
// one (the caller's current session).
func (s *Store) DeleteSessionsForUser(ctx context.Context, userID, keepID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM sessions WHERE user_id = ? AND id <> ?`, userID, keepID)
	if err != nil {
		return fmt.Errorf("delete user sessions: %w", err)
	}
	return nil
}

// DeleteExpiredSessions prunes sessions that ended before the given unix time.
func (s *Store) DeleteExpiredSessions(ctx context.Context, before int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, before)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return n, nil
}

// AuditEntry is one row of the append-only operator audit log.
type AuditEntry struct {
	ID        int64  `json:"id"`
	CreatedAt int64  `json:"created_at"`
	Actor     string `json:"actor"`
	Action    string `json:"action"`
	Target    string `json:"target,omitempty"`
	Detail    string `json:"detail,omitempty"`
	IP        string `json:"ip,omitempty"`
}

// Audit appends an entry. Auditing must never break the caller's request, so
// errors are returned for the caller to log rather than abort the action.
func (s *Store) Audit(ctx context.Context, actor, action, target, detail, ip string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO audit_log(created_at, actor, action, target, detail, ip)
		 VALUES(?, ?, ?, ?, ?, ?)`,
		time.Now().Unix(), actor, action, target, detail, ip,
	)
	if err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}
	return nil
}

// ListAudit returns the most recent audit entries, newest first.
func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, created_at, actor, action, target, detail, ip
		 FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var entries []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.Actor, &e.Action, &e.Target, &e.Detail, &e.IP); err != nil {
			return nil, fmt.Errorf("scan audit: %w", err)
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit: %w", err)
	}
	return entries, nil
}

func newID(prefix string) (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return prefix + hex.EncodeToString(raw[:]), nil
}
