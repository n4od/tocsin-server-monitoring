package server

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/n4od/tocsin-server-monitoring/internal/auth"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

var (
	nodeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	labelKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$`)
	usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,31}$`)
)

func validUsername(username string) bool { return usernamePattern.MatchString(username) }

type nodeCreateRequest struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
}

type nodeTokenResponse struct {
	Node   *store.Node `json:"node"`
	Token  string      `json:"token"`
	Config string      `json:"config"`
	HubURL string      `json:"hub_url"`
}

// handleNodeCreate enrolls a node from the dashboard and returns the agent
// token exactly once.
func (s *Server) handleNodeCreate(w http.ResponseWriter, r *http.Request) {
	user := authUser(r)
	var req nodeCreateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if !nodeNamePattern.MatchString(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "node name must be 1-64 characters: letters, digits, dot, dash or underscore"})
		return
	}
	if err := validateLabels(req.Labels); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	token, err := auth.NewToken()
	if err != nil {
		s.log.Error("node create: token", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create node"})
		return
	}
	node, err := s.store.CreateNode(r.Context(), name, req.Labels, auth.HashToken(token))
	if errors.Is(err, store.ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a node with that name already exists"})
		return
	}
	if err != nil {
		s.log.Error("node create", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create node"})
		return
	}
	s.audit(r, user.Username, "node.created", node.Name, "enrolled from dashboard", "")
	writeJSON(w, http.StatusCreated, s.nodeTokenPayload(node, token))
}

// handleNodeToken rotates an agent token and returns the new value once.
func (s *Server) handleNodeToken(w http.ResponseWriter, r *http.Request) {
	user := authUser(r)
	node, err := s.store.FindNode(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}
	if err != nil {
		s.log.Error("node token: find node", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not rotate token"})
		return
	}

	token, err := auth.NewToken()
	if err != nil {
		s.log.Error("node token: generate", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not rotate token"})
		return
	}
	if err := s.store.UpdateNodeToken(r.Context(), node.ID, auth.HashToken(token)); err != nil {
		s.log.Error("node token: update", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not rotate token"})
		return
	}
	s.audit(r, user.Username, "node.token_rotated", node.Name, "previous token revoked", "")
	writeJSON(w, http.StatusOK, s.nodeTokenPayload(node, token))
}

// handleNodeDelete removes a node and all of its history.
func (s *Server) handleNodeDelete(w http.ResponseWriter, r *http.Request) {
	user := authUser(r)
	node, err := s.store.FindNode(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}
	if err != nil {
		s.log.Error("node delete: find node", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not remove node"})
		return
	}
	removed, err := s.store.DeleteNode(r.Context(), node.ID)
	if err != nil {
		s.log.Error("node delete", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not remove node"})
		return
	}
	if !removed {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}
	s.audit(r, user.Username, "node.removed", node.Name, "node and history deleted", "")
	w.WriteHeader(http.StatusNoContent)
}

// handleAudit returns recent operator actions for the account page.
func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	entries, err := s.store.ListAudit(r.Context(), 100)
	if err != nil {
		s.log.Error("list audit", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load audit log"})
		return
	}
	if entries == nil {
		entries = []store.AuditEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) nodeTokenPayload(node *store.Node, token string) nodeTokenResponse {
	hubURL := s.hubURL()
	return nodeTokenResponse{
		Node:   node,
		Token:  token,
		HubURL: hubURL,
		Config: fmt.Sprintf("agent:\n  hub_url: %s\n  token: %q\n", hubURL, token),
	}
}

func (s *Server) hubURL() string {
	if u := strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/"); u != "" {
		return u
	}
	scheme := "http"
	if s.cfg.TLS.Enabled {
		scheme = "https"
	}
	return scheme + "://" + s.cfg.Listen
}

func validateLabels(labels map[string]string) error {
	if len(labels) > 32 {
		return errors.New("at most 32 labels are allowed")
	}
	for k, v := range labels {
		if !labelKeyPattern.MatchString(k) {
			return fmt.Errorf("label key %q must be 1-32 characters: letters, digits, dot, dash or underscore", k)
		}
		if len(v) > 128 {
			return fmt.Errorf("label %q value must be at most 128 characters", k)
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("label %q value contains control characters", k)
		}
	}
	return nil
}
