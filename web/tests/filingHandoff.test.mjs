import {test} from 'node:test'
import assert from 'node:assert/strict'
import {handoffReference, handoffForSubmission} from '../src/lib/filingHandoff.ts'

test('正式入口区分普通提交、合法清单和损坏或重复的引用', () => {
 const taskId = '02e1372f-cd31-46e0-ac18-7c494cf9a6a3'
 const handoffId = 'f9aa29ff-1fc1-4335-88a9-87c052e24bb7'
 assert.equal(handoffReference({organization:'测试单位'}), undefined)
 assert.deepEqual(handoffReference({taskId,handoffId}),{taskId,handoffId})
 for (const bad of [{taskId},{handoffId},{taskId,handoffId:[handoffId,handoffId]},{taskId,handoffId:'../a'}]){
  assert.equal(handoffReference(bad),null)
 }
})

test('只有服务端确认未提交的 draft 首次提交可携带 handoff；returned/withdrawn/未知状态保守不带且损坏引用不阻断重提', () => {
 const raw = { taskId: '02e1372f-cd31-46e0-ac18-7c494cf9a6a3', handoffId: 'f9aa29ff-1fc1-4335-88a9-87c052e24bb7' }
 assert.deepEqual(handoffForSubmission('draft', raw), raw, 'draft 保留首次绑定 taskId/handoffId')
 assert.equal(handoffForSubmission('draft', null), null, 'draft 的损坏引用仍阻断首次绑定，不能静默降级')
 assert.equal(handoffForSubmission('draft', undefined), undefined)
 for (const status of ['returned', 'withdrawn', 'pending_initial', 'pending_final', 'approved', undefined, '']) {
  assert.equal(handoffForSubmission(status, raw), undefined, String(status) + ' 不发送已消费/无法确认未消费的 handoff')
  assert.equal(handoffForSubmission(status, null), undefined, String(status) + ' 的损坏旧引用不阻断普通重提')
 }
})

test('助手只读取本轮公开意见和逐项要求，旧办件保留意见原文', async t => {
  const { returnedOpinionRecord } = await import('../src/operator/assistant/portal.ts')
  const filing = { id: '02e1372f-cd31-46e0-ac18-7c494cf9a6a3', organizationName: '合成单位', status: 'returned' }
  const latest = { action: 'return_for_correction', toStatus: 'returned', comment: '请补充',
    occurredAt: '2026-03-01T10:01:02Z', operator: '内部姓名',
    correctionItems: [{ target: '表一', requirement: '填写地址', internal: '内部备注' }] }
  t.mock.method(globalThis, 'fetch', async () => Response.json({ items: [latest, { comment: '旧意见' }] }))
  const signal = new AbortController().signal
  assert.deepEqual(await returnedOpinionRecord(filing, signal), {
    comment: '请补充\n1. 表一：填写地址', occurredAt: latest.occurredAt,
  })
  delete latest.correctionItems
  assert.equal((await returnedOpinionRecord(filing, signal)).comment, latest.comment)
})
