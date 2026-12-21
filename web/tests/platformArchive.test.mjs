import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { ApiError } from '../src/lib/api.ts'
import { decodeTaskArchiveMeta, isTaskArchivedError, taskArchivedMessage, unarchiveTaskFailure, TaskArchiveContractError } from '../src/operator/assistant/platformArchive.ts'
import { PlatformUnarchiveController } from '../src/operator/assistant/platformUnarchive.ts'
import { TaskSaver, decodeTaskSummary, getPlatformTask, listPlatformTasks, unarchivePlatformTask } from '../src/operator/assistant/platformTasks.ts'
import { checkErrorMessage } from '../src/operator/assistant/platformChecks.ts'
import { deepCheckFailure } from '../src/operator/assistant/platformDeepChecks.ts'
import { factConfirmFailure } from '../src/operator/assistant/platformFacts.ts'
import { handoffFailure } from '../src/operator/assistant/platformHandoffs.ts'
import { resourceRefreshFailure } from '../src/operator/assistant/platformResources.ts'
import { guidancePlanFailure } from '../src/operator/assistant/platformGuidance.ts'
import { importErrorMessage } from '../src/operator/assistant/platformImports.ts'

const archivedAt = '2026-12-10T08:30:00Z', activeAt = '2026-12-18T09:00:00Z'
function summary(overrides = {}) { return { id: 'task-a', title: '教务系统首报', status: 'active', resourceVersion: 'rv-1', currentRevision: 3, createdAt: '2026-12-01T08:00:00Z', updatedAt: activeAt, ...overrides } }
function content(value = '甲系统') { return { schemaVersion: 1, shared: { form_cover_01_name: '示例单位' }, objects: [{ values: { form_t2_01_system_name: value }, sheets: [] }], selected: 0 } }
function detail(revision = 3, value = '甲系统', overrides = {}) { return { id: 'task-a', title: '教务系统首报', status: 'active', resourceVersion: 'rv-1', currentRevision: revision, createdAt: '2026-12-01T08:00:00Z', updatedAt: activeAt, content: content(value), ...overrides } }
function archivedDetail(revision = 3, value = '甲系统') { return detail(revision, value, { status: 'archived', archivedAt }) }

test('任务摘要/详情严格解码 active|archived 与可选 archivedAt：归档列表和详情不被多出字段拒绝，active 不残留 null', async t => {
  const active = decodeTaskSummary(summary()); assert.equal(active.status, 'active'); assert.equal('archivedAt' in active, false)
  const nullActive = decodeTaskSummary({ ...summary(), archivedAt: null }); assert.equal('archivedAt' in nullActive, false)
  const archived = decodeTaskSummary(summary({ status: 'archived', archivedAt })); assert.equal(archived.status, 'archived'); assert.equal(archived.archivedAt, archivedAt)
  const noTime = decodeTaskSummary(summary({ status: 'archived' })); assert.equal(noTime.status, 'archived'); assert.equal(noTime.archivedAt, undefined)
  for (const bad of [summary({ status: 'draft' }), summary({ status: 'archived', archivedAt: 'not-time' }), summary({ status: 'active', archivedAt }), summary({ status: 'archived', archivedAt: 12 }), summary({ currentRevision: 0 }), summary({ resourceVersion: '' })]) {
    assert.throws(() => decodeTaskSummary(bad), TaskArchiveContractError)
  }
  assert.throws(() => decodeTaskArchiveMeta({ status: 'deleted' }), TaskArchiveContractError); assert.throws(() => decodeTaskArchiveMeta({ status: 'active', archivedAt: archivedAt }), TaskArchiveContractError)
  const calls = [], archivedRaw = summary({ id: 'task-b', status: 'archived', archivedAt })
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method });
    if (String(url).endsWith('/task-b')) return Response.json({ ...archivedDetail(3, '甲系统'), id: 'task-b' })
    if (String(url).endsWith('/task-c')) return Response.json({ ...detail(), id: 'task-c', archivedAt: null })
    if (String(url).endsWith('/bad')) return Response.json({ ...detail(), id: 'bad', status: 'draft' })
    return Response.json({ items: [summary(), archivedRaw], nextCursor: 'next-page' }) })
  const page = await listPlatformTasks(); assert.equal(page.items.length, 2); assert.equal(page.items[0].status, 'active'); assert.equal(page.items[0].archivedAt, undefined); assert.equal(page.items[1].status, 'archived'); assert.equal(page.items[1].archivedAt, archivedAt); assert.equal(page.nextCursor, 'next-page')
  const old = await getPlatformTask('task-b'); assert.equal(old.status, 'archived'); assert.equal(old.archivedAt, archivedAt); assert.deepEqual(old.content, content())
  const activeDetail = await getPlatformTask('task-c'); assert.equal(activeDetail.status, 'active'); assert.equal('archivedAt' in activeDetail, false)
  await assert.rejects(getPlatformTask('bad'), TaskArchiveContractError); assert.equal(calls.every(call => call.method === undefined || call.method === 'GET'), true)
})

test('unarchive 只 POST 编码路径严格空对象 {}、无 query/修订/时间；仅接受 active/archivedAt:null 的 exact 回执', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json({ taskId: 'task /1', status: 'active', archivedAt: null, revision: 6 }, { status: 200 }) })
  const receipt = await unarchivePlatformTask('task /1')
  assert.deepEqual(receipt, { taskId: 'task /1', status: 'active', archivedAt: null, revision: 6 })
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task%20%2F1/unarchive'); assert.equal(calls[0].method, 'POST'); assert.equal(calls[0].url.includes('?'), false); assert.equal(calls[0].body, '{}'); assert.deepEqual(JSON.parse(calls[0].body), {})
  const good = { taskId: 'task-1', status: 'active', archivedAt: null, revision: 6 }
  for (const bad of [{ ...good, operationId: 'op' }, { ...good, expectedRevision: 5 }, { ...good, taskId: 'other' }, { ...good, status: 'archived' }, { ...good, archivedAt: archivedAt }, { ...good, archivedAt: undefined }, { ...good, revision: 0 }, { ...good, revision: '6' }]) {
    t.mock.method(globalThis, 'fetch', async () => Response.json(bad)); await assert.rejects(unarchivePlatformTask('task-1'), TaskArchiveContractError)
  }
})

test('恢复错误分类：窗口过期保持归档零删除、非归档只读重读、无权限/存储/网络不伪成功', () => {
  const expired = unarchiveTaskFailure(new ApiError(409, 'restore_window_expired', '任务已超过30天恢复窗口')); assert.equal(expired.kind, 'expired'); assert.match(expired.message, /超过 30 天恢复窗口.*未修改任务、未删除归档、历史或任何字段.*继续保持只读/)
  const notArchived = unarchiveTaskFailure(new ApiError(409, 'task_not_archived', '任务当前未归档')); assert.equal(notArchived.kind, 'not_archived'); assert.match(notArchived.message, /当前未归档，无需恢复.*未修改任务.*重新读取最新任务详情与列表/)
  const cases = [
    [new ApiError(400, 'invalid_input', 'bad'), 'invalid', /严格为空对象.*任务状态未改变/], [new ApiError(404, 'not_found', 'missing'), 'not_found', /不存在、已失效.*未执行恢复/],
    [new ApiError(401, 'authentication_required', 'auth'), 'auth', /登录状态已失效.*未确认恢复成功/], [new ApiError(403, 'permission_denied', 'denied'), 'permission', /无权恢复.*未修改任务或归档/],
    [new ApiError(503, 'storage_unavailable', 'storage'), 'unavailable', /暂不可用，恢复结果未确认.*不会自动重试.*刷新任务列表核对/], [new TypeError('network'), 'unavailable', /恢复结果未确认.*不会自动重试.*不把未确认当作已恢复/],
    [new TaskArchiveContractError('恢复任务回执不合约'), 'failed', /回执不合约.*尚未确认恢复成功/],
  ]
  for (const [error, kind, pattern] of cases) { const failure = unarchiveTaskFailure(error); assert.equal(failure.kind, kind); assert.match(failure.message, pattern) }
})

function setupController(overrides = {}) {
  const states = [], calls = { unarchive: [], get: [] }
  const controller = new PlatformUnarchiveController({
    unarchive: async id => { calls.unarchive.push(id); return await (overrides.unarchive ? overrides.unarchive(id) : { taskId: id, status: 'active', archivedAt: null, revision: 6 }) },
    getTask: async (id, signal) => { calls.get.push({ id, signal }); return await (overrides.get ? overrides.get(id, signal) : detail(6)) }, onState: state => states.push(state),
  })
  return { controller, states, calls }
}

test('恢复控制器：回执后 GET 最新 active 详情；过期不重读/不写；task_not_archived 仅重读；回执后读取失败不重复恢复', async () => {
  const ok = setupController(); const restored = await ok.controller.restore('task-a')
  assert.equal(restored.outcome, 'restored'); assert.deepEqual(restored.receipt, { taskId: 'task-a', status: 'active', archivedAt: null, revision: 6 }); assert.equal(restored.detail.status, 'active'); assert.equal(restored.detail.currentRevision, 6)
  assert.deepEqual(ok.calls.unarchive, ['task-a']); assert.equal(ok.calls.get.length, 1); assert.equal(ok.states.some(state => state.phase === 'restoring' && state.busy), true); assert.equal(ok.states.some(state => state.phase === 'reloading' && state.busy), true); assert.equal(ok.states.at(-1).phase, 'success'); assert.equal(ok.states.at(-1).receipt.revision, 6)
  const expired = setupController({ unarchive: () => { throw new ApiError(409, 'restore_window_expired', '任务已超过30天恢复窗口') } }); assert.equal(await expired.controller.restore('task-a'), null)
  assert.equal(expired.calls.get.length, 0); assert.equal(expired.states.at(-1).errorKind, 'expired'); assert.match(expired.states.at(-1).error, /已超过 30 天恢复窗口.*未修改任务、未删除归档.*当前仍为归档只读/)
  const stale = setupController({ unarchive: () => { throw new ApiError(409, 'task_not_archived', '任务当前未归档') } }); const already = await stale.controller.restore('task-a')
  assert.equal(already.outcome, 'already_active'); assert.equal(already.receipt, undefined); assert.equal(stale.calls.unarchive.length, 1, '非归档不重复 POST'); assert.equal(stale.calls.get.length, 1); assert.equal(already.detail.status, 'active')
  const staleBad = setupController({ unarchive: () => { throw new ApiError(409, 'task_not_archived', 'x') }, get: () => archivedDetail(3) }); assert.equal(await staleBad.controller.restore('task-a'), null); assert.equal(staleBad.states.at(-1).errorKind, 'not_archived'); assert.match(staleBad.states.at(-1).error, /当前未归档，但重新读取最新 active 详情失败；未重复写入/)
  const receiptButArchived = setupController({ get: () => archivedDetail(6) }); assert.equal(await receiptButArchived.controller.restore('task-a'), null); assert.equal(receiptButArchived.calls.unarchive.length, 1); assert.match(receiptButArchived.states.at(-1).error, /已返回恢复成功回执（第 6 版，状态 active），但重新读取最新任务详情失败或尚未确认 active.*不会自动再次恢复/); assert.equal(receiptButArchived.states.at(-1).receipt.revision, 6)
  const badGet = setupController({ get: () => { throw new TypeError('network') } }); assert.equal(await badGet.controller.restore('task-a'), null); assert.equal(badGet.calls.unarchive.length, 1); assert.equal(badGet.states.at(-1).busy, false); assert.match(badGet.states.at(-1).error, /已返回恢复成功回执.*不会自动再次恢复/)
})

test('归档拒绝保存保留本页内容，恢复后沿用同操作号/同修订重试成功并可继续保存；未归档流程不受影响', async () => {
  let archived = true; const calls = [], states = []; let archivedNotified = 0; const holder = { current: content('乙系统') }
  const saver = new TaskSaver({ getContent: () => holder.current, debounceMs: 15, maxWaitMs: 45, makeId: (() => { let n = 0; return prefix => prefix + '-' + (++n) })(), onState: state => states.push(state), onArchived: () => { archivedNotified++ },
    save: async (id, input) => { calls.push({ id, input: { ...input, content: structuredClone(input.content) } }); if (archived) throw new ApiError(409, 'task_archived', '任务已归档，当前处于只读状态；请先在恢复窗口内恢复任务后再写入。'); return detail(input.expectedRevision + 1, '乙系统') } })
  saver.attach(detail(1, '甲系统'), content('甲系统'))
  const statesBeforeAttempt = states.length
  const failed = await saver.flush(); assert.equal(failed, 'failed'); assert.equal(archivedNotified, 1); assert.equal(calls.length, 1); assert.equal(calls[0].input.operationId, 'save-1'); assert.equal(calls[0].input.expectedRevision, 1)
  assert.equal(saver.snapshot().phase, 'error'); assert.equal(saver.snapshot().errorUnknown, false); assert.match(saver.snapshot().error, /任务已归档.*本次保存未执行.*平台未改写任何字段、修订或状态.*本页内容仍保留.*不会伪报成功.*30 天恢复窗口内恢复/)
  assert.equal(holder.current.objects[0].values.form_t2_01_system_name, '乙系统'); assert.equal(states.slice(statesBeforeAttempt).some(state => state.phase === 'saved'), false, '任务归档拒绝不伪报已保存')
  archived = false; const saved = await saver.flush(); assert.equal(saved, 'saved'); assert.equal(calls.length, 2); assert.equal(calls[1].input.operationId, 'save-1'); assert.equal(calls[1].input.expectedRevision, 1); assert.deepEqual(calls[1].input.content, calls[0].input.content); assert.equal(saver.snapshot().phase, 'saved'); assert.equal(saver.snapshot().confirmedRevision, 2)
  // 继续编辑保存使用新的下一操作号与已确认新修订。
  holder.current = content('丙系统'); const next = await saver.flush(); assert.equal(next, 'saved'); assert.equal(calls.length, 3); assert.notEqual(calls[2].input.operationId, 'save-1'); assert.equal(calls[2].input.expectedRevision, 2); assert.equal(saver.snapshot().confirmedRevision, 3)
})

test('所有可能返回 task_archived 的前端错误映射都清楚说明只读、零写入、保留本页与恢复窗口，不伪成功', () => {
  const error = new ApiError(409, 'task_archived', '任务已归档，当前处于只读状态；请先在恢复窗口内恢复任务后再写入。')
  assert.equal(isTaskArchivedError(error), true); assert.equal(isTaskArchivedError(new ApiError(409, 'revision_conflict', 'x')), false); assert.match(taskArchivedMessage('本次保存'), /任务已归档.*只读.*未执行.*未改写任何字段.*本页内容仍保留.*不会伪报成功.*30 天恢复窗口内恢复/)
  const messages = [
    ['保存', taskArchivedMessage('保存')], ['预检/导出', checkErrorMessage(error, '导出')], ['深度自查', deepCheckFailure(error).message], ['事实确认', factConfirmFailure(error).message],
    ['清单', handoffFailure(error).message], ['资源刷新', resourceRefreshFailure(error).message], ['引导', guidancePlanFailure(error).message], ['导入采纳', importErrorMessage(error, '采纳候选')],
  ]
  for (const [label, message] of messages) { assert.match(message, /任务已归档.*只读/, label); assert.match(message, /未执行|未改写|未修改|未写入|未确认|旧自查/, label); assert.match(message, /本页内容仍保留|30 天恢复窗口|不会.*伪报成功|不伪报成功/, label) }
  assert.equal(deepCheckFailure(error).kind, 'archived'); assert.equal(factConfirmFailure(error).kind, 'archived'); assert.equal(handoffFailure(error).kind, 'archived'); assert.equal(resourceRefreshFailure(error).kind, 'archived'); assert.equal(guidancePlanFailure(error).kind, 'archived'); assert.equal(resourceRefreshFailure(error).retrySameOperation, undefined)
})

test('工作台/任务面板接线：归档横幅、只读保护、恢复确认调用/重新GET/列表刷新、恢复后继续保存与版本只读提示', () => {
  const wb = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
  const panel = readFileSync(new URL('../src/operator/assistant/PlatformTaskPanel.vue', import.meta.url), 'utf8')
  assert.match(wb, /const taskArchived = computed\(\(\) => activeTask\.value\?\.status === 'archived'\)/)
  assert.match(wb, /任务已归档 · 当前内容与历史只读/); assert.match(wb, /仅拥有者可在归档后 30 天恢复窗口内恢复任务.*恢复后可继续编辑保存/); assert.match(wb, /前往任务面板恢复/)
  assert.match(wb, /if \(!owner\.value \|\| unreadable\.value \|\| taskArchived\.value\) return/); assert.match(wb, /if \(taskArchived\.value\) throw new CheckBlockedError\(taskArchivedMessage\('本次保存、预检、导出或同步请求'\)/)
  assert.match(wb, /if \(taskArchived\.value\) \{ taskError\.value = taskArchivedMessage\('手动保存'\); return \}/); assert.match(wb, /if \(taskArchived\.value\) \{ taskError\.value = taskArchivedMessage\('本次事实确认'\); return \}/)
  assert.match(wb, /if \(taskArchived\.value\) \{ taskError\.value = taskArchivedMessage\('本次资源版本刷新'\); return \}/); assert.match(wb, /if \(taskArchived\.value\) \{ taskError\.value = taskArchivedMessage\('恢复历史版本到工作副本'\); return \}/)
  assert.match(wb, /:inactive="inactive\.has\(field\.fieldId\) \|\| taskArchived"/); assert.match(wb, /:disabled="taskArchived \|\| unreadable \|\| taskSaveState\.phase === 'saving'/)
  assert.match(wb, /onArchived: \(\) => \{ void markActiveTaskArchived\(\) \}/); assert.match(wb, /async function markActiveTaskArchived\(\)[\s\S]*?status: 'archived'[\s\S]*?const detail = await getPlatformTask\(current\.id\)/)
  assert.match(wb, /new PlatformUnarchiveController\(\)/); assert.match(wb, /const result = await unarchiveController\.restore\(id\)/); assert.match(wb, /await adoptRestoredActive\(result\.detail/)
  assert.match(wb, /const outcome = await saver\.flush\(\)/); assert.match(wb, /任务已恢复为 active，并已保存本页在归档前保留的修改/); assert.match(wb, /任务已恢复为 active，可继续编辑与保存/); assert.match(wb, /try \{ await syncTaskSummaries\(\) \}/)
  assert.match(panel, /task\.status === 'archived' \? '已归档 · 只读'/); assert.match(panel, /归档于 \{\{ time\(task\.archivedAt\) \}\}/); assert.match(panel, /仅 30 天恢复窗口内可恢复/)
  assert.match(panel, /@click="askUnarchive\(task\.id\)">恢复任务…/); assert.match(panel, /v-if="confirmingUnarchive === task\.id"[\s\S]*?确认恢复归档任务？[\s\S]*?不新增修订、不改正文\/资源版本、不删除历史、旧检查或归档/); assert.match(panel, /@click="unarchive\(task\.id\)"/)
  assert.match(panel, /确认恢复任务/); assert.match(panel, /任务已归档 · 当前内容与历史只读/); assert.match(panel, /仅拥有者可在归档后 30 天恢复窗口内恢复/)
  assert.match(panel, /activeTask\.status === 'archived' && selectedVersion\.revision !== activeTask\.currentRevision[\s\S]*?不可恢复历史版本或派生新修订/); assert.match(panel, /activeTask\.status === 'active' && props\.saveState\.phase === 'saved'/)
  assert.match(wb, /@unarchive="unarchiveTask"/)
})
