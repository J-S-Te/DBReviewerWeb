# 平台填报任务应用层信封加密（代码已实现，部署尚未启用）

## 1. 当前状态与安全边界

本功能代码已实现并验证，**默认关闭，尚未在任何部署环境启用，也未修改部署脚本或线上密钥/数据库**。未配置两个环境变量时完全保持既有明文读写；不能把代码合并当作已启用保护。实际启用须待 KMS/受限密钥托管、备份恢复策略、维护窗口与负责人批准到位。

实现复用 `internal/privacy.Protector`：RSA-2048 OAEP-SHA-256 包裹每次独立 AES-256-GCM 数据密钥（随机 nonce）。填报域使用独立配置变量与独立密钥文件，不复用个人号码 PII 的 `GRADE_BUSINESS_PII_*` 配置。未自行设计密码算法、不把密钥写入日志/错误/数据库/响应。

## 2. 配置与启动失败语义

平台 `manager` 常规服务启动（`serve`）在任何数据库业务初始化/新建服务之前调用填报域加载器：

- `GRADE_FILING_ASSISTANT_ENCRYPTION_KEY_FILE`：RSA 私钥 PEM 文件，PKCS#8 或 PKCS#1，RSA-2048。
- `GRADE_FILING_ASSISTANT_ENCRYPTION_INDEX_FILE`：独立索引密钥文件，64 位十六进制（32 字节）。

沿用 `privacy.LoadProtectorFiles`：两文件必须是常规文件、仅当前运行账号可读（禁止 group/other 权限，例如 0600）、大小受限。

| 配置 | 行为 |
|---|---|
| 两者均未设置/空 | 默认明文模式，既有行为完全保留。 |
| 仅设置其中一个 | 加载返回错误，服务启动失败，不进入明文模式。 |
| 两文件缺失/不可读/权限过宽/非法 PEM/RSA 位数不符/非法索引 | 启动失败；错误只给安全分类，不含密钥原文。 |
| 两文件有效 | 通过 `WithEncryption` 注入 `Service`/PostgreSQL store；敏感写路径只写密文，读取加密行先验证再解密。 |

配置有效但钥匙与数据库中既有密文不匹配时，读取返回统一 `503 storage_unavailable`（固定安全文案），不会回退到任何遗留明文或新明文写入。有效钥匙首次配置到全明文库时，可在回填前混合读取旧明文，同时新写敏感行立即使用密文；建议维护窗口配置并执行回填。

## 3. 覆盖字段与兼容列

迁移 `154_filing_encryption_columns.sql` 与扩展迁移 `156_filing_encryption_extended_columns.sql` 为既有表兼容新增密文列与行级 `encryption` 标记（`plaintext` 或 `encrypted_v1`，默认 `plaintext`）。旧明文列保留但允许 NULL；最终加密行旧敏感列全为 NULL、密文列全不为 NULL，明文行相反。

| 表 | 加密的敏感列（存入对应 `*_ciphertext`） | 仍为明文的元数据/限制 |
|---|---|---|
| `filing_tasks`（迁移156） | `title` → `title_ciphertext`；任务行 `encryption` 仅描述标题。 | id、单位/所有者、状态、归档时间、当前修订号、`resource_version`、创建/更新时间等元数据。 |
| `filing_task_revisions` | `content` → `content_ciphertext`；`change_summary` → `change_summary_ciphertext`。两字段共用修订行 `encryption`，各自独立scope。 | `content_digest`（明文规范化摘要）、修订号/parent、actor、source、时间等。 |
| `filing_task_imports` | `original_bytes`、`extraction`、`proposal`、`counts` 与（迁移156）`file_name` → 各自密文列，共用导入行 `encryption`。 | `file_digest`、材料类别、审核版本、状态、`resource_version`/guide/mapping version、时间等；另存非敏感 `original_plaintext_size` 维持累计容量配额。 |
| `filing_task_import_applications`（迁移156） | `changes`（采纳前/后字段精确值及定位）→ `changes_ciphertext`；行 `encryption`。 | `proposal_ids`（候选ID数组）、operation_id、actor、修订号、撤销元数据、时间仍明文。 |
| `filing_task_deep_checks` | `coverage`、`conclusions`、`issues` | 状态、摘要、修订/对象/资源版本、创建时间仍明文。 |
| `filing_task_handoffs` | `manifest` | 检查号、摘要、修订/对象/资源版本、创建时间仍明文。 |
| `filing_task_export_archives`（迁移157） | 实际生成导出ZIP `archive_bytes` → `archive_ciphertext`；行 `encryption`。 | `archive_size`原始大小、`archive_digest`/check摘要、检查/任务/归属/修订/对象/时间等归档元数据仍明文。旧导出无ZIP不回填。 |

**仍未纳入应用层加密的残余明文**：

- `filing_task_requests` 操作元数据：action、operation_id、request_digest（请求摘要哈希，不改算法）、task/result revision、时间；不含正文。
- `filing_task_audit` 元数据：actor、action、operation_id、base/result/restore修订、changed、source、resource_version、时间；不含标题、正文、change_summary原文或changes前后值。
- 导入 `proposal_ids`、文件摘要、材料/版本元数据、撤销操作元数据；`changes` 密文已覆盖前后字段值。
- `filing_task_checks` 的检查报告/跳过项/各类摘要/版本时间等归档元数据（既有独立规则检查域，本轮未改）。
- 读取/请求摘要、内容摘要、结果摘要、原件摘要、resource/guide/mapping版本、计数长度元数据、大小/时间/状态/枚举、scope/encryption标记本身。
- 导入原件、提取候选等既有加密密文仍在备份/WAL/数据库页历史中可能留下加密前旧明文；应用层不清理备份/WAL。

因此不能宣称整个数据库无任何明文。加密能力覆盖任务标题、修订正文与变更摘要、导入原件/文件名/提取候选计数、采纳前后值、导出ZIP归档、深度自查投影及送审清单；规则报告、审计/操作/候选ID等元数据仍按最小化保存，需数据库访问控制与存储层保护。

## 4. 密文封装与作用域

- 每个逻辑字段单独调用 `privacy.Protector.Encrypt`。为支持超过 Protector 单份 16 MiB 上限的 20 MiB DOCX 原件，`encryptProtectedBytes` 将明文切成 **4 MiB 块**，逐块用独立 RSA-OAEP/AES-GCM 信封封装，再以 `FHE1` 容器记录块数与每块密文长度；不截断。既有领域支持有界明文上限20 MiB、最多16块、封装密文上限32 MiB；迁移157导出ZIP归档使用同一容器但独立有界上限64 MiB原始ZIP/72 MiB密文（仍最多16个4 MiB块），不放宽其它域限制。
- 每个分块的 AAD scope 基于稳定业务标识及字段名：任务 `taskID/title`；修订 `taskID/revision/content`、`taskID/revision/change_summary`；导入 `taskID/revision/importID/{original_bytes|extraction|proposal|counts|file_name}`；application `taskID/importID/applicationID/changes`；深度自查 `taskID/revision/checkID/{coverage|conclusions|issues}`；handoff `taskID/revision/handoffID/manifest`；导出ZIP归档 `taskID/checkID/archive`，并包含块序号与总块数。
- 作用域绑定阻止跨任务、跨修订、跨导入/申请/检查/清单、跨字段或跨块替换/重排。RSA钥匙不匹配、头损坏、GCM标签失败、作用域不符、截断/多余字节、非法块长/总长均统一返回解密错误，不交付部分明文。
- 应用层加密失败/解密失败在现有API上统一 `503 storage_unavailable`，不新增明文降级分支；任何失败发生在事务写入/清空旧列前，事务回滚。
- 明文规范化摘要/幂等请求摘要算法不变：修订 `content_digest`、深度自查/handoff `result_digest`、导入原件SHA-256、请求指纹仍按原明文/请求语义计算；加密随机nonce不改变这些摘要。
- 新写密文：新建任务在插入前生成标准随机UUID以确定title scope；修订由统一 `insertRevision` 同时加密正文与change_summary；导入新建同时加密文件名及所有既有域；采纳前生成application UUID以绑定changes scope；深度自查/handoff写入前完成字段加密，旧敏感列置NULL；导出ZIP与检查元数据同事务，按导出行encryption写原字节或密文，加密时archive_bytes为NULL，失败整事务回滚。
- 读取：任务列表/详情标题、版本列表/详情摘要与正文、恢复，导入列表/详情文件名及计数/原件下载、采纳/撤销，深度自查详情、handoff创建/详情、导出ZIP归档只读下载均兼容旧明文/新密文；导出下载验证原始大小/SHA-256，错钥匙/跨scope/篡改统一503；加密行任何字段缺失/错误钥匙/损坏统一503。

## 5. 迁移156升级兼容与回填维护

1. 部署包含迁移156但未配置两变量时，默认明文模式保留旧列值，新增密文列/标记为NULL/`plaintext`，不清空、不改摘要/配额/归档保护/历史功能。
2. **PR508旧已加密行的过渡状态**：迁移156不持有钥匙，不能把既有 `encrypted_v1` 修订的 `change_summary` 或导入的 `file_name` 自动转密文。迁移允许这些旧已加密行暂保留旧摘要/文件名为明文（仅该过渡分支），不会失败或丢数据。新代码对过渡行按fail-closed读取返回503；必须用原钥匙执行回填后才提供完整读取。旧未加密明文行在过渡期仍正常可读，新写行直接写全部最终密文。
3. 密钥托管到位后，为manager配置两变量执行 `encrypt-filing-data`；命令需 `GRADE_BUSINESS_DSN`，先 `migrations.Verify`，调用 `filingassistant.EncryptStoredFilingData`。
4. 回填按领域 `tasks → revisions → imports → applications → export_archives → deep_checks → handoffs`，每批最多25行独立事务、`FOR UPDATE SKIP LOCKED`。已最终加密行跳过，可重入；PR508过渡修订仅验证旧密文内容摘要后加密change_summary，过渡导入仅验证旧密文后加密file_name；导出归档只处理迁移157后已存在且以plaintext保存的ZIP，核对原始大小/SHA-256后加密回读，通过触发器唯一允许的plaintext→encrypted转换清空原字节；历史无ZIP导出不生成数据。
5. 批内先读取旧明文、核对既有修订内容摘要/导入原件SHA-256/深度自查结果摘要/handoff结果摘要，再加密每个字段并回读比较完整明文；最终在同一事务写密文、清空旧敏感列、设置 `encrypted_v1`。文本/JSON/文件名/changes前后值语义保留，不改变摘要/幂等/恢复结果。
6. 任一步失败整批回滚，保留该批旧明文（含change_summary/file_name/title/changes），无半加密；已提交的前批/前领域保持密文。修复错误钥匙/数据后重跑只处理剩余或过渡行。回填报告与 `manager encrypt-filing-data` 日志计数：`tasks,revisions,imports,applications,exportArchives,deepChecks,handoffs`，不含ID/明文/密文/钥匙。
7. 回填前/后API返回语义与原件字节一致（JSONB规范空白/key顺序可能不同但语义等价），标题、摘要、文件名、计数、changes撤销均一致。运行中混合读写允许旧明文行与新密文行共存，但不应把长期混合状态当作完成。
8. 完成判据：命令成功、再次执行报告七项均为0；日志/接口/数据库密文列及合成标记检索无对应明文；PR508过渡行已全部补齐。备份、WAL、数据库临时文件仍可能保留加密前旧明文，需按批准的备份轮换/清理策略处理；本轮不自动清理备份。

## 6. 验证范围

- 单元：环境变量缺省/仅一项/权限过宽/非法文件启动失败；有效RSA+索引加载；17 MiB完整分块；错误RSA/无钥匙/篡改/截断/错字段/错行/错修订scope统一失败且不泄明文。
- 真实 PostgreSQL16（加密默认启用测试实例）：标题创建/列表/详情；修订保存/幂等/无变化/恢复/版本列表与详情摘要及正文；导入新建/详情/历史文件名/计数/原件下载/采纳幂等重放/撤销重放；采纳application changes实存密文且undo解密恢复before；全部新写行旧明文列NULL、无敏感标记。
- 新增列失败边界：错误钥匙/缺钥匙使任务列表、详情、版本列表/详情、导入列表/详情/原件、撤销全部503且无写入/无明文泄漏；标题/摘要/文件名/application changes密文翻转、跨字段或跨修订scope替换均失败；篡改changes撤销失败不标记undone、不增修订，恢复正确密文后撤销成功。
- 回填：旧全明文库（含标题、修订摘要、导入文件名、application changes及有ZIP字节的导出归档）回填七项计数、幂等第二次全零、各表旧列NULL/密文非NULL、回填前后API语义、导出ZIP下载字节与原响应一致。旧明文+PR508过渡密文行：迁移允许、回填验证旧密文后补摘要/文件名、application changes加密后撤销成功。故意摘要不符使修订批失败，content与change_summary旧明文整批保留，修正后重跑只处理剩余行。
- 默认无密钥真实数据库全历史回归：归档/恢复、深度自查历史对比、引导只读、事实确认、刷新资源版本、导入等全部通过；未启用时旧列值照常保存。
- 未在真实生产/KMS/HSM上跑性能、长期维护命令超时或大库容量；未做密钥轮换/恢复演练。

## 7. 启用前仍需完成（未完成事项）

- **生产启用前需KMS/受限密钥托管、分环境密钥生成与备份、访问审计、维护窗口和DBA/负责人批准**。本工作未部署启用，未创建生产密钥。
- **无密钥轮换/多版本重加密操作**：更换钥匙需另行设计与演练。丢失RSA私钥/索引文件将不可恢复相关密文。
- 未覆盖字段见第3节：操作/审计/候选ID/检查元数据/摘要等仍明文；不能夸大全覆盖。备份/WAL历史明文需单独治理。
- 无数据库端密钥校验登记；部署必须确保所有实例使用同一有效钥匙集合并先回填/灰度核对。没有自动回填启动、自动清理、HSM集成或性能基准。
- API请求/响应结构未改变，OpenAPI版本不因迁移156/内部密文列升级；此前最新为1.45.0。
