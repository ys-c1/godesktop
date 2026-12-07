GO ?= go

.PHONY: all test report

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 重新生成同名策略核对表（覆盖次数与确认率，数字由确定性语料推演并经真实 Service 交叉核对）。
report:
	$(GO) run ./cmd/strategyreport > docs/strategy-report.md
