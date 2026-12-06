GO ?= go

.PHONY: all test langcensus bench

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 语言切换菜单刷新的取证报告：缓存/刷新对照、60% 普查、刷新点遗漏矩阵。
langcensus:
	$(GO) run ./cmd/godesktop langcensus

# 按窗口重建 vs 全量重启的性能对照。
bench:
	$(GO) test ./api/ -run=^$$ -bench='BenchmarkRebuildOneWindowInProcess|BenchmarkSwitchAllPointsInProcess|BenchmarkFullRestartAndSwitch' -benchmem
