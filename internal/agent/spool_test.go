package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
)

func TestSpoolAddTakeRemove(t *testing.T) {
	dir := t.TempDir()
	s, dropped, err := openSpool(dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	if dropped != 0 {
		t.Fatalf("dropped = %d", dropped)
	}

	for i := 0; i < 3; i++ {
		if err := s.Add(ingest.Sample{TS: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	if s.Len() != 3 {
		t.Fatalf("len = %d, want 3", s.Len())
	}

	entries, corrupt, err := s.Take(2)
	if err != nil {
		t.Fatal(err)
	}
	if len(corrupt) != 0 {
		t.Fatalf("corrupt = %v", corrupt)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if entries[0].Sample.TS != 1 || entries[1].Sample.TS != 2 {
		t.Fatalf("unexpected order: %d, %d", entries[0].Sample.TS, entries[1].Sample.TS)
	}

	s.Remove([]string{entries[0].Name, entries[1].Name})
	if s.Len() != 1 {
		t.Fatalf("len after remove = %d, want 1", s.Len())
	}

	entries, _, _ = s.Take(10)
	if len(entries) != 1 || entries[0].Sample.TS != 3 {
		t.Fatalf("remaining = %+v", entries)
	}
}

func TestSpoolDropsOldestBeyondLimit(t *testing.T) {
	dir := t.TempDir()
	s, _, err := openSpool(dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := s.Add(ingest.Sample{TS: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	if s.Len() != 3 {
		t.Fatalf("len = %d, want 3", s.Len())
	}
	entries, _, _ := s.Take(10)
	if len(entries) != 3 {
		t.Fatalf("entries = %d", len(entries))
	}
	if entries[0].Sample.TS != 3 || entries[2].Sample.TS != 5 {
		t.Fatalf("unexpected entries: %d..%d", entries[0].Sample.TS, entries[2].Sample.TS)
	}
}

func TestSpoolReopensWithExistingEntriesAndTrims(t *testing.T) {
	dir := t.TempDir()
	s, _, err := openSpool(dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if err := s.Add(ingest.Sample{TS: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	if s.Len() != 4 {
		t.Fatalf("len = %d, want 4", s.Len())
	}

	reopened, dropped, err := openSpool(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	if dropped != 2 {
		t.Fatalf("dropped = %d, want 2", dropped)
	}
	if reopened.Len() != 2 {
		t.Fatalf("len = %d, want 2", reopened.Len())
	}
}

func TestSpoolDiscardsCorruptEntries(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "00000000000000000001-dead.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, _, err := openSpool(dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	entries, corrupt, err := reopened.Take(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %d", len(entries))
	}
	if len(corrupt) != 1 {
		t.Fatalf("corrupt = %v", corrupt)
	}
	reopened.Remove(corrupt)
	if reopened.Len() != 0 {
		t.Fatalf("len = %d", reopened.Len())
	}
}
