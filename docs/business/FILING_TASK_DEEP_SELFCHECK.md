# 草稿专用只读深度自查（阶段 4 后端）

## 1. 定位与只读边界

`POST /api/operator/filing-assistant/tasks/{id}/deep-checks` 对已保存草稿的当前对象执行一次同步深度自查；`GET /api/operator/filing-assistant/tasks/{id}/deep-checks/{checkId}` 读取归档。入口只允许运营者且任务、单位、账号匹配，跨账号/单位/任务/不存在统一 `404 not_found`。

它**不是**正式案件的预审、审核、审批或提交：

- 不创建或修改 `business_cases`、`cases`、`filing_prechecks` 等正式表，不调用提交动作。
- 不改任务当前修订、正文、更新时间、版本、导入/采纳历史；不写回字段、不清除或标记风险。
- 每次成功检查只新增一条不可变 `filing_task_deep_checks` 归档及一条最小元数据审计 `action='deep_check', changed=false, base_revision=result_revision=查询修订, source='deep_selfcheck'`；不写幂等请求表，不占修订号。
- HTTP 200、`status='complete'`、`issues=[]`、`conclusions=[]` 均**不是通过、审批、备案成功或风险已消除**。接口没有 `passed/approved/verdict` 字段，前端不得以绿色通过文案呈现。

## 2. 同步创建与不可变读取

请求仅接受 JSON：`{expectedRevision:必填整数>=1, objectIndex?:零基整数}`，无 `operationId`、不接受客户端文件/模型授权/单位/名录/候选值。`objectIndex` 省略取任务当前选中对象；越界或重复等非法字段 `400 invalid_input`。空查询合法，非空或未知查询拒绝。

- `expectedRevision` 不等于当前修订先返回 `409 revision_conflict`（含公开 `currentRevision,updatedAt`），不调用提供方。
- 每次成功 POST 返回 `201 Created` 和一个新 `checkId`，不幂等去重；同步完成，无需轮询。GET 返回 `200` 与创建成功相同的完整投影。
- 归档绑定发起时的任务修订、对象、固定资源版本、输入/结果摘要；之后任务前进仍可按同归属读取旧检查，原 `status`、覆盖、结论、问题、摘要与时间不变。
- GET 路径 `checkId` 非法或越权统一404；不接受任何查询参数。

### 2.1 深度自查历史列表与跨设备发现 `GET /tasks/{id}/deep-checks?limit=&cursor=`

与同步创建 POST 同路径、按 HTTP 方法区分。只读返回当前任务、同账号、同单位的已归档深度检查摘要，不调用助手/审核、不写归档、不消耗配额。跨账号、跨单位、跨任务、不存在或非法任务 ID 统一 `404 not_found`，不泄露数量。

响应顶层仅 `{items:[DeepCheckSummary], nextCursor?:string}`；无记录返回 `items:[]`，无下一页省略 `nextCursor`。只包含明文历史元数据，不包含 `taskId`、`inputDigest/resultDigest`、结论、问题、证据、gap 原因、limitations 文本或任何 payload 密文。

```json
{
  "items": [{
    "checkId": "uuid",
    "kind": "deep_check",
    "revision": 1,
    "objectIndex": 0,
    "resourceVersion": "rv...",
    "status": "complete|partial",
    "coverage": {
      "status": "complete|partial",
      "reviewed": 4,
      "unresolved": 1,
      "gapCount": 1,
      "limitationCount": 1
    },
    "createdAt": "ISO8601"
  }],
  "nextCursor": "可选，不透明"
}
```

字段实际可查性与加密限制：

- `checkId,kind,revision,objectIndex,resourceVersion,status,createdAt` 始终来自明文元数据。`status` 只表示归档覆盖完整度；`complete`、`partial` 都列出（它们都是已完成归档的终态，partial 代表有未完成覆盖），没有 `passed/approved/current` 字段。
- `coverage.status` 始终存在且等于归档 `status`。
- `reviewed,unresolved,gapCount,limitationCount` 是可选的**纯计数**，字段名为单数 `gapCount/limitationCount`。旧明文归档可由 SQL 从公开 `coverage` JSON 数字提取（不返回正文）；`encrypted_v1` 归档的 `coverage` payload 为密文，列表**不解密 payload、不选择任何 `*_ciphertext`**，所以只返回 `coverage:{status}`，四个计数全部省略。客户端不得把缺失计数当作0，应显示“计数需查看详情”或“不可用”。完整计数、gap/limitations 文本、结论/问题/证据仍由对应 `GET .../deep-checks/{checkId}` 详情在成功解密后提供；无对应钥匙时加密详情返回 `503 storage_unavailable`。
- 列表跨修订、对象、资源版本返回全部历史归档，不按当前修订过滤。每条 `revision/objectIndex/resourceVersion` 是创建时快照，旧修订归档不能被标为当前建议或当前结果；前端应按当前任务修订区分“历史第 N 版/对象”。
- 只返回已归档的终态检查，不返回任何未归档失败、原始事件或进行中请求。查看详情不会改变归档；列表本身不更新任何状态。

分页：

- 仅允许可选 `limit`、`cursor`，无状态/修订/对象等过滤参数。空查询合法，默认第一页 `limit=20`；`limit` 必须为规范十进制1..100，拒绝0、01、101、负数、空值和非数字。
- 排序固定 `createdAt DESC, checkId DESC`，同一时间也有确定顺序；使用不透明 base64url keyset cursor，下一页严格接续，不重不漏。复用上一页 `nextCursor` 原值；空、畸形、截断、重复、未知/重复查询参数拒绝。处理器返回 `400 invalid_input`，访问策略可能先在处理器前返回 `403 permission_denied`。
- 无需新迁移：使用 `filing_task_deep_checks_task_order(task_id,created_at DESC,id DESC)` 既有索引及明文列；真实 PostgreSQL 测试验证混合修订/对象、明文计数与加密归档仅状态摘要。

## 3. 生成、授权与出站协议

1. 复用平台现有任务生成流程：按任务固定 `resourceVersion` 请求助手 guides，生成当前对象填写值与导出请求（`formFormat='doc+docx'`），调用助手 `/v1/documents/export`，仍使用固定源、服务令牌、禁重定向/无 Cookie、响应临时文件 ≤64 MiB。
2. 仅解包固定两份 DOCX：`1_网络安全等级保护备案表.docx`、`2_信息系统安全等级保护定级报告.docx`。每件必须非空、≤20 MiB、声明的未压缩大小一致且为含必要 OPC 成员的 ZIP/DOCX；只接受固定名称与可选被忽略的 `1_网络安全等级保护备案表.doc`，未知成员、重复项、超限或伪容器均 `502 assistant_failed`。DOC 字节不送审、不提取、不持久化。
3. 审核出站为固定 `POST /v1/audits`、`Accept: application/x-ndjson`、`X-Reviewer-Platform: v1`、Bearer 服务令牌、固定源、禁重定向、无 Cookie。manifest 仅含 `reviewProfile='comprehensive'`、`level=0`、`authorizeText=false`、`authorizeImages=false` 与实际附件元数据（`deep-filing-form/filing_form`、`deep-classification-report/classification_report`）。
4. **草稿不是正式案件**：不查询也不编造案件等级、单位名录、历史编号、目录或既往回执。`level=0` 是审核协议接受的未知等级，不触发一级数据抑制；不发送 `unit/directory/previous/resumeKey`，审核服务按未绑定单位处理并将限制反映在覆盖/limitations。未把草稿填写值伪造成官方单位或监管数据。
5. 授权标志明确为 false：无论审核部署是否启用文本/图像模型，本次都只允许本地规则，不调用任何外部模型。若回传 `usage/catalogFailure`、未知事件、`mode!='local'` 或 `calls!=0`，一律拒绝而非当作模型结论。

## 4. NDJSON 验收与安全投影

响应必须为 HTTP 200 且媒体类型 `application/x-ndjson`。逐事件读取总流上限 **64 MiB**，超出即拒绝，不截断后发布；不保留原始 NDJSON、模型消息、推理过程、token 用量或提示词。终态前仅接受 version=1 的 `progress`（stage 非空、total>=0）、`initial`（coverage.status 非空）及唯一终止的 `result`；`error` 事件视为失败。终态后任何事件/重复终态/尾随畸形均失败。

终态必须同时含 coverage 与 comprehensive，二者 status 仅接受 `complete/partial`；无模型本地模式、`calls=0`。平台 status 仅当两者均 complete 且无 gaps、无 limitations 才为 `complete`，否则为 `partial`。`reviewed` 为已执行综合核验明细数，`unresolved` 为其中未解决数；`gaps` 与 `limitations` 明示未完成范围。

**只持久化并返回白名单投影**：

```json
{
  "checkId": "uuid",
  "kind": "deep_check",
  "taskId": "uuid",
  "revision": 1,
  "objectIndex": 0,
  "resourceVersion": "...",
  "inputDigest": "64位小写sha256",
  "resultDigest": "64位小写sha256",
  "status": "complete|partial",
  "coverage": {
    "status": "complete|partial",
    "gaps": [{"kind?": "...", "reason": "...", "attachmentId?": "...", "fileName?": "...", "scopeId?": "...", "location?": "..."}],
    "limitations": ["..."],
    "reviewed": 0,
    "unresolved": 0,
    "materialNotice?": "..."
  },
  "conclusions": [{
    "id": "...", "domain?": "...", "domainLabel?": "...", "title": "...", "conclusion": "...", "reason?": "...", "change?": "...",
    "ruleIds?": ["..."], "sources?": ["..."], "evidence": [Evidence]
  }],
  "issues": [{
    "issueId": "...", "ruleId?": "...", "code?": "...", "field?": "...", "subject?": "...", "place?": "...", "kind": "...", "status": "...", "message": "...", "source": "...",
    "expected?": "...", "actual?": "...", "wrong?": "...", "correct?": "...", "evidence": [Evidence]
  }],
  "createdAt": "ISO8601"
}
```

Evidence 白名单：`attachmentId?,fileName?,scopeId?,location?,quote?,kind?,highlightSnippet?,anchorRole?,visualRegionId?,wordAnchor?:{paragraph?,table?,row?,column?,tableIndex?,rawRow?,rawCol?}`。仅本次固定 DOCX 的公开定位/引文，不含 PDF 原始锚点、审核内部 verificationStatus/previewText。

结论仅来自审核最终已发布 `coverage.conclusions`；问题仅来自最终公开 `issues`；覆盖只投影 status/gaps/limitations/reviewed/unresolved/materialNotice。审核内部的 `comprehensive.items`（含 pending 未发布疑点）、`relationWindows`、`checks`、`ruleExecutions`、`executiveSummary`、`usage`、`catalogFailures`、原始模型输出及内部发布/定位键全部在解码时丢弃，不落库、不返回。

安全投影规范化后上限：结论 ≤500、问题 ≤2000、缺口 ≤500、每条证据最多32项、序列化结果 ≤8 MiB；超出或必填 id/消息/类型不符均 `502 reviewer_failed`，不截断成看似完整的结果。

## 5. 错误码与失败语义

| HTTP | code | 场景 |
|---|---|---|
| 400 | `invalid_input` | JSON/字段/对象越界/草稿无法生成；不调用审核 |
| 401/403 | 既有认证权限错误 | 非运营者、无单位等 |
| 404 | `not_found` | 任务或检查不存在、跨账号/单位/任务 |
| 409 | `revision_conflict` | 预期修订不是当前修订；附既有公开字段 |
| 409 | `quota_exceeded` | 每任务自查记录达到100；`dimension='deep_checks',limit=100`，四个顶层字段与既有配额相同，不返回用量 |
| 409 | `resource_version_mismatch` | 固定资源版本已变化/不一致，沿用既有错误；不外送新版本 |
| 502 | `assistant_failed` | 助手异常协议、无效/超限/损坏压缩包等 |
| 502 | `reviewer_failed` | 审核异常协议/上游4xx等、无效/超限NDJSON、非法事件、错误授权模式或非法终态 |
| 503 | `assistant_unavailable` / `reviewer_unavailable` | 未配置、网络失败、审核429/5xx等暂时不可用 |
| 504 | `assistant_timeout` / `reviewer_timeout` | 导出或审核超时 |
| 503 | `storage_unavailable` | 数据库读写失败，不伪成功 |

每次 POST 整体操作时限 100 秒（覆盖导出与审核外部工作，低于平台 HTTP 写超时2分钟）；助手沿用45秒客户端限制，审核综合客户端100秒且整体上下文更早截止。综合审核有独立并发槽2，满时立即 `503 reviewer_unavailable` 不排队哄抢。审核响应逐事件解码且总字节有界，不无限读。

**只有通过完整协议验收的终态才归档**。任何提供方失败、超时、无效事件、部分传输中断、配额拒绝或存储失败都返回相应错误，不保存 `failed` 伪记录、不返回部分原始事件、不把部分结论标成 complete，也不把失败当通过。合法审核终态明确标 `partial` 时保存其公开投影并返回201；调用方必须展示缺口。

## 6. 配额、迁移与审计

- 迁移 `152_filing_task_deep_checks.sql` 新增 `filing_task_deep_checks`：`id,task_id,unit_id,owner_user_id,revision,object_index,resource_version,input_digest,result_digest,status,coverage,conclusions,issues,created_at`。归属复合外键、任务修订外键、摘要32字节、jsonb类型、status-coverage一致性约束；无原件/模型过程/提示词列。
- 同迁移仅扩展 `filing_task_audit` 动作允许 `deep_check` 及 `changed=false`，不改旧业务表或其数据。
- 每任务最多100条深度自查，采用既有 `quota_exceeded` 409 四字段格式新增 `dimension='deep_checks',limit=100`。处理前先做非权威容量预检，归档事务内锁任务行后权威计数并插入，任务行锁串行化并发归档；不改变任务修订锁语义。
- 拒绝不新增检查、jsonb、审计或修订；旧历史仍可读。没有删除/自动清理接口，达到上限需后续明确的保留策略，不自动删历史。其它元数据（预检/导出检查、任务请求/审计、导入记录等）仍有各自独立增长边界，100条只是本类自查上限。

## 7. 未验证项与残余风险

- 自动化使用 httptest 严格模拟审核 NDJSON 与真实 ZIP/DOCX 夹具，并以真实 PostgreSQL16 验证迁移、归档、审计、只读及配额；**未连接真实部署的助手+审核服务做端到端扫描**。真实生成文档的规则覆盖、误报/漏报及审核耗时需在联调/验收样本上核对。
- 默认无模型本地 comprehensive 通常会报告质量复核/跨章模型限制并成为 partial；它是有界的本地结论，不应当作完整无模型能力替代人工审核。未来若获准模型外发，必须另行设计任务级显式授权、预算、重试与模型事件存储，本次明确未开启。
- 证据引文来自最终公开审核结论，可能含草稿/生成文档中的必要原文片段；投影不返回完整正文或原始审核流。仍需沿用平台认证、数据库权限、传输/静态存储保护。
- 输入/结果摘要用于关联和一致性，不是签名或法律归档存证；没有外部时间戳、WORM 或防管理员改库能力。
- 历史列表的无数据库测试覆盖摘要白名单、可选计数、无正文泄漏、稳定游标、非法查询和归属；真实 PostgreSQL16 测试覆盖跨修订/对象混合快照、明文计数、加密归档0解密仅状态摘要、分页、详情仍完整及越权404。加密归档的列表计数在未新增非敏感摘要元数据前必然不可用，需前端明确展示；本轮不新增迁移、不解密、不改变摘要/审计/加密逻辑。

## 8. 已归档历史对比

同任务两份归档的只读问题集合对比见 [深度自查历史对比](FILING_TASK_DEEPCHECK_COMPARE.md)。对比只复用归档解密读取，不重新运行审核、不写归档/任务/草稿/审计/配额；按稳定issueId区分resolved/persisted/added/uncomparable，resolved不代表已核实改正，跨对象/修订/资源版本或partial覆盖均有明确限定，绝不作为通过证明。
