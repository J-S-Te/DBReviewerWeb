# 任务对象—正式办件最小关联（阶段5起点）

下文说明独立接口本身的行为。用户明确提交后，平台可将清单、对象和本次审核事件绑定，详见[正式办理与历史复用](FILING_FORMAL_ROUNDS.md)。

本功能仅记录平台填报任务对象与同单位既有正式`business_cases(kind='filing')`的显式关联。它是后续提交轮次、附件版本、补正/重提能力之前的**最小关联骨架**：不改正式提交/受理/审核状态，不生成正式案件、提交/受理回执或材料，不调用助手/审核/模型，仅写平台链接表。

## API

### `POST /api/operator/filing-assistant/tasks/{id}/formal-links`

严格JSON，仅允许字段：
- `objectIndex` 必填整数，0..1000000且必须小于当前任务内容的objects长度；不接受字符串/小数/负数。
- `filingId` 必填UUID，指向存在的`business_cases.kind='filing'`。
- `note` 可选字符串，仅用户注记，≤200 Unicode字符（非字节），不允许控制字符；省略存空串。注记不能用于更新已有link，响应按JSON安全输出。

无需query；带query/未知字段/畸形body返回400 `invalid_input`。任务路径UUID畸形沿用既有约定404。

只信任服务端会话`access.Principal`：账号ID=创建者/owner，`SubjectID`=单位UUID，`Subject`=当前单位名称。新建绑定时从数据库读取正式案件，要求`kind='filing'`且`organization_name`与可信`Subject`按PostgreSQL `COLLATE "C"`逐字符完全一致（不去空格、不做大小写折叠，不从body读取单位名）。正式案件不存在、错误kind、外单位、名称不完全一致全部404 `not_found`；缺可信Subject名称403；非运营者403/未登录401；跨账号/单位任务404。

策略：**每任务对象只保留一条当前link，不支持静默替换或覆盖**。
- 无现存本对象link：创建成功201，`X-Filing-Link-Created:true`。
- 本对象已有且`filingId`相同：幂等返回原link 200，`X-Filing-Link-Created:false`；不修改note、createdBy、createdAt或linkId；归档任务也可重复该已存在关联（无新写）。
- 本对象已有另一filing：409 `link_exists`，不写任何数据；不提供自动替换或DELETE接口，需后续明确产品设计再扩展。
- 任务已归档且该对象无链接或尝试不同filing：409 `task_archived`，不写。
- 同正式filing可被不同任务/对象显式关联；并发绑定同对象由任务行锁+数据库唯一约束串行化，同filing恰好一个201其余200原ID，不同filing只有一个成功其余409。

成功响应link固定公开字段：`linkId,taskId,objectIndex,filingId,systemName,organizationName,status,note,createdBy,createdAt`。`systemName/organizationName/status`是当前正式案件少量公开元数据，不是链接复制正文/审核意见。

### `GET /api/operator/filing-assistant/tasks/{id}/formal-links`

同账号同单位运营者只读；无query。返回`{items:[link...]}`，空为`items:[]`；每任务按objectIndex稳定排序，每对象最多一条。归档任务仍可查看历史链接。任务不存在/跨归属/畸形UUID统一404，不返回其他单位或其他账号业务。

列表/绑定响应只有上述10个字段；不返回正式案件审核意见、评审事件、附件、文件存储键、完整案件内容、提交轮次、材料版本、内部状态机信息，也不返回任务正文。`Cache-Control:no-store`、`X-Content-Type-Options:nosniff`。

## 持久化与独立性

迁移160 `filing_task_formal_links`：`id uuid PK`、`task_id,unit_id,owner_user_id`复合FK到`filing_tasks`、`object_index`、`filing_id`FK `business_cases(id)`、`note≤200且无控制字符`、`created_by uuid`、`created_at`。唯一约束`(task_id,unit_id,owner_user_id,object_index)`保证一个当前对象至多一条，`id`稳定用于幂等识别；不存正式正文/审核/附件/草稿内容。

- 写入仅INSERT链接表；所有校验仅SELECT任务/正式案件，绝不UPDATE/INSERT/DELETE业务案件、审核、附件、提交/受理审计或正式流程表。无模型/助手/审核出站。
- link独立于任务修订：任务保存/恢复/未来修订前进不会改变/删除link；任务归档只限制新绑定，历史link保留可读。无任务/正式案件删除时自动清link；正式案件状态、系统名甚至单位名变化不会删除历史link，GET读取当前正式公开名称/状态反映现状。历史绑定后单位名变更时不重新授权旧link，也不允许新绑定绕过精确Subject校验。
- 已有link的幂等重复在正式案件后来改名/改状态时仍按原filingId返回，不新建关联、不改注记。

## 错误码

| HTTP | code | 场景 |
|---|---|---|
| 201/200 | — | 新绑定/同filing幂等原link |
| 400 | invalid_input | query、额外/缺失字段、类型/范围/对象不存在、filingId非UUID、note非法 |
| 401/403 | authentication_required / permission_denied | 未登录/非运营者/缺可信Subject名称 |
| 404 | not_found | 任务或filing不存在、跨归属、错误kind、外单位/名称不完全一致/畸形任务UUID |
| 409 | task_archived | 归档任务新绑定 |
| 409 | link_exists | 同对象已关联另一正式件，拒绝静默覆盖 |
| 503 | storage_unavailable | 数据库/存储失败，固定通用消息，不回显内部细节 |

## 测试

内存fake与真实PostgreSQL16覆盖：创建字段/复合归属落库、同filing幂等200原link含不同note不覆盖、不同filing 409 link_exists不静默替换、同filing跨任务可关联、并发同filing恰好一201一200同ID、外单位/尾空格名称/错误kind/不存在404且不落link、跨账号/单位/匿名/非运营者/缺Subject权限、非法JSON字段/index/note/query、任务归档新绑定409、归档历史链接只读与幂等重复、草稿修订推进link ID/time/note不变、正式案件名称/状态变化历史link保留并反映当前元数据且不改正式表、助手调用计数为0、全量历史`-race`回归。

## 限制与尚未实现

- 这是最小关联骨架：**尚未绑定正式提交轮次、申请/批次ID、附件或文件版本、正式审核/补正意见、补正轮次、重提、撤回、受理/办结状态同步**；link的`filingId`只指案件ID，不表示某次提交由本平台任务草稿生成。
- `status`只是当前正式案件公开状态只读展示，不应当作本平台提交/受理回执或成功提交证据；不写正式审计/操作回执。
- 不提供替换、解除/删除、备注更新、历史link版本或转移归属；一对象仅一当前link且不可由客户端改createdAt。若后续需要多轮/多附件，应新增明确轮次/版本关联表而非覆盖此不可变历史。
- 正式案件单位归属依赖业务表既有`organization_name`与可信会话`Subject`精确一致；没有额外跨目录/历史改名映射。系统名/状态变化只读实时来自正式表。
- 不做批量关联、自动匹配、相似度推荐或AI关联；不新增正式流程权限。
