import test from 'node:test'
import assert from 'node:assert/strict'
import { ApiError } from '../src/lib/api.ts'
import { TaskSaver } from '../src/operator/assistant/platformTasks.ts'
import { checkErrorMessage } from '../src/operator/assistant/platformChecks.ts'
import { importErrorMessage } from '../src/operator/assistant/platformImports.ts'
import { quotaExceededMessage } from '../src/operator/assistant/platformQuotas.ts'

function quota(dimension, limit) {
  return new ApiError(409, 'quota_exceeded', '平台配额已用尽', { code: 'quota_exceeded', message: '平台配额已用尽', dimension, limit })
}
const content = { schemaVersion: 1, shared: { form_cover_name: '甲' }, objects: [{ values: {}, sheets: [{}] }], selected: 0 }
const baseTask = { id: 'task-1', title: '任务', status: 'active', resourceVersion: 'rv-1', currentRevision: 1,
  createdAt: '2026-12-18T00:00:00Z', updatedAt: '2026-12-18T00:00:00Z', content }

test('quota_exceeded 只按公开 dimension/limit 映射四种上限，明确未写入且不承诺自动清理', () => {
  const expectations = [
    ['tasks', 100, /平台任务数量已达上限（100 个）.*未创建新任务.*暂不支持自动清理或删除旧任务.*联系管理员/],
    ['revisions', 300, /修订数量已达上限（300 版）.*写入未发生.*未修改任何版本.*暂不支持自动清理历史版本/],
    ['imports', 30, /导入记录已达上限（30 次）.*未上传成功、未生成候选或修订.*暂不支持自动清理或删除旧导入/],
    ['import_bytes', 209715200, /原件已达容量上限.*约 200 MiB.*未上传成功、未生成候选或修订.*不会自动删除原件或承诺自动清理/],
    ['deep_checks', 100, /深度自查归档数量已达上限（100 条）.*未执行完成.*未保存新的检查记录或修改任何草稿、正式案件.*暂不支持自动清理旧检查/],
    ['handoffs', 100, /送审清单冻结记录已达上限（100 条）.*未生成新的清单记录.*未修改草稿、任务、办理状态或正式案件.*暂不支持自动清理旧清单/],
  ]
  for (const [dimension, limit, pattern] of expectations) {
    const error = quota(dimension, limit)
    const mapped = quotaExceededMessage(error)
    assert.match(mapped, pattern)
    assert.match(mapped, /本次|未写入|未发生|未创建|未上传/)
    assert.doesNotMatch(mapped, /已(?:自动)?清理|将自动删除|删除成功/)
  }
  assert.match(quotaExceededMessage(quota('future_dimension', 7)), /配额已用尽.*未写入任何内容.*不支持自动清理/)
  assert.equal(quotaExceededMessage(new ApiError(409, 'revision_conflict', '冲突')), null)
  assert.equal(quotaExceededMessage(new Error('quota_exceeded')), null)
})

test('任务保存、检查、导入错误链都优先使用配额维度提示而非笼统 409', async () => {
  assert.match(checkErrorMessage(quota('revisions', 300), '预检'), /修订数量已达上限（300 版）.*本次写入未发生/)
  assert.match(importErrorMessage(quota('imports', 30), '上传取证'), /导入记录已达上限（30 次）.*未生成候选或修订/)
  assert.match(importErrorMessage(quota('import_bytes', 209715200), '采纳候选'), /约 200 MiB.*不会自动删除/)
  const states = []
  const saver = new TaskSaver({ getContent: () => ({ ...content, shared: { form_cover_name: '乙' } }),
    save: async () => { throw quota('revisions', 300) }, onState: state => states.push(state) })
  saver.attach(baseTask, content)
  saver.notifyChange()
  assert.equal(await saver.flush(), 'failed')
  assert.equal(states.at(-1).phase, 'error')
  assert.match(states.at(-1).error, /修订数量已达上限（300 版）.*未修改任何版本/)
  assert.equal(states.some(state => state.phase === 'saved' && state.savedAction === 'saved'), false)
})
