package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func TestIngestCapturesLatestProcesses(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	node, err := st.CreateNode(ctx, "web-1", nil, []byte("hash"))
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	batch := sampleBatch(now)
	batch.Samples[2].Processes = []ingest.Process{
		{PID: 42, Name: "mysql", CPUPercent: 80, MemBytes: 4096},
		{PID: 7, Name: "systemd", CPUPercent: 1, MemBytes: 1024},
	}
	if _, err := st.Ingest(ctx, node.ID, batch, now); err != nil {
		t.Fatal(err)
	}
	procs, err := st.NodeProcesses(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 2 || procs[0].PID != 42 || procs[0].Name != "mysql" {
		t.Fatalf("processes = %+v", procs)
	}
	if procs[0].Rank != 0 || procs[0].CollectedAt != now {
		t.Fatalf("process metadata = %+v", procs[0])
	}

	// An older replay must not overwrite the newer process snapshot.
	older := &ingest.Batch{
		Version: ingest.Version,
		Node:    ingest.NodeInfo{Hostname: "web-1", OS: "linux", Arch: "amd64"},
		Samples: []ingest.Sample{{
			TS: now - 3600, CPUPercent: 1,
			Processes: []ingest.Process{{PID: 999, Name: "old", CPUPercent: 5}},
		}},
	}
	if _, err := st.Ingest(ctx, node.ID, older, now); err != nil {
		t.Fatal(err)
	}
	procs, _ = st.NodeProcesses(ctx, node.ID)
	if len(procs) != 2 || procs[0].PID != 42 {
		t.Fatalf("older batch overwrote processes: %+v", procs)
	}
}

func TestAlertRuleValidationAndConflict(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()

	rule, err := st.CreateRule(ctx, &store.AlertRule{
		Name: "CPU high", Metric: "cpu_pct", Operator: ">", Threshold: 90,
		Severity: store.SeverityWarning, Scope: store.RuleScopeGlobal, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rule.ID == "" || !strings.HasPrefix(rule.ID, "r_") {
		t.Fatalf("rule id = %q", rule.ID)
	}
	if _, err := st.CreateRule(ctx, &store.AlertRule{
		Name: "CPU high", Metric: "load1", Operator: ">", Threshold: 1,
		Severity: store.SeverityWarning, Scope: store.RuleScopeGlobal,
	}); err == nil {
		t.Fatal("expected duplicate name error")
	}

	rule.Threshold = 80
	rule.Enabled = false
	updated, err := st.UpdateRule(ctx, rule)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Threshold != 80 || updated.Enabled {
		t.Fatalf("updated = %+v", updated)
	}

	if ok, err := st.DeleteRule(ctx, rule.ID); err != nil || !ok {
		t.Fatalf("delete: %v %v", ok, err)
	}
	if _, err := st.RuleByID(ctx, rule.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted rule still present: %v", err)
	}
}

func TestMaintenanceWindowMatching(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	web, err := st.CreateNode(ctx, "web-1", map[string]string{"role": "web"}, []byte("h1"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := st.CreateNode(ctx, "db-1", map[string]string{"role": "db"}, []byte("h2"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := st.CreateMaintenanceWindow(ctx, &store.MaintenanceWindow{
		Name: "web patching", StartsAt: now - 10, EndsAt: now + 600,
		Scope: store.RuleScopeLabel, Labels: map[string]string{"role": "web"},
	}); err != nil {
		t.Fatal(err)
	}

	in, name, err := st.InMaintenance(ctx, web, now)
	if err != nil || !in || name != "web patching" {
		t.Fatalf("web in maintenance = %v (%q), %v", in, name, err)
	}
	if in, _, err := st.InMaintenance(ctx, db, now); err != nil || in {
		t.Fatalf("db in maintenance = %v, %v", in, err)
	}

	// A window outside the query time does not match.
	if in, _, err := st.InMaintenance(ctx, web, now+601); err != nil || in {
		t.Fatalf("expired window still active: %v, %v", in, err)
	}
}

func TestIncidentDeduplicationAndNotificationLog(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	rule, err := st.CreateRule(ctx, &store.AlertRule{
		Name: "CPU high", Metric: "cpu_pct", Operator: ">", Threshold: 90,
		Severity: store.SeverityCritical, Scope: store.RuleScopeGlobal, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	inc := &store.Incident{
		RuleID: rule.ID, Severity: store.SeverityCritical,
		Title: "CPU high", StartedAt: now,
	}
	opened, first, err := st.OpenIncident(ctx, inc)
	if err != nil || !opened {
		t.Fatalf("open: %v", err)
	}
	opened, second, err := st.OpenIncident(ctx, inc)
	if err != nil || opened {
		t.Fatalf("second open: opened=%v err=%v", opened, err)
	}
	if first.ID != second.ID {
		t.Fatalf("different incidents: %s vs %s", first.ID, second.ID)
	}

	ch, err := st.CreateChannel(ctx, &store.NotificationChannel{
		Name: "hook", Kind: "webhook", Enabled: true,
		Config: map[string]string{"url": "http://example.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	created, err := st.EnqueueNotification(ctx, first.ID, ch.ID, "opened", now)
	if err != nil || !created {
		t.Fatalf("enqueue: %v %v", created, err)
	}
	created, err = st.EnqueueNotification(ctx, first.ID, ch.ID, "opened", now)
	if err != nil || created {
		t.Fatalf("duplicate enqueue: %v %v", created, err)
	}

	due, err := st.DueNotifications(ctx, now, 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %d, %v", len(due), err)
	}
	if due[0].Incident.Title != "CPU high" || due[0].Channel.Name != "hook" {
		t.Fatalf("due payload = %+v", due[0])
	}
}
