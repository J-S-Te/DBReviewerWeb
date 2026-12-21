import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { newBatch } from '../src/operator/assistant/batch.ts'
import { correctionPlan, correctionRows, correctionStateSnapshot, portalState } from '../src/operator/assistant/portalTasks.ts'
import {
  CORRECTION_STATE_KEY, decodeCorrectionState, revalidateCorrectionState, validateCorrectionState,
} from '../src/operator/assistant/correctionState.ts'
import {
  batchContent, contentFieldChanges, contentFingerprint, describeContentChanges, readTaskContent,
} from '../src/operator/assistant/platformTasks.ts'

const unit = '示例单位'
const owner = 'owner-test'
const filingId = '17171717-0000-0000-0000-000000000001'
const OCCURRED = '2026-12-18T08:00:00Z'
const opinion = '请核对服务对象并补充业务描述。'
const guides = [
  { fieldId: 'form_t2_05_users', section: '表二 05 服务对象', howToFill: '填写实际服务对象' },
  { fieldId: 'form_t2_04_business_description', section: '表二 04 业务描述', howToFill: '说明业务用途' },
  { fieldId: 'form_t6_01_name', section: '表六 01 数据名称', howToFill: '填写数据名称' },
  { fieldId: 'form_t1_01_unit_name', section: '表一 01 单位名称', howToFill: '填写单位全称' },
].map(item => ({ validatorRule: { type: 'text' }, ...item }))
const filing = { id: filingId, number: '备20260001', organizationName: unit, systemName: '示例系统', status: 'returned', level: '2' }
const expected = { taskId: 'task-correction-1', objectIndex: 0, sheetIndex: 0, guides, unit }

function memoryState() {
  const batch = newBatch()
  const values = { ...batch.objects[0].values, form_t2_05_users: '旧对象', form_t2_04_business_description: '原业务描述', form_t1_01_unit_name: unit }
  const plan = correctionPlan(opinion, guides, values, filing)
  plan.tasks[0].confirmed = correctionRows(plan, values, guides)[0].snapshot
  const state = portalState(owner, batch)
  state.selected = filing; state.text = opinion; state.opinionSource = filing; state.opinionEventAt = OCCURRED
  state.plan = plan; state.planOpinionAt = OCCURRED; state.sheet = batch.objects[0].sheets[0]
  state.applied = [{ fieldId: 'form_t2_05_users', before: '旧对象', after: '历史新对象' }]
  state.links.add(filingId)
  return { batch, values, state, snapshot: correctionStateSnapshot(state, expected) }
}

test('补正草稿快照保留公开摘要、原文、计划、自由任务、完成/已应用记录和 links，经严格校验往返', () => {
  const { values, state, snapshot } = memoryState()
  assert.equal(snapshot.version, 1)
  assert.equal(snapshot.taskId, expected.taskId)
  assert.equal(snapshot.sheetIndex, 0)
  assert.deepEqual(snapshot.selected, filing)
  assert.equal(snapshot.text, opinion)
  assert.equal(snapshot.plan.original, opinion)
  assert.equal(snapshot.plan.opinionEventAt, OCCURRED)
  assert.deepEqual(Object.keys(snapshot.plan.before).sort(), ['form_t1_01_unit_name', 'form_t2_04_business_description', 'form_t2_05_users'], '保留普通字段建单前快照供调整位置，仅跳过无关证明图')
  assert.equal(snapshot.plan.tasks.length, 2)
  assert.ok(snapshot.plan.tasks[0].confirmed, '完成核对快照可恢复')
  assert.deepEqual(snapshot.applied, [{ fieldId: 'form_t2_05_users', before: '旧对象', after: '历史新对象' }])
  assert.deepEqual(snapshot.links, [filingId])
  assert.equal(values.form_t2_05_users, '旧对象', '持久化快照不写正式 values')
  assert.equal(state.text, opinion)
  const raw = JSON.stringify(snapshot)
  const decoded = decodeCorrectionState(raw, { ...expected, guides: structuredClone(guides) })
  assert.equal(decoded.issue, undefined)
  assert.deepEqual(decoded.state, snapshot)
  const restoredPlan = { ...decoded.state.plan, source: decoded.state.plan.source }
  const rows = correctionRows(restoredPlan, values, guides)
  assert.equal(rows[0].done, true, '完成状态按快照恢复')
  assert.equal(rows[1].done, false)
  // 修改所依据的上下文或字段后，旧完成快照不再算完成。
  assert.equal(correctionRows(restoredPlan, { ...values, form_t2_04_business_description: '变化' }, guides)[0].done, false)
  // 允许手工任务位置为空或线下 external。
  const manual = structuredClone(snapshot)
  manual.plan.source = null; manual.plan.opinionEventAt = ''; manual.opinionSource = null; manual.opinionEventAt = ''
  manual.plan.tasks = [{ fieldId: '', quote: opinion, title: '人工确认补正位置', advice: '', confirmed: null },
    { fieldId: 'external', quote: '线下原件', title: '线下处理', advice: '带原件', confirmed: { form_t2_05_users: '旧对象' } }]
  assert.ok(validateCorrectionState(manual, expected).state)
})

test('错误版本、任务、对象、表六、引导、单位或损坏草稿安全忽略并提示，不返回可套用状态', () => {
  const { snapshot } = memoryState()
  assert.match(validateCorrectionState({ ...snapshot, version: 2 }, expected).issue, /版本不受支持/)
  assert.equal(validateCorrectionState({ ...snapshot, taskId: 'other' }, expected).issueCode, 'task')
  assert.equal(validateCorrectionState({ ...snapshot, objectIndex: 1 }, expected).issueCode, 'object')
  assert.equal(validateCorrectionState({ ...snapshot, sheetIndex: 1 }, expected).issueCode, 'sheet')
  const changedGuides = structuredClone(guides)
  changedGuides[0].howToFill = '新的填写说明'
  assert.equal(validateCorrectionState(snapshot, { ...expected, guides: changedGuides }).issueCode, 'guide')
  assert.equal(validateCorrectionState(snapshot, { ...expected, unit: '另一单位' }).issueCode, 'scope')
  assert.equal(validateCorrectionState({ ...snapshot, selected: { ...snapshot.selected, id: '../other' } }, expected).issueCode, 'scope')
  assert.equal(validateCorrectionState({ ...snapshot, selected: { ...snapshot.selected, status: '内部审核中' } }, expected).issueCode, 'scope')
  assert.equal(validateCorrectionState({ ...snapshot, plan: { ...snapshot.plan, tasks: [{ fieldId: 'proof_unknown', quote: 'x', title: 'x', advice: '', confirmed: null }] } }, expected).issueCode, 'corrupt')
  assert.equal(validateCorrectionState({ ...snapshot, plan: { ...snapshot.plan, opinionEventAt: '' } }, expected).issueCode, 'corrupt')
  assert.equal(validateCorrectionState({ ...snapshot, links: ['非正式标识'] }, expected).issueCode, 'corrupt')
  assert.equal(validateCorrectionState({ ...snapshot, applied: [{ fieldId: 'proof_unknown', before: '', after: 'x' }] }, expected).issueCode, 'corrupt')
  assert.match(decodeCorrectionState('{broken', expected).issue, /损坏.*已忽略/)
  assert.deepEqual(decodeCorrectionState(undefined, expected), {})
})

test('_correctionState 仅存对象保留元数据：往返/分片不丢失，不进入业务字段差异、校验输入或正式正式字段', () => {
  const { batch, snapshot } = memoryState()
  batch.objects[0].correctionState = snapshot
  const canonical = batchContent(batch)
  const map = canonical.objects[0].values
  assert.equal(typeof map[CORRECTION_STATE_KEY], 'string')
  assert.equal(Object.hasOwn(map, 'form_t2_04_business_description'), false, '补正原文不自动变成正式字段')
  assert.equal(Object.values(map).some(value => value === opinion), false, '原文只在保留元数据中')
  const restored = readTaskContent(canonical, guides)
  assert.equal(restored.objects[0].correctionRaw, map[CORRECTION_STATE_KEY])
  assert.equal(restored.objects[0].correctionState, undefined, '任务层不直接信任元数据，交由补正面板校验与平台核实')
  assert.equal(restored.objects[0].values.form_t2_05_users, undefined, '补正草稿不写正式 values')
  assert.deepEqual(batchContent(restored), canonical)
  const changed = batch.objects.map((object, index) => index === 0 ? { ...object, correctionState: { ...snapshot, text: snapshot.text + '更新' } } : object)
  const after = batchContent({ ...batch, objects: changed })
  assert.notEqual(contentFingerprint(canonical), contentFingerprint(after))
  assert.deepEqual(contentFieldChanges(canonical, after, guides), [])
  const summary = describeContentChanges(canonical, after)
  assert.equal(summary.fieldChanges, 0)
  assert.equal(summary.riskChanges, 0)
  assert.equal(summary.draftMetadataChanges, 1)
  assert.equal(summary.total, 1)
  assert.match(summary.text, /草稿元数据/)
  const long = { ...snapshot, text: '补'.repeat(10500) }
  const longContent = batchContent({ ...batch, objects: [{ ...batch.objects[0], correctionState: long }] })
  const longKeys = Object.keys(longContent.objects[0].values)
  assert.equal(longKeys.includes(CORRECTION_STATE_KEY), false)
  assert.equal(longKeys.some(key => key.startsWith('_chunk__correctionState_')), true)
  assert.equal(Object.values(longContent.objects[0].values).every(value => Array.from(value).length <= 10000), true)
  assert.equal(JSON.parse(readTaskContent(longContent, guides).objects[0].correctionRaw).text, long.text)
})

function mockPortal(t, options = {}) {
  const calls = []
  t.mock.method(globalThis, 'fetch', async url => {
    const text = String(url)
    calls.push(text)
    if (options.fail) return Response.json({ code: 'forbidden', message: '无权访问' }, { status: options.fail })
    if (text.includes('/review-history')) return Response.json({ items: options.history ?? [{
      action: 'return_for_correction', fromStatus: 'pending_final', toStatus: 'returned', operator: '审核员', comment: options.comment ?? opinion, occurredAt: options.occurredAt ?? OCCURRED,
    }] })
    return Response.json({ ...filing, ...(options.filing ?? {}) })
  })
  return calls
}

test('恢复时按当前单位重新获取正式备案与公开退回事件：仅同一退回轮次可续办，并刷新最新公开摘要', async t => {
  const { snapshot } = memoryState()
  const calls = mockPortal(t, { filing: { systemName: '正式最新名称', number: '备20260009', level: '3' } })
  const result = await revalidateCorrectionState(snapshot, expected, new AbortController().signal)
  assert.equal(result.status, 'valid')
  assert.equal(calls.length, 2)
  assert.match(calls[0], new RegExp('/operator/filings/' + filingId))
  assert.match(calls[0], new RegExp('organization=' + encodeURIComponent(unit)))
  assert.match(calls[1], /review-history/)
  assert.equal(result.state.selected.systemName, '正式最新名称')
  assert.equal(result.state.selected.number, '备20260009')
  assert.equal(result.state.selected.level, '3')
  assert.equal(result.state.plan.source.systemName, '正式最新名称')
  assert.equal(result.state.text, opinion)
  assert.deepEqual(result.state.applied, snapshot.applied)
  assert.ok(result.state.plan.tasks[0].confirmed)
})

test('已重提/已批准/已注销或公开意见更新时降级只读，不自动当作仍可补正、不清除正式决定', async t => {
  const { snapshot } = memoryState()
  for (const status of ['pending_final', 'approved', 'withdrawn']) {
    const calls = mockPortal(t, { filing: { status } })
    const result = await revalidateCorrectionState(snapshot, expected, new AbortController().signal)
    assert.equal(result.status, 'stale')
    assert.equal(result.code, 'formal_unavailable')
    assert.match(result.message, /不再是可继续补正.*只读.*不会自动采用、写入或清除/)
    assert.equal(calls.length, 1, '状态不再退回时不读取或采用旧意见')
    assert.equal(result.state.selected.status, status, '只刷新最新公开摘要供只读展示')
    assert.equal(result.state.plan.source.status, status)
    assert.equal(result.state.text, snapshot.text)
    assert.equal(snapshot.selected.status, 'returned', '纯核实函数不改传入原草稿')
    t.mock.restoreAll()
  }
  const cancelledCalls = mockPortal(t, { filing: { cancelledAt: '2026-12-19T00:00:00Z' } })
  const cancelled = await revalidateCorrectionState(snapshot, expected, new AbortController().signal)
  assert.equal(cancelled.code, 'formal_unavailable')
  assert.match(cancelled.message, /已注销/)
  assert.equal(cancelledCalls.length, 1)
  t.mock.restoreAll()
  const changedComment = mockPortal(t, { comment: '新的一轮意见，请补充其他内容。' })
  const changed = await revalidateCorrectionState(snapshot, expected, new AbortController().signal)
  assert.equal(changed.status, 'stale')
  assert.equal(changed.code, 'opinion_changed')
  assert.match(changed.message, /公开退回意见或退回轮次已更新.*只读/)
  assert.deepEqual(changed.state, snapshot, '旧草稿只读保留，不自动清除或改动正式决定')
  assert.equal(changedComment.length, 2)
  t.mock.restoreAll()
  mockPortal(t, { occurredAt: '2026-12-20T08:00:00Z' })
  const newRound = await revalidateCorrectionState(snapshot, expected, new AbortController().signal)
  assert.equal(newRound.code, 'opinion_changed', '同文但新的公开退回事件也不能沿用旧计划')
  t.mock.restoreAll()
  mockPortal(t, { history: [{ action: 'submit', fromStatus: 'returned', toStatus: 'pending_final', operator: '经办人', occurredAt: OCCURRED }] })
  const missing = await revalidateCorrectionState(snapshot, expected, new AbortController().signal)
  assert.equal(missing.code, 'opinion_unavailable')
  assert.match(missing.message, /只读/)
})

test('网络/权限无法重新核实只读提示；手动无正式 id 草稿不需联网；历史复用记录与补正来源分别核实', async t => {
  const { snapshot } = memoryState()
  mockPortal(t, { fail: 403 })
  const unavailable = await revalidateCorrectionState(snapshot, expected, new AbortController().signal)
  assert.equal(unavailable.status, 'unavailable')
  assert.equal(unavailable.code, 'unavailable')
  assert.match(unavailable.message, /无法从当前账号单位重新核实.*只读.*不会自动采用、写入或清除/)
  assert.deepEqual(unavailable.state, snapshot)
  t.mock.restoreAll()
  const manual = { ...snapshot, selected: null, opinionSource: null, opinionEventAt: '', plan: { ...snapshot.plan, source: null, opinionEventAt: '' }, links: [] }
  const fetch = t.mock.method(globalThis, 'fetch', async () => { throw new Error('手动草稿不应联网') })
  const offline = await revalidateCorrectionState(manual, expected, new AbortController().signal)
  assert.equal(offline.status, 'valid')
  assert.equal(fetch.mock.callCount(), 0)
  t.mock.restoreAll()
  // 历史复用所选 approved 记录只作只读摘要来源；只要真正承载补正计划的 returned 来源仍同轮次，就可续办。
  const otherId = '17171717-0000-0000-0000-000000000002'
  const selectedHistory = { id: otherId, number: '旧备案', organizationName: unit, systemName: '旧系统', status: 'approved', level: '1' }
  const two = { ...snapshot, selected: selectedHistory }
  const calls = []
  t.mock.method(globalThis, 'fetch', async url => {
    const text = String(url); calls.push(text)
    if (text.includes('/review-history')) return Response.json({ items: [{ action: 'return_for_correction', fromStatus: 'pending_final', toStatus: 'returned', operator: '审核员', comment: opinion, occurredAt: OCCURRED }] })
    return Response.json(text.includes(otherId) ? selectedHistory : filing)
  })
  const historyOnly = await revalidateCorrectionState(two, expected, new AbortController().signal)
  assert.equal(historyOnly.status, 'valid')
  assert.equal(historyOnly.state.selected.status, 'approved')
  assert.equal(calls.filter(url => url.includes('/review-history')).length, 1)
})

test('平台宿主接线：状态经校验后走既有 save/Saver，不写正式字段；删表六/对象移动隔离；旧本机模式无平台 emit', () => {
  const workbench = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
  const portal = readFileSync(new URL('../src/operator/assistant/PortalCorrection.vue', import.meta.url), 'utf8')
  assert.match(workbench, /:task-id="activeTask\?\.id \|\| ''" :correction-raw="currentCorrectionRaw"/)
  assert.match(workbench, /@correction="saveCorrectionState"/)
  assert.match(workbench, /validateCorrectionState\(next, \{ taskId: activeTask\.value\.id, objectIndex: index,/)
  assert.match(workbench, /sheetIndex: target\.current, guides: guides\.value, unit \}\)/)
  assert.match(workbench, /target\.correctionState = checked\.state/)
  assert.match(workbench, /delete target\.correctionRaw/)
  assert.match(workbench, /save\('更新补正草稿', 'web-correction'\)/)
  assert.match(workbench, /save\('清除补正草稿', 'web-correction'\)/)
  const handler = workbench.slice(workbench.indexOf('function saveCorrectionState('), workbench.indexOf('function mergeFields('))
  assert.doesNotMatch(handler, /batchPart\(|values\[|taskSaveState\.value\s*=/, '补正草稿不写正式字段或伪造平台保存状态')
  assert.doesNotMatch(handler, /\.flush\(|\.notifyChange\(/, '只调用 save() 由既有 Saver 防抖和回执决定')
  assert.match(workbench, /if \(kind === 'sheet'\) \{[\s\S]*?delete subject\.value\.correctionState; delete subject\.value\.correctionRaw/)
  assert.match(workbench, /if \(object\.correctionState\) object\.correctionState = \{ \.\.\.object\.correctionState, objectIndex: position \}/)
  assert.match(portal, /if \(!props\.taskId\).*?return/s)
  assert.match(portal, /emit\('correction', snapshot\)/)
  assert.match(portal, /revalidateCorrectionState\(saved, expectedContext\(\), signal\)/)
  assert.match(portal, /不会自动修改、写入或清除平台正式决定/)
  assert.match(portal, /旧版本机模式：规则只在本页内存拆解/)
  const applyFn = portal.slice(portal.indexOf('function apply()'), portal.indexOf('function materials('))
  assert.doesNotMatch(applyFn, /fetch\(|api\(|loadFiling|returnedOpinion/, '带入仅修改当前工作草稿，不调用正式案件接口')
})
