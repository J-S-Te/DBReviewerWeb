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
