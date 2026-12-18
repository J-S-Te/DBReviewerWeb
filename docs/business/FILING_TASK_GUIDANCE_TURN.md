# 平台填报任务只读引导计划（阶段 3）

## 1. 目标与边界

`POST /api/operator/filing-assistant/tasks/{id}/guidance/turn` 让运营者工作台根据**已提交的任务修订**向平台配置的助手请求确定性访谈问题计划。助手 `POST /v1/guidance/turn` 只按当前固定资源版本的 guides/guidance prompts 对状态分类，不调用模型、不访问文件、不写库。平台此接口同样严格只读：

- 仅同账号同单位运营者，无查询参数。
- 请求只允许 `{expectedRevision, objectIndex?}`；不接受客户端 values、answers、deferred、step、字段目录或规则。
- 从已提交修订读取并可选解密任务；正式 values 与未确认访谈草稿严格分离。
- 不保存问题/答案、不增修订、不写操作回执/审计、不改变 updatedAt、不解密以外不修改任务，不创建正式案件、预审、导出、提交或审核。
- 任务固定旧 `resourceVersion` 调助手；若助手返回版本不匹配，映射平台 `409 resource_version_mismatch`，提示用户显式刷新资源版本；不自动改用最新版本。

## 2. 请求与成功响应

```json
{"expectedRevision":2,"objectIndex":0}
```

- `expectedRevision` 必填正整数且必须等于任务当前修订；过期 `409 revision_conflict`（公开 currentRevision/updatedAt）。无 operationId：接口纯只读，可安全重试。
- `objectIndex` 可选零基；省略使用 `content.selected`，提供时必须现有对象。非法/越界 `400 invalid_input`。

成功统一 **HTTP 200**，完整计划不分页、无游标，响应精确11个顶层字段：

```json
{
  "taskId": "uuid",
  "revision": 2,
  "objectIndex": 0,
  "contractVersion": "guidance-turn.v1",
  "guideVersion": "2026.5",
  "guidanceVersion": "2026.1",
  "resourceVersion": "rv1-任务固定版本",
  "questions": [ /* pending GuidanceQuestion */ ],
  "answered": [ /* answered GuidanceQuestion */ ],
  "deferred": [ /* deferred GuidanceQuestion */ ],
  "counts": { "applicable": 3, "pending": 1, "answered": 1, "deferred": 1, "urgent": 0, "required": 0, "optional": 1 }
}
```

`taskId/revision/objectIndex/resourceVersion` 是本次读取与调用使用的任务快照身份。没有 `state`、`guidanceState`、`answers` 回写字段，也没有“已通过/已完成”或百分比；问题/答案不会直接写入任务。

### GuidanceQuestion

| 字段 | 形状 | 说明 |
|---|---|---|
| questionId | 非空字符串 | 助手稳定问题标识；三组间唯一。 |
| fieldId | 当前固定 guides 字段标识 | 必须在该任务资源版本的 guides 中，三组间唯一。 |
| stage | 整数 `0..4` | 与前端 `stages` 下标一致：0业务介绍、1服务与访问、2云和移动、3承载数据、4影响分析，不是字符串。 |
| stageLabel | 非空字符串 | 当前发布引导标签。 |
| section | 字符串 | 当前 guide 栏目，可为空。 |
| prompt | 非空字符串 | 发布的问题文本，仅展示。 |
| reason | 枚举见下 | 助手分类原因。 |
| reasonMessage | 非空字符串 | 原因说明，仅展示。 |
| priority | 整数 | pending：1=urgent、2=required、3=optional；answered/deferred=0。 |
| required | boolean | 当前 guide 必填标记。 |
| factKey | 可选字符串 | 字段带 fact 时出现。 |
| options | 可选字符串数组 | 当前 guide 有选项时出现；仅供展示，不是平台已写值。 |
| codes | 可选字符串数组 | 当前 guide 提供时出现。 |
| state | `pending` / `answered` / `deferred` | 所在分区必须与状态一致。 |
| answered | boolean | 仅 answered 分区为 true。 |
| deferred | boolean | 仅 deferred 分区为 true。 |

`reason` 仅：`same_fact_conflict`、`answer_changed`、`basis_missing`（pending且priority=1）；`required_missing`（pending priority=2）；`optional_missing`（pending priority=3）；`answered`（answered组 priority=0、answered=true）；`deferred`（deferred组 priority=0、deferred=true）。

`questions` 只含 pending；`answered`、`deferred` 是助手基于正式值+草稿状态给出的互斥归档，同一 questionId/fieldId 三组内至多一次。平台保持助手返回顺序（pending 已按优先级排序），不改写问题或答案。

### GuidanceCounts

`applicable = len(questions)+len(answered)+len(deferred)`；`pending/answered/deferred` 分别为对应数组长度；`urgent/required/optional` 只统计 pending 中 priority=1/2/3 数量，三者和等于 pending。全为非负整数。

**空计划语义：** 某组为空数组表示该组无问题，不表示校验通过；三组全空且 counts全0可能仅表示当前固定 guides 没有可适用访谈字段。不要显示“已通过/所有字段完成”，也不能据此直接提交。

## 3. 从已提交修订提取正式 values

平台读取任务固定修订（加密任务经既有解密门禁），把当前上下文对齐工作台 `values` computed：

```
共享普通字段 → 当前选定对象普通字段 → 该对象当前表六普通字段
```

按上述顺序合并（后写覆盖同名），但最终只保留任务固定 `resourceVersion` guides 的字段白名单，排除：

- `_guidanceState`、`_correctionState` 等非目录元数据及 `_pendingChecks`、`_wordDetails`、`_current` 保留状态。
- 不在 guides 的旧字段/未知字段。
- 平台自动编号 `form_t[2-6]_index`、`form_t[2-6]_total`。
- 任何未确认回答：`_guidanceState.answers` 绝不合并入 `values`。

各分区普通值按平台既有逻辑字段解码（支持 `_chunk_*` 分片），包括共享字段与当前表六。当前表六下标安全解析该对象 `_current`（缺省0）；若该标记损坏，则不使用可能错表的表六值，并将草稿按不匹配忽略。共享、对象与当前表六其它字段原样保留，不由本接口修改。

`values` 只包含已提交修订里的正式值，包含 sameFacts 等条件判断需要的已确认字段（例如同事实涉及的其它字段），以便助手按当前固定 guides 评估适用性/冲突。表六问题使用选定对象当前表六的正式值，不会串用对象其它张次或其它对象。

## 4. 未确认访谈草稿的提取与安全忽略

`answers/deferred/answered` 仅来自所选对象 `values._guidanceState`（逻辑值可由分片还原）中有效版本1草稿。平台按前端 `guidanceState.ts` 语义严格验证，不执行任何内容、不把草稿当真值：

- 根为 JSON 对象，`version===1`（未知/字符串/损坏忽略）。
- `taskId` 精确等于当前任务；`objectIndex` 是整数且等于本次所选对象；`sheetIndex` 是整数且等于当前 `_current` 表次。
- `guideSignature` 必须等于使用当前任务固定资源版本 guides 重算的签名。签名覆盖 `fieldId,docType,section,validatorRule,showWhen,fact,contextFields,howToFill`（缺省归一、固定属性顺序，使用无HTML转义 JSON 与 UTF-16 码元 FNV-1a 混合），与前端 `guideSignature` 一致；选项、条件、字段说明、fact、context fields等变化使旧草稿失效。
- `step` 为整数且0..5；`answers/sources/basis/adopted/deferred` 均为对象，否则忽略。
- `answers`：每个键必须在当前 guides 白名单；值必须是非空（trim后）字符串；对应 `sources[id]`、`basis[id]` 必须是字符串。`sources/basis` 不得含 answers 之外的键。非法答案不裁剪、不采用。
- `adopted`：键在白名单、值为非空trim字符串且不得与answers重叠。它表示已人工采纳并清除草稿的字段，只作为正式值的标记；平台**不把 adopted 发送为 answers 或 answered**，正式值已在 `values` 中。
- `deferred`：键在白名单、不得与answers或adopted重叠；每项是对象，`reason` 严格为 `later` 或 `unclear`，`basis` 为字符串；非法整体忽略。

**整份或全空：** 只要任一项损坏/不匹配就整体按空，不采用其中任何 answers/deferred，不向客户端报错，也不破坏正式 `values`。缺失或空 `_guidanceState` 同样视为无草稿。旧任务没有该字段自然按空。只有整份有效时才构造：

- `answers`：有效草稿 answers 原字符串（不含 sources/basis/adopted/step）。
- `answered`：有效 answers 的键按字典序排序。没有独立 answered 字段；已采纳字段由正式 values 表示，不重复作为草稿回答。
- `deferred`：有效 deferred 的键按字典序排序（只传ID列表，不传reason/basis）。

发送给助手请求仅 `{values?,answers?,answered?,deferred?,objectIndex}`，空maps/数组省略，始终带实际objectIndex。不发送guides、prompt、规则、sources、basis、adopted、step、_pendingChecks等。平台不在本地用草稿推断问题，只调用助手固定版本确定性函数；助手在内部合并正式值与草稿以判断规则/适用性，但其响应仍只是计划。

## 5. 助手调用与响应契约

平台先以任务固定 `resourceVersion` 调 `GET /v1/guides` 获得当前固定版目录并校验草稿签名，再向固定内网源 `POST /v1/guidance/turn`（服务令牌、固定资源版本头、Accept JSON、无Cookie、无重定向）。不调用 `/v1/fields/assist`、OCR、模型、审核、导出、预检等。

平台对助手200响应进行严格白名单/边界验证后再包装返回：

- `contractVersion` 必须 `guidance-turn.v1`；`guideVersion/guidanceVersion` 非空且≤256、无NUL/CR/LF。
- `resourceVersion` 必须精确等于任务固定版本；`objectIndex` 必须存在且等于请求实际对象。
- `questions/answered/deferred` 必须为数组（空为`[]`），不能缺失/null。
- 每问题字段在固定 guides 白名单、标识唯一；stage0..4、非空标签/问题/原因说明、priority/reason/state/answered/deferred 按上表一致；factKey/options/codes类型与边界合法。
- counts所有值非负且精确等于三组实际长度及pending优先级统计。
- 未知顶层或问题字段、尾随JSON、超长/非法形状均协议错误，平台返回固定 `502 assistant_failed`，不透传助手返回的字段或原文。

助手上游状态：409 `resource_version_mismatch` →平台409同名错误（用户可调用 `refresh-resource-version`）；503→503 `assistant_unavailable`；504→504 `assistant_timeout`；其余5xx/429/异常状态或协议错误→502 `assistant_failed`。无专门模型/限流码：不调用模型；429按既有客户端归入502。

## 6. 错误与失败语义

| HTTP | code | 场景 |
|---|---|---|
| 400 | `invalid_input` | 畸形/缺项/额外字段/客户端values、answers、deferred注入/非法 expectedRevision或objectIndex/对象越界/非空查询 |
| 401/403 | 既有认证权限错误 | 未登录、非运营者、无单位等 |
| 404 | `not_found` | 任务不存在、非法ID、跨账号/单位；不调用助手 |
| 409 | `revision_conflict` | expectedRevision非当前；不调用助手 |
| 409 | `resource_version_mismatch` | 助手拒绝任务固定版本；不降级、不自动改任务版本 |
| 413 | `too_large` | 从已提交任务派生的助手请求超过1 MiB上限；不静默截断values/草稿、不调用模型、不写入。通常需缩减异常大的正式文本或拆分数据对象。 |
| 502 | `assistant_failed` | guides/guidance协议无效、响应不合约、上游5xx/429/异常；不回显原值或草稿 |
| 503 | `assistant_unavailable` / `storage_unavailable` | 助手未配置/不可达/暂不可用；任务解密/存储读取失败 |
| 504 | `assistant_timeout` | guides或guidance/turn超时 |

任何失败均不写任务；成功也不写。读取加密任务不改变密文/摘要/updatedAt。旧任务无此接口服务端兼容问题：只要求固定 guides 可读且助手能按该版本给出计划；若旧版本不再被助手接受，引导用户显式刷新资源版本，不能把旧草稿当已确认字段。

## 7. 验证与限制

- 无数据库测试使用 httptest 助手核对：固定版本/令牌/无Cookie请求、正式values仅共享+对象+当前表六白名单且排除自动/保留字段、分片解码、未确认answers不覆盖正式值、adopted不作为回答、answered排序派生、deferred键、默认selected与显式对象隔离、真实草稿签名与前端算法独立预期一致、多类损坏/版本/归属/表六/签名/重叠/类型错误整份安全忽略而正式values保留、严格输入/跨归属/匿名/过期、助手409版本与503/504/502状态、多类无效响应/计数/字段边界、空计划三空数组零counts、全程不写任务/回执/摘要。
- 真实 PostgreSQL16 加密任务：正常保存把有效草稿写入加密修订2，引导turn经解密读取提取正式值与草稿；验证响应身份、数据库修订/请求/审计计数不变、updatedAt与密文字节不变、任务内容/摘要不变。
- 未连接真实运行中助手端到端联调；用 httptest 模拟其响应及协议错误。平台签名算法由独立实际前端算法夹具核对，仍需以后前端/真实助手发布联合回归。
- 只读计划，不提供模型追问、答案采纳/暂缓/恢复、答写回、分页/增量游标或服务端缓存；每次返回固定快照完整计划，当前值/草稿更新需先保存新修订再调用。
- `_guidanceState` 只是草稿元数据，不保证答案有效；助手在计划中会给 answer_changed/basis_missing 等提示，工作台必须由运营者显式确认/保存。平台不会自动修正或采用。
