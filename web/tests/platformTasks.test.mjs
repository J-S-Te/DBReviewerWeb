import test from 'node:test'
import assert from 'node:assert/strict'
import { ApiError } from '../src/lib/api.ts'
import {
  TaskSaver, batchContent, createPlatformTask, getPlatformTask, getAssistantResources,
  savePlatformTask, restorePlatformVersion, restoreAndLoadTask, listPlatformVersions, readTaskContent,
  describeContentChanges, contentFieldChanges, contentFingerprint, batchHasContent, taskContentBytes,
} from '../src/operator/assistant/platformTasks.ts'

const RESOURCE_VERSION = 'catalog-2026-12-18'
const delay = ms => new Promise(resolve => setTimeout(resolve, ms))
function deferred() {
  let resolve, reject
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail })
  return { promise, resolve, reject }
}
function content(value = '甲系统', extra = {}) {
  return {
    schemaVersion: 1,
    shared: { form_cover_01_name: '示例单位', ...extra },
    objects: [{
      values: { form_t2_01_system_name: value, form_t2_02_business: value === '甲系统' ? '教务管理' : '图书借阅' },
      sheets: [{ form_t6_01_name: '用户信息', form_t6_02_quantity: '2000' }],
    }],
    selected: 0,
  }
}
function detail(revision, value = '甲系统') {
  return {
    id: 'task-1', title: '首报任务', status: 'active', resourceVersion: RESOURCE_VERSION,
    currentRevision: revision, createdAt: '2026-12-18T08:00:00Z', updatedAt: '2026-12-18T08:0' + revision + ':00Z',
    content: content(value), parentRevision: revision > 1 ? revision - 1 : null,
  }
}
function setup(fake, overrides = {}) {
  const states = []
  const holder = { current: content() }
  const saver = new TaskSaver({
    getContent: () => holder.current,
    save: fake,
    makeId: (() => { let n = 0; return prefix => prefix + '-' + (++n) })(),
    onState: state => states.push(state),
    debounceMs: 15, maxWaitMs: 45,
    ...overrides,
  })
  saver.attach(detail(1), holder.current)
  return { saver, states, holder, change(value, extra) { holder.current = content(value, extra) } }
}

test('平台任务客户端走 /api 根路径，保存返回回执而不伪造详情', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push({ url, init })
    if (url.endsWith('/resources')) return Response.json({ resourceVersion: 'catalog-2026-12-18' })
    if (url.endsWith('/save')) return Response.json({ taskId: 'task-1', revision: 3 }, { status: 200 })
    if (url.endsWith('/restore')) return Response.json({ taskId: 'task-1', revision: 4 }, { status: 200 })
    if (init.method === 'POST') return Response.json({ taskId: 'task-1', revision: 1 }, { status: 201 })
    return Response.json({ items: [] })
  })
  const payload = content()
  const resources = await getAssistantResources()
  assert.equal(resources.resourceVersion, RESOURCE_VERSION)
  await createPlatformTask({ operationId: 'create-1', title: '新任务', content: payload, resourceVersion: resources.resourceVersion })
  const receipt = await savePlatformTask('task-1', {
    expectedRevision: 2, operationId: 'save-1', content: payload, source: 'web-edit', changeSummary: '修改 1 项字段',
    resourceVersion: resources.resourceVersion,
  })
  assert.deepEqual(receipt, { taskId: 'task-1', revision: 3 })
  assert.deepEqual(await restorePlatformVersion('task-1', { expectedRevision: 3, operationId: 'restore-1', fromRevision: 1 }),
    { taskId: 'task-1', revision: 4 })
  assert.equal(calls[0].url, '/api/operator/filing-assistant/resources')
  assert.equal(calls[1].url, '/api/operator/filing-assistant/tasks')
  assert.equal(calls[2].url, '/api/operator/filing-assistant/tasks/task-1/save')
  assert.equal(calls[3].url, '/api/operator/filing-assistant/tasks/task-1/restore')
  assert.equal(calls[1].init.headers.get('Content-Type'), 'application/json')
  assert.equal(calls[1].init.headers.has('Authorization'), false)
  const saved = JSON.parse(calls[2].init.body)
  assert.equal(saved.expectedRevision, 2)
  assert.equal(saved.operationId, 'save-1')
  assert.equal(saved.resourceVersion, RESOURCE_VERSION)
  assert.equal(saved.source, 'web-edit')
  assert.equal(saved.changeSummary, '修改 1 项字段')
  assert.equal(JSON.parse(calls[3].init.body).fromRevision, 1)
  await listPlatformVersions('task-1')
  assert.equal(calls[4].url, '/api/operator/filing-assistant/tasks/task-1/versions')
})

test('409 顶层修订和更新时间进入 ApiError 供冲突状态读取', async t => {
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    code: 'revision_conflict', message: '任务已被更新，请合并后再保存。', currentRevision: 7, updatedAt: '2026-12-18T08:07:00Z',
  }, { status: 409 }))
  await assert.rejects(getPlatformTask('task-1'), error =>
    error instanceof ApiError && error.code === 'revision_conflict' && error.details.currentRevision === 7 &&
    error.details.updatedAt === '2026-12-18T08:07:00Z')
})

test('任务内容仅发送规范字符串映射，旧风险与 Word 附加项放入下划线保留键并往返保留', () => {
  const guides = [
    { fieldId: 'form_cover_01_name', docType: 'filing_form' },
    { fieldId: 'form_t2_01_system_name', docType: 'filing_form' },
    { fieldId: 'form_t2_02_business', docType: 'filing_form' },
    { fieldId: 'form_t6_01_name', docType: 'filing_form' },
    { fieldId: 'form_t6_02_quantity', docType: 'filing_form' },
  ]
  const firstSheet = {
    values: { form_t6_01_name: '用户信息', form_t6_02_quantity: '2000' }, pending: {},
  }
  const batch = {
    shared: {
      values: { form_cover_01_name: '示例单位' },
      pending: { form_cover_01_name: { message: '单位名称需核对', sources: [], edited: true, original: { form_cover_01_name: '旧名称' } } },
    },
    selected: 0,
    objects: [{
      values: { form_t2_01_system_name: '甲系统', form_t2_02_business: '教务管理' },
      pending: { form_t2_02_business: {
        message: '材料不一致', sources: ['form_t6_01_name'], edited: true, original: { form_t2_02_business: '旧描述' },
        sourceSheet: firstSheet.values,
      } },
      wordDetails: { form_record_number: '123456789012' }, current: 0,
      sheets: [firstSheet, { values: { form_t6_01_name: '交易信息', form_t6_02_quantity: '3000' }, pending: {} }],
    }],
  }
  const canonical = batchContent(batch)
  assert.deepEqual(Object.keys(canonical).sort(), ['objects', 'schemaVersion', 'selected', 'shared'])
  assert.deepEqual(Object.keys(canonical.objects[0]).sort(), ['sheets', 'values'])
  assert.equal(Object.values(canonical.shared).every(value => typeof value === 'string'), true)
  assert.equal(Object.values(canonical.objects[0].values).every(value => typeof value === 'string'), true)
  assert.equal(canonical.objects[0].values._current, '0')
  assert.deepEqual(JSON.parse(canonical.objects[0].values._wordDetails), { form_record_number: '123456789012' })
  const storedPending = JSON.parse(canonical.objects[0].values._pendingChecks)
  assert.equal(storedPending.form_t2_02_business.message, '材料不一致')
  assert.equal(storedPending.form_t2_02_business.edited, true)
  assert.deepEqual(storedPending.form_t2_02_business.sources, ['form_t6_01_name'])
  assert.deepEqual(storedPending.form_t2_02_business.original, { form_t2_02_business: '旧描述' })
  assert.equal(storedPending.form_t2_02_business.slot, 0)
  assert.deepEqual(storedPending.form_t2_02_business.sourceSheet, firstSheet.values)
  const restored = readTaskContent(canonical, guides)
  assert.equal(restored.shared.values.form_cover_01_name, '示例单位')
  assert.equal(restored.shared.pending.form_cover_01_name.message, '单位名称需核对')
  assert.equal(restored.shared.pending.form_cover_01_name.edited, true)
  assert.equal(restored.objects[0].values.form_t2_01_system_name, '甲系统')
  assert.equal(restored.objects[0].wordDetails.form_record_number, '123456789012')
  assert.equal(restored.objects[0].current, 0)
  const risk = restored.objects[0].pending.form_t2_02_business
  assert.equal(risk.message, '材料不一致')
  assert.equal(risk.edited, true)
  assert.deepEqual(risk.sources, ['form_t6_01_name'])
  assert.deepEqual(risk.original, { form_t2_02_business: '旧描述' })
  assert.equal(risk.slot, 0)
  assert.equal(risk.sourceSheet, restored.objects[0].sheets[0].values, '来源表六应重新绑定到实际对象，跨设备不串表')
  assert.equal(restored.objects[0].sheets[0].values.form_t6_02_quantity, '2000')
  assert.deepEqual(batchContent(restored), canonical, '完整风险、当前表六和附加项再次保存应保持同一规范内容') 
  // 当前表六下标也保存并恢复，不把用户切到第二张的状态重置回第一张。
  batch.objects[0].current = 1
  batch.selected = 0
  const onSecond = readTaskContent(batchContent(batch), guides)
  assert.equal(onSecond.objects[0].current, 1)
  assert.equal(onSecond.objects[0].pending.form_t2_02_business.sourceSheet, onSecond.objects[0].sheets[0].values)
  assert.equal(batchHasContent(restored), true)
  assert.throws(() => readTaskContent({ ...canonical, schemaVersion: 2 }, guides), /版本不兼容/)
  assert.throws(() => readTaskContent({ ...canonical, selected: 3 }, guides), /有效的对象/)
  const badCurrent = structuredClone(canonical)
  badCurrent.objects[0].values._current = '9'
  assert.throws(() => readTaskContent(badCurrent, guides), /当前表六下标无效/)
})

test('超长字段值、风险说明与附件按 Unicode 码点分片保存并原样拼回，不裁剪风险', () => {
  const guides = [{ fieldId: 'form_t2_02_business' }, { fieldId: 'form_t6_01_name' }]
  const bigValue = '😀'.repeat(12001) + '终'
  const bigRisk = '风险说明'.repeat(3000)
  const bigDetails = JSON.stringify([{ name: 'x'.repeat(12050), function: '系统' }])
  const batch = {
    shared: { values: {}, pending: {} }, selected: 0,
    objects: [{
      values: { form_t2_02_business: bigValue },
      pending: { form_t2_02_business: { message: bigRisk, edited: true, sources: [], original: { form_t2_02_business: '旧值' } } },
      wordDetails: { report_subsystems: bigDetails }, current: 0,
      sheets: [{ values: { form_t6_01_name: '正常数据' }, pending: {} }],
    }],
  }
  const canonical = batchContent(batch)
  const values = canonical.objects[0].values
  assert.equal(Object.hasOwn(values, 'form_t2_02_business'), false, '超长原字段由分片键承载')
  assert.ok(Object.keys(values).some(key => key.startsWith('_chunk_form_t2_02_business_0')))
  for (const map of [canonical.shared, ...canonical.objects.flatMap(item => [item.values, ...item.sheets])]) {
    for (const value of Object.values(map)) {
      assert.ok(Array.from(value).length <= 10000)
      assert.equal(value.includes('\u0000'), false)
    }
  }
  assert.ok(taskContentBytes(canonical) <= 2 * 1024 * 1024)
  const restored = readTaskContent(canonical, guides)
  assert.equal(restored.objects[0].values.form_t2_02_business, bigValue)
  assert.equal(restored.objects[0].pending.form_t2_02_business.message, bigRisk)
  assert.equal(restored.objects[0].wordDetails.report_subsystems, bigDetails)
  assert.equal(restored.objects[0].sheets[0].values.form_t6_01_name, '正常数据')
})

test('任务内容超过 2 MiB 时明确拒绝保存，不裁剪内容，Saver 不发请求并保留本页', async () => {
  const oversized = {
    shared: { values: { form_cover_01_name: '名'.repeat(2 * 1024 * 1024) }, pending: {} },
    selected: 0, objects: [{ values: {}, pending: {}, current: 0, sheets: [{ values: {}, pending: {} }] }],
  }
  assert.throws(() => batchContent(oversized), /超过平台单任务 2 MiB 上限.*尚未保存到平台/)
  let calls = 0, shouldFail = false
  const current = { schemaVersion: 1, shared: { a: '小' }, objects: [{ values: {}, sheets: [{}] }], selected: 0 }
  const states = []
  const saver = new TaskSaver({
    getContent: () => { if (shouldFail) throw new Error('任务内容约 3000 KiB，超过平台单任务 2 MiB 上限，尚未保存到平台。请精简内容；本页内容仍保留。'); return current },
    save: async () => { calls++; return detail(2) },
    onState: state => states.push(state), debounceMs: 5, maxWaitMs: 15,
  })
  saver.attach(detail(1), current)
  shouldFail = true
  saver.notifyChange()
  assert.equal(states.at(-1).phase, 'error')
  assert.match(states.at(-1).error, /2 MiB.*尚未保存到平台/)
  assert.equal(states.some(state => state.savedAction === 'saved'), false)
  assert.equal(await saver.flush(), 'failed')
  assert.equal(calls, 0)
  assert.equal(states.at(-1).phase, 'error')
})


test('保存前不显示成功，保存中再次编辑时只有后续版本确认后才显示已保存', async () => {
  const pending = []
  const calls = []
  const fake = (id, input) => {
    calls.push({ id, input })
    const item = deferred()
    pending.push(item)
    return item.promise
  }
  const { saver, states, change } = setup(fake)
  assert.equal(states.at(-1).phase, 'saved')
  assert.equal(states.at(-1).savedAction, 'loaded')
  change('乙系统')
  saver.notifyChange()
  assert.equal(states.at(-1).phase, 'dirty')
  const first = saver.flush()
  await delay(0)
  assert.equal(states.at(-1).phase, 'saving')
  assert.equal(states.some(state => state.phase === 'saved' && state.savedAction === 'saved'), false)
  assert.equal(calls[0].input.expectedRevision, 1)
  assert.equal(calls[0].input.operationId, 'save-1')
  assert.match(calls[0].input.changeSummary, /修改 2 项字段/)
  change('丙系统')
  saver.notifyChange()
  pending[0].resolve(detail(2, '乙系统'))
  await delay(0)
  assert.equal(calls.length, 2)
  assert.equal(calls[1].input.expectedRevision, 2)
  assert.equal(calls[1].input.operationId, 'save-2')
  assert.equal(calls[1].input.content.objects[0].values.form_t2_01_system_name, '丙系统')
  assert.equal(states.some(state => state.phase === 'saved' && state.savedAction === 'saved'), false)
  pending[1].resolve(detail(3, '丙系统'))
  assert.equal(await first, 'saved')
  assert.equal(states.at(-1).phase, 'saved')
  assert.equal(states.at(-1).confirmedRevision, 3)
  assert.equal(states.at(-1).savedAction, 'saved')
})

test('保存失败保留本页且不显示已保存，人工重试沿用同一操作号直到回执确认', async () => {
  const attempts = []
  const fake = async (id, input) => {
    attempts.push({ id, input })
    if (attempts.length === 1) throw new TypeError('network down')
    return detail(attempts.length, '乙系统')
  }
  const { saver, states, holder, change } = setup(fake)
  change('乙系统')
  saver.notifyChange()
  assert.equal(await saver.flush(), 'failed')
  assert.equal(states.at(-1).phase, 'error')
  assert.equal(states.at(-1).confirmedRevision, 1)
  assert.equal(states.at(-1).errorUnknown, true)
  assert.match(states.at(-1).error, /保存结果尚未确认|无法连接/)
  assert.equal(holder.current.objects[0].values.form_t2_01_system_name, '乙系统')
  assert.equal(states.some(state => state.savedAction === 'saved'), false)
  // 失败后的新输入只做本地保护，不自动发新请求。
  change('丙系统')
  saver.notifyChange()
  await delay(25)
  assert.equal(attempts.length, 1)
  assert.equal(states.at(-1).phase, 'error')
  assert.equal(await saver.flush(), 'saved')
  assert.equal(attempts.length, 3, '先完成原操作号核对，再自动保存期间新产生的输入')
  assert.equal(attempts[1].input.operationId, attempts[0].input.operationId)
  assert.equal(attempts[1].input.expectedRevision, 1)
  assert.equal(attempts[1].input.content.objects[0].values.form_t2_01_system_name, '乙系统')
  assert.equal(attempts[2].input.expectedRevision, 2)
  assert.equal(attempts[2].input.content.objects[0].values.form_t2_01_system_name, '丙系统')
  assert.equal(states.at(-1).phase, 'saved')
  assert.equal(states.at(-1).confirmedRevision, 3)
})

test('冲突保留本页与摘要且不静默覆盖；用户确认后才基于服务器最新版另存下一版', async () => {
  const calls = []
  const fake = async (id, input) => {
    calls.push({ id, input })
    if (calls.length === 1) throw new ApiError(409, 'revision_conflict', '任务已被更新，请合并后再保存。', {
      currentRevision: 4, updatedAt: '2026-12-18T08:04:00Z',
    })
    return detail(5, '乙系统')
  }
  const { saver, states, holder, change } = setup(fake)
  change('乙系统')
  saver.notifyChange()
  assert.equal(await saver.flush(), 'conflict')
  assert.equal(calls.length, 1)
  assert.equal(states.at(-1).phase, 'conflict')
  assert.equal(states.at(-1).confirmedRevision, 1)
  assert.equal(states.at(-1).conflict.expectedRevision, 1)
  assert.equal(states.at(-1).conflict.serverRevision, 4)
  assert.equal(states.at(-1).conflict.serverUpdatedAt, '2026-12-18T08:04:00Z')
  assert.match(states.at(-1).conflict.localSummary.text, /修改 2 项字段/)
  assert.equal(holder.current.objects[0].values.form_t2_01_system_name, '乙系统')
  await delay(25)
  assert.equal(calls.length, 1, '冲突后不得自动覆盖或自动重试')
  assert.equal(await saver.saveOverConflict(), 'saved')
  assert.equal(calls.length, 2)
  assert.equal(calls[1].input.expectedRevision, 4)
  assert.notEqual(calls[1].input.operationId, calls[0].input.operationId)
  assert.equal(calls[1].input.source, 'web-conflict-keep-local')
  assert.equal(calls[1].input.content.objects[0].values.form_t2_01_system_name, '乙系统')
  assert.equal(states.at(-1).phase, 'saved')
  assert.equal(states.at(-1).confirmedRevision, 5)
  assert.equal(states.at(-1).conflict, undefined)
  // 另一条明确路径：重新载入服务器版本后，本页以新基线继续编辑。
  saver.attach(detail(4, '丙系统'), content('丙系统'))
  assert.equal(states.at(-1).phase, 'saved')
  assert.equal(states.at(-1).confirmedRevision, 4)
  assert.equal(states.at(-1).savedAction, 'loaded')
})

test('冲突后即使本页已改回旧基线，另存也真正基于服务器修订提交而不冒充已保存', async () => {
  const calls = []
  const fake = async (id, input) => {
    calls.push(input)
    if (calls.length === 1) throw new ApiError(409, 'revision_conflict', '任务已被更新，请合并后再保存。', { currentRevision: 4 })
    return detail(5, '甲系统')
  }
  const { saver, states, holder, change } = setup(fake)
  const baseline = holder.current
  change('乙系统'); saver.notifyChange()
  assert.equal(await saver.flush(), 'conflict')
  holder.current = baseline
  assert.equal(await saver.saveOverConflict(), 'saved')
  assert.equal(calls.length, 2)
  assert.equal(calls[1].expectedRevision, 4)
  assert.deepEqual(calls[1].content, baseline)
  assert.equal(states.at(-1).confirmedRevision, 5)
})

test('浏览器校验定时器接收者时，表六连续录入仍能自动合并保存', { timeout: 2000 }, async t => {
  // Node 原生定时器允许以任意对象调用，这里补上浏览器对调用接收者的限制。
  for (const name of ['setTimeout', 'clearTimeout']) {
    const timer = globalThis[name]
    t.mock.method(globalThis, name, function (...args) {
      if (this != null && this !== globalThis) throw new TypeError(name + ': Illegal invocation')
      return timer(...args)
    })
  }
  const saved = deferred()
  const calls = []
  const { saver, holder, states } = setup(async (id, input) => {
    calls.push(input)
    return { ...detail(2), id, content: input.content }
  }, { onSaved: saved.resolve })
  for (const amount of ['1', '1.25']) {
    holder.current = content()
    holder.current.objects[0].sheets[0].form_t6_07_records = amount
    saver.notifyChange()
  }
  assert.equal(calls.length, 0)
  await saved.promise
  assert.equal(calls.length, 1)
  assert.equal(calls[0].expectedRevision, 1)
  assert.equal(calls[0].content.objects[0].sheets[0].form_t6_07_records, '1.25')
  assert.equal(states.at(-1).phase, 'saved')
  assert.equal(states.at(-1).confirmedRevision, 2)
})

test('防抖合并连续输入且有最大等待，稳定后只确认本页最新内容的版本', async () => {
  const calls = []
  const fake = async (id, input) => {
    calls.push(input)
    return { ...detail(calls.length + 1), content: input.content }
  }
  const { saver, states, holder, change } = setup(fake, { debounceMs: 12, maxWaitMs: 38 })
  for (let index = 0; index < 6; index++) {
    change('系统' + index)
    saver.notifyChange()
    await delay(5)
  }
  for (let wait = 0; wait < 20 && states.at(-1).phase !== 'saved'; wait++) await delay(5)
  assert.equal(states.at(-1).phase, 'saved')
  assert.ok(calls.length >= 1 && calls.length < 6, '连续输入应合并而不是逐字保存')
  assert.equal(calls.at(-1).content.objects[0].values.form_t2_01_system_name, holder.current.objects[0].values.form_t2_01_system_name)
  assert.equal(states.at(-1).confirmedRevision, calls.length + 1)
})

test('默认保存先核对回执再 GET 最新详情，仅回执确认后进入已保存状态', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push({ url, init })
    if (init.method === 'POST') return Response.json({ taskId: 'task-1', revision: 2 })
    if (url.endsWith('/tasks/task-1')) return Response.json(detail(2, '乙系统'))
    throw new Error('unexpected ' + url)
  })
  const states = []
  const holder = { current: content() }
  const saver = new TaskSaver({ getContent: () => holder.current, onState: state => states.push(state) })
  saver.attach(detail(1), holder.current)
  holder.current = content('乙系统')
  saver.notifyChange()
  await delay(0)
  assert.equal(states.some(state => state.savedAction === 'saved'), false)
  assert.equal(await saver.flush(), 'saved')
  assert.deepEqual(calls.map(call => call.url), [
    '/api/operator/filing-assistant/tasks/task-1/save', '/api/operator/filing-assistant/tasks/task-1',
  ])
  const sent = JSON.parse(calls[0].init.body)
  assert.equal(sent.expectedRevision, 1)
  assert.equal(sent.resourceVersion, RESOURCE_VERSION)
  assert.equal(sent.source, 'web-edit')
  assert.equal(states.at(-1).phase, 'saved')
  assert.equal(states.at(-1).confirmedRevision, 2)
  assert.equal(states.at(-1).savedAction, 'saved')
})

test('恢复只返回回执后必须读取新详情；详情未达到回执修订时不得冒充恢复完成', async t => {
  let staleDetail = false
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push({ url, method: init.method, body: init.body ? JSON.parse(init.body) : null })
    if (url.endsWith('/restore')) return Response.json({ taskId: 'task-1', revision: 4 })
    if (url.endsWith('/tasks/task-1')) return Response.json(detail(staleDetail ? 3 : 4, '甲系统'))
    throw new Error('unexpected ' + url)
  })
  const input = { expectedRevision: 3, operationId: 'restore-op-1', fromRevision: 1 }
  const restored = await restoreAndLoadTask('task-1', input)
  assert.equal(restored.currentRevision, 4)
  assert.deepEqual(calls.map(call => call.url), [
    '/api/operator/filing-assistant/tasks/task-1/restore', '/api/operator/filing-assistant/tasks/task-1',
  ])
  assert.deepEqual(calls[0].body, input)
  staleDetail = true
  await assert.rejects(restoreAndLoadTask('task-1', { ...input, operationId: 'restore-op-2' }), /尚未确认恢复/)
})

test('任务缺少真实资源版本时不发保存请求并明确未保存', async () => {
  let calls = 0
  const states = []
  const saver = new TaskSaver({ getContent: () => content('乙系统'), save: async () => { calls++; return detail(2) }, onState: state => states.push(state) })
  saver.attach({ ...detail(1), resourceVersion: '' }, content())
  saver.notifyChange()
  assert.equal(await saver.flush(), 'failed')
  assert.equal(calls, 0)
  assert.equal(states.at(-1).phase, 'error')
  assert.match(states.at(-1).error, /缺少真实资源版本.*无法确认保存|尚未保存/)
  assert.equal(states.some(state => state.savedAction === 'saved'), false)
})

test('差异摘要区分字段、风险和结构，版本对比只列字段差异', () => {
  const before = content()
  const after = content('乙系统')
  after.shared._pendingChecks = JSON.stringify(['form_cover_01_name'])
  assert.deepEqual(describeContentChanges(before, after), {
    fieldChanges: 2, riskChanges: 1, draftMetadataChanges: 0, objectCountBefore: 1, objectCountAfter: 1,
    sheetCountBefore: 1, sheetCountAfter: 1, total: 3, text: '修改 2 项字段，更新 1 项核对标记',
  })
  const changes = contentFieldChanges(before, after, [{ fieldId: 'form_t2_01_system_name', section: '系统名称' }])
  assert.equal(changes.length, 2)
  assert.equal(changes.some(item => item.label.includes('系统名称') && item.before === '甲系统' && item.after === '乙系统'), true)
})

test('访谈草稿只存对象保留键 _guidanceState，往返/分片不丢失、不进入业务字段差异或校验输入', () => {
  const guides = [{ fieldId: 'form_t2_01_system_name' }]
  const draft = { version: 1, taskId: 'task-1', objectIndex: 0, sheetIndex: 0, guideSignature: 'sig',
    answers: { form_t2_04_business_description: '只写访谈草稿，不写正式字段' }, sources: {}, basis: {}, adopted: {}, deferred: {}, step: 0 }
  const baseline = {
    shared: { values: {}, pending: {} }, selected: 0,
    objects: [{ values: { form_t2_01_system_name: '甲系统' }, pending: {}, current: 0, sheets: [{ values: {}, pending: {} }], guidanceState: draft }],
  }
  const canonical = batchContent(baseline)
  assert.equal(typeof canonical.objects[0].values._guidanceState, 'string')
  assert.deepEqual(JSON.parse(canonical.objects[0].values._guidanceState), draft)
  assert.equal(Object.hasOwn(canonical.objects[0].values, 'form_t2_04_business_description'), false, '访谈答案不写入正式字段')
  assert.equal(Object.values(canonical.objects[0].values).includes('只写访谈草稿，不写正式字段'), false)
  const restored = readTaskContent(canonical, guides)
  assert.equal(restored.objects[0].values.form_t2_01_system_name, '甲系统')
  assert.equal(restored.objects[0].guidanceRaw, canonical.objects[0].values._guidanceState)
  assert.equal(restored.objects[0].guidanceState, undefined, '任务层不直接信任元数据内容，交由访谈校验后使用')
  assert.deepEqual(batchContent(restored), canonical, '未修改访谈草稿时再次保存保留原始元数据')
  // 仅访谈草稿变化：fingerprint 改变用于平台保存，字段差异为空，摘要明确是草稿元数据。
  const changed = { ...draft, step: 2 }
  const after = { ...baseline, objects: [{ ...baseline.objects[0], guidanceState: changed }] }
  const beforeContent = canonical, afterContent = batchContent(after)
  assert.notEqual(contentFingerprint(beforeContent), contentFingerprint(afterContent))
  assert.deepEqual(contentFieldChanges(beforeContent, afterContent, guides), [])
  const summary = describeContentChanges(beforeContent, afterContent)
  assert.equal(summary.fieldChanges, 0)
  assert.equal(summary.riskChanges, 0)
  assert.equal(summary.draftMetadataChanges, 1)
  assert.equal(summary.total, 1)
  assert.match(summary.text, /草稿元数据/)
  // 超过 10000 码点的草稿仍走保留键分片，不混入普通字段。
  const longDraft = { ...draft, answers: { form_t2_04_business_description: '访'.repeat(10500) } }
  const longBatch = { ...baseline, objects: [{ ...baseline.objects[0], guidanceState: longDraft }] }
  const longContent = batchContent(longBatch)
  const keys = Object.keys(longContent.objects[0].values)
  assert.equal(keys.includes('_guidanceState'), false)
  assert.equal(keys.some(key => key.startsWith('_chunk__guidanceState_')), true)
  assert.equal(Object.values(longContent.objects[0].values).every(value => Array.from(value).length <= 10000), true)
  assert.deepEqual(JSON.parse(readTaskContent(longContent, guides).objects[0].guidanceRaw), longDraft)
})
