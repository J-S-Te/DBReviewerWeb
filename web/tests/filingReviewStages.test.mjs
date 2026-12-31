import assert from 'node:assert/strict'
import test from 'node:test'
import { auditScopeLimitations, precheckFlowNodes } from '../src/lib/precheckProgress.ts'

test('采用服务端固定阶段顺序，保留没有图像的跳过原因及零耗时', () => {
  const job = {
    status: 'succeeded',
    progressStage: 'deepseek_compare',
    stageDurationsMs: { deepseek_compare: 100 },
    reviewStages: [
      { stage: 'queued', label: '首次排队', status: 'completed', durationMs: 10 },
      { stage: 'materials', label: '读取材料', status: 'completed', durationMs: 50 },
      { stage: 'deepseek', label: '独立审核', status: 'completed', durationMs: 90 },
      { stage: 'deepseek_vision', label: '图像核验', status: 'skipped', reason: '无图像（已跳过）' },
      { stage: 'deepseek_summary', label: '汇总终审', status: 'completed', durationMs: 75 },
    ],
  }
  const stages = precheckFlowNodes(job)
  assert.deepEqual(stages.map(item => item.stage), ['queued', 'materials', 'deepseek', 'deepseek_vision', 'deepseek_summary'])
  assert.equal(stages[0].status, 'complete')
  assert.equal(stages[3].status, 'skipped')
  assert.equal(stages[3].reason, '无图像（已跳过）')
  assert.equal(stages[3].duration, 0)

  job.reviewStages[3] = { ...job.reviewStages[3], status: 'completed', durationMs: 82, imageCount: 3, reason: undefined }
  assert.equal(precheckFlowNodes(job)[3].imageCount, 3)
})

test('跨章或质量窗口缺失必须显示覆盖不完整，已核有疑点与未执行分开', async () => {
  const { precheckProgress } = await import('../src/lib/precheckProgress.ts')
  for (const scope of [{ comprehensive: { status: 'partial' } },
    { comprehensive: { status: 'complete', limitations: ['缺少双边原句'] } }, { quality: { status: 'partial' } },
    { quality: { status: 'disabled' } }]) {
    const result = precheckProgress({ status: 'succeeded', checkSource: 'deepseek', coverage: { status: 'complete', ...scope } })
    assert.equal(result.complete, false)
    assert.match(result.message, /覆盖不完整/)
  }
  assert.equal(precheckProgress({ status: 'succeeded', coverage: { status: 'complete',
    comprehensive: { status: 'complete', unresolved: 2 } } }).complete, true)
})

test('历史批次仅存跨章疑点时提醒再发布，已发布同版批次继续复用', async () => {
  const { canReuseCompletedAudit } = await import('../src/lib/filingReviewExport.ts')
  const { auditScopeLimitations } = await import('../src/lib/precheckProgress.ts')
  const coverage = { status: 'complete', quality: { status: 'complete' },
    comprehensive: { status: 'complete', items: [{ domain: 'reasoning', key: 'business_grade', status: 'pending' }] } }
  assert.equal(canReuseCompletedAudit(false, coverage), false)
  assert.match(auditScopeLimitations(coverage).join(''), /旧批次/u)
  coverage.comprehensive.published = true
  assert.equal(canReuseCompletedAudit(false, coverage), true)
  assert.deepEqual(auditScopeLimitations(coverage), [])
})

test('部分识图失败区别于全部成功，重试次数不当作图像数', () => {
  const job = { status: 'succeeded', reviewStages: [{
    stage: 'deepseek_vision', label: '图像核验', status: 'completed',
    imageCount: 2, failedImageCount: 1, durationMs: 3560,
  }] }
  const [node] = precheckFlowNodes(job)
  assert.equal(node.status, 'partial')
  assert.match(node.reason, /3 张.*成功 2.*失败 1/)
  assert.equal(node.duration, 3560)
  job.reviewStages[0].imageCount = 0
  assert.match(precheckFlowNodes(job)[0].reason, /1 张.*成功 0.*失败 1/)
})

test('一级规则的通过、缺陷、不适用和证据不足互不混计', async () => {
  const { auditRuleSummary } = await import('../src/lib/precheckProgress.ts')
  const rules = ['checked', 'issue_found', 'not_applicable', 'insufficient_evidence', 'execution_failed']
  assert.equal(auditRuleSummary({ ruleExecutions: rules.map(status => ({ status })) }),
    '5 项规则 · 通过 1 · 发现缺陷 1 · 待核 1 · 未完成 1 · 不适用 1')
  assert.equal(auditRuleSummary({}), '')
})

test('跨章统计将未验收引文排除在已核对和存疑之外', async () => {
  const { auditRelationSummary } = await import('../src/lib/precheckProgress.ts')
  assert.equal(auditRelationSummary({ relationTotal: 3, relationChecked: 1, relationPending: 1 }),
    '跨章复核 3 组 · 一致 1 · 存疑 1 · 未完成 1')
  assert.equal(auditRelationSummary({}), '')
})

test('有依据的待核与外部待查保持未通过，按终审问题计数，不标为漏审', async () => {
  const { auditScopeLimitations, auditReviewSummary, precheckProgress } = await import('../src/lib/precheckProgress.ts')
  const coverage = {
    status: 'partial', comprehensive: { status: 'complete', published: true, unresolved: 12, reviewed: 86 },
    gaps: [{ reviewKind: 'external', subcheckKey: 'directory', reason: '待查档案' },
      { reviewKind: 'material', subcheckKey: 'storage', reason: '主存位置待核' }],
    conclusions: [{ id: 'a', checkKey: 'storage', conclusion: 'pending' },
      { id: 'b', checkKey: 'directory', conclusion: 'pending' },
      { id: 'c', conclusion: 'defect' }, { id: 'd', conclusion: 'attention' }],
  }
  const job = { status: 'succeeded', checkSource: 'deepseek', coverage, completedWithGaps: true,
    recommendation: { action: 'manual_review', incomplete: true, pendingIssueCount: 2 } }
  assert.deepEqual(auditScopeLimitations(coverage), [])
  assert.match(precheckProgress(job).message, /执行完成.*待人工复核/)
  assert.match(auditReviewSummary(coverage), /明确缺陷 1.*建议关注 1.*材料待核 1.*外部待查 1/)
  coverage.gaps.push({ reviewKind: 'technical', reason: '回执未能验收' })
  assert.match(precheckProgress(job).message, /覆盖不完整/)
  assert.match(auditScopeLimitations(coverage).join(''), /回执未能验收/)
  coverage.gaps.pop()
  coverage.comprehensive.relationTotal = 2
  coverage.comprehensive.relationChecked = 1
  assert.equal(precheckProgress(job).complete, false)
})

test('技术中断与旧版未知缺口不能按已执行处理', async () => {
  const { auditScopeLimitations } = await import('../src/lib/precheckProgress.ts')
  for (const coverage of [
    { status: 'partial', gaps: [{ kind: 'field_unverified', reason: '未能取证' }] },
    { status: 'complete', ruleExecutions: [{ status: 'execution_failed' }] },
    { status: 'partial', gaps: [{ reviewKind: 'material', reason: '待核' }], quality: { status: 'partial' } },
  ]) assert.ok(auditScopeLimitations(coverage).length)
})

test('同名检查点按材料范围区分名录、材料和执行缺口', async () => {
  const { auditReviewSummary, precheckProgress } = await import('../src/lib/precheckProgress.ts')
  const coverage = {
    status: 'partial', gaps: [
      { subcheckKey: 'owner', subcheckScopeKey: 'a', reviewKind: 'external' },
      { subcheckKey: 'owner', subcheckScopeKey: 'b', reviewKind: 'material' },
    ],
    conclusions: ['a', 'b'].map(scopeKey => ({ scopeKey, checkKey: 'owner', conclusion: 'pending' })),
  }
  assert.match(auditReviewSummary(coverage), /材料待核 1.*外部待查 1/)
  assert.equal(precheckProgress({ status: 'succeeded', coverage, gapCodes: ['model_incomplete'] }).complete, false)
})

test('范围原因只列实际未完成的核验并带位置，材料与名录待核不进入技术失败清单', () => {
  const gaps = [
    { reviewKind: 'material', reason: '拓扑设备名称不明' },
    { reviewKind: 'external', reason: '名录未收录' },
    { reviewKind: 'technical', fileName: '甲.docx', location: '第 8 段', reason: '跨章复核待人工核验' },
    { reviewKind: 'technical', fileName: '乙.docx', location: '第 8 段', reason: '跨章复核待人工核验' },
  ]
  assert.deepEqual(auditScopeLimitations({ status: 'partial', gaps }), [
    '甲.docx · 第 8 段 · 跨章复核未取得完整的核验依据',
    '乙.docx · 第 8 段 · 跨章复核未取得完整的核验依据',
  ])
  assert.deepEqual(auditScopeLimitations({ status: 'partial', gaps: gaps.slice(0, 2) }), [])
})

test('PDF 图像随解析执行时显示页数和视觉任务统计，不把无成功任务显示为已完成', async () => {
  const { precheckPdfVisionSummary } = await import('../src/lib/precheckProgress.ts')
  const job = { coverage: { pdfParses: [
    { attachmentId: 'form', status: 'parsed', visualTasks: 13, visualDone: 13, visualPages: 13 },
    { attachmentId: 'report', status: 'parsed', visualTasks: 15, visualDone: 15, visualPages: 8 },
    { attachmentId: 'failed', status: 'failed', visualTasks: 3, visualDone: 0, visualPages: 0 },
  ] } }
  assert.equal(precheckPdfVisionSummary(job),
    'PDF 图像已随材料读取执行：解析器完成 21 页视觉识别，28/28 项视觉任务。')
  assert.equal(precheckPdfVisionSummary({ coverage: { pdfParses: [
    { attachmentId: 'form', status: 'parsed', visualTasks: 13, visualDone: 0, visualPages: 13 },
  ] } }), '')
})
