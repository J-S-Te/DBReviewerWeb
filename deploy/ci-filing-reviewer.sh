#!/usr/bin/env bash
# 单独编译内网审核主线，在回环地址验证真实契约。PR 不借用运行中的平台、服务或数据库。
set -euo pipefail
umask 077
work=$(mktemp -d)
pid=
# 用途 回收只属于此联测的审核程序及合成检查点。
# 参数 无。
# 返回值 验证或清理失败时返回非零。
cleanup_review_test() {
  local status=$?
  if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
    kill "$pid" || status=1
    wait "$pid" || status=1
  fi
  rm -rf -- "$work" || status=1
  return "$status"
}
trap cleanup_review_test EXIT
repo="${GITHUB_SERVER_URL%/}/admin/DBFilingReviewer.git"
git init -q "$work/engine"
git -C "$work/engine" fetch -q --depth=1 "$repo" refs/heads/main
git -C "$work/engine" checkout -q --detach FETCH_HEAD
export REVIEWER_TEST_REVISION
REVIEWER_TEST_REVISION=$(git -C "$work/engine" rev-parse HEAD)
[[ "$REVIEWER_TEST_REVISION" =~ ^[a-f0-9]{40}$ ]]
(
  cd "$work/engine"
  go run ./scripts/hostcontract > "$work/view_gen.go"
  go build -trimpath -buildvcs=false \
    -ldflags="-X dbfilingreviewer/internal/review.revision=$REVIEWER_TEST_REVISION" \
    -o "$work/service" ./cmd/reviewer
)
cmp "$work/view_gen.go" internal/filingcontract/view_gen.go
[[ ! -e internal/filingaudit/audit_matrix.yaml ]]
REVIEWER_TEST_PORT=$(python3 -I -c 'import socket
with socket.socket() as s:
    s.bind(("127.0.0.1", 0))
    print(s.getsockname()[1])')
REVIEWER_TEST_TOKEN=$(openssl rand -hex 32)
export REVIEWER_TEST_PORT REVIEWER_TEST_TOKEN
mkdir -m 0700 "$work/cache"
env -i PATH="$PATH" HOME="$work" REVIEW_SERVICE_TOKEN="$REVIEWER_TEST_TOKEN" \
  REVIEW_CACHE_DIR="$work/cache" REVIEW_ADDR="127.0.0.1:$REVIEWER_TEST_PORT" "$work/service" &
pid=$!
curl --noproxy '*' -fsS --retry 8 --retry-all-errors --retry-delay 1 --max-time 4 \
  "http://127.0.0.1:$REVIEWER_TEST_PORT/readyz" >/dev/null
kill -0 "$pid"
go test -count=1 -timeout 90s -run '^TestReviewerOfflinePair$' ./internal/precheck
