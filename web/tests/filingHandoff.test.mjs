import {test} from 'node:test'
import assert from 'node:assert/strict'
import {handoffReference} from '../src/lib/filingHandoff.ts'

test('正式入口区分普通提交、合法清单和损坏或重复的引用', () => {
 const taskId = '02e1372f-cd31-46e0-ac18-7c494cf9a6a3'
 const handoffId = 'f9aa29ff-1fc1-4335-88a9-87c052e24bb7'
 assert.equal(handoffReference({organization:'测试单位'}), undefined)
 assert.deepEqual(handoffReference({taskId,handoffId}),{taskId,handoffId})
 for (const bad of [{taskId},{handoffId},{taskId,handoffId:[handoffId,handoffId]},{taskId,handoffId:'../a'}]){
  assert.equal(handoffReference(bad),null)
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
