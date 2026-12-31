#!/usr/bin/env bash
# 由 test-go 步骤在当前 shell 加载。只用一次性凭据和回环地址，不加载模型配置。
set -euo pipefail
: "${RUNNER_TEMP:?}" "${REVIEWER_SHA:?}"
[[ "$REVIEWER_SHA" =~ ^[0-9a-f]{40}$ ]]
if [[ -d ci-reviewer/.git ]]; then
  [[ "$(git -C ci-reviewer rev-parse HEAD)" == "$REVIEWER_SHA" ]]
else
  [[ "$(cat "$RUNNER_TEMP/filing-archive.commit")" == "$REVIEWER_SHA" ]]
fi
review_dir=$(mktemp -d "$RUNNER_TEMP/reviewer.XXXXXXXX")
(
  cd ci-reviewer
  GOWORK=off go run ./scripts/hostcontract > "$review_dir/view_gen.go"
  GOWORK=off go build -trimpath -buildvcs=false \
    -ldflags="-X dbfilingreviewer/internal/review.revision=$REVIEWER_SHA" \
    -o "$review_dir/service" ./cmd/reviewer
)
cmp "$review_dir/view_gen.go" internal/filingcontract/view_gen.go || {
  echo "::error::平台回执契约与审核仓库不一致，请按 README 重新生成后提交。" >&2
  exit 1
}
if [[ -e internal/filingaudit ]]; then
  echo "::error::备案审核引擎仅应由独立服务维护。" >&2
  exit 1
fi
REVIEW_SERVICE_TOKEN=$(openssl rand -hex 32)
echo "::add-mask::$REVIEW_SERVICE_TOKEN"
export REVIEW_SERVICE_TOKEN REVIEW_SERVICE_URL=http://127.0.0.1:18446
export REVIEWER_TEST_PORT=18446 REVIEWER_TEST_TOKEN="$REVIEW_SERVICE_TOKEN"
export REVIEWER_TEST_REVISION="$REVIEWER_SHA"
mkdir -m 0700 "$review_dir/cache"
env -i PATH="$PATH" HOME="$review_dir" REVIEW_ADDR=127.0.0.1:18446 \
  REVIEW_CACHE_DIR="$review_dir/cache" REVIEW_SERVICE_TOKEN="$REVIEW_SERVICE_TOKEN" DBFP_ENABLED=false \
  "$review_dir/service" &
review_pid=$!
trap 'if kill -0 "$review_pid" 2>/dev/null; then kill "$review_pid"; wait "$review_pid"; fi' EXIT
curl --noproxy '*' --retry-all-errors --retry 5 --retry-delay 1 -fsS --max-time 3 \
  "$REVIEW_SERVICE_URL/readyz" >/dev/null
kill -0 "$review_pid"
python3 deploy/filing-smoke.py 18446 "$REVIEWER_SHA"
