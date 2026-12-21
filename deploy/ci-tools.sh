#!/usr/bin/env bash
# 仅供内网检查使用。工具在当前任务私有目录中解压，不安装到系统。

# 用途 只接受通过固定摘要校验的工具归档，下载或校验失败时更换来源。
# 参数 $1 为临时文件，$2 为 SHA-256，其余参数为按优先级排列的下载地址。
# 返回值 成功时返回零，所有来源失败则阻断检查。
download_checked() {
  local target=$1 expected=$2 url sum attempt=0
  shift 2
  for url in "$@"; do
    attempt=$((attempt + 1))
    printf '获取测试工具 %s，来源 %d\n' "${target##*/}" "$attempt" >&2
    if curl -4fsS --proto '=https' --connect-timeout 8 --max-time 150 \
      --speed-limit 131072 --speed-time 25 "$url" -o "$target" &&
      sum=$(sha256sum < "$target") && [[ "${sum%% *}" == "$expected" ]]; then
      printf '已校验 %s\n' "${target##*/}" >&2
      return 0
    fi
  done
  echo '临时测试工具下载失败或 SHA-256 与固定值不符' >&2
  return 1
}

# 用途 为 Go 竞态检测选择可用的本机编译器，精简运行器使用固定版本的 Zig CC。
# 参数 $1 为本次任务的私有目录。
# 返回值 成功时导出当前任务的编译环境，无法准备编译器则失败。
prepare_test_cc() {
  local compiler sha path
  export CGO_ENABLED=1
  for compiler in gcc cc clang; do
    if command -v "$compiler" >/dev/null; then
      export CC="$compiler"
      return 0
    fi
  done
  # 两个下载源共用 PyPI ziglang 0.14.1 的固定包路径与 SHA-256。
  case "$(uname -m)" in
    x86_64)
      path=9d/ef/494f128ea7ec3345850bbd75d2cb7b987006fb5601c37543e8fa83e5e3d4
      path+="/ziglang-0.14.1-py3-none-manylinux_2_12_x86_64.manylinux2010_x86_64.musllinux_1_1_x86_64.whl"
      sha=6eb9d4d759b292c83810dbee2e9e8e3fbfbf01d864e6e9811bae711fd74e1c2f ;;
    aarch64)
      path=94/84/2ca431d4f7984a260b5115a5ab130c1459d0b0ed08c5ae7d4093e52cb4a3
      path+="/ziglang-0.14.1-py3-none-manylinux_2_17_aarch64.manylinux2014_aarch64.musllinux_1_1_aarch64.whl"
      sha=7994b27f3cbfcedea43f9b7552e38b45857bdf0e9a45065474092dd74e7048cf ;;
    *) echo '没有适用于该架构的临时 C 编译器' >&2; return 1 ;;
  esac
  echo '校验临时 C 编译器以执行 Go 竞态检测'
  download_checked "$1/cc.whl" "$sha" \
    "https://mirrors.aliyun.com/pypi/packages/$path" \
    "https://files.pythonhosted.org/packages/$path" || return 1
  python3 -I -m zipfile -e "$1/cc.whl" "$1" || return 1
  chmod 700 "$1/ziglang/zig" || return 1
  export ZIG_GLOBAL_CACHE_DIR="$1/zig-cache" ZIG_LOCAL_CACHE_DIR="$1/zig-local"
  export CC="$1/ziglang/zig cc"
  "$1/ziglang/zig" version
}

# 用途 在没有原生工具和缓存镜像的非特权运行器上准备隔离测试用 PostgreSQL。
# 参数 $1 为后续初始化私有数据库的临时目录。
# 返回值 成功时在该目录生成 bin、lib 和 share，校验或解压失败则中止。
prepare_test_pg() {
  local arch sha package path
  if (( EUID == 0 )); then
    echo '不能以 root 启动原生临时数据库，需要非特权运行器或已缓存的隔离镜像' >&2
    return 1
  fi
  case "$(uname -m)" in
    x86_64)
      arch=amd64
      sha=585c1697098e5fbc8716b26901cdb3a829e6f3be5b5efa13dfe87b7e5cc55f5b ;;
    aarch64)
      arch=arm64v8
      sha=7cdd4ec403fda0ddfceca8862efad3b319b2e45bf7bee63235c632b8d45e3536 ;;
    *) echo '没有适用于该架构的临时 PostgreSQL' >&2; return 1 ;;
  esac
  package="embedded-postgres-binaries-linux-$arch"
  path="io/zonky/test/postgres/$package/16.16.0/$package-16.16.0.jar"
  echo '校验临时 PostgreSQL 16 工具包'
  download_checked "$1/pg.jar" "$sha" \
    "https://repo.maven.apache.org/maven2/$path" \
    "https://maven.aliyun.com/repository/central/$path" || return 1
  python3 -I -c '
import shutil, sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as archive:
    name, = [key for key in archive.namelist() if key.endswith(".txz")]
    with archive.open(name) as contents:
        shutil.copyfileobj(contents, sys.stdout.buffer)
' "$1/pg.jar" | tar -xJf - -C "$1"
}
