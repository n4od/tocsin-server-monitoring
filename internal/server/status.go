package server

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"net/http"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
	"github.com/n4od/tocsin-server-monitoring/internal/version"
)

// statusCacheControl keeps the public page cheap to serve while staying fresh
// enough for 10s agent intervals.
const statusCacheControl = "public, max-age=15, stale-while-revalidate=60"

type statusSnapshot struct {
	Title     string                 `json:"title"`
	Status    string                 `json:"status"`
	UpdatedAt int64                  `json:"updated_at"`
	Nodes     []store.PublicNode     `json:"nodes"`
	Incidents []store.PublicIncident `json:"incidents"`
}

// handleStatusJSON serves the machine-readable public status snapshot.
func (s *Server) handleStatusJSON(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Status.Enabled {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	snap, err := s.buildStatus(r.Context())
	if err != nil {
		s.log.Error("public status", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load status"})
		return
	}
	w.Header().Set("Cache-Control", statusCacheControl)
	writeJSON(w, http.StatusOK, snap)
}

// handleStatusPage serves the self-contained public HTML status page.
func (s *Server) handleStatusPage(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Status.Enabled {
		http.NotFound(w, r)
		return
	}
	snap, err := s.buildStatus(r.Context())
	if err != nil {
		s.log.Error("public status page", "error", err)
		http.Error(w, "could not load status", http.StatusInternalServerError)
		return
	}

	view := statusView{
		Title:       snap.Title,
		Overall:     overallLabel(snap.Status),
		OverallTone: overallTone(snap.Status),
		Updated:     time.Unix(snap.UpdatedAt, 0).UTC().Format("15:04:05 UTC"),
		Version:     version.Version,
	}
	now := time.Now().Unix()
	for _, n := range snap.Nodes {
		view.Nodes = append(view.Nodes, statusNodeView{
			Name:        n.Name,
			StatusLabel: nodeStatusLabel(n.Status),
			Tone:        nodeTone(n.Status),
			Seen:        lastSeen(now, n.LastSeenAt),
		})
	}
	for _, inc := range snap.Incidents {
		view.Incidents = append(view.Incidents, statusIncidentView{
			Severity: inc.Severity,
			Tone:     severityTone(inc.Severity),
			Title:    inc.Title,
			NodeName: inc.NodeName,
			Started:  humanAgo(now, inc.StartedAt),
		})
	}

	var buf bytes.Buffer
	if err := statusPage.Execute(&buf, view); err != nil {
		s.log.Error("render public status page", "error", err)
		http.Error(w, "could not render status", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", statusCacheControl)
	w.Header().Set("Content-Language", "en")
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) buildStatus(ctx context.Context) (*statusSnapshot, error) {
	nodes, err := s.store.PublicNodes(ctx)
	if err != nil {
		return nil, err
	}
	incidents, err := s.store.PublicIncidents(ctx, 25)
	if err != nil {
		return nil, err
	}
	if nodes == nil {
		nodes = []store.PublicNode{}
	}
	if incidents == nil {
		incidents = []store.PublicIncident{}
	}
	return &statusSnapshot{
		Title:     s.cfg.Status.Title,
		Status:    overallStatus(nodes, incidents),
		UpdatedAt: time.Now().Unix(),
		Nodes:     nodes,
		Incidents: incidents,
	}, nil
}

// overallStatus reduces node and incident state to one word.
func overallStatus(nodes []store.PublicNode, incidents []store.PublicIncident) string {
	if len(nodes) == 0 {
		return "unknown"
	}
	online, offline := 0, 0
	for _, n := range nodes {
		switch n.Status {
		case store.NodeOnline:
			online++
		case store.NodeOffline:
			offline++
		}
	}
	switch {
	case online == 0 && offline == len(nodes):
		return "outage"
	case online < len(nodes) || len(incidents) > 0:
		return "degraded"
	default:
		return "operational"
	}
}

func overallLabel(status string) string {
	switch status {
	case "operational":
		return "All systems operational"
	case "degraded":
		return "Some systems are degraded"
	case "outage":
		return "Major outage"
	default:
		return "Waiting for the first report"
	}
}

func overallTone(status string) string {
	switch status {
	case "operational":
		return "ok"
	case "degraded":
		return "warn"
	case "outage":
		return "bad"
	default:
		return "muted"
	}
}

func nodeStatusLabel(status string) string {
	switch status {
	case store.NodeOnline:
		return "Operational"
	case store.NodeOffline:
		return "Offline"
	case store.NodePending:
		return "Awaiting first report"
	default:
		return status
	}
}

func nodeTone(status string) string {
	switch status {
	case store.NodeOnline:
		return "ok"
	case store.NodeOffline:
		return "bad"
	default:
		return "warn"
	}
}

func severityTone(severity string) string {
	switch severity {
	case "critical":
		return "bad"
	case "warning":
		return "warn"
	default:
		return "muted"
	}
}

func lastSeen(now int64, ts *int64) string {
	if ts == nil {
		return "never reported"
	}
	return "last report " + humanAgo(now, *ts)
}

func humanAgo(now, ts int64) string {
	d := now - ts
	if d < 0 {
		d = 0
	}
	switch {
	case d < 60:
		return "just now"
	case d < 3600:
		return fmt.Sprintf("%dm ago", d/60)
	case d < 86400:
		return fmt.Sprintf("%dh ago", d/3600)
	default:
		return fmt.Sprintf("%dd ago", d/86400)
	}
}

type statusView struct {
	Title       string
	Overall     string
	OverallTone string
	Updated     string
	Version     string
	Nodes       []statusNodeView
	Incidents   []statusIncidentView
}

type statusNodeView struct {
	Name        string
	StatusLabel string
	Tone        string
	Seen        string
}

type statusIncidentView struct {
	Severity string
	Tone     string
	Title    string
	NodeName string
	Started  string
}

var statusPage = template.Must(template.New("status").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<meta http-equiv="refresh" content="30">
<link rel="alternate" type="application/json" href="/api/v1/status">
<style>
:root {
  color-scheme: light dark;
  --bg: #f6f7f9;
  --card: #ffffff;
  --text: #16181d;
  --muted: #626a78;
  --line: #e3e6ea;
  --ok: #1f9d55;
  --warn: #c47f00;
  --bad: #d33a3a;
  --muted-dot: #98a1ad;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #0f1216;
    --card: #171b21;
    --text: #eef1f5;
    --muted: #9aa4b2;
    --line: #262c35;
    --ok: #43c97a;
    --warn: #e5a83b;
    --bad: #f06a6a;
    --muted-dot: #5b6674;
  }
}
* { box-sizing: border-box; }
body {
  margin: 0;
  background: var(--bg);
  color: var(--text);
  font: 15px/1.5 -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif;
}
main { width: 100%; max-width: 760px; margin: 0 auto; padding: 32px 20px 48px; }
header { margin-bottom: 20px; }
h1 { margin: 0 0 4px; font-size: 24px; letter-spacing: -0.01em; }
h2 { margin: 28px 0 10px; font-size: 15px; text-transform: uppercase; letter-spacing: 0.06em; color: var(--muted); }
.updated { margin: 0; color: var(--muted); font-size: 13px; }
.banner {
  display: flex; align-items: center; gap: 12px;
  background: var(--card); border: 1px solid var(--line);
  border-radius: 12px; padding: 16px 18px; font-weight: 600;
}
.banner.ok { border-left: 4px solid var(--ok); }
.banner.warn { border-left: 4px solid var(--warn); }
.banner.bad { border-left: 4px solid var(--bad); }
.banner.muted { border-left: 4px solid var(--muted-dot); }
.dot { width: 10px; height: 10px; border-radius: 50%; background: var(--muted-dot); flex: none; }
.dot.ok { background: var(--ok); }
.dot.warn { background: var(--warn); }
.dot.bad { background: var(--bad); }
ul { list-style: none; margin: 0; padding: 0; }
.nodes li {
  display: flex; align-items: center; gap: 12px;
  background: var(--card); border: 1px solid var(--line);
  border-radius: 10px; padding: 12px 14px; margin-bottom: 8px;
}
.node-name { font-weight: 600; }
.node-status { margin-left: auto; font-size: 13px; color: var(--muted); }
.seen { font-size: 13px; color: var(--muted); }
.incidents li {
  background: var(--card); border: 1px solid var(--line);
  border-radius: 10px; padding: 12px 14px; margin-bottom: 8px;
}
.sev {
  display: inline-block; font-size: 11px; font-weight: 700; text-transform: uppercase;
  letter-spacing: 0.05em; padding: 2px 7px; border-radius: 999px; margin-right: 6px;
  border: 1px solid currentColor;
}
.sev.bad { color: var(--bad); }
.sev.warn { color: var(--warn); }
.sev.muted { color: var(--muted); }
.meta { color: var(--muted); font-size: 13px; }
.empty { color: var(--muted); }
footer { margin-top: 36px; color: var(--muted); font-size: 12px; }
@media (max-width: 480px) {
  .nodes li { flex-wrap: wrap; }
  .node-status { margin-left: 22px; }
}
</style>
</head>
<body>
<main>
<header>
  <h1>{{.Title}}</h1>
  <p class="updated">Updated {{.Updated}} · refreshes every 30s</p>
</header>

<div class="banner {{.OverallTone}}">
  <span class="dot {{.OverallTone}}" aria-hidden="true"></span>
  <span>{{.Overall}}</span>
</div>

{{if .Incidents}}
<h2>Active incidents</h2>
<ul class="incidents">
{{range .Incidents}}
  <li>
    <span class="sev {{.Tone}}">{{.Severity}}</span><strong>{{.Title}}</strong><br>
    <span class="meta">{{if .NodeName}}{{.NodeName}} · {{end}}started {{.Started}}</span>
  </li>
{{end}}
</ul>
{{end}}

<h2>Nodes</h2>
{{if .Nodes}}
<ul class="nodes">
{{range .Nodes}}
  <li>
    <span class="dot {{.Tone}}" aria-hidden="true"></span>
    <span class="node-name">{{.Name}}</span>
    <span class="node-status">{{.StatusLabel}}</span>
    <span class="seen">{{.Seen}}</span>
  </li>
{{end}}
</ul>
{{else}}
<p class="empty">No nodes are being monitored yet.</p>
{{end}}

<footer>Powered by Tocsin {{.Version}}</footer>
</main>
</body>
</html>
`))
