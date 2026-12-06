GO ?= go

.PHONY: all test stats proof e2e

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 逐条统计：20 条启动记录，带/不带转交对照，产出 artifacts/handoff-stats.*
stats:
	$(GO) run ./cmd/handoffstats -out artifacts

# 共享文件 vs Unix socket 并发对照实验，产出 artifacts/channel-proof.*
proof:
	$(GO) run ./cmd/channelproof -out artifacts

# 真实编译二进制的端到端验证（双进程、回执、超时退出码）
e2e:
	bash scripts/e2e-handoff.sh
