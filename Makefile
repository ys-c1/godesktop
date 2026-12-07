GO ?= go

.PHONY: all test lock-exp

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 重跑单实例锁两版对照实验，生成 artifacts/lock-expiry-report.md 与
# artifacts/lock-experiment.json（默认参数即报告中的 6s/30s 两端、13/100 混合负载）。
lock-exp:
	$(GO) run ./cmd/lockexp -out artifacts/lock-expiry-report.md -json artifacts/lock-experiment.json
