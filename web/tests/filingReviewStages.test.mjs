import assert from 'node:assert/strict'
import test from 'node:test'
import { precheckFlowNodes } from '../src/lib/precheckProgress.ts'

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
