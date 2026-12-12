package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
)

// spool is a bounded, crash-safe on-disk queue of samples waiting to be sent
// to the hub. One file per sample keeps writes atomic and avoids rewriting a
// large queue on every acknowledgement.
type spool struct {
	dir string
	max int

	mu    sync.Mutex
	names []string
}

type spoolEntry struct {
	Name   string
	Sample ingest.Sample
}

func openSpool(dir string, max int) (*spool, int, error) {
	if max < 1 {
		max = 1
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, 0, fmt.Errorf("create buffer directory: %w", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, fmt.Errorf("read buffer directory: %w", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	s := &spool{dir: dir, max: max, names: names}
	dropped := s.trimLocked()
	return s, dropped, nil
}

// Add persists one sample. It is called from the collection goroutine only,
// but is safe for concurrent use.
func (s *spool) Add(sample ingest.Sample) error {
	payload, err := json.Marshal(sample)
	if err != nil {
		return fmt.Errorf("encode buffered sample: %w", err)
	}

	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return fmt.Errorf("generate buffer suffix: %w", err)
	}
	name := fmt.Sprintf("%020d-%s.json", time.Now().UnixNano(), hex.EncodeToString(suffix[:]))
	final := filepath.Join(s.dir, name)
	tmp := filepath.Join(s.dir, ".tmp-"+name)

	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return fmt.Errorf("write buffered sample: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit buffered sample: %w", err)
	}

	s.mu.Lock()
	s.names = append(s.names, name)
	s.trimLocked()
	s.mu.Unlock()
	return nil
}

// Take returns up to n buffered entries without removing them. Entries whose
// files are unreadable are reported separately so the caller can discard them.
func (s *spool) Take(n int) (entries []spoolEntry, corrupt []string, err error) {
	s.mu.Lock()
	if n > len(s.names) {
		n = len(s.names)
	}
	names := append([]string(nil), s.names[:n]...)
	s.mu.Unlock()

	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(s.dir, name))
		if err != nil {
			corrupt = append(corrupt, name)
			continue
		}
		var sample ingest.Sample
		if err := json.Unmarshal(data, &sample); err != nil {
			corrupt = append(corrupt, name)
			continue
		}
		entries = append(entries, spoolEntry{Name: name, Sample: sample})
	}
	return entries, corrupt, nil
}

// Remove deletes acknowledged (or corrupt) entries.
func (s *spool) Remove(names []string) {
	if len(names) == 0 {
		return
	}
	remove := make(map[string]struct{}, len(names))
	for _, name := range names {
		remove[name] = struct{}{}
		_ = os.Remove(filepath.Join(s.dir, name))
	}

	s.mu.Lock()
	kept := s.names[:0]
	for _, name := range s.names {
		if _, drop := remove[name]; !drop {
			kept = append(kept, name)
		}
	}
	s.names = kept
	s.mu.Unlock()
}

// Len returns the number of buffered samples.
func (s *spool) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.names)
}

// trimLocked drops the oldest samples when the queue exceeds its bound.
func (s *spool) trimLocked() int {
	if len(s.names) <= s.max {
		return 0
	}
	drop := len(s.names) - s.max
	for _, name := range s.names[:drop] {
		_ = os.Remove(filepath.Join(s.dir, name))
	}
	s.names = append([]string(nil), s.names[drop:]...)
	return drop
}
