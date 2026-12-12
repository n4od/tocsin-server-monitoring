package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func TestBackupRestoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if err := run([]string{"node", "add", "--data-dir", dir, "web-1"}); err != nil {
		t.Fatalf("node add: %v", err)
	}
	if err := run([]string{"check", "--data-dir", dir}); err != nil {
		t.Fatalf("check: %v", err)
	}

	backup := filepath.Join(t.TempDir(), "snapshot.db")
	if err := run([]string{"backup", "--data-dir", dir, "--out", backup}); err != nil {
		t.Fatalf("backup: %v", err)
	}

	if err := run([]string{"node", "remove", "--data-dir", dir, "web-1"}); err != nil {
		t.Fatalf("node remove: %v", err)
	}
	if err := run([]string{"restore", "--force", "--no-backup", "--data-dir", dir, backup}); err != nil {
		t.Fatalf("restore: %v", err)
	}

	st, err := store.Open(filepath.Join(dir, "tocsin.db"))
	if err != nil {
		t.Fatalf("open restored: %v", err)
	}
	defer st.Close()
	if _, err := st.NodeByName(context.Background(), "web-1"); err != nil {
		t.Fatalf("node missing after restore: %v", err)
	}
}

func TestRestoreRequiresForce(t *testing.T) {
	dir := t.TempDir()
	if err := run([]string{"node", "add", "--data-dir", dir, "web-1"}); err != nil {
		t.Fatalf("node add: %v", err)
	}
	backup := filepath.Join(t.TempDir(), "snapshot.db")
	if err := run([]string{"backup", "--data-dir", dir, "--out", backup}); err != nil {
		t.Fatalf("backup: %v", err)
	}
	if err := run([]string{"restore", "--data-dir", dir, backup}); err == nil {
		t.Fatal("expected restore without --force to fail")
	}
}
