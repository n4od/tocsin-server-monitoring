package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func TestAlertAPIsRequireAuth(t *testing.T) {
	e := newBareEnv(t)
	for _, path := range []string{"/api/v1/rules", "/api/v1/incidents", "/api/v1/channels", "/api/v1/maintenance"} {
		status, _, _ := e.get(t, path)
		if status != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401", path, status)
		}
	}
}

func TestRuleCRUDViaAPI(t *testing.T) {
	e := newEnv(t)

	payload := map[string]any{
		"name": "CPU high", "metric": "cpu_pct", "operator": ">",
		"threshold": 90, "for_seconds": 30, "severity": "warning",
		"scope": "global", "enabled": true,
	}
	status, _, body := e.request(t, http.MethodPost, "/api/v1/rules", payload, true)
	if status != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", status, body)
	}
	var created store.AlertRule
	decode(t, body, &created)
	if created.ID == "" || created.Name != "CPU high" {
		t.Fatalf("created = %+v", created)
	}

	status, _, body = e.request(t, http.MethodGet, "/api/v1/rules", nil, false)
	if status != http.StatusOK {
		t.Fatalf("list status = %d", status)
	}
	var list struct {
		Rules   []store.AlertRule `json:"rules"`
		Metrics []string          `json:"metrics"`
	}
	decode(t, body, &list)
	if len(list.Rules) < 2 {
		t.Fatalf("rules = %d, want builtin plus created", len(list.Rules))
	}
	if len(list.Metrics) == 0 {
		t.Fatal("metrics metadata missing")
	}

	payload["threshold"] = 80
	payload["severity"] = "critical"
	status, _, body = e.request(t, http.MethodPut, "/api/v1/rules/"+created.ID, payload, true)
	if status != http.StatusOK {
		t.Fatalf("update status = %d, body = %s", status, body)
	}
	var updated store.AlertRule
	decode(t, body, &updated)
	if updated.Threshold != 80 || updated.Severity != "critical" {
		t.Fatalf("updated = %+v", updated)
	}

	status, _, _ = e.request(t, http.MethodDelete, "/api/v1/rules/"+created.ID, nil, true)
	if status != http.StatusNoContent {
		t.Fatalf("delete status = %d", status)
	}

	// The built-in offline rule is protected.
	status, _, body = e.request(t, http.MethodDelete, "/api/v1/rules/rule_builtin_node_offline", nil, true)
	if status != http.StatusBadRequest {
		t.Fatalf("builtin delete status = %d, body = %s", status, body)
	}
}

func TestRuleRequiresCSRF(t *testing.T) {
	e := newEnv(t)
	status, _, _ := e.request(t, http.MethodPost, "/api/v1/rules", map[string]any{
		"name": "CPU high", "metric": "cpu_pct", "operator": ">",
		"threshold": 90, "severity": "warning", "scope": "global",
	}, false)
	if status != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", status)
	}
}

func TestRuleValidationRejectsBadMetric(t *testing.T) {
	e := newEnv(t)
	status, _, body := e.request(t, http.MethodPost, "/api/v1/rules", map[string]any{
		"name": "bogus", "metric": "made_up", "operator": ">",
		"threshold": 1, "severity": "warning", "scope": "global",
	}, true)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", status, body)
	}
}

func TestIncidentAcknowledgeAndResolve(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	rule, err := e.st.CreateRule(ctx, &store.AlertRule{
		Name: "CPU high", Metric: "cpu_pct", Operator: ">", Threshold: 90,
		Severity: store.SeverityCritical, Scope: store.RuleScopeGlobal, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	inc := &store.Incident{
		RuleID: rule.ID, NodeID: "", Severity: store.SeverityCritical,
		Title: "CPU high", Summary: "observed 99%", Value: 99,
		StartedAt: time.Now().Unix(),
	}
	opened, inc, err := e.st.OpenIncident(ctx, inc)
	if err != nil || !opened {
		t.Fatalf("open incident: %v", err)
	}

	status, _, body := e.request(t, http.MethodPost, "/api/v1/incidents/"+inc.ID+"/ack", nil, true)
	if status != http.StatusOK {
		t.Fatalf("ack status = %d, body = %s", status, body)
	}
	var acked store.Incident
	decode(t, body, &acked)
	if acked.Status != store.IncidentAcknowledged || acked.AcknowledgedBy != "admin" {
		t.Fatalf("acked = %+v", acked)
	}

	status, _, body = e.request(t, http.MethodPost, "/api/v1/incidents/"+inc.ID+"/resolve", nil, true)
	if status != http.StatusOK {
		t.Fatalf("resolve status = %d, body = %s", status, body)
	}
	var resolved store.Incident
	decode(t, body, &resolved)
	if resolved.Status != store.IncidentResolved || resolved.ResolvedAt == nil {
		t.Fatalf("resolved = %+v", resolved)
	}
	if len(resolved.Events) < 2 {
		t.Fatalf("events = %+v", resolved.Events)
	}

	status, _, _ = e.request(t, http.MethodPost, "/api/v1/incidents/"+inc.ID+"/resolve", nil, true)
	if status != http.StatusConflict {
		t.Fatalf("second resolve status = %d, want 409", status)
	}
}

func TestChannelSecretsAreRedacted(t *testing.T) {
	e := newEnv(t)
	status, _, body := e.request(t, http.MethodPost, "/api/v1/channels", map[string]any{
		"name": "ops", "kind": "telegram", "enabled": true,
		"config": map[string]string{"token": "secret-token", "chat_id": "123"},
	}, true)
	if status != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", status, body)
	}
	var created store.NotificationChannel
	decode(t, body, &created)
	if created.Config["token"] != "•••" {
		t.Fatalf("token not redacted: %q", created.Config["token"])
	}
	stored, err := e.st.ChannelByID(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Config["token"] != "secret-token" {
		t.Fatalf("stored token = %q", stored.Config["token"])
	}

	// Re-submitting the redacted placeholder keeps the stored secret.
	status, _, body = e.request(t, http.MethodPut, "/api/v1/channels/"+created.ID, map[string]any{
		"name": "ops", "kind": "telegram", "enabled": true,
		"config": map[string]string{"token": "•••", "chat_id": "456"},
	}, true)
	if status != http.StatusOK {
		t.Fatalf("update status = %d, body = %s", status, body)
	}
	stored, err = e.st.ChannelByID(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Config["token"] != "secret-token" || stored.Config["chat_id"] != "456" {
		t.Fatalf("stored config = %+v", stored.Config)
	}
}

func TestChannelTestSendsMessage(t *testing.T) {
	e := newEnv(t)
	received := make(chan struct{}, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case received <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer hook.Close()

	status, _, body := e.request(t, http.MethodPost, "/api/v1/channels", map[string]any{
		"name": "hook", "kind": "webhook", "enabled": true,
		"config": map[string]string{"url": hook.URL},
	}, true)
	if status != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", status, body)
	}
	var created store.NotificationChannel
	decode(t, body, &created)

	status, _, body = e.request(t, http.MethodPost, "/api/v1/channels/"+created.ID+"/test", nil, true)
	if status != http.StatusOK {
		t.Fatalf("test status = %d, body = %s", status, body)
	}
	select {
	case <-received:
	case <-time.After(2 * time.Second):
		t.Fatal("webhook did not receive the test message")
	}
}

func TestMaintenanceWindowCRUD(t *testing.T) {
	e := newEnv(t)
	now := time.Now().Unix()

	status, _, body := e.request(t, http.MethodPost, "/api/v1/maintenance", map[string]any{
		"name": "patch window", "starts_at": now, "ends_at": now + 3600,
		"scope": "global",
	}, true)
	if status != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", status, body)
	}
	var window store.MaintenanceWindow
	decode(t, body, &window)
	if window.ID == "" || window.Name != "patch window" {
		t.Fatalf("window = %+v", window)
	}

	status, _, body = e.get(t, "/api/v1/maintenance")
	if status != http.StatusOK {
		t.Fatalf("list status = %d", status)
	}
	var list struct {
		Windows []store.MaintenanceWindow `json:"windows"`
	}
	decode(t, body, &list)
	if len(list.Windows) != 1 {
		t.Fatalf("windows = %d", len(list.Windows))
	}

	status, _, _ = e.request(t, http.MethodDelete, "/api/v1/maintenance/"+window.ID, nil, true)
	if status != http.StatusNoContent {
		t.Fatalf("delete status = %d", status)
	}
}

func TestAlertSummary(t *testing.T) {
	e := newEnv(t)
	status, _, body := e.get(t, "/api/v1/alerts/summary")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	var summary struct {
		Open         int `json:"open_incidents"`
		Acknowledged int `json:"acknowledged_incidents"`
		EnabledRules int `json:"enabled_rules"`
	}
	decode(t, body, &summary)
	if summary.EnabledRules < 1 {
		t.Fatalf("enabled rules = %d, want at least the builtin rule", summary.EnabledRules)
	}
}
