import { test } from 'node:test'
import assert from 'node:assert/strict'
import { effectScope, shallowReactive } from 'vue'
import { useSubmissionCheck } from '../src/lib/filingSubmissionCheck.ts'

const reference = {
  taskId: 'd704ea31-151d-4e0a-b03b-4a60ad2f6705',
  handoffId: '7682bb07-2e99-450c-aaa3-6e791027fc75',
}
const stored = {
  filingId: '1fd64481-ef5d-409c-9143-39c99729cb2f', version: 12,
  attachments: [
    { kind: 'filing_form', id: '40d9d529-4c8e-480b-beda-26fc9d3399d9', fileName: '表.docx' },
    { kind: 'classification_report', id: '120fe506-e792-4d8f-a1b0-e62e96072e22', fileName: '报告.docx' },
  ],
}
const files = { filingForm: new File(['A'], '表.docx'), classificationReport: new File(['B'], '报告.docx') }
const result = {
  ...reference, revision: 2, objectIndex: 0, exportCheckId: '1fd64481-ef5d-409c-9143-39c99729cb2f',
  exportedAt: '2026-06-03T00:00:00Z',
  documents: stored.attachments.map(({kind, fileName}) => ({
    kind, fileName, actualDigest: 'a'.repeat(64), exportDigest:'a'.repeat(64), status: 'identical', differenceCount: 0,
  })),
}

test('同名换件在旧核验完成前立即取消旧结果，清单变化清空结果', async t => {
  const pending = Promise.withResolvers()
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    calls.push({url, ...options})
    if (calls.length === 1) return pending.promise
    return Response.json(result)
  })
  const scope = effectScope()
  t.after(() => scope.stop())
  const input = shallowReactive({ reference, files })
  const state = scope.run(() => useSubmissionCheck(input))
  assert.equal(calls.length, 0)
  const prior = state.check()
  assert.equal(calls[0].url, '/api/operator/filing-assistant/submission-checks')
  assert.equal(calls[0].body.get('filingForm'), files.filingForm)
  assert.equal(calls[0].body.get('classificationReport'), files.classificationReport)
  assert.equal(calls[0].body.get('handoffId'), reference.handoffId)
  input.files = {...files, filingForm: new File(['C'], '表.docx')}
  assert.equal(calls[0].signal.aborted, true)
  pending.resolve(Response.json(result))
  await prior
  assert.equal(state.result.value, undefined)
  await state.check()
  assert.equal(state.result.value?.exportCheckId, result.exportCheckId)
  input.reference = null
  assert.equal(state.result.value, undefined)
  await state.check()
  assert.equal(calls.length, 2)
})

test('补正核验只传原案版本和附件身份，版本变化、错配与多义时不复用旧结果', async t => {
  const {handoffId, ...withoutHandoff} = result
  const body = {...withoutHandoff, filingId: stored.filingId, version: stored.version,
    documents: result.documents.map((doc, index) => ({...doc, attachmentId: stored.attachments[index].id}))}
  const requests = []
  t.mock.method(globalThis, 'fetch', async (_, options) => {
    requests.push(Object.fromEntries(options.body))
    return Response.json(body)
  })
  const scope = effectScope()
  t.after(() => scope.stop())
  const input = shallowReactive({...stored})
  const state = scope.run(() => useSubmissionCheck(input))
  await state.check()
  assert.deepEqual(requests[0], {
    filingId: stored.filingId, expectedVersion: '12',
    filingFormId: stored.attachments[0].id, classificationReportId: stored.attachments[1].id,
  })
  assert.equal(state.result.value?.documents.length, 2)
  input.version++
  assert.equal(state.result.value, undefined)
  await state.check()
  assert.equal(state.result.value, undefined)
  assert.ok(state.failure.value)
  input.attachments = [...stored.attachments, stored.attachments[0]]
  await state.check()
  assert.equal(requests.length, 2)
  assert.match(state.hint.value, /人工/)
})
