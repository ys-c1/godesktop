GO ?= go

.PHONY: all test bench fsdemo

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 全屏恢复两版对比 + 状态缺失消融，产物写入 artifacts/
bench:
	$(GO) run ./cmd/winbench -outdir artifacts

# 端到端重演“全屏 -> 切换键回来 -> 恢复”事故序列
fsdemo:
	$(GO) run ./cmd/godesktop fsdemo
