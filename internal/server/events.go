package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

// fleetEvent is the payload pushed over SSE. It mirrors the /api/v1/nodes
// response so the dashboard can update its fleet view without polling.
type fleetEvent struct {
	TS    int64               `json:"ts"`
	Nodes []store.NodeSummary `json:"nodes"`
}

// handleEvents streams fleet updates as Server-Sent Events. The browser's
// EventSource reconnects automatically; we additionally send a heartbeat
// comment so proxies do not close an idle connection.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// Tell EventSource to reconnect quickly, then send the current fleet.
	if _, err := fmt.Fprint(w, "retry: 4000\n\n"); err != nil {
		return
	}
	flusher.Flush()

	if err := s.sendFleet(r, w, flusher); err != nil {
		return
	}

	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if err := s.sendFleet(r, w, flusher); err != nil {
				return
			}
		}
	}
}

func (s *Server) sendFleet(r *http.Request, w http.ResponseWriter, flusher http.Flusher) error {
	nodes, err := s.store.ListNodes(r.Context())
	if err != nil {
		s.log.Error("events: list nodes", "error", err)
		// Keep the stream open and try again on the next tick rather than
		// terminating on a transient database error.
		return nil
	}
	if nodes == nil {
		nodes = []store.NodeSummary{}
	}
	payload, err := json.Marshal(fleetEvent{TS: time.Now().Unix(), Nodes: nodes})
	if err != nil {
		s.log.Error("events: marshal", "error", err)
		return nil
	}
	if _, err := fmt.Fprintf(w, "event: nodes\ndata: %s\n\n", payload); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}
