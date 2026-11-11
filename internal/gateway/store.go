// Package gateway is the only way out of a sandbox.
//
// A sandbox holds a session token and nothing else. The gateway swaps that
// token for real credentials on LLM calls and git traffic, keeps the
// session's event log, and filters all other egress.
package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
)

var (
	ErrNoSession     = errors.New("session not found")
	ErrSessionExists = errors.New("session already exists")
)

// SessionConfig is what the control plane decides when it opens a session.
type SessionConfig struct {
	ID string `json:"id"`
	// GitRepo is the single "owner/repo" this session may clone and push to.
	GitRepo  string `json:"git_repo,omitempty"`
	GitToken string `json:"git_token,omitempty"` // never sent to the sandbox
	// AllowedHosts lists hosts reachable through the egress proxy. An entry
	// starting with "." matches any subdomain (".npmjs.org").
	AllowedHosts []string `json:"allowed_hosts,omitempty"`
	// MaxLLMRequests caps LLM calls for the session. 0 means no cap.
	MaxLLMRequests int `json:"max_llm_requests,omitempty"`
}

type session struct {
	cfg         SessionConfig
	llmRequests int
	events      []json.RawMessage
}

// Store keeps sessions in memory. It is the seam for a Postgres-backed store.
type Store struct {
	mu      sync.Mutex
	byID    map[string]*session
	byToken map[[32]byte]*session // keyed by SHA-256 so raw tokens are not kept
}

func NewStore() *Store {
	return &Store{byID: map[string]*session{}, byToken: map[[32]byte]*session{}}
}

// Create opens a session and returns its token. The token is shown once.
func (s *Store) Create(cfg SessionConfig) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := "sbx_" + hex.EncodeToString(buf)

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[cfg.ID]; ok {
		return "", ErrSessionExists
	}
	sess := &session{cfg: cfg}
	s.byID[cfg.ID] = sess
	s.byToken[sha256.Sum256([]byte(token))] = sess
	return token, nil
}

// Lookup returns the session config for a token.
func (s *Store) Lookup(token string) (SessionConfig, bool) {
	if token == "" {
		return SessionConfig{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.byToken[sha256.Sum256([]byte(token))]
	if !ok {
		return SessionConfig{}, false
	}
	return sess.cfg, true
}

// Revoke ends a session. Its token stops working immediately.
func (s *Store) Revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.byID[id]
	if !ok {
		return ErrNoSession
	}
	delete(s.byID, id)
	for k, v := range s.byToken {
		if v == sess {
			delete(s.byToken, k)
		}
	}
	return nil
}

// CountLLMRequest records one LLM call and reports whether it is within the cap.
func (s *Store) CountLLMRequest(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.byID[id]
	if !ok {
		return false
	}
	if sess.cfg.MaxLLMRequests > 0 && sess.llmRequests >= sess.cfg.MaxLLMRequests {
		return false
	}
	sess.llmRequests++
	return true
}

func (s *Store) AppendEvent(id string, ev json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.byID[id]
	if !ok {
		return ErrNoSession
	}
	sess.events = append(sess.events, ev)
	return nil
}

func (s *Store) Events(id string) ([]json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.byID[id]
	if !ok {
		return nil, ErrNoSession
	}
	return append([]json.RawMessage{}, sess.events...), nil
}
