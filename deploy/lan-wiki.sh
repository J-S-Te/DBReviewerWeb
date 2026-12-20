# 仅加载同机代理所需的两份独立凭据，不读取知识库连接、发布人令牌或模型设置。
wiki_maintenance=/opt/knowledge-wiki/maintenance.env
wiki_env=/opt/knowledge-wiki/operator.env
wiki_enabled=0

# 用途 验证同机可选知识服务的二进制、端口归属和与凭据匹配的只读探针。
# 参数 无，受平台部署锁保护。
# 返回值 通过后启用配置；未安装时保持原填报流程可用，配置损坏则停止切换。
prepare_wiki() {
  local pid sockets result
  if [[ ! -e "$wiki_env" && ! -L "$wiki_env" ]]; then
    if [[ -f "$override" ]] && grep -Fqx "EnvironmentFile=$wiki_env" "$override"; then
      fail '原知识服务凭据缺失，停止替换平台'
    fi
    echo '本节点未安装运营者知识服务，保留原填报流程'
    return
  fi
  [[ -f "$wiki_env" && ! -L "$wiki_env" && "$(stat -c '%u:%a' "$wiki_env")" == 0:600 ]] ||
    fail '知识代理凭据权限异常'
  awk '/^FILING_WIKI_URL=http:\/\/127\.0\.0\.1:18770$/ { urls++ }
       /^FILING_WIKI_TOKEN=[a-f0-9]+$/ && length($0)==82 { tokens++ }
       END { exit !(NR==2 && urls==1 && tokens==1) }' "$wiki_env" ||
    fail '知识代理配置并非专用的回环地址及令牌'
  pid=$(systemctl show knowledge-wiki.service -p MainPID --value)
  sockets=$(ss -H -ltnp 'sport = :18770')
  [[ "$pid" =~ ^[1-9][0-9]*$ && "/proc/$pid/exe" -ef /opt/knowledge-wiki/current/wiki &&
     "$(awk '{print $4}' <<< "$sockets")" == 127.0.0.1:18770 && "$sockets" == *"pid=$pid,"* ]] ||
    fail '知识服务进程或监听地址不符'
  result=$({
    sed -n 's/^FILING_WIKI_TOKEN=/Authorization: Bearer /p' "$wiki_env"
    printf 'X-KW-Operator: %s\n' "$(openssl rand -hex 32)"
  } | curl --noproxy '*' -sS -H @- -o /dev/null --max-time 5 -w '%{http_code}' \
      http://127.0.0.1:18770/api/v1/wiki/citations/00000000-0000-0000-0000-000000000000)
  [[ "$result" == 404 ]] || fail '知识代理只读回查异常'
  [[ -f "$wiki_maintenance" && ! -L "$wiki_maintenance" &&
    "$(stat -c '%u:%a' "$wiki_maintenance")" == 0:600 ]] || fail '请先发布支持管理入口的 Wiki'
  awk '/^KW_MAINTENANCE_TOKEN=[a-f0-9]+$/ && length($0)==85 { valid++ }
       END { exit !(NR==1 && valid==1) }' "$wiki_maintenance" || fail '维护凭据格式不正确'
  cmp -s "$wiki_maintenance" \
    <(tr '\0' '\n' < "/proc/$pid/environ" | grep '^KW_MAINTENANCE_TOKEN=') ||
    fail '知识服务未加载当前维护配置'
  wiki_enabled=1
}

# 用途 核验平台实际配置和运营者、管理端路由的匿名保护，不写入业务记录。
# 参数 $1 是平台进程号，其余参数是平台探针使用的 TLS 选项。
# 返回值 全部符合预期返回零，失败时由外层回退发布。
verify_wiki_release() {
  local pid=$1 method suffix status
  shift
  cmp -s <(LC_ALL=C sort "$wiki_env") \
    <(tr '\0' '\n' < "/proc/$pid/environ" | grep -E '^FILING_WIKI_(URL|TOKEN)=' | LC_ALL=C sort) ||
    return 1
  for suffix in answers feedback citations/00000000-0000-0000-0000-000000000000; do
    method=POST
    if [[ "$suffix" == citations/* ]]; then method=GET; fi
    status=$(curl "$@" --noproxy '*' -sS -X "$method" --max-time 5 -o /dev/null \
      -w '%{http_code}' "$endpoint/api/operator/filing-assistant/knowledge/$suffix") || return 1
    [[ "$status" == 401 ]] || return 1
  done
  cmp -s "$wiki_maintenance" \
    <(tr '\0' '\n' < "/proc/$pid/environ" | grep '^KW_MAINTENANCE_TOKEN=') || return 1
  for suffix in manage app.js api/v1/session api/v1/wiki/management api/v1/management/clauses; do
    status=$(curl "$@" --noproxy '*' -sS --max-time 5 -o /dev/null \
      -w '%{http_code}' "$endpoint/knowledge-wiki/$suffix") || return 1
    if [[ "$suffix" == manage ]]; then
      [[ "$status" == 303 ]] || return 1
    else
      [[ "$status" == 401 ]] || return 1
    fi
  done
  echo '知识服务凭据同源核验通过，问答、反馈和引文均拒绝匿名访问'
  echo "维护配置与知识服务一致，管理入口转登录，资源和管理接口拒绝匿名访问"
}
