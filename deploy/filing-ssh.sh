#!/usr/bin/env bash
# runner 端只向受信平台服务器传送脚本。密钥仅经 SSH 标准输入传递。
set -euo pipefail
umask 077
cd "$(dirname "$0")"
action=$1
[[ "$action" == probe || "$action" == stage || "$action" == activate || "$action" == model-check ]]
: "${DEPLOY_HOST:?}" "${DEPLOY_USER:?}" "${DEPLOY_PORT:?}" "${DEPLOY_SSH_KEY:?}"
: "${DEPLOY_KNOWN_HOSTS:?}" "${DEPLOY_PATH:?}" "${REVIEW_SERVICE_TOKEN:?}"
[[ ${#REVIEW_SERVICE_TOKEN} -ge 32 && "$REVIEW_SERVICE_TOKEN" != *$'\n'* ]]
if [[ "$action" == stage ]]; then
  : "${DEEPSEEK_API_KEY:?}" "${DBFP_ENDPOINT:?}" "${DBFP_TOKEN:?}"
  [[ "$DBFP_ENDPOINT" == https://* && "$DBFP_TOKEN" != *$'\n'* && "$DBFP_TOKEN" != *$'\r'* ]]
fi
keys=$(mktemp -d)
trap 'rm -f "$keys/key" "$keys/known_hosts"; rmdir "$keys"' EXIT
printf '%s\n' "$DEPLOY_SSH_KEY" > "$keys/key"
printf '%s\n' "$DEPLOY_KNOWN_HOSTS" > "$keys/known_hosts"
unset DEPLOY_SSH_KEY DEPLOY_KNOWN_HOSTS
printf -v command 'bash -s -- %q %q %q %q %q %q' "$action" "$DEPLOY_PATH" "$PLATFORM_SHA" \
  "$REVIEW_SHA" "${EXPECTED:-none}" "${IMAGE_REF:-none}"
{
  printf 'probe=%q\n' "$(base64 <github-test.sh | tr -d '\n')"
  printf 'smoke=%q\n' "$(cat filing-smoke.py)"
  printf 'export REVIEW_SERVICE_TOKEN=%q\n' "$REVIEW_SERVICE_TOKEN"
  printf 'export REVIEW_AUDIT_CALL_CONTENT=%q\n' "${REVIEW_AUDIT_CALL_CONTENT:-false}"
  if [[ "$action" == stage ]]; then
    for key in DEEPSEEK_API_KEY DEEPSEEK_VISION_MODEL DEEPSEEK_BASE_URL DBFP_ENDPOINT DBFP_TOKEN; do
      printf 'export %s=%q\n' "$key" "${!key:-}"
    done
  fi
  cat filing-remote.sh
} | ssh -F /dev/null -T -i "$keys/key" -p "$DEPLOY_PORT" \
      -o BatchMode=yes -o IdentitiesOnly=yes -o IdentityAgent=none \
      -o StrictHostKeyChecking=yes -o UpdateHostKeys=no -o ConnectTimeout=10 \
      -o UserKnownHostsFile="$keys/known_hosts" -o GlobalKnownHostsFile=/dev/null \
      -- "$DEPLOY_USER@$DEPLOY_HOST" "$command"
