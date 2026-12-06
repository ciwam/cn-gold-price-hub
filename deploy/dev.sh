#!/usr/bin/env bash
# 本地调试与构建脚本
#
# 用法: ./dev.sh <命令>
#
# 命令:
#   run        前台运行服务（go run，Ctrl-C 停止）
#   run-bg     后台运行服务（日志输出到 logs/dev-server.log）
#   stop       停止后台运行的服务
#   build      构建 linux-amd64 发布包（dist/gold-price-hub-linux-amd64.tar.gz）
#   clean      清理构建与运行缓存（Go 缓存 + 二进制 + dist + data/logs）
#
# 每次运行或构建开始与结束都会自动清理缓存（双清理）。

set -euo pipefail

# 脚本位于 deploy/，项目根为其上一级
PROJECT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$PROJECT_DIR"

DEPLOY_DIR="deploy"
PID_FILE="${DEPLOY_DIR}/.dev-server.pid"
BG_LOG="${DEPLOY_DIR}/dev-server.log"
DIST_DIR="${DEPLOY_DIR}/dist"
BIN_NAME="gold-price-hub"

bold() { printf '\033[1m%s\033[0m\n' "$*"; }

usage() {
  bold "gold-price-hub 本地开发脚本"
  echo
  echo "用法: deploy/dev.sh <命令>"
  echo
  echo "命令:"
  echo "  run        前台运行服务（go run，Ctrl-C 停止）"
  echo "  run-bg     后台运行服务（日志: ${BG_LOG}）"
  echo "  stop       停止后台运行的服务"
  echo "  build      构建 linux-amd64 发布包（${DIST_DIR}/）"
  echo "  clean      清理构建与运行缓存"
  echo
  echo "说明: run/run-bg/build 在开始与结束时均自动执行一次缓存清理（双清理）。"
  echo "      本地运行产生的 data/ logs/ config.yaml 均放在 ${DEPLOY_DIR}/ 下。"
}

# 清理 Go 构建缓存与本次开发产生的本地产物（不动 git 跟踪的文件）
do_clean() {
  bold "==> 清理缓存"
  go clean -cache -testcache 2>/dev/null || true
  rm -rf "${DIST_DIR}" "${BIN_NAME}" "${BIN_NAME}.exe" internal/webui/dist
  # deploy/data deploy/logs 是运行产物，保留目录本身，清空内容
  [ -d "${DEPLOY_DIR}/data" ] && find "${DEPLOY_DIR}/data" -mindepth 1 -delete 2>/dev/null || true
  [ -d "${DEPLOY_DIR}/logs" ] && find "${DEPLOY_DIR}/logs" -mindepth 1 -delete 2>/dev/null || true
  echo "    完成（Go 缓存、${DIST_DIR}/、${DEPLOY_DIR}/data、${DEPLOY_DIR}/logs 已清理）"
}

cmd_run() {
  do_clean
  # 前端 dist 拷入 embed 目录（无 dist 则先构建）
  if [ ! -d web/dist ]; then
    echo "==> 构建前端"
    (cd web && npm run build >/dev/null 2>&1) || { echo "前端构建失败"; exit 1; }
  fi
  rm -rf internal/webui/dist && cp -r web/dist internal/webui/dist
  local child
  go run ./cmd/server -data-dir "${DEPLOY_DIR}/data" -log-dir "${DEPLOY_DIR}/logs" "$@" &
  child=$!
  # Ctrl+C / SIGTERM：先终止服务进程并等它退出，再由 EXIT trap 清理缓存
  shutdown_child() {
    kill "$child" 2>/dev/null || true
    wait "$child" 2>/dev/null || true
  }
  trap 'shutdown_child; exit 130' INT
  trap 'shutdown_child; exit 143' TERM
  trap 'do_clean' EXIT
  bold "==> 前台运行（Ctrl-C 停止：先停服务，再清理缓存）"
  wait "$child"
}

cmd_run_bg() {
  do_clean
  mkdir -p "${DEPLOY_DIR}/logs"
  if [ -f "${PID_FILE}" ] && kill -0 "$(cat "${PID_FILE}")" 2>/dev/null; then
    echo "后台服务已在运行（PID $(cat "${PID_FILE}")），先执行 deploy/dev.sh stop"
    trap - EXIT
    return 1
  fi
  bold "==> 后台运行（日志: ${BG_LOG}）"
  go build -o "${BIN_NAME}" ./cmd/server
  nohup "./${BIN_NAME}" -data-dir "${DEPLOY_DIR}/data" -log-dir "${DEPLOY_DIR}/logs" "$@" > "${BG_LOG}" 2>&1 &
  echo $! > "${PID_FILE}"
  echo "    PID $(cat "${PID_FILE}") 已启动"
  echo "    查看日志: tail -f ${BG_LOG}"
  echo "    停止:     ./dev.sh stop"
  do_clean
  trap - EXIT
  echo
  bold "服务运行中（缓存已清理；PID: $(cat "${PID_FILE}")）"
}

cmd_stop() {
  if [ ! -f "${PID_FILE}" ]; then
    echo "没有正在运行的后台服务"
    return 0
  fi
  local pid
  pid="$(cat "${PID_FILE}")"
  if kill -0 "${pid}" 2>/dev/null; then
    bold "==> 停止后台服务（PID ${pid}）"
    kill "${pid}"
    for _ in $(seq 1 20); do
      kill -0 "${pid}" 2>/dev/null || break
      sleep 0.5
    done
    kill -0 "${pid}" 2>/dev/null && kill -9 "${pid}"
    echo "    已停止"
  else
    echo "进程 ${pid} 已不在运行"
  fi
  rm -f "${PID_FILE}"
}

cmd_build() {
  do_clean
  trap 'do_clean' EXIT
  trap 'exit 143' TERM
  bold "==> 构建前端 + linux-amd64"
  # 前端：构建并拷入 embed 目录
  (cd web && npm run build >/dev/null 2>&1) || { echo "前端构建失败"; exit 1; }
  rm -rf internal/webui/dist
  cp -r web/dist internal/webui/dist
  # 后端：交叉编译（deploy/ 下的 config.yaml 若存在一并打包）
  mkdir -p "${DIST_DIR}"
  local out="${DIST_DIR}/${BIN_NAME}-linux-amd64"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" \
    -o "${out}" ./cmd/server
  tar -czf "${out}.tar.gz" -C "${DIST_DIR}" "$(basename "${out}")"
  rm -f "${out}"
  echo "    产物: ${out}.tar.gz ($(du -h "${out}.tar.gz" | cut -f1))"
  # trap EXIT 会在退出时再执行一次 do_clean
}

case "${1:-}" in
  run)    shift; cmd_run "$@" ;;
  run-bg) shift; cmd_run_bg "$@" ;;
  stop)   cmd_stop ;;
  build)  shift; cmd_build "$@" ;;
  clean)  do_clean ;;
  ""|-h|--help|help) usage ;;
  *) echo "未知命令: $1"; echo; usage; exit 1 ;;
esac
