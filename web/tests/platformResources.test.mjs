import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { ApiError } from '../src/lib/api.ts'
import { CheckBlockedError, checkErrorMessage } from '../src/operator/assistant/platformChecks.ts'
import { deepCheckFailure } from '../src/operator/assistant/platformDeepChecks.ts'
import {
  PlatformResourceRefreshController, ResourceRefreshContractError, refreshTaskResourceVersion, resourceRefreshFailure, validateResourceRefreshReceipt,
} from '../src/operator/assistant/platformResources.ts'

const target = { taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-old', extraSheets: 1 }
function receipt(overrides = {}) { return { taskId: 'task-1', revision: 6, previousResourceVersion: 'rv-old', resourceVersion: 'rv-new', changed: true, ...overrides } }
function detail(revision = 6, resourceVersion = 'rv-new') { return { id: 'task-1', title: '任务', status: 'active', resourceVersion, currentRevision: revision,
  createdAt: '2026-12-18T10:00:00Z', updatedAt: '2026-12-18T12:00:00Z', content: { schemaVersion: 1, shared: {}, objects: [], selected: 0 } } }

test('刷新回执严格校验 exact五字段、真实增版/同版本及版本自洽；不虚报成功或接受别名', () => {
  assert.deepEqual(validateResourceRefreshReceipt(receipt(), target), receipt())
  const latest = validateResourceRefreshReceipt(receipt({ revision: 5, previousResourceVersion: 'rv-old', resourceVersion: 'rv-old', changed: false }), target)
  assert.equal(latest.changed, false); assert.equal(latest.revision, 5); assert.equal(latest.resourceVersion, 'rv-old')
  const replay = validateResourceRefreshReceipt(receipt({ revision: 5, previousResourceVersion: 'rv-old', resourceVersion: 'rv-old', changed: false }), { taskId: 'task-1', revision: 5, resourceVersion: 'rv-old' })
  assert.equal(replay.changed, false)
  const bad = [
    receipt({ operationId: 'resource-refresh-1' }), receipt({ updated: true }), receipt({ didUpdate: true }), receipt({ taskId: 'other' }),
    receipt({ revision: 5 }), receipt({ revision: 7 }), receipt({ resourceVersion: 'rv-old' }), receipt({ previousResourceVersion: 'rv-other' }),
    receipt({ revision: 5, resourceVersion: 'rv-new', changed: false }),
    receipt({ revision: 5, resourceVersion: 'rv-old', changed: false, previousResourceVersion: 'rv-other' }), receipt({ revision: 6, resourceVersion: 'rv-old', changed: false }),
    receipt({ changed: 'true' }), receipt({ revision: 6.5 }), receipt({ resourceVersion: '' }), receipt({ previousResourceVersion: 3 }),
  ]
  for (const value of bad) assert.throws(() => validateResourceRefreshReceipt(value, target), ResourceRefreshContractError)
})

test('刷新 POST 只携带 expectedRevision/operationId，无 query 或客户端版本/内容；成功不把紧凑回执直接当详情', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json(receipt(), { status: 200 }) })
  await refreshTaskResourceVersion('task /1', { expectedRevision: 5, operationId: 'resource-refresh-1' })
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task%20%2F1/refresh-resource-version'); assert.equal(calls[0].method, 'POST'); assert.equal(calls[0].url.includes('?'), false)
  assert.deepEqual(JSON.parse(calls[0].body), { expectedRevision: 5, operationId: 'resource-refresh-1' })
})

function setup(overrides = {}) {
  const states = [], calls = { prepare: 0, post: [], get: [] }
  let postImpl = overrides.post ?? (async () => receipt(overrides.receipt))
  let getImpl = overrides.get ?? (async () => detail(overrides.detailRevision ?? (overrides.receipt?.changed === false ? 5 : 6), overrides.detailVersion ?? (overrides.receipt?.changed === false ? 'rv-old' : 'rv-new')))
  const controller = new PlatformResourceRefreshController({
    prepare: async () => { calls.prepare++; if (overrides.prepareError) throw overrides.prepareError; return overrides.target ?? target },
    onState: state => states.push(state),
    refreshResource: async (taskId, input, signal) => { calls.post.push({ taskId, input: { ...input }, signal }); return await postImpl(taskId, input, signal) },
    getTask: async (taskId, signal) => { calls.get.push({ taskId, signal }); return await getImpl(taskId, signal) },
    makeId: (() => { let n = 0; return prefix => prefix + '-' + (++n) })(),
  })
  return { controller, states, calls, setPost(fn) { postImpl = fn }, setGet(fn) { getImpl = fn } }
}

test('成功刷新：保存闸门→单次POST→回执后GET最新详情，changed=true真实增版新版本；changed=false仅已是最新不虚报', async () => {
  const changed = setup(); const done = await changed.controller.refresh()
  assert.ok(done); assert.deepEqual(done.receipt, receipt()); assert.equal(done.detail.currentRevision, 6); assert.equal(done.detail.resourceVersion, 'rv-new'); assert.equal(done.target, target)
  assert.equal(changed.calls.prepare, 1); assert.deepEqual(changed.calls.post[0].input, { expectedRevision: 5, operationId: 'resource-refresh-1' })
  assert.equal(changed.calls.post[0].taskId, 'task-1'); assert.equal(changed.calls.post[0].signal instanceof AbortSignal, true); assert.equal(changed.calls.get.length, 1); assert.equal(changed.calls.get[0].taskId, 'task-1')
  assert.equal(changed.states.some(state => state.phase === 'preparing' && state.busy), true); assert.equal(changed.states.some(state => state.phase === 'refreshing' && state.pendingKind === 'refresh'), true); assert.equal(changed.states.some(state => state.phase === 'reloading' && state.pendingKind === 'reload'), true)
  assert.equal(changed.states.at(-1).phase, 'success'); assert.equal(changed.states.at(-1).busy, false); assert.equal(changed.states.at(-1).pendingKind, undefined); assert.equal(changed.states.at(-1).receipt.changed, true)
  const same = setup({ receipt: { revision: 5, previousResourceVersion: 'rv-old', resourceVersion: 'rv-old', changed: false } }); const latest = await same.controller.refresh()
  assert.ok(latest); assert.equal(latest.receipt.changed, false); assert.equal(latest.receipt.revision, 5); assert.equal(latest.receipt.resourceVersion, 'rv-old'); assert.equal(latest.detail.currentRevision, 5); assert.equal(latest.detail.resourceVersion, 'rv-old')
  assert.equal(same.calls.post.length, 1); assert.equal(same.calls.get.length, 1); assert.equal(same.states.at(-1).phase, 'success')
})

test('仅手动同号重试：网络/429/助手不可用保留原操作号与原 expectedRevision，重试不重新保存；回执后 GET 失败只重试 GET', async () => {
  for (const error of [new TypeError('network'), new ApiError(429, 'rate_limited', '忙'), new ApiError(503, 'assistant_unavailable', '助手不可用'), new ApiError(503, 'storage_unavailable', '存储')]) {
    let first = true; const s = setup({ post: async () => { if (first) { first = false; throw error } return receipt() } })
    assert.equal(await s.controller.refresh(), null); assert.equal(s.states.at(-1).busy, false); assert.equal(s.states.at(-1).pendingKind, 'refresh'); assert.equal(s.calls.post.length, 1); assert.equal(s.calls.get.length, 0)
    assert.equal(s.states.some(state => state.phase === 'success'), false); assert.match(s.states.at(-1).error, /沿用原操作号|不会自动重试|不把|未确认/)
    const done = await s.controller.retry(); assert.ok(done); assert.equal(s.calls.prepare, 1, '同号重试不重新保存/改 expectedRevision'); assert.equal(s.calls.post.length, 2); assert.deepEqual(s.calls.post[1].input, s.calls.post[0].input); assert.equal(s.calls.get.length, 1)
  }
  let firstGet = true; const reload = setup({ get: async () => { if (firstGet) { firstGet = false; throw new TypeError('detail failed') } return detail(6) } })
  assert.equal(await reload.controller.refresh(), null); assert.equal(reload.states.at(-1).pendingKind, 'reload'); assert.equal(reload.states.at(-1).errorKind, 'reload_failed'); assert.match(reload.states.at(-1).error, /已返回资源版本刷新回执（第 6 版）.*重新读取最新任务详情失败.*只重试 GET，不会重复刷新提交/)
  assert.equal(reload.calls.post.length, 1); assert.equal(reload.calls.get.length, 1)
  const detailAgain = await reload.controller.retry(); assert.ok(detailAgain); assert.equal(reload.calls.post.length, 1, '绝不重复 POST'); assert.equal(reload.calls.get.length, 2); assert.equal(reload.states.at(-1).phase, 'success')
})

test('保存前置、修订冲突、操作号碰撞、配额、429、助手不可用/超时/失败、无权限、畸形回执均不伪成功不改字段；确定性失败不自动沿用旧号', async () => {
  for (const error of [new CheckBlockedError('当前任务存在版本冲突。', 'conflict'), new CheckBlockedError('保存失败', 'save_failed')]) {
    const blocked = setup({ prepareError: error }); assert.equal(await blocked.controller.refresh(), null); assert.equal(blocked.calls.post.length, 0); assert.equal(blocked.calls.get.length, 0); assert.equal(blocked.states.at(-1).busy, false)
  }
  const cases = [
    [new ApiError(409, 'revision_conflict', '冲突', { currentRevision: 6 }), 'conflict', /任务版本已变化（平台当前第 6 版）.*未执行.*资源版本与字段内容均未改.*不自动重试/, undefined],
    [new ApiError(409, 'operation_conflict', 'op'), 'operation_conflict', /操作号已用于不同任务修订或其他保存动作.*未执行本次刷新.*不会自动换号重试/, undefined],
    [new ApiError(409, 'quota_exceeded', '配额', { code: 'quota_exceeded', dimension: 'revisions', limit: 300 }), 'quota', /修订数量已达上限（300 版）.*本次写入未发生/, undefined],
    [new ApiError(400, 'invalid_input', 'bad'), 'invalid', /未刷新资源版本、未改字段/, undefined],
    [new ApiError(404, 'not_found', 'missing'), 'not_found', /不存在.*未刷新资源版本、未改字段/, undefined],
    [new ApiError(401, 'authentication_required', 'auth'), 'auth', /登录状态已失效.*未改字段/, undefined],
    [new ApiError(403, 'permission_denied', 'denied'), 'permission', /无权刷新.*未改字段/, undefined],
    [new ApiError(429, 'rate_limited', 'busy'), 'busy', /HTTP 429.*不改版本或字段.*沿用原操作号.*不会自动重试/, 'refresh'],
    [new ApiError(503, 'assistant_unavailable', 'unavailable'), 'unavailable', /助手资源服务未配置、不可达、暂不可用.*未刷新任务资源版本、未改修订或字段.*沿用原操作号/, 'refresh'],
    [new ApiError(504, 'assistant_timeout', 'timeout'), 'timeout', /响应超时.*未改版本或字段.*沿用原操作号.*不会自动重试/, 'refresh'],
    [new ApiError(502, 'assistant_failed', 'failed'), 'failed', /助手返回的资源或引导无效.*未改字段.*沿用原操作号/, 'refresh'],
    [new ApiError(503, 'storage_unavailable', 'storage'), 'unavailable', /结果未确认.*不会自动重试或改字段.*沿用原操作号/, 'refresh'],
    [new TypeError('network'), 'uncertain', /未收到完整刷新回执.*不会自动重试或改字段.*沿用原操作号/, 'refresh'],
  ]
  for (const [error, kind, pattern, pending] of cases) {
    const s = setup({ post: async () => { throw error } }); assert.equal(await s.controller.refresh(), null)
    const state = s.states.at(-1); assert.equal(state.errorKind, kind); assert.equal(state.pendingKind, pending); assert.equal(state.busy, false); assert.equal(state.receipt, undefined); assert.match(state.error, pattern)
    assert.equal(s.states.some(item => item.phase === 'success'), false); assert.equal(s.calls.post.length, 1); assert.equal(s.calls.get.length, 0); assert.equal(s.calls.prepare, 1)
    if (!pending) { assert.equal(await s.controller.retry(), null); assert.equal(s.calls.post.length, 1, '确定性失败清除待重试操作，仅用户再次主动刷新才用新号') }
  }
  for (const bad of [receipt({ changed: false, revision: 6 }), receipt({ revision: 5 }), receipt({ resourceVersion: 'rv-old' }), receipt({ extra: true })]) {
    const s = setup({ post: async () => bad }); assert.equal(await s.controller.refresh(), null); assert.equal(s.calls.get.length, 0); assert.equal(s.states.at(-1).pendingKind, undefined); assert.equal(s.states.at(-1).receipt, undefined); assert.match(s.states.at(-1).error, /未确认任务资源版本已刷新|回执格式无效/)
  }
})

test('入口与错误指引接线：任务面板仅保存无冲突可点；Workbench走保存闸门并加载新详情，不改字段；预检/导出/深度自查提示并可转到刷新入口', () => {
  const workbench = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
  const panel = readFileSync(new URL('../src/operator/assistant/PlatformTaskPanel.vue', import.meta.url), 'utf8')
  const dialog = readFileSync(new URL('../src/operator/assistant/PreflightDialog.vue', import.meta.url), 'utf8')
  const deepPanel = readFileSync(new URL('../src/operator/assistant/DeepCheckPanel.vue', import.meta.url), 'utf8')
  const client = readFileSync(new URL('../src/operator/assistant/platformResources.ts', import.meta.url), 'utf8')
  assert.match(panel, /props\.saveState\.phase === 'saved' && !props\.busy && !props\.resourceRefreshBlocked && !props\.resourceRefreshPendingKind/)
  assert.match(panel, /刷新任务资源版本/); assert.match(panel, /不会替换、清空或自动修改任何字段内容/); assert.match(panel, /相同资源版本只提示已是最新，不新增修订/)
  assert.match(panel, /重试刷新资源版本（沿用原操作号）/); assert.match(panel, /重试读取最新任务（不重复提交）/)
  assert.match(workbench, /new PlatformResourceRefreshController\(\{[\s\S]*?prepare: \(\) => platformCheckTarget\(\)/)
  assert.match(workbench, /const result = await resourceController\.refresh\(\)/); assert.match(workbench, /const result = await resourceController\.retry\(\)/)
  assert.match(workbench, /applyPlatformTask\(detail, 'loaded', true\)/, '新回执/详情替换旧元数据并加载最新任务')
  assert.match(workbench, /旧检查、旧导出归档和旧深度自查结果仍属于刷新前的旧版本，不会自动重标为当前/)
  assert.match(workbench, /当前任务已是该助手最新资源版本 ' \+ receipt\.resourceVersion \+ '（平台第 ' \+ receipt\.revision \+ ' 版），无需刷新、未新增修订，未修改任何字段/)
  assert.match(workbench, /任务资源版本已刷新 · 字段内容未改/); assert.match(workbench, /任务资源版本已是最新 · 未新增修订/)
  assert.match(workbench, /if \(factConfirmHold\.value \|\| resourceRefreshHold\.value\) return/, '刷新/重试期间暂停保存竞争')
  assert.match(workbench, /resourceRefreshHold \|\| !!assisting \|\| downloading \|\| !!readingProof/)
  assert.match(workbench, /@refresh-resource="refreshResourceVersion" @retry-resource="retryResourceRefresh"/)
  assert.match(dialog, /state\.error\.includes\('填报资源版本已变化'\)[\s\S]*?刷新任务资源版本/); assert.match(dialog, /emit\('refreshResource'\)/)
  assert.match(deepPanel, /state\.failureKind === 'resource_version'[\s\S]*?刷新任务资源版本/); assert.match(deepPanel, /emit\('refreshResource'\)/)
  assert.match(checkErrorMessage(new ApiError(409, 'resource_version_mismatch', 'x'), '导出'), /未完成检查.*请到「平台任务」面板点击「刷新任务资源版本」.*不会自动改用新版本、重绑或重标旧归档/)
  assert.equal(deepCheckFailure(new ApiError(409, 'resource_version_mismatch', 'x')).kind, 'resource_version'); assert.match(deepCheckFailure(new ApiError(409, 'resource_version_mismatch', 'x')).message, /旧自查结果仍属于旧资源版本.*点击「刷新任务资源版本」/)
  assert.match(client, /TASKS \+ '\/' \+ encodeURIComponent\(taskId\) \+ '\/refresh-resource-version'/)
  const handler = workbench.slice(workbench.indexOf('function adoptResourceRefresh('), workbench.indexOf('/** 显式刷新资源版本'))
  assert.doesNotMatch(handler, /values\.value\[|batch\.value\.(shared|objects)|writeLocalDraft\(|persistLocal\(table|savePlatformTask\(|restoreAndLoadTask\(/)
  assert.doesNotMatch(client, /savePlatformTask|restoreAndLoadTask|createPlatformTask|requestTaskDeepCheck|requestTaskHandoff|handoff|\/preflight|\/submit|\/cases/)
})
