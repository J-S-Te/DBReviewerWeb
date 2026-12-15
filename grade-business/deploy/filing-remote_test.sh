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
  "image inspect "*image.title*) echo "$IMAGE_TITLE"; exit 0 ;;
  "image inspect "*image.revision*) echo "$IMAGE_REVISION"; exit 0 ;;
  "container inspect "*) exit 1 ;;
  "inspect "*) echo "$CANDIDATE_IMAGE"; exit 0 ;;
  "pull "*) exit 0 ;;
  "create "*)
    while [ "$#" -gt 0 ] && [ "$1" != "-p" ]; do shift; done
    [ "$#" -ge 2 ] || exit 2
    [ ! -f "$STATE/pending" ] || exit 3
    : > "$STATE/pending"
    printf '%s' "${DEEPSEEK_VISION_MODEL:-}" > "$STATE/vision"
    binding=${2%:18446}
    echo "${binding#*:}" >> "$STATE/attempts"
    echo "$binding" > "$STATE/binding"
    echo candidate
    exit 0 ;;
  "start candidate") ;;
  "rm candidate") rm "$STATE/pending"; exit $? ;;
  "port "*)
    echo "${OVERRIDE_BINDING:-$(cat "$STATE/binding")}"
    exit 0 ;;
  *) exit 2 ;;
esac
binding=$(cat "$STATE/binding")
if [ -n "$START_ERROR" ]; then echo "$START_ERROR" >&2; exit 1; fi
case " $BUSY " in
  *" ${binding#*:} "*) echo "failed to bind host port $binding/tcp: address already in use" >&2; exit 125 ;;
esac
rm "$STATE/pending"
SH
export STATE="$root"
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
export IMAGE_TITLE=DBFilingReviewer IMAGE_REVISION="$new"
first=("$root" "$web" "$new" none "$CANDIDATE_IMAGE")
if START_ERROR="权限错误" bash "$root/remote" stage "${first[@]}"; then exit 1; fi
[[ $(cat "$root/attempts") == "18446" && ! -e "$route" ]] || exit 1
: > "$root/attempts"
if BUSY="18446 19446" bash "$root/remote" stage "${first[@]}"; then exit 1; fi
[[ $(cat "$root/attempts") == $'18446\n19446' && ! -e "$route" ]] || exit 1
: > "$root/attempts"
DEEPSEEK_BASE_URL='' DEEPSEEK_VISION_MODEL=legacy-vision BUSY=18446 \
  bash "$root/remote" stage "${first[@]}"
if [[ -s "$root/vision" ]]; then echo "平台覆盖了独立审核默认视觉配置" >&2; exit 1; fi
[[ $(cat "$root/attempts") == $'18446\n19446' && ! -e "$route" ]] || exit 1
for bad in 0.0.0.0:19446 127.0.0.1:19447 127.0.0.1:19448 $'127.0.0.1:19446\n0.0.0.0:19446'; do
  if OVERRIDE_BINDING="$bad" bash "$root/remote" activate "${first[@]}"; then exit 1; fi
  [[ ! -e "$route" ]] || exit 1
done
bash "$root/remote" activate "${first[@]}"
[[ $(cat "$route") == "$new 19446" ]] || exit 1
[[ $(bash "$root/remote" probe "${first[@]}") == "$new 19446" ]] || exit 1
: > "$root/attempts"
next=("$root" "$web" "$old" "$new 19446" "$CANDIDATE_IMAGE")
DEEPSEEK_BASE_URL='' DEEPSEEK_VISION_MODEL=off IMAGE_REVISION="$old" BUSY=18447 \
  bash "$root/remote" stage "${next[@]}"
[[ $(cat "$root/vision") == off ]] || exit 1
[[ $(cat "$root/attempts") == $'18447\n19447' && $(cat "$route") == "$new 19446" ]] || exit 1
bash "$root/remote" activate "${next[@]}"
[[ $(cat "$route") == "$old 19447" ]] || exit 1
printf '%s 19448\n' "$old" > "$route"
if bash "$root/remote" probe "${first[@]}"; then exit 1; fi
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
if IMAGE_TITLE=other bash "$root/remote" stage "${args[@]:1}"; then
  echo "未拒绝错误服务镜像" >&2
  exit 1
fi
if IMAGE_REVISION="$old" bash "$root/remote" stage "${args[@]:1}"; then
  echo "未拒绝旧提交镜像" >&2
  exit 1
fi
DEEPSEEK_BASE_URL=https://gateway.invalid DEEPSEEK_VISION_MODEL=custom-vision \
  bash "$root/remote" stage "${args[@]:1}"
[[ $(cat "$root/vision") == custom-vision ]] || exit 1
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
