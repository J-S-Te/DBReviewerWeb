# 在 ubuntu.sh 的发布锁和回退事务中执行，凭据只在目标机由 root 读取。
assistant_env="$root/filing-assistant.env"
assistant_home=/opt/db-filing-assistant
assistant_enabled=0

# 用途 防止把助手凭据交给占用相同端口的其他进程。
# 参数 无，检查同机独立助手单元与回环端口。
# 返回值 仅当服务、可执行文件和端口归属一致时返回 0。
check_assistant_listener() {
  local pid listeners
  pid=$(systemctl show db-filing-assistant.service -p MainPID --value)
  [[ "$pid" =~ ^[1-9][0-9]*$ && "/proc/$pid/exe" -ef "$assistant_home/current/server" ]] ||
    fail '独立填报助手未就绪'
  listeners=$(ss -H -ltnp 'sport = :8082')
  [[ "$listeners" != *$'\n'* && "$listeners" == *"pid=$pid,"* &&
     "$(awk '{print $4}' <<< "$listeners")" == 127.0.0.1:8082 ]] ||
    fail '助手回环地址或进程归属不符'
}

# 用途 只映射同机服务令牌，不向平台导入模型配置或其他助手环境变量。
# 参数 无，读取助手安装目录、旧平台配置与本次发布临时目录。
# 返回值 未安装助手时保持可选，已接入而配置损坏时终止发布。
prepare_assistant() {
  local credentials="$assistant_home/assistant.env"
  if [[ ! -e "$assistant_home" && ! -e "$assistant_env" ]]; then
    echo '本节点未安装独立填报助手，保留可选服务降级'
    return 0
  fi
  check_assistant_listener
  [[ -f "$credentials" && ! -L "$credentials" && "$(stat -c '%u:%a' "$credentials")" == 0:600 ]] ||
    fail '助手凭据缺失或权限异常'
  if [[ -e "$assistant_env" || -L "$assistant_env" ]]; then
    [[ -f "$assistant_env" && ! -L "$assistant_env" && "$(stat -c '%u:%a' "$assistant_env")" == 0:600 ]] ||
      fail '原平台助手配置不是受限的常规文件'
    cp -a -- "$assistant_env" "$transaction/previous-assistant.env"
  fi
  (
    umask 077
    awk -F= '
      /^ASSISTANT_API_TOKEN=/ { count++; token=$2; fields=NF }
      END {
        if (count != 1 || fields != 2 || length(token) != 64 || token !~ /^[a-f0-9]+$/) exit 1
        print "FILING_ASSISTANT_URL=http://127.0.0.1:8082"
        print "FILING_ASSISTANT_TOKEN=" token
      }
    ' "$credentials" > "$transaction/next-assistant.env"
  ) || fail '未找到唯一有效的独立助手令牌'
  assistant_enabled=1
}

# 用途 在完全断网的临时 PostgreSQL 中验证真实登录与代理，禁止使用平台业务库。
# 参数 无，测试只接收临时 Unix 套接字路径和本次生成的助手配置。
# 返回值 通过后销毁本次容器，任一请求或数据库操作失败时中止发布。
test_assistant_routes() (
  local socket="$transaction/assistant-pg" image major=16 version
  local database container line attempt
  mkdir -m 0700 "$socket"
  database=$(docker ps -q --filter label=com.docker.compose.project=grade-business-release \
    --filter label=com.docker.compose.service=postgres)
  if [[ "$database" =~ ^[0-9a-f]{12,64}$ ]]; then
    image=$(docker inspect --format '{{.Image}}' "$database")
  else
    # 外置库节点没有 Compose 容器，优先沿用本机 PostgreSQL 客户端对应的演练镜像。
    version=$(psql --version 2>/dev/null) || version=''
    if [[ "$version" =~ PostgreSQL\)[[:space:]]+(1[4-7])\. ]]; then
      major=${BASH_REMATCH[1]}
    fi
    image=$(external_rehearsal_image "$major") || fail '无法准备隔离联调的 PostgreSQL 镜像'
  fi
  [[ "$image" =~ ^sha256:[a-f0-9]{64}$ ]] || fail '无法核对 PostgreSQL 镜像'
  POSTGRES_PASSWORD=$(openssl rand -hex 32)
  export POSTGRES_PASSWORD
  container=$(docker run -d --rm --pull never --network none --tmpfs /var/lib/postgresql/data \
    --mount "type=bind,source=$socket,target=/var/run/postgresql" \
    -e POSTGRES_PASSWORD -e POSTGRES_DB=assistant_test "$image")
  [[ "$container" =~ ^[a-f0-9]{64}$ ]] || fail '未能定位临时联调容器'
  trap 'docker stop -t 5 "$container" >/dev/null || exit 1' EXIT
  for attempt in {1..45}; do
    if docker exec "$container" pg_isready -q -h 127.0.0.1 -U postgres -d assistant_test; then
      break
    fi
    sleep 1
  done
  [[ -S "$socket/.s.PGSQL.5432" ]] || fail '隔离的 PostgreSQL 未就绪'
  unset GRADE_BUSINESS_DSN GRADE_ACCESS_TEST_DSN GRADE_BUSINESS_TEST_DSN
  export GRADE_ASSISTANT_TEST_SOCKET="$socket" PGPASSWORD="$POSTGRES_PASSWORD"
  while IFS= read -r line; do
    export "$line"
  done < "$transaction/next-assistant.env"
  "$artifacts/assistant-test" -test.v -test.timeout=90s -test.run '^TestAssistantOnIsolatedPostgres$' |
    tee "$transaction/assistant-test.log"
  grep -q '^--- PASS: TestAssistantOnIsolatedPostgres ' "$transaction/assistant-test.log" ||
    fail '填报代理联调未完成'
  echo '已通过隔离库、真实会话和同机助手联调'
)

# 用途 检查生产进程配置、受保护接口、实际入口 HTML 和懒加载资源。
# 参数 $1 为平台进程号，其余参数为平台探针使用的 TLS 选项。
# 返回值 通过返回 0，否则让发布事务恢复原版本与环境。
verify_assistant_release() {
  local pid=$1 status chunk
  shift
  check_assistant_listener
  cmp -s <(LC_ALL=C sort "$assistant_env") \
    <(tr '\0' '\n' < "/proc/$pid/environ" | grep -E '^FILING_ASSISTANT_(URL|TOKEN)=' | LC_ALL=C sort) ||
    fail '运行中的平台未加载预期助手地址及令牌'
  local -a request=(curl "$@" --noproxy '*' -sS --max-time 5)
  status=$("${request[@]}" -o /dev/null -w '%{http_code}' "$endpoint/api/operator/filing-assistant/guides")
  [[ "$status" == 401 ]] || fail '线上填报接口未按预期拒绝匿名访问'
  "${request[@]}" -f "$endpoint/operator/workbench/filing-assistant" -o "$transaction/assistant-index"
  cmp -s "$transaction/assistant-index" "$web/index.html" || fail '线上助手入口不符'
  for chunk in "$web"/assets/FilingAssistantWorkbench-*.js; do
    [[ -f "$chunk" ]] || fail '构建产物缺少助手页面'
    "${request[@]}" -f "$endpoint/assets/${chunk##*/}" -o "$transaction/assistant-js"
    cmp -s "$transaction/assistant-js" "$chunk" || fail '线上助手页面版本不符'
  done
  echo '助手回环监听、平台运行凭据、匿名 401、页面入口和构建版本均已核实'
}
