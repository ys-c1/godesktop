#!/usr/bin/env bash
# manual-repro.sh — 按事故场景逐终端录制人类可读的转交转录：
#   终端1 主实例常驻 -> 终端2 相对路径文件 -> 终端3 --new-window 中文文件名
#   -> 终端4 主实例卡住、第二实例超时退出码 4。
# 输出到 stdout（建议：bash scripts/manual-repro.sh | tee artifacts/manual-repro.txt）。
set -u

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="$REPO/build/godesktop"
W="$(mktemp -d /tmp/godesktop-repro-XXXXXX)"
PIDS=()

cleanup() {
  for p in "${PIDS[@]:-}"; do kill "$p" 2>/dev/null || true; done
  sleep 0.2
  for p in "${PIDS[@]:-}"; do kill -9 "$p" 2>/dev/null || true; done
  rm -rf "$W"
}
trap cleanup EXIT

mkdir -p "$W/home" "$W/home-stuck" "$W/docs"
printf '%%PDF-1.4 事故复现文件 report\n' > "$W/docs/report.pdf"
printf '%%PDF-1.4 中文文件名\n'          > "$W/docs/需求说明书.pdf"

( cd "$REPO" && go build -o "$BIN" ./cmd/godesktop )

wait_sock() { for i in $(seq 1 100); do [ -S "$1" ] && return 0; sleep 0.05; done; return 1; }

echo '# 终端 1：第一次启动（主实例常驻，等待转交）'
echo "\$ GODESKTOP_HOME=$W/home godesktop serve"
GODESKTOP_HOME="$W/home" "$BIN" serve >"$W/primary.out" 2>&1 &
PIDS+=($!)
wait_sock "$W/home/handoff.sock"
sed 's/^/  /' "$W/primary.out"
echo

echo '# 终端 2：第二次启动，终端相对路径（cwd=docs，必须携带 CWD）'
echo "\$ cd $W/docs && GODESKTOP_HOME=$W/home godesktop report.pdf"
( cd "$W/docs" && GODESKTOP_HOME="$W/home" "$BIN" report.pdf )
echo "  [第二实例退出码=$?]"
echo

echo '# 终端 3：第二次启动，--new-window + 中文绝对路径（必须携带 Action+Paths）'
echo "\$ GODESKTOP_HOME=$W/home godesktop --new-window $W/docs/需求说明书.pdf"
GODESKTOP_HOME="$W/home" "$BIN" --new-window "$W/docs/需求说明书.pdf"
echo "  [第二实例退出码=$?]"
echo

echo '# 终端 4：另起一个注入卡顿钩子的主实例；第二实例 300ms 超时'
echo "\$ GODESKTOP_STUCK=1 GODESKTOP_HOME=$W/home-stuck godesktop serve &"
GODESKTOP_HOME="$W/home-stuck" GODESKTOP_STUCK=1 "$BIN" serve >"$W/stuck.out" 2>&1 &
PIDS+=($!)
wait_sock "$W/home-stuck/handoff.sock"
echo "\$ GODESKTOP_HANDOFF_TIMEOUT_MS=300 godesktop $W/docs/report.pdf"
GODESKTOP_HOME="$W/home-stuck" GODESKTOP_HANDOFF_TIMEOUT_MS=300 "$BIN" "$W/docs/report.pdf"
echo "  [第二实例退出码=$?]"
echo

echo '# 主实例退出日志（终端 1 收到 SIGTERM 后的排空）：'
kill "${PIDS[0]}" 2>/dev/null || true
wait "${PIDS[0]}" 2>/dev/null || true
sed 's/^/  /' "$W/primary.out"
