import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { ApiError } from '../src/lib/api.ts'
import { CheckBlockedError } from '../src/operator/assistant/platformChecks.ts'
import {
  FactConfirmContractError, PlatformFactConfirmController, confirmTaskFact, factConfirmFailure, mergeFactConfirmation,
  validateFactConfirmReceipt,
} from '../src/operator/assistant/platformFacts.ts'

const target = { taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', extraSheets: 1 }
const unitFields = ['form_cover_unit_name', 'form_t1_01_unit_name', 'report_sign_unit']
const objectFields = ['form_t2_01_system_name', 'report_title_name']
function receipt(overrides = {}) {
  return { taskId: 'task-1', revision: 6, fact: 'unit', affectedFieldIds: [...unitFields], ...overrides }
}
function detail(revision = 6) {
  return { id: 'task-1', title: '任务', status: 'active', resourceVersion: 'rv-1', currentRevision: revision,
    createdAt: '2026-12-18T10:00:00Z', updatedAt: '2026-12-18T12:00:00Z', content: { schemaVersion: 1, shared: {}, objects: [], selected: 0 } }
}

test('事实确认回执严格校验 exact字段、任务/fact、正整数修订与字典序唯一目标字段，不接受完整内容别名', () => {
  const verified = validateFactConfirmReceipt(receipt(), { taskId: 'task-1', fact: 'unit' })
  assert.deepEqual(verified, receipt()); assert.notEqual(verified.affectedFieldIds, receipt().affectedFieldIds)
  const bad = [
    receipt({ operationId: 'fact-confirm-1' }), receipt({ content: {} }), receipt({ receiptRevision: 6 }), receipt({ taskId: 'other' }),
    receipt({ revision: 0 }), receipt({ revision: 6.5 }), receipt({ fact: 'object' }), receipt({ affectedFieldIds: [] }),
    receipt({ affectedFieldIds: ['report_sign_unit', 'form_cover_unit_name'] }),
    receipt({ affectedFieldIds: ['form_cover_unit_name', 'form_cover_unit_name'] }), receipt({ affectedFieldIds: ['form_cover_unit_name', ''] }),
  ]
  for (const value of bad) assert.throws(() => validateFactConfirmReceipt(value, { taskId: 'task-1', fact: 'unit' }), FactConfirmContractError)
  const replay = validateFactConfirmReceipt(receipt({ revision: 3 }), { taskId: 'task-1', fact: 'unit' })
  assert.equal(replay.revision, 3, '幂等重放可返回早于当前预期的原回执修订')
})

test('事实确认 POST 只访问 /facts/confirm，无 query；紧凑响应不含内容，不作为完整任务详情', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json(receipt(), { status: 200 }) })
  await confirmTaskFact('task /1', { expectedRevision: 5, operationId: 'fact-confirm-1', fact: 'unit', value: '示例单位' })
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task%20%2F1/facts/confirm'); assert.equal(calls[0].method, 'POST'); assert.equal(calls[0].url.includes('?'), false)
  assert.deepEqual(JSON.parse(calls[0].body), { expectedRevision: 5, operationId: 'fact-confirm-1', fact: 'unit', value: '示例单位' })
})

function setup(overrides = {}) {
  const states = [], calls = { prepare: 0, confirm: [], get: [], targets: [] }
  let confirmImpl = overrides.confirm ?? (async () => receipt(overrides.receipt))
  let getImpl = overrides.get ?? (async () => detail(overrides.detailRevision ?? 6))
  const controller = new PlatformFactConfirmController({
    prepare: async () => { calls.prepare++; if (overrides.prepareError) throw overrides.prepareError; return overrides.target ?? target },
    onTarget: value => calls.targets.push(value),
    onState: state => states.push(state),
    confirmFact: async (taskId, input, signal) => { calls.confirm.push({ taskId, input: { ...input }, signal }); return await confirmImpl(taskId, input, signal) },
    getTask: async (taskId, signal) => { calls.get.push({ taskId, signal }); return await getImpl(taskId, signal) },
    makeId: (() => { let n = 0; return prefix => prefix + '-' + (++n) })(),
  })
  return { controller, states, calls, setConfirm(fn) { confirmImpl = fn }, setGet(fn) { getImpl = fn } }
}

test('确认成功：先保存闸门→unit省略objectIndex→回执500ms无轮询→GET最新详情；非unit带当前对象序号，操作号新生成', async () => {
  const unit = setup(); const done = await unit.controller.confirm({ fact: 'unit', value: '示例单位' })
  assert.ok(done); assert.deepEqual(done.receipt, receipt()); assert.equal(done.detail.currentRevision, 6); assert.equal(done.target.taskId, 'task-1')
  assert.equal(unit.calls.prepare, 1); assert.equal(unit.calls.targets.length, 1)
  assert.deepEqual(unit.calls.confirm[0].input, { expectedRevision: 5, operationId: 'fact-confirm-1', fact: 'unit', value: '示例单位' })
  assert.equal('objectIndex' in unit.calls.confirm[0].input, false, 'unit事实可省略对象参数')
  assert.equal(unit.calls.confirm[0].taskId, 'task-1'); assert.equal(unit.calls.confirm[0].signal instanceof AbortSignal, true)
  assert.equal(unit.calls.get.length, 1); assert.equal(unit.calls.get[0].taskId, 'task-1')
  assert.equal(unit.calls.get[0].signal instanceof AbortSignal, true)
  assert.equal(unit.states.some(state => state.phase === 'preparing' && state.busy && !state.receipt), true)
  assert.equal(unit.states.some(state => state.phase === 'confirming' && state.pendingKind === 'confirm' && state.busy), true)
  assert.equal(unit.states.some(state => state.phase === 'reloading' && state.pendingKind === 'reload' && state.busy), true)
  assert.equal(unit.states.at(-1).phase, 'success'); assert.equal(unit.states.at(-1).busy, false); assert.equal(unit.states.at(-1).pendingKind, undefined)
  assert.deepEqual(unit.states.at(-1).receipt, receipt())
  const other = setup({ target: { ...target, objectIndex: 2, revision: 7 }, receipt: { fact: 'object', affectedFieldIds: [...objectFields], revision: 8 }, detailRevision: 8 })
  const outcome = await other.controller.confirm({ fact: 'object', value: '新系统' })
  assert.equal(outcome.receipt.fact, 'object'); assert.equal(outcome.detail.currentRevision, 8); assert.equal(outcome.target.objectIndex, 2)
  assert.deepEqual(other.calls.confirm[0].input, { expectedRevision: 7, operationId: 'fact-confirm-1', fact: 'object', value: '新系统', objectIndex: 2 })
  assert.equal(other.states.some(state => state.phase === 'success' && state.pendingKind === undefined), true)
})

test('未确认结果保留同操作号/同载荷手动重试；回执后 GET 失败只重试 GET，不重复 POST', async () => {
  let first = true
  const uncertain = setup({ confirm: async () => { if (first) { first = false; throw new TypeError('network lost') } return receipt() } })
  assert.equal(await uncertain.controller.confirm({ fact: 'unit', value: '示例单位' }), null)
  assert.equal(uncertain.states.at(-1).phase, 'error'); assert.equal(uncertain.states.at(-1).pendingKind, 'confirm'); assert.equal(uncertain.states.at(-1).errorKind, 'uncertain')
  assert.match(uncertain.states.at(-1).error, /结果未确认.*不会自动重试或改值.*重试核对（沿用原操作号与相同请求）/)
  assert.equal(uncertain.calls.confirm.length, 1); assert.equal(uncertain.calls.get.length, 0)
  assert.equal(await uncertain.controller.confirm({ fact: 'unit', value: '已改动' }), null, '不得用不同值偷换未确认操作')
  assert.equal(uncertain.calls.confirm.length, 1); assert.match(uncertain.states.at(-1).error, /上次事实确认结果尚未确认.*沿用原事实键、当前值和操作号重试核对/)
  const result = await uncertain.controller.retry()
  assert.equal(result.receipt.revision, 6); assert.equal(uncertain.calls.prepare, 1, '重试不重新保存或改基准修订')
  assert.equal(uncertain.calls.confirm.length, 2)
  assert.deepEqual(uncertain.calls.confirm[1].input, uncertain.calls.confirm[0].input, '同操作号、同载荷')
  assert.equal(uncertain.calls.get.length, 1); assert.equal(uncertain.states.at(-1).pendingKind, undefined)
  // 已收到回执但首次 GET 详情失败：仅重试 GET。
  let getFirst = true
  const reload = setup({ get: async () => { if (getFirst) { getFirst = false; throw new TypeError('detail unavailable') } return detail(6) } })
  assert.equal(await reload.controller.confirm({ fact: 'unit', value: '示例单位' }), null)
  assert.equal(reload.states.at(-1).phase, 'error'); assert.equal(reload.states.at(-1).pendingKind, 'reload'); assert.equal(reload.states.at(-1).errorKind, 'reload_failed')
  assert.match(reload.states.at(-1).error, /已返回事实确认回执（第 6 版）.*重新读取最新任务详情失败.*只重试 GET，不会重复确认提交/)
  assert.equal(reload.calls.confirm.length, 1); assert.equal(reload.calls.get.length, 1)
  const recovered = await reload.controller.retry()
  assert.equal(recovered.receipt.revision, 6); assert.equal(reload.calls.confirm.length, 1, '绝不重复 POST'); assert.equal(reload.calls.get.length, 2); assert.equal(reload.calls.prepare, 1)
  assert.equal(reload.states.at(-1).phase, 'success'); assert.equal(reload.states.at(-1).pendingKind, undefined)
})

test('保存前置、值校验失败、未知事实、冲突、操作号碰撞、配额、校验服务失败均不改值不确认同步且零写入；只有不确定错误保留重试', async () => {
  for (const error of [new CheckBlockedError('当前任务存在版本冲突，未启动检查。', 'conflict'), new CheckBlockedError('保存失败', 'save_failed')]) {
    const blocked = setup({ prepareError: error }); assert.equal(await blocked.controller.confirm({ fact: 'unit', value: '新单位' }), null)
    assert.equal(blocked.calls.confirm.length, 0); assert.equal(blocked.states.at(-1).busy, false); assert.equal(blocked.states.at(-1).pendingKind, undefined)
  }
  const cases = [
    [new ApiError(400, 'invalid_fact_value', '值校验失败'), 'validation', /事实确认值校验未通过.*未写入任何字段.*其他栏没有被提前改写.*未消耗操作号/, undefined],
    [new ApiError(400, 'unknown_fact', '未知事实'), 'unknown_fact', /找不到该事实组.*未同步任何字段/, undefined],
    [new ApiError(400, 'invalid_input', 'bad'), 'invalid', /未确认同步也未改写任何字段/, undefined],
    [new ApiError(409, 'revision_conflict', '冲突', { currentRevision: 6 }), 'conflict', /任务版本已变化（平台当前第 6 版）.*未执行，未改写任何字段.*不自动重试/, undefined],
    [new ApiError(409, 'resource_version_mismatch', 'rv'), 'conflict', /资源版本.*不一致.*未执行、未改写任何字段.*不会静默降级或自动重试/, undefined],
    [new ApiError(409, 'operation_conflict', 'op'), 'operation_conflict', /操作号.*冲突.*未写入本次变更.*不会自动换号重试或改值/, undefined],
    [new ApiError(409, 'quota_exceeded', '配额', { code: 'quota_exceeded', dimension: 'revisions', limit: 300 }), 'quota', /修订数量已达上限（300 版）.*本次写入未发生/, undefined],
    [new ApiError(504, 'assistant_timeout', 'timeout'), 'timeout', /校验超时.*未写入任何字段.*不自动确认/, undefined],
    [new ApiError(502, 'assistant_failed', 'failed'), 'failed', /校验异常.*未写入任何字段.*手动重试/, undefined],
    [new ApiError(503, 'assistant_unavailable', 'unavailable'), 'unavailable', /校验服务未配置或暂不可用.*未写入任何字段.*未提前改写其他栏/, undefined],
    [new ApiError(404, 'not_found', 'missing'), 'not_found', /不存在.*未改写任何字段/, undefined],
    [new ApiError(403, 'permission_denied', 'denied'), 'unavailable', /无权确认.*未同步任何字段/, undefined],
    [new ApiError(503, 'storage_unavailable', 'storage'), 'unavailable', /确认结果未确认.*不会自动重试或改值.*沿用原操作号/, 'confirm'],
    [new FactConfirmContractError('事实确认回执格式无效'), 'failed', /格式无效.*未确认同步成功，也不自动改值/, undefined],
  ]
  for (const [error, kind, pattern, pending] of cases) {
    const s = setup({ confirm: async () => { throw error } }); assert.equal(await s.controller.confirm({ fact: 'unit', value: '新单位' }), null)
    const state = s.states.at(-1); assert.equal(state.errorKind, kind); assert.equal(state.busy, false); assert.equal(state.pendingKind, pending); assert.equal(state.receipt, undefined)
    assert.match(state.error, pattern); assert.equal(s.calls.confirm.length, 1); assert.equal(s.calls.get.length, 0, '未取得可信回执不读取/不确认同步'); assert.equal(s.calls.prepare, 1)
    assert.equal(s.states.some(item => item.phase === 'success'), false)
  }
  const badReceipt = setup({ confirm: async () => receipt({ affectedFieldIds: ['report_sign_unit', 'form_cover_unit_name'] }) })
  assert.equal(await badReceipt.controller.confirm({ fact: 'unit', value: '新单位' }), null)
  assert.equal(badReceipt.states.at(-1).pendingKind, undefined); assert.equal(badReceipt.calls.get.length, 0); assert.equal(badReceipt.calls.confirm.length, 1)
  assert.match(factConfirmFailure(new ApiError(400, 'invalid_fact_value', 'x')).message, /不会提前|没有被提前改写/)
})

test('回执后合并：只把平台同事实写入应用到本地未改动的目标字段；期间本地新编辑、其他字段/对象/表六及 reserved 元数据原样保留', () => {
  const base = { schemaVersion: 1, selected: 0, shared: { form_cover_unit_name: '旧单位', form_t1_01_unit_name: '旧单位', other_shared: '保留共享' },
    objects: [
      { values: { report_sign_unit: '旧单位', form_t2_01_system_name: '系统A', _guidanceState: 'meta-base' }, sheets: [{ form_t6_01_name: '数据A' }] },
      { values: { report_sign_unit: '旧单位', form_t2_01_system_name: '系统B' }, sheets: [{ form_t6_01_name: '数据B' }] },
    ] }
  const confirmed = structuredClone(base)
  confirmed.shared.form_cover_unit_name = '新单位'; confirmed.shared.form_t1_01_unit_name = '新单位'; confirmed.shared.other_shared = '平台不应改这里'
  confirmed.objects[0].values.report_sign_unit = '新单位'; confirmed.objects[1].values.report_sign_unit = '新单位'
  const current = structuredClone(base)
  current.shared.form_cover_unit_name = '本地新封面'; current.objects[1].values.report_sign_unit = '本地新落款'; current.shared.other_shared = '本地改其他字段'
  current.objects[0].values.form_t2_01_system_name = '系统A本地修改'; current.objects[0].values._guidanceState = 'meta-local'; current.objects[1].sheets[0].form_t6_01_name = '本地改数据B'
  const merged = mergeFactConfirmation(base, confirmed, current, unitFields)
  assert.equal(merged.content.shared.form_cover_unit_name, '本地新封面', '本地已编辑目标字段不被服务器旧同步覆盖')
  assert.equal(merged.content.shared.form_t1_01_unit_name, '新单位', '本地未改的共享单位字段采用平台确认值')
  assert.equal(merged.content.objects[0].values.report_sign_unit, '新单位', '单位事实跨对象同步到未改动的对象0落款')
  assert.equal(merged.content.objects[1].values.report_sign_unit, '本地新落款', '对象1本地新编辑保留')
  assert.equal(merged.content.shared.other_shared, '本地改其他字段', '不在回执目标组的其他字段绝不采用服务端变化，也不丢本地值')
  assert.equal(merged.content.objects[0].values.form_t2_01_system_name, '系统A本地修改')
  assert.equal(merged.content.objects[0].values._guidanceState, 'meta-local'); assert.equal(merged.content.objects[1].sheets[0].form_t6_01_name, '本地改数据B')
  assert.deepEqual(merged.applied.sort(), ['objects/0/report_sign_unit', 'shared/form_t1_01_unit_name'].sort())
  assert.deepEqual(merged.preserved.sort(), ['objects/1/report_sign_unit', 'shared/form_cover_unit_name'].sort())
  assert.equal(base.objects[0].values.report_sign_unit, '旧单位', '纯函数不修改基线/当前输入')
  // 非 unit 事实只合并当前对象同事实目标；本地无编辑时得到准确同步结果。
  const objBase = { schemaVersion: 1, selected: 0, shared: { cover: 'c' }, objects: [{ values: { form_t2_01_system_name: '旧', report_title_name: '旧标题', other: '旧其他' }, sheets: [{}] },
    { values: { form_t2_01_system_name: '对象2旧', report_title_name: '对象2标题' }, sheets: [] }] }
  const objConfirmed = structuredClone(objBase); objConfirmed.objects[0].values.form_t2_01_system_name = '新'; objConfirmed.objects[0].values.report_title_name = '新标题'
  const objMerged = mergeFactConfirmation(objBase, objConfirmed, structuredClone(objBase), objectFields)
  assert.deepEqual(objMerged.applied.sort(), ['objects/0/form_t2_01_system_name', 'objects/0/report_title_name'].sort()); assert.deepEqual(objMerged.preserved, [])
  assert.deepEqual(objMerged.content.objects[1], objBase.objects[1], '其他对象完全不变')
})

test('工作台接线：字段指引确认/重试显式触发、成功合并后保持本地编辑、失败不改值；只调用 facts/confirm 与 GET 详情，无正式提交/模型调用', () => {
  const workbench = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
  const field = readFileSync(new URL('../src/operator/assistant/FilingField.vue', import.meta.url), 'utf8')
  const client = readFileSync(new URL('../src/operator/assistant/platformFacts.ts', import.meta.url), 'utf8')
  assert.match(workbench, /new PlatformFactConfirmController\(\{[\s\S]*?prepare: \(\) => platformCheckTarget\(\),[\s\S]*?onTarget: \(\) => \{ factBaseContent = batchSnapshot\(batch\.value\) \}/)
  assert.match(workbench, /factController\.confirm\(\{ fact: guide\.fact, value \}\)/)
  assert.match(workbench, /await factController\.retry\(\)/)
  assert.match(workbench, /mergeFactConfirmation\(factBaseContent, confirmedCanonical, currentCanonical, receipt\.affectedFieldIds\)/)
  assert.match(workbench, /saver\.attachRecovered\(detail, confirmedCanonical, merged\.content\)[\s\S]*?save\('事实确认期间的新编辑', 'web-edit'\)/)
  assert.match(workbench, /已确认当前值并同步同事实 ' \+ receipt\.affectedFieldIds\.length \+ ' 栏到平台第 ' \+ receipt\.revision \+ ' 版'/)
  assert.match(workbench, /if \(factConfirmHold\.value \|\| resourceRefreshHold\.value\) return/, '确认/待核对重试期间自动保存暂停，避免与确认争抢修订')
  assert.match(workbench, /@confirm-fact="confirmFact\(field\)"/)
  assert.match(workbench, /factConfirmState\.pendingKind === 'confirm' \? '重试核对事实确认结果（沿用原操作号）'/)
  assert.match(workbench, /factConfirmState\.pendingKind === 'confirm' \? '重试核对事实确认结果（沿用原操作号）' : '重试读取最新任务（不重复提交）'/)
  assert.match(field, /v-if="canConfirmFact"/); assert.match(field, /@click\.stop="emit\('confirmFact'\)"/)
  assert.match(field, /!!props\.guide\.fact && !!props\.value\.trim\(\) && !props\.inactive/)
  assert.match(field, /确认当前值并同步同事实组/); assert.match(field, /填入本空/); assert.match(field, /不会替换“填入本空”操作/)
  assert.match(field, /guide\.fact === 'unit'[\s\S]*?包括共享封面、表一以及所有定级对象中的报告落款单位等跨对象字段/)
  assert.match(field, /仅同步当前定级对象内的同事实字段，不会修改单位事实、其他定级对象或表六/)
  assert.match(client, /TASKS \+ '\/' \+ encodeURIComponent\(taskId\) \+ '\/facts\/confirm'/)
  assert.match(client, /method: 'POST', apiRoot: ROOT, body: input, signal/)
  assert.doesNotMatch(client, /savePlatformTask|restoreAndLoadTask|createPlatformTask|requestTaskPreflight|assistantRequest|business.*case|handoffs/)
  assert.doesNotMatch(client, /setTimeout|setInterval|schedule\(/, '失败后不自动重试')
  const confirmHandler = workbench.slice(workbench.indexOf('async function confirmFact('), workbench.indexOf('async function retryFactConfirm('))
  assert.equal((confirmHandler.match(/factController\.confirm\(/g) || []).length, 1); assert.doesNotMatch(confirmHandler, /while\s*\(|for\s*\(|setTimeout|setInterval/)
  assert.doesNotMatch(client, /api\([^)]*\/save|\/preflight|\/exports|\/handoffs|\/cases|\/submit/)
})

test('主动整改在保存等待期间切换任务、对象、资源或修订时不发起事实同步', async () => {
  for (const change of [{ taskId: 'task-2' }, { objectIndex: 2 }, { resourceVersion: 'rv-2' }, { revision: 6 }]) {
    const { controller, calls, states } = setup({ target: { ...target, ...change } })
    const result = await controller.confirm({ fact: 'unit', value: '合成单位', preview: target })
    assert.equal(calls.confirm.length, 0)
    assert.equal(result, null)
    assert.equal(states.at(-1).busy, false)
    assert.match(states.at(-1).error, /重新/)
  }
})
