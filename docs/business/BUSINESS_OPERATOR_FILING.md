# 运营者自主备案与换机构复测

本地预览使用 `127.0.0.1:18457`、独立 PostgreSQL 测试 schema 和独立材料目录。运营者从「我的备案办理」选择所属单位。测评机构按测评机构名称查看，监管端负责受理和审核。

## 智能备案填报助手

在 `/operator/workbench` 点击「智能备案填报助手」进入
`/operator/workbench/filing-assistant`。只对已绑定单位的运营者开放。页面按
`GET /api/operator/filing-assistant/guides` 的返回顺序展示两份材料。2026.2 版按
2025 原件拆为备案表 183 项、定级报告 29 项，选框按原件编号和名称对应。
按表号或关键词查找，聚焦后查看依据。失焦和选择时只校验当前空。

两份草稿仅保存在当前浏览器的 localStorage，存储键按账号和单位区分。
浏览器存储为明文，共用设备离开前请导出并清空。草稿不进入申报库。
下载「等保备案与定级报告标准材料包.zip」后，解压并人工核对两份 Word，
补齐实际所需的附图、签章和其他材料，在备案办理页分别上传。导出允许留空，
不代表材料已合格或提交成功。

### 内网 Ubuntu 接入

内网 main 发布经过 Gitea Actions。节点已部署独立助手时，由
`deploy/lan-assistant.sh` 在平台发布锁内确认服务进程和唯一监听地址
`127.0.0.1:8082`，只从助手的受限凭据文件中提取服务间令牌。
平台专用的 `/opt/grade-business/filing-assistant.env` 由 root 持有，权限 0600，
仅包含 `FILING_ASSISTANT_URL` 和 `FILING_ASSISTANT_TOKEN`。轮换令牌后需同步重发平台。
助手未安装且平台未接入过时，此配置可省略。

切换前，发布脚本复用托管库镜像或通过现有迁移演练流程准备官方 PostgreSQL 镜像。
使用不可变镜像 ID 启动断网容器，采用独立内存数据目录和
Unix 套接字。测试只在临时库创建运营者及机构账号，经真实平台登录、角色门禁和
同机助手验证指引、单选校验、未授权外发拒绝及脱敏审计、ZIP 和两份 Word。
测试结束销毁容器。切换后核对正式服务进程的地址与令牌、匿名访问的 401、
工作台入口 HTML 和页面脚本。检查失败时恢复原程序、配置和助手环境文件。
不会在业务库创建联调账号，不调用外部计费模型。
### 本地联调

先按[本地启动](../../README.md#本地启动)准备隔离的测试库、运营者账号、前端构建和
`GRADE_BUSINESS_DSN`，暂不启动 manager。假定两仓库平级，在业务平台根目录
同一终端执行以下命令。也可以通过 `ASSISTANT_DIR` 指定助手源码的绝对路径。

```sh
export FILING_ASSISTANT_URL=http://127.0.0.1:8082
export FILING_ASSISTANT_TOKEN="$(openssl rand -hex 32)"
assistant_dir="${ASSISTANT_DIR:-../DBFiling_assistance}"
assistant_bin="$(mktemp -d)/filing-assistant"
(cd "$assistant_dir" && go build -o "$assistant_bin" ./cmd/server) || exit 1
(cd "$assistant_dir" && PORT=8082 BIND_HOST=127.0.0.1 ASSISTANT_API_TOKEN="$FILING_ASSISTANT_TOKEN" exec "$assistant_bin") &
assistant_pid=$!
go run ./cmd/manager
# 退出本次 manager 后停止本次启动的独立助手。
kill -TERM "$assistant_pid"
```

先用 `curl -fsS http://127.0.0.1:8082/healthz` 查看知识库版本，再在
[运营者工作台](http://127.0.0.1:18444/operator/workbench) 验证。
在表一行业类别选择 37 国土资源，刷新后应恢复选择。导出的备案表中
37 应选中，60 自然资源应留空。

支持主机网络时也可在已启动独立助手后使用
`docker compose --env-file deploy/.env -f deploy/compose.yaml --profile manager up -d --build`
代替本机 manager。常规启动不启用此 profile。配置见
[示例](../../deploy/.env.example)。服务根地址不包含 `/v1`，缺少地址或令牌时
四个接口对已登录的运营者返回 503，其他功能独立运行。跨机器时使用受控 HTTPS 连接。

### 外发和代理边界

浏览器通过同源运营者会话调用[四个接口](../../api/openapi.yaml)，仅 manager
向固定的下游地址附加内部 Bearer 令牌。请求上限 1 MiB，代理超时 45 秒。
在字段下方可选填一次性关键词。点击「帮我生成一段」或「检查当前空是否合格」即授权并
直接发送本空请求，无需弹窗确认。关键词与授权均不写入草稿，失焦校验不调用模型。
仅本次模型请求携带授权头 `X-Authorize-External-Processing: true`。
平台将本次授权布尔值及操作结果纳入现有审计，审计不保存草稿正文。只有本空内容、
补充关键词、指引和本空校验结果参与模型分析。请先脱敏。只有在启用模型时才给
独立助手配置 `DEEPSEEK_API_KEY`，可按需指定 `DEEPSEEK_API_BASE` 和
`DEEPSEEK_MODEL`。未启用模型时仍能查指引、校验和导出。

## 自主备案

- 首报可选填测评机构。保存草稿后上传备案表和定级报告，再提交监管初审，退回时由运营者补正重提。已指定的机构可按归属查看备案和材料。未指定机构时由监管办理，相关审核通知发给运营单位。
- 已通过且有效的备案可发起变更或注销。未指定测评机构的备案可保留空机构，申请进入监管初审待办。同一备案仅允许一笔未结申请，草稿、待初审、待终审、退回补正都占用该名额。草稿或退回申请按现有规则撤回后可重新发起。
- 本地材料口径要求变更说明或注销及数据留存或销毁说明，允许追加配套证明。监管可在详情查阅原件。材料类型校验和申请版本校验由服务端执行，监管通过时再次核对必传材料。
- 首报、变更和注销详情依据实际提交或审核通过记录生成 UTF-8 文本回执。注销终审后，三端显示已注销，原件和留痕仍可查。

## 换机构复测

- 从变更草稿确认备案和目标机构。变更详情会查找匹配的报备，并展示报备进度。发起实施报备时按备案 ID 精确预填，目标机构与原机构需不同。
- 变更实施经受理后办理一次监管审核。以每份备案的上海自然年计，变更额度为三次。首次提交后 24 小时内且未受理时，发起人可撤回并释放额度。
- 提交备案变更和两级审核通过均在事务中核对实施报备的备案、目标机构、类型和通过状态。变更终审时更新备案机构归属并消费报备依据。同一份通过报备只支持一次已生效换机构。既有待审换机构申请也需有匹配的通过报备才能继续审批。归属更新后，换入机构可沿用测评流程提交复测报告。
- 迁移 022 增加运营者业务通知、备案来源与查询索引。迁移 023 持久化申请材料、实施依据和消费约束。接口契约版本为 OpenAPI 1.12.0。

## 验收入口

- 用隔离 PostgreSQL 执行 `go test -race -count=1 -coverpkg=./... ./...`、`go vet ./...` 和管理端构建。
- 用 `pnpm --dir web typecheck`、`pnpm --dir web test`、`pnpm --dir web build` 验证前端。
- 在本轮独立预览执行 `GRADE_ACCEPTANCE_PORT=18457 python3 -B tests/operator_filing.py`，覆盖自主首报、普通变更、换机构复测、注销四组业务。原业务回归使用 `tests/first_submission.py` 和 `tests/acceptance.py`。
- Chrome 核对两类首报材料、回执下载、状态自动同步、复测条件和关联预填、监管材料与审批、改派归属及注销。
