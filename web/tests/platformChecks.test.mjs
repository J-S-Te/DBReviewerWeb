import test from 'node:test'
import assert from 'node:assert/strict'
import { ApiError } from '../src/lib/api.ts'
import {
  CheckBlockedError, PlatformCheckController, checkActionAvailability, checkErrorMessage, getTaskCheck, readExportArchive,
  requireSavedCheckTarget,
  requestTaskExport, requestTaskPreflight, skipItemsFromReport, validateTaskPreflight,
} from '../src/operator/assistant/platformChecks.ts'

const DIGEST = 'a'.repeat(64)
const SECOND = 'b'.repeat(64)
const guides = new Map([
  ['form_cover_01_name', { fieldId: 'form_cover_01_name', validatorRule: { type: 'text' } }],
  ['form_t2_05_users', { fieldId: 'form_t2_05_users', validatorRule: { type: 'options', options: ['内部人员', '公众'] } }],
  ['form_t6_01_name', { fieldId: 'form_t6_01_name', validatorRule: { type: 'select', options: ['内部人员', '公众'], codes: ['1', '2'] } }],
])
const target = { taskId: 'task-1', revision: 3, objectIndex: 1, resourceVersion: 'catalog-42', extraSheets: 1 }
const report = {
  checkedCount: 4,
  issues: [
    { fieldId: 'form_t2_05_users', code: 'missing', message: '请选择服务对象' },
    { fieldId: 'form_t6_01_name', code: 'invalid_option', message: '选框无法映射', sheetIndex: 1 },
  ],
}
function response(overrides = {}) {
  return {
    checkId: 'check-pre-1', kind: 'preflight', taskId: 'task-1', revision: 3, objectIndex: 1,
    resourceVersion: 'catalog-42', inputDigest: DIGEST, resultDigest: SECOND,
    createdAt: '2026-12-18T09:00:00Z', report: structuredClone(report), ...overrides,
  }
}
function exportResponse(headers = {}) {
  return new Response(new Uint8Array([80, 75, 3, 4]), {
    status: 200,
    headers: { 'Content-Type': 'application/zip', 'X-Filing-Check-Id': 'check-exp-1', 'X-Filing-Revision': '3',
      'X-Filing-Object-Index': '1', 'X-Filing-Result-Digest': DIGEST, ...headers },
  })
}

test('平台预检/导出/归档客户端使用任务端点与约定载荷，ZIP 读取归档响应头', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push({ url, init, body: init.body ? JSON.parse(init.body) : undefined })
    if (url.endsWith('/preflight')) return Response.json(response())
    if (url.endsWith('/exports')) return exportResponse()
    if (url.includes('/checks/')) return Response.json(response())
    throw new Error('unexpected ' + url)
  })
  await requestTaskPreflight('task-1', { expectedRevision: 3, objectIndex: 1 })
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task-1/preflight')
  assert.equal(calls[0].init.method, 'POST')
  assert.deepEqual(calls[0].body, { expectedRevision: 3, objectIndex: 1 })
  const skip = [{ fieldId: 'form_t6_01_name', sheetIndex: 1 }]
  const exported = await requestTaskExport('task-1', { expectedRevision: 3, objectIndex: 1, skip })
  assert.equal(calls[1].url, '/api/operator/filing-assistant/tasks/task-1/exports')
  assert.deepEqual(calls[1].body, { expectedRevision: 3, objectIndex: 1, skip })
  assert.equal(exported.blob.size, 4)
  assert.deepEqual(exported.archive, {
    checkId: 'check-exp-1', revision: 3, objectIndex: 1, resultDigest: DIGEST, complete: true, warnings: [],
  })
  await getTaskCheck('task-1', 'check-pre-1')
  assert.equal(calls[2].url, '/api/operator/filing-assistant/tasks/task-1/checks/check-pre-1')
  assert.equal(calls[2].init.method ?? 'GET', 'GET')
})

test('导出响应头缺失不冒充归档成功；修订/对象/摘要错配或非 ZIP 不交付下载', async t => {
  t.mock.method(globalThis, 'fetch', async url => {
    if (url.includes('missing')) return exportResponse({ 'X-Filing-Check-Id': '' })
    if (url.includes('wrong-rev')) return exportResponse({ 'X-Filing-Revision': '4' })
    if (url.includes('wrong-object')) return exportResponse({ 'X-Filing-Object-Index': '0' })
    if (url.includes('bad-digest')) return exportResponse({ 'X-Filing-Result-Digest': 'NOTHEX' })
    if (url.includes('json')) return Response.json({ ok: true }, { headers: { 'Content-Type': 'application/json' } })
    return exportResponse()
  })
  const input = { expectedRevision: 3, objectIndex: 1 }
  const missing = await requestTaskExport('missing', input)
  assert.equal(missing.archive.complete, false)
  assert.equal(missing.archive.checkId, null)
  assert.match(missing.archive.warnings.join('；'), /缺少 X-Filing-Check-Id.*无法确认平台已归档/)
  for (const id of ['wrong-rev', 'wrong-object', 'bad-digest', 'json']) {
    await assert.rejects(requestTaskExport(id, input), /未交付下载|未返回 ZIP/)
  }
  const headers = new Headers({ 'X-Filing-Check-Id': 'check-exp-1', 'X-Filing-Revision': '3', 'X-Filing-Object-Index': '1' })
  const parsed = readExportArchive(headers, target)
  assert.equal(parsed.checkId, 'check-exp-1')
  assert.equal(parsed.complete, false)
  assert.match(parsed.warnings.join(), /缺少 X-Filing-Result-Digest/)
})

test('预检响应只接受当前任务、真实修订/资源版本和当前指引范围，摘要或报告异常不采用', () => {
  const valid = validateTaskPreflight(response(), target, guides, 1)
  assert.equal(valid.kind, 'preflight')
  assert.equal(valid.report.checkedCount, 4)
  assert.equal(valid.report.issues.length, 2)
  const bad = [
    { kind: 'export' }, { taskId: 'other' }, { revision: 2 }, { objectIndex: 0 }, { resourceVersion: 'old' },
    { inputDigest: DIGEST.toUpperCase() }, { resultDigest: 'abc' }, { createdAt: 'not-date' }, { checkId: '' },
  ]
  for (const change of bad) assert.throws(() => validateTaskPreflight(response(change), target, guides, 1), /未采用|不是|不一致/)
  const invalidReports = [
    { checkedCount: 5, issues: [] },
    { checkedCount: 4, issues: [{ fieldId: 'unknown', code: 'missing', message: '非法字段' }] },
    { checkedCount: 4, issues: [{ fieldId: 'form_t2_05_users', code: 'ai', message: '服务端不得冒充本机待核' }] },
    { checkedCount: 4, issues: [{ fieldId: 'form_t2_05_users', code: 'made_up', message: '未知代码' }] },
    { checkedCount: 4, issues: [{ fieldId: 'form_t6_01_name', code: 'format', message: '越界表六', sheetIndex: 2 }] },
    { checkedCount: 4, issues: [{ fieldId: 'form_t2_05_users', code: 'missing', message: '' }] },
  ]
  for (const badReport of invalidReports) {
    assert.throws(() => validateTaskPreflight(response({ report: badReport }), target, guides, 1), /预检报告与当前字段目录/)
  }
  // 校验失败绝不返回空问题报告或通过状态。
  assert.throws(() => validateTaskPreflight(response({ report: { checkedCount: 0, issues: [] } }), target, guides, 1), /预检报告/)
})

test('跳过项只取自已校验规则报告的 invalid_option，按对象表六规范化去重', () => {
  const source = { checkedCount: 9, issues: [
    { fieldId: 'a', code: 'warning', message: '提示不能跳过' },
    { fieldId: 'a', code: 'missing', message: '缺项不能跳过' },
    { fieldId: 'a', code: 'invalid_option', message: '无效', sheetIndex: 0 },
    { fieldId: 'a', code: 'invalid_option', message: '重复', sheetIndex: 0 },
    { fieldId: 'b', code: 'invalid_option', message: '第二张无效', sheetIndex: 1 },
    { fieldId: 'c', code: 'ai', message: '本机待核不是服务端选框问题' },
  ] }
  assert.deepEqual(skipItemsFromReport(source), [{ fieldId: 'a' }, { fieldId: 'b', sheetIndex: 1 }])
})

test('控制器先保存再预检：保存被阻塞/冲突时不调用平台，也不产生通过状态', async () => {
  const states = [], calls = []
  const controller = new PlatformCheckController({
    prepare: async () => { throw new CheckBlockedError('当前任务存在版本冲突，未启动预检。请先选择重新载入或保留本页另存。') },
    guides: () => guides, onState: state => states.push(state),
    preflight: async (id, input) => { calls.push({ id, input }); return response() },
    exportZip: async () => { throw new Error('不得导出') },
  })
  await controller.runPreflight()
  assert.equal(calls.length, 0)
  assert.equal(states.at(-1).phase, 'blocked')
  assert.equal(states.at(-1).busy, false)
  assert.equal(states.at(-1).canExport, false)
  assert.equal(states.at(-1).report, undefined)
  assert.match(states.at(-1).error, /版本冲突.*未启动预检/)
  assert.equal(states.some(state => state.phase === 'ready'), false)
  assert.equal(await controller.exportDraft(), null)
})

test('保存闸门真实等待 flush：成功才返回新修订与对象目标；冲突、失败、超时或未保存状态都拒绝启动平台请求', async () => {
  const make = (overrides = {}) => {
    let phase = 'dirty'
    const state = () => ({ phase, taskId: 'task-1', confirmedRevision: 3, error: '', errorUnknown: false, ...(overrides.state ?? {}) })
    let flushed = 0
    const context = {
      task: () => overrides.task === undefined ? { id: 'task-1', resourceVersion: 'catalog-42' } : overrides.task,
      unavailable: () => false, changedElsewhere: () => false,
      selectedObjectIndex: () => 1, hasSelectedObject: () => true, extraSheets: () => 2,
      flush: async () => {
        flushed++
        if (overrides.throw) throw overrides.throw
        phase = overrides.outcome === 'saved' ? 'saved' : overrides.outcome === 'conflict' ? 'conflict' : 'error'
        return overrides.outcome ?? 'saved'
      },
      hasUnsavedChanges: () => overrides.unsaved ?? false, saveState: state,
    }
    return { context, calls: () => flushed }
  }
  const good = make({ outcome: 'saved' })
  assert.equal(good.calls(), 0, '构建上下文不应提前假装已保存')
  assert.deepEqual(await requireSavedCheckTarget(good.context), {
    taskId: 'task-1', revision: 3, objectIndex: 1, resourceVersion: 'catalog-42', extraSheets: 2,
  })
  assert.equal(good.calls(), 1, '每次取得检查目标都必须实际等待 flush')

  const conflict = make({ outcome: 'conflict' })
  await assert.rejects(requireSavedCheckTarget(conflict.context), error => error instanceof CheckBlockedError && error.code === 'conflict' && /版本冲突.*未启动检查/.test(error.message))
  const failed = make({ outcome: 'failed', state: { phase: 'error', error: '保存超时，结果未知' } })
  await assert.rejects(requireSavedCheckTarget(failed.context), error => error.code === 'unsaved' && /保存超时，结果未知.*未启动检查/.test(error.message))
  const thrown = make({ throw: new TypeError('network down') })
  await assert.rejects(requireSavedCheckTarget(thrown.context), error => error.code === 'save_failed' && /未能确认结果.*未启动检查/.test(error.message))
  const stillDirty = make({ outcome: 'saved', unsaved: true })
  await assert.rejects(requireSavedCheckTarget(stillDirty.context), error => error.code === 'unsaved')
  const noTask = make({ outcome: 'saved', task: null })
  await assert.rejects(requireSavedCheckTarget(noTask.context), error => error.code === 'no_task')
  assert.equal(noTask.calls(), 0, '没有平台任务时连保存检查都不启动')

  // 用真实闸门接入控制器：保存冲突时平台预检一次都不能发出。
  const apiCalls = []
  const controller = new PlatformCheckController({ prepare: () => requireSavedCheckTarget(conflict.context), guides: () => guides,
    preflight: async (...args) => { apiCalls.push(args); return response() }, exportZip: async () => { apiCalls.push('export'); throw new Error('no') } })
  await controller.runPreflight()
  assert.equal(apiCalls.length, 0)
})

test('控制器按保存前置返回的真实修订/对象预检，校验通过后才进入可导出状态', async () => {
  const states = [], calls = []
  let prepared = target
  let release
  const gate = new Promise(resolve => { release = resolve })
  const controller = new PlatformCheckController({
    prepare: async () => { await gate; return prepared },
    guides: () => guides, onState: state => states.push(state),
    preflight: async (id, input) => { calls.push({ id, input }); return response() },
    exportZip: async () => { throw new Error('not now') },
  })
  const running = controller.runPreflight()
  await Promise.resolve()
  assert.equal(states.at(-1).phase, 'preparing')
  assert.equal(states.at(-1).busy, true)
  assert.equal(states.at(-1).canExport, false)
  assert.equal(calls.length, 0)
  release()
  await running
  assert.deepEqual(calls[0], { id: 'task-1', input: { expectedRevision: 3, objectIndex: 1 } })
  assert.equal(states.at(-1).phase, 'ready')
  assert.equal(states.at(-1).report.checkId, 'check-pre-1')
  assert.equal(states.at(-1).canExport, true)
  assert.equal(states.at(-1).busy, false)
  // 平台报告损坏时不能进入 ready。
  const malformed = []
  const bad = new PlatformCheckController({ prepare: async () => target, guides: () => guides,
    onState: state => malformed.push(state), preflight: async () => response({ revision: 2 }),
    exportZip: async () => { throw new Error('not now') } })
  await bad.runPreflight()
  assert.equal(malformed.at(-1).phase, 'error')
  assert.equal(malformed.at(-1).report, undefined)
  assert.match(malformed.at(-1).error, /不是当前已保存修订/)
  assert.equal(malformed.some(state => state.phase === 'ready'), false)
})

test('导出前重新确认同一保存版本，只发送已验证报告的 skip，并展示归档/缺失响应头', async () => {
  const states = [], exported = [], prepareTargets = []
  const reportWithSkip = response({ report: { checkedCount: 4, issues: [
    { fieldId: 'form_t6_01_name', code: 'invalid_option', message: '第二张选框无法映射', sheetIndex: 1 },
    { fieldId: 'form_t6_01_name', code: 'invalid_option', message: '同项重复', sheetIndex: 1 },
    { fieldId: 'form_t2_05_users', code: 'warning', message: '仅提示，不跳过' },
  ] } })
  const controller = new PlatformCheckController({
    prepare: async () => { prepareTargets.push(target); return target },
    guides: () => guides, onState: state => states.push(state),
    preflight: async () => reportWithSkip,
    exportZip: async (id, input) => { exported.push({ id, input }); return { blob: new Blob(['zip']),
      archive: { checkId: 'check-exp-1', revision: 3, objectIndex: 1, resultDigest: DIGEST, complete: true, warnings: [] } } },
  })
  await controller.runPreflight()
  assert.equal(states.at(-1).phase, 'ready')
  const result = await controller.exportDraft()
  assert.equal(result.archive.checkId, 'check-exp-1')
  assert.equal(prepareTargets.length, 2, '预检和导出前都必须重新确认保存状态')
  assert.deepEqual(exported[0], { id: 'task-1', input: { expectedRevision: 3, objectIndex: 1,
    skip: [{ fieldId: 'form_t6_01_name', sheetIndex: 1 }] } })
  assert.equal(states.at(-1).phase, 'exported')
  assert.equal(states.at(-1).archive.checkId, 'check-exp-1')
  assert.equal(states.at(-1).busy, false)
  assert.equal(states.at(-1).canExport, true)
})

test('报告后续版本变化不发送旧 skip；skip_not_allowed 明确失败且不自动去掉跳过项重试', async () => {
  let revision = 3, calls = 0
  const states = []
  const controller = new PlatformCheckController({
    prepare: async () => ({ ...target, revision }), guides: () => guides, onState: state => states.push(state),
    preflight: async () => response(),
    exportZip: async () => { calls++; return { blob: new Blob(['zip']), archive: {} } },
  })
  await controller.runPreflight()
  revision = 4
  assert.equal(await controller.exportDraft(), null)
  assert.equal(calls, 0)
  assert.equal(states.at(-1).phase, 'error')
  assert.match(states.at(-1).error, /第 3 版.*当前保存状态不一致.*重新预检/)
  assert.equal(states.at(-1).canExport, false)
  // 重新预检后服务返回 skip_not_allowed，不重试、不交付文件。
  revision = 4
  const rejected = []
  let exportCalls = 0
  const second = new PlatformCheckController({ prepare: async () => target, guides: () => guides,
    onState: state => rejected.push(state), preflight: async () => response(),
    exportZip: async (id, input) => { exportCalls++; rejected.push({ input }); throw new ApiError(409, 'skip_not_allowed', '跳过项不允许') } })
  await second.runPreflight()
  assert.equal(await second.exportDraft(), null)
  assert.equal(exportCalls, 1, '只尝试一次，不自动删除 skip 重发')
  assert.equal(rejected.at(-1).phase, 'error')
  assert.equal(rejected.at(-1).canExport, false)
  assert.equal(rejected.at(-1).archive, undefined)
  assert.match(rejected.at(-1).error, /不属于同一任务、修订和对象的已存档预检.*不会自动删减跳过项/)
})

test('错误映射覆盖任务失效、资源版本变化、冲突与网络/超时，不显示通过', () => {
  assert.match(checkErrorMessage(new ApiError(404, 'not_found', '记录不存在。'), '预检'), /不存在或已失效.*未完成预检/)
  assert.match(checkErrorMessage(new ApiError(409, 'resource_version_mismatch', '资源版本不一致'), '导出'), /资源版本已变化.*不能继续导出.*未完成检查/)
  assert.match(checkErrorMessage(new ApiError(409, 'revision_conflict', '冲突', { currentRevision: 7 }), '预检'), /第 7 版.*未启动预检/)
  assert.match(checkErrorMessage(new TypeError('Failed to fetch'), '预检'), /无法连接.*未完成.*没有通过结论/)
  assert.match(checkErrorMessage(new ApiError(504, 'timeout', '超时'), '预检'), /暂时不可用.*未完成.*没有通过结论/)
})

test('预检/导出按钮状态随保存、预检、失败、导出与归档结果收敛，忙碌时禁用重复操作', () => {
  const base = { error: '', busy: false }
  const idle = checkActionAvailability({ ...base, phase: 'idle', canExport: false })
  assert.deepEqual(idle, { retryVisible: false, retryDisabled: false, retryLabel: '重新预检',
    closeDisabled: false, exportVisible: false, exportDisabled: false, exportLabel: '尝试导出草稿' })
  const preparing = checkActionAvailability({ ...base, phase: 'preparing', busy: true, canExport: false })
  assert.equal(preparing.retryVisible, false)
  assert.equal(preparing.closeDisabled, true)
  assert.equal(preparing.exportVisible, false)
  const blocked = checkActionAvailability({ ...base, phase: 'blocked', error: '冲突', canExport: false })
  assert.equal(blocked.retryVisible, true)
  assert.equal(blocked.retryDisabled, false)
  assert.equal(blocked.closeDisabled, false)
  assert.equal(blocked.exportVisible, false, '未保存/冲突不能导出')
  const readyClean = checkActionAvailability({ ...base, phase: 'ready', canExport: true, report: response() }, false)
  assert.equal(readyClean.retryVisible, true)
  assert.equal(readyClean.exportVisible, true)
  assert.equal(readyClean.exportLabel, '下载标准 Word 材料包')
  const readyIssues = checkActionAvailability({ ...base, phase: 'ready', canExport: true, report: response() }, true)
  assert.equal(readyIssues.exportLabel, '仍然导出草稿')
  const failedDraft = checkActionAvailability({ ...base, phase: 'error', canExport: true, error: '服务失败' }, false)
  assert.equal(failedDraft.retryLabel, '重新预检')
  assert.equal(failedDraft.exportLabel, '仍然尝试导出草稿', '预检失败只允许另行尝试平台草稿导出，不是通过')
  const failedAfterReport = checkActionAvailability({ ...base, phase: 'error', canExport: true, report: response(), error: '网络中断' }, true)
  assert.equal(failedAfterReport.exportLabel, '重试导出草稿', '已有预检的导出临时失败可重试') 
  const exporting = checkActionAvailability({ ...base, phase: 'exporting', busy: true, canExport: false }, true)
  assert.equal(exporting.exportVisible, false, '导出中隐藏重复导出按钮')
  assert.equal(exporting.retryDisabled, true)
  assert.equal(exporting.closeDisabled, true)
  const exported = checkActionAvailability({ ...base, phase: 'exported', canExport: true, archive: { checkId: 'c', complete: true }, report: response() }, true)
  assert.equal(exported.exportVisible, true)
  assert.equal(exported.exportLabel, '再次导出草稿')
})
