GO ?= go

.PHONY: all test report

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

report:
	$(GO) run ./cmd/undoreport -n 1000 -seed 20261208 -ratio 0.43 \
		-work artifacts/undo-audit-work -out artifacts/undo-report
