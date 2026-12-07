package store_test

import (
	"context"
	"testing"
)

func TestWALPragmas(t *testing.T) {
	st, _ := openMigrated(t)

	var autocheckpoint int
	if err := st.DB().QueryRow(`PRAGMA wal_autocheckpoint`).Scan(&autocheckpoint); err != nil {
		t.Fatal(err)
	}
	if autocheckpoint != 1000 {
		t.Fatalf("wal_autocheckpoint = %d, want 1000", autocheckpoint)
	}

	var journalLimit int64
	if err := st.DB().QueryRow(`PRAGMA journal_size_limit`).Scan(&journalLimit); err != nil {
		t.Fatal(err)
	}
	if journalLimit != 16<<20 {
		t.Fatalf("journal_size_limit = %d, want %d", journalLimit, 16<<20)
	}
}

func TestCheckpoint(t *testing.T) {
	st, _ := openMigrated(t)
	insertNode(t, st, "node-1", "web-1")
	if err := st.Checkpoint(context.Background()); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
}
