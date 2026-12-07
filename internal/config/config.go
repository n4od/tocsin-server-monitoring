// Package config loads, merges and validates Tocsin configuration.
//
// Precedence is: built-in defaults, then the YAML file, then TOCSIN_*
// environment variables, then command-line flags (applied by the caller).
package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Mode selects what the process runs.
type Mode string

const (
	ModeHub      Mode = "hub"
	ModeAgent    Mode = "agent"
	ModeAllInOne Mode = "all-in-one"
)

// Valid reports whether m is a known mode.
func (m Mode) Valid() bool {
	switch m {
	case ModeHub, ModeAgent, ModeAllInOne:
		return true
	default:
		return false
	}
}

func (m Mode) String() string { return string(m) }

// Duration is a time.Duration that unmarshals from strings such as "10s".
type Duration time.Duration

// Duration returns the wrapped time.Duration.
func (d Duration) Duration() time.Duration { return time.Duration(d) }

// MarshalYAML implements yaml.Marshaler.
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// UnmarshalYAML implements yaml.Unmarshaler. Integers are interpreted as
// seconds for convenience.
func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!int" {
		var secs int64
		if err := node.Decode(&secs); err != nil {
			return fmt.Errorf("invalid duration on line %d: %w", node.Line, err)
		}
		if secs < 0 {
			return fmt.Errorf("duration %d must not be negative", secs)
		}
		*d = Duration(time.Duration(secs) * time.Second)
		return nil
	}

	var s string
	if err := node.Decode(&s); err != nil {
		return fmt.Errorf("invalid duration on line %d: expected a string such as \"10s\"", node.Line)
	}
	v, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	if v < 0 {
		return fmt.Errorf("duration %q must not be negative", s)
	}
	*d = Duration(v)
	return nil
}

// TLS configures transport security for the hub.
type TLS struct {
	Enabled     bool   `yaml:"enabled"`
	ACME        bool   `yaml:"acme"`
	ACMEStaging bool   `yaml:"acme_staging"`
	Domain      string `yaml:"domain"`
	Email       string `yaml:"email"`
	CertFile    string `yaml:"cert_file"`
	KeyFile     string `yaml:"key_file"`
	MinVersion  string `yaml:"min_version"`
}

// Agent configures the agent side of the process.
type Agent struct {
	HubURL             string   `yaml:"hub_url"`
	Token              string   `yaml:"token"`
	Interval           Duration `yaml:"interval"`
	RequestTimeout     Duration `yaml:"request_timeout"`
	InsecureSkipVerify bool     `yaml:"insecure_skip_verify"`
	BufferMaxSamples   int      `yaml:"buffer_max_samples"`
}

// Hub configures hub-side behaviour.
type Hub struct {
	// OfflineAfter is how long a node may stay silent before it is marked
	// offline. It should comfortably exceed the agents' report interval.
	OfflineAfter Duration `yaml:"offline_after"`
}

// Auth configures dashboard sign-in and session handling.
type Auth struct {
	// SessionTTL is the absolute lifetime of a browser session.
	SessionTTL Duration `yaml:"session_ttl"`
	// BootstrapTTL is how long the first-run administrator token is valid.
	BootstrapTTL Duration `yaml:"bootstrap_ttl"`
	// LoginMaxAttempts is the number of failures allowed per window before
	// a client/username pair is locked out. Zero disables the limiter.
	LoginMaxAttempts int `yaml:"login_max_attempts"`
	// LoginWindow is the window in which failures are counted.
	LoginWindow Duration `yaml:"login_window"`
	// Lockout is how long a locked-out pair must wait.
	Lockout Duration `yaml:"lockout"`
}

// Alerts configures the rule evaluator and its heartbeats.
type Alerts struct {
	// EvaluateEvery is how often rules are evaluated.
	EvaluateEvery Duration `yaml:"evaluate_every"`
	// DeadmanURL, when set, receives a periodic heartbeat so an external
	// system can detect that the hub itself has gone silent.
	DeadmanURL string `yaml:"deadman_url"`
	// DeadmanEvery is the heartbeat interval.
	DeadmanEvery Duration `yaml:"deadman_every"`
	// QuietHours suppresses notifications for a local-time window such as
	// "22:00-07:00". Incidents are still recorded.
	QuietHours string `yaml:"quiet_hours"`
}

// Retention controls how long historical data is kept.
type Retention struct {
	Raw    Duration `yaml:"raw"`
	Minute Duration `yaml:"minute"`
	Hour   Duration `yaml:"hour"`
}

// Status configures the optional public status page at /status.
type Status struct {
	// Enabled exposes a read-only, cacheable page and JSON snapshot without
	// a dashboard session. Off by default because it publishes node names.
	Enabled bool `yaml:"enabled"`
	// Title is the heading shown on the page.
	Title string `yaml:"title"`
}

// Config is the fully merged configuration.
type Config struct {
	Mode      Mode      `yaml:"mode"`
	DataDir   string    `yaml:"data_dir"`
	Listen    string    `yaml:"listen"`
	PublicURL string    `yaml:"public_url"`
	LogLevel  string    `yaml:"log_level"`
	LogFormat string    `yaml:"log_format"`
	TLS       TLS       `yaml:"tls"`
	Agent     Agent     `yaml:"agent"`
	Hub       Hub       `yaml:"hub"`
	Auth      Auth      `yaml:"auth"`
	Alerts    Alerts    `yaml:"alerts"`
	Retention Retention `yaml:"retention"`
	Status    Status    `yaml:"status"`

	// Path is the config file that was loaded, if any. Not serialized.
	Path string `yaml:"-"`
}

// Default returns the built-in configuration. Defaults are safe for a local
// trial run; the installer writes production values under /etc/tocsin.
func Default() *Config {
	return &Config{
		Mode:      ModeAllInOne,
		DataDir:   "/var/lib/tocsin",
		Listen:    "127.0.0.1:8080",
		LogLevel:  "info",
		LogFormat: "text",
		TLS: TLS{
			MinVersion: "1.2",
		},
		Agent: Agent{
			Interval:         Duration(10 * time.Second),
			RequestTimeout:   Duration(15 * time.Second),
			BufferMaxSamples: 8640,
		},
		Hub: Hub{
			OfflineAfter: Duration(60 * time.Second),
		},
		Auth: Auth{
			SessionTTL:       Duration(7 * 24 * time.Hour),
			BootstrapTTL:     Duration(24 * time.Hour),
			LoginMaxAttempts: 5,
			LoginWindow:      Duration(15 * time.Minute),
			Lockout:          Duration(15 * time.Minute),
		},
		Alerts: Alerts{
			EvaluateEvery: Duration(15 * time.Second),
			DeadmanEvery:  Duration(time.Minute),
		},
		Retention: Retention{
			Raw:    Duration(48 * time.Hour),
			Minute: Duration(30 * 24 * time.Hour),
			Hour:   Duration(365 * 24 * time.Hour),
		},
		Status: Status{
			Enabled: false,
			Title:   "Service status",
		},
	}
}

// Load reads configuration from path. When path is empty it checks the
// standard locations and falls back to defaults if none exist.
func Load(path string) (*Config, error) {
	cfg := Default()

	resolved, err := resolvePath(path)
	if err != nil {
		return nil, err
	}
	if resolved != "" {
		if err := decodeFile(resolved, cfg); err != nil {
			return nil, err
		}
		cfg.Path = resolved
	}

	if err := cfg.applyEnv(os.LookupEnv); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// resolvePath returns the config file to read, or "" when using defaults.
func resolvePath(path string) (string, error) {
	if path != "" {
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("config file: %w", err)
		}
		return path, nil
	}
	for _, candidate := range []string{"/etc/tocsin/config.yaml", "tocsin.yaml"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", nil
}

func decodeFile(path string, cfg *Config) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open config: %w", err)
	}
	defer f.Close()
	return decodeConfig(f, cfg)
}

// decodeConfig decodes one YAML document with unknown fields rejected. It is
// separate from decodeFile so fuzz tests can exercise it without touching the
// filesystem.
func decodeConfig(r io.Reader, cfg *Config) error {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return nil // empty file is valid
		}
		return fmt.Errorf("parse config: %w", err)
	}
	return nil
}

// applyEnv overlays TOCSIN_* environment variables on cfg.
func (c *Config) applyEnv(lookup func(string) (string, bool)) error {
	str := func(key string, dst *string) {
		if v, ok := lookup(key); ok {
			*dst = strings.TrimSpace(v)
		}
	}
	str("TOCSIN_DATA_DIR", &c.DataDir)
	str("TOCSIN_LISTEN", &c.Listen)
	str("TOCSIN_PUBLIC_URL", &c.PublicURL)
	str("TOCSIN_LOG_LEVEL", &c.LogLevel)
	str("TOCSIN_LOG_FORMAT", &c.LogFormat)

	if v, ok := lookup("TOCSIN_MODE"); ok {
		c.Mode = Mode(strings.TrimSpace(v))
	}

	str("TOCSIN_TLS_DOMAIN", &c.TLS.Domain)
	str("TOCSIN_TLS_EMAIL", &c.TLS.Email)
	str("TOCSIN_TLS_CERT_FILE", &c.TLS.CertFile)
	str("TOCSIN_TLS_KEY_FILE", &c.TLS.KeyFile)
	str("TOCSIN_TLS_MIN_VERSION", &c.TLS.MinVersion)
	if err := envBool(lookup, "TOCSIN_TLS_ENABLED", &c.TLS.Enabled); err != nil {
		return err
	}
	if err := envBool(lookup, "TOCSIN_TLS_ACME", &c.TLS.ACME); err != nil {
		return err
	}
	if err := envBool(lookup, "TOCSIN_TLS_ACME_STAGING", &c.TLS.ACMEStaging); err != nil {
		return err
	}

	str("TOCSIN_AGENT_HUB_URL", &c.Agent.HubURL)
	str("TOCSIN_AGENT_TOKEN", &c.Agent.Token)
	if err := envBool(lookup, "TOCSIN_AGENT_INSECURE_SKIP_VERIFY", &c.Agent.InsecureSkipVerify); err != nil {
		return err
	}
	if err := envDuration(lookup, "TOCSIN_AGENT_INTERVAL", &c.Agent.Interval); err != nil {
		return err
	}
	if err := envDuration(lookup, "TOCSIN_AGENT_REQUEST_TIMEOUT", &c.Agent.RequestTimeout); err != nil {
		return err
	}
	if err := envInt(lookup, "TOCSIN_AGENT_BUFFER_MAX_SAMPLES", &c.Agent.BufferMaxSamples); err != nil {
		return err
	}

	if err := envDuration(lookup, "TOCSIN_HUB_OFFLINE_AFTER", &c.Hub.OfflineAfter); err != nil {
		return err
	}

	if err := envDuration(lookup, "TOCSIN_AUTH_SESSION_TTL", &c.Auth.SessionTTL); err != nil {
		return err
	}
	if err := envDuration(lookup, "TOCSIN_AUTH_BOOTSTRAP_TTL", &c.Auth.BootstrapTTL); err != nil {
		return err
	}
	if err := envInt(lookup, "TOCSIN_AUTH_LOGIN_MAX_ATTEMPTS", &c.Auth.LoginMaxAttempts); err != nil {
		return err
	}
	if err := envDuration(lookup, "TOCSIN_AUTH_LOGIN_WINDOW", &c.Auth.LoginWindow); err != nil {
		return err
	}
	if err := envDuration(lookup, "TOCSIN_AUTH_LOCKOUT", &c.Auth.Lockout); err != nil {
		return err
	}

	if err := envDuration(lookup, "TOCSIN_ALERTS_EVALUATE_EVERY", &c.Alerts.EvaluateEvery); err != nil {
		return err
	}
	str("TOCSIN_ALERTS_DEADMAN_URL", &c.Alerts.DeadmanURL)
	if err := envDuration(lookup, "TOCSIN_ALERTS_DEADMAN_EVERY", &c.Alerts.DeadmanEvery); err != nil {
		return err
	}
	str("TOCSIN_ALERTS_QUIET_HOURS", &c.Alerts.QuietHours)

	if err := envDuration(lookup, "TOCSIN_RETENTION_RAW", &c.Retention.Raw); err != nil {
		return err
	}
	if err := envDuration(lookup, "TOCSIN_RETENTION_MINUTE", &c.Retention.Minute); err != nil {
		return err
	}
	if err := envDuration(lookup, "TOCSIN_RETENTION_HOUR", &c.Retention.Hour); err != nil {
		return err
	}

	str("TOCSIN_STATUS_TITLE", &c.Status.Title)
	if err := envBool(lookup, "TOCSIN_STATUS_ENABLED", &c.Status.Enabled); err != nil {
		return err
	}
	return nil
}

func envBool(lookup func(string) (string, bool), key string, dst *bool) error {
	v, ok := lookup(key)
	if !ok {
		return nil
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	*dst = b
	return nil
}

func envDuration(lookup func(string) (string, bool), key string, dst *Duration) error {
	v, ok := lookup(key)
	if !ok {
		return nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	if d < 0 {
		return fmt.Errorf("%s: duration must not be negative", key)
	}
	*dst = Duration(d)
	return nil
}

func envInt(lookup func(string) (string, bool), key string, dst *int) error {
	v, ok := lookup(key)
	if !ok {
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	*dst = n
	return nil
}

// Validate checks the configuration for production readiness.
func (c *Config) Validate() error {
	var errs []error

	if !c.Mode.Valid() {
		errs = append(errs, fmt.Errorf("invalid mode %q (want hub, agent or all-in-one)", c.Mode))
	}
	if strings.TrimSpace(c.DataDir) == "" {
		errs = append(errs, errors.New("data_dir must not be empty"))
	}
	if c.Mode != ModeAgent && strings.TrimSpace(c.Listen) == "" {
		errs = append(errs, errors.New("listen address must not be empty in hub mode"))
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	switch strings.ToLower(c.LogLevel) {
	case "debug", "info", "warn", "warning", "error":
	default:
		errs = append(errs, fmt.Errorf("invalid log_level %q", c.LogLevel))
	}
	if c.LogFormat == "" {
		c.LogFormat = "text"
	}
	switch strings.ToLower(c.LogFormat) {
	case "text", "json":
	default:
		errs = append(errs, fmt.Errorf("invalid log_format %q", c.LogFormat))
	}

	if c.Mode == ModeAgent || c.Mode == ModeAllInOne {
		if c.Mode == ModeAgent {
			if strings.TrimSpace(c.Agent.HubURL) == "" {
				errs = append(errs, errors.New("agent.hub_url is required in agent mode"))
			} else if u, err := url.Parse(c.Agent.HubURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				errs = append(errs, fmt.Errorf("agent.hub_url %q must be an absolute http(s) URL", c.Agent.HubURL))
			}
			if strings.TrimSpace(c.Agent.Token) == "" {
				errs = append(errs, errors.New("agent.token is required in agent mode (create one with \"tocsin node add\")"))
			}
		}
		if c.Agent.Interval.Duration() < time.Second {
			errs = append(errs, errors.New("agent.interval must be at least 1s"))
		}
		if c.Agent.RequestTimeout.Duration() < time.Second {
			errs = append(errs, errors.New("agent.request_timeout must be at least 1s"))
		}
		if c.Agent.BufferMaxSamples < 100 {
			errs = append(errs, errors.New("agent.buffer_max_samples must be at least 100"))
		}
	}

	if c.Hub.OfflineAfter.Duration() < 10*time.Second {
		errs = append(errs, errors.New("hub.offline_after must be at least 10s"))
	}

	if c.Auth.SessionTTL.Duration() < 5*time.Minute {
		errs = append(errs, errors.New("auth.session_ttl must be at least 5m"))
	}
	if c.Auth.BootstrapTTL.Duration() < time.Minute {
		errs = append(errs, errors.New("auth.bootstrap_ttl must be at least 1m"))
	}
	if c.Auth.LoginMaxAttempts != 0 && (c.Auth.LoginMaxAttempts < 3 || c.Auth.LoginMaxAttempts > 100) {
		errs = append(errs, errors.New("auth.login_max_attempts must be 0 (disabled) or between 3 and 100"))
	}
	if c.Auth.LoginWindow.Duration() < 10*time.Second {
		errs = append(errs, errors.New("auth.login_window must be at least 10s"))
	}
	if c.Auth.Lockout.Duration() < 10*time.Second {
		errs = append(errs, errors.New("auth.lockout must be at least 10s"))
	}

	if d := c.Alerts.EvaluateEvery.Duration(); d < 5*time.Second || d > time.Hour {
		errs = append(errs, errors.New("alerts.evaluate_every must be between 5s and 1h"))
	}
	if d := c.Alerts.DeadmanEvery.Duration(); d < 10*time.Second || d > 24*time.Hour {
		errs = append(errs, errors.New("alerts.deadman_every must be between 10s and 24h"))
	}
	if c.Alerts.DeadmanURL != "" {
		if u, err := url.Parse(c.Alerts.DeadmanURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, fmt.Errorf("alerts.deadman_url %q must be an absolute http(s) URL", c.Alerts.DeadmanURL))
		}
	}
	if c.Alerts.QuietHours != "" {
		if _, _, err := ParseClockWindow(c.Alerts.QuietHours); err != nil {
			errs = append(errs, fmt.Errorf("alerts.quiet_hours: %w", err))
		}
	}

	if c.TLS.ACMEStaging && !c.TLS.ACME {
		errs = append(errs, errors.New("tls.acme_staging requires tls.acme"))
	}
	if c.TLS.Enabled {
		if c.TLS.ACME {
			if strings.TrimSpace(c.TLS.Domain) == "" {
				errs = append(errs, errors.New("tls.domain is required when tls.acme is enabled"))
			} else if err := validateACMEDomain(c.TLS.Domain); err != nil {
				errs = append(errs, fmt.Errorf("tls.domain: %w", err))
			}
		} else {
			if c.TLS.CertFile == "" || c.TLS.KeyFile == "" {
				errs = append(errs, errors.New("tls.cert_file and tls.key_file are required unless tls.acme is enabled"))
			}
		}
		switch c.TLS.MinVersion {
		case "", "1.2", "1.3":
		default:
			errs = append(errs, fmt.Errorf("invalid tls.min_version %q (want 1.2 or 1.3)", c.TLS.MinVersion))
		}
	}

	raw, minute, hour := c.Retention.Raw.Duration(), c.Retention.Minute.Duration(), c.Retention.Hour.Duration()
	if raw <= 0 || minute <= 0 || hour <= 0 {
		errs = append(errs, errors.New("retention windows must be positive"))
	} else if raw >= minute || minute >= hour {
		errs = append(errs, errors.New("retention windows must increase: raw < minute < hour"))
	}

	c.Status.Title = strings.TrimSpace(c.Status.Title)
	if c.Status.Title == "" {
		c.Status.Title = "Service status"
	}
	if len(c.Status.Title) > 120 {
		errs = append(errs, errors.New("status.title must be at most 120 characters"))
	}

	return errors.Join(errs...)
}

// validateACMEDomain rejects values that cannot be a certificate domain:
// schemes, ports, paths, IP addresses and malformed DNS labels.
func validateACMEDomain(domain string) error {
	d := strings.TrimSpace(domain)
	if strings.Contains(d, "://") || strings.ContainsAny(d, "/: \t") {
		return fmt.Errorf("%q must be a bare hostname such as monitor.example.com", domain)
	}
	if net.ParseIP(d) != nil {
		return fmt.Errorf("%q is an IP address; ACME requires a DNS name", domain)
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return fmt.Errorf("%q must be a fully-qualified domain name", domain)
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return fmt.Errorf("%q contains an empty or oversized DNS label", domain)
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return fmt.Errorf("%q contains a DNS label starting or ending with a hyphen", domain)
		}
		for _, r := range label {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
				continue
			}
			return fmt.Errorf("%q contains an invalid character %q", domain, r)
		}
	}
	return nil
}

// EnsureDirs creates the data directory and its subdirectories with
// restrictive permissions.
func (c *Config) EnsureDirs() error {
	dirs := []string{
		c.DataDir,
		filepath.Join(c.DataDir, "acme"),
		filepath.Join(c.DataDir, "buffer"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}
	return nil
}

// DBPath returns the SQLite database location.
func (c *Config) DBPath() string {
	return filepath.Join(c.DataDir, "tocsin.db")
}
