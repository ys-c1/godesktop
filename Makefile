GO ?= go

.PHONY: all test audit

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

audit:
	$(GO) run ./cmd/pathaudit
