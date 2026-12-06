GO ?= go

.PHONY: all test stagebench

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 暂存式更新“就地覆盖 vs 暂存切换”两版并排故障注入对照实验，
# 结果写入 artifacts/staged-update/result.json（锚点：就地覆盖无法启动 17%）。
stagebench:
	$(GO) run ./cmd/stagebench artifacts/staged-update
