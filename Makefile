GO ?= go

.PHONY: all test snapshot

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 窗口快照“有无校验”两版对照实验，结果写入 artifacts/snapshot/result.json
snapshot:
	$(GO) run ./cmd/snapshot-check artifacts/snapshot
