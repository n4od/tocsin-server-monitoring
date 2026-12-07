package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Sentinel errors returned by node lookups.
var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
)

// Node status values.
const (
	NodePending  = "pending"
	NodeOnline   = "online"
	NodeOffline  = "offline"
	NodeDisabled = "disabled"
)

// Node is a registered agent.
type Node struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Status       string            `json:"status"`
	Hostname     string            `json:"hostname,omitempty"`
	OS           string            `json:"os,omitempty"`
	Arch         string            `json:"arch,omitempty"`
	AgentVersion string            `json:"agent_version,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
	CreatedAt    int64             `json:"created_at"`
	LastSeenAt   *int64            `json:"last_seen_at,omitempty"`
}

// LatestSample is a compact view of the most recent host sample.
type LatestSample struct {
	TS            int64   `json:"ts"`
	CPUPercent    float64 `json:"cpu_pct"`
	Load1         float64 `json:"load1"`
	Load5         float64 `json:"load5"`
	Load15        float64 `json:"load15"`
	MemUsed       uint64  `json:"mem_used"`
	MemTotal      uint64  `json:"mem_total"`
	SwapUsed      uint64  `json:"swap_used"`
	SwapTotal     uint64  `json:"swap_total"`
	UptimeSeconds uint64  `json:"uptime_seconds"`
}

// NodeSummary is a node plus its latest sample, for the fleet view.
type NodeSummary struct {
	Node
	Latest *LatestSample `json:"latest,omitempty"`
}

const nodeColumns = `id, name, status, coalesce(hostname, ''), coalesce(os, ''),
	coalesce(arch, ''), coalesce(agent_version, ''), labels_json, created_at, last_seen_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanNode(sc rowScanner) (*Node, error) {
	var (
		n      Node
		labels string
		last   sql.NullInt64
	)
	if err := sc.Scan(
		&n.ID, &n.Name, &n.Status, &n.Hostname, &n.OS, &n.Arch,
		&n.AgentVersion, &labels, &n.CreatedAt, &last,
	); err != nil {
		return nil, err
	}
	n.Labels = decodeLabels(labels)
	if last.Valid {
		v := last.Int64
		n.LastSeenAt = &v
	}
	return &n, nil
}

func decodeLabels(raw string) map[string]string {
	labels := map[string]string{}
	if raw == "" {
		return labels
	}
	if err := json.Unmarshal([]byte(raw), &labels); err != nil {
		return map[string]string{}
	}
	return labels
}

// CreateNode registers a node and stores the hash of its token.
func (s *Store) CreateNode(ctx context.Context, name string, labels map[string]string, tokenHash []byte) (*Node, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("node name must not be empty")
	}
	if len(tokenHash) == 0 {
		return nil, errors.New("token hash must not be empty")
	}
	if labels == nil {
		labels = map[string]string{}
	}
	labelsJSON, err := json.Marshal(labels)
	if err != nil {
		return nil, fmt.Errorf("encode labels: %w", err)
	}

	now := time.Now().Unix()
	id, err := newNodeID()
	if err != nil {
		return nil, err
	}

	_, err = s.db.ExecContext(ctx,
		`INSERT INTO nodes(id, name, token_hash, status, labels_json, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?)`,
		id, name, tokenHash, NodePending, string(labelsJSON), now, now,
	)

	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("node %q: %w", name, ErrConflict)
		}
		return nil, fmt.Errorf("create node: %w", err)
	}

	return &Node{
		ID:        id,
		Name:      name,
		Status:    NodePending,
		Labels:    labels,
		CreatedAt: now,
	}, nil
}

// NodeByTokenHash finds the node owning a token hash.
func (s *Store) NodeByTokenHash(ctx context.Context, tokenHash []byte) (*Node, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+nodeColumns+` FROM nodes WHERE token_hash = ?`, tokenHash)
	n, err := scanNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find node by token: %w", err)
	}
	return n, nil
}

// NodeByID looks a node up by its stable identifier.
func (s *Store) NodeByID(ctx context.Context, id string) (*Node, error) {
	return s.nodeWhere(ctx, "id = ?", id)
}

// NodeByName looks a node up by name.
func (s *Store) NodeByName(ctx context.Context, name string) (*Node, error) {
	return s.nodeWhere(ctx, "name = ?", name)
}

// FindNode resolves a node by id or name.
func (s *Store) FindNode(ctx context.Context, idOrName string) (*Node, error) {
	return s.nodeWhere(ctx, "id = ? OR name = ?", idOrName, idOrName)
}

func (s *Store) nodeWhere(ctx context.Context, where string, args ...any) (*Node, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE `+where+` LIMIT 1`, args...)
	n, err := scanNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find node: %w", err)
	}
	return n, nil
}

// AllNodes returns every node without joining the latest sample.
func (s *Store) AllNodes(ctx context.Context) ([]Node, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+nodeColumns+` FROM nodes ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var nodes []Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, fmt.Errorf("scan node: %w", err)
		}
		nodes = append(nodes, *n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate nodes: %w", err)
	}
	return nodes, nil
}

// ListNodes returns all nodes ordered by name, each with its latest sample.
func (s *Store) ListNodes(ctx context.Context) ([]NodeSummary, error) {
	nodes, err := s.AllNodes(ctx)
	if err != nil {
		return nil, err
	}

	summaries := make([]NodeSummary, 0, len(nodes))
	for i := range nodes {
		latest, err := s.LatestSample(ctx, nodes[i].ID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		summaries = append(summaries, NodeSummary{Node: nodes[i], Latest: latest})
	}
	return summaries, nil
}

// LatestSample returns the most recent raw sample for a node.
func (s *Store) LatestSample(ctx context.Context, nodeID string) (*LatestSample, error) {
	var l LatestSample
	err := s.db.QueryRowContext(ctx,
		`SELECT ts, cpu_pct, load1, load5, load15, mem_used, mem_total,
		        swap_used, swap_total, uptime_secs
		 FROM samples WHERE node_id = ? ORDER BY ts DESC LIMIT 1`, nodeID,
	).Scan(&l.TS, &l.CPUPercent, &l.Load1, &l.Load5, &l.Load15,
		&l.MemUsed, &l.MemTotal, &l.SwapUsed, &l.SwapTotal, &l.UptimeSeconds)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("latest sample: %w", err)
	}
	return &l, nil
}

// UpdateNodeToken replaces a node's token hash after a rotation.
func (s *Store) UpdateNodeToken(ctx context.Context, idOrName string, tokenHash []byte) error {
	if len(tokenHash) == 0 {
		return errors.New("token hash must not be empty")
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE nodes SET token_hash = ?, updated_at = ?
		 WHERE id = ? OR name = ?`,
		tokenHash, time.Now().Unix(), idOrName, idOrName,
	)
	if err != nil {
		return fmt.Errorf("update node token: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update node token: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteNode removes a node and, via foreign keys, all of its data.
func (s *Store) DeleteNode(ctx context.Context, idOrName string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM nodes WHERE id = ? OR name = ?`, idOrName, idOrName)
	if err != nil {
		return false, fmt.Errorf("delete node: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// MarkOffline flips online nodes whose last report is older than cutoff.
// Returns the number of nodes transitioned.
func (s *Store) MarkOffline(ctx context.Context, cutoff int64) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE nodes SET status = ?, updated_at = ?
		 WHERE status = ? AND (last_seen_at IS NULL OR last_seen_at < ?)`,
		NodeOffline, time.Now().Unix(), NodeOnline, cutoff,
	)
	if err != nil {
		return 0, fmt.Errorf("mark nodes offline: %w", err)
	}
	return res.RowsAffected()
}

func newNodeID() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate node id: %w", err)
	}
	return "n_" + hex.EncodeToString(raw[:]), nil
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint failed")
}
