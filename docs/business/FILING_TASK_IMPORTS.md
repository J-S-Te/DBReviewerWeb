# 平台填报任务：原件导入、候选采纳与撤销（阶段 2 后端）

本文描述 `DBFiling_assistance` 平台后端的材料导入能力。浏览器只访问平台同源接口；平台在服务端分别调用已上线的审核端 `POST /v1/extractions` 和填报助手 `POST /v1/documents/extraction-proposals`。取证为只读本地解析，候选映射为固定资源快照的纯内存映射，两者均不调用文本或图像模型。

## 1. 归属、原件与持久化

- 全部入口位于 `/api/operator/filing-assistant` 下，只允许 `ROLE_OPERATOR` 且会话单位非空；任务所有者为会话 `actor.ID`，单位为 `actor.SubjectID`。请求体不能声明单位、所有者、审核结论或客户端候选值。
- `filing_task_imports` 绑定任务、单位、所有者、原始修订、所选对象、材料类别、文件名、原件 SHA-256、提取状态、原始提取响应、助手完整候选响应、计数、固定资源/目录/映射版本、审核构建版本及归档时间。
- 原始 DOCX 以受保护二进制列保存，不入日志、普通任务响应或候选响应。`GET .../imports/{importId}/original` 每次逐次鉴权后返回原件，响应头使用固定下载名。
- `filing_task_import_applications` 保存一次成功采纳的候选 ID、逐字段 before/after 及结果修订；撤销不删除批次或历史修订。

## 2. 接口

### 2.1 上传与映射 `POST /tasks/{id}/imports`

请求为 `multipart/form-data`，仅允许两个部件：

- `request`：不超过 16 KiB 的 JSON 字符串，字段仅 `expectedRevision`（必填，必须等于任务当前修订）、`materialKind`（必填，`filing_form` 或 `classification_report`）、`objectIndex`（可选零基下标，省略用任务内容 `selected`）。
- `original`：单个不超过 20 MiB 的 DOCX；校验安全文件名、DOCX 扩展名/媒体类型、ZIP 本机文件头，完整格式及内容由审核端最终校验。

整包上限 21 MiB。审核端繁忙返回 429，其他失败不生成候选、不写修订。映射成功并确认任务仍是原修订后返回 `201`，响应同时是 `GET /tasks/{id}/imports/{importId}` 的 `200` 形状：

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

## 3. 错误与边界

错误均为顶层 `{code,message}`（撤销冲突额外带 `conflicts`）：

| HTTP | code | 场景 |
|---|---|---|
| 400 | `invalid_input` / `invalid_document` | JSON/字段/选择非法；未提供有效单个 DOCX。 |
| 401 / 403 | `authentication_required` / `permission_denied` | 未登录、非运营者或缺少单位。 |
| 404 | `not_found` | 任务、导入、归档或越权记录。 |
| 409 | `revision_conflict` | `expectedRevision` 与当前任务修订不符，附公开 `currentRevision,updatedAt`。 |
| 409 | `resource_version_mismatch` | 助手固定资源版本已变化或响应版本不一致；不保存候选。 |
| 409 | `import_stale` | 导入基于旧修订，需对当前版本重新提取。 |
| 409 | `selection_not_ready` / `selection_conflict` / `sheet_required` | 非 ready、目标冲突/跨对象、缺少合法表六；整批不写。 |
| 409 | `operation_conflict` / `undo_conflict` / `nothing_to_undo` | 幂等异请求、后续修改阻止撤销、无可撤销批次。 |
| 413 | `too_large` | multipart 或原件超过平台限制。 |
| 429 | `extraction_busy` | 审核端繁忙。 |
| 502 | `extraction_failed` / `assistant_failed` | 提供方返回异常协议或失败。 |
| 503 | `reviewer_unavailable` / `extraction_unavailable` / `assistant_unavailable` / `storage_unavailable` | 未配置或服务/存储暂不可用。 |
| 504 | `extraction_timeout` / `assistant_timeout` | 提供方超时。 |

平台到审核端固定源、Bearer 服务令牌、禁重定向、60 秒超时、最多 4 个并发取证、响应最多 1 MiB；到助手的映射请求沿用固定源、服务令牌、45 秒超时、禁重定向、响应最多 8 MiB。出站不携带浏览器 Cookie 或任意请求头；未配置对应服务时导入/采纳端点返回明确 503，不影响任务保存、查询、既有导出及正式办理。日志不记录文件名、原件正文、候选原文、提示词或令牌。

## 4. 验证入口

- 无数据库测试覆盖 multipart 限额、文件名、原件保护、对象线索、审核/助手错误映射、版本冲突、ready/作用域/重复/冲突整批拒绝、共享/对象/表六与 unit 跨对象写入、撤销精确恢复及后续编辑保护。
- 隔离 PostgreSQL 测试应用迁移 `151_filing_task_imports.sql`，核对原件与 jsonb 归档、逐字段 before/after、请求幂等、元数据审计、撤销标记和真实事务冲突。
- 自动化命令：`go test ./internal/filingassistant ./internal/access ./internal/operator ./cmd/manager`；隔离数据库设置 `GRADE_FILING_ASSISTANT_TEST_DSN` 后运行 `go test -race -count=1 ./internal/filingassistant`。
