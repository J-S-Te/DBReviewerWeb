#!/usr/bin/env bash
# 内网 PR 专用。独立审核与审计共用一次性实例，各用例再建立自己的 schema。
set -euo pipefail

# 用途 按完整名称运行必查用例，检查每一项的通过回执，防止 Go 跳过或空跑。
# 参数 $1 为 Go 测试包，后续参数为必须通过的顶层测试名。
# 返回值 全部通过时返回零，任一测试失败、缺失或跳过则返回非零。
run_required_tests() {
  local package=$1
  shift
  local IFS='|'
  go test -race -count=1 -timeout 5m -json -run "^($*)$" "$package" |
    python3 -I -c '
import json, sys
missing = set(sys.argv[1:])
for line in sys.stdin:
    event = json.loads(line)
    if event["Action"] == "output":
        print(event["Output"], end="", flush=True)
    elif event["Action"] == "pass":
        missing.discard(event.get("Test"))
if missing:
    sys.exit("隔离库测试缺少通过回执 " + ", ".join(sorted(missing)))
' "$@"
}

# 用途 仅选择本机已有的官方 PostgreSQL 镜像，避免在 PR 中临时拉取或访问业务容器。
# 参数 无。
# 返回值 输出固定镜像摘要，找不到可信镜像时失败。
local_pg_image() {
  local registry image major
  for major in 16 17 15 14; do
    for registry in docker.io mirror.gcr.io public.ecr.aws/docker; do
      if image=$(docker image inspect --format '{{.Id}}' \
        "$registry/library/postgres:$major-alpine" 2>/dev/null) &&
        [[ "$image" =~ ^sha256:[a-f0-9]{64}$ ]]; then
        printf '%s\n' "$image"
        return 0
      fi
    done
  done
  return 1
}

# 用途 只为非特权用户查找同一目录下的本机数据库工具。
# 参数 无。
# 返回值 输出工具目录，不可用时返回非零并改用临时容器。
local_pg_bin() {
  (( EUID != 0 )) || return 1
  local binary
  for binary in "$(command -v initdb || true)" /usr/lib/postgresql/{16,17,15,14}/bin/initdb; do
    if [[ -x "$binary" && -x "${binary%/*}/pg_ctl" ]]; then
      printf '%s\n' "${binary%/*}"
      return 0
    fi
  done
  return 1
}

# 用途 初始化仅当前任务可访问的本机临时库，关闭网络监听。
# 参数 $1 为 postgres 工具目录，$2 为本次私有目录。
# 返回值 成功时设置测试 DSN，初始化或就绪检查失败则中止。
start_native_pg() {
  "$1/initdb" -D "$2/data" -U postgres -E UTF8 --no-locale \
    --auth-local=trust --auth-host=reject >/dev/null
  "$1/pg_ctl" -D "$2/data" -l "$2/server.log" -w -t 40 \
    -o "-c listen_addresses='' -k $2 -p 5432" start
  [[ -S "$2/.s.PGSQL.5432" ]]
  export GRADE_ACCESS_TEST_DSN="host=$2 port=5432 dbname=postgres user=postgres sslmode=disable"
}

# 用途 本机无工具时使用既有镜像、随机口令和独占回环端口，不复用宿主数据库配置。
# 参数 $1 为已确认的本地镜像摘要，container 由主流程负责销毁。
# 返回值 成功时设置测试 DSN，未就绪或绑定不唯一则失败。
start_container_pg() {
  local image=$1 address attempt
  POSTGRES_PASSWORD=$(openssl rand -hex 32)
  export POSTGRES_PASSWORD
  container=$(docker run -d --rm --pull never --cpus 1 --memory 512m \
    --tmpfs /var/lib/postgresql/data:rw,nosuid,size=256m -p 127.0.0.1::5432 \
    -e POSTGRES_PASSWORD -e POSTGRES_DB=review_test "$image")
  [[ "$container" =~ ^[0-9a-f]{64}$ ]]
  address=$(docker port "$container" 5432/tcp)
  [[ "$address" =~ ^127\.0\.0\.1:([1-9][0-9]{0,4})$ ]]
  export GRADE_ACCESS_TEST_DSN="postgres://postgres@$address/review_test?sslmode=disable&connect_timeout=5"
  export PGPASSWORD="$POSTGRES_PASSWORD"
  unset POSTGRES_PASSWORD
  for attempt in {1..45}; do
    if docker exec "$container" pg_isready -q -h 127.0.0.1 -U postgres -d review_test; then
      return 0
    fi
    sleep 1
  done
  echo '临时 PostgreSQL 未就绪' >&2
  return 1
}

# 用途 仅关闭本轮启动的实例，停止失败时保留现场并报告失败。
# 参数 无，使用本脚本在启动前记录的目录与启动后记录的容器标识。
# 返回值 清理正常时保留测试退出状态，清理异常时非零退出。
cleanup_report_db() {
  local status=$?
  if [[ "$container" =~ ^[0-9a-f]{64}$ ]]; then
    docker stop -t 8 "$container" >/dev/null || exit 1
  fi
  if [[ -n "$pg_bin" && -f "$work/data/postmaster.pid" ]]; then
    "$pg_bin/pg_ctl" -D "$work/data" -m fast -w -t 30 stop || exit 1
  fi
  rm -rf -- "$work" || exit 1
  return "$status"
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  umask 077
  unset GRADE_BUSINESS_DSN GRADE_BUSINESS_TEST_DSN GRADE_ACCESS_TEST_DSN
  unset PGHOST PGHOSTADDR PGPORT PGUSER PGPASSWORD PGSERVICE PGSERVICEFILE PGDATABASE PGOPTIONS
  go test -race -count=1 ./cmd/report-review-edge ./internal/aireview
  work=$(mktemp -d /tmp/grade-review.XXXXXXXX)
  container=''
  pg_bin=''
  trap cleanup_report_db EXIT
  if pg_bin=$(local_pg_bin); then
    start_native_pg "$pg_bin" "$work"
  elif image=$(local_pg_image); then
    start_container_pg "$image"
  else
    source "$(dirname -- "${BASH_SOURCE[0]}")/ci-tools.sh"
    prepare_test_pg "$work"
    pg_bin="$work/bin"
    start_native_pg "$pg_bin" "$work"
  fi
  run_required_tests ./cmd/manager TestIndependentReportReviewRoutes TestAIReviewOnIsolatedDB \
    TestStandaloneReportUpload TestReportAIReviewLifecycle TestAuditBusinessLookupScope
fi
