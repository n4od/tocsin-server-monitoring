package store

import (
	"context"
	"database/sql"
	"fmt"
)

// PublicNode is the subset of a node safe to publish on the status page.
// Hostnames, labels, OS details and credentials are deliberately omitted.
type PublicNode struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	LastSeenAt *int64 `json:"last_seen_at,omitempty"`
}

// PublicIncident is the subset of an incident shown on the status page. The
// captured snapshot, values and timeline stay behind authentication.
type PublicIncident struct {
	Severity  string `json:"severity"`
	Status    string `json:"status"`
	Title     string `json:"title"`
	NodeName  string `json:"node_name,omitempty"`
	StartedAt int64  `json:"started_at"`
}

// PublicNodes lists monitored nodes for the public status page. Disabled
// nodes are omitted: they are intentionally excluded from alerting.
func (s *Store) PublicNodes(ctx context.Context) ([]PublicNode, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT name, status, last_seen_at
		 FROM nodes WHERE status != ? ORDER BY name`, NodeDisabled)
	if err != nil {
		return nil, fmt.Errorf("list public nodes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var nodes []PublicNode
	for rows.Next() {
		var (
			n    PublicNode
			last sql.NullInt64
		)
		if err := rows.Scan(&n.Name, &n.Status, &last); err != nil {
			return nil, fmt.Errorf("scan public node: %w", err)
		}
		if last.Valid {
			v := last.Int64
			n.LastSeenAt = &v
		}
		nodes = append(nodes, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate public nodes: %w", err)
	}
	return nodes, nil
}

// PublicIncidents lists unresolved incidents for the public status page
// without loading their snapshots.
func (s *Store) PublicIncidents(ctx context.Context, limit int) ([]PublicIncident, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT i.severity, i.status, i.title, COALESCE(n.name, ''), i.started_at
		 FROM incidents i
		 LEFT JOIN nodes n ON n.id = i.node_id
		 WHERE i.status != 'resolved'
		 ORDER BY i.started_at DESC, i.id DESC
		 LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list public incidents: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var incidents []PublicIncident
	for rows.Next() {
		var inc PublicIncident
		if err := rows.Scan(&inc.Severity, &inc.Status, &inc.Title, &inc.NodeName, &inc.StartedAt); err != nil {
			return nil, fmt.Errorf("scan public incident: %w", err)
		}
		incidents = append(incidents, inc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate public incidents: %w", err)
	}
	return incidents, nil
}
