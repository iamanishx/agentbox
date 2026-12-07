.PHONY: build test run-fake

build:
	go build -o bin/sandboxd ./cmd/sandboxd
	go build -o bin/gateway ./cmd/gateway

test:
	go vet ./... && go test ./...

# Runs the sandboxd with the in-memory fake backend (no runsc needed).
run-fake: build
	./bin/sandboxd --backend=fake --listen=127.0.0.1:7070
