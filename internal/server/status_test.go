package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/config"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func TestPublicStatusDisabledByDefault(t *testing.T) {
	ts := newTestServer(t)
	for _, path := range []string{"/status", "/api/v1/status"} {
		status, _, _ := get(t, ts.URL+path)
		if status != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", path, status)
		}
	}
}

func TestPublicStatusEnabled(t *testing.T) {
	e := newBareEnv(t, func(c *config.Config) {
		c.Status.Enabled = true
		c.Status.Title = "Acme status"
	})
	ctx := context.Background()
	now := time.Now().Unix()

	online, err := e.st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))
	if err != nil {
		t.Fatal(err)
	}
	offline, err := e.st.CreateNode(ctx, "db-1", nil, []byte("hash-2"))
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := e.st.CreateNode(ctx, "retired-1", nil, []byte("hash-3"))
	if err != nil {
		t.Fatal(err)
	}
	for id, status := range map[string]string{
		online.ID:   store.NodeOnline,
		offline.ID:  store.NodeOffline,
		disabled.ID: store.NodeDisabled,
	} {
		if _, err := e.st.DB().ExecContext(ctx,
			`UPDATE nodes SET status = ?, last_seen_at = ?, hostname = 'secret-host' WHERE id = ?`,
			status, now-30, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.st.DB().ExecContext(ctx,
		`INSERT INTO incidents(id, rule_id, node_id, severity, status, title, summary,
		                       value, snapshot_json, started_at, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"inc_1", "rule_builtin_node_offline", online.ID, "critical", "open",
		"CPU above 90% on web-1", "observed 95", 95,
		`{"secret":"do-not-publish"}`, now-120, now, now); err != nil {
		t.Fatal(err)
	}

	status, headers, body := get(t, e.ts.URL+"/api/v1/status")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if cache := headers.Get("Cache-Control"); !strings.Contains(cache, "public") || !strings.Contains(cache, "max-age=15") {
		t.Fatalf("Cache-Control = %q", cache)
	}
	var snap struct {
		Title     string                 `json:"title"`
		Status    string                 `json:"status"`
		Nodes     []store.PublicNode     `json:"nodes"`
		Incidents []store.PublicIncident `json:"incidents"`
	}
	decode(t, body, &snap)
	if snap.Title != "Acme status" {
		t.Errorf("title = %q", snap.Title)
	}
	if snap.Status != "degraded" {
		t.Errorf("status = %q, want degraded", snap.Status)
	}
	if len(snap.Nodes) != 2 {
		t.Fatalf("nodes = %d, want 2 (disabled node excluded)", len(snap.Nodes))
	}
	if snap.Nodes[0].Name != "db-1" || snap.Nodes[1].Name != "web-1" {
		t.Errorf("nodes not sorted by name: %+v", snap.Nodes)
	}
	if len(snap.Incidents) != 1 || snap.Incidents[0].Severity != "critical" {
		t.Errorf("incidents = %+v", snap.Incidents)
	}
	for _, leak := range []string{"snapshot", "secret-host", "do-not-publish", "labels"} {
		if strings.Contains(string(body), leak) {
			t.Errorf("public JSON leaked %q: %s", leak, body)
		}
	}

	status, headers, body = get(t, e.ts.URL+"/status")
	if status != http.StatusOK {
		t.Fatalf("page status = %d, body = %s", status, body)
	}
	if ct := headers.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cache := headers.Get("Cache-Control"); !strings.Contains(cache, "public") {
		t.Fatalf("page Cache-Control = %q", cache)
	}
	page := string(body)
	for _, want := range []string{"Acme status", "web-1", "db-1", "Some systems are degraded",
		"CPU above 90% on web-1", "Powered by Tocsin"} {
		if !strings.Contains(page, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if strings.Contains(page, "retired-1") || strings.Contains(page, "secret-host") {
		t.Errorf("page leaked a disabled node or hostname: %s", page)
	}
}

func TestPublicStatusOperational(t *testing.T) {
	e := newBareEnv(t, func(c *config.Config) { c.Status.Enabled = true })
	ctx := context.Background()
	node, err := e.st.CreateNode(ctx, "web-1", nil, []byte("hash-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DB().ExecContext(ctx,
		`UPDATE nodes SET status = ?, last_seen_at = ? WHERE id = ?`,
		store.NodeOnline, time.Now().Unix(), node.ID); err != nil {
		t.Fatal(err)
	}

	status, _, body := get(t, e.ts.URL+"/api/v1/status")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	var snap struct {
		Status string             `json:"status"`
		Nodes  []store.PublicNode `json:"nodes"`
	}
	decode(t, body, &snap)
	if snap.Status != "operational" {
		t.Fatalf("status = %q, want operational", snap.Status)
	}
}

func TestPublicStatusEscapesNodeNames(t *testing.T) {
	e := newBareEnv(t, func(c *config.Config) { c.Status.Enabled = true })
	ctx := context.Background()
	if _, err := e.st.CreateNode(ctx, `<script>alert(1)</script>`, nil, []byte("hash-1")); err != nil {
		t.Fatal(err)
	}
	status, _, body := get(t, e.ts.URL+"/status")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	page := string(body)
	if strings.Contains(page, "<script>alert(1)</script>") {
		t.Fatalf("node name was not escaped: %s", page)
	}
	if !strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("escaped node name missing: %s", page)
	}
}

func TestPublicStatusJSONEscapesHTML(t *testing.T) {
	e := newBareEnv(t, func(c *config.Config) { c.Status.Enabled = true })
	ctx := context.Background()
	if _, err := e.st.CreateNode(ctx, "<b>web</b>", nil, []byte("hash-1")); err != nil {
		t.Fatal(err)
	}
	status, _, body := get(t, e.ts.URL+"/api/v1/status")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	// writeJSON disables HTML escaping for API consumers; the raw tag is fine
	// in JSON as long as it is valid JSON.
	var snap struct {
		Nodes []store.PublicNode `json:"nodes"`
	}
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(snap.Nodes) != 1 || snap.Nodes[0].Name != "<b>web</b>" {
		t.Fatalf("nodes = %+v", snap.Nodes)
	}
}
