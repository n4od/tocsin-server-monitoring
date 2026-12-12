package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

// Settings keys for the one-time first-run administrator token.
const (
	settingBootstrapHash = "auth.bootstrap_hash"
	settingBootstrapAt   = "auth.bootstrap_created_at"

	// BootstrapTokenPrefix makes the setup credential easy to recognise.
	BootstrapTokenPrefix = "setup_"
)

// ErrInvalidBootstrap is returned for a missing, expired or mismatched
// bootstrap token.
var ErrInvalidBootstrap = errors.New("invalid or expired setup token")

// EnsureBootstrap creates and returns a fresh one-time administrator token
// while no dashboard user exists. Every hub start rotates the token, so a
// token left in an old journal cannot be replayed. The raw token is returned
// only to the caller, which logs it to the service journal.
func EnsureBootstrap(ctx context.Context, st *store.Store) (string, bool, error) {
	users, err := st.CountUsers(ctx)
	if err != nil {
		return "", false, err
	}
	if users > 0 {
		if err := clearBootstrap(ctx, st); err != nil {
			return "", false, err
		}
		return "", false, nil
	}

	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", false, fmt.Errorf("generate bootstrap token: %w", err)
	}
	token := BootstrapTokenPrefix + base64.RawURLEncoding.EncodeToString(raw[:])

	now := time.Now()
	if err := st.SetSetting(ctx, settingBootstrapHash, hashHex(token)); err != nil {
		return "", false, err
	}
	if err := st.SetSetting(ctx, settingBootstrapAt, strconv.FormatInt(now.Unix(), 10)); err != nil {
		return "", false, err
	}
	return token, true, nil
}

// ConsumeBootstrap validates and burns the one-time setup token.
func ConsumeBootstrap(ctx context.Context, st *store.Store, token string, ttl time.Duration) error {
	raw, err := st.GetSetting(ctx, settingBootstrapHash)
	if errors.Is(err, store.ErrNotFound) {
		return ErrInvalidBootstrap
	}
	if err != nil {
		return err
	}
	createdRaw, err := st.GetSetting(ctx, settingBootstrapAt)
	if errors.Is(err, store.ErrNotFound) {
		return ErrInvalidBootstrap
	}
	if err != nil {
		return err
	}
	created, err := strconv.ParseInt(createdRaw, 10, 64)
	if err != nil {
		return ErrInvalidBootstrap
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	if time.Since(time.Unix(created, 0)) > ttl {
		_ = clearBootstrap(ctx, st)
		return ErrInvalidBootstrap
	}

	want, err := hex.DecodeString(raw)
	if err != nil {
		return ErrInvalidBootstrap
	}
	sum := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(sum[:], want) != 1 {
		return ErrInvalidBootstrap
	}
	return clearBootstrap(ctx, st)
}

// BootstrapAvailable reports whether an unexpired setup token is stored. It
// does not reveal the token.
func BootstrapAvailable(ctx context.Context, st *store.Store, ttl time.Duration) bool {
	createdRaw, err := st.GetSetting(ctx, settingBootstrapAt)
	if err != nil {
		return false
	}
	created, err := strconv.ParseInt(createdRaw, 10, 64)
	if err != nil {
		return false
	}
	if _, err := st.GetSetting(ctx, settingBootstrapHash); err != nil {
		return false
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return time.Since(time.Unix(created, 0)) <= ttl
}

func clearBootstrap(ctx context.Context, st *store.Store) error {
	if err := st.DeleteSetting(ctx, settingBootstrapHash); err != nil {
		return err
	}
	return st.DeleteSetting(ctx, settingBootstrapAt)
}

func hashHex(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
