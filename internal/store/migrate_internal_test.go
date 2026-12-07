package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPreMigrationBackupAndPrune(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "tocsin.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	backup, err := st.preMigrationBackup(ctx, "0007_alert_delivery", "0008_next")
	if err != nil {
		t.Fatalf("preMigrationBackup: %v", err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	if filepath.Dir(backup) != filepath.Join(dir, "backups") {
		t.Fatalf("backup dir = %s", filepath.Dir(backup))
	}

	// Add more snapshots than the retention limit and prune.
	backupDir := filepath.Join(dir, "backups")
	for i := 0; i < 8; i++ {
		name := filepath.Join(backupDir, fmt.Sprintf("pre-migration-2026010%dT000000Z.db", i+1))
		if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := pruneBackups(backupDir, "pre-migration-", 5); err != nil {
		t.Fatalf("pruneBackups: %v", err)
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 {
		t.Fatalf("kept %d backups, want 5", len(entries))
	}
}
