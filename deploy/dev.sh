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
  echo "  deploy     构建并部署到远程服务器（清理→构建→上传→更新服务→健康检查→清理）"
  echo "  remote     远程服务管理: remote {start|stop|restart|status}"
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
  # 前端先构建并拷入 embed 目录（与 cmd_run 一致；否则 go build 缺 dist 必然失败）
  if [ ! -d web/dist ]; then
    echo "==> 构建前端"
    (cd web && npm run build >/dev/null 2>&1) || { echo "前端构建失败"; exit 1; }
  fi
  rm -rf internal/webui/dist && cp -r web/dist internal/webui/dist
  go build -o "${BIN_NAME}" ./cmd/server
  nohup "./${BIN_NAME}" -data-dir "${DEPLOY_DIR}/data" -log-dir "${DEPLOY_DIR}/logs" "$@" > "${BG_LOG}" 2>&1 &
  echo $! > "${PID_FILE}"
  echo "    PID $(cat "${PID_FILE}") 已启动"
  echo "    查看日志: tail -f ${BG_LOG}"
  echo "    停止:     ./dev.sh stop"
  # 只清构建缓存，不清 data/logs——服务正持有这些文件（清掉会破坏 SQLite WAL）
  go clean -cache -testcache 2>/dev/null || true
  rm -rf "${DIST_DIR}" "${BIN_NAME}" "${BIN_NAME}.exe"
  trap - EXIT
  echo
  bold "服务运行中（PID: $(cat "${PID_FILE}")）"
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

# ---- 远程部署（deploy 命令）----

# 远程服务器信息从本地未跟踪文件读取（deploy/host.local.sh），
# 不入库——公网仓库暴露 IP+用户名+端口组合等于给 SSH 爆破指路。
# 文件格式：
#   SSH_HOST="qing@<服务器IP>"
#   SSH_PORT=<SSH端口>
if [ -f "${DEPLOY_DIR}/host.local.sh" ]; then
  # shellcheck disable=SC1091
  source "${DEPLOY_DIR}/host.local.sh"
fi
SSH_HOST="${SSH_HOST:-}"
SSH_PORT="${SSH_PORT:-22}"
if [ -z "${SSH_HOST}" ]; then
  echo ">>> 缺少远程主机配置：请创建 ${DEPLOY_DIR}/host.local.sh 并设置 SSH_HOST（参见 deploy/README.md）" >&2
  SSH_HOST="unset@localhost" # 保证 usage/非远程命令仍可运行
fi
REMOTE_DIR="/opt/cn-gold-price-hub"
REMOTE_BIN="${BIN_NAME}"
# 服务监听 28090；对外经 nginx 反代 23039 → 127.0.0.1:28090（挂 X-Forwarded-For）
REMOTE_PORT="28090"
LOCAL_TARBALL="${DIST_DIR}/${BIN_NAME}-linux-amd64.tar.gz"
HEALTH_PATH="/api/health"

SSH_CMD() { sshpass -e ssh "${SSH_HOST}" -p"${SSH_PORT}" "$@"; }
SCP_CMD() { sshpass -e scp -P"${SSH_PORT}" "$@"; }

check_sshpass() {
  if [ -z "${SSHPASS:-}" ]; then
    echo ">>> 请先设置远程密码环境变量: export SSHPASS=<密码>"
    exit 1
  fi
}

# cmd_deploy 流程：清理 → 构建 → 上传(原子切换) → 更新服务 → 健康检查 → 清理
cmd_deploy() {
  check_sshpass
  trap 'do_clean' EXIT
  trap 'exit 143' TERM

  do_clean                       # 1. 清理缓存
  cmd_build_local                # 2. 本地构建打包（不重复清理）

  bold "==> 上传到远程 ${REMOTE_DIR}"
  SSH_CMD "mkdir -p ${REMOTE_DIR}/data ${REMOTE_DIR}/logs ${REMOTE_DIR}/tmp"
  local ts remote_tmp is_fresh
  ts="$(date +%Y%m%d-%H%M%S)"
  remote_tmp="${REMOTE_DIR}/tmp"
  # holidays.json 为代码维护数据，随二进制一并覆盖上传（不同于 config.yaml）
  SCP_CMD "holidays.json" "${SSH_HOST}:${remote_tmp}/holidays.json.new"
  # 更新部署（远程已有二进制）只更新程序，不动远程 config.yaml 与数据；
  # 全新部署（目录为空）才上传 config.yaml。
  # fail-closed：SSH 探测失败直接中止（若吞成 yes 会误走全新部署、覆盖远程 config.yaml）
  is_fresh="$(SSH_CMD "[ -f ${REMOTE_DIR}/${REMOTE_BIN} ] && echo no || echo yes")" \
    || { echo ">>> SSH 探测失败（网络/认证异常），中止部署以免误覆盖远程配置"; exit 1; }
  if [ "${is_fresh}" = "yes" ]; then
    echo "    全新部署：上传二进制 + config.yaml"
    SCP_CMD "${DEPLOY_DIR}/config.yaml" "${SSH_HOST}:${remote_tmp}/config.yaml.new"
  else
    echo "    更新部署：仅更新二进制（保留远程 config.yaml 与 data/logs）"
  fi
  # 二进制先传 tmp，成功后切换（&& 串联保证原子性：任一步失败立即中断，不留中间态）
  SCP_CMD "${DIST_DIR}/${BIN_NAME}-linux-amd64" "${SSH_HOST}:${remote_tmp}/${REMOTE_BIN}.new"
  if [ "${is_fresh}" = "yes" ]; then
    SSH_CMD "set -e; chmod +x ${remote_tmp}/${REMOTE_BIN}.new &&
             if [ -f ${REMOTE_DIR}/${REMOTE_BIN} ]; then mv ${REMOTE_DIR}/${REMOTE_BIN} ${remote_tmp}/${REMOTE_BIN}.bak-${ts}; fi &&
             if [ -f ${REMOTE_DIR}/config.yaml ]; then mv ${REMOTE_DIR}/config.yaml ${remote_tmp}/config.yaml.bak-${ts}; fi &&
             mv ${remote_tmp}/${REMOTE_BIN}.new ${REMOTE_DIR}/${REMOTE_BIN} &&
             mv ${remote_tmp}/config.yaml.new ${REMOTE_DIR}/config.yaml &&
             mv ${remote_tmp}/holidays.json.new ${REMOTE_DIR}/holidays.json &&
             cd ${remote_tmp} && ls -t ${REMOTE_BIN}.bak-* 2>/dev/null | tail -n +4 | xargs -r rm -f"
  else
    SSH_CMD "set -e; chmod +x ${remote_tmp}/${REMOTE_BIN}.new &&
             mv ${REMOTE_DIR}/${REMOTE_BIN} ${remote_tmp}/${REMOTE_BIN}.bak-${ts} &&
             mv ${remote_tmp}/${REMOTE_BIN}.new ${REMOTE_DIR}/${REMOTE_BIN} &&
             mv ${remote_tmp}/holidays.json.new ${REMOTE_DIR}/holidays.json &&
             cd ${remote_tmp} && ls -t ${REMOTE_BIN}.bak-* 2>/dev/null | tail -n +4 | xargs -r rm -f"
  fi
  echo "    新二进制已就位（旧版备份 ${remote_tmp}/${REMOTE_BIN}.bak-${ts}，保留最近 3 份）"

  # 3. 更新服务：优雅停旧 → 启新（复用远程管理脚本；首次部署也要先同步脚本）
  remote_sync_manage_sh
  remote_manage stop || true

  bold "==> 启动远程服务 (:${REMOTE_PORT})"
  remote_manage start || { echo ">>> 启动失败，回滚到上一版本"; rollback_remote "${ts}"; exit 1; }

  # 4. 健康检查
  bold "==> 等待健康检查 (${HEALTH_PATH})"
  local started=0 http_code
  for i in $(seq 1 10); do
    sleep 2
    http_code="$(SSH_CMD "curl -s -o /dev/null -w '%{http_code}' http://localhost:${REMOTE_PORT}${HEALTH_PATH} 2>/dev/null" || true)"
    if [[ "${http_code}" == "200" ]]; then
      echo "    服务健康 (HTTP 200，第 ${i} 次检查)"
      started=1
      break
    fi
    echo "    第 ${i} 次检查未就绪，继续等待…"
  done

  if [ "${started}" -eq 1 ]; then
    bold "==> 部署完成: ${REMOTE_DIR} (:${REMOTE_PORT})"
  else
    echo ">>> 服务启动失败，最近日志："
    SSH_CMD "tail -20 ${REMOTE_DIR}/logs/server.log" || true
    echo ">>> 自动回滚到上一版本"
    rollback_remote "${ts}"
    exit 1
  fi
  # trap EXIT 会再执行一次 do_clean（5. 清理缓存）
}

# rollback_remote 健康检查失败时回滚到本次备份的旧二进制并重启。
rollback_remote() {
  local ts="$1"
  SSH_CMD "set -e; if [ -f ${REMOTE_DIR}/tmp/${REMOTE_BIN}.bak-${ts} ]; then
             mv ${REMOTE_DIR}/tmp/${REMOTE_BIN}.bak-${ts} ${REMOTE_DIR}/${REMOTE_BIN};
             ${REMOTE_DIR}/manage-remote.sh restart;
           fi" || echo ">>> 回滚失败，请手工检查 ${REMOTE_DIR}/tmp/"
}

# remote_sync_manage_sh 把远程管理脚本（start/stop/restart/status）上传到远程。
# 启动逻辑放远程脚本内 nohup 执行（ssh 直接跑 nohup 会等待子进程输出管道）。
remote_sync_manage_sh() {
  mkdir -p "${DIST_DIR}"
  cat > "${DIST_DIR}/manage-remote.sh" <<MANAGESCRIPT
#!/bin/bash
# cn-gold-price-hub 远程服务管理（由 dev.sh deploy 自动生成/上传）
set -u
DIR="${REMOTE_DIR}"
BIN="${REMOTE_BIN}"
PORT="${REMOTE_PORT}"
HEALTH_URL="http://localhost:\${PORT}/api/health"

remote_pid() { pgrep -x "\${BIN}" | head -1 || true; }

do_start() {
  if [ -n "\$(remote_pid)" ]; then
    echo ">>> 服务已在运行 (pid \$(remote_pid))"
    return 0
  fi
  cd "\${DIR}"
  # server.log 仅承接 nohup stdout/stderr，与 logs/app-*.log（按天滚动+归档）内容重复；
  # 每次启动截断防止无限增长（历史输出在 app-*.log 中均有留存）
  : > logs/server.log
  nohup ./"\${BIN}" -config config.yaml -addr ":\${PORT}" -data-dir data -log-dir logs >>logs/server.log 2>&1 < /dev/null &
  echo ">>> 已启动 (pid \$!)"
}

do_stop() {
  local pid
  pid="\$(remote_pid)"
  if [ -z "\${pid}" ]; then
    echo ">>> 服务未运行"
    return 0
  fi
  echo ">>> 停止服务 (pid \${pid}) ..."
  kill "\${pid}" 2>/dev/null || true
  for _ in \$(seq 1 10); do
    kill -0 "\${pid}" 2>/dev/null || { echo ">>> 已退出"; return 0; }
    sleep 1
  done
  kill -0 "\${pid}" 2>/dev/null && { echo ">>> 优雅关闭超时，kill -9"; kill -9 "\${pid}"; }
}

do_status() {
  local pid
  pid="\$(remote_pid)"
  if [ -z "\${pid}" ]; then
    echo ">>> 未运行"
    return 1
  fi
  local code
  code="\$(curl -s -o /dev/null -w '%{http_code}' \${HEALTH_URL} 2>/dev/null || true)"
  echo ">>> 运行中 (pid \${pid})，/api/health: HTTP \${code}"
}

case "\${1:-}" in
  start)   do_start ;;
  stop)    do_stop ;;
  restart) do_stop; sleep 1; do_start ;;
  status)  do_status ;;
  *) echo "用法: \$0 {start|stop|restart|status}"; exit 1 ;;
esac
MANAGESCRIPT
  SCP_CMD "${DIST_DIR}/manage-remote.sh" "${SSH_HOST}:${REMOTE_DIR}/manage-remote.sh"
  SSH_CMD "chmod +x ${REMOTE_DIR}/manage-remote.sh"
}

# remote_manage 在远程执行管理脚本命令，透传输出与退出码。
remote_manage() {
  SSH_CMD "${REMOTE_DIR}/manage-remote.sh $*"
}

# cmd_remote 处理远程服务管理命令（start/stop/restart/status）。
cmd_remote() {
  check_sshpass
  case "${1:-}" in
    start|stop|restart|status)
      remote_sync_manage_sh
      remote_manage "$1"
      ;;
    *)
      echo "用法: deploy/dev.sh remote {start|stop|restart|status}"
      exit 1
      ;;
  esac
}

# cmd_build_local 纯构建（不做清理），供 deploy 复用
cmd_build_local() {
  bold "==> 构建前端 + linux-amd64"
  (cd web && npm run build >/dev/null 2>&1) || { echo "前端构建失败"; exit 1; }
  rm -rf internal/webui/dist
  cp -r web/dist internal/webui/dist
  mkdir -p "${DIST_DIR}"
  local out="${DIST_DIR}/${BIN_NAME}-linux-amd64"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" \
    -o "${out}" ./cmd/server
}

case "${1:-}" in
  run)    shift; cmd_run "$@" ;;
  run-bg) shift; cmd_run_bg "$@" ;;
  stop)   cmd_stop ;;
  build)  shift; cmd_build "$@" ;;
  deploy) shift; cmd_deploy "$@" ;;
  remote) shift; cmd_remote "$@" ;;
  clean)  do_clean ;;
  ""|-h|--help|help) usage ;;
  *) echo "未知命令: $1"; echo; usage; exit 1 ;;
esac
