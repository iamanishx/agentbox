.PHONY: build test run-fake

build:
	go build -o bin/node-agent ./cmd/node-agent
	go build -o bin/gateway ./cmd/gateway

test:
	go vet ./... && go test ./...

# Runs the node-agent with the in-memory fake backend (no runsc needed).
run-fake: build
	./bin/node-agent --backend=fake --listen=127.0.0.1:7070
