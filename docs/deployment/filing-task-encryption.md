# 平台填报任务应用层信封加密（代码已实现，部署尚未启用）

## 1. 当前状态与安全边界

本功能代码已实现并验证，**默认关闭，尚未在任何部署环境启用，也未修改部署脚本或线上密钥/数据库**。未配置两个新环境变量时完全保持既有明文读写；不能把代码合并当作已启用保护。实际启用须待 KMS/受限密钥托管、备份恢复策略、维护窗口与负责人批准到位。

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

迁移 `154_filing_encryption_columns.sql` 为既有表兼容新增密文列与行级 `encryption` 标记（`plaintext` 或 `encrypted_v1`，默认 `plaintext`）。旧明文列保留但允许 NULL；约束保证加密行旧敏感列全为 NULL、密文列全不为 NULL，明文行相反。

| 表 | 加密的敏感列（存入对应 `*_ciphertext`） | 仍为明文的元数据/限制 |
|---|---|---|
| `filing_task_revisions` | `content` → `content_ciphertext` | `content_digest`（明文规范化摘要）、修订号、来源、`change_summary`、任务标题等仍明文。 |
| `filing_task_imports` | `original_bytes`、`extraction`、`proposal`、`counts` | 文件基名/摘要、材料类别、审核版本、状态、`resource_version` 等元数据仍明文；另存非敏感 `original_plaintext_size` 维持累计容量配额（加密行不读明文也能计数）。 |
| `filing_task_deep_checks` | `coverage`、`conclusions`、`issues` | 状态、摘要、修订/对象/资源版本、创建时间仍明文。 |
| `filing_task_handoffs` | `manifest` | 检查号、摘要、修订/对象/资源版本、创建时间仍明文。 |

**未纳入本轮最小敏感面**：`change_summary`、`filing_task_requests` 操作元数据、审计元数据、`filing_task_import_applications.proposal_ids/changes` 的 before/after 字段值、任务标题/文件名、检查报告中的其它元数据等仍未做应用层加密。导入 `before/after` 可能含业务字段值，属于后续加密范围；不能宣称全库无明文。

## 4. 密文封装与作用域

- 每个逻辑字段单独调用 `privacy.Protector.Encrypt`。为支持超过 Protector 单份 16 MiB 上限的 20 MiB DOCX 原件，`encryptProtectedBytes` 将明文切成 **4 MiB 块**，逐块用独立 RSA-OAEP/AES-GCM 信封封装，再以 `FHE1` 容器记录块数与每块密文长度；不截断。支持有界明文上限 20 MiB、最多16块、封装密文上限32 MiB。
- 每个分块的 AAD scope 基于稳定业务标识及字段名：修订 `taskID/revision/content`；导入 `taskID/revision/importID/{original_bytes|extraction|proposal|counts}`；深度自查 `taskID/revision/checkID/{coverage|conclusions|issues}`；handoff `taskID/revision/handoffID/manifest`，并包含块序号与总块数。
- 作用域绑定阻止跨任务、跨修订、跨导入/检查/清单、跨字段或跨块替换/重排。RSA 密钥不匹配、头损坏、GCM 标签失败、作用域不符、截断/多余字节、非法块长/总长均统一返回解密错误，不交付部分明文。
- 应用层加密失败/解密失败在现有 API 上统一 `503 storage_unavailable`，不新增明文降级分支；任何失败发生在事务写入/清空旧列前，事务回滚。
- 明文规范化摘要/幂等请求摘要算法不变：修订 `content_digest`、深度自查 `result_digest`、handoff `result_digest` 仍按明文规范结构计算；导出/导入原件 SHA-256 摘要也不变。
- 新写密文行：`id` 为让 scope 在插入前确定由平台生成 UUID（仍为标准随机 UUID，不改变 API）；新建/保存/恢复/采纳/撤销修订全部经统一 `insertRevision`。导入归档、深度自查、handoff 在写入前完成字段加密，旧敏感列置 NULL。
- 读取：任务当前/历史版本/恢复，列表与详情导入/原件下载/采纳/撤销，深度自查详情，handoff创建/详情等路径全部通过兼容明密文解密助手。只仍直接读取明文元数据的列表投影不读取旧敏感列；导入历史 `counts` 已解密后才返回。

## 5. 迁移与回填维护

1. 部署包含迁移154的新版本但保持两环境变量未设置：明文模式照常运行，新列默认 `plaintext`，旧数据不变。该迁移可单独先上线。
2. 密钥托管到位后，在同一维护窗口为 manager 配置两变量并执行 `encrypt-filing-data`。此子命令不自动运行于服务启动；服务启动只做密钥加载。命令同时需要现有 `GRADE_BUSINESS_DSN`，先 `migrations.Verify`，再调用 `filingassistant.EncryptStoredFilingData`。
3. 回填按表（revisions → imports → deep_checks → handoffs）分批，每批最多25行独立事务，`FOR UPDATE SKIP LOCKED` 跳过已加密行，已加密行零重复处理。命令只输出各表本次提交的行数，不输出记录ID/正文/密钥。
4. 批内先读取旧明文、核对修订内容摘要/导入原件SHA-256/深度自查结果摘要/handoff结果摘要，再将每个字段加密并**回读比较完整明文**，最后才在同一事务写密文、清空旧敏感列、设置 `encrypted_v1`（导入同时保存原始长度）。任一步失败整批回滚，旧明文保持，已提交前批保持密文；修复后重跑只处理剩余明文行。
5. 回填前/后 API 返回语义与原件字节一致（JSONB 规范空白/key顺序可能不同但 JSON 语义等价），摘要、幂等、恢复、采纳撤销、深度自查、清单历史均保持一致。运行中混合读写允许旧明文行与加密新行共存，但不应把长期混合状态当作完成。
6. 完成判据：命令成功、重复执行报告四项均为0，应用日志/接口/数据库密文列及合成标记检索无对应明文。备份、WAL、数据库临时文件仍可能保留加密前旧明文，需按批准的备份轮换/清理策略处理；本轮不自动清理备份。

## 6. 验证范围

- 单元：新环境变量缺省/仅一项/权限过宽/非法文件启动失败；有效RSA+索引加载；17 MiB超过单信封上限完整分块不截断；错误RSA、无钥匙、篡改/截断、错字段/行/修订scope统一失败且不泄明文。
- 真实 PostgreSQL16：加密模式下创建/保存/幂等重放/无变化保存/恢复/历史读取、导入创建/详情/历史计数/原件下载/采纳/撤销、深度自查、导出后清单冻结，均只写密文并解密得到一致结果；原始长度元数据保持导入配额。错误钥匙、无钥匙、各域密文翻转、跨修订密文替换返回统一503，不新建修订。
- 回填：旧明文库在回填前可读；回填计数与幂等第二次全零；各表加密行旧列NULL/密文非NULL；回填前后API JSON语义与原件字节一致、摘要不变；故意使摘要校验失败保留旧明文且无半更新，修正后重跑完成。
- 默认无密钥真实数据库全历史回归仍通过。未在真实生产/KMS/HSM上跑性能、长期维护命令超时或大库容量；未做密钥轮换/恢复演练。

## 7. 启用前仍需完成（未完成事项）

- **生产启用前需 KMS/受限密钥托管、分环境密钥生成与备份、访问审计、维护窗口和 DBA/负责人批准**。本工作未部署启用，未创建生产密钥。
- **无密钥轮换/多版本重加密操作**：Protector 头部携带公钥指纹，但本功能没有旧钥解密+新钥重加密的轮换子命令或双钥读取；更换钥匙需另行设计与演练。丢失 RSA 私钥/索引文件将不可恢复相关密文。
- 未覆盖字段见第3节：特别是导入 before/after `changes`、候选ID、change_summary 等仍明文；备份/WAL历史明文需单独治理。
- 无数据库端密钥校验登记（不同于旧个人号码加密的激活记录）；部署必须确保所有实例使用同一有效钥匙集合并先回填/灰度核对。没有自动回填启动、自动清理、HSM 集成或性能基准。
