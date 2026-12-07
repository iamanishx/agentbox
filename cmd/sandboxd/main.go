// sandboxd runs on every sandbox worker and manages the sandboxes on it.
package main

import (
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/iamanishx/agentbox/internal/sandboxd"
	"github.com/iamanishx/agentbox/internal/sandbox"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:7070", "address to listen on")
	backendName := flag.String("backend", "runsc", "sandbox backend: runsc or fake")
	dataDir := flag.String("data-dir", "/var/lib/agentbox", "bundles, snapshots and runsc state")
	runscBin := flag.String("runsc", "runsc", "path to the runsc binary")
	network := flag.String("network", "none", "runsc network mode: none, sandbox or host")
	flag.Parse()

	token := os.Getenv("AGENTBOX_TOKEN")
	// This API runs arbitrary commands, so it must not be reachable from
	// other machines without a token.
	if token == "" && !isLoopback(*listen) {
		log.Fatalf("refusing to listen on %s without AGENTBOX_TOKEN set", *listen)
	}

	var backend sandbox.Backend
	switch *backendName {
	case "fake":
		backend = sandbox.NewFake()
	case "runsc":
		b, err := sandbox.NewRunsc(sandbox.RunscConfig{Binary: *runscBin, DataDir: *dataDir, Network: *network})
		if err != nil {
			log.Fatal(err)
		}
		backend = b
	default:
		log.Fatalf("unknown backend %q", *backendName)
	}

	srv := &http.Server{
		Addr:              *listen,
		Handler:           (&sandboxd.Server{Backend: backend, Token: token}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("sandboxd listening on %s (backend=%s)", *listen, *backendName)
	log.Fatal(srv.ListenAndServe())
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
