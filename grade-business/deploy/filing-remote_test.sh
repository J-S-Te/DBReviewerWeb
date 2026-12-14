#!/usr/bin/env bash
# 临时目录搭配容器命令替身，只验证切换条件、失败保持原路由及并发保护。
set -euo pipefail
dir=$(cd "$(dirname "$0")" && pwd)
root=$(mktemp -d)
trap 'rm -rf -- "$root"' EXIT
mkdir "$root/bin" "$root/filing-route"
export PATH="$root/bin:$PATH"
for cmd in flock curl; do printf '#!/bin/sh\nexit 0\n' > "$root/bin/$cmd"; done
if [[ $(uname) == Darwin ]]; then ln -s "$(command -v gmv)" "$root/bin/mv"; fi
printf '#!/bin/sh\nexit "${FAIL_SMOKE:-0}"\n' > "$root/bin/python3"
printf '#!/bin/sh\necho "$CANDIDATE_IMAGE"\n' > "$root/bin/docker"
chmod +x "$root"/bin/{flock,curl,python3,docker}
web=$(printf '1%.0s' {1..40})
old=$(printf '2%.0s' {1..40})
new=$(printf '3%.0s' {1..40})
export CANDIDATE_IMAGE="registry/namespace/reviewer@sha256:$(printf 'a%.0s' {1..64})"
export smoke=dummy
export probe=$(printf 'echo "%s %s %s"\n' "$web" "$web" "$CANDIDATE_IMAGE" | base64)
sed "s|/opt/db-assessment-filing-and-supervision-system|$root|g" \
  "$dir/filing-remote.sh" > "$root/remote"
route="$root/filing-route/current"
args=(activate "$root" "$web" "$new" "$old 18446" "$CANDIDATE_IMAGE")
printf '%s 18446\n' "$old" > "$route"
if FAIL_SMOKE=1 bash "$root/remote" "${args[@]}"; then exit 1; fi
[[ $(cat "$route") == "$old 18446" ]]
if bash "$root/remote" activate "$root" "$old" "$new" "$old 18446" "$CANDIDATE_IMAGE"; then exit 1; fi
[[ $(cat "$route") == "$old 18446" ]]
bash "$root/remote" "${args[@]}"
[[ $(cat "$route") == "$new 18447" ]]
if bash "$root/remote" "${args[@]}"; then exit 1; fi
if bash "$root/remote" activate "$root" "$web" "$old" none "$CANDIDATE_IMAGE"; then exit 1; fi
[[ $(cat "$route") == "$new 18447" ]]
echo '审核路由、部署先后、失败保持及过期重放验证通过'
