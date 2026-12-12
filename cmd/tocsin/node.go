package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/auth"
	"github.com/n4od/tocsin-server-monitoring/internal/config"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

// nodeCommand implements "tocsin node <subcommand>".
func nodeCommand(args []string) error {
	if len(args) == 0 {
		printNodeUsage(os.Stdout)
		return nil
	}
	switch args[0] {
	case "add":
		return nodeAdd(args[1:])
	case "list", "ls":
		return nodeList(args[1:])
	case "remove", "rm", "delete":
		return nodeRemove(args[1:])
	case "token", "rotate":
		return nodeToken(args[1:])
	case "help", "--help", "-h":
		printNodeUsage(os.Stdout)
		return nil
	default:
		return fmt.Errorf("unknown node command %q", args[0])
	}
}

func printNodeUsage(w *os.File) {
	fmt.Fprint(w, `Tocsin node management.

Usage:
  tocsin node add [--label k=v ...] NAME   Register a node and print its token
  tocsin node list                        List nodes and their status
  tocsin node remove NAME                 Delete a node and all of its data
  tocsin node token NAME                  Rotate an agent token

Flags (all subcommands):
  -c, --config PATH     Config file (default: /etc/tocsin/config.yaml, then ./tocsin.yaml)
      --data-dir PATH   Override the data directory

The node commands open the hub database directly. Run them on the hub host, or
point --data-dir at a copy of the database.
`)
}

// commonFlags are shared by the node subcommands.
type commonFlags struct {
	configPath string
	dataDir    string
}

func (c *commonFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&c.configPath, "config", "", "path to config file")
	fs.StringVar(&c.configPath, "c", "", "path to config file (shorthand)")
	fs.StringVar(&c.dataDir, "data-dir", "", "data directory")
}

func (c *commonFlags) load() (*config.Config, error) {
	cfg, err := config.Load(c.configPath)
	if err != nil {
		return nil, err
	}
	if c.dataDir != "" {
		cfg.DataDir = c.dataDir
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func openStore(cfg *config.Config) (*store.Store, error) {
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := st.Migrate(ctx); err != nil {
		_ = st.Close()
		return nil, err
	}
	return st, nil
}

func nodeAdd(args []string) error {
	fs := flag.NewFlagSet("tocsin node add", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	common := &commonFlags{}
	common.register(fs)
	labels := &labelFlag{}
	fs.Var(labels, "label", "key=value label (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: tocsin node add [--label k=v ...] NAME")
	}
	name := strings.TrimSpace(fs.Arg(0))
	if name == "" {
		return errors.New("node name must not be empty")
	}

	cfg, err := common.load()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	token, err := auth.NewToken()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	node, err := st.CreateNode(ctx, name, labels.Map(), auth.HashToken(token))
	if err != nil {
		return err
	}

	hubURL := strings.TrimRight(cfg.PublicURL, "/")
	if hubURL == "" {
		hubURL = "http://" + cfg.Listen
	}

	fmt.Printf("Node added: %s (%s)\n\n", node.Name, node.ID)
	fmt.Println("Agent token (shown once, store it safely):")
	fmt.Printf("  %s\n\n", token)
	fmt.Println("Agent configuration:")
	fmt.Println("  agent:")
	fmt.Printf("    hub_url: %s\n", hubURL)
	fmt.Printf("    token: %q\n", token)
	fmt.Println()
	fmt.Println("Start the agent with: tocsin agent -c /etc/tocsin/config.yaml")
	return nil
}

func nodeList(args []string) error {
	fs := flag.NewFlagSet("tocsin node list", flag.ContinueOnError)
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
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nodes, err := st.ListNodes(ctx)
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		fmt.Println("No nodes registered. Add one with: tocsin node add NAME")
		return nil
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tID\tSTATUS\tHOSTNAME\tLAST SEEN")
	for _, n := range nodes {
		last := "never"
		if n.LastSeenAt != nil {
			last = time.Unix(*n.LastSeenAt, 0).UTC().Format(time.RFC3339)
		}
		hostname := n.Hostname
		if hostname == "" {
			hostname = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", n.Name, n.ID, n.Status, hostname, last)
	}
	return tw.Flush()
}

func nodeRemove(args []string) error {
	fs := flag.NewFlagSet("tocsin node remove", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	common := &commonFlags{}
	common.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: tocsin node remove NAME")
	}

	cfg, err := common.load()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	removed, err := st.DeleteNode(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if !removed {
		return store.ErrNotFound
	}
	fmt.Printf("Removed node %s and all of its samples.\n", fs.Arg(0))
	return nil
}

func nodeToken(args []string) error {
	fs := flag.NewFlagSet("tocsin node token", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	common := &commonFlags{}
	common.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: tocsin node token NAME")
	}

	cfg, err := common.load()
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	token, err := auth.NewToken()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := st.UpdateNodeToken(ctx, fs.Arg(0), auth.HashToken(token)); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("node %q not found", fs.Arg(0))
		}
		return err
	}
	fmt.Println("New agent token (shown once):")
	fmt.Printf("  %s\n", token)
	fmt.Println("The previous token is now invalid. Restart the agent with the new token.")
	return nil
}

// labelFlag collects repeatable --label k=v values.
type labelFlag struct {
	pairs []string
}

func (l *labelFlag) String() string { return strings.Join(l.pairs, ",") }

func (l *labelFlag) Set(v string) error {
	if !strings.Contains(v, "=") {
		return fmt.Errorf("label %q must be key=value", v)
	}
	l.pairs = append(l.pairs, v)
	return nil
}

func (l *labelFlag) Map() map[string]string {
	out := make(map[string]string, len(l.pairs))
	for _, pair := range l.pairs {
		k, v, _ := strings.Cut(pair, "=")
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		out[k] = strings.TrimSpace(v)
	}
	return out
}
