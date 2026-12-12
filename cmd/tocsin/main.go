// Command tocsin is a lightweight, self-hosted server monitoring hub and agent.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/agent"
	"github.com/n4od/tocsin-server-monitoring/internal/alerts"
	"github.com/n4od/tocsin-server-monitoring/internal/auth"
	"github.com/n4od/tocsin-server-monitoring/internal/config"
	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
	"github.com/n4od/tocsin-server-monitoring/internal/logging"
	"github.com/n4od/tocsin-server-monitoring/internal/maintenance"
	"github.com/n4od/tocsin-server-monitoring/internal/server"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
	"github.com/n4od/tocsin-server-monitoring/internal/version"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "tocsin:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		printUsage(os.Stdout)
		return nil
	}

	switch args[0] {
	case "hub":
		return serve(config.ModeHub, args[1:])
	case "agent":
		return serve(config.ModeAgent, args[1:])
	case "all-in-one", "serve":
		return serve(config.ModeAllInOne, args[1:])
	case "run":
		return serve("", args[1:])
	case "health":
		return health(args[1:])
	case "node":
		return nodeCommand(args[1:])
	case "backup":
		return backupCommand(args[1:])
	case "restore":
		return restoreCommand(args[1:])
	case "check":
		return checkCommand(args[1:])
	case "version", "--version", "-v":
		fmt.Println(version.String())
		return nil
	case "help", "--help", "-h":
		printUsage(os.Stdout)
		return nil
	default:
		return fmt.Errorf("unknown command %q (run \"tocsin help\" for usage)", args[0])
	}
}

func printUsage(w *os.File) {
	fmt.Fprint(w, `Tocsin — lightweight server monitoring.

Usage:
  tocsin <command> [flags]

Commands:
  hub           Run the monitoring hub (API, UI, storage, alerts)
  agent         Run a collector that reports to a hub
  all-in-one    Run hub and local collector in one process
  run           Run using the mode from the config file (used by systemd)
  node          Manage monitored nodes and agent tokens
  backup        Write a consistent snapshot of the database
  restore       Replace the database from a backup (stop the hub first)
  check         Verify database integrity and print row counts
  health        Probe the local /healthz endpoint (exit 0 when healthy)
  version       Print build information
  help          Show this message

Flags (all serving commands):
  -c, --config PATH       Config file (default: /etc/tocsin/config.yaml, then ./tocsin.yaml)
      --data-dir PATH     Override data directory
      --listen ADDR       Override listen address
      --log-level LEVEL   debug | info | warn | error
      --log-format FORMAT text | json

Environment:
  Every setting can be overridden with TOCSIN_* variables, e.g.
  TOCSIN_LISTEN=0.0.0.0:8080, TOCSIN_AGENT_HUB_URL, TOCSIN_LOG_FORMAT.

Docs: https://github.com/n4od/tocsin-server-monitoring
`)
}

func serve(mode config.Mode, args []string) error {
	name := "tocsin"
	if mode != "" {
		name += " " + mode.String()
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	var (
		configPath string
		dataDir    string
		listen     string
		logLevel   string
		logFormat  string
	)
	fs.StringVar(&configPath, "config", "", "path to config file")
	fs.StringVar(&configPath, "c", "", "path to config file (shorthand)")
	fs.StringVar(&dataDir, "data-dir", "", "data directory")
	fs.StringVar(&listen, "listen", "", "listen address")
	fs.StringVar(&logLevel, "log-level", "", "log level")
	fs.StringVar(&logFormat, "log-format", "", "log format")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}

	// The subcommand wins over the mode in the config file. An empty mode
	// means "use whatever the config says" (the run subcommand).
	if mode != "" && cfg.Mode != mode {
		if cfg.Path != "" {
			fmt.Fprintf(os.Stderr, "tocsin: config mode %q overridden by command %q\n", cfg.Mode, mode)
		}
		cfg.Mode = mode
	}
	if dataDir != "" {
		cfg.DataDir = dataDir
	}
	if listen != "" {
		cfg.Listen = listen
	}
	if logLevel != "" {
		cfg.LogLevel = logLevel
	}
	if logFormat != "" {
		cfg.LogFormat = logFormat
	}
	if err := cfg.Validate(); err != nil {
		return err
	}

	logger, err := logging.New(cfg.LogLevel, cfg.LogFormat)
	if err != nil {
		return err
	}
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := cfg.EnsureDirs(); err != nil {
		return err
	}

	logger.Info("starting tocsin",
		"version", version.Version,
		"mode", cfg.Mode.String(),
		"config", cfg.Path,
		"data_dir", cfg.DataDir,
	)

	db, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	migrateCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := db.Migrate(migrateCtx); err != nil {
		return err
	}
	if schema, err := db.SchemaVersion(migrateCtx); err == nil {
		logger.Info("database ready", "path", db.Path(), "schema", schema)
	}

	// While no dashboard account exists, print a fresh one-time setup token
	// to the journal on every hub start. Restarting invalidates any token
	// left over from an earlier boot.
	if cfg.Mode != config.ModeAgent {
		token, created, err := auth.EnsureBootstrap(ctx, db)
		if err != nil {
			return fmt.Errorf("prepare administrator setup: %w", err)
		}
		if created {
			logger.Warn("first-run administrator setup token generated",
				"token", token,
				"expires_in", cfg.Auth.BootstrapTTL.Duration().String(),
			)
			logger.Warn("open the dashboard and enter this token to create the administrator account")
		}
	}

	var collectorAgent *agent.Agent
	if cfg.Mode != config.ModeHub {
		opts := agent.Options{
			Interval:           cfg.Agent.Interval.Duration(),
			RequestTimeout:     cfg.Agent.RequestTimeout.Duration(),
			BufferDir:          filepath.Join(cfg.DataDir, "buffer"),
			BufferMaxSamples:   cfg.Agent.BufferMaxSamples,
			HubURL:             cfg.Agent.HubURL,
			Token:              cfg.Agent.Token,
			InsecureSkipVerify: cfg.Agent.InsecureSkipVerify,
			Version:            version.Version,
		}

		if cfg.Mode == config.ModeAllInOne {
			localNode, err := ensureLocalNode(ctx, db)
			if err != nil {
				return err
			}
			opts.LocalIngest = func(ctx context.Context, node ingest.NodeInfo, samples []ingest.Sample) error {
				batch := &ingest.Batch{Version: ingest.Version, Node: node, Samples: samples}
				_, err := db.Ingest(ctx, localNode.ID, batch, time.Now().Unix())
				return err
			}
			logger.Info("local node registered", "node", localNode.Name, "id", localNode.ID)
		}

		collectorAgent, err = agent.New(logger, opts)
		if err != nil {
			return err
		}
		go func() {
			if err := collectorAgent.Run(ctx); err != nil {
				logger.Error("agent stopped unexpectedly", "error", err)
			}
		}()
	}

	if cfg.Mode == config.ModeAgent {
		<-ctx.Done()
		logger.Info("agent stopped")
		return nil
	}

	maintenance.Run(ctx, logger, db, maintenance.Options{
		OfflineAfter: cfg.Hub.OfflineAfter.Duration(),
		Raw:          cfg.Retention.Raw.Duration(),
		Minute:       cfg.Retention.Minute.Duration(),
		Hour:         cfg.Retention.Hour.Duration(),
	})

	engine := alerts.New(db, logger, alerts.Options{
		EvaluateEvery: cfg.Alerts.EvaluateEvery.Duration(),
		OfflineAfter:  cfg.Hub.OfflineAfter.Duration(),
		QuietHours:    cfg.Alerts.QuietHours,
		DeadmanURL:    cfg.Alerts.DeadmanURL,
		DeadmanEvery:  cfg.Alerts.DeadmanEvery.Duration(),
		HubURL:        cfg.PublicURL,
	})
	engine.Run(ctx)

	srv := server.New(cfg, logger, db, collectorAgent, engine)
	if err := srv.Run(ctx); err != nil {
		return err
	}
	logger.Info("stopped")
	return nil
}

// ensureLocalNode returns the node representing this host in all-in-one mode,
// creating it on first run. The generated token is deliberately discarded:
// local ingestion writes through the store directly, so there is no external
// credential to leak.
func ensureLocalNode(ctx context.Context, db *store.Store) (*store.Node, error) {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "local"
	}

	node, err := db.NodeByName(ctx, hostname)
	if err == nil {
		return node, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("look up local node: %w", err)
	}

	token, err := auth.NewToken()
	if err != nil {
		return nil, err
	}
	node, err = db.CreateNode(ctx, hostname, map[string]string{"local": "true"}, auth.HashToken(token))
	if errors.Is(err, store.ErrConflict) {
		return db.NodeByName(ctx, hostname)
	}
	if err != nil {
		return nil, err
	}
	return node, nil
}
