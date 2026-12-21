import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { ApiError } from '../src/lib/api.ts'
import { CheckBlockedError } from '../src/operator/assistant/platformChecks.ts'
import {
  HandoffContractError, PlatformHandoffController, getTaskHandoff, handoffFailure, requestTaskHandoff, validateTaskHandoff,
} from '../src/operator/assistant/platformHandoffs.ts'
import { quotaExceededMessage } from '../src/operator/assistant/platformQuotas.ts'

const handoffId = 'aaaaaaaa-1111-4111-8111-111111111111'
const exportId = 'bbbbbbbb-2222-4222-8222-222222222222'
const target = { taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', extraSheets: 1 }
function rawHandoff(overrides = {}) {
  const manifest = { contractVersion: 'handoff.v1', objectName: '教务系统', confirmedLevel: '第三级', materialCount: 2, sheetCount: 4,
    export: { checkId: exportId, inputDigest: 'a'.repeat(64), resultDigest: 'b'.repeat(64), createdAt: '2026-12-18T11:30:00Z' } }
  return { handoffId, kind: 'handoff_manifest', taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', exportCheckId: exportId,
    inputDigest: 'a'.repeat(64), resultDigest: 'c'.repeat(64), manifest, createdAt: '2026-12-18T12:00:00Z', ...overrides }
}

test('送审清单严格校验冻结契约、同版本导出引用、摘要一致性和公开字段；拒绝提交状态或内部/定位字段', () => {
  const verified = validateTaskHandoff(rawHandoff(), target)
  assert.equal(verified.kind, 'handoff_manifest'); assert.equal(verified.handoffId, handoffId); assert.equal(verified.exportCheckId, exportId)
  assert.equal(verified.manifest.contractVersion, 'handoff.v1'); assert.equal(verified.manifest.objectName, '教务系统')
  assert.equal(verified.manifest.confirmedLevel, '第三级'); assert.equal(verified.manifest.materialCount, 2); assert.equal(verified.manifest.sheetCount, 4)
  assert.deepEqual(verified.manifest.export, rawHandoff().manifest.export)
  assert.equal('submitted' in verified, false); assert.equal('status' in verified, false); assert.equal('issues' in verified.manifest, false)
  const archived = validateTaskHandoff(rawHandoff({ revision: 3, objectIndex: 0, resourceVersion: 'rv-old' }), { taskId: 'task-1', handoffId })
  assert.equal(archived.revision, 3); assert.equal(archived.objectIndex, 0)
  const noLevel = validateTaskHandoff(rawHandoff({ manifest: { ...rawHandoff().manifest, confirmedLevel: undefined, objectName: '' } }), target)
  assert.equal(noLevel.manifest.confirmedLevel, undefined); assert.equal(noLevel.manifest.objectName, '')
  const bad = [
    [rawHandoff({ kind: 'submission_receipt' }), /类型/], [rawHandoff({ taskId: 'other' }), /其他任务/],
    [rawHandoff({ revision: 4 }), /不是本次已保存修订/], [rawHandoff({ objectIndex: 0 }), /不是本次请求定级对象/],
    [rawHandoff({ resourceVersion: 'rv-old' }), /资源版本与本次任务不一致/], [rawHandoff({ inputDigest: 'A'.repeat(64) }), /输入摘要/],
    [rawHandoff({ resultDigest: 'x'.repeat(64) }), /清单摘要/], [rawHandoff({ exportCheckId: 'other-export' }), /导出引用或输入摘要一致性/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, export: { ...rawHandoff().manifest.export, checkId: 'other' } } }), /导出引用或输入摘要一致性/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, export: { ...rawHandoff().manifest.export, inputDigest: 'd'.repeat(64) } } }), /导出引用或输入摘要一致性/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, contractVersion: 'handoff.v2' } }), /契约版本/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, confirmedLevel: '三级' } }), /明确等级/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, materialCount: -1 } }), /主材料数量/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, materialCount: 1 } }), /主材料数量/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, materialCount: 3 } }), /主材料数量/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, sheetCount: 1.5 } }), /表六条目数/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, objectName: 123 } }), /对象名/],
    [rawHandoff({ submitted: false }), /未知字段/], [rawHandoff({ status: 'submitted' }), /未知字段/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, issues: [] } }), /未知字段/],
    [rawHandoff({ manifest: { ...rawHandoff().manifest, export: { ...rawHandoff().manifest.export, bytes: 'zip' } } }), /未知字段/],
    [rawHandoff({ createdAt: 'not-time' }), /生成时间/],
  ]
  for (const [value, pattern] of bad) assert.throws(() => validateTaskHandoff(value, target), error => error instanceof HandoffContractError && pattern.test(error.message))
  assert.throws(() => validateTaskHandoff(rawHandoff({ taskId: 'other' }), { taskId: 'task-1', handoffId }), /其他任务/)
  assert.throws(() => validateTaskHandoff(rawHandoff({ handoffId: 'other' }), { taskId: 'task-1', handoffId }), /清单编号与所请求/)
})

test('POST/GET只访问 handoffs：POST只发 expectedRevision/objectIndex，GET无query', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json(rawHandoff(), { status: init.method === 'POST' ? 201 : 200 }) })
  await requestTaskHandoff('task /1', { expectedRevision: 5, objectIndex: 1 })
  await getTaskHandoff('task /1', handoffId)
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task%20%2F1/handoffs'); assert.equal(calls[0].method, 'POST')
  assert.deepEqual(JSON.parse(calls[0].body), { expectedRevision: 5, objectIndex: 1 })
  assert.equal(calls[1].url, '/api/operator/filing-assistant/tasks/task%20%2F1/handoffs/' + handoffId); assert.equal(calls[1].method, 'GET')
  assert.equal(calls[1].url.includes('?'), false)
})

function setup(overrides = {}) {
  const states = [], calls = { prepare: 0, run: [], get: [] }
  let runImpl = overrides.run ?? (async () => rawHandoff(overrides.response))
  let getImpl = overrides.get ?? (async () => rawHandoff(overrides.response))
  const controller = new PlatformHandoffController({
    prepare: async () => { calls.prepare++; if (overrides.prepareError) throw overrides.prepareError; return overrides.target ?? target },
    onState: state => states.push(state),
    runHandoff: async (taskId, input, signal) => { calls.run.push({ taskId, input, signal }); return await runImpl(taskId, input, signal) },
    getHandoff: async (taskId, id, signal) => { calls.get.push({ taskId, id, signal }); return await getImpl(taskId, id, signal) },
  })
  return { controller, states, calls, setRun(fn) { runImpl = fn }, setGet(fn) { getImpl = fn } }
}

test('冻结前先过保存闸门；成功同步返回绑定修订/对象/资源的只读清单，不调用写任务、导出、模型或提交接口', async () => {
  const s = setup(); assert.equal(s.states[0].phase, 'idle')
  assert.equal(await s.controller.freeze('draft-fp-1'), true)
  assert.equal(s.calls.prepare, 1); assert.equal(s.calls.run.length, 1); assert.equal(s.calls.run[0].taskId, 'task-1')
  assert.deepEqual(s.calls.run[0].input, { expectedRevision: 5, objectIndex: 1 }); assert.equal(s.calls.run[0].signal instanceof AbortSignal, true)
  assert.equal(s.calls.get.length, 0); assert.equal(s.states.some(state => state.phase === 'preparing' && state.busy && !state.handoff), true)
  assert.equal(s.states.some(state => state.phase === 'running' && state.busy && !state.handoff), true, '运行中不沿用旧清单')
  assert.equal(s.states.at(-1).phase, 'ready'); assert.equal(s.states.at(-1).origin, 'live'); assert.equal(s.states.at(-1).checkedDraftFingerprint, 'draft-fp-1')
  assert.equal(s.states.at(-1).handoff.revision, 5); assert.equal(s.states.at(-1).handoff.manifest.export.checkId, exportId)
  for (const error of [new CheckBlockedError('当前任务存在版本冲突，未启动检查。', 'conflict'), new CheckBlockedError('保存失败', 'save_failed'), new CheckBlockedError('无任务', 'no_task')]) {
    const blocked = setup({ prepareError: error }); assert.equal(await blocked.controller.freeze('fp'), false)
    assert.equal(blocked.calls.run.length, 0); assert.equal(blocked.states.at(-1).busy, false); assert.equal(blocked.states.at(-1).handoff, undefined)
    assert.equal(['blocked', 'error'].includes(blocked.states.at(-1).phase), true)
  }
})

test('缺同版本导出、修订/资源冲突、配额、存储/权限/网络失败均不给假清单或旧结果', async () => {
  const cases = [
    [new ApiError(409, 'export_required', '尚无导出归档'), 'export_required', /缺少同任务、同修订、同对象、同资源版本的成功导出归档.*未冻结.*未自行生成假清单.*先完成导出前预检并导出/],
    [new ApiError(409, 'revision_conflict', '冲突', { currentRevision: 6 }), 'conflict', /任务版本已变化（平台当前第 6 版）.*未冻结.*不沿用旧清单/],
    [new ApiError(409, 'resource_version_mismatch', '资源变化'), 'conflict', /资源版本已变化.*旧导出归档不能复用.*未写入任务或草稿/],
    [new ApiError(409, 'quota_exceeded', '配额', { code: 'quota_exceeded', dimension: 'handoffs', limit: 100 }), 'quota', /送审清单冻结记录已达上限（100 条）.*未生成新的清单记录.*未修改草稿、任务、办理状态或正式案件.*不支持自动清理/],
    [new ApiError(503, 'storage_unavailable', '存储暂不可用'), 'unavailable', /存储暂不可用.*未确认生成.*不显示为已冻结或提交成功/],
    [new ApiError(400, 'invalid_input', 'bad'), 'invalid', /请求含非法字段或当前草稿无法解码.*未生成清单.*未修改草稿或正式案件/],
    [new ApiError(404, 'not_found', '不存在'), 'not_found', /不存在.*未取得可信清单.*未修改任何办理状态/],
    [new ApiError(403, 'permission_denied', '无权'), 'unavailable', /无权访问.*未取得可信结果/],
    [new TypeError('network down'), 'unavailable', /冻结结果未确认.*不显示为已生成清单或提交成功.*不保证未产生归档/],
    [new HandoffContractError('送审清单响应格式无效'), 'invalid', /本次没有生成可信清单/],
  ]
  for (const [error, kind, pattern] of cases) {
    const s = setup({ run: async () => { throw error } }); assert.equal(await s.controller.freeze('fp'), false)
    const state = s.states.at(-1); assert.equal(state.failureKind, kind); assert.equal(state.phase, 'error'); assert.equal(state.busy, false); assert.equal(state.handoff, undefined)
    assert.match(state.error, pattern); assert.equal(s.calls.run.length, 1, '只发一次 POST，不自动重试/导出/提交')
  }
  assert.match(quotaExceededMessage(cases[3][0]), /送审清单冻结记录已达上限（100 条）.*未生成新的清单记录/)
  const classified = handoffFailure(new ApiError(409, 'export_required', 'x')); assert.equal(classified.kind, 'export_required')
})

test('GET重读不可变旧修订清单并标 archive，不充当新冻结；失败不保留旧结果，任务切换清空', async () => {
  const s = setup({ response: { revision: 3, objectIndex: 0, resourceVersion: 'rv-old' } })
  assert.equal(await s.controller.loadArchived('task-1', handoffId), true)
  assert.equal(s.calls.prepare, 0); assert.equal(s.calls.run.length, 0); assert.equal(s.calls.get.length, 1)
  assert.equal(s.states.at(-1).phase, 'ready'); assert.equal(s.states.at(-1).origin, 'archive'); assert.equal(s.states.at(-1).checkedDraftFingerprint, undefined)
  assert.equal(s.states.at(-1).handoff.revision, 3); assert.equal(s.calls.get[0].id, handoffId)
  s.setGet(async () => rawHandoff({ taskId: 'other' })); assert.equal(await s.controller.loadArchived('task-1', handoffId), false)
  assert.equal(s.states.at(-1).handoff, undefined); assert.equal(s.states.at(-1).phase, 'error')
  s.controller.attachTask(); assert.equal(s.states.at(-1).phase, 'idle'); assert.equal(s.states.at(-1).handoff, undefined)
})

test('宿主工具接线独立；仅冻结/读取清单，不调用草稿、风险、导出、正式提交或案件写入', () => {
  const workbench = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
  const panel = readFileSync(new URL('../src/operator/assistant/HandoffPanel.vue', import.meta.url), 'utf8')
  const client = readFileSync(new URL('../src/operator/assistant/platformHandoffs.ts', import.meta.url), 'utf8')
  assert.match(workbench, /import HandoffPanel from '.\/HandoffPanel.vue'/)
  assert.match(workbench, /handoff: '送审清单'/)
  assert.match(workbench, /\['handoff', 'formalLinks', 'portal', 'library'\]/, '送审清单与新增正式办件关联为并列独立工具'); assert.match(workbench, /<FormalLinksPanel v-else-if="tool === 'formalLinks'"/); assert.match(workbench, /formalLinks: '正式办件关联'/) ;
  assert.match(workbench, /<HandoffPanel v-else-if="tool === 'handoff'"/)
  assert.match(workbench, /:current-revision="taskSaveState\.confirmedRevision \?\? activeTask\?\.currentRevision \?\? 0"/)
  assert.match(workbench, /:draft-fingerprint="draftFingerprint" :prepare="platformCheckTarget"/)
  assert.match(workbench, /:last-export="lastPlatformExport" @busy="handoffBusy = \$event" @export="reviewAll"/)
  assert.match(workbench, /if \(tool\.value === 'handoff' && handoffBusy\.value\) return/)
  assert.match(panel, /prepare: \(\) => props\.prepare\(\)/)
  assert.match(panel, /void controller\.freeze\(props\.draftFingerprint\)/)
  assert.match(panel, /这只是办理准备清单，不是提交回执、受理通知或审批结果，不改变正式办理状态/)
  assert.match(panel, /不能精确跳转到某一字段.*原导出材料及备案办理页人工核对/)
  assert.match(panel, /旧版本清单：.*仅冻结平台第 \{\{ handoff\.revision \}\} 版；当前已保存为第 \{\{ currentRevision \}\} 版/)
  assert.match(panel, /仅由平台自动引用同任务、同修订、同对象、同资源版本.*成功归档的最近 export/)
  assert.doesNotMatch(panel, /emit\(['"](?:apply|save|submit|correction|guidance|import)['"]/)
  assert.match(client, /TASKS \+ '\/' \+ encodeURIComponent\(taskId\) \+ '\/handoffs'/)
  assert.match(client, /method: 'POST', apiRoot: ROOT/)
  assert.doesNotMatch(client, /applyTaskImport|undoTaskImport|savePlatformTask|restoreAndLoadTask|createPlatformTask|recordCheck\(|refreshCheckState|requestTaskExport|requestTaskDeepCheck/)
})
