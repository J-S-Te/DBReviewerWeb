# 异步导入取证/映射作业（阶段2）

原同步 `POST /tasks/{id}/imports` 保持兼容；长取证/映射可异步持久执行，不依赖原HTTP请求存活。

## API

### `POST /api/operator/filing-assistant/tasks/{id}/import-jobs`
multipart与同步 `/imports` 相同：`request` JSON（`expectedRevision,materialKind,objectIndex?`）与单个`original`标准DOCX，复用`readImportUpload`全部类型/大小/文件名校验，无query，仅同归属未归档运营者。立即202，不调用审核/助手、不产生import/修订。返回job：`jobId,taskId,revision,objectIndex,resourceVersion,materialKind,fileName,fileDigest,status,cancelRequested,importId?,errorCode?,attempts,createdAt,updatedAt,startedAt?,finishedAt?`。不返回原件/提取/候选/上游原文。

活跃唯一键：`task_id,revision,object_index,material_kind,file_digest`（file_digest为上传原始字节SHA-256，不信任文件名）。完全相同的活跃作业重复POST返回原job202 `X-Filing-Job-Created:false`，不改文件元数据/不重复外部调用；不同摘要/材料/对象/修订为独立job，不会误复用。终态释放后可重新提交生成新import。

配额：活动job暂存原件预留与原导入相同的每任务30条及累计200MiB原始字节上限（已归档imports + queued/running jobs）。重复活跃请求返回已有job不重复占额；新作业/同步上传超过预留返回409 `quota_exceeded`（imports或import_bytes）。取消/失败/重启耗尽清暂存并释放预留；成功同事务把预留转换为正式import，不双计。

### `GET .../import-jobs/{jobId}`、`GET .../import-jobs?limit=&cursor=`
同归属只读；UUID/跨归属/不存在统一404；列表近期按createdAt+id降序keyset，默认20最多100；仅状态安全元数据。成功有importId，可GET原`/imports/{importId}`取得既有完整提案视图；失败只有安全errorCode。
### `POST .../import-jobs/{jobId}/cancel`
queued立即cancelled清原件；running置cancelRequested并通知本进程worker取消审核/助手HTTP context，其他实例由心跳读取；成功/失败/已取消终态409 `job_not_cancellable`。取消与成功完成行锁竞争权威裁决，取消后不再写import。跨归属404、query400。

## 迁移161、Worker与安全

`filing_task_import_jobs`保存固定task/unit/owner/revision/resourceVersion/object/material、fileName、fileDigest32、原件及相关。启用Protector时原件与文件名使用同一Protector/标准FHE1块容器按稳定scope `filing-assistant/v1/import-jobs/{taskId}/{jobId}/{file_name|original_bytes}`加密，旧明文列NULL/密文列非空；无钥匙默认明文兼容。保存original_plaintext_size用于配额与解密长度校验；活动job必须有原件，终态原子清空暂存原件/密文以限制物理占用。数据库CHECK限定加密形状、状态/终态/time、安全error_code；FK任务/历史修订/成功import；部分唯一活跃摘要索引、queued领取与running租约索引。

manager serve在迁移/key-check门禁后共享filing Service并随受控worker context启动`RunImportJobs`；ctx取消中止出站HTTP，sync.WaitGroup有界等待。每200ms先恢复租约过期running，再`FOR UPDATE SKIP LOCKED`领取queued，attempts+1、claimToken+2分钟lease；每秒心跳续租并读cancelRequested。过期running：cancelRequested→cancelled；未满3次→queued；耗尽→failed `worker_interrupted`，均清暂存原件。旧失联token不能完成/写import。优雅停止未取消→要求退回queued（最多3次）。

Worker materialize按当前可信保护器解密文件名/原件，校验明文长度及SHA-256等于fileDigest（错误钥匙/篡改/形状异常→storage_unavailable，失败不写import）。读取任务当前状态若归档→task_archived不写；按job固定revision从历史修订读取内容，用job.resourceVersion调用同一`prepareImportCommand`：审核`reviewer.extract`→`validateReviewerExtraction`→`assistant.runExtractionProposals`→`parseProposalResponse`→计数序列化。不取最新草稿/资源版本替代；旧导入保持原revision，后续apply仍由既有staleness/冲突规则决定。

成功后`completeImportJob`单事务锁job校验token/未取消→复用`createImportInTx`的任务写锁/配额（排除自身预留）/原件与提取提案加密/插入正式import→清job暂存原件、置succeeded+importId、finished/updated，提交。失败/归档/配额/加密错误整体回滚，job由收尾置安全failed并释放原件；不产生孤儿/重复import。同步createImport仍要求当前修订，异步固定旧修订只在成功事务中允许；其他规则完全共用。

安全错误码：`reviewer_not_configured, extraction_busy, extraction_unavailable, extraction_timeout, extraction_failed, assistant_unavailable, assistant_timeout, assistant_failed, quota_exceeded, task_archived, task_unavailable, storage_unavailable, invalid_document, worker_interrupted, internal_error`。不保存或回显上游错误原文/模型过程/提示词/密钥。不新增/修改任务修订，不调用正式流程。

## 限制

每进程worker串行、200ms轮询，无优先级/批量/进度百分比/事件流；无job删除/TTL，终态元数据保留但暂存原件清除。固定旧revision/resourceVersion的审核/助手资源若不兼容会安全失败不自动改绑。去重仅queued/running精确SHA-256摘要，不跨终态/不跨修订去重，不比较文件名；重复POST用首个job文件名。取消协作式，上游不响应可等超时/租约恢复但终态保证不写import。加密job活动暂存受key-check/密钥保护，失败清理依赖DB事务；备份/WAL仍可能保留活动暂存旧数据。
