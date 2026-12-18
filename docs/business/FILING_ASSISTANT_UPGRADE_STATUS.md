# 智能备案填报助手升级落地状态

更新日期：2026-12-18。本记录只陈述已提交、已部署和已测试的事实；未完成项不会记为已交付。

## 已上线版本

| 仓库 | 当前已部署提交 | 关联 PR |
|---|---|---|
| 平台 grade-business | `128c9fe` | #495–#505 |
| 填报助手 DBFiling_assistance | `7b611ac` | #13–#16 |
| 审核服务 DBFilingReviewer | `e1f59b3` | #21 |

内网入口为 `http://192.168.3.38:18444`。平台合并到内网 main 自动部署；助手由手动工作流按合并后的 main 提交号发布；审核端由内网 main 合并自动发布。已批准业务默认与实施顺序见 `FILING_ASSISTANT_DECISIONS.md`。

## 已落地能力

### 平台任务、修订与统一生成（阶段 1A/1B/1D）

- 任务、不可变修订、幂等、乐观并发、历史恢复、旧稿迁入与冲突处理：迁移 149、`internal/filingassistant`。
- 只允许同账号同单位访问；所有者与单位取平台会话，跨归属统一 404。
- 工作台默认平台保存，回执并重读到详情后才显示「已保存到平台」；冲突保留双方内容，可另存新版本。
- 助手 `GET /v1/resources` 发布资源版本；预检/导出由平台按固定修订生成填写值、表六顺序和自动张次，并归档检查/导出摘要（迁移150）；迁移157进一步把实际生成ZIP与导出检查原子持久化并支持同归属只读下载（旧无ZIP导出明确不可用），见 [导出ZIP归档](FILING_TASK_EXPORT_ARCHIVE.md)。

### 审核只读取证、候选预填与历史发现（阶段 2）

- 审核服务 `POST /v1/extractions`（`extraction.v1`/`docx_2025`）只读提取 12 类语义；助手 `extraction-proposals` 输出保守 ready/needs_review/unsupported 候选。
- 平台迁移 151 支持 DOCX 上传、审核/助手映射、候选、数据项表六选择、原子采纳、原件受保护下载及撤销冲突。
- 迁移 151 的导入列表与 `adoptionStatus`（never_applied/applied/undone）支持跨设备历史取件发现与只读过期保护。

### 访谈与补正草稿（阶段 3/5 部分）

- 规则访谈草稿以 `_guidanceState` 元数据随任务修订保存：答案、依据、暂缓、步骤绑定任务/对象/表六/引导签名；已答不重复问，可纠正、恢复暂缓、采纳后清理。
- 补正草稿以 `_correctionState` 保存：公开退回原文/事件时间、解析任务、完成快照、已带入差异、正式摘要；恢复时重新核实当前账号单位下正式案件与公开退回轮次，失效降级只读。
- 两者不写正式字段、不进预检/导出；无平台任务的本机旧模式保留。

### 深度自查、送审清单与容量边界（阶段 4/5 部分）

- 迁移 152 及 `POST/GET /tasks/{id}/deep-checks`：按固定修订生成双件，以 `comprehensive` 本地模式调用审核 `/v1/audits`，白名单投影覆盖/结论/问题/证据到独立归档；默认不授权模型，模型/usage 迹象拒绝。不创建正式案件、不改草稿，不把 complete/0 问题当通过。
- 迁移 153 及 `POST/GET /tasks/{id}/handoffs`：仅引用同任务/修订/对象/资源版本最近导出归档，冻结不可变公开清单（对象名、可确认等级、两材料、表六数量、摘要），不是提交/受理/签章/审批回执。
- 配额（409 `quota_exceeded`）：每账号同单位 100 任务、每任务 300 修订、30 次导入、200 MiB 累计原件；深度自查、送审清单各每任务 100 条；拒绝前不写入，幂等重放不受影响。
- 工作台提示本机离页保护副本为浏览器明文，支持显式清除当前账号 `platform-backup.*`，平台确认干净保存后自动清理。安全复核未发现新的 P0；应用层加密已实现可选能力（见部署说明），自动删除式保留清理仍未实现；已新增默认dry-run到期统计、安全可逆归档、30天恢复与归档写保护，见 [保留归档](FILING_TASK_RETENTION_ARCHIVE.md)。

## 验证证据

- 平台最新：Go 全量测试、`go vet`、`internal/filingassistant` 真实 PostgreSQL 16 `-race`（迁移 149–153、任务/检查/导入/采纳/撤销/深度自查/送审清单/配额）；前端 `pnpm typecheck`、504 项测试全部通过、`pnpm build`。
- 助手：`deploy/check.sh`、全量 Go 测试、`go vet`、Python 测试；资源版本与提取映射测试。
- 审核服务：全量 Go 测试、`go vet`、全量 `-race`；提取契约与旧 prepare/audits 回归。
- 每次部署已核对发布日志中的目标提交和成功标记、平台 `/readyz`；真实浏览器跨三服务的端到端业务验收仍待配合测试账号/样例执行。

## 尚未完成

1. 阶段 1C：服务端统一事实确认接口已实现（基于固定资源版本 guides 的 fact 分组，逐字段调用助手本地校验后原子同步；见 [事实确认](FILING_TASK_FACT_CONFIRMATION.md)）；更完整的条件模型及未发布事实类型仍待后续。
2. 阶段 2：异步取证作业/断点续传、历史授权来源选取、服务端筛选及保留清理。
3. 阶段 3：平台已接入任务已提交修订的只读服务端 `guidance/turn` 确定性提问计划（固定版本、正式值/草稿分离，见 [只读引导计划](FILING_TASK_GUIDANCE_TURN.md)）；跨端采纳/暂缓回写、正式退回模型解析与自然语言模型通道仍待后续。
4. 阶段 4：真实部署审核端端到端联调、异步任务/取消等仍待后续；服务端深度自查已归档历史的只读ID对比已实现（见 [深度自查历史对比](FILING_TASK_DEEPCHECK_COMPARE.md)），默认本地模式通常为 `partial`。
5. 阶段 5：正式办件/对象/提交轮次绑定、审核端公开结构化补正项、逐条响应、原办件重提与版本对照。
6. 安全 P1 残余：应用层信封加密代码已实现为可选能力（迁移154：任务正文、导入原件/提取候选/计数、深度自查与handoff投影；迁移156扩展：任务标题、修订change_summary、导入文件名、采纳/撤销before-after changes，支持分批及过渡行回填；迁移158增加DB级key-check，serve/显式初始化/回填前验证canary，缺钥/错钥/旧密文无check fail-closed），但默认关闭且尚未在部署环境启用；部署默认仍为明文存储。操作/审计/候选ID/检查元数据及摘要等仍明文，不宣称全库无明文；生产KMS/钥匙托管、轮换、启用迁移窗口及自动删除式保留清理尚未完成，详见 [加密部署说明](../deployment/filing-task-encryption.md)。保留规则目前只统计到期并安全归档无活动任务，不自动删除导入/版本/审计或过期归档，见 [保留归档](FILING_TASK_RETENTION_ARCHIVE.md)。

## 参考

- 批准默认与实施顺序：`FILING_ASSISTANT_DECISIONS.md`。
- 深度自查：`FILING_TASK_DEEP_SELFCHECK.md`；历史对比：`FILING_TASK_DEEPCHECK_COMPARE.md`；送审清单：`FILING_TASK_HANDOFF.md`；导入与配额：`FILING_TASK_IMPORTS.md`。
- 运营者填报说明：`BUSINESS_OPERATOR_FILING.md`。方案原文在本地 DBFiling_assistance 工作区，不随平台仓库提交。
