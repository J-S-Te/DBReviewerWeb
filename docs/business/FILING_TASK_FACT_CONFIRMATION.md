# 平台填报任务服务端权威统一事实确认（阶段 1C）

## 1. 目标与权威来源

`POST /api/operator/filing-assistant/tasks/{id}/facts/confirm` 让运营者对平台已保存草稿一次性确认一个统一事实值，由平台事务把同一分组的所有目标字段同步为同一值。它不替代正式审核或提交，不调用模型，不创建正式案件、预审、导出、深度自查、送审清单或提交回执。

事实分组、目标字段与字段校验规则只取助手当前任务固定 `resourceVersion` 的 guides（`GET /v1/guides`）；平台只保留 `guide.fact` 分组，不内嵌第二份 sameFacts 名单。当前助手发布的组为 `unit`、`object`、`level`、`informationLevel`、`serviceLevel`；若请求的 fact 未发布或组为空，明确 `400 unknown_fact`，不按名称猜字段、不静默忽略。

## 2. 请求与响应

`POST /tasks/{id}/facts/confirm`，仅同账号同单位运营者，URL 不允许任何查询参数。

```json
{
  "expectedRevision": 1,
  "operationId": "operator-action-001",
  "fact": "unit",
  "value": "新单位名称",
  "objectIndex": 0
}
```

- `expectedRevision`：必填正整数；新操作必须等于当前任务修订，过期返回 `409 revision_conflict`（公开 `currentRevision,updatedAt`）。
- `operationId`：既有规范1..128字符；与普通 save/restore/导入共用单位+操作者幂等域。
- `fact`：必填字符串，最多64字符，须匹配已发布 fact 标识；不去空白、不别名映射。
- `value`：必填原样字符串，最多10000字符且不含 NUL；不作 trim、大小写转换、全半角转换或自动纠正。空字符串仅在助手对该组每个字段本地校验均 valid=true 时才允许。
- `objectIndex`：可选非负整数。非 `unit` 事实省略时用 `content.selected`，提供时必须是现有对象零基下标；`unit` 事实全体同步、不按对象定位，客户端可省略或传合法非负下标（语法仍校验，定位被忽略）。
- 仅接受上述五个键；未知字段、缺失、类型错误、非 JSON 均 `400 invalid_input`。不回显输入值。

同步成功 **200 OK**，仅紧凑回执：

```json
{
  "taskId": "uuid",
  "revision": 2,
  "fact": "unit",
  "affectedFieldIds": ["form_cover_unit_name", "form_t1_01_unit_name", "report_sign_unit"]
}
```

- `affectedFieldIds` 是该 fact 在固定 guides 中的全部目标字段，按字典序排序；包含旧值已相同的目标，不表示每个字段都发生了值变化。
- `revision`：新修订为 N+1；内容无变化时为当前 N；原操作幂等重放时为该操作原始结果修订。
- 不返回完整任务内容、原值、`operationId` 或操作回执镜像。前端成功后重新 `GET /api/operator/filing-assistant/tasks/{id}` 读取已提交内容，不能只靠回执乐观假定保存内容，也不应因响应没带值而重试新操作号。

## 3. 分组校验与写入规则

1. 读取任务当前不可变快照并解密/规范化到内存；按任务固定 `resourceVersion` 读取 guides。
2. 提取 `guide.Fact==request.fact` 的全部字段；组空则 `unknown_fact`，不进入校验/存储。
3. 对组内每个字段逐个调用助手 `POST /v1/fields/validate`，请求仅 `{fieldId,value}`，带同一固定资源版本、服务令牌、无 Cookie/重定向。助手本地规则不调用文本/图像模型。
4. 只有组内**每个字段**都返回 `valid=true` 且字段标识对应才接受。任一 `valid=false` 返回 `400 invalid_fact_value`，不尝试修正成合法选项或裁剪值；前面的字段通过也不会写入。Warnings 不改变 `valid`，平台不展示/保存为错误。
5. 全部通过后，用同一**原始字符串**写目标：

| 目标字段 | 写入位置 |
|---|---|
| 字段标识匹配 `form_(cover|t1)_` 的共享前缀字段 | `content.shared[fieldId]`，只写一份。 |
| `fact="unit"` 组内非共享字段，例如 `report_sign_unit` | 写入**所有** `content.objects[i].values[fieldId]`，保证各对象报告落款一致。 |
| 其它 fact 的组内字段（object/level/informationLevel/serviceLevel 等） | 只写有效选定对象的 `content.objects[objectIndex].values[fieldId]`。 |

写入是对真实意图的整组同步：目标字段旧值彼此不同不返回冲突，会一起被覆盖为确认值；未选对象、未在组内的字段不受影响。不会自动改表六、张次、`_current`、任何其他对象或草稿标记。

**保留扩展状态：**复制 Shared 和每个对象 Values 的原始字符串映射，仅替换目标逻辑字段。`_pendingChecks`、`_wordDetails`、`_current`、其它字段的 `_chunk_*` 分片原值保留；若旧目标字段自身采用 `_chunk_<field>_N` 分片，只清除该目标字段旧分片后写新原值，不误删其它字段/保留状态分片。Sheets 及每个表六映射完全不修改。

## 4. 事务、幂等、无变化、摘要与加密

平台规范化为新 Content 后复用既有 `store.save` 事务、操作 advisory lock、修订行锁、操作回执、修订/审计配额与加密写入路径；没有新建并行修订写入事务。

- 新修订 `source="fact_confirm"`；`changeSummary` 固定为“确认统一事实”，不包含值、事实原文或助手校验原文。
- 底层请求与审计动作沿用既有 `save`（兼容数据库动作约束与回执结构），审计 `source="fact_confirm"`、`changed=true`（有增版）或 `changed=false`（无变化），基础/结果修订按现有语义，且不保存 value。
- 事实请求摘要采用独立 `action="fact_confirm"` 域，字段含任务、请求 expectedRevision、固定 source/summary、fact、`SHA-256(value)`、有效对象下标；不存明文值。既有 save/restore 指纹新增字段均 `omitempty`，其历史请求摘要字节/幂等行为不变。
- **同号同请求重放**：按原请求 expectedRevision/fact/value/有效对象下标计算相同摘要；store 在修订锁/配额前先查操作回执，成功操作即使之后任务推进仍返回原 `{taskId,revision}` 与相同 fact/affectedFieldIds，不新增修订、回执、审计。响应不包含可区分首次/重放的标记。
- **同号异请求**：同 operationId 不同 fact、不同原值、不同有效对象下标，或与普通 save/restore 等相同操作号碰撞，返回 `409 operation_conflict`；不覆盖原回执。注意校验失败/未知事实在进入保存事务前即拒绝，不消耗或登记操作号，修正后可用同号重试。
- **无变化**：规范化新内容摘要等于当前修订摘要时，不新增修订、不更新 `updatedAt`/`resourceVersion`；仅写自己的操作回执和 `changed=false` 元数据审计，返回当前 revision 与同组 affectedFieldIds。满修订配额时无变化确认仍允许。
- **配额**：需要新增修订且任务已有300修订时 `409 quota_exceeded`，`dimension="revisions",limit=300`；拒绝不写回执/审计/修订、不占号。
- **摘要**：`content_digest` 仍按新内容明文规范化计算，响应/审计不含正文。
- **加密兼容**：启用应用层加密时读取经既有解密门禁，构建内存新 Content，仍由 `insertRevision` 用新修订作用域写 `content_ciphertext`、清空旧 content；恢复/普通保存/导入采纳撤销共用相同路径。密文损坏、错误钥匙、作用域不匹配仍统一503，不退回明文。

## 5. 错误码与失败零写入

| HTTP | code | 场景 |
|---|---|---|
| 400 | `invalid_input` | JSON/缺项/额外键/非法 expectedRevision、operationId、fact、value或objectIndex；非unit对象越界；值过长/NUL。 |
| 400 | `unknown_fact` | 固定资源版本 guides 没有该 fact 或组为空；不调用字段校验。 |
| 400 | `invalid_fact_value` | 组内任一字段助手校验 `valid=false`；整批零写入，不回显原值/上游原文，不静默修正。 |
| 401/403 | 既有认证/权限错误 | 未登录、非运营者、缺少会话单位或访问策略拒绝。 |
| 404 | `not_found` | 任务不存在、非法任务 ID、跨账号/跨单位；不回显值或字段。 |
| 409 | `revision_conflict` | 新操作 expectedRevision 非当前；成功旧操作重放先返回原回执。 |
| 409 | `operation_conflict` | 同号不同事实请求，或与既有 save 等动作碰撞。 |
| 409 | `resource_version_mismatch` | 助手固定资源版本不一致；不降级新版本。 |
| 409 | `quota_exceeded` | 需要新增修订而达到每任务300上限。 |
| 502 | `assistant_failed` | guides/validate异常协议、字段标识不一致、valid=true却带errors或上游4xx/异常。 |
| 503 | `assistant_unavailable` / `storage_unavailable` | 助手未配置/网络失败/上游暂不可用；数据库或解密/加密处理失败。 |
| 504 | `assistant_timeout` | guides 或字段校验超时。 |

任何失败（畸形、未知事实、任一字段校验失败、提供方错误、冲突/校验超时、过期、配额、存储或解密错误）都不产生新修订/审计/操作回执，不部分写入共享或对象字段；不会消耗 operationId（已成功操作的同号异请求冲突除外）。错误消息固定且不包含 value 或助手返回的原始校验文本。

## 6. 权限与固定模式

access 新增固定 `POST /api/operator/filing-assistant/tasks/{id}/facts/confirm` 模式，仅运营者且会话账号/单位主体非空；任何 query 拒绝。任务归属、预检、导出、导入、深度自查、清单、配额与正式业务表均不被此端点主动修改。仅助手 `GET /v1/guides` 和 `POST /v1/fields/validate` 出站，均固定内网源、服务令牌、资源版本、无 Cookie/重定向；不调用助手模型、文本生成、图片、预审或审核端。

## 7. 验证与边界

- 无数据库测试覆盖 unit 全组写shared/所有对象、object/level/informationLevel/serviceLevel 只写选定对象、默认selected/显式对象、值前后空白原样保留、其它字段/表六/pending/wordDetails/chunks/current保留、逐字段校验、非法选项及后置字段失败整批拒绝、不占操作号、重试成功、未知事实、对象越界、提供方故障/超时/协议/版本不符、幂等重放、同号异内容、与save撞号、无变化、过期、配额、跨归属/匿名、不调用模型/导出/预审。
- 真实 PostgreSQL16 在加密启用下验证新修订加密写入/解密读取、source/changeSummary、审计动作save+source fact_confirm不含值、请求/审计JSON不含值、幂等重放不增数据、同号异内容冲突、无变化不增版且审计changed=false。
- 未连接真实运行中助手做端到端联调；测试用 httptest 模拟 guides fact 与 `/v1/fields/validate` 的合法/非法选项/错误协议。真实指南字段规则和完整分组来自助手当前版本，平台不复制其校验算法。
- 本接口只做显式确认与同组同步，不提供模型推断、部分字段确认、值改写建议或冲突合并；不同目标旧值会被统一覆盖，调用方应理解确认语义。条件联动/其他阶段仍未完成。
