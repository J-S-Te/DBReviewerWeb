# 平台填报任务：原件导入、候选采纳与撤销（阶段 2 后端）

本文描述 `DBFiling_assistance` 平台后端的材料导入能力。浏览器只访问平台同源接口；平台在服务端分别调用已上线的审核端 `POST /v1/extractions` 和填报助手 `POST /v1/documents/extraction-proposals`。取证为只读本地解析，候选映射为固定资源快照的纯内存映射，两者均不调用文本或图像模型。

## 1. 归属、原件与持久化

- 全部入口位于 `/api/operator/filing-assistant` 下，只允许 `ROLE_OPERATOR` 且会话单位非空；任务所有者为会话 `actor.ID`，单位为 `actor.SubjectID`。请求体不能声明单位、所有者、审核结论或客户端候选值。
- `filing_task_imports` 绑定任务、单位、所有者、原始修订、所选对象、材料类别、文件名、原件 SHA-256、提取状态、原始提取响应、助手完整候选响应、计数、固定资源/目录/映射版本、审核构建版本及归档时间。
- 原始 DOCX 以受保护的二进制列保存，不入日志、普通任务响应或候选响应；应用层信封加密代码已实现为可选能力但默认关闭、部署尚未启用，现状与残余风险见第 4 节及 [填报任务应用层加密](../deployment/filing-task-encryption.md)。`GET .../imports/{importId}/original` 每次逐次鉴权后返回原件，响应头使用固定下载名。
- `filing_task_import_applications` 保存一次成功采纳的候选 ID、逐字段 before/after 及结果修订；撤销不删除批次或历史修订。

## 2. 接口

### 2.1 上传与映射 `POST /tasks/{id}/imports`

请求为 `multipart/form-data`，仅允许两个部件：

- `request`：不超过 16 KiB 的 JSON 字符串，字段仅 `expectedRevision`（必填，必须等于任务当前修订）、`materialKind`（必填，`filing_form` 或 `classification_report`）、`objectIndex`（可选零基下标，省略用任务内容 `selected`）。
- `original`：单个不超过 20 MiB 的 DOCX；校验安全文件名、DOCX 扩展名/媒体类型、ZIP 本机文件头，完整格式及内容由审核端最终校验。

整包上限 21 MiB。审核端繁忙返回 429，其他失败不生成候选、不写修订。映射成功并确认任务仍是原修订后返回 `201`。创建响应保留原形（不含采纳状态）；`GET /tasks/{id}/imports/{importId}` 的 `200` 返回相同元数据与完整候选，并额外带 2.5 节的可选采纳状态字段：

- `importId, taskId, revision, objectIndex, materialKind, fileName, fileDigest, extractionStatus, reviewerRevision, resourceVersion, guideVersion, mappingVersion, createdAt`
- `proposal`：助手原始完整候选响应，含 `contractVersion`、`extractionContractVersion`、`guideVersion`、`mappingVersion`、`resourceVersion`、`extractionStatus`、`counts:{total,ready,needsReview,unsupported}`、`proposals[]`。
- 每个候选保留 `itemId,source,sourceStatus,rawValue,normalizedCandidate,candidateValue?,status,targetScope,targetRef?,fieldId?,factKey?,mappedFields[],affectedFieldIds,evidence,ownership,sourceReasons?,reasons`。`ready` 只表示有明确目标且候选值通过固定快照的规则，**不是平台已确认事实**。

平台校验审核信封为 `extraction.v1/docx_2025`、材料类别一致、对象线索只能指向本次对象，并将审核原始响应逐字节转发助手。助手响应必须为 `extraction-proposals.v1/extraction.v1`、`resourceVersion` 精确等于任务固定版本、`guideVersion`/`mappingVersion` 非空，计数与逐项状态一致。任何不符均不保存候选。

### 2.2 采纳 `POST /tasks/{id}/imports/{importId}/apply`

请求仅接受：`{expectedRevision, operationId, selections:[{proposalId, sheetIndex?}]}`。`proposalId` 取候选的 `itemId`；`sheetIndex` 只用于 `targetScope=data_item`，是 `import.objectIndex` 对应对象中零基表六下标，必须由用户明确选择。其他作用域传 `sheetIndex` 视为无效输入。

服务端重新读取归档的 `ready` 候选及值，并核对候选属于同任务、同修订、同对象和同一资源快照：

| 目标 | 写入位置 |
|---|---|
| `unit` | `form_cover_*`、`form_t1_*` 写 `shared`；严格同事实 `FactKey=unit` 的对象级字段（如 `report_sign_unit`）同步写入批次所有对象，保持报告落款与封面一致。 |
| `object` | 写 `import.objectIndex` 所选对象的 `values`，不扩散到其他对象。 |
| `data_item` | 对应 `form_t6_*` 字段写所选对象的确认表六 `sheets[sheetIndex]`。 |

不满足 ready/非空明确值、未知候选、跨对象或作用域不符、目标重叠冲突、缺/越界表六、重复选择均整批拒绝。成功在一个事务内插入新修订（来源 `extraction_apply`）、更新任务当前修订、写采纳批次、操作幂等回执和元数据审计，返回 `{taskId,revision}`。任务资源版本保持不变。

操作号按单位/操作者隔离并与保存、恢复共用幂等范围：同操作号同语义重放返回原回执；同号异内容或异动作返回 `409 operation_conflict`。同一导入的候选只在原始基准修订有效，采纳或任何后续保存使修订前移后，新操作返回 `409 import_stale`。

### 2.3 撤销 `POST /tasks/{id}/imports/{importId}/undo`

请求 `{expectedRevision, operationId, importId?}`，可选 `importId` 必须与路径一致。撤销取该导入最近一个未撤销采纳批次：

- 仅当该批每个目标字段当前仍等于采纳后的 `after` 值，才在一个事务内按精确 `before` 恢复：原先存在的键写回旧字符串，原先不存在的键删除（不是写空串）。
- 任一目标被后续编辑则整批拒绝 `409 undo_conflict`，顶层 `conflicts[]` 只列 `{scope:"shared"|"object"|"sheet",objectIndex?,sheetIndex?,fieldId}`，不返回当前值或候选值，也不改任何字段。
- 只修改无关字段不阻止撤销，撤销不会覆盖那些后续编辑。成功派生新修订（来源 `extraction_undo`）、保留被撤销批次及中间历史、更新批次撤销元数据、写幂等回执和审计，返回 `{taskId,revision}`。
- 重复重放原撤销操作返回原回执；无活动批次返回 `409 nothing_to_undo`。

### 2.4 归档与原件查询

- `GET /tasks/{id}/imports/{importId}`：同归属读取持久化候选与状态，不返回原件字节或审核端内部信息。
- `GET /tasks/{id}/imports/{importId}/original`：逐次会话鉴权下载原始 DOCX，固定 `Content-Disposition` 下载名，不采用用户文件名拼接头。
- 跨账号、跨单位、跨任务、非法或不存在的 ID 统一 `404 not_found`。

### 2.5 跨设备历史发现与服务端筛选 `GET /tasks/{id}/imports?limit=&cursor=&materialKind=&extractionStatus=&adoptionStatus=&objectIndex=`

同路径按 HTTP 方法区分：`POST` 上传，`GET` 只读列出当前任务、同账号、同单位的全部归档导入摘要。列表不随当前任务修订或资源版本过滤，也不执行采纳、撤销或下载。响应顶层只有 `{items:[...], nextCursor?}`；合法空任务或无数据返回 `items:[]`，无下一页时省略 `nextCursor`。

每个摘要不含 `proposal`、`extraction`、证据引文、候选值或原件字节，字段为：

- 必有：`importId, taskId, revision, objectIndex, materialKind, fileName, fileDigest, extractionStatus, reviewerRevision, resourceVersion, guideVersion, mappingVersion, counts, createdAt, adoptionStatus`。
- `revision` 是上传时绑定的原始任务修订，不因后续编辑或撤销而改写；`counts` 为 `{total,ready,needsReview,unsupported}`；`reviewerRevision` 字段始终存在，审核端未返回该头时为空串。
- 可选采纳批次字段：`appliedRevision?, appliedAt?, undoneRevision?, undoneAt?`。`appliedRevision` 是最近采纳批次产生的结果修订；`undoneRevision` 是撤销产生的新修订；二者不是同一个修订号。

`adoptionStatus` 固定枚举与可选字段配对：

| adoptionStatus | 含义 | 可选的采纳批次字段 |
|---|---|---|
| `never_applied` | 该导入没有成功采纳批次 | 全部省略 |
| `applied` | 最近批次已采纳且仍生效；之后编辑无关字段不改变此状态 | `appliedRevision,appliedAt` |
| `undone` | 最近批次已被成功撤销 | `appliedRevision,appliedAt,undoneRevision,undoneAt` |

`GET /tasks/{id}/imports/{importId}` 详情使用同名、同语义的 `adoptionStatus` 与四个可选字段，完整候选与元数据保持原样；`POST` 创建响应不新增这些字段。

**分页和查询约束：**

- 可选查询参数仅 `limit`、`cursor`、`materialKind`、`extractionStatus`、`adoptionStatus`、`objectIndex`。空查询/不传筛选保持原全部结果、顺序、响应与游标行为。`limit` 规范十进制1..100默认20；拒绝0、01、101、负数、非数字、空值和重复。
- 四项服务端筛选均可选、单值、大小写敏感精确匹配，可任意组合且全部 **AND**，在数据库查询中先筛选再按过滤后 keyset 分页：

| 参数 | 精确枚举/格式 | 过滤依据 |
|---|---|---|
| `materialKind` | `filing_form`、`classification_report` | 导入归档 `material_kind` |
| `extractionStatus` | `extracted`、`partial`、`ambiguous`、`unsupported`、`failed` | 导入 `extraction_status` |
| `adoptionStatus` | `never_applied`、`applied`、`undone` | 当前服务端最新 application：无application=never；最新result非空且undone_at NULL=applied（此前旧undone后最新重新applied仍applied）；最新已undone=undone。与详情定义一致。 |
| `objectIndex` | 规范十进制非负整数 `0..1000000` | 导入归档原始 `object_index`，非当前正文选中对象 |

- 显式空值、枚举大小写/别名/拼写错误、逗号多值、objectIndex负数/加号/前导零/小数/超限、同参数重复均不合法；未知参数如 `revision`、`status`、`owner`、`unitId`、`createdAt` 不接受。
- 顺序固定为 `createdAt DESC, importId DESC`，同一时间也有确定次序；服务端只返回匹配摘要，每页全部满足筛选，无需客户端二次过滤。无匹配是200 `{items:[]}`、无`nextCursor`。响应仍为原 `{items:[摘要...],nextCursor?}`，不新增 `appliedFilters` 或内部SQL/归属。
- 无筛选时 `nextCursor`保持旧的不透明base64url位置格式并兼容旧无筛选游标。任一筛选存在时游标包含固定键顺序的规范化筛选绑定；必须沿用完全相同的筛选语义继续翻页。参数顺序不同或等价URL编码（解码后枚举/数值相同）仍兼容；修改、增/删任一筛选、拿无筛选旧cursor用于筛选请求、拿筛选cursor用于无筛选/其它筛选、截断/畸形/篡改/未知版本均 `400 invalid_input`，不会静默从第一页重来造成漏项/重项。`limit`不属于绑定，翻页可改。
- 游标只是上一页**过滤后**最后一项的位置，不含权限或任务范围（仍由服务端unit+owner+task固定校验），不是防伪签名；客户端应视作不透明值原样回传。游标不保证跨新增/状态变化的历史快照隔离，但同一过滤条件下按keyset稳定继续。
- 非法查询不接受、不回显任何导入元数据、文件名、正文或输入值：经完整访问策略先行校验的未知、重复或空值query返回 `403 permission_denied`；到达处理器的允许参数非法枚举/数值、畸形/不兼容cursor、非法limit、直接收到的未知/重复/空值参数返回 `400 invalid_input`。任务不存在、非法任务ID、跨账号/跨单位统一 `404 not_found`；存储/解密失败503。筛选/分页只读，不写归档/任务/申请/回执/审计，不调用助手或审核。

**由摘要判定可执行操作：**

- 列表是历史发现，不返回 `canApply`/`canUndo`。仅当 `adoptionStatus="never_applied"` 且摘要 `revision` 等于当前任务 `currentRevision` 时，服务端才可能接受 `apply`；仍需 ready 候选、合法表六等完整校验。已落后于当前修订的未采纳导入已过期，不能直接采纳，需重新上传。
- `applied` 只能尝试 `undo`，不能再次 `apply`；即使任务已有后续无关修改，仍可按当前预期修订提交撤销，由服务端检查目标字段冲突并可能返回 `undo_conflict`。
- `undone` 既不能再次 `apply` 也不能再次 `undo`；旧候选不会因撤销而重新变为可采纳。

## 3. 错误与边界

错误均为顶层 `{code,message}`（撤销冲突额外带 `conflicts`）：

| HTTP | code | 场景 |
|---|---|---|
| 400 | `invalid_input` / `invalid_document` | JSON/字段/选择非法；未提供有效单个 DOCX；筛选/历史列表的非法枚举、数值、`limit`、畸形/截断/篡改/不兼容`cursor`、重复/未知/空值查询参数（访问策略可先返回403）。 |
| 401 / 403 | `authentication_required` / `permission_denied` | 未登录、非运营者或缺少单位。 |
| 404 | `not_found` | 任务、导入、归档或越权记录。 |
| 409 | `revision_conflict` | `expectedRevision` 与当前任务修订不符，附公开 `currentRevision,updatedAt`。 |
| 409 | `resource_version_mismatch` | 助手固定资源版本已变化或响应版本不一致；不保存候选。 |
| 409 | `import_stale` | 导入基于旧修订，需对当前版本重新提取。 |
| 409 | `selection_not_ready` / `selection_conflict` / `sheet_required` | 非 ready、目标冲突/跨对象、缺少合法表六；整批不写。 |
| 409 | `operation_conflict` / `undo_conflict` / `nothing_to_undo` | 幂等异请求、后续修改阻止撤销、无可撤销批次。 |
| 409 | `quota_exceeded` | 保守存储配额达到上限，仅附固定的 `dimension` 与 `limit`；不返回当前用量。 |
| 413 | `too_large` | multipart 或原件超过平台限制。 |
| 429 | `extraction_busy` | 审核端繁忙。 |
| 502 | `extraction_failed` / `assistant_failed` | 提供方返回异常协议或失败。 |
| 503 | `reviewer_unavailable` / `extraction_unavailable` / `assistant_unavailable` / `storage_unavailable` | 未配置或服务/存储暂不可用。 |
| 504 | `extraction_timeout` / `assistant_timeout` | 提供方超时。 |

平台到审核端固定源、Bearer 服务令牌、禁重定向、60 秒超时、最多 4 个并发取证、响应最多 1 MiB；到助手的映射请求沿用固定源、服务令牌、45 秒超时、禁重定向、响应最多 8 MiB。出站不携带浏览器 Cookie 或任意请求头；未配置对应服务时导入/采纳端点返回明确 503，不影响任务保存、查询、既有导出及正式办理。日志不记录文件名、原件正文、候选原文、提示词或令牌。

## 4. 保守存储配额

配额只约束填报助手新增域表，不修改旧业务表；不提供自动清理或删除入口。所有写入以事务内权威检查为准，前端或入口层的提前检查只用于避免无效工作，不能绕过数据库。

| dimension | 上限 | 检查位置与边界 |
|---|---|---|
| `tasks` | 每单位＋每账号 **100** 个任务 | `create` 在幂等重放之后、插入任务之前。以该单位/账号为键的 PostgreSQL 事务级 advisory lock 串行化并发创建，再计数；其他账号或其他单位独立。 |
| `revisions` | 每任务 **300** 个修订 | `save` 仅在内容确实变化、准备新增修订时；`restore`、导入 `apply`、`undo` 在任何新增修订前，均已在任务行 `FOR UPDATE` 锁内计数。 |
| `imports` | 每任务 **30** 次导入 | 上传入口在调用审核/助手前先做只读预检；权威检查在 `createImport` 持有任务行锁后，插入原件及候选之前。并发上传被任务行锁串行化，仅达到上限前的请求可归档。 |
| `import_bytes` | 每任务累计原件 **209715200 字节（200 MiB）** | 与导入次数同一门禁；累加 `octet_length(original_bytes)` 与本次原件长度比较，恰等于上限允许，超过一字节即拒绝。使用差值与 incoming 比较避免整数溢出。 |
| `deep_checks` | 每任务 **100** 条深度自查记录 | 详见 [草稿专用只读深度自查](FILING_TASK_DEEP_SELFCHECK.md)。入口先做只读预检，权威检查在归档事务持有任务行锁后计数；被拒不新增检查、审计或修订，已有历史检查仍可读。 |
| `handoffs` | 每任务 **100** 条送审清单冻结记录 | 详见 [送审清单冻结](FILING_TASK_HANDOFF.md)。入口预检之外，权威计数在冻结事务锁任务行后插入前；被拒不新增清单或审计，旧清单仍可读。 |

超限统一返回 HTTP **409**，顶层仅四个字段：

```json
{"code":"quota_exceeded","message":"该任务保存的历史修订数量已达上限，不能继续产生新修订。","dimension":"revisions","limit":300}
```

- `dimension` 固定为 `tasks`、`revisions`、`imports`、`import_bytes`、`deep_checks` 或 `handoffs`；`limit` 与维度固定配对为 100、300、30、209715200、100、100。不返回当前用量、账号、单位、任务 ID、文件名或正文，日志同样不新增敏感内容。
- 已成功的幂等操作重放不触发配额；同操作号异内容仍报 `operation_conflict`，不伪装成配额错误。
- `save` 在预期修订有效且内容无变化时只记录操作回执与元数据审计，不新增修订，因而即使已有 300 个修订也允许；真正要产生第 301 个修订时才报 `quota_exceeded`。`restore`、导入 `apply`/`undo` 总是派生新修订，满 300 后均不写入。
- 满额拒绝发生在任何修订、候选批次、审计或操作号记录写入之前；失败事务回滚，不占操作号，不留下原件行、临时文件引用或部分字段，也不改变当前修订和内容摘要。
- 上传早期门禁命中时不会调用审核取证或助手映射；并发竞态中通过早期门禁的落败事务仍由权威检查拒绝，不留孤儿数据。
- 当前没有删除任务、修订、导入或释放容量的 API；达到上限后不能通过接口自行清理，只能使用未达到配额的其他任务/账号单位，或由管理员按后续确定的数据保留策略处置。不自动删除任何历史、原件或审计记录。

### 剩余风险与明确未做的事项

- **原件默认为明文存储**：上传的 DOCX 仍以 PostgreSQL `bytea` 保存，由平台鉴权、数据库权限、备份和传输层保护。应用层信封加密代码已实现为可选能力（配置两把独立受限钥匙后原件分块加密，支持维护命令回填），但**默认关闭且未在部署环境启用**；旧明文不会在服务启动时自动加密，启用须待 KMS/密钥管理、轮换与迁移窗口批准，见 [填报任务应用层加密](../deployment/filing-task-encryption.md)。
- **元数据/审计增长不在本次配额内**：无变化保存每次新操作号仍会追加最小请求回执和元数据审计，读取/预检/导出/导入候选归档也不受任务数量或修订数量配额完全约束；没有后台保留清理。配额只封顶本阶段指定的任务、修订、导入次数和原件容量，不能当作完整存储上限或抗滥用计费系统。
- 达到配额时没有管理员告警、租户级总容量或请求速率治理；404/409 响应不提供当前用量，容量观测应通过不暴露正文的运维指标另行建设。

## 5. 验证入口

- 无数据库测试覆盖 multipart 限额、文件名、原件保护、对象线索、审核/助手错误映射、版本冲突、ready/作用域/重复/冲突整批拒绝、共享/对象/表六与 unit 跨对象写入、撤销精确恢复及后续编辑保护。
- 隔离 PostgreSQL 测试应用迁移 `151_filing_task_imports.sql`，核对原件与 jsonb 归档、逐字段 before/after、请求幂等、元数据审计、撤销标记和真实事务冲突。
- 历史发现测试覆盖摘要无正文泄漏、稳定降序与不重不漏游标分页、非法/重复/未知查询拒绝、跨账号/单位/任务404，以及真实PostgreSQL未采纳/已采纳（含后续无关编辑）/已撤销三态。服务端筛选额外覆盖四项单独/AND组合、全部精确枚举及边界、空结果、最新application重新applied优先于旧undone、过滤后分页、cursor绑定/换筛选/篡改/旧无筛选兼容、权限/越权与只读；真实PG16验证SQL三态/材料/对象过滤、组合与过滤分页。
- 自动化命令：`go test ./internal/filingassistant ./internal/access ./internal/operator ./cmd/manager`；隔离数据库设置 `GRADE_FILING_ASSISTANT_TEST_DSN` 后运行 `go test -race -count=1 ./internal/filingassistant`。
