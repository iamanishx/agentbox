// Package sandboxd is the HTTP/JSON API of the sandboxd daemon.
//
// It is plain HTTP for now so it can be driven with curl. It moves to gRPC
// when streaming exec is added.
package sandboxd

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/iamanishx/agentbox/internal/sandbox"
)

type Server struct {
	Backend sandbox.Backend
	// Token, when set, must be sent as "Authorization: Bearer <token>".
	Token string
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("POST /v1/sandboxes", s.create)
	mux.HandleFunc("GET /v1/sandboxes", s.list)
	mux.HandleFunc("DELETE /v1/sandboxes/{id}", s.destroy)
	mux.HandleFunc("POST /v1/sandboxes/{id}/exec", s.exec)
	mux.HandleFunc("POST /v1/sandboxes/{id}/checkpoint", s.checkpoint)
	mux.HandleFunc("POST /v1/snapshots/{id}/restore", s.restore)
	return s.auth(mux)
}

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Token != "" && r.URL.Path != "/healthz" {
			got := r.Header.Get("Authorization")
			if subtle.ConstantTimeCompare([]byte(got), []byte("Bearer "+s.Token)) != 1 {
				writeErr(w, http.StatusUnauthorized, "unauthorized")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var spec sandbox.Spec
	if !decode(w, r, &spec) {
		return
	}
	if !sandbox.ValidID(spec.ID) {
		writeErr(w, http.StatusBadRequest, "id must match [a-z0-9][a-z0-9-]{0,62}")
		return
	}
	spec.ApplyDefaults()
	sb, err := s.Backend.Create(r.Context(), spec)
	respond(w, http.StatusCreated, sb, err)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	sbs, err := s.Backend.List(r.Context())
	respond(w, http.StatusOK, sbs, err)
}

func (s *Server) destroy(w http.ResponseWriter, r *http.Request) {
	err := s.Backend.Destroy(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, map[string]bool{"destroyed": true}, err)
}

func (s *Server) exec(w http.ResponseWriter, r *http.Request) {
	var req sandbox.ExecRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := s.Backend.Exec(r.Context(), r.PathValue("id"), req)
	respond(w, http.StatusOK, res, err)
}

func (s *Server) checkpoint(w http.ResponseWriter, r *http.Request) {
	var opts sandbox.CheckpointOptions
	if r.ContentLength != 0 && !decode(w, r, &opts) {
		return
	}
	snap, err := s.Backend.Checkpoint(r.Context(), r.PathValue("id"), opts)
	respond(w, http.StatusCreated, snap, err)
}

func (s *Server) restore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NewID string `json:"new_id"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !sandbox.ValidID(req.NewID) {
		writeErr(w, http.StatusBadRequest, "new_id must match [a-z0-9][a-z0-9-]{0,62}")
		return
	}
	sb, err := s.Backend.Restore(r.Context(), r.PathValue("id"), req.NewID)
	respond(w, http.StatusCreated, sb, err)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func respond(w http.ResponseWriter, okStatus int, v any, err error) {
	switch {
	case err == nil:
		writeJSON(w, okStatus, v)
	case errors.Is(err, sandbox.ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, sandbox.ErrAlreadyExists):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
