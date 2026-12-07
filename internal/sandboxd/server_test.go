package sandboxd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iamanishx/agentbox/internal/sandbox"
)

func call(t *testing.T, h http.Handler, method, path, body, token string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestLifecycle(t *testing.T) {
	h := (&Server{Backend: sandbox.NewFake()}).Handler()

	code, _ := call(t, h, "POST", "/v1/sandboxes", `{"id":"sb1","rootfs":"/r","args":["sleep","inf"]}`, "")
	if code != http.StatusCreated {
		t.Fatalf("create = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/sandboxes", `{"id":"sb1","rootfs":"/r","args":["x"]}`, ""); code != http.StatusConflict {
		t.Fatalf("duplicate create = %d, want 409", code)
	}

	code, out := call(t, h, "POST", "/v1/sandboxes/sb1/exec", `{"args":["echo","hi"]}`, "")
	if code != http.StatusOK || out["stdout"] != "echo hi\n" {
		t.Fatalf("exec = %d %v", code, out)
	}

	// Hibernate, then exec must fail until the sandbox is restored.
	code, out = call(t, h, "POST", "/v1/sandboxes/sb1/checkpoint", "", "")
	if code != http.StatusCreated {
		t.Fatalf("checkpoint = %d %v", code, out)
	}
	snapID := out["id"].(string)
	if code, _ := call(t, h, "POST", "/v1/sandboxes/sb1/exec", `{"args":["x"]}`, ""); code != http.StatusNotFound {
		t.Fatalf("exec on hibernated = %d, want 404", code)
	}
	if code, _ := call(t, h, "POST", "/v1/snapshots/"+snapID+"/restore", `{"new_id":"sb1"}`, ""); code != http.StatusCreated {
		t.Fatalf("restore = %d", code)
	}
	if code, _ := call(t, h, "POST", "/v1/sandboxes/sb1/exec", `{"args":["x"]}`, ""); code != http.StatusOK {
		t.Fatalf("exec after restore = %d", code)
	}

	if code, _ := call(t, h, "DELETE", "/v1/sandboxes/sb1", "", ""); code != http.StatusOK {
		t.Fatalf("destroy = %d", code)
	}
	if code, _ := call(t, h, "DELETE", "/v1/sandboxes/sb1", "", ""); code != http.StatusNotFound {
		t.Fatalf("second destroy = %d, want 404", code)
	}
}

func TestRejectsBadIDs(t *testing.T) {
	h := (&Server{Backend: sandbox.NewFake()}).Handler()
	for _, id := range []string{"", "../etc", "UPPER", "a/b", "-lead"} {
		body, _ := json.Marshal(map[string]any{"id": id, "rootfs": "/r", "args": []string{"x"}})
		if code, _ := call(t, h, "POST", "/v1/sandboxes", string(body), ""); code != http.StatusBadRequest {
			t.Errorf("id %q: create = %d, want 400", id, code)
		}
	}
}

func TestAuth(t *testing.T) {
	h := (&Server{Backend: sandbox.NewFake(), Token: "s3cret"}).Handler()
	if code, _ := call(t, h, "GET", "/v1/sandboxes", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("no token = %d, want 401", code)
	}
	if code, _ := call(t, h, "GET", "/v1/sandboxes", "", "wrong"); code != http.StatusUnauthorized {
		t.Fatalf("wrong token = %d, want 401", code)
	}
	if code, _ := call(t, h, "GET", "/v1/sandboxes", "", "s3cret"); code != http.StatusOK {
		t.Fatalf("right token = %d, want 200", code)
	}
	if code, _ := call(t, h, "GET", "/healthz", "", ""); code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", code)
	}
}
