#!/usr/bin/env bash
# 仅在主分支联测中使用一次性 GitHub 源码归档，不向作业提供私有仓库账号令牌。
set -euo pipefail
umask 077
: "${FILING_REVIEWER_ARCHIVE_URL:?需要临时审核服务归档}"
pattern='^https://codeload\.github\.com/J-S-Te/DBFilingReviewer/(legacy\.)?tar\.gz/([0-9a-f]{40})\?token=[a-zA-Z0-9._%~-]+$'
[[ "$FILING_REVIEWER_ARCHIVE_URL" =~ $pattern ]] || { echo '审核归档必须绑定指定仓库及提交。' >&2; exit 1; }
revision=${BASH_REMATCH[2]}
if [[ "${1:-}" == resolve ]]; then
  echo "$revision"
  exit 0
fi
[[ "${1:-}" == extract && "$revision" == "${REVIEWER_SHA:-}" && ! -e ci-reviewer ]] || exit 1
: "${RUNNER_TEMP:?}"
archive=$(mktemp "$RUNNER_TEMP/filing.XXXXXXXX")
trap 'unlink "$archive"' EXIT
printf 'url = "%s"\n' "$FILING_REVIEWER_ARCHIVE_URL" | curl -q --config - --proto '=https' -fsS --max-time 90 -o "$archive"
unset FILING_REVIEWER_ARCHIVE_URL
# get-tar-commit-id 只读归档头，完整解包前先验证 gzip，再独立验证归档中的提交号。
gzip -t "$archive"
actual=$(set +o pipefail; gzip -dc "$archive" | git get-tar-commit-id)
[[ "$actual" == "$revision" ]] || { echo '审核归档与本次锁定版本不符。' >&2; exit 1; }
mkdir -m 700 ci-reviewer
tar -xzf "$archive" --strip-components=1 --no-same-owner -C ci-reviewer
printf '%s\n' "$actual" > "$RUNNER_TEMP/filing-archive.commit"
