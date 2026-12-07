package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Alert rule scopes.
const (
	RuleScopeGlobal = "global"
	RuleScopeNode   = "node"
	RuleScopeLabel  = "label"
)

// Alert severities.
const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

// Rule state machine values.
const (
	RuleStateOK      = "ok"
	RuleStatePending = "pending"
	RuleStateFiring  = "firing"
)

// Incident status values. An incident is open until resolved; acknowledgement
// is a separate flag so the timeline keeps both facts.
const (
	IncidentOpen         = "open"
	IncidentAcknowledged = "acknowledged"
	IncidentResolved     = "resolved"
)

// Notification delivery states.
const (
	NotificationPending = "pending"
	NotificationSent    = "sent"
	NotificationSkipped = "skipped"
	NotificationFailed  = "failed"
)

// AlertRule is a threshold rule evaluated against the latest node sample.
type AlertRule struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Metric          string            `json:"metric"`
	Operator        string            `json:"operator"`
	Target          string            `json:"target,omitempty"`
	Threshold       float64           `json:"threshold"`
	ForSeconds      int64             `json:"for_seconds"`
	Severity        string            `json:"severity"`
	Scope           string            `json:"scope"`
	NodeID          string            `json:"node_id,omitempty"`
	Labels          map[string]string `json:"labels,omitempty"`
	Hysteresis      float64           `json:"hysteresis"`
	CooldownSeconds int64             `json:"cooldown_seconds"`
	Enabled         bool              `json:"enabled"`
	Builtin         bool              `json:"builtin"`
	CreatedAt       int64             `json:"created_at"`
	UpdatedAt       int64             `json:"updated_at"`
}

const ruleColumns = `id, name, metric, operator, target, threshold, for_seconds,
	severity, scope, coalesce(node_id, ''), labels_json, hysteresis,
	cooldown_seconds, enabled, builtin, created_at, updated_at`

func scanRule(sc rowScanner) (*AlertRule, error) {
	var (
		r      AlertRule
		labels string
		en     int
		built  int
	)
	if err := sc.Scan(&r.ID, &r.Name, &r.Metric, &r.Operator, &r.Target,
		&r.Threshold, &r.ForSeconds, &r.Severity, &r.Scope, &r.NodeID,
		&labels, &r.Hysteresis, &r.CooldownSeconds, &en, &built,
		&r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	r.Labels = decodeLabels(labels)
	r.Enabled = en != 0
	r.Builtin = built != 0
	return &r, nil
}

// ListRules returns every rule ordered by name.
func (s *Store) ListRules(ctx context.Context) ([]AlertRule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+ruleColumns+` FROM alert_rules ORDER BY builtin DESC, name`)
	if err != nil {
		return nil, fmt.Errorf("list rules: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var rules []AlertRule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, fmt.Errorf("scan rule: %w", err)
		}
		rules = append(rules, *r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rules: %w", err)
	}
	return rules, nil
}

// RuleByID returns one rule.
func (s *Store) RuleByID(ctx context.Context, id string) (*AlertRule, error) {
	r, err := scanRule(s.db.QueryRowContext(ctx,
		`SELECT `+ruleColumns+` FROM alert_rules WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find rule: %w", err)
	}
	return r, nil
}

// CreateRule inserts a rule and fills in its identifier and timestamps.
func (s *Store) CreateRule(ctx context.Context, r *AlertRule) (*AlertRule, error) {
	name := strings.TrimSpace(r.Name)
	if name == "" {
		return nil, errors.New("rule name must not be empty")
	}
	id, err := newID("r_")
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	r.ID = id
	r.Name = name
	r.CreatedAt = now
	r.UpdatedAt = now
	if r.Labels == nil {
		r.Labels = map[string]string{}
	}
	labels, err := json.Marshal(r.Labels)
	if err != nil {
		return nil, fmt.Errorf("encode labels: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO alert_rules(
			id, name, metric, operator, target, threshold, for_seconds,
			severity, scope, node_id, labels_json, hysteresis,
			cooldown_seconds, enabled, builtin, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		r.ID, r.Name, r.Metric, r.Operator, r.Target, r.Threshold, r.ForSeconds,
		r.Severity, r.Scope, nullString(r.NodeID), string(labels), r.Hysteresis,
		r.CooldownSeconds, boolInt(r.Enabled), now, now,
	); err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("rule %q: %w", r.Name, ErrConflict)
		}
		return nil, fmt.Errorf("create rule: %w", err)
	}
	return r, nil
}

// UpdateRule saves an existing rule. Builtin rules can be updated (for example
// to change severity or disable them) but their type is fixed by the server.
func (s *Store) UpdateRule(ctx context.Context, r *AlertRule) (*AlertRule, error) {
	if r.Labels == nil {
		r.Labels = map[string]string{}
	}
	labels, err := json.Marshal(r.Labels)
	if err != nil {
		return nil, fmt.Errorf("encode labels: %w", err)
	}
	r.UpdatedAt = time.Now().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE alert_rules SET
			name = ?, metric = ?, operator = ?, target = ?, threshold = ?,
			for_seconds = ?, severity = ?, scope = ?, node_id = ?, labels_json = ?,
			hysteresis = ?, cooldown_seconds = ?, enabled = ?, updated_at = ?
		 WHERE id = ?`,
		r.Name, r.Metric, r.Operator, r.Target, r.Threshold,
		r.ForSeconds, r.Severity, r.Scope, nullString(r.NodeID), string(labels),
		r.Hysteresis, r.CooldownSeconds, boolInt(r.Enabled), r.UpdatedAt, r.ID,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("rule %q: %w", r.Name, ErrConflict)
		}
		return nil, fmt.Errorf("update rule: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("update rule: %w", err)
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	return r, nil
}

// DeleteRule removes a rule, its state and its incidents.
func (s *Store) DeleteRule(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM alert_rules WHERE id = ? AND builtin = 0`, id)
	if err != nil {
		return false, fmt.Errorf("delete rule: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RuleState is the persisted state machine for one (rule, node) pair.
type RuleState struct {
	RuleID         string  `json:"rule_id"`
	NodeID         string  `json:"node_id"`
	Status         string  `json:"status"`
	PendingSince   int64   `json:"pending_since"`
	FiringSince    int64   `json:"firing_since"`
	LastValue      float64 `json:"last_value"`
	LastEvalAt     int64   `json:"last_eval_at"`
	LastResolvedAt int64   `json:"last_resolved_at"`
}

// RuleState returns the stored state or ErrNotFound on the first evaluation.
func (s *Store) RuleState(ctx context.Context, ruleID, nodeID string) (*RuleState, error) {
	var st RuleState
	err := s.db.QueryRowContext(ctx,
		`SELECT rule_id, node_id, status, pending_since, firing_since, last_value,
		        last_eval_at, last_resolved_at
		 FROM rule_state WHERE rule_id = ? AND node_id = ?`, ruleID, nodeID,
	).Scan(&st.RuleID, &st.NodeID, &st.Status, &st.PendingSince, &st.FiringSince,
		&st.LastValue, &st.LastEvalAt, &st.LastResolvedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read rule state: %w", err)
	}
	return &st, nil
}

// SaveRuleState upserts the state machine for one pair.
func (s *Store) SaveRuleState(ctx context.Context, st *RuleState) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO rule_state(
			rule_id, node_id, status, pending_since, firing_since, last_value,
			last_eval_at, last_resolved_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(rule_id, node_id) DO UPDATE SET
			status = excluded.status,
			pending_since = excluded.pending_since,
			firing_since = excluded.firing_since,
			last_value = excluded.last_value,
			last_eval_at = excluded.last_eval_at,
			last_resolved_at = excluded.last_resolved_at`,
		st.RuleID, st.NodeID, st.Status, st.PendingSince, st.FiringSince,
		st.LastValue, st.LastEvalAt, st.LastResolvedAt,
	)
	if err != nil {
		return fmt.Errorf("save rule state: %w", err)
	}
	return nil
}

// Incident is an alert that fired and the context captured around it.
type Incident struct {
	ID             string          `json:"id"`
	RuleID         string          `json:"rule_id"`
	RuleName       string          `json:"rule_name,omitempty"`
	Metric         string          `json:"metric,omitempty"`
	NodeID         string          `json:"node_id,omitempty"`
	NodeName       string          `json:"node_name,omitempty"`
	Severity       string          `json:"severity"`
	Status         string          `json:"status"`
	Title          string          `json:"title"`
	Summary        string          `json:"summary"`
	Value          float64         `json:"value"`
	Snapshot       json.RawMessage `json:"snapshot,omitempty"`
	StartedAt      int64           `json:"started_at"`
	AcknowledgedAt *int64          `json:"acknowledged_at,omitempty"`
	AcknowledgedBy string          `json:"acknowledged_by,omitempty"`
	ResolvedAt     *int64          `json:"resolved_at,omitempty"`
	CreatedAt      int64           `json:"created_at"`
	UpdatedAt      int64           `json:"updated_at"`
	Events         []IncidentEvent `json:"events,omitempty"`
}

// IncidentEvent is one immutable entry in an incident timeline.
type IncidentEvent struct {
	ID         int64  `json:"id"`
	IncidentID string `json:"incident_id"`
	Kind       string `json:"kind"`
	Actor      string `json:"actor,omitempty"`
	Detail     string `json:"detail,omitempty"`
	CreatedAt  int64  `json:"created_at"`
}

const incidentColumns = `i.id, i.rule_id, coalesce(r.name, ''), coalesce(r.metric, ''),
	coalesce(i.node_id, ''), coalesce(n.name, ''), i.severity, i.status, i.title, i.summary,
	i.value, i.snapshot_json, i.started_at, i.acknowledged_at,
	i.acknowledged_by, i.resolved_at, i.created_at, i.updated_at`

func scanIncident(sc rowScanner) (*Incident, error) {
	var (
		inc        Incident
		snapshot   string
		ackAt      sql.NullInt64
		resolvedAt sql.NullInt64
	)
	if err := sc.Scan(&inc.ID, &inc.RuleID, &inc.RuleName, &inc.Metric,
		&inc.NodeID, &inc.NodeName, &inc.Severity, &inc.Status, &inc.Title,
		&inc.Summary, &inc.Value, &snapshot, &inc.StartedAt, &ackAt,
		&inc.AcknowledgedBy, &resolvedAt, &inc.CreatedAt, &inc.UpdatedAt); err != nil {
		return nil, err
	}
	if snapshot != "" && snapshot != "{}" {
		inc.Snapshot = json.RawMessage(snapshot)
	}
	if ackAt.Valid {
		v := ackAt.Int64
		inc.AcknowledgedAt = &v
	}
	if resolvedAt.Valid {
		v := resolvedAt.Int64
		inc.ResolvedAt = &v
	}
	return &inc, nil
}

// OpenIncident creates an incident unless one is already active for the same
// (rule, node) pair. It returns the active incident either way.
func (s *Store) OpenIncident(ctx context.Context, inc *Incident) (bool, *Incident, error) {
	existing, err := s.activeIncident(ctx, inc.RuleID, inc.NodeID)
	if err == nil {
		return false, existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return false, nil, err
	}

	id, err := newID("inc_")
	if err != nil {
		return false, nil, err
	}
	now := time.Now().Unix()
	inc.ID = id
	inc.CreatedAt = now
	inc.UpdatedAt = now
	inc.Status = IncidentOpen
	if len(inc.Snapshot) == 0 {
		inc.Snapshot = json.RawMessage("{}")
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO incidents(
			id, rule_id, node_id, severity, status, title, summary, value,
			snapshot_json, started_at, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inc.ID, inc.RuleID, nullString(inc.NodeID), inc.Severity, IncidentOpen,
		inc.Title, inc.Summary, inc.Value, string(inc.Snapshot), inc.StartedAt,
		now, now,
	)
	if err != nil {
		return false, nil, fmt.Errorf("open incident: %w", err)
	}
	return true, inc, nil
}

// ActiveIncident returns the unresolved incident for a (rule, node) pair.
func (s *Store) ActiveIncident(ctx context.Context, ruleID, nodeID string) (*Incident, error) {
	return s.activeIncident(ctx, ruleID, nodeID)
}

func (s *Store) activeIncident(ctx context.Context, ruleID, nodeID string) (*Incident, error) {
	q := `SELECT ` + incidentColumns + `
		FROM incidents i
		LEFT JOIN alert_rules r ON r.id = i.rule_id
		LEFT JOIN nodes n ON n.id = i.node_id
		WHERE i.rule_id = ? AND i.status != 'resolved'`
	args := []any{ruleID}
	if nodeID == "" {
		q += ` AND (i.node_id IS NULL OR i.node_id = '')`
	} else {
		q += ` AND i.node_id = ?`
		args = append(args, nodeID)
	}
	q += ` LIMIT 1`
	inc, err := scanIncident(s.db.QueryRowContext(ctx, q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find active incident: %w", err)
	}
	return inc, nil
}

// UpdateIncidentValue refreshes the observed value and summary of a firing
// incident without reopening or duplicating it.
func (s *Store) UpdateIncidentValue(ctx context.Context, id string, value float64, summary string, snapshot json.RawMessage, now int64) error {
	if len(snapshot) == 0 {
		snapshot = json.RawMessage("{}")
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE incidents SET value = ?, summary = ?, snapshot_json = ?, updated_at = ?
		 WHERE id = ? AND status != 'resolved'`,
		value, summary, string(snapshot), now, id)
	if err != nil {
		return fmt.Errorf("update incident: %w", err)
	}
	return nil
}

// AcknowledgeIncident marks an open incident as acknowledged. It is a no-op
// for incidents that are already acknowledged or resolved.
func (s *Store) AcknowledgeIncident(ctx context.Context, id, by string, now int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE incidents SET status = ?, acknowledged_at = ?, acknowledged_by = ?, updated_at = ?
		 WHERE id = ? AND status = 'open'`,
		IncidentAcknowledged, now, by, now, id)
	if err != nil {
		return false, fmt.Errorf("acknowledge incident: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ResolveIncident closes an incident. Resolving an already resolved incident
// reports false without an error.
func (s *Store) ResolveIncident(ctx context.Context, id string, now int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE incidents SET status = 'resolved', resolved_at = ?, updated_at = ?
		 WHERE id = ? AND status != 'resolved'`, now, now, id)
	if err != nil {
		return false, fmt.Errorf("resolve incident: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// IncidentByID returns one incident with its timeline.
func (s *Store) IncidentByID(ctx context.Context, id string) (*Incident, error) {
	inc, err := scanIncident(s.db.QueryRowContext(ctx,
		`SELECT `+incidentColumns+`
		 FROM incidents i
		 LEFT JOIN alert_rules r ON r.id = i.rule_id
		 LEFT JOIN nodes n ON n.id = i.node_id
		 WHERE i.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find incident: %w", err)
	}
	events, err := s.IncidentEvents(ctx, id)
	if err != nil {
		return nil, err
	}
	inc.Events = events
	return inc, nil
}

// IncidentEvents returns an incident timeline in chronological order.
func (s *Store) IncidentEvents(ctx context.Context, incidentID string) ([]IncidentEvent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, incident_id, kind, actor, detail, created_at
		 FROM incident_events WHERE incident_id = ? ORDER BY id`, incidentID)
	if err != nil {
		return nil, fmt.Errorf("list incident events: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var events []IncidentEvent
	for rows.Next() {
		var e IncidentEvent
		if err := rows.Scan(&e.ID, &e.IncidentID, &e.Kind, &e.Actor, &e.Detail, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan incident event: %w", err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate incident events: %w", err)
	}
	return events, nil
}

// AddIncidentEvent appends a timeline entry.
func (s *Store) AddIncidentEvent(ctx context.Context, incidentID, kind, actor, detail string, now int64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO incident_events(incident_id, kind, actor, detail, created_at)
		 VALUES(?, ?, ?, ?, ?)`, incidentID, kind, actor, detail, now)
	if err != nil {
		return fmt.Errorf("add incident event: %w", err)
	}
	return nil
}

// ListIncidents returns incidents newest first. status may be "open" (all
// unresolved), "resolved" or "all".
func (s *Store) ListIncidents(ctx context.Context, status string, limit int) ([]Incident, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT ` + incidentColumns + `
		FROM incidents i
		LEFT JOIN alert_rules r ON r.id = i.rule_id
		LEFT JOIN nodes n ON n.id = i.node_id`
	switch status {
	case "open":
		q += ` WHERE i.status != 'resolved'`
	case "resolved":
		q += ` WHERE i.status = 'resolved'`
	case "", "all":
	default:
		return nil, fmt.Errorf("invalid incident status %q", status)
	}
	q += ` ORDER BY i.started_at DESC, i.id DESC LIMIT ?`

	rows, err := s.db.QueryContext(ctx, q, limit)
	if err != nil {
		return nil, fmt.Errorf("list incidents: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var incidents []Incident
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, fmt.Errorf("scan incident: %w", err)
		}
		incidents = append(incidents, *inc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate incidents: %w", err)
	}
	return incidents, nil
}

// IncidentCounts summarises open incidents for the navigation badge.
func (s *Store) IncidentCounts(ctx context.Context) (open, acknowledged int, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT
			COALESCE(SUM(CASE WHEN status = 'open' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'acknowledged' THEN 1 ELSE 0 END), 0)
		 FROM incidents WHERE status != 'resolved'`).Scan(&open, &acknowledged)
	if err != nil {
		return 0, 0, fmt.Errorf("count incidents: %w", err)
	}
	return open, acknowledged, nil
}

// NotificationChannel is a delivery destination.
type NotificationChannel struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Kind      string            `json:"kind"`
	Config    map[string]string `json:"config"`
	Enabled   bool              `json:"enabled"`
	CreatedAt int64             `json:"created_at"`
	UpdatedAt int64             `json:"updated_at"`
}

const channelColumns = `id, name, kind, config_json, enabled, created_at, updated_at`

func scanChannel(sc rowScanner) (*NotificationChannel, error) {
	var (
		c      NotificationChannel
		config string
		en     int
	)
	if err := sc.Scan(&c.ID, &c.Name, &c.Kind, &config, &en, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	c.Config = map[string]string{}
	_ = json.Unmarshal([]byte(config), &c.Config)
	c.Enabled = en != 0
	return &c, nil
}

// ListChannels returns every channel ordered by name.
func (s *Store) ListChannels(ctx context.Context) ([]NotificationChannel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+channelColumns+` FROM notification_channels ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var channels []NotificationChannel
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, fmt.Errorf("scan channel: %w", err)
		}
		channels = append(channels, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate channels: %w", err)
	}
	return channels, nil
}

// ChannelByID returns one channel.
func (s *Store) ChannelByID(ctx context.Context, id string) (*NotificationChannel, error) {
	c, err := scanChannel(s.db.QueryRowContext(ctx,
		`SELECT `+channelColumns+` FROM notification_channels WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find channel: %w", err)
	}
	return c, nil
}

// CreateChannel inserts a delivery destination.
func (s *Store) CreateChannel(ctx context.Context, c *NotificationChannel) (*NotificationChannel, error) {
	if strings.TrimSpace(c.Name) == "" {
		return nil, errors.New("channel name must not be empty")
	}
	id, err := newID("ch_")
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	c.ID = id
	c.CreatedAt = now
	c.UpdatedAt = now
	if c.Config == nil {
		c.Config = map[string]string{}
	}
	config, err := json.Marshal(c.Config)
	if err != nil {
		return nil, fmt.Errorf("encode channel config: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO notification_channels(id, name, kind, config_json, enabled, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Name, c.Kind, string(config), boolInt(c.Enabled), now, now,
	); err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("channel %q: %w", c.Name, ErrConflict)
		}
		return nil, fmt.Errorf("create channel: %w", err)
	}
	return c, nil
}

// UpdateChannel saves an existing channel.
func (s *Store) UpdateChannel(ctx context.Context, c *NotificationChannel) (*NotificationChannel, error) {
	if c.Config == nil {
		c.Config = map[string]string{}
	}
	config, err := json.Marshal(c.Config)
	if err != nil {
		return nil, fmt.Errorf("encode channel config: %w", err)
	}
	c.UpdatedAt = time.Now().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE notification_channels SET name = ?, kind = ?, config_json = ?, enabled = ?, updated_at = ?
		 WHERE id = ?`,
		c.Name, c.Kind, string(config), boolInt(c.Enabled), c.UpdatedAt, c.ID)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("channel %q: %w", c.Name, ErrConflict)
		}
		return nil, fmt.Errorf("update channel: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("update channel: %w", err)
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	return c, nil
}

// DeleteChannel removes a channel and its pending deliveries.
func (s *Store) DeleteChannel(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM notification_channels WHERE id = ?`, id)
	if err != nil {
		return false, fmt.Errorf("delete channel: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// EnabledChannels returns enabled destinations.
func (s *Store) EnabledChannels(ctx context.Context) ([]NotificationChannel, error) {
	channels, err := s.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := channels[:0]
	for _, c := range channels {
		if c.Enabled {
			out = append(out, c)
		}
	}
	return out, nil
}

// EnqueueNotification records a delivery obligation. The unique constraint on
// (incident, channel, event) makes retries and restarts safe.
func (s *Store) EnqueueNotification(ctx context.Context, incidentID, channelID, event string, now int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO notification_log(
			incident_id, channel_id, event, status, attempts, last_error,
			created_at, updated_at, next_attempt_at
		) VALUES(?, ?, ?, ?, 0, '', ?, ?, ?)`,
		incidentID, channelID, event, NotificationPending, now, now, now)
	if err != nil {
		return false, fmt.Errorf("enqueue notification: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// PendingNotification is a due delivery joined with its incident and channel.
type PendingNotification struct {
	ID            int64
	IncidentID    string
	ChannelID     string
	Event         string
	Attempts      int
	NextAttemptAt int64
	Incident      Incident
	Channel       NotificationChannel
}

// DueNotifications returns pending deliveries whose backoff has elapsed.
func (s *Store) DueNotifications(ctx context.Context, now int64, limit int) ([]PendingNotification, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT l.id, l.incident_id, l.channel_id, l.event, l.attempts, l.next_attempt_at,
		        `+incidentColumns+`,
		        c.id, c.name, c.kind, c.config_json, c.enabled, c.created_at, c.updated_at
		 FROM notification_log l
		 JOIN incidents i ON i.id = l.incident_id
		 JOIN notification_channels c ON c.id = l.channel_id
		 LEFT JOIN alert_rules r ON r.id = i.rule_id
		 LEFT JOIN nodes n ON n.id = i.node_id
		 WHERE l.status = 'pending' AND l.next_attempt_at <= ?
		 ORDER BY l.next_attempt_at, l.id LIMIT ?`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("list due notifications: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []PendingNotification
	for rows.Next() {
		var (
			p          PendingNotification
			snapshot   string
			ackAt      sql.NullInt64
			resolvedAt sql.NullInt64
			config     string
			enabled    int
		)
		if err := rows.Scan(
			&p.ID, &p.IncidentID, &p.ChannelID, &p.Event, &p.Attempts, &p.NextAttemptAt,
			&p.Incident.ID, &p.Incident.RuleID, &p.Incident.RuleName, &p.Incident.Metric,
			&p.Incident.NodeID, &p.Incident.NodeName, &p.Incident.Severity, &p.Incident.Status,
			&p.Incident.Title, &p.Incident.Summary, &p.Incident.Value, &snapshot,
			&p.Incident.StartedAt, &ackAt, &p.Incident.AcknowledgedBy, &resolvedAt,
			&p.Incident.CreatedAt, &p.Incident.UpdatedAt,
			&p.Channel.ID, &p.Channel.Name, &p.Channel.Kind, &config, &enabled,
			&p.Channel.CreatedAt, &p.Channel.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan due notification: %w", err)
		}
		if snapshot != "" && snapshot != "{}" {
			p.Incident.Snapshot = json.RawMessage(snapshot)
		}
		if ackAt.Valid {
			v := ackAt.Int64
			p.Incident.AcknowledgedAt = &v
		}
		if resolvedAt.Valid {
			v := resolvedAt.Int64
			p.Incident.ResolvedAt = &v
		}
		p.Channel.Config = map[string]string{}
		_ = json.Unmarshal([]byte(config), &p.Channel.Config)
		p.Channel.Enabled = enabled != 0
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate due notifications: %w", err)
	}
	return out, nil
}

// CompleteNotification records delivery success.
func (s *Store) CompleteNotification(ctx context.Context, id int64, now int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE notification_log SET status = ?, last_error = '', updated_at = ?
		 WHERE id = ?`, NotificationSent, now, id)
	if err != nil {
		return fmt.Errorf("complete notification: %w", err)
	}
	return nil
}

// SkipNotification records a deliberate non-delivery (quiet hours or a
// maintenance window).
func (s *Store) SkipNotification(ctx context.Context, id int64, reason string, now int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE notification_log SET status = ?, last_error = ?, updated_at = ?
		 WHERE id = ?`, NotificationSkipped, reason, now, id)
	if err != nil {
		return fmt.Errorf("skip notification: %w", err)
	}
	return nil
}

// RetryNotification records a failed attempt and schedules the next one. After
// maxAttempts the delivery is marked failed.
func (s *Store) RetryNotification(ctx context.Context, id int64, attempts int, nextAt int64, lastErr string, now int64) error {
	status := NotificationPending
	if attempts >= 5 {
		status = NotificationFailed
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE notification_log
		 SET status = ?, attempts = ?, last_error = ?, next_attempt_at = ?, updated_at = ?
		 WHERE id = ?`, status, attempts, lastErr, nextAt, now, id)
	if err != nil {
		return fmt.Errorf("retry notification: %w", err)
	}
	return nil
}

// MaintenanceWindow suppresses notifications without hiding incidents.
type MaintenanceWindow struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	StartsAt  int64             `json:"starts_at"`
	EndsAt    int64             `json:"ends_at"`
	Scope     string            `json:"scope"`
	NodeID    string            `json:"node_id,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
	CreatedAt int64             `json:"created_at"`
}

const windowColumns = `id, name, starts_at, ends_at, scope, coalesce(node_id, ''),
	labels_json, created_at`

func scanWindow(sc rowScanner) (*MaintenanceWindow, error) {
	var (
		w      MaintenanceWindow
		labels string
	)
	if err := sc.Scan(&w.ID, &w.Name, &w.StartsAt, &w.EndsAt, &w.Scope,
		&w.NodeID, &labels, &w.CreatedAt); err != nil {
		return nil, err
	}
	w.Labels = decodeLabels(labels)
	return &w, nil
}

// ListMaintenanceWindows returns windows newest first.
func (s *Store) ListMaintenanceWindows(ctx context.Context) ([]MaintenanceWindow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+windowColumns+` FROM maintenance_windows ORDER BY starts_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list maintenance windows: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var windows []MaintenanceWindow
	for rows.Next() {
		w, err := scanWindow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan maintenance window: %w", err)
		}
		windows = append(windows, *w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate maintenance windows: %w", err)
	}
	return windows, nil
}

// CreateMaintenanceWindow inserts a suppression window.
func (s *Store) CreateMaintenanceWindow(ctx context.Context, w *MaintenanceWindow) (*MaintenanceWindow, error) {
	if strings.TrimSpace(w.Name) == "" {
		return nil, errors.New("maintenance window name must not be empty")
	}
	id, err := newID("mw_")
	if err != nil {
		return nil, err
	}
	if w.Labels == nil {
		w.Labels = map[string]string{}
	}
	labels, err := json.Marshal(w.Labels)
	if err != nil {
		return nil, fmt.Errorf("encode labels: %w", err)
	}
	w.ID = id
	w.CreatedAt = time.Now().Unix()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO maintenance_windows(id, name, starts_at, ends_at, scope, node_id, labels_json, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.Name, w.StartsAt, w.EndsAt, w.Scope, nullString(w.NodeID), string(labels), w.CreatedAt,
	); err != nil {
		return nil, fmt.Errorf("create maintenance window: %w", err)
	}
	return w, nil
}

// DeleteMaintenanceWindow removes a window.
func (s *Store) DeleteMaintenanceWindow(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM maintenance_windows WHERE id = ?`, id)
	if err != nil {
		return false, fmt.Errorf("delete maintenance window: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// InMaintenance reports whether a node is covered by an active window.
func (s *Store) InMaintenance(ctx context.Context, node *Node, now int64) (bool, string, error) {
	windows, err := s.ListMaintenanceWindows(ctx)
	if err != nil {
		return false, "", err
	}
	for i := range windows {
		w := &windows[i]
		if w.StartsAt > now || w.EndsAt <= now {
			continue
		}
		if windowMatches(w, node) {
			return true, w.Name, nil
		}
	}
	return false, "", nil
}

func windowMatches(w *MaintenanceWindow, node *Node) bool {
	if node == nil {
		return w.Scope == RuleScopeGlobal
	}
	switch w.Scope {
	case RuleScopeGlobal, "":
		return true
	case RuleScopeNode:
		return w.NodeID == node.ID
	case RuleScopeLabel:
		return labelsMatch(w.Labels, node.Labels)
	default:
		return false
	}
}

// labelsMatch reports whether have contains every key/value in want.
func labelsMatch(want, have map[string]string) bool {
	if len(want) == 0 {
		return true
	}
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

// NodeProcess is one captured process row for incident context.
type NodeProcess struct {
	PID         int32   `json:"pid"`
	Name        string  `json:"name"`
	CPUPercent  float64 `json:"cpu_pct"`
	MemBytes    uint64  `json:"mem_bytes"`
	Rank        int     `json:"rank"`
	CollectedAt int64   `json:"collected_at"`
}

// NodeProcesses returns the most recent process snapshot for a node.
func (s *Store) NodeProcesses(ctx context.Context, nodeID string) ([]NodeProcess, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT pid, name, cpu_pct, mem_bytes, rank, collected_at
		 FROM node_processes WHERE node_id = ? ORDER BY rank LIMIT 64`, nodeID)
	if err != nil {
		return nil, fmt.Errorf("list node processes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []NodeProcess
	for rows.Next() {
		var p NodeProcess
		if err := rows.Scan(&p.PID, &p.Name, &p.CPUPercent, &p.MemBytes, &p.Rank, &p.CollectedAt); err != nil {
			return nil, fmt.Errorf("scan node process: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate node processes: %w", err)
	}
	return out, nil
}

// DiskSnapshot is the latest utilisation of one mount.
type DiskSnapshot struct {
	Mount   string  `json:"mount"`
	Device  string  `json:"device"`
	UsedPct float64 `json:"used_pct"`
	Used    uint64  `json:"used"`
	Total   uint64  `json:"total"`
}

// NetworkSnapshot is the latest throughput of one interface.
type NetworkSnapshot struct {
	Interface string  `json:"interface"`
	RxBps     float64 `json:"rx_bps"`
	TxBps     float64 `json:"tx_bps"`
}

// DiskIOSnapshot is the latest throughput of one block device.
type DiskIOSnapshot struct {
	Device    string  `json:"device"`
	ReadBps   float64 `json:"read_bps"`
	WriteBps  float64 `json:"write_bps"`
	ReadIOPS  float64 `json:"read_iops"`
	WriteIOPS float64 `json:"write_iops"`
}

// LatestDisks returns the disk snapshot at the node's latest disk timestamp.
func (s *Store) LatestDisks(ctx context.Context, nodeID string) ([]DiskSnapshot, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT mount, device, used_pct, used, total FROM disk_samples
		 WHERE node_id = ? AND ts = (SELECT MAX(ts) FROM disk_samples WHERE node_id = ?)
		 ORDER BY mount`, nodeID, nodeID)
	if err != nil {
		return nil, fmt.Errorf("latest disks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanDiskSnapshots(rows)
}

func scanDiskSnapshots(rows *sql.Rows) ([]DiskSnapshot, error) {
	var out []DiskSnapshot
	for rows.Next() {
		var d DiskSnapshot
		if err := rows.Scan(&d.Mount, &d.Device, &d.UsedPct, &d.Used, &d.Total); err != nil {
			return nil, fmt.Errorf("scan disk snapshot: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate disk snapshots: %w", err)
	}
	return out, nil
}

// LatestNetworks returns the network snapshot at the node's latest timestamp.
func (s *Store) LatestNetworks(ctx context.Context, nodeID string) ([]NetworkSnapshot, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT iface, rx_bps, tx_bps FROM net_samples
		 WHERE node_id = ? AND ts = (SELECT MAX(ts) FROM net_samples WHERE node_id = ?)
		 ORDER BY iface`, nodeID, nodeID)
	if err != nil {
		return nil, fmt.Errorf("latest networks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []NetworkSnapshot
	for rows.Next() {
		var n NetworkSnapshot
		if err := rows.Scan(&n.Interface, &n.RxBps, &n.TxBps); err != nil {
			return nil, fmt.Errorf("scan network snapshot: %w", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate network snapshots: %w", err)
	}
	return out, nil
}

// LatestDiskIO returns the block-device snapshot at the latest timestamp.
func (s *Store) LatestDiskIO(ctx context.Context, nodeID string) ([]DiskIOSnapshot, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT device, read_bps, write_bps, read_iops, write_iops FROM disk_io_samples
		 WHERE node_id = ? AND ts = (SELECT MAX(ts) FROM disk_io_samples WHERE node_id = ?)
		 ORDER BY device`, nodeID, nodeID)
	if err != nil {
		return nil, fmt.Errorf("latest disk io: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []DiskIOSnapshot
	for rows.Next() {
		var d DiskIOSnapshot
		if err := rows.Scan(&d.Device, &d.ReadBps, &d.WriteBps, &d.ReadIOPS, &d.WriteIOPS); err != nil {
			return nil, fmt.Errorf("scan disk io snapshot: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate disk io snapshots: %w", err)
	}
	return out, nil
}

// RecentSamples returns the last raw samples in a time window, oldest first.
func (s *Store) RecentSamples(ctx context.Context, nodeID string, from, to int64, limit int) ([]SeriesPoint, error) {
	if limit <= 0 || limit > 600 {
		limit = 120
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT ts, cpu_pct, load1, mem_used, mem_total FROM samples
		 WHERE node_id = ? AND ts >= ? AND ts <= ? ORDER BY ts DESC LIMIT ?`,
		nodeID, from, to, limit)
	if err != nil {
		return nil, fmt.Errorf("recent samples: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SeriesPoint
	for rows.Next() {
		var p SeriesPoint
		if err := rows.Scan(&p.TS, &p.CPU, &p.Load1, &p.MemUsed, &p.MemTotal); err != nil {
			return nil, fmt.Errorf("scan recent sample: %w", err)
		}
		p.SampleCount = 1
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recent samples: %w", err)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// NodeContext gathers the data captured when an incident opens.
type NodeContext struct {
	Sample    *LatestSample     `json:"sample,omitempty"`
	Disks     []DiskSnapshot    `json:"disks,omitempty"`
	Networks  []NetworkSnapshot `json:"networks,omitempty"`
	DiskIO    []DiskIOSnapshot  `json:"disk_io,omitempty"`
	Processes []NodeProcess     `json:"processes,omitempty"`
	Recent    []SeriesPoint     `json:"recent,omitempty"`
}

// ContextForNode collects incident context around now.
func (s *Store) ContextForNode(ctx context.Context, nodeID string, now int64) (*NodeContext, error) {
	out := &NodeContext{}
	sample, err := s.LatestSample(ctx, nodeID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	out.Sample = sample
	if out.Disks, err = s.LatestDisks(ctx, nodeID); err != nil {
		return nil, err
	}
	if out.Networks, err = s.LatestNetworks(ctx, nodeID); err != nil {
		return nil, err
	}
	if out.DiskIO, err = s.LatestDiskIO(ctx, nodeID); err != nil {
		return nil, err
	}
	if out.Processes, err = s.NodeProcesses(ctx, nodeID); err != nil {
		return nil, err
	}
	if out.Recent, err = s.RecentSamples(ctx, nodeID, now-15*60, now, 120); err != nil {
		return nil, err
	}
	return out, nil
}

// Stable ordering for snapshots keeps incident JSON deterministic in tests.
func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
