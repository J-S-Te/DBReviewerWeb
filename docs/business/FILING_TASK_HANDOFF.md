# 送审清单冻结（阶段 5 后端）

下文说明独立接口本身的行为。用户明确提交后，平台可将清单、对象和本次审核事件绑定，详见[正式办理与历史复用](FILING_FORMAL_ROUNDS.md)。

## 1. 定位与保证

`POST /api/operator/filing-assistant/tasks/{id}/handoffs` 把当前已保存修订、所选对象的公开送审清单与最近一次同版本成功导出归档冻结；`GET .../handoffs/{handoffId}` 按同归属读取。它是**平台草稿的只读快照**：

- 不是正式提交、受理、备案、签章、审批或回执；`kind='handoff_manifest'`，无 `submitted/accepted/signed/sealed/approved` 状态或字段。
- 不创建/关联 `business_cases`、正式案件、预审或提交记录，不写回草稿，不改任务修订、更新时间、资源版本、导出/预检/深度自查或导入。
- 每次成功冻结仅新增不可变 `filing_task_handoffs` 行与一条最小元数据审计 `action='handoff',changed=false,base_revision=result_revision=查询修订,source='handoff_manifest',operation_id=handoffId`；不写幂等请求表、不占修订号。
- 只需已有导出归档；不调用助手、审核或模型。未配置助手、未做深度自查或未做预检都不阻止冻结（跳项导出可能此前需要预检，但本接口只要求最终存在的 export 归档）。

## 2. API

### POST `/api/operator/filing-assistant/tasks/{id}/handoffs`

请求 JSON 仅 `{expectedRevision:必填整数, objectIndex?:零基整数}`。省略对象取任务 `content.selected`；不接受 `exportCheckId/preflightId/operationId` 或客户端 manifest。空查询合法，非空查询400。

- 同步执行，成功 `201 Created` 返回完整 handoff 详情。
- 无 `operationId`、不幂等：每次成功 POST 都新建独立 `handoffId`，即使仍引用同一导出。相同导出重复冻结不会覆盖旧记录。
- `expectedRevision` 必须等于当前任务修订，否则 `409 revision_conflict`（公开 `currentRevision,updatedAt`）。
- 对象下标越界/请求非法 `400 invalid_input`；不自动回退到 `selected` 或其它对象。
- 自动选择同 `task_id+unit_id+owner_user_id+revision+object_index+resource_version` 且 `kind='export'` 的最近归档：`ORDER BY created_at DESC,id DESC LIMIT 1`。忽略预检、深度自查、其它修订、其它对象、其它资源版本的导出。
- 事务内重新锁任务核对当前修订/资源版本，再计数配额、选择最近导出、写 handoff 与审计；并发修订前移返回冲突，绝不把旧导出用于新修订。

### GET `/api/operator/filing-assistant/tasks/{id}/handoffs/{handoffId}`

同账号同单位且任务匹配才可读；不存在、非法 UUID、跨账号、跨单位、跨任务统一 `404 not_found`。无查询参数；返回200且与冻结成功同形。

冻结后任务修订前进、重新导出或再次冻结都不改变旧 handoff；它始终保留原修订、对象、导出检查号、摘要、manifest 与创建时间。不会从当前草稿或最新导出重算旧记录。

### 响应字段

```json
{
  "handoffId": "uuid",
  "kind": "handoff_manifest",
  "taskId": "uuid",
  "revision": 1,
  "objectIndex": 0,
  "resourceVersion": "...",
  "exportCheckId": "uuid",
  "inputDigest": "64位小写sha256",
  "resultDigest": "64位小写sha256",
  "manifest": {
    "contractVersion": "handoff.v1",
    "objectName": "教务系统",
    "confirmedLevel": "第三级",
    "materialCount": 2,
    "sheetCount": 2,
    "export": {
      "checkId": "uuid",
      "inputDigest": "64位小写sha256",
      "resultDigest": "64位小写sha256",
      "createdAt": "ISO8601"
    }
  },
  "createdAt": "ISO8601"
}
```

- `exportCheckId` 与被引用导出的检查号相同；`manifest.export.checkId` 也相同。
- `inputDigest` 是被引用导出的输入摘要（与被引用检查及 `manifest.export.inputDigest` 一致）。
- `resultDigest` 是冻结 `manifest` 规范JSON的 SHA-256；`manifest.export.resultDigest` 是原导出 ZIP 的结果摘要，两者用途不同。

#### manifest 公开最小快照

| 字段 | 类型/存在性 | 语义 |
|---|---|---|
| `contractVersion` | 必有 `handoff.v1` | 清单协议版本。 |
| `objectName` | 必有字符串，可为空 | 只从所选对象 `values.form_t2_01_system_name` 去空白后安全提取；缺值、超过200字符或含控制字符时为空串，不回退到正文/标题/其它对象。 |
| `confirmedLevel` | 可选，仅匹配时存在 | 依次查看所选对象保存值 `form_t3_03_level`、`report_conclusion_level`、`report_summary_level`：第一个非空值必须是完整 `第一级`至`第五级`才回显，否则省略；不推断、不回显任意其它文本。只是草稿已填写等级字符串，不表示官方或监管确认。 |
| `materialCount` | 必有整数 | 固定2：导出两份主材料 DOCX（备案表、定级报告）；不含兼容 `.doc`，也不是已提交材料计数。 |
| `sheetCount` | 必有整数 0..100 | 所选对象在查询修订中已保存的表六条目数量；只计数，不含任何表六键值正文。 |
| `export` | 必有对象 | 仅 `checkId,inputDigest,resultDigest,createdAt`，冻结被引用导出归档的公开标识、摘要与时间，不含 ZIP、ZIP文件名列表或引用导出报告/问题/跳过明细。 |

manifest 不包含字段值正文（对象名/等级是明确允许的公开例外）、单位名、共享字段、业务描述、表六单元格、DOCX/ZIP字节、提示词、模型过程、审核结论/证据/问题/定位、内部检查信息、提交/受理/签章/审批状态。实际生成ZIP另由导出归档表保存（迁移157），可按exportCheckId通过同归属 `GET /tasks/{id}/exports/{checkId}/download` 读取；handoff manifest仍只保留公开标识/摘要，不内嵌ZIP或文件列表，旧无ZIP导出下载明确不可用。

## 3. 错误

| HTTP | code | 场景 |
|---|---|---|
| 400 | `invalid_input` | 额外/畸形字段、非法 expectedRevision 或 objectIndex、非空查询、草稿无法解码 |
| 401/403 | 既有认证/权限错误 | 未登录、非运营者、无会话单位 |
| 404 | `not_found` | 任务/ handoff不存在、非法 UUID、跨账号/单位/任务 |
| 409 | `revision_conflict` | expectedRevision 不是当前修订，附公开 currentRevision/updatedAt |
| 409 | `export_required` | 当前 task/revision/object/resourceVersion 无匹配 export 归档；只有预检、深度自查、旧版本、旧对象、旧资源版本导出都不满足 |
| 409 | `resource_version_mismatch` | 任务资源版本在锁内与预期不一致的竞态，绝不复用旧版本导出 |
| 409 | `quota_exceeded` | 每任务100条冻结记录，`dimension='handoffs',limit=100`，仍是四字段最小错误 |
| 503 | `storage_unavailable` | 数据库读写失败，不伪成功 |

任何错误不新增 handoff 或审计、不占操作号、不改任务/导出。无需映射助手/审核提供方错误，因为冻结本身不调用它们。

## 4. 迁移、完整性与配额

迁移 `153_filing_task_handoffs.sql`：

- 新建 `filing_task_handoffs`：`id,task_id,unit_id,owner_user_id,revision,object_index,resource_version,export_check_id,input_digest,result_digest,manifest,created_at`。
- 复合归属外键 `(task_id,unit_id,owner_user_id)` 指向任务，`(task_id,revision)` 指向不可变修订；给 `filing_task_checks` 补 `UNIQUE(id,task_id,unit_id,owner_user_id)` 后，handoff 的 `(export_check_id,task_id,unit_id,owner_user_id)` 复合外键强制只能引用同归属导出检查。
- 摘要32字节、manifest必须object、`handoff.v1`与`manifest.export.checkId=export_check_id`形状约束、资源版本无控制字符、`(id,task_id,unit_id,owner_user_id)`唯一。表无原件/正文/提示词/提交状态列。
- 扩展 `filing_task_audit` 动作允许 `handoff` 且允许 `changed=false`，不修改其它业务表结构或数据。
- 每任务最多100条送审清单冻结记录，采用既有统一 `quota_exceeded` 409 四字段，新维度 `handoffs`。入口预检之外，权威计数在 `createHandoff` 锁任务行后插入前；并发冻结由任务行锁串行化。拒绝不留记录/审计，旧记录仍可读。无自动删除/清理接口，达到上限需后续明确保留策略。

## 5. 验证与剩余风险

自动化覆盖：无导出/仅预检/旧版本/错对象导出拒绝、正常冻结字段与摘要、最新导出选择、重复冻结独立记录、默认selected与显式对象、对象名缺失为空、等级封闭白名单、其它对象/正文不泄漏、修订前进旧handoff不可变、跨归属404、无提供方仍可冻结、配额入口与权威拒绝。真实 PostgreSQL16 验证迁移153、同归属复合外键、跨任务导出挂接被拒、GET/POST同形、旧记录不可变、JSONB公开快照、审计和 `business_cases/filing_prechecks` 行数不变、满额无残留。

残余边界：

- `handoff_manifest`不是数字签名、WORM存证或监管回执；摘要仅用于一致性关联，数据库管理员仍可改库。
- 清单对象名/等级为冻结草稿公开字段，可能与正式事实不一致；冻结不重新调用助手、不验证导出的 DOCX 内容仍可用或未被替换，只绑定不可变导出元数据摘要。实际送审材料和正式办理应在平台之外按监管流程完成。
- 无列表/搜索/下载接口；按`handoffId`逐个GET。无删除、撤回、过期或自动清理。冻结记录与审计/其它检查各自独立配额，非整体存储上限。
- 未运行真实前端端到端测试；前端由并行代理接入。本轮无需助手/审核真实服务，全部冻结/读取测试为本地或真实 PostgreSQL。
