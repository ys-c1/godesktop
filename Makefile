GO ?= go

.PHONY: all test race sim

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

race:
	$(GO) test -race ./internal/wake/ ./api/

sim:
	$(GO) run ./cmd/wakesim --out artifacts/wake-drift-results.json
