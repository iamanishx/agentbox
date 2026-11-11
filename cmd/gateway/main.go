// gateway holds every credential and is the only way out of a sandbox.
package main

import (
	"flag"
	"log"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/iamanishx/agentbox/internal/gateway"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8080", "API address: LLM proxy, git proxy, events, admin")
	egress := flag.String("egress-listen", "127.0.0.1:8081", "forward-proxy address for other egress")
	flag.Parse()

	admin := os.Getenv("GATEWAY_ADMIN_TOKEN")
	if admin == "" {
		log.Fatal("GATEWAY_ADMIN_TOKEN must be set")
	}
	cfg := gateway.Config{
		Store:         gateway.NewStore(),
		AdminToken:    admin,
		LLMUpstream:   mustURL("LLM_UPSTREAM_URL", ""),
		LLMAuthHeader: envOr("LLM_AUTH_HEADER", "Authorization"),
		LLMAuthValue:  os.Getenv("LLM_AUTH_VALUE"),
		GitUpstream:   mustURL("GIT_UPSTREAM_URL", "https://github.com"),
	}
	if cfg.LLMUpstream == nil {
		log.Print("LLM_UPSTREAM_URL not set: /llm/ is disabled")
	}

	go func() {
		srv := &http.Server{Addr: *egress, Handler: &gateway.Egress{Store: cfg.Store}, ReadHeaderTimeout: 10 * time.Second}
		log.Printf("egress proxy listening on %s", *egress)
		log.Fatal(srv.ListenAndServe())
	}()
	srv := &http.Server{Addr: *listen, Handler: gateway.New(cfg).Handler(), ReadHeaderTimeout: 10 * time.Second}
	log.Printf("gateway listening on %s", *listen)
	log.Fatal(srv.ListenAndServe())
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func mustURL(key, def string) *url.URL {
	raw := envOr(key, def)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		log.Fatalf("%s is not a valid URL: %q", key, raw)
	}
	return u
}
