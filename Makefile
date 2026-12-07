GO ?= go

.PHONY: all test shortcutaudit

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

shortcutaudit:
	$(GO) run ./cmd/shortcutaudit
