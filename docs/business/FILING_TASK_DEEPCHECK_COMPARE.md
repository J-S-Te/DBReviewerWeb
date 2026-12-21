# 深度自查历史对比（阶段 4，只读）

## 1. 目标与边界

`POST /api/operator/filing-assistant/tasks/{id}/deep-checks/compare` 对**同一任务的两份已归档深度自查**做公开问题集合差异比较，帮助同对象复查查看上次问题本次是否仍出现、消息是否变化及是否出现新ID。

- 仅同账号同单位运营者，URL无查询参数。
- 只读取两份归档（复用 `getDeepCheck` 解密路径）；任一归档跨任务/归属/不存在统一404，任一无法解密统一503 `storage_unavailable`，不返回部分对比。
- 纯内存比较：不写检查/任务/草稿/审计/配额/操作回执，不改归档密文；不调用助手、审核服务或模型。无operationId，可安全重试。
- 归档任务仍允许只读对比。
- **不是通过证明**：没有passed/approved/score；resolved只表示上次归档的issueId本次归档未见，不是已核实改正或关闭；空组、计数0、complete状态均不代表通过。

## 2. 请求

```json
{"baseCheckId":"uuid-上一次归档","currentCheckId":"uuid-本次归档"}
```

- 严格仅两个字段，均字符串合法UUID；忽略大小写后必须不同。缺项、额外字段、同ID、非法UUID、非JSON对象或非空query → `400 invalid_input`。
- `base/current`只是调用方指定比较顺序，不强制谁创建更早。响应返回规范化小写checkId，输入大写UUID可接受。
- 权限/错误：401 `authentication_required`；非运营者/策略拒绝403 `permission_denied`；任务不存在/非法任务ID/跨账号单位/任一check不存在或不属于该任务统一404 `not_found`；存储/解密失败503 `storage_unavailable`。无assistant/reviewer错误。

## 3. 成功响应

统一HTTP200，`Cache-Control:no-store`、`X-Content-Type-Options:nosniff`，精确19顶层字段：

```json
{
  "taskId": "uuid",
  "baseCheckId": "uuid-lower",
  "currentCheckId": "uuid-lower",
  "baseRevision": 1,
  "currentRevision": 2,
  "baseResourceVersion": "rv1-...",
  "currentResourceVersion": "rv1-...",
  "baseResultDigest": "原归档结果SHA-256 hex",
  "currentResultDigest": "原归档结果SHA-256 hex",
  "sameRevision": false,
  "sameResourceVersion": false,
  "sameObject": true,
  "baseObjectIndex": 0,
  "currentObjectIndex": 0,
  "coverage": { "base": { }, "current": { } },
  "issues": { "resolved": [], "persisted": [], "added": [], "uncomparable": [] },
  "counts": { "resolved": 0, "persisted": 0, "added": 0, "uncomparable": 0 },
  "qualifiers": { "resolvedMeaning": "...", "persistedMeaning": "...", "notPassProof": "...", "matchingRule": "..." },
  "limitations": []
}
```

- `sameRevision = base.revision==current.revision`；`sameResourceVersion`字符串相等；`sameObject = base.objectIndex==current.objectIndex`。始终返回三个布尔，不是嵌套对象。
- `base/currentResultDigest`为归档保存的结果摘要hex。

## 4. Coverage（完整公开coverage，不是仅计数）

`coverage.base/current`复用现有归档公开对象：

```json
{
  "status": "complete",
  "gaps": [{"kind":"material","reason":"未完成原因","attachmentId":"att-1","fileName":"报告.docx","scopeId":"scope-1","location":"附件一"}],
  "limitations": ["只核验归档导出内容"],
  "reviewed": 12,
  "unresolved": 3,
  "materialNotice": "公开材料说明"
}
```

`gaps/limitations`始终数组；`status`仅complete/partial表示执行覆盖完整度。不返回conclusions、reviewer原始输出、内部调用/模型信息、PDF原始锚点或任何未公开发布字段。

## 5. Issue公开对象

四组使用完整现有归档issue，不裁剪证据/定位/负面状态：

```json
{
  "issueId": "stable-id",
  "ruleId": "可选", "code": "可选", "field": "可选", "subject": "可选", "place": "可选",
  "kind": "问题类型", "status": "归档状态（负面仍原样保留）", "message": "当前归档消息",
  "source": "comprehensive",
  "expected": "可选", "actual": "可选", "wrong": "可选", "correct": "可选",
  "evidence": [{
    "attachmentId": "可选", "fileName": "可选", "scopeId": "可选", "location": "公开定位",
    "quote": "公开证据引文", "kind": "可选", "highlightSnippet": "可选",
    "anchorRole": "可选", "visualRegionId": "可选",
    "wordAnchor": {"paragraph": 1, "table": 0, "row": 2, "column": 3, "tableIndex": 0, "rawRow": 1, "rawCol": 2}
  }]
}
```

这些字段是现有GET深度自查已公开的投影，不含内部发布键/审核终端/模型调用内容。平台不生成新的证据或改写message/status。

## 6. 分组与精确配对规则

`issues`固定四组且始终数组：

### resolved

每项为完整base issue。条件：base该issueId非空（trim后）且在base唯一；current没有该ID；**current不存在missing-ID条目**。顺序按base原顺序。

只表示“上次归档有该稳定ID，本次归档未见”，可能因草稿改变、问题误报消失、规则/覆盖范围变化等；**不是已核实改正、关闭、合规或通过**。

### persisted

每项exact：

```json
{"issueId":"稳定ID","base":{完整公开issue},"current":{完整公开issue},"messageChanged":true}
```

条件：同一非空issueId在base/current各恰好出现一次且精确相等。顺序按base顺序。`messageChanged`仅严格比较`base.message != current.message`；即使message相同，status/evidence/actual等仍可能在base/current中不同，全部原样保留，不推断已修正。旧负面issue仍列persisted，不会因本次未列出/消息变轻而消失或变成resolved。

### added

每项为完整current issue。条件：current该ID非空且current唯一；base没有该ID；**base不存在missing-ID条目**。顺序按current原顺序。新增可能是草稿变化、规则口径变化或上次漏报，不等于确认新违规。

### uncomparable

每项exact：

```json
{"side":"base","reason":"duplicate_issue_id","issueId":"dup-id","issue":{完整公开issue}}
```

- `side`：`base`或`current`。
- `reason`：
  - `missing_issue_id`：该issue的issueId为空/全空白。外层`issueId`为空串，`issue`保留原完整对象（含原空/空白issueId）。
  - `duplicate_issue_id`：同一非空ID在任一份出现超过一次。该ID在**两份的所有occurrences**均归此类，即使另一份只出现一次或压根没有，也不猜配对/已消失。
  - `ambiguous_due_to_missing_issue_id`：单侧唯一有效ID在另一侧不存在，但另一侧存在missing-ID条目，无法排除该无ID条目就是同一问题；不能宣称resolved/added。
- 顺序先base原顺序，再current原顺序。

**边界：**唯一非空ID精确配对不受其他无关ID缺失/重复影响。例如base重复ID A不阻止唯一ID B与current B配对，也不阻止无关base-only C成为resolved（当current无missing-ID条目）。但current出现任一missing-ID条目时，base-only唯一ID不能安全断言resolved；base出现missing-ID条目时，current-only不能断言added。

### counts

`{resolved,persisted,added,uncomparable}`均为整数且精确等于对应数组长度。前三是确定的分类项数；`uncomparable`是未能安全分类的**occurrence条数**，同一重复ID的多个出现各计一次，不等同唯一问题实体数。空组不是通过；存在uncomparable时其他组仍是安全确定的结论。

## 7. 限定与展示

`qualifiers`固定包含：

- `resolvedMeaning`：`resolved 仅表示该 issueId 在上次归档中出现、本次归档中未见；不表示已核实改正或问题已关闭。`
- `persistedMeaning`：`persisted 仅表示同一稳定 issueId 在两次归档中均出现；messageChanged 仅比较 message 原文，其他字段与证据请查看 base/current。`
- `notPassProof`：`本对比只展示两份历史归档问题的集合差异，不是通过证明、验收结论或当前草稿的实时检查；空组或计数为零均不代表通过。`
- `matchingRule`：`仅按两份归档中非空且各自唯一的 issueId 精确配对；重复、缺失或无法安全配对的项归入 uncomparable，不推断为已修正、仍存在或新增。`

`limitations`为动态限定文本数组（可空但始终数组，不为null）：

- `sameObject=false`：明确提示两次检查对象序号不同，不能当作同一对象的修正结论。仍展示Issue分组供参考，不自动拒绝或改判。
- `sameRevision=false`：提示两归档修订不同，仅比较各自归档时的问题标识，不代表当前草稿。
- `sameResourceVersion=false`：提示版本不同，规则/提示口径可能变化，新增或消失不必然代表草稿变化。
- 任一份status=`partial`：提示覆盖不完整，问题未出现/减少不等于已核实改正或通过。
- `counts.uncomparable>0`：提示相关occurrences未计入resolved/persisted/added。

前端必须保留限定提示，不把resolved标为“已修正/已通过”，不忽略same*=false或partial。可把persisted称作“两次均出现（消息可能变化）”，added称作“本次新出现ID”，resolved称作“上次出现、本次未见（未核实改正）”。

## 8. 示例含义

- 同一对象两归档：base ID A负面旧消息，current同ID A仍负面但消息不同 → persisted，messageChanged=true，base/current完整保留负面status与新旧证据；不能当已整改。
- 上次负面的旧ID本次无该ID且current无missing-ID → resolved候选；仅表示没匹配到该ID，不是已核实消失原因或通过。
- 两份任何一侧出现重复ID或缺失ID → 相关occurrence进uncomparable；counts及limitations提示不完整，不能计算“整改率/通过率”。

## 9. 权限、只读与错误

- 固定access模式 `POST /api/operator/filing-assistant/tasks/{id}/deep-checks/compare`，仅运营者同账号单位；非运营者403、未登录401。
- 请求任务/检查跨归属或跨任务一律404，不泄露另一归档是否存在或其问题。
- 任一归档密文损坏/缺钥匙/旧明文模式冲突 → 统一503 `storage_unavailable`，不返回base单边结果、不泄露其他字段。
- 对比前后任务/修订/检查密文/审计/配额/请求计数均不变。

## 10. 测试与限制

- 无DB handler/pure tests：同ID同消息 persisted=false、同ID消息变化=true且保留base/current完整消息/status/证据、旧负面保持persisted、不同ID resolved/added、空组零counts、重复ID双方全部occurrences uncomparable、缺失空白ID及歧义不猜、无关唯一ID仍可配对、保留全部公开证据/wordAnchor、顶层19字段、resolved/added顺序、counts长度一致、same*矩阵（同/跨修订/资源/对象）、partial和跨对象限定、畸形/同ID/query/越权401/403/404/跨任务、归档任务可读、无写入/无外部服务。
- 真实 PostgreSQL16 启用加密：两份真实加密归档解密对比；跨修订/对象/版本same*与限定；缺失保护器503且无部分泄露；跨任务404；重复只读稳定，任务/修订/回执/审计/归档计数与密文不变。
- 本接口不计算实时草稿问题、不重新运行审核/模型、不给整改率/通过率、不持久化对比历史；每次由客户端传两份归档ID只读计算。

## 11. OpenAPI与文件

- OpenAPI **1.45.0**：路径、CompareInput、完整Coverage/Issue复用模式、Persisted/Uncomparable、Issues/Counts/Qualifiers/Compare结果。
- 生产实现：`internal/filingassistant/deep_check_compare.go`（纯内存比较）、`deep_check_compare_handler.go`（严格输入/归档读取）。
- 测试：`deep_check_compare_test.go`、`deep_check_compare_postgres_integration_test.go`。
