# 旧任务刷新助手资源版本（迁移入口）

## 1. 背景与边界

助手发布新一轮 guidance 后 `resourceVersion` 会变化；既有平台任务仍固定旧版本，此时预检、导出、深度自查等版本约束接口会拒绝旧版本（`resource_version_mismatch`）。新增 `POST /api/operator/filing-assistant/tasks/{id}/refresh-resource-version` 把任务显式、原子地绑定到平台配置助手当前最新发布的版本，由新修订号区分旧结果。

- 仅同账号同单位运营者，无查询参数。
- 最新版本只由平台服务端自己的助手配置 `GET /v1/resources` 获取，不信任客户端传入的 resourceVersion、guides、URL或版本提示。
- 不调用文本/图像模型或审核服务，不生成新草稿内容，不创建正式案件/预审/提交。
- 不修改旧导出、预检、深度自查、handoff等归档的 `revision`/`resource_version`；它们保留为历史快照。

## 2. 请求与响应

```json
{"expectedRevision":1,"operationId":"refresh-resource-001"}
```

仅接受 `expectedRevision`（正整数）与 `operationId`（既有规范1..128字符）；额外字段/客户端版本/畸形均 `400 invalid_input`。

同步成功统一 **HTTP 200**，响应精确五字段：

```json
{
  "taskId": "uuid",
  "revision": 2,
  "previousResourceVersion": "rv1-旧...",
  "resourceVersion": "rv1-新...",
  "changed": true
}
```

| 场景 | revision | previousResourceVersion | resourceVersion | changed | 写入 |
|---|---|---|---|---|---|
| 助手最新版本不同 | 旧+1 | 刷新前版本 | 助手最新版本 | `true` | 同一内容新修订、更新任务当前修订/资源版本/updatedAt、操作回执、元数据审计。 |
| 任务当前版本已等于最新 | 当前 | 当前版本 | 当前版本 | `false` | **不增版、不写回执、不写审计、不刷新updatedAt**。 |
| 同号同请求重放原成功刷新 | 原结果修订 | 原刷新前版本 | 原刷新结果版本 | `true` | 不新增任何记录；即使任务之后推进或助手又更新，也返回原五字段结果。 |

成功或重放后前端应重新 `GET /tasks/{id}` 获取新任务详情。`changed=false` 可提示已是当前资源版本；不要将旧版本检查/结论重标为新版本。

## 3. 最新资源发现与验证

1. 平台通过既有固定源、服务令牌、无重定向/Cookie 的助手客户端调用 `GET /v1/resources`，不带旧任务版本头。仅解析公开 `resourceVersion`/`guideVersion`，不读取或保存资源模板/提示词正文。
2. `resourceVersion` 必须是助手协议 `^rv1-[0-9a-f]{64}$`；`guideVersion` 必须非空、≤256且无控制字符。无效响应/格式 → `502 assistant_failed`。
3. 以该最新版本调用 `GET /v1/guides`（`X-Assistant-Resource-Version` 为刚发现版本）确认该发布实际可读取、指南可解析。guides无效/协议异常 `502 assistant_failed`；资源和指南都只需助手服务，不调用字段/文档模型端点。
4. 若两次调用之间助手再次发布导致版本不一致，平台重新读取最新资源并重试，最多3轮，尽量得到同一相干快照，避免将不可避免的发布竞态暴露为旧任务409。3轮仍持续切换返回 `503 assistant_unavailable`，不把失败误报成功，也不修改任务。
5. 该接口不信任客户端版本，不会有 `409 resource_version_mismatch` 分支；助手不可用/超时/协议错误按502/503/504处理且零写入。

## 4. 新修订与事务语义

读取最新版本成功后进入专用事务（复用任务操作 advisory lock、任务行锁、修订配额、统一加密插入与审计）：

1. 先按 operationId 查既有回执：同请求（同taskID、同expectedRevision）重放原结果；同号不同请求或与save等其它动作撞号 → `409 operation_conflict`。
2. 新操作锁任务行并核对 `expectedRevision==current_revision`，过期 `409 revision_conflict`（公开 currentRevision/updatedAt）。
3. 若当前任务 `resource_version` 已等于最新：返回 changed=false，无任何写入，不登记操作号。
4. 否则核对每任务300修订配额；满额 `409 quota_exceeded`，`dimension=revisions,limit=300`，不占号。
5. 读取当前修订正文与既有 `content_digest`。明文模式保留原正文；加密模式先经既有作用域解密，再通过统一 `insertRevision` 以新修订号的作用域重新加密。内容字节/规范结构、所有字段、待核/wordDetails/分片、摘要值完全不变，不复用旧修订密文。
6. 插入新修订：`revision=旧+1,parent_revision=current,source=resource_refresh,change_summary=刷新助手资源版本`；同步更新任务 `current_revision`、`resource_version=最新`、`updated_at=clock_timestamp()`。
7. 写操作回执：数据库动作沿用既有 `save`（不扩展旧动作枚举/状态，请求摘要用独立 `resource_refresh` 域，仅含任务/请求基准/固定来源等，不包含助手最新版本，以便后续重放返回原结果）。
8. 写一条元数据审计：`action=save, source=resource_refresh, changed=true, base_revision=旧, result_revision=新, resource_version=最新版本`；不保存正文、密钥或模板提示词。审计/请求摘要不含内容原文。
9. 提交成功后返回五字段。任何助手/版本/并发/配额/存储/解密/加密失败事务回滚，不改变任务资源版本或生成半修订；助手/配额错误不消耗操作号，同号可修正后重试。

**并发**：任务行锁串行化刷新与保存/恢复等修订写入。两个使用相同 expectedRevision 的并发新操作只有一个成功；另一个等待后看到当前修订已推进返回 revision_conflict。已经是同版本且无需写的调用无副作用。

## 5. 旧结果与跨设备区分

刷新只改 tasks 当前绑定及新增同内容修订：

- 旧导出的 `filing_task_checks.kind=export`、旧深度自查、旧handoff保留原 revision 和旧 resource_version，文件、摘要、加密密文、创建时间不变；仍可按原 ID读取（但不会被重新标成新版本）。
- 刷新后新修订**不会复用旧版本导出**。例如新修订创建 handoff 时若只有旧修订/旧版本 export，返回 `409 export_required`；必须在新修订新版本下重新导出或重新深度自查。
- UI/运营者应使用新的 `currentRevision/resourceVersion`；旧检查/结论/清单以各自归档的 `revision/resourceVersion` 作为历史展示，不能当当前版本结果或通过证明。
- 旧资源版本接口的 mismatch 保护仍保留；刷新入口只是显式迁移任务绑定，不降低版本约束或静默回退。

## 6. 错误码

| HTTP | code | 场景 |
|---|---|---|
| 400 | `invalid_input` | 畸形/缺项/额外字段/客户端版本注入/非法operationId/非空查询 |
| 401/403 | 既有认证权限错误 | 未登录、非运营者、无单位等 |
| 404 | `not_found` | 任务不存在、非法ID、跨账号/单位；不调用助手 |
| 409 | `revision_conflict` | 新操作 expectedRevision 非当前；成功旧操作重放先返回原结果 |
| 409 | `operation_conflict` | 同号不同请求或与普通 save 等操作号碰撞 |
| 409 | `quota_exceeded` | 需要新修订且达到每任务300修订；changed=false不受影响 |
| 502 | `assistant_failed` | /v1/resources或/v1/guides无效响应、非法版本格式、guideVersion异常、无效guides/协议或上游失败 |
| 503 | `assistant_unavailable` / `storage_unavailable` | 助手未配置/不可达/上游暂不可用、热更新竞态重试耗尽；存储/加密处理失败 |
| 504 | `assistant_timeout` | /v1/resources或/v1/guides超时 |

此接口自身不返回 `409 resource_version_mismatch`。助手失败时不修改任务版本，不新建修订/回执/审计，不占号。

## 7. 权限与固定出站

access 新增固定 `POST /api/operator/filing-assistant/tasks/{id}/refresh-resource-version`，仅运营者且会话单位主体非空、任何 query 拒绝。助手客户端继续固定内网源/服务令牌/Accept JSON/无Cookie/无重定向/响应字节上限；只调用 `GET /v1/resources` 与 `GET /v1/guides`，不调用模型、审核或 exporters。

## 8. 验证与边界

- 无数据库测试：旧版本→最新成功、同版本起始/后续无写、已是300修订时无变化不误拒但需新修订配额拒绝、同内容/摘要/parent/source/summary、加密/扩展状态保留（由真实PG加密测试补）、幂等同请求重放原结果（助手后续再更新/任务已推进）、同号异expectedRevision冲突、过期、跨归属/匿名/不存在、畸形请求零provider、助手未配置/不可用/超时/协议/guides无效、资源格式非法、发布切换3轮重试绑定最新相干快照、持续不一致503零写。
- 真实 PostgreSQL16（启用信封加密）：刷新生成新密文修订、旧修订可解密、正文与摘要不变、仅新增回执/元数据审计且不含正文；旧导出/深度自查/handoff行与GET内容保持旧revision/RV不变、新修订不复用旧导出、新版本新导出可创建新handoff；重放/同号异请求/再次刷新/无变化均符合计数。
- 未连接真实运行中的助手做发布热切换端到端联调；使用 httptest 模拟 resources/guides、错误与版本竞态序列。实际生产发布需协调助手滚动窗口，不能以本接口替代发布验证。

## 9. 限制与部署注意

- 刷新只绑定最新 `resourceVersion`，不自动重新解释/迁移旧字段值、不自动预检/导出/深度自查，也不自动删除旧结果；发布新版本若改变字段映射/选项，需要运营者在新版本重新核对与生成。
- 不提供后台批量刷新所有旧任务；每个任务须显式操作并遵守其修订/归属/配额。无自动版本轮询或前端自动重试承诺。
- 重放原刷新结果依赖已保存的操作回执/审计元数据，不记录历史resourceVersion完整链；若未来更改审计保留策略需保持重放可查。
- 版本选择最终来自平台配置的助手当前发布；多助手副本必须发布一致版本，持续切换/灰度混版可能返回503让客户端稍后重试。
