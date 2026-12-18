#!/usr/bin/env bash
set -euo pipefail
self=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d)
trap 'find "$scratch" -depth -type f -delete; find "$scratch" -depth -type d -empty -delete' EXIT
mkdir "$scratch/bin" "$scratch/release"
sed "s|^root=.*|root=$scratch/release|" "$self/report-review-test.sh" >"$scratch/script"
export RELEASE_TEST_DIR=$scratch
export PATH="$scratch/bin:$PATH"
export PLATFORM_EXTERNAL=true
export REPO=jszn666test-registry-vpc.cn-hangzhou.cr.aliyuncs.com/full_lifecycle_management/db-assessment-filing-and-supervision-system
export LEGACY=ghcr.io/j-s-te/db-assessment-filing-and-supervision-system-report-review

cat >"$scratch/bin/docker" <<'DOCKER'
#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  'inspect -f '*' db-assessment-filing-and-supervision-system-test-app-1')
    if [[ "$PLATFORM_EXTERNAL" == true ]]; then echo true; fi ;;
  'inspect -f '*' db-assessment-report-review-test-review-1')
    if [[ -f "$RELEASE_TEST_DIR/image" ]]; then cat "$RELEASE_TEST_DIR/image"; fi ;;
  'image inspect --format '*)
    [[ "$4" == *org.opencontainers.image.title* && "$5" == "$REPO@sha256:"* ]]
    echo "${IMAGE_TITLE:-report-review}" ;;
  'image inspect '*)
    [[ "$3" == "$REPO@sha256:"* || "$3" == "$LEGACY@sha256:"* ]]
    [[ "$3" != "${MISSING:-}" ]] ;;
  'pull '*)
    [[ "$2" == "$REPO@sha256:"* && "$2" == "$MISSING" ]]
    printf '%s\n' "$2" >"$RELEASE_TEST_DIR/pull"
    [[ "${PULL_FAIL:-false}" == false ]] ;;
  'exec -i '*' psql '*)
    while IFS= read -r query; do
        case "$query" in
          'SELECT count(*)'*) echo 0 ;;
          'SELECT pg_try_advisory_lock(271123889);') : >"$RELEASE_TEST_DIR/gate"; echo t ;;
          'SELECT 1;') [[ -f "$RELEASE_TEST_DIR/gate" ]]; echo 1 ;;
          *) exit 12 ;;
        esac
    done
    unlink "$RELEASE_TEST_DIR/gate" ;;
  'compose --project-name db-assessment-report-review-test '*)
    case "$*" in
      *' config --services') echo review ;;
      *' run --rm --no-deps --pull never review report-review-config') ;;
      *' up -d --no-deps --pull never review')
        [[ -f "$RELEASE_TEST_DIR/gate" ]]
        printf '%s\n' "$GRADE_REPORT_REVIEW_IMAGE" >"$RELEASE_TEST_DIR/image" ;;
      *) exit 13 ;;
    esac ;;
  *) exit 14 ;;
esac
DOCKER
cat >"$scratch/bin/curl" <<'CURL'
#!/usr/bin/env bash
set -euo pipefail
if [[ -n "${FAIL_DIGEST:-}" && "$(cat "$RELEASE_TEST_DIR/image")" == *"$FAIL_DIGEST" ]]; then exit 22; fi
case "${@: -1}" in
  'http://127.0.0.1:18444/readyz')
    if [[ "${FAKE_LEGACY_IMAGE:-false}" != true ]]; then
        printf 'X-Grade-Report-Review-External: true\r\n'
    fi ;;
  'http://127.0.0.1:18461/readyz') ;;
  'http://127.0.0.1:18461/review/') printf 303 ;;
  *) exit 15 ;;
esac
CURL
printf '#!/usr/bin/env bash\nexit 0\n' >"$scratch/bin/sleep"
chmod +x "$scratch/bin/"*
a=$(printf 'sha256:%064d' 1)
b=$(printf 'sha256:%064d' 2)
c=$(printf 'sha256:%064d' 3)
if PLATFORM_EXTERNAL=false SSH_ORIGINAL_COMMAND="report-review-test publish $a" bash "$scratch/script"; then exit 21; fi
if SSH_ORIGINAL_COMMAND='uname -a' bash "$scratch/script"; then exit 22; fi
if FAKE_LEGACY_IMAGE=true SSH_ORIGINAL_COMMAND="report-review-test publish $a" bash "$scratch/script"; then exit 24; fi
# 旧 GHCR 服务首次切换：错误摘要、其他服务及下载失败均须保留旧实例与记录。
printf '%s\n' "$LEGACY@$c" >"$scratch/image"
printf '%s %s\n' "$LEGACY@$c" "$LEGACY@$b" >"$scratch/release/state"
if SSH_ORIGINAL_COMMAND="report-review-test publish $a extra" bash "$scratch/script"; then exit 25; fi
if IMAGE_TITLE=platform SSH_ORIGINAL_COMMAND="report-review-test publish $a" bash "$scratch/script"; then exit 26; fi
if MISSING="$REPO@$a" PULL_FAIL=true SSH_ORIGINAL_COMMAND="report-review-test publish $a" bash "$scratch/script"; then exit 27; fi
[[ "$(cat "$scratch/image")" == "$LEGACY@$c" ]]
[[ "$(cat "$scratch/release/state")" == "$LEGACY@$c $LEGACY@$b" ]]
unlink "$scratch/pull"
MISSING="$REPO@$a" SSH_ORIGINAL_COMMAND="report-review-test publish $a" bash "$scratch/script"
[[ "$(cat "$scratch/pull")" == "$REPO@$a" ]]
[[ "$(cat "$scratch/release/state")" == "$REPO@$a $LEGACY@$c" ]]
if MISSING="$LEGACY@$c" SSH_ORIGINAL_COMMAND='report-review-test rollback' bash "$scratch/script"; then exit 28; fi
[[ "$(cat "$scratch/image")" == "$REPO@$a" ]]
SSH_ORIGINAL_COMMAND='report-review-test rollback' bash "$scratch/script"
[[ "$(cat "$scratch/image")" == "$LEGACY@$c" ]]
SSH_ORIGINAL_COMMAND="report-review-test publish $a" bash "$scratch/script"
SSH_ORIGINAL_COMMAND="report-review-test publish $b" bash "$scratch/script"
[[ "$(cat "$scratch/image")" == *"$b" ]]
SSH_ORIGINAL_COMMAND='report-review-test rollback' bash "$scratch/script"
[[ "$(cat "$scratch/image")" == *"$a" ]]
if FAIL_DIGEST="$c" SSH_ORIGINAL_COMMAND="report-review-test publish $c" bash "$scratch/script"; then exit 23; fi
[[ "$(cat "$scratch/image")" == *"$a" ]]
[[ "$(cut -d ' ' -f 1 "$scratch/release/state")" == *"$a" ]]
echo '审核专用发布、回退、拒绝越界和失败恢复测试通过。'
