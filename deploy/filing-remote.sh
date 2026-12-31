#!/usr/bin/env bash
# 从受信平台工作树通过 SSH 标准输入运行。发布记录所在目录仅宿主可写。
set -euo pipefail
umask 077
action=$1
root=$2
web=$3
review=$4
expected=$5
image=$6
route="$root/filing-route"
[[ "$root" == /opt/db-assessment-filing-and-supervision-system &&
   "$web" =~ ^[a-f0-9]{40}$ && "$review" =~ ^[a-f0-9]{40}$ &&
   -d "$root" && -O "$root" && ! -L "$root/.deploy.lock" ]]
# 审核独占备用槽，准备镜像期间不占用平台发布锁。
[[ ! -L "$root/.filing-reviewer.lock" ]]
exec 8>>"$root/.filing-reviewer.lock"
flock -w 60 8
exec 9>>"$root/.deploy.lock"
flock -w 60 9
[[ -d "$route" && ! -L "$route" && -O "$route" && ! -L "$route/current" ]]
snapshot=$(printf '%s' "$probe" | base64 -d | bash -s -- probe-current "$root")
read -r recorded running reference extra <<< "$snapshot"
[[ "$recorded" == "$web" && "$running" == "$web" && -z "$extra" &&
   "$reference" =~ @sha256:[a-f0-9]{64}$ ]] || { echo "平台版本未就绪" >&2; exit 1; }
curl --noproxy '*' -fsS --max-time 5 http://127.0.0.1:18444/readyz >/dev/null

export REVIEW_CACHE_DIR=/var/lib/reviewer/cache
export REVIEW_AUDIT_CALL_CONTENT=${REVIEW_AUDIT_CALL_CONTENT:-false}
[[ "$REVIEW_AUDIT_CALL_CONTENT" == true || "$REVIEW_AUDIT_CALL_CONTENT" == false ]] ||
  { echo "审核明细开关无效" >&2; exit 1; }
# 独立审核提交可能已由旧版发布脚本部署。只比较非敏感、不可热更新的容器配置。
config="cache-v1-$REVIEW_AUDIT_CALL_CONTENT"
config_label='{{index .Config.Labels "filing.test.config"}}'
current=none
# 容器槽位与宿主端口分离。每个槽位只可用自己的主端口和备用端口。
slot=18446
if [[ -e "$route/current" ]]; then
  current=$(cat "$route/current")
  [[ "$current" =~ ^[a-f0-9]{40}\ (1[89]44[67])$ ]] || exit 1
  if [[ "${current##* }" == 1[89]446 ]]; then slot=18447; fi
fi
refresh=false
if [[ "${current% *}" == "$review" ]]; then
  active=18446
  if [[ "$slot" == 18446 ]]; then active=18447; fi
  configured=$(docker inspect -f "$config_label" "db-filing-reviewer-test-$active")
  if [[ "$configured" != "$config" ]]; then refresh=true; fi
fi
if [[ "$action" == probe ]]; then
  if [[ "${current% *}" == "$review" ]]; then
    python3 -c "$smoke" "${current##* }" "$review" --model
    if [[ "$refresh" == true ]]; then current="refresh:$current"; fi
  fi
  echo "$current"
  exit 0
fi

# 仅在操作者点名的版本已接流量时执行付费合成验收，不改变发布路由。
if [[ "$action" == model-check ]]; then
  [[ "${current% *}" == "$review" && "$refresh" == false ]] || exit 1
  name="db-filing-reviewer-test-$active"
  binding=$(docker port "$name" 18446/tcp)
  [[ "$binding" == "127.0.0.1:${current##* }" ]] || exit 1
  python3 -c "$smoke" "${current##* }" "$review" --model
  docker exec "$name" /usr/local/bin/reviewer filing-model-smoke
  exit 0
fi

[[ "$current" == "$expected" && ( "${current% *}" != "$review" || "$refresh" == true ) ]] ||
  { echo "审核版本已变化，拒绝覆盖" >&2; exit 1; }
# 平台探针已验证运行仓库，切换只接受同一仓库的另一份固定摘要。
[[ "$image" =~ ^[a-z0-9.-]+/[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+@sha256:[a-f0-9]{64}$ &&
   "${image%@*}" == "${reference%@*}" && "$image" != "$reference" ]] ||
  { echo "审核镜像必须与平台同仓且摘要不同" >&2; exit 1; }
name="db-filing-reviewer-test-$slot"
fallback=$((slot + 1000))
# 用途 诊断未能启动的备用容器，只记录状态和配置错误类别，禁止输出原始日志。
# 参数 无，使用已经核实归属的备用容器名。
# 返回值 无，诊断不可用时不改变发布结果。
report_startup_failure() {
  local state
  state=$(docker inspect -f '{{.State.Status}}' "$name") || return 0
  case "$state" in
    exited|restarting|dead)
      echo "审核备用容器状态 $state" >&2
      if docker logs --tail 8 "$name" 2>&1 | grep -F DEEPSEEK_VISION_MODEL >/dev/null; then
        echo '审核容器启动日志提示视觉模型配置不兼容' >&2
      fi ;;
  esac
}
if [[ "$action" == stage ]]; then
  # 切换时重新加锁并核对平台版本与当前路由。
  exec 9>&-
  docker pull "$image"
  title=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.title"}}' "$image")
  revision=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image")
  [[ "$title" == DBFilingReviewer && "$revision" == "$review" ]] ||
    { echo "候选镜像的审核服务标识或提交不符" >&2; exit 1; }
  if docker container inspect "$name" >/dev/null 2>&1; then
    [[ "$(docker inspect -f '{{index .Config.Labels "filing.test.slot"}}' "$name")" == "$slot" ]] || exit 1
    report_startup_failure
    # 备用槽的旧进程先优雅排空。活跃槽在整个过程中持续服务。
    docker stop --time 1980 "$name"
    docker rm "$name"
  fi
  # 默认官方端点由审核镜像维护模型全名。平台的旧模型标识仅适用于内嵌客户端。
  # 显式关闭视觉和自定义网关的模型设置仍由部署方决定。
  export REVIEW_MODEL_CONFIG=/etc/reviewer/deepseek.json
  if [[ -z "${DEEPSEEK_BASE_URL:-}" &&
        ! "${DEEPSEEK_VISION_MODEL:-}" =~ ^[[:space:]]*[oO][fF][fF][[:space:]]*$ ]]; then
    unset DEEPSEEK_VISION_MODEL
  fi
  # 直接让 Docker 绑定端口，避免先探测再启动之间的抢占。失败只清理本次创建的容器。
  for port in "$slot" "$fallback"; do
    id=$(docker create --name "$name" --label "filing.test.slot=$slot" --restart unless-stopped \
      --label "filing.test.config=$config" \
      --mount type=volume,src=db-filing-reviewer-test-cache,dst=/var/lib/reviewer \
      -e REVIEW_CACHE_DIR -e REVIEW_AUDIT_CALL_CONTENT -e DBFP_ENDPOINT -e DBFP_TOKEN \
      --stop-timeout 1980 --cap-drop ALL --security-opt no-new-privileges:true --pids-limit 384 \
      --memory 2g --cpus 2 --log-opt max-size=10m --log-opt max-file=3 \
      -p "127.0.0.1:$port:18446" -e REVIEW_SERVICE_TOKEN -e REVIEW_MODEL_CONFIG \
      -e DEEPSEEK_API_KEY -e DEEPSEEK_VISION_MODEL -e DEEPSEEK_BASE_URL "$image")
    if message=$(docker start "$id" 2>&1); then break; fi
    docker rm "$id" >/dev/null
    if [[ "$port" == "$fallback" || ( "$message" != *"address already in use"* &&
          "$message" != *"port is already allocated"* ) ]]; then
      printf '%s\n' "$message" >&2
      exit 1
    fi
    echo "审核端口 $port 被占用，尝试本槽备用端口 $fallback" >&2
  done
elif [[ "$action" != activate ]]; then
  exit 1
fi
[[ "$(docker inspect -f '{{.Config.Image}}' "$name")" == "$image" ]] || exit 1
[[ "$(docker inspect -f "$config_label" "$name")" == "$config" ]] || exit 1
# 两次 SSH 会话均从候选容器读取实际绑定，拒绝非回环、多重映射或跨槽端口。
if ! binding=$(docker port "$name" 18446/tcp); then
  report_startup_failure
  exit 1
fi
[[ "$binding" == "127.0.0.1:$slot" || "$binding" == "127.0.0.1:$fallback" ]] ||
  { echo "审核容器端口映射不符合本槽约束" >&2; exit 1; }
port=${binding##*:}
curl --noproxy '*' --retry 5 --retry-all-errors --retry-delay 1 -fsS --max-time 3 \
  "http://127.0.0.1:$port/readyz" >/dev/null
python3 -c "$smoke" "$port" "$review" --model
if [[ "$action" == activate ]]; then
  temporary=$(mktemp "$route/.next.XXXXXXXX")
  printf '%s %s\n' "$review" "$port" > "$temporary"
  chmod 644 "$temporary"
  mv -Tf -- "$temporary" "$route/current"
  echo "平台 $web 已就绪，备案审核 $review 已切换到 $port"
fi
