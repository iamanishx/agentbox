package gateway

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGitThroughGateway drives a real git client through the gateway to a
// real git server (git http-backend) that demands the upstream token.
func TestGitThroughGateway(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	execPath, _ := exec.Command(gitBin, "--exec-path").Output()
	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend not installed")
	}

	env := append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	git := func(dir string, args ...string) (string, error) {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	mustGit := func(dir string, args ...string) string {
		t.Helper()
		out, err := git(dir, args...)
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return out
	}

	// Upstream "GitHub": two bare repos, served only to the real token.
	root := t.TempDir()
	for _, repo := range []string{"acme/app.git", "acme/other.git"} {
		dir := filepath.Join(root, repo)
		os.MkdirAll(dir, 0o755)
		mustGit(dir, "init", "-q", "--bare", "-b", "main")
		mustGit(dir, "config", "http.receivepack", "true")
	}
	var upstreamAuthOK int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); user != "x-access-token" || pass != "real-gh-token" {
			http.Error(w, "bad credentials", http.StatusUnauthorized)
			return
		}
		upstreamAuthOK++
		(&cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}).ServeHTTP(w, r)
	}))
	defer upstream.Close()

	store := NewStore()
	gw := httptest.NewServer(New(Config{Store: store, AdminToken: "adm", GitUpstream: mustParse(t, upstream.URL)}).Handler())
	defer gw.Close()
	token, _ := store.Create(SessionConfig{ID: "s1", GitRepo: "acme/app", GitToken: "real-gh-token"})

	// The sandbox authenticates with its session token as the basic-auth password.
	remote := func(tok, repo string) string {
		return strings.Replace(gw.URL, "http://", "http://session:"+tok+"@", 1) + "/git/" + repo + ".git"
	}

	work := filepath.Join(t.TempDir(), "work")
	mustGit("", "clone", "-q", remote(token, "acme/app"), work)
	os.WriteFile(filepath.Join(work, "README.md"), []byte("hello\n"), 0o644)
	mustGit(work, "add", ".")
	mustGit(work, "commit", "-q", "-m", "first")

	// Pushing to main is refused by the gateway.
	if out, err := git(work, "push", "origin", "HEAD:refs/heads/main"); err == nil {
		t.Fatalf("push to main succeeded, want refusal\n%s", out)
	}
	if out, _ := git(filepath.Join(root, "acme/app.git"), "branch", "--list"); strings.TrimSpace(out) != "" {
		t.Fatalf("upstream has branches after refused push: %q", out)
	}

	// Pushing to an agent/ branch goes through.
	mustGit(work, "push", "-q", "origin", "HEAD:refs/heads/agent/fix-1")
	if out := mustGit(filepath.Join(root, "acme/app.git"), "branch", "--list"); !strings.Contains(out, "agent/fix-1") {
		t.Fatalf("upstream branches = %q, want agent/fix-1", out)
	}
	// One push cannot smuggle a second, forbidden ref alongside an allowed one.
	if out, err := git(work, "push", "origin", "HEAD:refs/heads/agent/ok", "HEAD:refs/heads/main"); err == nil {
		t.Fatalf("mixed push succeeded, want refusal\n%s", out)
	}
	// Tags are not branches under agent/.
	mustGit(work, "tag", "v1")
	if out, err := git(work, "push", "origin", "v1"); err == nil {
		t.Fatalf("tag push succeeded, want refusal\n%s", out)
	}

	// A fresh clone sees the pushed branch, so fetch works end to end.
	again := filepath.Join(t.TempDir(), "again")
	mustGit("", "clone", "-q", "-b", "agent/fix-1", remote(token, "acme/app"), again)
	if b, _ := os.ReadFile(filepath.Join(again, "README.md")); string(b) != "hello\n" {
		t.Fatalf("cloned README = %q", b)
	}

	// Other repositories and bad tokens are refused.
	if out, err := git("", "clone", "-q", remote(token, "acme/other"), filepath.Join(t.TempDir(), "x")); err == nil {
		t.Fatalf("clone of a repo outside the session succeeded\n%s", out)
	}
	if out, err := git("", "clone", "-q", remote("sbx_wrong", "acme/app"), filepath.Join(t.TempDir(), "y")); err == nil {
		t.Fatalf("clone with a bad session token succeeded\n%s", out)
	}
	if upstreamAuthOK == 0 {
		t.Fatal("upstream never saw the injected token")
	}
}
