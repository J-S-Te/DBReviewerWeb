# 导出ZIP归档与只读下载（阶段5）

## 1. 目标

平台导出不再只归档检查元数据与摘要：助手实际生成并通过大小/摘要校验的ZIP原始字节会与导出检查在同一数据库事务中保存，可供同归属任务之后回查下载。生成时返回给客户端的流式ZIP与后续下载字节、原始大小及SHA-256完全一致；不是重新生成、不是仅返回摘要。

## 2. 迁移157与存储结构

迁移 `157_filing_export_archives.sql` 新增 `filing_task_export_archives`：

| 字段 | 说明 |
|---|---|
| `check_id` PK + `task_id,unit_id,owner_user_id` 复合FK | 引用同任务/单位/所有者的 `filing_task_checks`；只由平台导出创建，API只允许 `kind=export`读取。 |
| `archive_size bigint` | 原始ZIP字节数（加密时仍为解密后原始大小），1..64 MiB；用于Content-Length与任务总容量。 |
| `archive_digest bytea(32)` | 原始ZIP SHA-256，与检查 `result_digest` 及生成响应 `X-Filing-Result-Digest` 一致。 |
| `archive_bytes bytea` | 明文模式原始ZIP；加密模式必须NULL。 |
| `archive_ciphertext bytea` | 加密模式FHE1密文；明文模式必须NULL。 |
| `encryption text` | `plaintext` 或 `encrypted_v1`，默认plaintext。 |
| `created_at` | 归档创建时间。 |

CHECK约束保证明文行原字节长度=archive_size，密文行旧字节列为NULL且密文长度有界，与实际`encryption`一致。复合FK阻止跨任务/归属挂接。归档写入后**不可变**：触发器拒绝DELETE及UPDATE；唯一内部转换是加密回填将plaintext原字节转换为encrypted_v1密文并保留全部元数据。不存在应用层覆盖/删除归档ZIP的API。

旧导出历史记录没有ZIP字节，不回填、不伪造ZIP；迁移只新增空归档表，已有检查/清单/任务不改。

## 3. 导出写入原子性

`POST /api/operator/filing-assistant/tasks/{id}/exports`请求/成功响应格式、检查头及ZIP内容语义不变，但成功200现在表示“ZIP和检查均已原子归档”：

1. 沿用原固定修订/资源版本、取值/跳过预检校验，调用助手到平台本地临时文件（最多64MiB，完整收件并校验SHA-256）。
2. `createExportCheck`读取临时ZIP实际字节并再次核对SHA-256等于检查`resultDigest`。
3. PostgreSQL事务锁任务行、检查归档保护（归档任务409 `task_archived`），统计该任务已有导出归档`sum(archive_size)`；加上本次原始大小超过256MiB→409 `quota_exceeded`，`dimension="export_archive_bytes",limit=268435456`，在写检查/归档前拒绝。
4. 配置Protector时在事务内加密原始ZIP为FHE1密文；无钥匙时默认写原字节。加密失败返回503 `storage_unavailable`。
5. 同一事务插入`filing_task_checks`导出元数据与`filing_task_export_archives`ZIP行，再提交。任一步失败整体回滚：不留下检查、归档或操作痕迹，也不向客户端发送成功头/ZIP。
6. 只有提交成功后才写HTTP200与ZIP响应头，重置临时文件到开头并流式发送。生成ZIP、存储原始字节与后续下载为同一份内容，摘要均为`resultDigest`。临时文件关闭删除，不写磁盘缓存目录作为业务归档。

若提交已成功但客户端传输中断，归档仍保留，可按checkId重新下载；不会返回成功却无归档。历史检查数量、任务修订及既有配额规则不改；新增的是每任务导出归档原始字节总量上限256 MiB（不是密文长度）。没有单独新增导出检查条数上限，既有深/浅检查、handoff等配额保持。

## 4. 下载 API

### `GET /api/operator/filing-assistant/tasks/{id}/exports/{checkId}/download`

- 仅同账号同单位同任务运营者；无query/请求体。归档任务仍可只读下载历史ZIP。
- 仅当检查存在、属于该任务、`kind=export`且导出归档行存在才返回。其他kind、无检查、跨任务/归属、非法ID统一 `404 not_found`，不泄露存在性/类型。
- 同归属export检查存在但属于旧导出、没有归档ZIP字节 → `404 export_archive_unavailable`，固定文案，不伪下载、不回退重新生成。
- 存储/密文错误 → `503 storage_unavailable`：包括错误/缺失钥匙、密文翻转/截断、跨任务/跨检查scope替换、加密行形状异常、解密大小不等或SHA-256与归档/检查摘要不符；不返回部分明文、密文或ZIP。
- 纯只读：不改任务/修订/检查/归档/回执/审计/配额，不调用助手/审核/模型，不解密任务正文或重建ZIP，不写业务下载记录。

成功HTTP200：

| 响应头 | 值 |
|---|---|
| Content-Type | `application/zip` |
| Content-Disposition | 固定安全 `attachment; filename="DBFiling.zip"`，不使用用户输入或归档路径。 |
| Content-Length | 原始ZIP字节数（明文/加密均为原始大小）。 |
| Cache-Control | `no-store` |
| X-Content-Type-Options | `nosniff` |
| Accept-Ranges | `none` |
| X-Filing-Check-Id | 规范化检查UUID。 |
| X-Filing-Revision / X-Filing-Object-Index | 原导出绑定的修订与对象。 |
| X-Filing-Result-Digest | 原始ZIP SHA-256小写hex，与生成响应/存储/实际body一致。 |

Body为完整原始ZIP字节。**不支持HTTP Range/206/断点续传**；带Range请求不会返回错误部分字节，仍完整200且`Accept-Ranges:none`，Content-Range不设置。客户端重试完整GET。GCM完整校验后才向客户端写头/body。

## 5. 加密与回填

- 沿用同一`privacy.Protector`、FHE1 4MiB分块容器与信封，导出域使用独立上限64MiB原始ZIP/72MiB密文；不放宽既有其它域20MiB明文边界。
- scope：`filing-assistant/v1/exports/{taskID}/{checkID}/archive`，含块序号/总数；绑定任务与检查，密文不可跨归档替换。
- 明文模式无需钥匙；启用时`archive_bytes=NULL`、只存`archive_ciphertext`；旧明文导出可继续下载（即使配置了钥匙），新写默认按当前是否配置Protector决定。
- `manager encrypt-filing-data` / `EncryptStoredFilingData` 扩展`ExportArchives`计数，按批将迁移157后以plaintext写入且尚未回填的ZIP归档转密文：读取原字节，核对archive_size/SHA-256、加密、回读完整原字节核对，再通过受控触发器唯一允许转换更新清空旧bytes。失败整批回滚保留旧明文；可重入；历史无ZIP导出不生成假件。
- 已配置钥匙的新导出直接写最终密文，不需要回填。回填前后API下载字节一致。加密部署残余说明同步更新。

## 6. 错误码

| HTTP | code | 场景 |
|---|---|---|
| 200 | — | 导出成功已原子归档/下载完整ZIP |
| 400 | `invalid_input` | 下载带query或畸形请求；导出原输入边界 |
| 401/403 | 既有认证/权限错误 | 未登录、非运营者/缺单位 |
| 404 | `not_found` | 下载任务/检查不存在、非法ID、跨归属/任务、其它kind |
| 404 | `export_archive_unavailable` | 同归属历史export检查没有归档ZIP字节 |
| 409 | `quota_exceeded` | 导出新增归档使任务总量超256MiB；dimension=`export_archive_bytes`,limit=268435456；不写检查/归档/ZIP |
| 409 | `task_archived` / 既有导出冲突 | 归档任务禁止新导出等既有语义 |
| 503 | `storage_unavailable` | 导出归档加密/数据库失败；下载存储/解密/完整性失败，fail-closed |

## 7. 测试范围

- 无DB语义：真实导出ZIP成功后才可下载，字节/SHA与生成响应一致；安全头/Content-Length/no-store/nosniff；Range返回完整200；重复下载只读；独立归档不覆盖；旧元数据导出404 `export_archive_unavailable`，其他kind/不存在/越权404/401/403；归档任务仍可下载历史ZIP但新导出409；内存配额恰好达上限允许、超过/剩余不足拒绝且不写检查/归档/ZIP。
- 真实PostgreSQL16明文：成功导出原ZIP/原大小/摘要/plaintext行持久化，后续下载同字节同摘要；触发器拒绝UPDATE/DELETE；旧导出明确不可用；跨归属/任务/kind/不存在404；归档只读；注入归档插入故障整批回滚检查/归档/回执；任务配额边界409 `export_archive_bytes`不写。
- 真实PostgreSQL16启用加密：5MiB ZIP跨4MiB块边界仍完整一致；磁盘旧`archive_bytes` NULL、只存密文且无敏感ZIP标记；错误钥匙/缺钥匙503不泄漏；跨检查scope交换密文各自503；单字节密文篡改503，恢复原密文可下载。
- 加密回填：旧明文导出归档回填条目计数、幂等清零、前后下载字节一致；加密回填回归通过。
- 默认明文、加密、归档、导入、深度自查/对比、引导、事实等真实PG全量-race回归。

## 8. 限制

- 不支持Range/断点续传/条件请求/单独HEAD语义；总是完整200。
- 不为历史导出重新生成或回填ZIP，只明确unavailable；不提供归档删除/替换/压缩/转储API。
- 下载在内存中解密完整ZIP再返回，单件原始上限64MiB；每任务归档总量256MiB是原始ZIP字节总和，密文信封开销另占数据库空间，未承诺数据库物理占用等额。
- ZIP含任务生成内容，仍需传输TLS、访问鉴权、数据库/备份访问控制；`Cache-Control:no-store`只约束客户端/共享缓存，不自动清除中间代理或终端已保存文件。
- 没有ZIP文件杀毒/额外内容扫描；完整性使用归档SHA-256（不是数字签名/WORM）。数据库所有者仍可禁用触发器或直接改库，应用层加密仅保护指定敏感域且仍默认关闭。
- 导出操作本身仍按原计划不是幂等operationId接口，每次成功调用生成独立检查/归档；客户端重试可能新增独立归档并计配额。
