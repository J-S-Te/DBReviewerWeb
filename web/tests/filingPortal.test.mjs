import test from 'node:test'
import assert from 'node:assert/strict'
import { draftKey } from '../src/operator/assistant/fields.ts'
import {
  historyFiles, historyPage, historyWord, loadFiling, portalDifferences, portalPrefill,
  portalScope, returnedOpinion,
} from '../src/operator/assistant/portal.ts'

const unit = '示例单位 & 分部'
const actor = {
  roleCode: 'ROLE_OPERATOR', portal: 'operator', dataScope: 'UNIT', id: '账号一',
  subjectId: '单位一', subjectName: unit, pages: ['/operator/filings'],
}
const owner = draftKey('账号一', '单位一')
const form = { fieldId: 'form_t1_01_unit_name', fact: 'unit', validatorRule: { type: 'text' } }
const guides = [
  form, { ...form, fieldId: 'report_sign_unit' },
  { ...form, fieldId: 'form_t2_01_system_name', fact: 'object' },
  { fieldId: 'form_t3_03_level', fact: 'level', validatorRule: { options: ['第二级', '第三级'] } },
  { fieldId: 'form_t3_01_level', fact: 'informationLevel', validatorRule: { options: ['第二级'] } },
]
const filing = {
  id: '17171717-0000-0000-0000-000000000001', number: '示例001', organizationName: unit,
  systemName: '示例系统', status: 'returned', level: '2', assessmentOrg: '示例机构',
}
const file = {
  id: '17171717-0000-0000-0000-000000000002', kind: 'filing_form', fileName: '材料.docx',
  size: 4, uploadedAt: '2026-12-01T01:02:03Z',
}
const signal = new AbortController().signal
const endpoint = '/api/v1/operator/filings'
const query = '?' + new URLSearchParams({ organization: unit })

test('仅绑定本账号单位及备案页面的运营者可载入历史，不接受其他角色或跨单位键', () => {
  assert.equal(portalScope(actor, owner), unit)
  for (const bad of [null, { ...actor, roleCode: 'ROLE_REGULATOR' }, { ...actor, pages: [] },
    { ...actor, subjectId: '单位二' }, { ...actor, id: '账号二' }, { ...actor, subjectName: '' }]) {
    assert.equal(portalScope(bad, owner), '')
  }
})

test('单位自动预填只补空白，已有不同单位时不混填，历史等级限有效选项且不冒充两项分级', () => {
  const values = { form_t1_01_unit_name: unit, form_t2_01_system_name: '现有对象' }
  assert.deepEqual(portalPrefill(unit, guides, values), { report_sign_unit: unit })
  assert.deepEqual(portalPrefill(unit, guides, { report_sign_unit: '其他单位' }), {})
  const changes = portalDifferences(guides, values, filing)
  assert.deepEqual(changes.map(item => [item.fieldId, item.before, item.after]), [
    ['report_sign_unit', '', unit], ['form_t2_01_system_name', '现有对象', '示例系统'],
    ['form_t3_03_level', '', '第二级'],
  ])
  assert.equal(values.form_t2_01_system_name, '现有对象')
  assert.equal(portalDifferences(guides, values, { ...filing, level: '1' }).length, 2)
})

test('按本单位和游标只读分页，拒收其他单位和多余字段，深链接须核对返回编号及归属', async t => {
  const calls = []
  const responses = [
    { items: [filing, { ...filing, organizationName: '外部单位' }], nextCursor: '下一页' },
    { ...filing, allowedActions: ['edit', 'submit'], version: 1 },
    { ...filing, id: file.id }, { ...filing, organizationName: '外部单位' },
  ]
  t.mock.method(globalThis, 'fetch', async (path, init) => {
    calls.push([path, init.method, init.signal])
    return Response.json(responses.shift())
  })
  const page = await historyPage(unit, signal, '2')
  assert.equal(page.nextCursor, '下一页')
  assert.deepEqual(page.items.map(item => item.id), [filing.id])
  assert.equal(page.items[0].assessmentOrg, undefined)
  assert.deepEqual(calls[0], [endpoint + query + '&limit=20&cursor=2', 'GET', signal])
  assert.equal((await loadFiling(unit, filing.id, signal)).systemName, '示例系统')
  assert.deepEqual(calls[1], [endpoint + '/' + filing.id + query, 'GET', signal])
  await assert.rejects(loadFiling(unit, filing.id, signal))
  await assert.rejects(loadFiling(unit, filing.id, signal))
  await assert.rejects(loadFiling(unit, '../other', signal))
  await assert.rejects(historyPage('', signal))
  assert.equal(calls.length, 4)
})

test('仅取当前退回轮次的已送达原文，缺失时不回退至旧轮次或其它操作备注', async t => {
  const correction = {
    action: 'return_for_correction', fromStatus: 'pending_final', toStatus: 'returned',
    operator: '审核员', occurredAt: '2026-12-02T01:02:03Z', comment: '请补充业务影响',
  }
  const requests = []
  let items = [correction, { ...correction, comment: '旧轮次' }]
  t.mock.method(globalThis, 'fetch', async (path, init) => {
    requests.push([path, init.method])
    return Response.json({ items })
  })
  assert.equal(await returnedOpinion(filing, signal), '请补充业务影响')
  assert.deepEqual(requests[0], [endpoint + '/' + filing.id + '/review-history' + query, 'GET'])
  items = [{ ...correction, comment: '' }, correction]
  await assert.rejects(returnedOpinion(filing, signal))
  items = [{ ...correction, action: 'submit', toStatus: 'pending_initial' }, correction]
  await assert.rejects(returnedOpinion(filing, signal))
  await assert.rejects(returnedOpinion({ ...filing, status: 'approved' }, signal))
  assert.equal(requests.length, 3)
})

test('历史材料限本单位备案的可导入类型，按用户选择下载，拒绝过大或不完整的文件', async t => {
  const calls = []
  const large = { ...file, size: 12 * 1024 * 1024 + 1 }
  const invalid = { ...file, kind: 'supporting' }
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push([url, init.method, init.redirect])
    if (calls.length === 1) return Response.json({ items: [file, large, invalid] })
    return new Response(new Uint8Array([80, 75, 3, 4]))
  })
  const path = endpoint + '/' + filing.id + '/attachments'
  const items = await historyFiles(filing, signal)
  assert.deepEqual(items.map(item => item.fileName), ['材料.docx'])
  assert.deepEqual(calls, [[path + query, 'GET', 'error']])
  const word = await historyWord(filing, items[0], signal)
  assert.equal(word.name, '材料.docx')
  assert.deepEqual([...new Uint8Array(await word.arrayBuffer())], [80, 75, 3, 4])
  assert.deepEqual(calls[1], [path + '/' + file.id + query, 'GET', 'error'])
  await assert.rejects(historyWord(filing, large, signal))
  await assert.rejects(historyWord(filing, invalid, signal))
  assert.equal(calls.length, 2)
  await assert.rejects(historyWord(filing, { ...file, size: 5 }, signal))
})

test('账号未完成强制改密时不能复用历史，异常标识不会退化成列表请求', async t => {
  assert.equal(portalScope({ ...actor, mustChangePassword: true }, owner), '')
  const requests = t.mock.method(globalThis, 'fetch', async () => Response.json(filing))
  await assert.rejects(loadFiling(unit, undefined, signal))
  assert.equal(requests.mock.callCount(), 0)
})
