package alerts

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func TestAdvanceStateMachine(t *testing.T) {
	rule := &store.AlertRule{
		ID: "r1", Metric: MetricCPU, Operator: OpGT, Threshold: 90,
		CooldownSeconds: 60,
	}
	base := store.RuleState{RuleID: "r1", NodeID: "n1", Status: store.RuleStateOK}

	t.Run("fires immediately when for is zero", func(t *testing.T) {
		next, fire, resolve := advance(&base, rule, 95, 1000)
		if !fire || resolve {
			t.Fatalf("fire=%v resolve=%v", fire, resolve)
		}
		if next.Status != store.RuleStateFiring || next.FiringSince != 1000 {
			t.Fatalf("state = %+v", next)
		}
	})

	t.Run("waits for the for window", func(t *testing.T) {
		r := *rule
		r.ForSeconds = 30
		next, fire, _ := advance(&base, &r, 95, 1000)
		if fire {
			t.Fatal("fired before the for window")
		}
		if next.Status != store.RuleStatePending || next.PendingSince != 1000 {
			t.Fatalf("state = %+v", next)
		}

		next, fire, _ = advance(&next, &r, 95, 1029)
		if fire {
			t.Fatal("fired before the for window elapsed")
		}
		next, fire, _ = advance(&next, &r, 95, 1030)
		if !fire {
			t.Fatal("did not fire when the for window elapsed")
		}
	})

	t.Run("hysteresis keeps a firing rule active", func(t *testing.T) {
		firing := base
		firing.Status = store.RuleStateFiring
		firing.FiringSince = 900
		r := *rule
		r.Hysteresis = 5

		next, _, resolved := advance(&firing, &r, 88, 1000)
		if resolved {
			t.Fatal("resolved inside the hysteresis band")
		}
		if next.Status != store.RuleStateFiring {
			t.Fatalf("status = %q", next.Status)
		}

		next, _, resolved = advance(&firing, &r, 84, 1000)
		if !resolved || next.Status != store.RuleStateOK {
			t.Fatalf("resolved=%v status=%q", resolved, next.Status)
		}
	})

	t.Run("cooldown suppresses refiring", func(t *testing.T) {
		prev := base
		prev.LastResolvedAt = 1000
		next, fire, _ := advance(&prev, rule, 95, 1030)
		if fire {
			t.Fatal("fired during cooldown")
		}
		if next.Status != store.RuleStateOK {
			t.Fatalf("status = %q", next.Status)
		}
		if _, fire, _ = advance(&prev, rule, 95, 1061); !fire {
			t.Fatal("did not fire after cooldown")
		}
	})
}

func TestEvaluateOpensAndResolvesIncident(t *testing.T) {
	st := newTestStore(t)
	node := createTestNode(t, st, "web-1")
	ctx := context.Background()

	now := time.Now().Unix()
	ingestTestSample(t, st, node, now, 10)

	rule := &store.AlertRule{
		Name: "CPU high", Metric: MetricCPU, Operator: OpGT, Threshold: 90,
		Severity: store.SeverityCritical, Scope: store.RuleScopeGlobal, Enabled: true,
	}
	if _, err := st.CreateRule(ctx, rule); err != nil {
		t.Fatal(err)
	}

	eng := testEngine(st, now)
	// First pass: below threshold, no incident.
	if res, err := eng.Evaluate(ctx); err != nil || res.Fired != 0 {
		t.Fatalf("evaluate: %+v, %v", res, err)
	}

	// Ingest a hot sample.
	ingestTestSample(t, st, node, now+10, 95)
	eng.now = func() time.Time { return time.Unix(now+10, 0) }
	res, err := eng.Evaluate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fired != 1 {
		t.Fatalf("fired = %d, want 1", res.Fired)
	}

	incidents, err := st.ListIncidents(ctx, "open", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(incidents) != 1 {
		t.Fatalf("open incidents = %d, want 1", len(incidents))
	}
	if incidents[0].Title != "CPU above 90.0% on web-1" {
		t.Fatalf("title = %q", incidents[0].Title)
	}
	if incidents[0].Snapshot == nil {
		t.Fatal("incident snapshot is empty")
	}

	// A second pass must not duplicate the incident.
	eng.now = func() time.Time { return time.Unix(now+20, 0) }
	if res, err := eng.Evaluate(ctx); err != nil || res.Fired != 0 {
		t.Fatalf("second evaluate: %+v, %v", res, err)
	}
	incidents, _ = st.ListIncidents(ctx, "open", 10)
	if len(incidents) != 1 {
		t.Fatalf("open incidents after re-evaluation = %d, want 1", len(incidents))
	}

	// Recovery resolves it.
	ingestTestSample(t, st, node, now+30, 5)
	eng.now = func() time.Time { return time.Unix(now+30, 0) }
	res, err = eng.Evaluate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Resolved != 1 {
		t.Fatalf("resolved = %d, want 1", res.Resolved)
	}
	open, err := st.ListIncidents(ctx, "open", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 0 {
		t.Fatalf("open incidents after recovery = %d", len(open))
	}
	resolved, _ := st.ListIncidents(ctx, "resolved", 10)
	if len(resolved) != 1 || resolved[0].ResolvedAt == nil {
		t.Fatalf("resolved incidents = %+v", resolved)
	}
}

func TestForWindowDelaysFiring(t *testing.T) {
	st := newTestStore(t)
	node := createTestNode(t, st, "web-1")
	ctx := context.Background()

	now := time.Now().Unix()
	ingestTestSample(t, st, node, now, 95)

	rule := &store.AlertRule{
		Name: "CPU high", Metric: MetricCPU, Operator: OpGT, Threshold: 90,
		ForSeconds: 30, Severity: store.SeverityWarning,
		Scope: store.RuleScopeGlobal, Enabled: true,
	}
	if _, err := st.CreateRule(ctx, rule); err != nil {
		t.Fatal(err)
	}

	eng := testEngine(st, now)
	if res, err := eng.Evaluate(ctx); err != nil || res.Fired != 0 {
		t.Fatalf("first evaluate: %+v, %v", res, err)
	}
	state, err := st.RuleState(ctx, rule.ID, node.ID)
	if err != nil || state.Status != store.RuleStatePending {
		t.Fatalf("state = %+v, %v", state, err)
	}

	eng.now = func() time.Time { return time.Unix(now+29, 0) }
	if res, err := eng.Evaluate(ctx); err != nil || res.Fired != 0 {
		t.Fatalf("evaluate at +29s: %+v, %v", res, err)
	}
	eng.now = func() time.Time { return time.Unix(now+30, 0) }
	if res, err := eng.Evaluate(ctx); err != nil || res.Fired != 1 {
		t.Fatalf("evaluate at +30s: %+v, %v", res, err)
	}
}

func TestOfflineAlertResolvesWhenNodeReturns(t *testing.T) {
	st := newTestStore(t)
	node := createTestNode(t, st, "web-1")
	ctx := context.Background()

	now := time.Now().Unix()
	ingestTestSample(t, st, node, now, 10)
	ingestTestSample(t, st, node, now+1, 10)

	eng := testEngine(st, now+120)
	// The node has not reported for two minutes, so the offline rule fires
	// without waiting for the maintenance presence job.
	res, err := eng.Evaluate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fired != 1 {
		t.Fatalf("fired = %d, want 1", res.Fired)
	}

	ingestTestSample(t, st, node, now+121, 10)
	eng.now = func() time.Time { return time.Unix(now+121, 0) }
	res, err = eng.Evaluate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Resolved != 1 {
		t.Fatalf("resolved = %d, want 1", res.Resolved)
	}
}

func TestDispatchDeliversOnceAndRetries(t *testing.T) {
	st := newTestStore(t)
	node := createTestNode(t, st, "web-1")
	ctx := context.Background()

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	channel := &store.NotificationChannel{
		Name: "hook", Kind: "webhook", Enabled: true,
		Config: map[string]string{"url": server.URL},
	}
	if _, err := st.CreateChannel(ctx, channel); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	ingestTestSample(t, st, node, now, 10)

	rule := &store.AlertRule{
		Name: "CPU high", Metric: MetricCPU, Operator: OpGT, Threshold: 90,
		Severity: store.SeverityCritical, Scope: store.RuleScopeGlobal, Enabled: true,
	}
	if _, err := st.CreateRule(ctx, rule); err != nil {
		t.Fatal(err)
	}

	eng := testEngine(st, now)
	ingestTestSample(t, st, node, now+1, 99)
	eng.now = func() time.Time { return time.Unix(now+1, 0) }
	if _, err := eng.Evaluate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := eng.Dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}

	// A second evaluation and dispatch must not send a duplicate opened event.
	eng.now = func() time.Time { return time.Unix(now+2, 0) }
	if _, err := eng.Evaluate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := eng.Dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("duplicate delivery: requests = %d, want 1", got)
	}

	// Recovery enqueues a resolved event.
	ingestTestSample(t, st, node, now+3, 10)
	eng.now = func() time.Time { return time.Unix(now+3, 0) }
	if _, err := eng.Evaluate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := eng.Dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests after resolve = %d, want 2", got)
	}
}

func TestQuietHoursSuppressDelivery(t *testing.T) {
	st := newTestStore(t)
	node := createTestNode(t, st, "web-1")
	ctx := context.Background()

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	if _, err := st.CreateChannel(ctx, &store.NotificationChannel{
		Name: "hook", Kind: "webhook", Enabled: true,
		Config: map[string]string{"url": server.URL},
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	ingestTestSample(t, st, node, now, 10)
	if _, err := st.CreateRule(ctx, &store.AlertRule{
		Name: "CPU high", Metric: MetricCPU, Operator: OpGT, Threshold: 90,
		Severity: store.SeverityCritical, Scope: store.RuleScopeGlobal, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	eng := testEngine(st, now)
	eng.opts.QuietHours = "00:00-23:59"
	ingestTestSample(t, st, node, now+1, 99)
	eng.now = func() time.Time { return time.Unix(now+1, 0) }
	if _, err := eng.Evaluate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := eng.Dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("quiet hours delivered %d notifications", got)
	}

	var status string
	if err := st.DB().QueryRowContext(ctx,
		`SELECT status FROM notification_log LIMIT 1`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != store.NotificationSkipped {
		t.Fatalf("status = %q, want skipped", status)
	}
}

func TestBackoff(t *testing.T) {
	want := []time.Duration{
		30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute,
		8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour,
	}
	for i, w := range want {
		if got := backoff(i + 1); got != w {
			t.Fatalf("backoff(%d) = %v, want %v", i+1, got, w)
		}
	}
}

func TestDispatchRetriesAfterFailure(t *testing.T) {
	st := newTestStore(t)
	node := createTestNode(t, st, "web-1")
	ctx := context.Background()
	now := time.Now().Unix()

	var requests atomic.Int32
	failing := atomic.Bool{}
	failing.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if failing.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	channel := &store.NotificationChannel{
		Name: "hook", Kind: "webhook", Enabled: true,
		Config: map[string]string{"url": server.URL},
	}
	if _, err := st.CreateChannel(ctx, channel); err != nil {
		t.Fatal(err)
	}
	rule, err := st.CreateRule(ctx, &store.AlertRule{
		Name: "CPU high", Metric: MetricCPU, Operator: OpGT, Threshold: 90,
		Severity: store.SeverityCritical, Scope: store.RuleScopeGlobal, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, inc, err := st.OpenIncident(ctx, &store.Incident{
		RuleID: rule.ID, NodeID: node.ID, Severity: store.SeverityCritical,
		Title: "CPU high", StartedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnqueueNotification(ctx, inc.ID, channel.ID, "opened", now); err != nil {
		t.Fatal(err)
	}

	eng := testEngine(st, now)
	if err := eng.Dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
	// The retry is scheduled 30s out, so an immediate pass must not resend.
	if err := eng.Dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("early retry: requests = %d, want 1", got)
	}

	failing.Store(false)
	eng.now = func() time.Time { return time.Unix(now+31, 0) }
	if err := eng.Dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests after backoff = %d, want 2", got)
	}
	var status string
	var attempts int
	if err := st.DB().QueryRowContext(ctx,
		`SELECT status, attempts FROM notification_log LIMIT 1`).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != store.NotificationSent || attempts != 1 {
		t.Fatalf("notification status = %q attempts = %d", status, attempts)
	}
}

func TestMaintenanceWindowSuppressesDelivery(t *testing.T) {
	st := newTestStore(t)
	node := createTestNode(t, st, "web-1")
	ctx := context.Background()
	now := time.Now().Unix()

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	channel := &store.NotificationChannel{
		Name: "hook", Kind: "webhook", Enabled: true,
		Config: map[string]string{"url": server.URL},
	}
	if _, err := st.CreateChannel(ctx, channel); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateMaintenanceWindow(ctx, &store.MaintenanceWindow{
		Name: "patching", StartsAt: now - 60, EndsAt: now + 600,
		Scope: store.RuleScopeNode, NodeID: node.ID,
	}); err != nil {
		t.Fatal(err)
	}
	rule, err := st.CreateRule(ctx, &store.AlertRule{
		Name: "CPU high", Metric: MetricCPU, Operator: OpGT, Threshold: 90,
		Severity: store.SeverityWarning, Scope: store.RuleScopeGlobal, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, inc, err := st.OpenIncident(ctx, &store.Incident{
		RuleID: rule.ID, NodeID: node.ID, Severity: store.SeverityWarning,
		Title: "CPU high", StartedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnqueueNotification(ctx, inc.ID, channel.ID, "opened", now); err != nil {
		t.Fatal(err)
	}

	eng := testEngine(st, now)
	if err := eng.Dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("maintenance window delivered %d notifications", got)
	}
	var status string
	if err := st.DB().QueryRowContext(ctx,
		`SELECT status FROM notification_log LIMIT 1`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != store.NotificationSkipped {
		t.Fatalf("status = %q, want skipped", status)
	}
}

func TestDeadmanHeartbeat(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Tocsin-Hub"); got != "https://hub.example.com" {
			t.Errorf("hub header = %q", got)
		}
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	eng := New(newTestStore(t), slog.New(slog.NewTextHandler(io.Discard, nil)), Options{
		DeadmanURL: server.URL,
		HubURL:     "https://hub.example.com",
	})
	if err := eng.sendHeartbeat(context.Background()); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("heartbeat hits = %d, want 1", hits.Load())
	}
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tocsin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return st
}

func createTestNode(t *testing.T, st *store.Store, name string) *store.Node {
	t.Helper()
	node, err := st.CreateNode(context.Background(), name, map[string]string{"role": "web"}, []byte("hash-"+name))
	if err != nil {
		t.Fatal(err)
	}
	return node
}

func ingestTestSample(t *testing.T, st *store.Store, node *store.Node, ts int64, cpu float64) {
	t.Helper()
	batch := &ingest.Batch{
		Version: ingest.Version,
		Node:    ingest.NodeInfo{Hostname: node.Name, OS: "linux", Arch: "amd64"},
		Samples: []ingest.Sample{{
			TS: ts, CPUPercent: cpu, Load1: 1, Load5: 1, Load15: 1,
			MemTotal: 1000, MemUsed: 500, MemAvailable: 500,
			SwapTotal: 100, SwapUsed: 10,
			Processes: []ingest.Process{{PID: 42, Name: "mysql", CPUPercent: 80, MemBytes: 1024}},
		}},
	}
	if _, err := st.Ingest(context.Background(), node.ID, batch, ts); err != nil {
		t.Fatal(err)
	}
}

func testEngine(st *store.Store, now int64) *Engine {
	eng := New(st, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{
		OfflineAfter: 60 * time.Second,
	})
	eng.now = func() time.Time { return time.Unix(now, 0) }
	return eng
}
