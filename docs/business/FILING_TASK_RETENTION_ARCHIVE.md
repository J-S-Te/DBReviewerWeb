# 填报任务保留、可逆归档与恢复（审批默认）

## 1. 目标与安全边界

本轮只实现**到期统计报告 + 180天无活动任务的可逆归档 + 30天恢复窗口 + 归档写保护**。不执行不可逆删除：不删除任务、修订、导入原件、检查、深度自查、送审清单、审计或任何旧密文；不处理已过期归档（不延长窗口、不自动清空、不绕过过期错误）。

迁移 [155_filing_retention_archive.sql](../../migrations/155_filing_retention_archive.sql)：

- `filing_tasks.archived_at timestamptz NULL`；已有 `active` 行不重建，`archived_at` 自动为NULL、状态/正文/时间不变。
- 历史若已有 `status='archived'` 且无时间，迁移用该任务 `updated_at` 回填 `archived_at`，使恢复窗口可判定；保留原状态/更新时间。
- 约束 `filing_tasks_archived_at_status_check`：`active` 必须NULL；`archived` 必须非NULL。直接写不一致状态被数据库拒绝。
- 仅审计动作约束扩展专用 `archive`,`unarchive`；原先 `create/save/restore/extraction_apply/extraction_undo/deep_check/handoff` 全部保留兼容。请求动作约束不变；归档/恢复不创建修订或操作回执。

## 2. 保留规则常量（审批默认）

| 规则 | 默认阈值 | 本轮动作 |
|---|---:|---|
| 无活动任务进入归档 | 180天 | `--apply` 将满足条件的 `active` 任务改 `archived`，可恢复。 |
| 归档恢复窗口 | 30天 | 窗口内可显式恢复；超过只统计为已过期，不自动处理/删除。 |
| 导入/提取保留 | 90天 | 只统计 `filing_task_imports.created_at` 超过90天的数量，不删除原件/提取。 |
| 版本保留 | 180天 | 只统计 `filing_task_revisions.created_at` 超过180天的行数（含当前与历史版本），不删除/裁剪版本。 |
| 审计保留 | 1年（365天） | 只统计 `filing_task_audit.created_at` 超过365天的数量，不删除/改审计。 |

所有时长按UTC固定24小时天计算一次 `now`；同一事务所有阈值/统计共享该时刻。边界：

- 最新活动 `<= now-180天` 才进入待归档；恰好180天算到期，多1秒不归档。
- `archived_at >= now-30天` 仍在恢复窗口（恰好30天可恢复）；`archived_at < now-30天` 已过期（超过30天，哪怕1秒）。
- 导入 `created_at < now-90天`、版本 `< now-180天`、审计 `< now-365天` 才计入对应过期数；恰好阈值不计。

### 最新活动定义

```text
max(task.updated_at,
    max(revisions.created_at),
    max(imports.created_at),
    max(checks.created_at),
    max(deep_checks.created_at),
    max(handoffs.created_at))
```

- 只取该任务各来源最近创建/更新时间；无对应行时取0条。
- `filing_task_checks` 含预检与导出；深度自查/送审清单各自计入。
- **不把审计、查询、GET读取、任务列表等算作活动**；也不把请求回执/导入采纳应用表单独当作活动（采纳/撤销本身产生新修订，已由revisions计入）。
- 命令本轮的归档审计不更新 `updated_at`，不会改写原活动时间。
- **恢复是拥有者主动活动**：unarchive 将 `task.updated_at=now`（同时仅清 `archived_at`/status），因此刚恢复的旧内容任务不会在下一次保留扫描立即再次归档。恢复不新增修订或改正文/版本。

## 3. 管理命令

```bash
# 默认 dry-run：只读一致快照，仅输出统计
manager filing-retention

# 显式应用：仅归档满足条件的active任务
manager filing-retention --apply
```

- 可执行文件在部署中名为 `manager`（Go入口 `cmd/manager`）；环境变量沿用 `GRADE_BUSINESS_DSN`，命令先 `migrations.Verify`，目标库未就绪明确失败，不自动迁移。
- 默认无参数为dry-run；只有精确参数 `--apply` 才写。重复/未知参数如 `--apply --apply`、`--apply=true`、`--delete`、自定义 `--now` 均拒绝；没有删除/清理开关。
- 成功向stdout输出一行JSON（关闭HTML转义），失败不确认提交并返回错误；不打印数据库凭据、标题、正文或字段。

报告字段（camelCase JSON）：

```json
{
  "generatedAt": "2026-12-18T12:00:00Z",
  "mode": "dry_run",
  "tasksDueForArchive": 4,
  "archivedInRecoveryWindow": 1,
  "archivedPastRecoveryWindow": 1,
  "importsPast90Days": 1,
  "versionsPast180Days": 11,
  "auditsPast365Days": 1,
  "archivedThisRun": 0
}
```

- `mode`：`dry_run` 或 `apply`。
- `tasksDueForArchive`：应用前满足180天无活动的active任务数。
- `archivedInRecoveryWindow` / `archivedPastRecoveryWindow`：报告时归档任务的窗口内/已过期数。apply时包含本轮新归档（归档时间为now，在窗口内）；既有已过期不处理。
- `importsPast90Days` / `versionsPast180Days` / `auditsPast365Days`：到期统计，只读，不删除。
- `archivedThisRun`：本轮实际UPDATE成功的任务数；dry-run固定0。

### apply事务与审计

1. 读写事务内按固定 `now` 查询active且最新活动<=cutoff的候选，`SELECT ... FOR UPDATE OF t` 锁任务行，按id稳定顺序处理。
2. 每个任务 `UPDATE filing_tasks SET status='archived', archived_at=now WHERE id=$1 AND status='active' RETURNING ...`；不改标题、正文、修订、resourceVersion、updatedAt、旧检查/清单/密文。
3. 每个实际更新写一条最小审计：`action='archive'`、`source='retention_archive'`、`operation_id='retention.archive'`、`actor_user_id='00000000-0000-0000-0000-000000000000'`（系统维护主体，非普通运营者）、`base_revision=result_revision=当前修订`、`changed=true`、`resource_version=任务当前版本`。无标题、正文、字段值、答案、导入名称或提示词。
4. 统计归档窗口/过期/导入/版本/审计数后提交。失败整体回滚；不会留下状态改了但无审计的半归档。
5. 重复 `--apply`：已archived不满足`status='active'`，不UPDATE、不新增审计，幂等；已过期归档只计入过期数，不删除、不延长、不改变。并发维护命令/保存通过任务行锁串行化；dry-run只读不写。

## 4. 恢复 HTTP API

`POST /api/operator/filing-assistant/tasks/{id}/unarchive`

- 仅同账号同单位运营者；无查询参数；请求体必须严格空JSON对象 `{}`。不接受客户端时间、archivedAt、归属、修订或其他键。
- 任务不存在、非法ID、跨账号/单位统一404 `not_found`；不能泄露归档内容或状态。
- 当前非archived（通常active）→409 `task_not_archived`；不在已归档状态不写审计。
- 已归档且 `archived_at >= now-30天`（含恰好边界）→原子更新 `status='active', archived_at=NULL, updated_at=now`，写一条审计，HTTP200。
- 超过窗口（`archived_at < now-30天`）→409 `restore_window_expired`，不恢复、不写审计、不删除、不延长。没有管理员绕过参数/宽限期。
- 不要求/不修改expectedRevision，不新增操作回执；恢复不增修订、不改内容/摘要/resourceVersion/旧检查/清单/密文。

成功 HTTP200，响应精确4字段：

```json
{"taskId":"uuid","status":"active","archivedAt":null,"revision":2}
```

`revision`是当前修订号（不是新修订）。响应不发标题、正文、答案；`Cache-Control:no-store`、`X-Content-Type-Options:nosniff`。

恢复审计：`action='unarchive'`、`source='retention_unarchive'`、`operation_id='retention.unarchive'`、`actor_user_id=当前会话拥有者`、`base_revision=result_revision=当前修订`、`changed=true`、`resource_version=任务当前版本`。无标题/正文/值。迁移兼容所有历史审计动作。

任务列表/详情增加可选 `archivedAt`（仅archived时输出日期时间，active省略/null）；`status`继续为active/archived。归档任务仍出现在列表/详情/版本/历史GET中。

## 5. 归档只读写保护（已实现）

归档后读取与历史允许，写入在数据库任务行锁下统一返回 **409 `task_archived`**，不是仅在UI隐藏按钮：

| 写路径 | 保护位置 |
|---|---|
| 保存（含无变化保存）、事实确认（复用save） | save事务锁任务行，在expectedRevision/无变化/配额前检查status；无任何修订/回执/审计写入。 |
| 版本恢复 | restore事务锁内检查，拒绝新修订/回执/审计。 |
| 预检、导出检查创建 | createCheck事务锁任务行后检查，拒绝新检查记录。 |
| 导入创建（提取上传/归档原件） | createImport锁任务行后、配额与加密插入前检查。 |
| 导入采纳/撤销 | lockGenerationTask锁内检查，拒绝新修订/回执。 |
| 深度自查归档创建 | createDeepCheck锁内检查，拒绝新归档。 |
| 送审清单创建 | createHandoff锁内检查，拒绝新清单。 |
| 资源版本刷新 | refreshResourceVersion锁内检查，即使已最新/无变化也拒绝该维护写操作，不写资源刷新回执。 |

- 检查：无标题/正文写入；外部助手/审核调用若在到达持久化前发生，归档保护仍保证不记录任何新检查/修订；不声称避免外部调用成本。
- **幂等重放例外不是写入**：一个在归档前已成功的save/restore/刷新等，按原operationId+原请求重放仍返回其历史原回执并不新增任何行；这不绕过task_archived，也不更新内容。新的操作号/新写请求返回409 task_archived。拒绝在事务回滚后不消耗新操作号，恢复后可用同号重试。
- 读取任务、版本、检查/深度自查、导入摘要/原件、清单、引导只读计划保持允许；unarchive自身允许。
- 保护同时实现于PostgreSQL事务与内存测试存储；无DB测试验证九类写入口拒绝，真实PG16测试验证全部九类实际store写路径在任务行锁下失败且零写入、恢复后同操作号保存成功。

## 6. 错误码

| HTTP | code | 场景 |
|---|---|---|
| 400 | `invalid_input` | unarchive请求非空对象/额外字段/畸形/query |
| 401/403 | 既有认证/权限错误 | 未登录、非运营者、无单位 |
| 404 | `not_found` | 不存在、非法任务ID、跨归属；不泄露状态 |
| 409 | `task_not_archived` | unarchive当前任务不是已归档 |
| 409 | `restore_window_expired` | 超过30天恢复窗口；保持归档、不删除 |
| 409 | `task_archived` | 归档任务的保存/恢复修订/导入/检查/深度自查/清单/刷新等写入 |
| 503 | `storage_unavailable` | 持久化/存储错误，事务回滚 |

## 7. 测试与验证

- 真实 PostgreSQL16 隔离schema先执行真实1..154，种历史active/archived；Apply候选155后验证active所有字段原样NULL、archived用updated_at回填、列nullable、CHECK拒绝不一致、所有历史动作及新archive/unarchive可写。
- 真实PG固定now：六类活动来源（revisions/imports/checks/deep_checks/handoffs及task.updated_at）与新审计/请求不构成活动；180/30/90/180/365天严格边界报告；版本统计含当前/历史所有行；过期导入/版本/审计只统计。
- 真实PG apply：只归档到期active、不改标题/正文/旧密文/旧导入/修订/updatedAt、不删除任何行；审计仅系统元数据无敏感标题/正文/导入名；既有窗口内/已过期归档不改；重复apply幂等不新增审计；恢复刷新updatedAt后不会立即重归档。
- 真实PG unarchive：恰好30天成功、过期1秒restore_window_expired、未归档task_not_archived、跨归属404/匿名401/畸形请求不写；单条无正文审计、内容/摘要/修订/resourceVersion/回执不变；响应显式archivedAt:null。
- 真实PG九类写保护：save/restore/createCheck/createImport/createDeepCheck/createHandoff/refresh/applyImport/undoImport全部errTaskArchived且无新增行；读取正常；恢复后同操作号保存新修订成功。内存handler测试覆盖恢复窗口与保存/刷新HTTP 409 task_archived；CLI默认dry-run/仅--apply参数校验。

## 8. 限制与后续

- 本轮没有自动删除、清理、匿名化、压缩、对象存储生命周期或后台定时任务；到期导入/版本/审计仅报告，须后续审批独立清理实现。
- 过期归档不自动删除，也不能通过普通运营者HTTP恢复；后续如需管理员例外/导出销毁应有单独批准流程与审计。
- `/v1/resources`等外部读取不计入任务活动；旧检查/归档仍保留旧修订和资源版本；刷新资源版本在归档状态被拒，应先恢复。
- 归档审计系统actor为零UUID而非真实登录人，仅由维护命令写入。直接SQL绕过应用不在保护范围，数据库角色权限需单独最小化。
