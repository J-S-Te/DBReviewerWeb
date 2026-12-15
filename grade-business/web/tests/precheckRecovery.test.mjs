import test from 'node:test'
import assert from 'node:assert/strict'
import * as review from '../src/lib/precheckProgress.ts'

const job = {
  status: 'succeeded', checkSource: 'deepseek', id: 'sample', stale: false,
  coverage: {
    status: 'complete', quality: { status: 'complete' },
    comprehensive: { status: 'complete', published: true, relationTotal: 2, relationChecked: 1, relationPending: 1 },
    gaps: [{ reviewKind: 'material', reason: '缺少证据' }],
  },
}

test('同版仅技术缺口提示补审，业务待核和超长句缺证不会无效重试', () => {
  assert.equal(review.canResumePrecheck(job), false)
  const coverage = structuredClone(job.coverage)
  coverage.quality = { status: 'partial', unfinishedRanges: [
    { fileName: '甲.docx', start: '第 5 段', end: '第 8 段', reason: '内容过长' },
  ] }
  assert.equal(review.canResumePrecheck({ ...job, coverage }), false)
  assert.match(review.auditScopeLimitations(coverage).join(' '), /甲\.docx.*第 5 段.*第 8 段.*内容过长/u)
  coverage.quality.unfinishedRanges[0].retryable = true
  assert.equal(review.canResumePrecheck({ ...job, coverage }), true)
  assert.equal(review.canResumePrecheck({ ...job, coverage, stale: true }), false)
  coverage.quality = job.coverage.quality
  coverage.comprehensive.relationRetryable = true
  assert.equal(review.canResumePrecheck({ ...job, coverage }), true)
  assert.equal(review.canResumePrecheck({ ...job, coverage, status: 'running' }), false)
})

test('仅同次完整终审计入三分钟，跨章遗漏及部分成功均不能提前报达标', () => {
  assert.equal(review.completePrecheckTiming(job, 180000), '完整结果用时 180 秒，达到 3 分钟目标')
  assert.match(review.completePrecheckTiming(job, 180001), /超出/u)
  assert.equal(review.completePrecheckTiming({ ...job, status: 'running' }, 3), undefined)
  assert.equal(review.completePrecheckTiming({ ...job, coverage: undefined }, 3), undefined)
  assert.equal(review.completePrecheckTiming({ ...job, stale: true }, 3), undefined)
  assert.equal(review.completePrecheckTiming({ ...job, fallbackReason: '模型失败' }, 3), undefined)
  const incomplete = structuredClone(job)
  incomplete.coverage.comprehensive.relationChecked = 0
  assert.equal(review.completePrecheckTiming(incomplete, 100), undefined)
})

test('同名材料同一段落的两次中断按原件分列，不重复泛化提示', () => {
  const range = { fileName: '报告.docx', start: '第 1 段', reason: '超时', retryable: true }
  const ranges = ['a', 'b'].map(attachmentId => ({ ...range, attachmentId }))
  const limits = review.auditScopeLimitations({
    comprehensive: { status: 'partial', limitations: ['文字质量复核未完整执行。'] },
    quality: { status: 'partial', unfinishedRanges: ranges },
  })
  assert.equal(limits.length, 2)
  assert.ok(limits.every(reason => reason.includes('报告.docx') && reason.includes('第 1 段')))
  assert.notEqual(limits[0], limits[1])
})
