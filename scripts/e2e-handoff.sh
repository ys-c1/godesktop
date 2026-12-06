#!/usr/bin/env bash
# e2e-handoff.sh — 用真实编译出的 godesktop 进程验证单实例转交：
#   A. 首次启动带文件参数 -> 本进程成为主实例并直接打开；
#   B. 主实例常驻后，各类第二次启动（绝对/相对路径、多文件、目录、
#      --new-window、--activate、深链、-- 分隔、本地命令）经 socket 转交，
#      校验退出码与 JSON 回执；
#   C. 主实例卡住 -> 第二实例 300ms 超时并以退出码 4 报错；
#   D. 结果写入 artifacts/e2e-results.tsv，日志由调用方 tee 到
#      artifacts/e2e-handoff.log。
set -u

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="$REPO/build/godesktop"
ART="$REPO/artifacts"
W="$(mktemp -d /tmp/godesktop-e2e-XXXXXX)"
FAILS=0
PIDS=()

log() { printf '\n===== %s =====\n' "$*"; }
ok()   { printf 'PASS: %s\n' "$*"; }
bad()  { printf 'FAIL: %s\n' "$*"; FAILS=$((FAILS+1)); }
check(){ # check <名称> <条件命令...>
  local name="$1"; shift
  if "$@"; then ok "$name"; else bad "$name"; fi
}

cleanup() {
  for p in "${PIDS[@]:-}"; do kill "$p" 2>/dev/null || true; done
  sleep 0.3
  for p in "${PIDS[@]:-}"; do kill -9 "$p" 2>/dev/null || true; done
  rm -rf "$W"
}
trap cleanup EXIT

mkdir -p "$ART"
TSV="$ART/e2e-results.tsv"
echo -e "case\texit_code\tassertions" > "$TSV"

log "构建二进制"
( cd "$REPO" && go build -o "$BIN" ./cmd/godesktop ) || { echo "构建失败"; exit 2; }

# ---- 夹具 ----
mkdir -p "$W/fx/invoices" "$W/fx/photos" "$W/fx/docs" "$W/fx/batch" \
         "$W/fx/project" "$W/fx/deep" "$W/fx/weird"
printf '%%PDF-1.4 fake invoice\n'        > "$W/fx/invoices/2026-11.pdf"
printf '\x89PNG\r\n\x1a\nimg'            > "$W/fx/photos/IMG_0421.png"
printf '\xff\xd8\xff\xe0jpg'             > "$W/fx/photos/cover.jpg"
printf '%%PDF-1.4 relative\n'             > "$W/fx/docs/report.pdf"
printf '# todo\n'                         > "$W/fx/notes-todo.md"
printf '\x89PNG\r\n\x1a\na'              > "$W/fx/batch/a.png"
printf '\xff\xd8\xff\xe0b'               > "$W/fx/batch/b.jpg"
printf 'plain txt\n'                      > "$W/fx/batch/c.txt"
printf '%%PDF-1.4 deeplink\n'             > "$W/fx/deep/notice.pdf"
printf '%%PDF-1.4 dash\n'                 > "$W/fx/weird/-weird-report.pdf"
printf '# project\n'                      > "$W/fx/project/README.md"

wait_sock() { # wait_sock <socket路径> <秒>
  local sock="$1" secs="$2" i
  for ((i=0; i<secs*20; i++)); do [ -S "$sock" ] && return 0; sleep 0.05; done
  return 1
}

run_case() { # run_case <id> <期望退出码> <stdout文件> -- <命令...>
  local id="$1" want_rc="$2" out="$3"; shift 3
  shift # 去掉 "--"
  local err="$W/${id}.err" rc=0
  "$@" >"$out" 2>"$err" || rc=$?
  echo -e "${id}\t${rc}\t$(tr '\n' ' ' <"$out" | head -c 300)" >> "$TSV"
  if [ "$rc" = "$want_rc" ]; then ok "$id 退出码=$rc"; else bad "$id 退出码=$rc，期望 $want_rc（stderr: $(cat "$err")）"; fi
  return 0
}

# ========== A. 首次启动带文件 = 主实例直接打开 ==========
log "A. 首次启动带文件参数（本进程应成为主实例并打开）"
HOME_A="$W/home-a"
GODESKTOP_HOME="$HOME_A" "$BIN" "$W/fx/invoices/2026-11.pdf" >"$W/a-primary.log" 2>&1 &
PIDS+=($!)
wait_sock "$HOME_A/handoff.sock" 5 || bad "A 主实例 socket 未就绪"
grep -q "主实例已就绪" "$W/a-primary.log" && ok "A 主实例就绪日志" || bad "A 缺就绪日志: $(cat "$W/a-primary.log")"
grep -q "\[opened\].*2026-11.pdf" "$W/a-primary.log" && ok "A 首次参数直接打开 PDF" || bad "A 首次参数未打开: $(cat "$W/a-primary.log")"

# 第二个进程再带一个 PNG -> socket 转交，JSON 回执
run_case A2-second-png 0 "$W/a2.json" -- env GODESKTOP_HOME="$HOME_A" "$BIN" --json "$W/fx/photos/IMG_0421.png"
grep -q '"ok": true' "$W/a2.json" && ok "A2 回执 ok=true" || bad "A2 回执: $(cat "$W/a2.json")"
grep -q 'IMG_0421.png' "$W/a2.json" && ok "A2 回执含目标文件" || bad "A2 回执缺文件"
grep -q '"window": "main"' "$W/a2.json" && ok "A2 默认落入 main 窗口" || bad "A2 窗口落点: $(cat "$W/a2.json")"

kill "${PIDS[0]}" 2>/dev/null || true; wait "${PIDS[0]}" 2>/dev/null || true

# ========== B. 常驻主实例 + 各类第二次启动 ==========
log "B. 常驻主实例，逐条第二次启动"
HOME_B="$W/home-b"
GODESKTOP_HOME="$HOME_B" "$BIN" serve >"$W/b-primary.log" 2>&1 &
PIDS+=($!)
wait_sock "$HOME_B/handoff.sock" 5 || { bad "B 主实例 socket 未就绪"; cat "$W/b-primary.log"; }

run_case B09-abs-pdf 0 "$W/b09.json" -- env GODESKTOP_HOME="$HOME_B" "$BIN" --json "$W/fx/invoices/2026-11.pdf"
grep -q '"status": "opened"' "$W/b09.json" && ok "B09 绝对路径 PDF opened" || bad "B09: $(cat "$W/b09.json")"

run_case B10-abs-png 0 "$W/b10.json" -- env GODESKTOP_HOME="$HOME_B" "$BIN" --json "$W/fx/photos/cover.jpg"
grep -q '"status": "opened"' "$W/b10.json" && ok "B10 绝对路径 JPG opened" || bad "B10"

run_case B11-relative-cwd 0 "$W/b11.json" -- bash -c 'cd "$1" && GODESKTOP_HOME="$2" "$3" --json report.pdf' _ "$W/fx/docs" "$HOME_B" "$BIN"
grep -q 'docs/report.pdf' "$W/b11.json" && ok "B11 相对路径按 CWD 解析" || bad "B11: $(cat "$W/b11.json")"

run_case B12-relative-subdir 0 "$W/b12.json" -- bash -c 'cd "$1" && GODESKTOP_HOME="$2" "$3" --json notes-todo.md' _ "$W/fx" "$HOME_B" "$BIN"
grep -q 'notes-todo.md' "$W/b12.json" && ok "B12 子目录相对路径" || bad "B12: $(cat "$W/b12.json")"

run_case B13-multi-reject 0 "$W/b13.json" -- bash -c 'cd "$1" && GODESKTOP_HOME="$2" "$3" --json a.png b.jpg c.txt' _ "$W/fx/batch" "$HOME_B" "$BIN"
grep -q '"status": "rejected"' "$W/b13.json" && ok "B13 c.txt 被拒并有回执" || bad "B13 缺拒绝项: $(cat "$W/b13.json")"
grep -q '扩展名不在白名单' "$W/b13.json" && ok "B13 拒绝原因回执" || bad "B13 缺原因"
[ "$(grep -c '"status": "opened"' "$W/b13.json")" = "2" ] && ok "B13 两个图片 opened" || bad "B13 opened 数=$(grep -c '"status": "opened"' "$W/b13.json")"

run_case B14-directory 0 "$W/b14.json" -- env GODESKTOP_HOME="$HOME_B" "$BIN" --json "$W/fx/project"
grep -q '"kind": "dir"' "$W/b14.json" && ok "B14 目录 kind=dir" || bad "B14: $(cat "$W/b14.json")"

run_case B15-new-window 0 "$W/b15.json" -- env GODESKTOP_HOME="$HOME_B" "$BIN" --json --new-window "$W/fx/invoices/2026-11.pdf"
grep -q '"action": "new-window"' "$W/b15.json" && ok "B15 Action=new-window 送达" || bad "B15 action: $(cat "$W/b15.json")"
grep -q '"window": "file:' "$W/b15.json" && ok "B15 独立 file:* 新窗口" || bad "B15 窗口: $(cat "$W/b15.json")"

run_case B16-new-window-multi 0 "$W/b16.json" -- env GODESKTOP_HOME="$HOME_B" "$BIN" --json --new-window "$W/fx/photos/IMG_0421.png" "$W/fx/docs/report.pdf"
[ "$(grep -c '"window": "file:' "$W/b16.json")" = "2" ] && ok "B16 两个独立新窗口" || bad "B16: $(cat "$W/b16.json")"

run_case B17-activate 0 "$W/b17.json" -- env GODESKTOP_HOME="$HOME_B" "$BIN" --json --activate
grep -q '"action": "activate"' "$W/b17.json" && ok "B17 activate 动作送达" || bad "B17: $(cat "$W/b17.json")"
grep -q '"window": "main"' "$W/b17.json" && ok "B17 聚焦 main" || bad "B17: $(cat "$W/b17.json")"

run_case B00-bare-icon 0 "$W/b00.json" -- env GODESKTOP_HOME="$HOME_B" "$BIN" --json
grep -q '"action": "open"' "$W/b00.json" && ok "B00 无参数二次启动按 open 空目标退化为激活" || bad "B00: $(cat "$W/b00.json")"
grep -q '"kind": "activate"' "$W/b00.json" && ok "B00 回执明细为 activate" || bad "B00 明细: $(cat "$W/b00.json")"
grep -q '"window": "main"' "$W/b00.json" && ok "B00 聚焦 main" || bad "B00 窗口: $(cat "$W/b00.json")"

DEEPLINK="godesktop://open?path=$W/fx/deep/notice.pdf"
run_case B18-deeplink 0 "$W/b18.json" -- env GODESKTOP_HOME="$HOME_B" "$BIN" --json "$DEEPLINK"
grep -q '"kind": "uri"' "$W/b18.json" && ok "B18 深链 kind=uri" || bad "B18: $(cat "$W/b18.json")"
grep -q 'deep/notice.pdf' "$W/b18.json" && ok "B18 深链目标打开" || bad "B18: $(cat "$W/b18.json")"

run_case B19-dashdash 0 "$W/b19.json" -- env GODESKTOP_HOME="$HOME_B" "$BIN" --json -- "$W/fx/weird/-weird-report.pdf"
grep -q '\-weird-report.pdf' "$W/b19.json" && ok "B19 -- 后连字符文件名打开" || bad "B19: $(cat "$W/b19.json")"

log "B20. 本地命令不经过单实例通道"
"$BIN" version >"$W/b20.out" 2>&1; rc=$?
[ "$rc" = "0" ] && grep -q "godesktop" "$W/b20.out" && ok "B20 version 本地退出 0" || bad "B20 version rc=$rc"
"$BIN" help >"$W/b21.out" 2>&1; rc=$?
[ "$rc" = "0" ] && grep -q "用法" "$W/b21.out" && ok "B21 help 本地退出 0" || bad "B21 help rc=$rc"

# ========== C. 主实例卡住 -> 超时退出码 4 ==========
log "C. 主实例卡住时第二实例必须超时报错退出"
HOME_C="$W/home-c"
GODESKTOP_HOME="$HOME_C" GODESKTOP_STUCK=1 "$BIN" serve >"$W/c-stuck.log" 2>&1 &
PIDS+=($!)
wait_sock "$HOME_C/handoff.sock" 5 || bad "C 卡住主实例 socket 未就绪"
GODESKTOP_HOME="$HOME_C" GODESKTOP_HANDOFF_TIMEOUT_MS=300 \
  "$BIN" "$W/fx/invoices/2026-11.pdf" >"$W/c-client.out" 2>"$W/c-client.err"; rc=$?
echo -e "C-timeout\t${rc}\t$(cat "$W/c-client.err" | tr '\n' ' ' | head -c 300)" >> "$TSV"
[ "$rc" = "4" ] && ok "C 超时退出码=4" || bad "C 超时退出码=$rc，期望 4；stderr: $(cat "$W/c-client.err")"
grep -q "转交超时" "$W/c-client.err" && ok "C stderr 明确报错（非静默）" || bad "C stderr: $(cat "$W/c-client.err")"
grep -q "请求 ID=" "$W/c-client.err" && ok "C 错误带请求 ID 便于排查" || bad "C 缺请求 ID"

# ========== 汇总 ==========
log "结果 TSV: $TSV"
cat "$TSV"
if [ "$FAILS" -eq 0 ]; then
  printf '\nE2E RESULT: PASS（全部断言通过）\n'
else
  printf '\nE2E RESULT: FAIL（%d 条断言失败）\n' "$FAILS"
fi
exit "$FAILS"
