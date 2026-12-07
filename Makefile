.PHONY: build test run-fake agent-e2e

build:
	go build -o bin/sandboxd ./cmd/sandboxd
	go build -o bin/gateway ./cmd/gateway

test:
	go vet ./... && go test ./...

# Runs the sandboxd with the in-memory fake backend (no runsc needed).
run-fake: build
	./bin/sandboxd --backend=fake --listen=127.0.0.1:7070

# Builds the agent image and runs it against the gateway and a mock model.
# Needs docker, node and jq.
agent-e2e:
	cd agent && npm ci --ignore-scripts
	./agent/test/e2e.sh
