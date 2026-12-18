#!/usr/bin/env bash
# 只在本次管理员手动测试运行。复用现有离线 PostgreSQL 容器与路由验收，不调用发布入口。
set -euo pipefail
umask 077
root=/opt/grade-business
artifacts=$1
source deploy/lan-assistant.sh

# 用途 报告不含配置值的故障。
# 参数 $1 为固定错误说明。
# 返回值 无，终止本次测试。
fail() {
  printf '%s\n' "$1" >&2
  exit 1
}

# 用途 限定隔离容器仅复用已有本机演练镜像。
# 参数 $1 为 PostgreSQL 主版本号。
# 返回值 打印不可变镜像编号，未命中则失败。
external_rehearsal_image() {
  local registry image
  for registry in docker.io mirror.gcr.io public.ecr.aws/docker; do
    if image=$(docker image inspect --format '{{.Id}}' "$registry/library/postgres:$1-alpine" 2>/dev/null); then
      printf '%s\n' "$image"
      return 0
    fi
  done
  return 1
}

[[ $EUID == 0 && -x "$artifacts/assistant-test" ]]
[[ $(date +%s) -lt 1797566400 ]] || fail '本次测试窗口已结束'
check_assistant_listener
[[ $(readlink -f "$assistant_home/current") == "$assistant_home/releases/ea7e8b82a8fa4950649c307a7821b4dab11422fc" ]]
[[ -f "$assistant_env" && ! -L "$assistant_env" && $(stat -c '%u:%a' "$assistant_env") == 0:600 ]]
[[ $(wc -l < "$assistant_env") == 2 ]]
grep -Fxq 'FILING_ASSISTANT_URL=http://127.0.0.1:8082' "$assistant_env"
grep -Eq '^FILING_ASSISTANT_TOKEN=[a-f0-9]{64}$' "$assistant_env"
transaction=$(mktemp -d /tmp/qingsui.XXXXXXXX)
trap 'rm -rf -- "$transaction"' EXIT
ln -s "$assistant_env" "$transaction/next-assistant.env"
export GRADE_QINGSUI_ONCE=20261218-retest
pid=$(systemctl show db-filing-assistant.service -p MainPID --value)
test_assistant_routes
check_assistant_listener
[[ $(systemctl show db-filing-assistant.service -p MainPID --value) == "$pid" ]]
echo 'QINGSUI 助手版本 ea7e8b82a8fa4950649c307a7821b4dab11422fc，测试期间进程未变'
echo '本次隔离库已回收，未执行部署'
