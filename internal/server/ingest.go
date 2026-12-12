package server

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/auth"
	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

// maxIngestBytes caps both the compressed request body and the decompressed
// JSON, so a small gzip bomb cannot exhaust memory.
const maxIngestBytes = 8 << 20

type ingestResponse struct {
	Inserted  int `json:"inserted"`
	Duplicate int `json:"duplicate"`
	Rejected  int `json:"rejected"`
}

// handleIngest accepts a batch from an agent. Authentication is a bearer
// token; only its hash is stored, so the lookup is a single indexed read.
func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r.Header.Get("Authorization"))
	if !ok || !auth.ValidToken(token) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing or malformed agent token"})
		return
	}

	node, err := s.store.NodeByTokenHash(r.Context(), auth.HashToken(token))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unknown agent token"})
		return
	}
	if err != nil {
		s.log.Error("ingest: token lookup failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if node.Status == store.NodeDisabled {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "node is disabled"})
		return
	}

	body := http.MaxBytesReader(w, r.Body, maxIngestBytes)
	var reader io.Reader = body
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))) {
	case "", "identity":
	case "gzip":
		zr, err := gzip.NewReader(body)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid gzip body"})
			return
		}
		defer func() { _ = zr.Close() }()
		reader = zr
	default:
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "unsupported content encoding"})
		return
	}

	var batch ingest.Batch
	dec := json.NewDecoder(io.LimitReader(reader, maxIngestBytes+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&batch); err != nil {
		s.writeDecodeError(w, err)
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unexpected data after JSON body"})
		return
	}
	if err := batch.EnvelopeError(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	now := time.Now().Unix()
	accepted, rejected, reason := batch.Validate(now, s.cfg.Retention.Raw.Duration())
	if reason != "" {
		s.log.Debug("ingest rejected samples", "node", node.Name, "rejected", rejected, "reason", reason)
	}

	resp := ingestResponse{Rejected: rejected}
	if len(accepted) > 0 {
		batch.Samples = accepted
		stats, err := s.store.Ingest(r.Context(), node.ID, &batch, now)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "node is disabled"})
			return
		}
		if err != nil {
			s.log.Error("ingest failed", "node", node.Name, "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not store batch"})
			return
		}
		resp.Inserted = stats.Inserted
		resp.Duplicate = stats.Duplicate
	}

	s.log.Debug("ingest batch",
		"node", node.Name,
		"inserted", resp.Inserted,
		"duplicate", resp.Duplicate,
		"rejected", resp.Rejected,
	)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) writeDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "batch too large"})
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
}

func bearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	return strings.TrimSpace(header[len(prefix):]), true
}
