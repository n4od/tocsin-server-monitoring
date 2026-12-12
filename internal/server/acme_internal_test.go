package server

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/n4od/tocsin-server-monitoring/internal/config"
)

func TestACMEUsesProductionDirectoryByDefault(t *testing.T) {
	s := &Server{cfg: &config.Config{TLS: config.TLS{ACME: true, Domain: "monitor.example.com"}}, log: slog.Default()}
	manager := s.acmeManager()
	if manager.Client != nil {
		t.Fatalf("Client = %+v, want nil (autocert default)", manager.Client)
	}
	if err := manager.HostPolicy(t.Context(), "other.example.com"); err == nil {
		t.Fatal("HostPolicy accepted a domain other than tls.domain")
	}
	if err := manager.HostPolicy(t.Context(), "monitor.example.com"); err != nil {
		t.Fatalf("HostPolicy rejected tls.domain: %v", err)
	}
}

func TestACMEStagingUsesStagingDirectory(t *testing.T) {
	s := &Server{cfg: &config.Config{
		DataDir: t.TempDir(),
		TLS: config.TLS{
			ACME: true, ACMEStaging: true, Domain: "monitor.example.com",
		},
	}, log: slog.Default()}
	manager := s.acmeManager()
	if manager.Client == nil || manager.Client.DirectoryURL != acmeStagingURL {
		t.Fatalf("Client = %+v, want DirectoryURL %q", manager.Client, acmeStagingURL)
	}
	if err := manager.Cache.Put(t.Context(), "monitor.example.com", []byte("cert")); err != nil {
		t.Fatalf("Cache.Put: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.cfg.DataDir, "acme-staging", "monitor.example.com")); err != nil {
		t.Fatalf("staging certificate was not cached in acme-staging: %v", err)
	}
}
