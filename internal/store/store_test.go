package store_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func TestMigrateIsIdempotent(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "tocsin.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := st.Migrate(ctx); err != nil {
			t.Fatalf("Migrate pass %d: %v", i+1, err)
		}
	}

	version, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if version != "0007_alert_delivery" {
		t.Fatalf("schema version = %q, want 0007_alert_delivery", version)
	}

	var tables int
	if err := st.DB().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master
		 WHERE type = 'table' AND name IN ('nodes', 'samples', 'disk_samples')`,
	).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 3 {
		t.Fatalf("found %d expected tables, want 3", tables)
	}
}

func TestNodeInsertAndConstraints(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "tocsin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	_, err = st.DB().ExecContext(ctx,
		`INSERT INTO nodes(id, name, token_hash, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?)`,
		"node-1", "web-1", []byte("hash"), now, now,
	)
	if err != nil {
		t.Fatalf("insert node: %v", err)
	}

	if _, err := st.DB().ExecContext(ctx,
		`INSERT INTO nodes(id, name, token_hash, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?)`,
		"node-2", "web-1", []byte("hash"), now, now,
	); err == nil {
		t.Fatal("expected unique name constraint to reject duplicate")
	}

	if _, err := st.DB().ExecContext(ctx,
		`INSERT INTO nodes(id, name, token_hash, status, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?)`,
		"node-3", "web-3", []byte("hash"), "bogus", now, now,
	); err == nil {
		t.Fatal("expected status check constraint to reject bogus status")
	}
}

func TestPing(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "tocsin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := st.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}
