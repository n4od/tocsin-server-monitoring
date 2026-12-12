package store_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func openMigrated(t *testing.T) (*store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tocsin.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return st, path
}

func insertNode(t *testing.T, st *store.Store, id, name string) {
	t.Helper()
	now := time.Now().Unix()
	if _, err := st.DB().ExecContext(context.Background(),
		`INSERT INTO nodes(id, name, token_hash, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?)`,
		id, name, []byte("hash"), now, now,
	); err != nil {
		t.Fatalf("insert node: %v", err)
	}
}

func TestBackupToIsConsistentSnapshot(t *testing.T) {
	st, _ := openMigrated(t)
	insertNode(t, st, "node-1", "web-1")

	dest := filepath.Join(t.TempDir(), "nested", "backup.db")
	if err := st.BackupTo(context.Background(), dest); err != nil {
		t.Fatalf("BackupTo: %v", err)
	}

	info, err := store.Inspect(context.Background(), dest)
	if err != nil {
		t.Fatalf("Inspect backup: %v", err)
	}
	if info.SchemaVersion != "0007_alert_delivery" {
		t.Errorf("schema = %q, want 0007_alert_delivery", info.SchemaVersion)
	}
	if info.Nodes != 1 {
		t.Errorf("nodes = %d, want 1", info.Nodes)
	}
	if !strings.EqualFold(info.Integrity, "ok") {
		t.Errorf("integrity = %q, want ok", info.Integrity)
	}

	// The snapshot is a real database, independent of the live one.
	copyStore, err := store.Open(dest)
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer copyStore.Close()
	if _, err := copyStore.NodeByName(context.Background(), "web-1"); err != nil {
		t.Fatalf("node missing from backup: %v", err)
	}
}

func TestBackupToRefusesExistingDestination(t *testing.T) {
	st, _ := openMigrated(t)
	dest := filepath.Join(t.TempDir(), "backup.db")
	if err := os.WriteFile(dest, []byte("do not overwrite"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.BackupTo(context.Background(), dest); err == nil {
		t.Fatal("expected backup to refuse an existing destination")
	}
	body, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "do not overwrite" {
		t.Fatalf("existing file was modified: %q", body)
	}
}

func TestRestoreFileReproducesData(t *testing.T) {
	st, dbPath := openMigrated(t)
	insertNode(t, st, "node-1", "web-1")

	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := st.BackupTo(context.Background(), backup); err != nil {
		t.Fatalf("BackupTo: %v", err)
	}

	// Damage the live database after the snapshot.
	if _, err := st.DB().ExecContext(context.Background(),
		`DELETE FROM nodes WHERE id = ?`, "node-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.NodeByName(context.Background(), "web-1"); err == nil {
		t.Fatal("node should be gone before restore")
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	if err := store.RestoreFile(context.Background(), backup, dbPath); err != nil {
		t.Fatalf("RestoreFile: %v", err)
	}

	restored, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open restored: %v", err)
	}
	defer restored.Close()
	if err := restored.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate restored: %v", err)
	}
	if _, err := restored.NodeByName(context.Background(), "web-1"); err != nil {
		t.Fatalf("node missing after restore: %v", err)
	}
}

func TestRestoreFileRejectsInvalidBackup(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "backup.db")
	if err := os.WriteFile(src, []byte("not sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "tocsin.db")
	if err := store.RestoreFile(context.Background(), src, dst); err == nil {
		t.Fatal("expected invalid backup to be rejected")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("destination should not exist after failed restore: %v", err)
	}
}

func TestInspectRejectsNonTocsinDatabase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "other.db")
	// A valid SQLite database without the Tocsin schema.
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`CREATE TABLE unrelated(x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Inspect(context.Background(), path); err == nil {
		t.Fatal("expected a database without schema_migrations to be rejected")
	}
}

func TestInspectWhileDatabaseOpen(t *testing.T) {
	st, path := openMigrated(t)
	insertNode(t, st, "node-1", "web-1")

	info, err := store.Inspect(context.Background(), path)
	if err != nil {
		t.Fatalf("Inspect while open: %v", err)
	}
	if info.Nodes != 1 {
		t.Fatalf("nodes = %d, want 1", info.Nodes)
	}
}

func TestInspectRejectsTruncatedDatabase(t *testing.T) {
	st, _ := openMigrated(t)
	insertNode(t, st, "node-1", "web-1")
	backup := filepath.Join(t.TempDir(), "truncated.db")
	if err := st.BackupTo(context.Background(), backup); err != nil {
		t.Fatalf("BackupTo: %v", err)
	}
	info, err := os.Stat(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(backup, info.Size()/2); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Inspect(context.Background(), backup); err == nil {
		t.Fatal("expected a truncated database to fail the integrity check")
	}
}

func TestMigrateRejectsNewerSchema(t *testing.T) {
	st, _ := openMigrated(t)
	if _, err := st.DB().ExecContext(context.Background(),
		`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`,
		"9999_from_the_future", time.Now().Unix(),
	); err != nil {
		t.Fatal(err)
	}
	err := st.Migrate(context.Background())
	if err == nil {
		t.Fatal("expected Migrate to reject a newer schema")
	}
	if !strings.Contains(err.Error(), "newer than this binary") {
		t.Fatalf("unexpected error: %v", err)
	}
}
