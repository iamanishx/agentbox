package gateway

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/iamanishx/agentbox/internal/sandbox"
)

type Config struct {
	Store      *Store
	AdminToken string // required for /admin/*

	// LLM calls to /llm/... are forwarded to LLMUpstream with LLMAuthHeader
	// set to LLMAuthValue, e.g. "x-api-key" or "Authorization: Bearer ...".
	LLMUpstream   *url.URL
	LLMAuthHeader string
	LLMAuthValue  string

	// GitUpstream is the git host, normally https://github.com.
	GitUpstream *url.URL
	// PushBranchPrefix limits pushes to branches under this prefix.
	PushBranchPrefix string
}

type Gateway struct {
	cfg Config
	llm *httputil.ReverseProxy
	git *httputil.ReverseProxy
}

func New(cfg Config) *Gateway {
	if cfg.PushBranchPrefix == "" {
		cfg.PushBranchPrefix = "agent/"
	}
	g := &Gateway{cfg: cfg}
	if cfg.LLMUpstream != nil {
		g.llm = &httputil.ReverseProxy{
			FlushInterval: -1, // pass streamed responses through as they arrive
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, "/llm")
				pr.Out.URL.RawPath = ""
				pr.SetURL(cfg.LLMUpstream)
				// Drop the session token wherever the client put it, then
				// add the real key.
				pr.Out.Header.Del("Authorization")
				pr.Out.Header.Del("X-Api-Key")
				pr.Out.Header.Set(cfg.LLMAuthHeader, cfg.LLMAuthValue)
			},
		}
	}
	if cfg.GitUpstream != nil {
		g.git = &httputil.ReverseProxy{FlushInterval: -1, Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, "/git")
			pr.Out.URL.RawPath = ""
			pr.SetURL(cfg.GitUpstream)
			pr.Out.Header.Del("Authorization")
			if tok, _ := pr.In.Context().Value(gitTokenKey{}).(string); tok != "" {
				pr.Out.SetBasicAuth("x-access-token", tok)
			}
		}}
	}
	return g
}

func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })

	mux.HandleFunc("POST /admin/sessions", g.admin(g.createSession))
	mux.HandleFunc("DELETE /admin/sessions/{id}", g.admin(g.revokeSession))
	mux.HandleFunc("GET /admin/sessions/{id}/events", g.admin(g.adminEvents))

	mux.HandleFunc("/llm/", g.session(g.proxyLLM))
	mux.HandleFunc("POST /v1/events", g.session(g.appendEvent))
	mux.HandleFunc("GET /v1/events", g.session(g.listEvents))
	mux.HandleFunc("/git/{owner}/{repo}/{rest...}", g.proxyGit)
	return mux
}

// sessionToken reads the session token from wherever a client is able to put
// it: LLM SDKs send their "API key" as a bearer token or as x-api-key, and
// git sends it as a basic-auth password.
func sessionToken(r *http.Request) string {
	if v := r.Header.Get("X-Api-Key"); v != "" {
		return v
	}
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return v
	}
	if _, pass, ok := r.BasicAuth(); ok {
		return pass
	}
	return ""
}

type sessionHandler func(http.ResponseWriter, *http.Request, SessionConfig)

func (g *Gateway) session(next sessionHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := g.cfg.Store.Lookup(sessionToken(r))
		if !ok {
			httpErr(w, http.StatusUnauthorized, "invalid session token")
			return
		}
		next(w, r, sess)
	}
}

func (g *Gateway) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Authorization")
		if g.cfg.AdminToken == "" || subtle.ConstantTimeCompare([]byte(got), []byte("Bearer "+g.cfg.AdminToken)) != 1 {
			httpErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

func (g *Gateway) createSession(w http.ResponseWriter, r *http.Request) {
	var cfg SessionConfig
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		httpErr(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if !sandbox.ValidID(cfg.ID) {
		httpErr(w, http.StatusBadRequest, "id must match [a-z0-9][a-z0-9-]{0,62}")
		return
	}
	token, err := g.cfg.Store.Create(cfg)
	if errors.Is(err, ErrSessionExists) {
		httpErr(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": cfg.ID, "token": token})
}

func (g *Gateway) revokeSession(w http.ResponseWriter, r *http.Request) {
	if err := g.cfg.Store.Revoke(r.PathValue("id")); err != nil {
		httpErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"revoked": true})
}

func (g *Gateway) adminEvents(w http.ResponseWriter, r *http.Request) {
	evs, err := g.cfg.Store.Events(r.PathValue("id"))
	if err != nil {
		httpErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, evs)
}

func (g *Gateway) proxyLLM(w http.ResponseWriter, r *http.Request, sess SessionConfig) {
	if g.llm == nil {
		httpErr(w, http.StatusNotImplemented, "no LLM upstream configured")
		return
	}
	if !g.cfg.Store.CountLLMRequest(sess.ID) {
		httpErr(w, http.StatusTooManyRequests, "session LLM request cap reached")
		return
	}
	g.llm.ServeHTTP(w, r)
}

func (g *Gateway) appendEvent(w http.ResponseWriter, r *http.Request, sess SessionConfig) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || !json.Valid(body) {
		httpErr(w, http.StatusBadRequest, "body must be JSON, at most 1 MB")
		return
	}
	if err := g.cfg.Store.AppendEvent(sess.ID, body); err != nil {
		httpErr(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (g *Gateway) listEvents(w http.ResponseWriter, _ *http.Request, sess SessionConfig) {
	evs, err := g.cfg.Store.Events(sess.ID)
	if err != nil {
		httpErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, evs)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
