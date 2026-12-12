package server

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

// handleNodes lists every registered node with its latest sample.
func (s *Server) handleNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.store.ListNodes(r.Context())
	if err != nil {
		s.log.Error("list nodes", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list nodes"})
		return
	}
	if nodes == nil {
		nodes = []store.NodeSummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}

// handleNode returns one node and its latest sample.
func (s *Server) handleNode(w http.ResponseWriter, r *http.Request) {
	node, err := s.store.FindNode(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}
	if err != nil {
		s.log.Error("get node", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load node"})
		return
	}

	latest, err := s.store.LatestSample(r.Context(), node.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.log.Error("latest sample", "node", node.Name, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load sample"})
		return
	}
	writeJSON(w, http.StatusOK, store.NodeSummary{Node: *node, Latest: latest})
}

// handleNodeSeries returns history for one node.
//
// Query parameters:
//
//	from, to    unix seconds or RFC3339 (default: last 6 hours)
//	resolution  raw | 1m | 1h (default: chosen from the window)
func (s *Server) handleNodeSeries(w http.ResponseWriter, r *http.Request) {
	node, err := s.store.FindNode(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}
	if err != nil {
		s.log.Error("series: get node", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load node"})
		return
	}

	now := time.Now().Unix()
	to := now
	from := now - int64((6 * time.Hour).Seconds())

	q := r.URL.Query()
	if v := q.Get("to"); v != "" {
		if to, err = parseTimestamp(v); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid to: " + err.Error()})
			return
		}
	}
	if v := q.Get("from"); v != "" {
		if from, err = parseTimestamp(v); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid from: " + err.Error()})
			return
		}
	}
	if err := validateRange(from, to); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	resolution := q.Get("resolution")
	if resolution == "" {
		resolution = s.defaultResolution(to - from)
	}
	if err := s.checkResolution(resolution, to-from); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	series, err := s.store.Series(r.Context(), store.SeriesQuery{
		NodeID:     node.ID,
		From:       from,
		To:         to,
		Resolution: resolution,
	})
	if err != nil {
		s.log.Error("series query", "node", node.Name, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load history"})
		return
	}
	writeJSON(w, http.StatusOK, series)
}

func (s *Server) defaultResolution(window int64) string {
	rawWindow := s.cfg.Retention.Raw.Duration()
	if rawWindow > 6*time.Hour {
		rawWindow = 6 * time.Hour
	}
	switch {
	case window <= int64(rawWindow.Seconds()):
		return "raw"
	case window <= int64(s.cfg.Retention.Minute.Duration().Seconds()):
		return "1m"
	default:
		return "1h"
	}
}

func (s *Server) checkResolution(resolution string, window int64) error {
	var limit time.Duration
	switch resolution {
	case "raw":
		limit = s.cfg.Retention.Raw.Duration()
	case "1m":
		limit = s.cfg.Retention.Minute.Duration()
	case "1h":
		limit = s.cfg.Retention.Hour.Duration()
	default:
		return fmt.Errorf("invalid resolution %q (want raw, 1m or 1h)", resolution)
	}
	if window > int64(limit.Seconds()) {
		return fmt.Errorf("range exceeds %s retention for resolution=%s; use a coarser resolution", limit, resolution)
	}
	return nil
}

func validateRange(from, to int64) error {
	if from <= 0 || to <= 0 {
		return errors.New("from and to must be positive unix timestamps")
	}
	if from >= to {
		return errors.New("from must be before to")
	}
	return nil
}

func parseTimestamp(v string) (int64, error) {
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return 0, errors.New("expected unix seconds or RFC3339")
	}
	return t.Unix(), nil
}
