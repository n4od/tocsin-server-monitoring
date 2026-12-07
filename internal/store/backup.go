package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Info summarises a Tocsin database for `tocsin check` and restore
// verification.
type Info struct {
	Path          string
	SchemaVersion string
	Nodes         int64
	Samples       int64
	Integrity     string
}

// BackupTo writes a consistent snapshot of the database to dest.
//
// VACUUM INTO takes a read transaction, so the snapshot is safe while the hub
// is running and does not depend on the WAL files being copied in step. The
// snapshot is written to a temporary file in the destination directory and
// renamed into place, so a failed backup never leaves a truncated database
// under the requested name.
func (s *Store) BackupTo(ctx context.Context, dest string) error {
	abs, err := filepath.Abs(dest)
	if err != nil {
		return fmt.Errorf("resolve backup path: %w", err)
	}
	if _, err := os.Stat(abs); err == nil {
		return fmt.Errorf("backup destination %s already exists", abs)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat backup destination: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}

	tmp := fmt.Sprintf("%s.tmp-%d", abs, time.Now().UnixNano())
	// VACUUM INTO takes an expression, so the destination can be bound.
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, tmp); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write backup: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("set backup permissions: %w", err)
	}
	if err := syncFile(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, abs); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("install backup: %w", err)
	}
	if err := syncDir(filepath.Dir(abs)); err != nil {
		return err
	}
	return nil
}

// RestoreFile replaces dst with a validated copy of src. It refuses to touch a
// database that appears to be open (a live WAL leaves -wal/-shm next to it),
// so operators must stop the hub first.
func RestoreFile(ctx context.Context, src, dst string) error {
	if _, err := Inspect(ctx, src); err != nil {
		return fmt.Errorf("backup is not usable: %w", err)
	}

	abs, err := filepath.Abs(dst)
	if err != nil {
		return fmt.Errorf("resolve database path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	if walInUse(abs) {
		return fmt.Errorf("database %s appears to be in use; stop the hub before restoring", abs)
	}

	tmp := fmt.Sprintf("%s.restore-%d", abs, time.Now().UnixNano())
	if err := copyFile(src, tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("stage restore: %w", err)
	}
	if err := syncFile(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, abs); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("install restored database: %w", err)
	}
	removeWAL(abs)
	if err := syncDir(filepath.Dir(abs)); err != nil {
		return err
	}
	return nil
}

// Inspect opens path read-only and reports its schema version, row counts and
// integrity check result. It never creates or modifies the database.
func Inspect(ctx context.Context, path string) (*Info, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	if _, err := os.Stat(abs); err != nil {
		return nil, err
	}

	u := url.URL{Scheme: "file", Path: abs}
	q := u.Query()
	q.Add("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()

	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	info := &Info{Path: abs}
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&info.Integrity); err != nil {
		return nil, fmt.Errorf("integrity check: %w", err)
	}
	if !strings.EqualFold(info.Integrity, "ok") {
		return info, fmt.Errorf("integrity check failed: %s", info.Integrity)
	}

	var hasMigrations int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`,
	).Scan(&hasMigrations); err != nil {
		return nil, fmt.Errorf("inspect schema: %w", err)
	}
	if hasMigrations == 0 {
		return nil, errors.New("not a tocsin database (schema_migrations is missing)")
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(version), '') FROM schema_migrations`,
	).Scan(&info.SchemaVersion); err != nil {
		return nil, fmt.Errorf("read schema version: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(1) FROM nodes`).Scan(&info.Nodes); err != nil {
		return nil, fmt.Errorf("count nodes: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(1) FROM samples`).Scan(&info.Samples); err != nil {
		return nil, fmt.Errorf("count samples: %w", err)
	}
	return info, nil
}

// appliedVersions returns the migration versions recorded in the database, or
// nil when the schema_migrations table does not exist yet.
func (s *Store) appliedVersions(ctx context.Context) ([]string, error) {
	var exists int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`,
	).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var versions []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		versions = append(versions, v)
	}
	return versions, rows.Err()
}

// preMigrationBackup snapshots the database before pending migrations run.
// Snapshots live in <data-dir>/backups and only the newest five are kept.
func (s *Store) preMigrationBackup(ctx context.Context, from, to string) (string, error) {
	dir := filepath.Join(filepath.Dir(s.path), "backups")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("create backup directory: %w", err)
	}
	name := fmt.Sprintf("pre-migration-%s_to_%s-%s.db",
		sanitizeVersion(from), sanitizeVersion(to),
		time.Now().UTC().Format("20060102T150405Z"))
	dest := filepath.Join(dir, name)
	if err := s.BackupTo(ctx, dest); err != nil {
		return "", err
	}
	if err := pruneBackups(dir, "pre-migration-", 5); err != nil {
		return dest, err
	}
	return dest, nil
}

func sanitizeVersion(v string) string {
	if v == "" {
		return "empty"
	}
	return strings.NewReplacer("/", "-", "\\", "-", " ", "-").Replace(v)
}

// pruneBackups removes the oldest files with prefix beyond keep.
func pruneBackups(dir, prefix string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("list backups: %w", err)
	}
	type backup struct {
		name    string
		modTime time.Time
	}
	var files []backup
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return fmt.Errorf("stat backup %s: %w", e.Name(), err)
		}
		files = append(files, backup{name: e.Name(), modTime: info.ModTime()})
	}
	if len(files) <= keep {
		return nil
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, f := range files[:len(files)-keep] {
		if err := os.Remove(filepath.Join(dir, f.name)); err != nil {
			return fmt.Errorf("remove old backup %s: %w", f.name, err)
		}
	}
	return nil
}

func walInUse(dbPath string) bool {
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dbPath + suffix); err == nil {
			return true
		}
	}
	return false
}

func removeWAL(dbPath string) {
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func syncFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("sync %s: %w", path, err)
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", path, err)
	}
	return nil
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("sync directory %s: %w", path, err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync directory %s: %w", path, err)
	}
	return nil
}
