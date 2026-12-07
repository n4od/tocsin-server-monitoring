package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultIsValid(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}
	if cfg.Mode != ModeAllInOne {
		t.Fatalf("default mode = %q, want %q", cfg.Mode, ModeAllInOne)
	}
	if cfg.Retention.Raw.Duration() != 48*time.Hour {
		t.Fatalf("default raw retention = %v", cfg.Retention.Raw.Duration())
	}
	if cfg.Auth.SessionTTL.Duration() != 7*24*time.Hour {
		t.Fatalf("default session ttl = %v", cfg.Auth.SessionTTL.Duration())
	}
	if cfg.Auth.LoginMaxAttempts != 5 {
		t.Fatalf("default login attempts = %d", cfg.Auth.LoginMaxAttempts)
	}
	if cfg.Status.Enabled {
		t.Fatal("public status page must be opt-in")
	}
	if cfg.Status.Title != "Service status" {
		t.Fatalf("default status title = %q", cfg.Status.Title)
	}
}

func TestStatusEnvOverrides(t *testing.T) {
	clearTocsinEnv(t)
	t.Setenv("TOCSIN_STATUS_ENABLED", "true")
	t.Setenv("TOCSIN_STATUS_TITLE", "Acme status")

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Status.Enabled {
		t.Fatal("status.enabled was not set from the environment")
	}
	if cfg.Status.Title != "Acme status" {
		t.Fatalf("status.title = %q", cfg.Status.Title)
	}
}

func TestAuthEnvOverrides(t *testing.T) {
	clearTocsinEnv(t)
	t.Setenv("TOCSIN_AUTH_SESSION_TTL", "12h")
	t.Setenv("TOCSIN_AUTH_BOOTSTRAP_TTL", "2h")
	t.Setenv("TOCSIN_AUTH_LOGIN_MAX_ATTEMPTS", "7")
	t.Setenv("TOCSIN_AUTH_LOGIN_WINDOW", "5m")
	t.Setenv("TOCSIN_AUTH_LOCKOUT", "30m")

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.SessionTTL.Duration() != 12*time.Hour ||
		cfg.Auth.BootstrapTTL.Duration() != 2*time.Hour ||
		cfg.Auth.LoginMaxAttempts != 7 ||
		cfg.Auth.LoginWindow.Duration() != 5*time.Minute ||
		cfg.Auth.Lockout.Duration() != 30*time.Minute {
		t.Fatalf("auth config = %+v", cfg.Auth)
	}
}

func TestLoadFile(t *testing.T) {
	clearTocsinEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := `
mode: hub
data_dir: /tmp/tocsin-test
listen: 0.0.0.0:9090
log_level: debug
log_format: json
tls:
  enabled: true
  acme: true
  domain: monitor.example.com
agent:
  interval: 5s
retention:
  raw: 24h
  minute: 720h
  hour: 8760h
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Mode != ModeHub {
		t.Errorf("mode = %q", cfg.Mode)
	}
	if cfg.Listen != "0.0.0.0:9090" {
		t.Errorf("listen = %q", cfg.Listen)
	}
	if cfg.LogFormat != "json" {
		t.Errorf("log format = %q", cfg.LogFormat)
	}
	if cfg.Agent.Interval.Duration() != 5*time.Second {
		t.Errorf("interval = %v", cfg.Agent.Interval.Duration())
	}
	if cfg.Retention.Raw.Duration() != 24*time.Hour {
		t.Errorf("raw retention = %v", cfg.Retention.Raw.Duration())
	}
	if cfg.Path != path {
		t.Errorf("path = %q, want %q", cfg.Path, path)
	}
}

func TestDurationFromIntegerSeconds(t *testing.T) {
	clearTocsinEnv(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("agent:\n  interval: 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Agent.Interval.Duration(); got != 5*time.Second {
		t.Fatalf("interval = %v, want 5s", got)
	}
}

func TestUnknownFieldRejected(t *testing.T) {
	clearTocsinEnv(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("listen: 127.0.0.1:1\nbogus: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected unknown field error")
	}
}

func TestEnvOverrides(t *testing.T) {
	clearTocsinEnv(t)
	t.Setenv("TOCSIN_LISTEN", "127.0.0.1:9999")
	t.Setenv("TOCSIN_LOG_LEVEL", "debug")
	t.Setenv("TOCSIN_AGENT_INTERVAL", "3s")

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:9999" {
		t.Errorf("listen = %q", cfg.Listen)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("log level = %q", cfg.LogLevel)
	}
	if cfg.Agent.Interval.Duration() != 3*time.Second {
		t.Errorf("interval = %v", cfg.Agent.Interval.Duration())
	}
}

func TestEnvInvalidBool(t *testing.T) {
	clearTocsinEnv(t)
	t.Setenv("TOCSIN_TLS_ENABLED", "yes-please")
	if _, err := Load(""); err == nil {
		t.Fatal("expected invalid boolean error")
	}
}

func TestValidation(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"bad mode", func(c *Config) { c.Mode = "standalone" }, "invalid mode"},
		{"empty data dir", func(c *Config) { c.DataDir = "" }, "data_dir"},
		{"agent without hub", func(c *Config) { c.Mode = ModeAgent }, "hub_url"},
		{"acme without domain", func(c *Config) {
			c.TLS.Enabled, c.TLS.ACME = true, true
		}, "tls.domain"},
		{"acme domain with scheme", func(c *Config) {
			c.TLS.Enabled, c.TLS.ACME = true, true
			c.TLS.Domain = "https://monitor.example.com"
		}, "tls.domain"},
		{"acme domain with port", func(c *Config) {
			c.TLS.Enabled, c.TLS.ACME = true, true
			c.TLS.Domain = "monitor.example.com:443"
		}, "tls.domain"},
		{"acme domain is an IP", func(c *Config) {
			c.TLS.Enabled, c.TLS.ACME = true, true
			c.TLS.Domain = "192.0.2.10"
		}, "IP address"},
		{"tls without cert", func(c *Config) { c.TLS.Enabled = true }, "tls.cert_file"},
		{"acme staging without acme", func(c *Config) {
			c.TLS.Enabled, c.TLS.ACMEStaging = true, true
			c.TLS.CertFile, c.TLS.KeyFile = "cert.pem", "key.pem"
		}, "tls.acme_staging"},
		{"bad retention order", func(c *Config) {
			c.Retention = Retention{
				Raw:    Duration(48 * time.Hour),
				Minute: Duration(time.Hour),
				Hour:   Duration(24 * time.Hour),
			}
		}, "retention"},
		{"bad log level", func(c *Config) { c.LogLevel = "loud" }, "log_level"},
		{"short session ttl", func(c *Config) {
			c.Auth.SessionTTL = Duration(time.Minute)
		}, "auth.session_ttl"},
		{"weak login limit", func(c *Config) { c.Auth.LoginMaxAttempts = 1 }, "auth.login_max_attempts"},
		{"status title too long", func(c *Config) {
			c.Status.Title = strings.Repeat("x", 121)
		}, "status.title"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Default()
			tt.mutate(cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatal("expected validation error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error %q does not contain %q", err, tt.want)
			}
		})
	}
}

func TestParseClockWindow(t *testing.T) {
	valid := []struct {
		in         string
		start, end time.Duration
	}{
		{"22:00-07:00", 22 * time.Hour, 7 * time.Hour},
		{"00:00-23:59", 0, 23*time.Hour + 59*time.Minute},
		{" 08:30 - 17:15 ", 8*time.Hour + 30*time.Minute, 17*time.Hour + 15*time.Minute},
	}
	for _, tt := range valid {
		start, end, err := ParseClockWindow(tt.in)
		if err != nil {
			t.Fatalf("ParseClockWindow(%q): %v", tt.in, err)
		}
		if start != tt.start || end != tt.end {
			t.Fatalf("ParseClockWindow(%q) = %v, %v; want %v, %v", tt.in, start, end, tt.start, tt.end)
		}
	}

	invalid := []string{
		"",
		"22:00",
		"22:00-",
		"24:00-07:00",
		"22:60-07:00",
		"2:00-07:00",
		"22:00-07:00-08:00",
		"22:00-22:00",
		"nope-07:00",
	}
	for _, in := range invalid {
		if _, _, err := ParseClockWindow(in); err == nil {
			t.Fatalf("ParseClockWindow(%q) = nil error, want failure", in)
		}
	}
}

func TestInWindow(t *testing.T) {
	tests := []struct {
		at         time.Duration
		start, end time.Duration
		want       bool
	}{
		{23 * time.Hour, 22 * time.Hour, 7 * time.Hour, true},
		{6 * time.Hour, 22 * time.Hour, 7 * time.Hour, true},
		{7 * time.Hour, 22 * time.Hour, 7 * time.Hour, false},
		{12 * time.Hour, 22 * time.Hour, 7 * time.Hour, false},
		{9 * time.Hour, 8 * time.Hour, 17 * time.Hour, true},
		{17 * time.Hour, 8 * time.Hour, 17 * time.Hour, false},
	}
	for _, tt := range tests {
		if got := InWindow(tt.at, tt.start, tt.end); got != tt.want {
			t.Fatalf("InWindow(%v, %v, %v) = %v, want %v", tt.at, tt.start, tt.end, got, tt.want)
		}
	}
}

func TestAlertsValidation(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"bad evaluate interval", func(c *Config) {
			c.Alerts.EvaluateEvery = Duration(time.Second)
		}, "alerts.evaluate_every"},
		{"bad deadman interval", func(c *Config) {
			c.Alerts.DeadmanEvery = Duration(time.Second)
		}, "alerts.deadman_every"},
		{"bad deadman url", func(c *Config) {
			c.Alerts.DeadmanURL = "ftp://example.com"
		}, "alerts.deadman_url"},
		{"bad quiet hours", func(c *Config) {
			c.Alerts.QuietHours = "25:00-07:00"
		}, "alerts.quiet_hours"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Default()
			tt.mutate(cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatal("expected validation error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error %q does not contain %q", err, tt.want)
			}
		})
	}
}

// clearTocsinEnv removes inherited TOCSIN_* variables for the duration of a
// test so the host environment cannot influence results.
func clearTocsinEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(key, "TOCSIN_") {
			continue
		}
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
}
