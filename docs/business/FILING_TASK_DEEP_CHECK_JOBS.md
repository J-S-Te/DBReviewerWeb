# 异步深度自查持久作业（阶段4）

同步 `POST /tasks/{id}/deep-checks` 保持兼容；长审核可改用持久后台作业，不再依赖原HTTP请求存活。

## API

- `POST /api/operator/filing-assistant/tasks/{id}/deep-check-jobs`：body同同步 `{expectedRevision,objectIndex?}`；校验当前修订/对象、任务可写、助手/审核已配置后立即202。不调用生成/审核、不写检查、不保存草稿正文。返回 job（`jobId,taskId,revision,objectIndex,resourceVersion,status,cancelRequested,attempts,createdAt,updatedAt`及可选终态字段）。`Location`为查询路径；`X-Filing-Job-Created:true`新建，false为复用已有活跃作业。
- 活跃唯一：同task+固定revision+object只允许一个queued/running；重复POST返回原活跃作业202。终态释放槽位，可重新提交新作业。
- `GET .../deep-check-jobs/{jobId}`：同账号同单位同任务运营者；UUID非法/跨任务/跨归属/不存在统一404。成功有`checkId`，可继续GET原深查详情；失败只有安全`errorCode`，不返回上游原文、正文、ZIP、证据/提示词。已归档任务仍可查询历史作业。
- `GET .../deep-check-jobs?limit=&cursor=`：按createdAt+id降序近期作业，默认20最多100，keyset游标；仅安全状态，不含检查结果正文。
- `POST .../deep-check-jobs/{jobId}/cancel`：无body/query。queued原子立即cancelled；running置`cancelRequested=true`并通知本进程worker取消出站HTTP context，其他实例由心跳读取DB标志取消。成功200 job；成功/失败/已取消终态返回409 `job_not_cancellable`。取消与成功归档的事务竞争由job行锁和权威取消标志裁决，cancelled绝不写检查。

## 状态、持久化与Worker

迁移159 `filing_task_deep_check_jobs`保存UUID、归属/任务/固定修订/对象/resourceVersion、status、cancelRequested、checkId、errorCode、attempts、claimToken、leaseExpiresAt、created/started/finished/updated时间。复合FK绑定任务和历史修订与成功检查；CHECK限制终态形状及安全错误码；部分唯一索引保证活跃唯一；queued领取与running租约索引。**不存草稿快照/生成双件/审核流/模型内容**。
Worker由 `manager serve` 在密钥key-check门禁后创建共享filingassistant.Service并随受控worker context启动 `RunDeepCheckJobs`；ctx取消中止HTTP并退回作业，`sync.WaitGroup`有界等待终止。每次轮询先恢复过期running再 `FOR UPDATE SKIP LOCKED`领取一个queued，attempts+1并写入唯一claimToken和2分钟租约。心跳每秒续租并读取cancelRequested；旧claimToken在恢复后不能终态/写检查。运行失败/优雅停止的未取消作业回queued（最多3次尝试，耗尽failed `worker_interrupted`）；硬崩溃由租约过期恢复，取消请求优先落cancelled。
执行复用同一 `buildDeepCheckRecord`：固定job.revision从历史修订读取草稿、固定job.resourceVersion取助手guides生成双件，调用同一审核 `/v1/audits comprehensive`（local/无模型授权、Calls=0），投影公开结果。任务后续修订或默认对象切换不改变已排队目标；旧resourceVersion不可用时安全失败，不取最新版本替代。归档任务/归档期间任务返回 `task_archived` 不写检查。
成功时单事务锁job、校验token/未取消，再以既有任务锁/每任务100条配额/加密或明文存储/元数据审计规则插入 `filing_task_deep_checks`，同事务把job置succeeded+checkId。任一步失败整事务回滚，不留孤儿检查或半终态；取消/失败/重复领取/重启不会重复归档。
配额仅成功归档时占现有每任务100条；queued/running不预留/不退款（无写入）。可在满载前排队多个不同对象/修订，worker按序成功至满额，其余失败 `quota_exceeded`；满载后新POST直接409 quota_exceeded（重复已有活跃作业仍优先返回原job）。
安全错误码固定枚举：assistant_unavailable/timeout/failed、reviewer_unavailable/timeout/failed、task_archived、task_unavailable、quota_exceeded、storage_unavailable、invalid_draft、worker_interrupted、internal_error。错误/状态响应仅元数据，不存或回显数据库错误、上游响应正文、密钥或审核证据。

## 限制

单worker进程内串行执行、轮询200ms，不做租约长度配置/横向抢任务性能调优/优先级或批量。运行中取消是协作式HTTP context取消，上游若不及时响应只能等超时/租约；终态仍保证不写检查。旧作业不能自动在新版本上重跑，需客户端重新提交。没有进度百分比、流式审核事件、作业删除/TTL清理API。无自动回填式恢复旧同步调用；同步深查原端点与行为保留。
