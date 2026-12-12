package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

const maintenanceTimeout = 10 * time.Minute

// backupCommand implements "tocsin backup".
func backupCommand(args []string) error {
	fs := flag.NewFlagSet("tocsin backup", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	common := &commonFlags{}
	common.register(fs)
	var out string
	fs.StringVar(&out, "out", "", "backup file (default: <data-dir>/backups/tocsin-<timestamp>.db)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	cfg, err := common.load()
	if err != nil {
		return err
	}
	if _, err := os.Stat(cfg.DBPath()); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no database at %s", cfg.DBPath())
		}
		return err
	}
	if out == "" {
		out = filepath.Join(cfg.DataDir, "backups",
			"tocsin-"+time.Now().UTC().Format("20060102T150405Z")+".db")
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), maintenanceTimeout)
	defer cancel()

	schema, err := st.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	if schema == "" {
		return fmt.Errorf("database %s has no schema; start the hub once before backing up", cfg.DBPath())
	}
	if err := st.BackupTo(ctx, out); err != nil {
		return err
	}

	info, err := store.Inspect(ctx, out)
	if err != nil {
		return fmt.Errorf("verify backup: %w", err)
	}
	abs, _ := filepath.Abs(out)
	fmt.Printf("Backup written: %s\n", abs)
	fmt.Printf("  schema:    %s\n", info.SchemaVersion)
	fmt.Printf("  nodes:     %d\n", info.Nodes)
	fmt.Printf("  samples:   %d\n", info.Samples)
	fmt.Printf("  integrity: %s\n", info.Integrity)
	return nil
}

// restoreCommand implements "tocsin restore".
func restoreCommand(args []string) error {
	fs := flag.NewFlagSet("tocsin restore", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	common := &commonFlags{}
	common.register(fs)
	var force, noBackup bool
	fs.BoolVar(&force, "force", false, "replace an existing database")
	fs.BoolVar(&noBackup, "no-backup", false, "do not snapshot the database being replaced")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: tocsin restore [--force] [--no-backup] FILE")
	}
	src := fs.Arg(0)

	cfg, err := common.load()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), maintenanceTimeout)
	defer cancel()

	candidate, err := store.Inspect(ctx, src)
	if err != nil {
		return fmt.Errorf("backup is not usable: %w", err)
	}

	dbPath := cfg.DBPath()
	exists := false
	if _, err := os.Stat(dbPath); err == nil {
		exists = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if exists && !force {
		return fmt.Errorf("database %s already exists; stop the hub and pass --force to replace it", dbPath)
	}

	if exists && !noBackup {
		backupDir := filepath.Join(cfg.DataDir, "backups")
		backup := filepath.Join(backupDir,
			"pre-restore-"+time.Now().UTC().Format("20060102T150405Z")+".db")
		if err := snapshotCurrent(ctx, dbPath, backup); err != nil {
			return fmt.Errorf("snapshot current database before restore (use --no-backup to skip): %w", err)
		}
		fmt.Printf("Current database saved: %s\n", backup)
	}

	if err := store.RestoreFile(ctx, src, dbPath); err != nil {
		return err
	}

	restored, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = restored.Close() }()
	if err := restored.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate restored database: %w", err)
	}
	info, err := store.Inspect(ctx, dbPath)
	if err != nil {
		return fmt.Errorf("verify restored database: %w", err)
	}
	fmt.Printf("Restored %s\n", dbPath)
	fmt.Printf("  schema:    %s (backup had %s)\n", info.SchemaVersion, candidate.SchemaVersion)
	fmt.Printf("  nodes:     %d\n", info.Nodes)
	fmt.Printf("  samples:   %d\n", info.Samples)
	fmt.Printf("  integrity: %s\n", info.Integrity)
	fmt.Println("Start the hub again to serve the restored data.")
	return nil
}

func snapshotCurrent(ctx context.Context, dbPath, dest string) error {
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	return st.BackupTo(ctx, dest)
}

// checkCommand implements "tocsin check".
func checkCommand(args []string) error {
	fs := flag.NewFlagSet("tocsin check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	common := &commonFlags{}
	common.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	cfg, err := common.load()
	if err != nil {
		return err
	}
	if _, err := os.Stat(cfg.DBPath()); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no database at %s", cfg.DBPath())
		}
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), maintenanceTimeout)
	defer cancel()

	info, err := store.Inspect(ctx, cfg.DBPath())
	if err != nil {
		return err
	}
	fmt.Printf("Database:  %s\n", info.Path)
	fmt.Printf("Schema:    %s\n", info.SchemaVersion)
	fmt.Printf("Integrity: %s\n", info.Integrity)
	fmt.Printf("Nodes:     %d\n", info.Nodes)
	fmt.Printf("Samples:   %d\n", info.Samples)
	return nil
}
