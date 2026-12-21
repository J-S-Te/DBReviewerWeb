import test from 'node:test'
import assert from 'node:assert/strict'
import { newBatch } from '../src/operator/assistant/batch.ts'
import { returnedOpinionRecord } from '../src/operator/assistant/portal.ts'
import * as portal from '../src/operator/assistant/portalTasks.ts'
import {
  decodeCorrectionState, validateCorrectionState, revalidateCorrectionState,
} from '../src/operator/assistant/correctionState.ts'

const unit = '测试单位'
const filingId = '17171717-0000-0000-0000-000000000111'
const filing = {
  id: filingId, number: '备01', systemName: '合成系统',
  organizationName: unit, status: 'returned', version: 8,
}
const users = 'form_t2_05_users'
const proof = 'form_t4_cloud_proof'
const purpose = 'form_t2_04_business_description'
const guides = [
  { fieldId: users, section: '表二 05 服务对象', contextFields: [purpose] },
  { fieldId: purpose, section: '表二 04 业务描述' },
  { fieldId: proof, section: '表四 云备案证明' },
].map(guide => ({ ...guide, docType: 'filing_form', validatorRule: { type: 'text' } }))
const expected = { taskId: 'task-correction', objectIndex: 0, sheetIndex: 0, guides, unit }
const occurredAt = '2026-12-18T08:00:00Z'
const items = [
  { target: '表二 05 服务对象', requirement: '请核实；联系 13900000000。参考业务描述。' },
  { target: '表二 05 服务对象', requirement: '核对主体；再核实。' },
  { target: '附加说明', requirement: '请补充。' },
  { target: '业务描述及服务对象', requirement: '核对' },
  { target: '云备案证明', requirement: '补发' },
]
const round = { filingId, returnVersion: 7, occurredAt, items }
const event = {
  version: 7, occurredAt, action: 'return_for_correction', toStatus: 'returned',
  operator: '内部人员', comment: '请核查服务对象', correctionItems: items,
}
const signal = new AbortController().signal
const before = { [users]: '旧主体', [proof]: 'data:image/png;base64,AAAB' }
const values = { [users]: '新主体', [proof]: 'data:image/png;base64,AAAC' }

/**
 * 用途 用同一当前办件的只读回执隔离正式接口，可在恢复前模拟再次退回。
 * 参数 t 为测试上下文。
 * 返回值 可替换的公开事件及实际请求路径。
 */
function setup(t) {
  const state = { current: event, reads: [] }
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    assert.equal(options.method, 'GET')
    state.reads.push(url)
    return Response.json(url.includes('/review-history') ? { items: [state.current] } : filing)
  })
  return state
}

/**
 * 用途 从平台事件建单，并由用户仅确认同栏的第一项和图片项。
 * 参数 无。
 * 返回值 补正快照。
 */
async function savedPlan() {
  const original = await returnedOpinionRecord(filing, signal)
  const plan = portal.correctionPlan(original.comment, guides, before, filing, original.round)
  const rows = portal.correctionRows(plan, values, guides)
  for (const index of [0, 4]) plan.tasks[index].confirmed = rows[index].snapshot
  const state = portal.portalState('owner', newBatch())
  Object.assign(state, {
    selected: filing, text: original.comment, opinionSource: filing, opinionEventAt: occurredAt,
    opinionRound: original.round, planOpinionAt: occurredAt, plan,
  })
  return portal.correctionStateSnapshot(state, expected)
}

test('仅保留公开事项并按原始顺序建单，拒绝超前或损坏轮次', async t => {
  const api = setup(t)
  api.current = { ...event, correctionItems: items.map(item => ({ ...item, privateNote: '私密' })) }
  const record = await returnedOpinionRecord(filing, signal)
  assert.deepEqual(record.round, round)
  assert.doesNotMatch(JSON.stringify(record), /内部人员|私密/)
  for (const invalid of [{ version: 9 }, { version: -1 }, { correctionItems: [{}] }]) {
    api.current = { ...event, ...invalid }
    await assert.rejects(returnedOpinionRecord(filing, signal))
  }
})

test('同栏多条要求与含分号句号的单项保持独立，含糊位置必须人工确认', async t => {
  setup(t)
  const plan = portal.correctionPlan(event.comment, guides, before, filing, round)
  assert.deepEqual(plan.tasks.map(task => [task.itemIndex, task.fieldId]), [
    [0, users], [1, users], [2, ''], [3, ''], [4, proof],
  ])
  assert.equal(plan.tasks[0].quote, items[0].requirement)
  const linked = await portal.linkedCorrectionItems(filingId, unit, guides, signal)
  assert.deepEqual(linked.map(item => [item.itemIndex, item.target, item.requirement]),
    items.map(({ target, requirement }, index) => [index, target, requirement]))
  assert.ok(linked.every(item => !item.done && !item.changed))
})

test('答复草稿只由已确认的实际差异生成，未修改、清空、另行处理和再次改动须手填或复核', () => {
  const plan = portal.correctionPlan(event.comment, guides, before, filing, round)
  assert.equal(plan.tasks.length, items.length)
  plan.tasks[2].fieldId = 'external'
  const pending = portal.correctionRows(plan, values, guides)
  assert.ok(pending.every(row => !row.reply))
  for (const row of pending) row.task.confirmed = row.snapshot
  const updated = portal.correctionRows(plan, values, guides)
  assert.match(updated[0].reply, /表二 05 服务对象.*修改/)
  assert.doesNotMatch(updated[0].reply, /旧主体|新主体|1390|已提交|已上传|已通过/)
  assert.equal(updated[2].done, true)
  assert.ok(!updated[2].reply && !updated[3].reply)
  assert.match(updated[4].reply, /证明.*替换/)
  assert.doesNotMatch(updated[4].reply, /data:image/)
  const edited = portal.correctionRows(plan, { ...values, [purpose]: '关联事实变化' }, guides)
  assert.equal(edited[0].done, false)
  assert.ok(!edited[0].reply)
  for (const current of [before, {}]) {
    const row = portal.correctionRows(plan, current, guides)[0]
    row.task.confirmed = row.snapshot
    assert.ok(!portal.correctionRows(plan, current, guides)[0].reply)
  }
})

test('恢复前重查公开轮次，进度分项保留，统一清单不携带业务值和证明图片', async t => {
  const api = setup(t)
  const saved = await savedPlan()
  assert.deepEqual(saved.plan.round, round)
  assert.doesNotMatch(JSON.stringify(saved), /data:image/)
  const raw = JSON.stringify(saved)
  const restored = decodeCorrectionState(raw, expected)
  assert.deepEqual(restored.state, saved)
  const current = await portal.currentCorrectionItems(raw, expected, values, signal)
  assert.deepEqual(current.map(item => [item.itemIndex, item.fieldId, item.done, item.changed]), [
    [0, users, true, true], [1, users, false, true], [2, '', false, false],
    [3, '', false, false], [4, proof, true, true],
  ])
  assert.equal(current[0].filingId, filingId)
  assert.equal(current[0].returnVersion, 7)
  assert.doesNotMatch(JSON.stringify(current), /旧主体|新主体|data:image/)
  assert.equal(api.reads.length, 3)
  for (const change of [{ version: 8 }, { correctionItems: [...items].reverse() }]) {
    api.current = { ...event, ...change }
    const stale = await revalidateCorrectionState(saved, expected, signal)
    assert.equal(stale.status, 'stale')
    await assert.rejects(portal.currentCorrectionItems(raw, expected, values, signal))
  }
})

test('伪造事项序号、混入另一原案或轮次以及删减的快照均不能套用', async t => {
  setup(t)
  const saved = await savedPlan()
  assert.equal(saved.plan.tasks[1].itemIndex, 1)
  for (const mutate of [
    plan => { plan.tasks[0].itemIndex = 1 },
    plan => { plan.round.filingId = '17171717-0000-0000-0000-000000000222' },
    plan => { plan.round.returnVersion = 0 },
    plan => { plan.tasks.splice(0, 1) },
    plan => { plan.tasks[1].quote = '替换事项' },
    plan => { plan.tasks[1].fieldId = 'form_t2_total' },
  ]) {
    const copy = structuredClone(saved)
    mutate(copy.plan)
    assert.ok(!validateCorrectionState(copy, expected).state)
  }
})

test('退回位置给出的表号优先，跨表或缺少可靠定位时必须手选', () => {
  const ambiguous = { ...round, items: [
    { target: '备案表表一', requirement: '核对服务对象' },
    { target: '表二 05', requirement: '服务对象需明确。' },
    { target: '定级报告', requirement: '补充业务描述' },
  ] }
  const plan = portal.correctionPlan(event.comment, guides, before, filing, ambiguous)
  assert.deepEqual(plan.tasks.map(task => task.fieldId), ['', users, ''])
})

test('条件栏失去适用性不能生成答复，修改控制条件后须复核', () => {
  const control = 'form_t4_cloud_enabled'
  const conditional = [
    { fieldId: control, section: '云服务情况', validatorRule: { type: 'select', options: ['是', '否', '其他'] } },
    ...guides.map(guide => guide.fieldId === proof ? {
      ...guide, showWhen: { fieldId: control, option: '是', alternatives: ['其他'] },
    } : guide),
  ]
  const plan = portal.correctionPlan(event.comment, conditional, before, filing, round)
  const row = portal.correctionRows(plan, { ...values, [control]: '是' }, conditional)[4]
  row.task.confirmed = row.snapshot
  for (const condition of ['否', '其他']) {
    const updated = portal.correctionRows(plan, { ...values, [control]: condition }, conditional)[4]
    assert.equal(updated.done, false)
    assert.ok(!updated.reply)
  }
})

test('接收草稿时核验账号、办件、日期、版本和全部要求，不泄露其他范围的草稿', async () => {
  const { useFilingReplies } = await import('../src/lib/filingCorrections.ts')
  const incoming = { owner: 'A', round, proposals: [{ itemIndex: 1, reply: '人工核验后的建议' }] }
  const current = { owner: 'A', key: '本案', filingId, history: [event], version: 8 }
  for (const different of [
    { owner: 'B' }, { filingId: '另一备案' }, { history: [{ ...event, version: 8 }] },
    { history: [{ ...event, occurredAt: '2026-12-22T00:00:00Z' }] },
    { history: [{ ...event, correctionItems: [...items].reverse() }] },
  ]) {
    const replies = useFilingReplies(() => ({ ...current, ...different }), incoming)
    assert.ok(replies.transferIssue)
    assert.deepEqual(replies.suggestions, [])
    assert.ok(replies.blocked)
  }
})
