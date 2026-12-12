package server

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/alerts"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

const (
	maxRuleSeconds    = int64(7 * 24 * 3600)
	maxWindowDuration = int64(90 * 24 * 3600)
	redactedSecret    = "•••"
	maxTemplateLength = 4096
)

// handleRules lists every alert rule.
func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.store.ListRules(r.Context())
	if err != nil {
		s.log.Error("list rules", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load rules"})
		return
	}
	if rules == nil {
		rules = []store.AlertRule{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rules":     rules,
		"metrics":   []string{alerts.MetricCPU, alerts.MetricLoad1, alerts.MetricLoad5, alerts.MetricLoad15, alerts.MetricMem, alerts.MetricSwap, alerts.MetricDisk, alerts.MetricNetRx, alerts.MetricNetTx, alerts.MetricDiskRead, alerts.MetricDiskWrite, alerts.MetricReadIOPS, alerts.MetricWriteIOPS, alerts.MetricNodeOffline},
		"operators": []string{alerts.OpGT, alerts.OpGTE, alerts.OpLT, alerts.OpLTE, alerts.OpEQ, alerts.OpNEQ},
	})
}

// handleRule returns one rule.
func (s *Server) handleRule(w http.ResponseWriter, r *http.Request) {
	rule, err := s.store.RuleByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "rule not found"})
		return
	}
	if err != nil {
		s.log.Error("get rule", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load rule"})
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

type ruleRequest struct {
	Name            string            `json:"name"`
	Metric          string            `json:"metric"`
	Operator        string            `json:"operator"`
	Target          string            `json:"target"`
	Threshold       float64           `json:"threshold"`
	ForSeconds      int64             `json:"for_seconds"`
	Severity        string            `json:"severity"`
	Scope           string            `json:"scope"`
	NodeID          string            `json:"node_id"`
	Labels          map[string]string `json:"labels"`
	Hysteresis      float64           `json:"hysteresis"`
	CooldownSeconds int64             `json:"cooldown_seconds"`
	Enabled         *bool             `json:"enabled"`
}

func (s *Server) handleRuleCreate(w http.ResponseWriter, r *http.Request) {
	var req ruleRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	rule, err := s.ruleFromRequest(r, nil, &req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	created, err := s.store.CreateRule(r.Context(), rule)
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a rule with that name already exists"})
		return
	}
	if err != nil {
		s.log.Error("create rule", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create rule"})
		return
	}
	s.audit(r, authUser(r).Username, "alert.rule_created", created.Name, created.Metric, "")
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleRuleUpdate(w http.ResponseWriter, r *http.Request) {
	existing, err := s.store.RuleByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "rule not found"})
		return
	}
	if err != nil {
		s.log.Error("update rule: load", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load rule"})
		return
	}

	var req ruleRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	rule, err := s.ruleFromRequest(r, existing, &req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	updated, err := s.store.UpdateRule(r.Context(), rule)
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a rule with that name already exists"})
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "rule not found"})
		return
	}
	if err != nil {
		s.log.Error("update rule", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update rule"})
		return
	}
	s.audit(r, authUser(r).Username, "alert.rule_updated", updated.Name, updated.Metric, "")
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRuleDelete(w http.ResponseWriter, r *http.Request) {
	existing, err := s.store.RuleByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "rule not found"})
		return
	}
	if err != nil {
		s.log.Error("delete rule: load", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load rule"})
		return
	}
	if existing.Builtin {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the built-in offline rule cannot be deleted; disable it instead"})
		return
	}
	removed, err := s.store.DeleteRule(r.Context(), existing.ID)
	if err != nil {
		s.log.Error("delete rule", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete rule"})
		return
	}
	if !removed {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "rule not found"})
		return
	}
	s.audit(r, authUser(r).Username, "alert.rule_deleted", existing.Name, existing.Metric, "")
	w.WriteHeader(http.StatusNoContent)
}

// ruleFromRequest validates a dashboard rule payload. When existing is set the
// request is an update; builtin rules keep their identity and only tuning
// fields can change.
func (s *Server) ruleFromRequest(r *http.Request, existing *store.AlertRule, req *ruleRequest) (*store.AlertRule, error) {
	rule := &store.AlertRule{}
	if existing != nil {
		*rule = *existing
	}

	if existing == nil || !existing.Builtin {
		name := strings.TrimSpace(req.Name)
		if name == "" || len(name) > 64 {
			return nil, errors.New("rule name must be 1-64 characters")
		}
		if strings.ContainsAny(name, "\r\n\x00") {
			return nil, errors.New("rule name contains control characters")
		}
		if !alerts.ValidMetric(req.Metric) {
			return nil, fmt.Errorf("unsupported metric %q", req.Metric)
		}
		if !alerts.ValidOperator(req.Operator) {
			return nil, fmt.Errorf("unsupported operator %q", req.Operator)
		}
		if math.IsNaN(req.Threshold) || math.IsInf(req.Threshold, 0) {
			return nil, errors.New("threshold must be a finite number")
		}
		if req.Target != "" && !alerts.DeviceMetric(req.Metric) {
			return nil, fmt.Errorf("metric %q does not accept a target", req.Metric)
		}
		if len(req.Target) > 128 || strings.ContainsAny(req.Target, "\r\n\x00") {
			return nil, errors.New("target must be at most 128 characters without control characters")
		}
		rule.Name = name
		rule.Metric = req.Metric
		rule.Operator = req.Operator
		rule.Target = strings.TrimSpace(req.Target)
		rule.Threshold = req.Threshold
	}

	if req.Severity != store.SeverityInfo && req.Severity != store.SeverityWarning && req.Severity != store.SeverityCritical {
		return nil, errors.New("severity must be info, warning or critical")
	}
	rule.Severity = req.Severity

	// Builtin rules keep their global scope and are always node_offline.
	if existing == nil || !existing.Builtin {
		switch req.Scope {
		case store.RuleScopeGlobal:
			rule.NodeID = ""
			rule.Labels = nil
		case store.RuleScopeNode:
			if strings.TrimSpace(req.NodeID) == "" {
				return nil, errors.New("node scope requires node_id")
			}
			node, err := s.store.FindNode(r.Context(), req.NodeID)
			if errors.Is(err, store.ErrNotFound) {
				return nil, errors.New("node not found")
			}
			if err != nil {
				return nil, err
			}
			rule.NodeID = node.ID
			rule.Labels = nil
		case store.RuleScopeLabel:
			if len(req.Labels) == 0 {
				return nil, errors.New("label scope requires at least one label")
			}
			if err := validateLabels(req.Labels); err != nil {
				return nil, err
			}
			rule.NodeID = ""
			rule.Labels = req.Labels
		default:
			return nil, errors.New("scope must be global, node or label")
		}
		rule.Scope = req.Scope
	}

	if req.ForSeconds < 0 || req.ForSeconds > maxRuleSeconds {
		return nil, errors.New("for_seconds must be between 0 and 7 days")
	}
	if req.CooldownSeconds < 0 || req.CooldownSeconds > maxRuleSeconds {
		return nil, errors.New("cooldown_seconds must be between 0 and 7 days")
	}
	if req.Hysteresis < 0 || math.IsNaN(req.Hysteresis) || math.IsInf(req.Hysteresis, 0) {
		return nil, errors.New("hysteresis must be a non-negative finite number")
	}
	rule.ForSeconds = req.ForSeconds
	rule.CooldownSeconds = req.CooldownSeconds
	rule.Hysteresis = req.Hysteresis

	if req.Enabled != nil {
		rule.Enabled = *req.Enabled
	} else if existing == nil {
		rule.Enabled = true
	}
	return rule, nil
}

// handleIncidents lists incidents. Query: status=open|resolved|all, limit.
func (s *Server) handleIncidents(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "open"
	}
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if _, err := fmt.Sscanf(v, "%d", &limit); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid limit"})
			return
		}
	}
	incidents, err := s.store.ListIncidents(r.Context(), status, limit)
	if err != nil {
		s.log.Error("list incidents", "error", err)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if incidents == nil {
		incidents = []store.Incident{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"incidents": incidents})
}

// handleIncident returns one incident with its timeline.
func (s *Server) handleIncident(w http.ResponseWriter, r *http.Request) {
	inc, err := s.store.IncidentByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "incident not found"})
		return
	}
	if err != nil {
		s.log.Error("get incident", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load incident"})
		return
	}
	writeJSON(w, http.StatusOK, inc)
}

func (s *Server) handleIncidentAck(w http.ResponseWriter, r *http.Request) {
	user := authUser(r)
	inc, err := s.store.IncidentByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "incident not found"})
		return
	}
	if err != nil {
		s.log.Error("ack incident: load", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load incident"})
		return
	}
	now := time.Now().Unix()
	changed, err := s.store.AcknowledgeIncident(r.Context(), inc.ID, user.Username, now)
	if err != nil {
		s.log.Error("ack incident", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not acknowledge incident"})
		return
	}
	if !changed {
		if inc.Status == store.IncidentResolved {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "incident is already resolved"})
			return
		}
		writeJSON(w, http.StatusOK, inc)
		return
	}
	if err := s.store.AddIncidentEvent(r.Context(), inc.ID, "acknowledged", user.Username, "acknowledged from dashboard", now); err != nil {
		s.log.Error("ack incident: event", "error", err)
	}
	s.audit(r, user.Username, "alert.incident_acknowledged", inc.ID, inc.Title, "")
	updated, err := s.store.IncidentByID(r.Context(), inc.ID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"id": inc.ID, "status": store.IncidentAcknowledged})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleIncidentResolve(w http.ResponseWriter, r *http.Request) {
	user := authUser(r)
	inc, err := s.store.IncidentByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "incident not found"})
		return
	}
	if err != nil {
		s.log.Error("resolve incident: load", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load incident"})
		return
	}
	now := time.Now().Unix()
	changed, err := s.store.ResolveIncident(r.Context(), inc.ID, now)
	if err != nil {
		s.log.Error("resolve incident", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not resolve incident"})
		return
	}
	if !changed {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "incident is already resolved"})
		return
	}
	if err := s.store.AddIncidentEvent(r.Context(), inc.ID, "resolved", user.Username, "resolved from dashboard", now); err != nil {
		s.log.Error("resolve incident: event", "error", err)
	}
	s.audit(r, user.Username, "alert.incident_resolved", inc.ID, inc.Title, "")
	updated, err := s.store.IncidentByID(r.Context(), inc.ID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"id": inc.ID, "status": store.IncidentResolved})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleAlertSummary counts open incidents and rules for the dashboard nav.
func (s *Server) handleAlertSummary(w http.ResponseWriter, r *http.Request) {
	open, acknowledged, err := s.store.IncidentCounts(r.Context())
	if err != nil {
		s.log.Error("alert summary", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load alert summary"})
		return
	}
	rules, err := s.store.ListRules(r.Context())
	if err != nil {
		s.log.Error("alert summary: rules", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load alert summary"})
		return
	}
	enabled := 0
	for _, rule := range rules {
		if rule.Enabled {
			enabled++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"open_incidents":         open,
		"acknowledged_incidents": acknowledged,
		"enabled_rules":          enabled,
	})
}

// handleChannels lists delivery channels with secrets redacted.
func (s *Server) handleChannels(w http.ResponseWriter, r *http.Request) {
	channels, err := s.store.ListChannels(r.Context())
	if err != nil {
		s.log.Error("list channels", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load channels"})
		return
	}
	for i := range channels {
		redactChannel(&channels[i])
	}
	if channels == nil {
		channels = []store.NotificationChannel{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
}

func redactChannel(c *store.NotificationChannel) {
	if c.Config == nil {
		return
	}
	for _, key := range []string{"token", "secret"} {
		if c.Config[key] != "" {
			c.Config[key] = redactedSecret
		}
	}
}

type channelRequest struct {
	Name    string            `json:"name"`
	Kind    string            `json:"kind"`
	Config  map[string]string `json:"config"`
	Enabled *bool             `json:"enabled"`
}

func (s *Server) handleChannelCreate(w http.ResponseWriter, r *http.Request) {
	var req channelRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ch, err := s.channelFromRequest(&req, nil)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	created, err := s.store.CreateChannel(r.Context(), ch)
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a channel with that name already exists"})
		return
	}
	if err != nil {
		s.log.Error("create channel", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create channel"})
		return
	}
	redactChannel(created)
	s.audit(r, authUser(r).Username, "alert.channel_created", created.Name, created.Kind, "")
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleChannelUpdate(w http.ResponseWriter, r *http.Request) {
	existing, err := s.store.ChannelByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
		return
	}
	if err != nil {
		s.log.Error("update channel: load", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load channel"})
		return
	}
	var req channelRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ch, err := s.channelFromRequest(&req, existing)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	updated, err := s.store.UpdateChannel(r.Context(), ch)
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a channel with that name already exists"})
		return
	}
	if err != nil {
		s.log.Error("update channel", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update channel"})
		return
	}
	redactChannel(updated)
	s.audit(r, authUser(r).Username, "alert.channel_updated", updated.Name, updated.Kind, "")
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleChannelDelete(w http.ResponseWriter, r *http.Request) {
	existing, err := s.store.ChannelByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
		return
	}
	if err != nil {
		s.log.Error("delete channel: load", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load channel"})
		return
	}
	if _, err := s.store.DeleteChannel(r.Context(), existing.ID); err != nil {
		s.log.Error("delete channel", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete channel"})
		return
	}
	s.audit(r, authUser(r).Username, "alert.channel_deleted", existing.Name, existing.Kind, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChannelTest(w http.ResponseWriter, r *http.Request) {
	existing, err := s.store.ChannelByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "channel not found"})
		return
	}
	if err != nil {
		s.log.Error("test channel: load", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load channel"})
		return
	}
	if s.alerts == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "alert engine is not running"})
		return
	}
	if err := s.alerts.SendTest(r.Context(), existing.ID); err != nil {
		s.audit(r, authUser(r).Username, "alert.channel_test_failed", existing.Name, err.Error(), "")
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	s.audit(r, authUser(r).Username, "alert.channel_tested", existing.Name, "test message sent", "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
}

func (s *Server) channelFromRequest(req *channelRequest, existing *store.NotificationChannel) (*store.NotificationChannel, error) {
	ch := &store.NotificationChannel{}
	if existing != nil {
		ch = existing
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 64 || strings.ContainsAny(name, "\r\n\x00") {
		return nil, errors.New("channel name must be 1-64 characters without control characters")
	}
	kind := strings.TrimSpace(req.Kind)
	switch kind {
	case "telegram", "discord", "webhook":
	default:
		return nil, errors.New("kind must be telegram, discord or webhook")
	}
	ch.Name = name
	ch.Kind = kind

	config := map[string]string{}
	for k, v := range req.Config {
		if len(v) > 4096 || strings.ContainsAny(v, "\r\x00") {
			return nil, fmt.Errorf("config value %q is too long or contains control characters", k)
		}
		config[k] = strings.TrimSpace(v)
	}
	if existing != nil {
		// Empty or redacted secrets mean "keep the stored value".
		for _, key := range []string{"token", "secret"} {
			if config[key] == "" || config[key] == redactedSecret {
				config[key] = existing.Config[key]
			}
		}
	}
	if tmpl := config["template"]; len(tmpl) > maxTemplateLength {
		return nil, fmt.Errorf("template must be at most %d characters", maxTemplateLength)
	}
	switch kind {
	case "telegram":
		if config["token"] == "" || config["chat_id"] == "" {
			return nil, errors.New("telegram channels require token and chat_id")
		}
	case "discord":
		if err := validateWebhookURL(config["url"]); err != nil {
			return nil, err
		}
	case "webhook":
		if err := validateWebhookURL(config["url"]); err != nil {
			return nil, err
		}
	}
	ch.Config = config
	if req.Enabled != nil {
		ch.Enabled = *req.Enabled
	} else if existing == nil {
		ch.Enabled = true
	}
	return ch, nil
}

func validateWebhookURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("url must be an absolute http(s) URL")
	}
	return nil
}

// handleMaintenance lists suppression windows.
func (s *Server) handleMaintenance(w http.ResponseWriter, r *http.Request) {
	windows, err := s.store.ListMaintenanceWindows(r.Context())
	if err != nil {
		s.log.Error("list maintenance windows", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load maintenance windows"})
		return
	}
	if windows == nil {
		windows = []store.MaintenanceWindow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"windows": windows})
}

type maintenanceRequest struct {
	Name     string            `json:"name"`
	StartsAt int64             `json:"starts_at"`
	EndsAt   int64             `json:"ends_at"`
	Scope    string            `json:"scope"`
	NodeID   string            `json:"node_id"`
	Labels   map[string]string `json:"labels"`
}

func (s *Server) handleMaintenanceCreate(w http.ResponseWriter, r *http.Request) {
	var req maintenanceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 64 || strings.ContainsAny(name, "\r\n\x00") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name must be 1-64 characters without control characters"})
		return
	}
	if req.StartsAt <= 0 || req.EndsAt <= req.StartsAt || req.EndsAt-req.StartsAt > maxWindowDuration {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "window must start in the past/future and last between 1 second and 90 days"})
		return
	}
	wnd := &store.MaintenanceWindow{
		Name:     name,
		StartsAt: req.StartsAt,
		EndsAt:   req.EndsAt,
		Scope:    req.Scope,
	}
	switch req.Scope {
	case store.RuleScopeGlobal:
	case store.RuleScopeNode:
		node, err := s.store.FindNode(r.Context(), req.NodeID)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "node not found"})
			return
		}
		if err != nil {
			s.log.Error("maintenance: find node", "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create maintenance window"})
			return
		}
		wnd.NodeID = node.ID
	case store.RuleScopeLabel:
		if len(req.Labels) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "label scope requires at least one label"})
			return
		}
		if err := validateLabels(req.Labels); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		wnd.Labels = req.Labels
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "scope must be global, node or label"})
		return
	}
	created, err := s.store.CreateMaintenanceWindow(r.Context(), wnd)
	if err != nil {
		s.log.Error("create maintenance window", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create maintenance window"})
		return
	}
	s.audit(r, authUser(r).Username, "alert.maintenance_created", created.Name, created.Scope, "")
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleMaintenanceDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	removed, err := s.store.DeleteMaintenanceWindow(r.Context(), id)
	if err != nil {
		s.log.Error("delete maintenance window", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete maintenance window"})
		return
	}
	if !removed {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "maintenance window not found"})
		return
	}
	s.audit(r, authUser(r).Username, "alert.maintenance_deleted", id, "", "")
	w.WriteHeader(http.StatusNoContent)
}
