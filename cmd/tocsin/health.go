package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/config"
)

// health implements `tocsin health`, a dependency-free liveness probe for
// Docker and systemd. It queries /healthz on the local listener.
func health(args []string) error {
	fs := flag.NewFlagSet("tocsin health", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	var (
		configPath string
		rawURL     string
	)
	fs.StringVar(&configPath, "config", "", "path to config file")
	fs.StringVar(&configPath, "c", "", "path to config file (shorthand)")
	fs.StringVar(&rawURL, "url", "", "health URL (default: derived from config)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}

	url := rawURL
	if url == "" {
		host, port, err := net.SplitHostPort(cfg.Listen)
		if err != nil {
			return fmt.Errorf("parse listen address %q: %w", cfg.Listen, err)
		}
		switch host {
		case "", "0.0.0.0", "::", "[::]":
			host = "127.0.0.1"
		}
		scheme := "http"
		if cfg.TLS.Enabled {
			scheme = "https"
		}
		url = fmt.Sprintf("%s://%s/healthz", scheme, net.JoinHostPort(host, port))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}

	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			// The probe is loopback-only; certificate validation would add
			// nothing here and breaks with self-signed or ACME certs.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("health request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: %s returned %s", url, resp.Status)
	}
	fmt.Println(strings.TrimSpace("ok " + url))
	return nil
}
