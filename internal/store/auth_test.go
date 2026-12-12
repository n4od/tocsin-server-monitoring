package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func newAuthStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tocsin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestUserAndSessionLifecycle(t *testing.T) {
	st := newAuthStore(t)
	ctx := context.Background()

	if n, err := st.CountUsers(ctx); err != nil || n != 0 {
		t.Fatalf("CountUsers = %d, %v", n, err)
	}
	user, err := st.CreateUser(ctx, "Admin", "hash-one")
	if err != nil {
		t.Fatal(err)
	}
	if user.Username != "admin" {
		t.Fatalf("username = %q", user.Username)
	}
	if _, err := st.CreateUser(ctx, "admin", "hash-two"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate user error = %v", err)
	}
	if n, _ := st.CountUsers(ctx); n != 1 {
		t.Fatalf("CountUsers = %d", n)
	}

	found, err := st.UserByUsername(ctx, "ADMIN")
	if err != nil || found.ID != user.ID {
		t.Fatalf("UserByUsername = %+v, %v", found, err)
	}
	if err := st.UpdateUserPassword(ctx, user.ID, "hash-three"); err != nil {
		t.Fatal(err)
	}
	found, _ = st.UserByID(ctx, user.ID)
	if found.PasswordHash != "hash-three" || found.PasswordSetAt == nil {
		t.Fatalf("password update not persisted: %+v", found)
	}
	if err := st.SetTOTPSecret(ctx, user.ID, "SECRET", 10); err != nil {
		t.Fatal(err)
	}
	found, _ = st.UserByID(ctx, user.ID)
	if !found.TOTPEnabled() || found.TOTPLastUsed != 10 {
		t.Fatalf("totp not persisted: %+v", found)
	}
	if ok, err := st.AcceptTOTPStep(ctx, user.ID, 10); err != nil || ok {
		t.Fatalf("replayed step accepted: ok=%v err=%v", ok, err)
	}
	if ok, err := st.AcceptTOTPStep(ctx, user.ID, 11); err != nil || !ok {
		t.Fatalf("new step rejected: ok=%v err=%v", ok, err)
	}
	if err := st.SetTOTPSecret(ctx, user.ID, "", 0); err != nil {
		t.Fatal(err)
	}
	found, _ = st.UserByID(ctx, user.ID)
	if found.TOTPEnabled() {
		t.Fatal("totp disable failed")
	}

	expires := time.Now().Add(time.Hour).Unix()
	tokenHash := []byte("session-hash")
	sess, err := st.CreateSession(ctx, user.ID, tokenHash, "csrf-token", expires, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	gotSess, gotUser, err := st.SessionByTokenHash(ctx, tokenHash, time.Now().Unix())
	if err != nil || gotSess.ID != sess.ID || gotUser.ID != user.ID {
		t.Fatalf("SessionByTokenHash = %+v, %+v, %v", gotSess, gotUser, err)
	}
	if gotSess.CSRFToken != "csrf-token" {
		t.Fatalf("csrf token = %q", gotSess.CSRFToken)
	}
	if _, _, err := st.SessionByTokenHash(ctx, tokenHash, time.Now().Add(2*time.Hour).Unix()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired session lookup = %v", err)
	}

	second, err := st.CreateSession(ctx, user.ID, []byte("session-hash-2"), "csrf-2", expires, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSessionsForUser(ctx, user.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.SessionByTokenHash(ctx, tokenHash, time.Now().Unix()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("kept session should be gone, err = %v", err)
	}
	if _, _, err := st.SessionByTokenHash(ctx, []byte("session-hash-2"), time.Now().Unix()); err != nil {
		t.Fatalf("kept session missing: %v", err)
	}
	if err := st.DeleteSession(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := st.DeleteExpiredSessions(ctx, time.Now().Unix()); err != nil || n != 0 {
		t.Fatalf("DeleteExpiredSessions = %d, %v", n, err)
	}
}

func TestSettingsAndAudit(t *testing.T) {
	st := newAuthStore(t)
	ctx := context.Background()

	if _, err := st.GetSetting(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing setting = %v", err)
	}
	if err := st.SetSetting(ctx, "k", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "k", "v2"); err != nil {
		t.Fatal(err)
	}
	if v, err := st.GetSetting(ctx, "k"); err != nil || v != "v2" {
		t.Fatalf("GetSetting = %q, %v", v, err)
	}
	if err := st.DeleteSetting(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSetting(ctx, "k"); err != nil {
		t.Fatalf("second delete: %v", err)
	}

	for _, action := range []string{"auth.login", "node.created"} {
		if err := st.Audit(ctx, "admin", action, "target", "detail", "127.0.0.1"); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := st.ListAudit(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Action != "node.created" {
		t.Fatalf("audit entries = %+v", entries)
	}
}
