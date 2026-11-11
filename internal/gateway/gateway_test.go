package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func do(t *testing.T, method, target, body string, hdr map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, target, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestLLMProxySwapsCredentials(t *testing.T) {
	var gotPath, gotKey, gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotKey, gotAuth = r.URL.Path, r.Header.Get("X-Api-Key"), r.Header.Get("Authorization")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	store := NewStore()
	gw := httptest.NewServer(New(Config{
		Store: store, AdminToken: "adm",
		LLMUpstream: mustParse(t, upstream.URL+"/base"), LLMAuthHeader: "x-api-key", LLMAuthValue: "real-key",
	}).Handler())
	defer gw.Close()

	// Sessions are created through the admin API.
	if code, _ := do(t, "POST", gw.URL+"/admin/sessions", `{"id":"s1"}`, nil); code != http.StatusUnauthorized {
		t.Fatalf("admin without token = %d, want 401", code)
	}
	code, body := do(t, "POST", gw.URL+"/admin/sessions", `{"id":"s1","max_llm_requests":2}`, map[string]string{"Authorization": "Bearer adm"})
	if code != http.StatusCreated {
		t.Fatalf("create session = %d %s", code, body)
	}
	var created struct{ Token string }
	json.Unmarshal([]byte(body), &created)

	if code, _ := do(t, "POST", gw.URL+"/llm/v1/messages", `{}`, map[string]string{"x-api-key": "wrong"}); code != http.StatusUnauthorized {
		t.Fatalf("bad token = %d, want 401", code)
	}

	// The token works as x-api-key and as a bearer token; neither reaches upstream.
	for _, hdr := range []map[string]string{
		{"x-api-key": created.Token},
		{"Authorization": "Bearer " + created.Token},
	} {
		gotKey, gotAuth = "", ""
		code, body := do(t, "POST", gw.URL+"/llm/v1/messages", `{}`, hdr)
		if code != http.StatusOK || body != `{"ok":true}` {
			t.Fatalf("llm call = %d %s", code, body)
		}
		if gotPath != "/base/v1/messages" || gotKey != "real-key" || gotAuth != "" {
			t.Fatalf("upstream saw path=%q key=%q auth=%q", gotPath, gotKey, gotAuth)
		}
	}

	if code, _ := do(t, "POST", gw.URL+"/llm/v1/messages", `{}`, map[string]string{"x-api-key": created.Token}); code != http.StatusTooManyRequests {
		t.Fatalf("third call = %d, want 429 from the cap of 2", code)
	}

	// Revoking the session kills the token.
	do(t, "DELETE", gw.URL+"/admin/sessions/s1", "", map[string]string{"Authorization": "Bearer adm"})
	if code, _ := do(t, "GET", gw.URL+"/v1/events", "", map[string]string{"x-api-key": created.Token}); code != http.StatusUnauthorized {
		t.Fatalf("after revoke = %d, want 401", code)
	}
}

func TestEventLogSurvivesTheSandbox(t *testing.T) {
	store := NewStore()
	gw := httptest.NewServer(New(Config{Store: store, AdminToken: "adm"}).Handler())
	defer gw.Close()
	tokA, _ := store.Create(SessionConfig{ID: "a"})
	tokB, _ := store.Create(SessionConfig{ID: "b"})
	auth := func(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }

	for _, ev := range []string{`{"role":"user","text":"hi"}`, `{"role":"assistant","text":"hello"}`} {
		if code, _ := do(t, "POST", gw.URL+"/v1/events", ev, auth(tokA)); code != http.StatusNoContent {
			t.Fatalf("append = %d", code)
		}
	}
	if code, _ := do(t, "POST", gw.URL+"/v1/events", `not json`, auth(tokA)); code != http.StatusBadRequest {
		t.Fatalf("non-JSON event = %d, want 400", code)
	}

	_, body := do(t, "GET", gw.URL+"/v1/events", "", auth(tokA))
	var evs []map[string]string
	json.Unmarshal([]byte(body), &evs)
	if len(evs) != 2 || evs[0]["text"] != "hi" || evs[1]["text"] != "hello" {
		t.Fatalf("events = %s", body)
	}
	// Another session sees only its own log.
	if _, body := do(t, "GET", gw.URL+"/v1/events", "", auth(tokB)); strings.TrimSpace(body) != "[]" {
		t.Fatalf("session b events = %s, want []", body)
	}
}
