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
cat > "$root/bin/docker" <<'SH'
#!/bin/sh
case "$*" in
  "image inspect "*image.title*) echo "$IMAGE_TITLE" ;;
  "image inspect "*image.revision*) echo "$IMAGE_REVISION" ;;
  "container inspect "*) exit 1 ;;
  "inspect "*) echo "$CANDIDATE_IMAGE" ;;
  "pull "*|"run "*) exit 0 ;;
  *) exit 2 ;;
esac
SH
chmod +x "$root"/bin/{flock,curl,python3,docker}
web=$(printf '1%.0s' {1..40})
old=$(printf '2%.0s' {1..40})
new=$(printf '3%.0s' {1..40})
export CANDIDATE_IMAGE="registry/namespace/platform@sha256:$(printf 'a%.0s' {1..64})"
platform_image="registry/namespace/platform@sha256:$(printf 'b%.0s' {1..64})"
export smoke=dummy
export probe=$(printf 'echo "%s %s %s"\n' "$web" "$web" "$platform_image" | base64)
sed "s|/opt/db-assessment-filing-and-supervision-system|$root|g" \
  "$dir/filing-remote.sh" > "$root/remote"
route="$root/filing-route/current"
args=(activate "$root" "$web" "$new" "$old 18446" "$CANDIDATE_IMAGE")
printf '%s 18446\n' "$old" > "$route"
for invalid in "$platform_image" "${CANDIDATE_IMAGE/platform/another}"; do
  if CANDIDATE_IMAGE="$invalid" bash "$root/remote" activate "$root" "$web" "$new" \
      "$old 18446" "$invalid"; then
    echo "错误接受平台镜像或其他仓库的镜像" >&2
    exit 1
  fi
  [[ $(cat "$route") == "$old 18446" ]] || exit 1
done
export IMAGE_TITLE=DBFilingReviewer IMAGE_REVISION="$new"
if IMAGE_TITLE=other bash "$root/remote" stage "${args[@]:1}"; then
  echo "未拒绝错误服务镜像" >&2
  exit 1
fi
if IMAGE_REVISION="$old" bash "$root/remote" stage "${args[@]:1}"; then
  echo "未拒绝旧提交镜像" >&2
  exit 1
fi
bash "$root/remote" stage "${args[@]:1}"
[[ $(cat "$route") == "$old 18446" ]] || exit 1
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
