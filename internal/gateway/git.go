package gateway

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type gitTokenKey struct{}

// proxyGit forwards git smart-HTTP traffic for the session's one allowed
// repository, adding the real token. The sandbox's git remote is
// <gateway>/git/<owner>/<repo>.git and it authenticates with its session token.
func (g *Gateway) proxyGit(w http.ResponseWriter, r *http.Request) {
	sess, ok := g.cfg.Store.Lookup(sessionToken(r))
	if !ok {
		// git only sends credentials after a basic-auth challenge.
		w.Header().Set("WWW-Authenticate", `Basic realm="agentbox"`)
		httpErr(w, http.StatusUnauthorized, "invalid session token")
		return
	}
	if g.git == nil {
		httpErr(w, http.StatusNotImplemented, "no git upstream configured")
		return
	}
	repo := r.PathValue("owner") + "/" + strings.TrimSuffix(r.PathValue("repo"), ".git")
	if sess.GitRepo == "" || !strings.EqualFold(repo, sess.GitRepo) {
		httpErr(w, http.StatusForbidden, "this session may not access "+repo)
		return
	}

	rest := r.PathValue("rest")
	switch {
	case r.Method == http.MethodGet && rest == "info/refs":
		svc := r.URL.Query().Get("service")
		if svc != "git-upload-pack" && svc != "git-receive-pack" {
			httpErr(w, http.StatusForbidden, "unsupported git service")
			return
		}
	case r.Method == http.MethodPost && rest == "git-upload-pack":
	case r.Method == http.MethodPost && rest == "git-receive-pack":
		body, err := checkPush(r, g.cfg.PushBranchPrefix)
		if err != nil {
			httpErr(w, http.StatusForbidden, err.Error())
			return
		}
		r.Body = body
	default:
		httpErr(w, http.StatusNotFound, "not a git endpoint")
		return
	}

	// Always address the upstream as owner/repo.git, whatever the client sent.
	r.URL.Path = "/git/" + repo + ".git/" + rest
	ctx := context.WithValue(r.Context(), gitTokenKey{}, sess.GitToken)
	g.git.ServeHTTP(w, r.WithContext(ctx))
}

// checkPush reads the ref-update commands at the start of a receive-pack
// request and rejects the push unless every ref is a branch under prefix.
// It returns a body that replays what it read, followed by the rest.
func checkPush(r *http.Request, prefix string) (io.ReadCloser, error) {
	if r.Header.Get("Content-Encoding") != "" {
		return nil, fmt.Errorf("encoded push bodies are not accepted")
	}
	const maxCommandBytes = 1 << 20
	br := bufio.NewReader(r.Body)
	var seen bytes.Buffer

	for {
		var hdr [4]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return nil, fmt.Errorf("malformed push")
		}
		seen.Write(hdr[:])
		n, err := strconv.ParseUint(string(hdr[:]), 16, 16)
		if err != nil {
			return nil, fmt.Errorf("malformed push")
		}
		if n == 0 { // flush packet: end of the command list
			break
		}
		if n < 4 || seen.Len()+int(n) > maxCommandBytes {
			return nil, fmt.Errorf("malformed push")
		}
		line := make([]byte, n-4)
		if _, err := io.ReadFull(br, line); err != nil {
			return nil, fmt.Errorf("malformed push")
		}
		seen.Write(line)

		cmd, _, _ := strings.Cut(string(line), "\x00") // capabilities follow a NUL
		cmd = strings.TrimSuffix(cmd, "\n")
		if strings.HasPrefix(cmd, "shallow ") {
			continue
		}
		parts := strings.Split(cmd, " ")
		if len(parts) != 3 { // also rejects signed pushes ("push-cert")
			return nil, fmt.Errorf("unsupported push command")
		}
		if ref := parts[2]; !strings.HasPrefix(ref, "refs/heads/"+prefix) || strings.Contains(ref, "..") {
			return nil, fmt.Errorf("pushes are limited to branches under %q, refused %s", prefix, ref)
		}
	}
	return struct {
		io.Reader
		io.Closer
	}{io.MultiReader(&seen, br), r.Body}, nil
}
