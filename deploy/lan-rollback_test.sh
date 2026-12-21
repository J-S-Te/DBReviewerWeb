#!/usr/bin/env bash
# 仅执行内网发布的退出处理，不加载部署入口、凭据或主机服务。
set -euo pipefail
umask 077
source_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
scratch=$(mktemp -d)
scratch=$(cd -- "$scratch" && pwd)
trap 'rm -rf -- "$scratch"' EXIT

# 沙箱中不提供真实 systemctl，连误写为 command systemctl 也不能操作宿主。
mkdir "$scratch/bin"
for tool in cp mv rm; do
  executable=$(type -P "$tool")
  if [[ "$OSTYPE" == darwin* && "$tool" == mv ]]; then
    # 发布脚本用 mv -T 原子替换旧文件，本地需选用已安装的 GNU mv。
    executable=$(type -P gmv)
  fi
  ln -s "$executable" "$scratch/bin/$tool"
done

# 用途 在独立子进程模拟服务管理，记录调用次序并按场景注入失败。
# 参数 $1 为服务动作，$2 为可选的测试服务名。
# 返回值 指定失败点或未预期的调用返回非零，其余返回零。
systemctl() {
  printf '%s\n' "$*" >> "$dir/calls"
  case "$*" in
    "stop $service"|"start $service"|daemon-reload) [[ "$1" != "$failed_action" ]] ;;
    *) return 1 ;;
  esac
}

# 用途 明确中止失败的断言，兼容忽略函数中间条件失败的旧版 Bash。
# 参数 $1 为当前场景中未满足的回退条件。
# 返回值 无，打印场景和原因后以非零状态退出。
fail_check() {
  printf '%s 未通过，%s\n' "$scenario" "$1" >&2
  exit 1
}

# 用途 核对服务动作和平台文件，避免误启动未运行的旧版或删除未接管的配置。
# 参数 无，读取当前场景的服务状态、故障点和文件路径。
# 返回值 动作次序、恢复内容或文件保留范围不符时中止测试。
check_service_state() {
  if (( expected == 0 || switched == 0 )); then
    [[ ! -s "$dir/calls" && "$(<"$binary")" == new && "$(<"$override")" == new ]] ||
      fail_check '不应触碰运行中的服务或配置'
    [[ "$(<"$assistant_env")" == new ]] ||
      fail_check '助手文件不应变化'
  else
    local actions=$'stop mock-release.service\ndaemon-reload'
    if (( previously_active )) && [[ -z "$failed_action" || "$failed_action" == start ]]; then
      actions+=$'\nstart mock-release.service'
    fi
    [[ "$(<"$dir/calls")" == "$actions" ]] ||
      fail_check '服务调用次序异常'
    if [[ "$scenario" == first ]]; then
      [[ ! -e "$binary" && ! -e "$override" && ! -e "$assistant_env" ]] ||
        fail_check '首次发布失败留下了新版本文件'
    else
      [[ "$(<"$binary")" == old-binary && "$(<"$override")" == old-override ]] ||
        fail_check '未恢复原始二进制和覆盖配置'
      if (( assistant_enabled )); then
        [[ "$(<"$assistant_env")" == old-assistant ]] ||
          fail_check '助手配置未恢复'
      else
        [[ "$(<"$assistant_env")" == new ]] ||
          fail_check '未接管的助手配置被改写'
      fi
    fi
  fi
}

# 用途 核验发布成功、回退成功及恢复失败时对应的清理或保留范围。
# 参数 无，读取当前场景的退出码、故障点和发布目录。
# 返回值 备份、前端发布目录或失败提示不符时中止测试。
check_artifacts() {
  if [[ -n "$failed_action" ]]; then
    grep -Fq -- "$transaction" "$dir/errors" ||
      fail_check '回退失败后未提示备份位置'
    [[ "$(<"$transaction/previous-binary")" == old-binary ]] ||
      fail_check '二进制备份丢失'
    [[ "$(<"$transaction/previous-override")" == old-override ]] ||
      fail_check '覆盖配置备份丢失'
    [[ "$(<"$transaction/previous-assistant.env")" == old-assistant ]] ||
      fail_check '助手备份丢失'
    [[ "$(<"$web/index.html")" == new ]] ||
      fail_check '未保留失败现场'
  else
    [[ ! -e "$transaction" && ! -s "$dir/errors" ]] ||
      fail_check '残留事务目录或输出意外错误'
    if (( expected == 0 )); then
      [[ "$(<"$web/index.html")" == new ]] ||
        fail_check '成功发布时前端被删除'
    else
      [[ ! -e "$web" ]] ||
        fail_check '失败发布时未清理新前端'
    fi
  fi
}

# 用途 使用真实文件与退出状态演练发布退出处理，验证旧版本和失败现场的去留。
# 参数 $1 为场景名，$2 为原发布进程的退出码，$3 为可选的服务故障点。
# 返回值 场景的文件、服务动作或退出状态不符时中止测试。
check_release_exit() {
  local scenario=$1 expected=$2 failed_action=${3:-} status=0
  local dir="$scratch/$scenario" service=mock-release.service
  local transaction="$dir/transaction" web="$dir/new-web"
  local binary="$dir/binary" override="$dir/override" assistant_env="$dir/assistant.env"
  local previously_active=1 switched=1 assistant_enabled=1
  printf '内网发布退出验证 %s\n' "$scenario"
  mkdir -p "$transaction" "$web"
  printf 'new' > "$binary"
  printf 'new' > "$override"
  printf 'new' > "$assistant_env"
  printf 'new' > "$web/index.html"
  : > "$dir/calls"
  if [[ "$scenario" == first ]]; then
    previously_active=0
  else
    printf 'old-binary' > "$transaction/previous-binary"
    printf 'old-override' > "$transaction/previous-override"
    printf 'old-assistant' > "$transaction/previous-assistant.env"
  fi
  case "$scenario" in
    before-switch) switched=0 ;;
    assistant-off) assistant_enabled=0 ;;
    inactive) previously_active=0 ;;
  esac

  (
    trap - EXIT
    PATH="$scratch/bin"
    cd "$dir" || exit 98
    source "$source_dir/lan-rollback.sh" || exit 99
    exit "$expected"
  ) 2>"$dir/errors" || status=$?
  if [[ "$status" != "$expected" ]]; then
    cat "$dir/errors" >&2
    printf '退出码异常，预期 %s，实际 %s\n' "$expected" "$status" >&2
    return 1
  fi

  check_service_state
  check_artifacts
}

check_release_exit success 0
check_release_exit before-switch 13
check_release_exit first 14
check_release_exit active 15
check_release_exit inactive 16
check_release_exit assistant-off 17
check_release_exit stop-failed 18 stop
check_release_exit reload-failed 19 daemon-reload
check_release_exit restart-failed 20 start
echo '内网发布回退与备份保护验证通过'
