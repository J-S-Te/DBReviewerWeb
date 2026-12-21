#!/usr/bin/env bash
# PR 与发布共用构建工具，在各自私有检出目录按锁文件安装。
set -euo pipefail
node_version=24.18.0

# 用途 校验工作目录中将要实际解压的文件，不信任缓存来源或镜像站。
# 参数 $1 为归档文件路径，$2 为预期 SHA-256 摘要。
# 返回值 仅文件摘要正确时返回零。
verified_archive() {
  local sum
  sum=$(sha256sum < "$1") || return 1
  [[ "${sum%% *}" == "$2" ]]
}

# 用途 复用可信归档，缺失时仅接受摘要匹配的官方包。
# 参数 $1 为平台归档名，$2 为预期摘要，$3 为本次私有目录。
# 返回值 获取可信归档返回零，全部来源失败返回非零。
acquire_node() {
  local cached base temp target="$3/$1" cache="${XDG_CACHE_HOME:-$HOME/.cache}/grade-business/node"
  for cached in "${GRADE_RELEASE_NODE_CACHE:-/opt/grade-business/.ci-cache/node}/$1" "$cache/$1"; do
    if [[ -f "$cached" ]] && cp -- "$cached" "$target" && verified_archive "$target" "$2"; then
      echo '已校验并复用 Node.js 缓存'
      return 0
    fi
  done
  for base in https://nodejs.org/dist https://registry.npmmirror.com/-/binary/node; do
    if curl -4fsSL --retry 1 --retry-all-errors --connect-timeout 8 --max-time 180 \
      "$base/v$node_version/$1" -o "$target" && verified_archive "$target" "$2"; then
      # 只写运行器自己的缓存，不能改动部署目录。并发时以原子替换避免半包。
      if mkdir -p -- "$cache" && temp=$(mktemp "$cache/.download.XXXXXXXX"); then
        if ! cp -- "$target" "$temp" || ! mv -f -- "$temp" "$cache/$1"; then
          rm -f -- "$temp"
          echo '本次可构建，未能留存工具缓存' >&2
        fi
      fi
      return 0
    fi
  done
  echo 'Node.js 下载失败或 SHA-256 校验失败' >&2
  return 1
}

# 用途 优先使用已安装的 Node 24 和 Corepack，否则解压固定版本的已校验归档。
# 参数 $1 为 PR 或发布任务的私有目录。
# 返回值 准备完成返回零，不支持的平台或归档无效时失败。
prepare_node() {
  local arch sha256 archive
  export COREPACK_ENABLE_DOWNLOAD_PROMPT=0
  if command -v node >/dev/null && command -v corepack >/dev/null &&
    [[ "$(node --version)" == v24.* ]]; then
    return 0
  fi
  case "$(uname -m)" in
    x86_64)
      arch=x64
      sha256=783130984963db7ba9cbd01089eaf2c2efb055c7c1693c943174b967b3050cb8 ;;
    aarch64)
      arch=arm64
      sha256=6b4484c2190274175df9aa8f28e2d758a819cb1c1fe6ab481e2f95b463ab8508 ;;
    *)
      echo 'Runner 架构没有可用的 Node.js 构建包' >&2
      return 1 ;;
  esac
  archive="node-v$node_version-linux-$arch"
  acquire_node "$archive.tar.gz" "$sha256" "$1"
  tar -xzf "$1/$archive.tar.gz" -C "$1"
  export PATH="$1/$archive/bin:$PATH"
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  [[ $# == 2 && ( "$1" == check || "$1" == release ) && "$2" == /* && -d "$2" ]]
  prepare_node "$2"
  cd web
  export NODE_OPTIONS="${NODE_OPTIONS:+$NODE_OPTIONS }--dns-result-order=ipv4first"
  # 复用 pnpm 的内容寻址缓存与默认完整性校验，不跨提交共享 node_modules 或构建产物。
  corepack pnpm install --prefer-offline --frozen-lockfile
  if [[ "$1" == check ]]; then
    corepack pnpm test
    corepack pnpm typecheck
    corepack pnpm build
    corepack pnpm build:review
  else
    corepack pnpm build --outDir "$2/artifacts/web"
  fi
fi
