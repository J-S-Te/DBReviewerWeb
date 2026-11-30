import assert from 'node:assert/strict'
import { test } from 'node:test'
import { precheckProgress } from './precheckProgress.ts'

const material = { attachmentId: 'one', fileName: '材料.docx', status: 'reviewed' }

test('排队从零开始，读取和汇总阶段没有估算进度', () => {
  assert.equal(precheckProgress({ status: 'queued' })?.value, 0)
  assert.equal(precheckProgress({ status: 'running', progressStage: 'materials' })?.value, undefined)
  const summary = precheckProgress({ status: 'running', progressStage: 'deepseek_summary',
    materialReviewTotal: 1, materialReviews: [material] })
  assert.equal(summary?.value, undefined)
  assert.deepEqual(summary?.count, { processed: 1, total: 1 })
})

test('逐份审核进度取自已处理条数和材料总数', () => {
  const job = { status: 'running', progressStage: 'deepseek', materialReviewTotal: 2 }
  assert.equal(precheckProgress(job)?.value, 0)
  const progress = precheckProgress({ ...job, materialReviews: [material] })
  assert.equal(progress?.value, 1)
  assert.equal(progress?.max, 2)
  assert.deepEqual(progress?.count, { processed: 1, total: 2 })
})

test('预审成功填满进度条，失败和过期结论不显示完成条', () => {
  assert.equal(precheckProgress({ status: 'succeeded' })?.value, 1)
  assert.equal(precheckProgress({ status: 'failed' }), undefined)
  assert.equal(precheckProgress({ status: 'succeeded', stale: true }), undefined)
})

test('图像核验与材料对照展示各自的状态，部分材料不可读时标注复核', () => {
  const vision = precheckProgress({ status: 'running', progressStage: 'deepseek_vision' })
  const compare = precheckProgress({ status: 'running', progressStage: 'deepseek_compare' })
  assert.match(vision?.message, /图像区域/)
  assert.match(compare?.message, /核对两份材料/)
  assert.equal(vision?.value, undefined)
  assert.equal(compare?.value, undefined)
  const partial = precheckProgress({ status: 'succeeded', checkSource: 'deepseek',
    materialReviewTotal: 2, materialReviews: [material, { ...material, status: 'unreadable' }] })
  assert.match(partial?.message, /部分材料需人工复核/)
})

test('独立审核时只累计真正完成的材料，并显示当前步骤的实时耗时', () => {
  const job = { status: 'running', progressStage: 'deepseek', materialReviewTotal: 3,
    stageStartedAt: '2026-11-30T10:00:00Z', materialReviews: [
      material, { attachmentId: 'two', fileName: '定级报告.docx', status: 'reviewing' },
      { attachmentId: 'three', fileName: '第二份报告.pdf', status: 'pending' },
    ] }
  const progress = precheckProgress(job, Date.parse('2026-11-30T10:00:25Z'))
  assert.equal(progress?.value, 1)
  assert.deepEqual(progress?.count, { processed: 1, total: 3 })
  assert.equal(progress?.elapsedSeconds, 25)
  assert.match(progress?.detail, /独立核对/)
})

test('材料对照和终审显示各自正在执行的工作', () => {
  assert.match(precheckProgress({ status: 'running', progressStage: 'deepseek_compare' })?.detail, /双方原文/)
  assert.match(precheckProgress({ status: 'running', progressStage: 'deepseek_summary' })?.detail, /11 项/)
})
