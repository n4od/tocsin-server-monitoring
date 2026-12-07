package config

import (
	"bytes"
	"testing"
)

// FuzzDecodeConfig checks that arbitrary YAML either fails cleanly or produces
// a config that Validate can handle without panicking.
func FuzzDecodeConfig(f *testing.F) {
	seeds := []string{
		"",
		"mode: hub\nlisten: 127.0.0.1:8080\n",
		"mode: agent\nagent:\n  hub_url: https://example.com\n  token: tok_x\n",
		"tls:\n  enabled: true\n  acme: true\n  domain: monitor.example.com\n",
		"retention:\n  raw: 48h\n  minute: 720h\n  hour: 8760h\n",
		"alerts:\n  quiet_hours: \"22:00-07:00\"\n",
		"status:\n  enabled: true\n  title: Acme status\n",
		"bogus: true\n",
		"\xff\xfe\x00",
		"mode: [1, 2, 3]\n",
		"retention:\n  raw: -1s\n",
	}
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			t.Skip()
		}
		cfg := Default()
		if err := decodeConfig(bytes.NewReader(data), cfg); err != nil {
			return
		}
		_ = cfg.Validate()
	})
}
