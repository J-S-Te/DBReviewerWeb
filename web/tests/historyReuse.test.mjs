import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, h, reactive } from 'vue'
import { draftKey } from '../src/operator/assistant/fields.ts'
import { validateTaskImportJob } from '../src/operator/assistant/platformImportJobs.ts'
import {
  PlatformImportController, validateImportRecord, validateImportSummary,
} from '../src/operator/assistant/platformImports.ts'

const actor = {
  id: '账号甲', subjectId: '单位甲', subjectName: '单位甲 & 分部', roleCode: 'ROLE_OPERATOR',
  portal: 'operator', dataScope: 'UNIT', pages: ['/operator/filings'], mustChangePassword: false,
}
const filing = {
  id: '11111111-1111-4111-8111-111111111111', number: '甲-001', systemName: '科研平台',
  organizationName: actor.subjectName, status: 'approved', level: '2', assessmentOrg: '机构甲',
}
const file = {
  id: '22222222-2222-4222-8222-222222222222', kind: 'classification_report',
  fileName: '旧报告.DOCX', uploadedAt: '2026-01-02T00:00:00Z', size: 13 * 1024 * 1024,
}
const taskId = '33333333-3333-4333-8333-333333333333'
const jobId = '44444444-4444-4444-8444-444444444444'
const importId = '55555555-5555-4555-8555-555555555555'
const task = '/api/operator/filing-assistant/tasks/' + taskId
const jobs = task + '/import-jobs'
const imports = task + '/imports'
const filings = '/api/v1/operator/filings'
const selectedAt = '2026-11-20T12:34:00Z'
const reference = { filingId: filing.id, attachmentId: file.id, materialRevision: 0 }
const historySource = { ...reference, selectedAt }
const target = { taskId, revision: 5, objectIndex: 1, resourceVersion: 'rv' }
const metadata = {
  ...target, historySource, createdAt: selectedAt, materialKind: file.kind,
  fileName: file.fileName, fileDigest: '1'.repeat(64),
}
const queued = {
  ...metadata, jobId, status: 'queued', attempts: 0, cancelRequested: false, updatedAt: selectedAt,
}
const summary = {
  ...metadata, importId, reviewerRevision: 'r', guideVersion: 'g', mappingVersion: 'm',
  counts: { total: 1, ready: 1, needsReview: 0, unsupported: 0 },
  extractionStatus: 'extracted', adoptionStatus: 'never_applied',
}
const fieldId = 'form_cover_unit_name'
const detail = {
  ...summary, proposal: { counts: summary.counts, proposals: [{
    itemId: 'unit', status: 'ready', source: { label: '单位名称' }, targetScope: 'unit',
    rawValue: '原单位', candidateValue: '原单位', mappedFields: [{ fieldId, value: '原单位' }],
    affectedFieldIds: [fieldId], evidence: [{ precision: 'cell', quote: '原单位' }],
  }] },
}

test('作业、取件摘要和详情保留受限来源，拒绝来源篡改及额外私有字段', () => {
  for (const [validate, sample] of [
    [validateTaskImportJob, queued], [validateImportSummary, summary], [validateImportRecord, detail],
  ]) {
    assert.deepEqual(validate(sample, { taskId }).historySource, historySource)
    for (const bad of [
      { filingId: 'wrong' }, { attachmentId: '' }, { materialRevision: -1 },
      { materialRevision: 1.2 }, { selectedAt: 'invalid' }, { text: '私有字段' },
    ]) {
      assert.throws(() => validate({ ...sample, historySource: { ...historySource, ...bad } }, { taskId }))
    }
  }
  for (const changed of [
    undefined, { ...historySource, attachmentId: importId }, { ...historySource, materialRevision: 1 },
    { ...historySource, selectedAt: '2026-11-21T00:00:00Z' },
  ]) {
    assert.throws(() => validateTaskImportJob({ ...queued, historySource: changed }, queued))
  }
})

test('即使作业成功，归档详情缺失原来源或来自其他版本也不得显示候选', async () => {
  let source, state
  const controller = new PlatformImportController({
    onState: next => { state = next },
    guides: () => [], taskId: () => taskId, getImport: async () => ({ ...detail, historySource: source }),
  })
  for (source of [undefined, { ...historySource, materialRevision: 1 }]) {
    assert.equal(await controller.loadCompletedImportJob(summary), false)
    assert.equal(state.record, undefined)
  }
  controller.dispose()
})

globalThis.Document ??= class Document {}
globalThis.ShadowRoot ??= class ShadowRoot {}
const entry = fileURLToPath(new URL('../src/operator/assistant/PlatformImportPanel.vue', import.meta.url))
const output = await build({
  configFile: false, logLevel: 'silent', plugins: [vue()],
  build: {
    write: false, lib: { entry, formats: ['es'] },
    rollupOptions: {
      external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } },
    },
  },
})
const chunk = output[0].output.find(part => part.isEntry)
const Panel = (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).default

/**
 * 用途 创建 Vue 测试渲染器的内存节点，保存事件和值。
 * 参数 tag 为标签，text 为初始文案。
 * 返回值 节点对象。
 */
function node(tag, text = '') {
  return {
    tag, text, props: {}, children: [], options: [], value: '',
    addEventListener: () => {}, removeEventListener: () => {}, getRootNode: () => ({}),
  }
}
const renderer = createRenderer({
  createElement: tag => node(tag), createText: text => node('#text', text),
  createComment: () => node('#comment'), setText: (item, text) => { item.text = text },
  setElementText: (item, text) => { item.children = []; item.text = text },
  patchProp: (item, key, old, value) => { item.props[key] = value },
  parentNode: item => item.parent,
  nextSibling: item => item.parent?.children[item.parent.children.indexOf(item) + 1],
  insert: (item, parent, before) => {
    item.parent = parent
    parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, item)
  },
  remove: item => item.parent?.children.splice(item.parent.children.indexOf(item), 1),
})

/**
 * 用途 遍历面板实际渲染的节点。
 * 参数 root 为当前子树根节点。
 * 返回值 包含根节点的所有子孙节点。
 */
function nodes(root) {
  return [root, ...root.children.flatMap(nodes)]
}

/**
 * 用途 挂载工作台面板，记录真实请求，仅替换同源服务端响应。
 * 参数 t 为测试上下文，respond 提供各用例的业务响应。
 * 返回值 可操作的面板、调用记录和响应式会话。
 */
async function mount(t, respond) {
  const calls = []
  const commits = []
  const root = node('main')
  const props = reactive({
    actor: { ...actor }, owner: draftKey(actor.id, actor.subjectId), taskId, currentRevision: 5,
    selectedObjectIndex: 1, taskArchived: false, guides: [{ fieldId, section: '单位名称' }],
    batch: {
      shared: { values: { [fieldId]: '现单位' } },
      objects: [{ values: {}, sheets: [] }, { values: { form_t2_01_system_name: '科研平台' }, sheets: [] }],
    },
    prepare: async () => { calls.push({ method: 'save' }); return target },
    commitTaskDetail: (_, change) => commits.push(change),
  })
  t.mock.method(globalThis, 'fetch', async (path, { method, headers, body, signal }) => {
    const url = new URL(path, 'http://fixture')
    const call = { path: url.pathname, query: Object.fromEntries(url.searchParams), method, headers, body, signal }
    calls.push(call)
    if (method === 'GET' && [imports, jobs].includes(call.path)) return Response.json({ items: [] })
    return respond(call)
  })
  const app = renderer.createApp({ render: () => h(Panel, props) })
  app.mount(root)
  t.after(() => app.unmount())
  await setImmediate()
  return {
    props, calls, commits, text: () => nodes(root).map(item => item.text).join(''),
    find: id => nodes(root).find(item => item.props.id === id)?.props,
    pick: () => nodes(root).find(item => item.props['aria-label'] === '选择采纳 单位名称')?.props,
    click: async id => {
      const button = nodes(root).find(item => item.props.id === id)
      assert.ok(button, '缺少操作 ' + id)
      assert.ok(!button.props.disabled, '操作被禁用 ' + id)
      button.props.onClick()
      await setImmediate()
    },
  }
}

test('显式搜索和翻页后才选备案和 DOCX，保存后只发送标识，成功仅呈现待采纳差异', async t => {
  let poll
  const realTimer = globalThis.setTimeout
  t.mock.method(globalThis, 'setTimeout', (fn, ms, ...rest) => {
    if (ms !== 1500) return realTimer(fn, ms, ...rest)
    poll = fn
    return 1
  })
  const ui = await mount(t, ({ path, query, method }) => {
    if (path === filings) return Response.json(query.cursor ? { items: [filing] } : {
      items: [
        { ...filing, organizationName: '其他单位', systemName: '跨单位' },
        { ...filing, status: 'returned', systemName: '已退回' },
        { ...filing, cancelledAt: selectedAt, systemName: '失效备案' },
      ], nextCursor: 'p2',
    })
    if (path === filings + '/' + filing.id + '/attachments') return Response.json({
      materialRevision: 0, items: [
        file, { ...file, id: taskId, kind: 'supporting', fileName: '佐证.docx' },
        { ...file, id: jobId, fileName: '扫描.pdf' },
        { ...file, id: importId, size: 21 * 1024 * 1024, fileName: '超限.docx' },
      ],
    })
    if (path === jobs && method === 'POST') {
      return Response.json(queued, { status: 202, headers: { 'X-Filing-Job-Created': 'true' } })
    }
    if (path === jobs + '/' + jobId) return Response.json({
      ...queued, status: 'succeeded', attempts: 1, importId, startedAt: selectedAt, finishedAt: selectedAt,
    })
    if (path === imports + '/' + importId) return Response.json(detail)
    throw new Error('未预期调用 ' + path)
  })
  assert.equal(ui.calls.length, 2)
  await ui.click('history-reuse-open')
  assert.equal(ui.calls.length, 2, '打开时不自动查询备案')
  ui.find('history-reuse-query')['onUpdate:modelValue'](' 科研 ')
  await ui.click('history-reuse-search')
  assert.doesNotMatch(ui.text(), /跨单位|已退回|失效备案/)
  await ui.click('history-reuse-more')
  assert.deepEqual(ui.calls.at(-1).query, {
    organization: actor.subjectName, limit: '20', q: '科研', status: 'approved',
    lifecycle: 'active', cursor: 'p2',
  })
  assert.match(ui.text(), /与当前对象同名/)
  assert.equal(ui.calls.length, 4)
  ui.find('history-reuse-filing').onChange({ target: { value: filing.id } })
  await setImmediate()
  assert.match(ui.text(), /旧报告.DOCX/)
  assert.doesNotMatch(ui.text(), /佐证.docx|扫描.pdf|超限.docx/)
  assert.equal(ui.find('history-reuse-start').disabled, true)
  ui.find('history-reuse-file').onChange({ target: { value: file.id } })
  await setImmediate()
  assert.match(ui.text(), /材料第 0 版/)
  assert.equal(ui.calls.length, 5)
  await ui.click('history-reuse-start')
  assert.deepEqual(ui.calls.slice(5).map(call => call.method), ['save', 'POST'])
  const request = ui.calls.at(-1)
  assert.equal(request.path, jobs)
  assert.equal(request.headers.get('Content-Type'), 'application/json')
  assert.deepEqual(JSON.parse(request.body), { ...reference, expectedRevision: 5, objectIndex: 1 })
  assert.equal(ui.pick(), undefined)
  poll()
  await setImmediate()
  assert.match(ui.text(), /历史备案.*材料第 0 版.*选择时间/)
  assert.ok(ui.text().includes(filing.id))
  assert.ok(ui.text().includes(file.id))
  assert.equal(ui.pick().checked, false)
  ui.pick().onChange({ target: { checked: true } })
  await setImmediate()
  assert.match(ui.text(), /当前值.*采纳后.*现单位.*原单位/)
  assert.deepEqual(ui.commits, [])
  assert.equal(ui.calls.filter(call => call.method === 'POST').length, 1)
})

test('切换对象会取消未完成的附件读取，归档和会话不匹配时没有复用入口', async t => {
  const ui = await mount(t, async ({ path }) => {
    if (path === filings) return Response.json({ items: [filing] })
    return new Promise(() => {})
  })
  await ui.click('history-reuse-open')
  await ui.click('history-reuse-search')
  ui.find('history-reuse-filing').onChange({ target: { value: filing.id } })
  await setImmediate()
  const { signal } = ui.calls.at(-1)
  ui.props.selectedObjectIndex = 0
  await setImmediate()
  assert.ok(signal.aborted)
  assert.equal(ui.find('history-reuse-start'), undefined)
  ui.props.taskArchived = true
  await setImmediate()
  assert.equal(ui.find('history-reuse-open'), undefined)
  ui.props.taskArchived = false
  ui.props.actor.id = '账号乙'
  await setImmediate()
  assert.equal(ui.find('history-reuse-open'), undefined)
  assert.equal(ui.calls.some(call => call.method === 'POST'), false)
})

test('保存过程中撤销会话权限时不提交历史引用，版本缺失时不提供原件', async t => {
  let materialRevision
  const ui = await mount(t, ({ path }) => {
    if (path === filings) return Response.json({ items: [filing] })
    if (path.endsWith('/attachments')) return Response.json({ materialRevision, items: [file] })
    throw new Error('不允许提交')
  })
  await ui.click('history-reuse-open')
  await ui.click('history-reuse-search')
  ui.find('history-reuse-filing').onChange({ target: { value: filing.id } })
  await setImmediate()
  assert.match(ui.text(), /无法核实材料版本/)
  assert.equal(ui.find('history-reuse-file'), undefined)
  materialRevision = 3
  await ui.click('history-reuse-search')
  ui.find('history-reuse-filing').onChange({ target: { value: filing.id } })
  await setImmediate()
  ui.find('history-reuse-file').onChange({ target: { value: file.id } })
  const pending = Promise.withResolvers()
  ui.props.prepare = () => pending.promise
  await setImmediate()
  await ui.click('history-reuse-start')
  ui.props.actor.pages = []
  await setImmediate()
  pending.resolve(target)
  await setImmediate()
  assert.equal(ui.find('history-reuse-open'), undefined)
  assert.equal(ui.calls.some(call => call.method === 'POST'), false)
})

test('从服务器历史摘要打开候选时也要核对原先选定的历史材料', async () => {
  let state
  const controller = new PlatformImportController({
    taskId: () => taskId, guides: () => [], onState: next => { state = next },
    listImports: async () => ({ items: [summary] }),
    getImport: async () => ({ ...detail, historySource: { ...historySource, attachmentId: taskId } }),
  })
  await controller.loadHistory()
  assert.deepEqual(state.history.items[0].historySource, historySource)
  await controller.loadImport(importId)
  assert.equal(state.record, undefined)
  assert.match(state.error, /来源/)
  controller.dispose()
})

test('历史材料受理时失效只提示重选，排队后失效不退回本机重传', async t => {
  let accepted = false
  const ui = await mount(t, ({ path }) => {
    if (path === filings) return Response.json({ items: [filing] })
    if (path.endsWith('/attachments')) return Response.json({ materialRevision: 0, items: [file] })
    if (path === jobs && !accepted) return Response.json({ code: 'not_found' }, { status: 404 })
    if (path === jobs) return Response.json({
      ...queued, attempts: 1, startedAt: selectedAt, finishedAt: selectedAt,
      status: 'failed', errorCode: 'task_unavailable',
    }, { status: 202, headers: { 'X-Filing-Job-Created': 'false' } })
    throw new Error('不能读取已失效的候选')
  })
  await ui.click('history-reuse-open')
  await ui.click('history-reuse-search')
  ui.find('history-reuse-filing').onChange({ target: { value: filing.id } })
  await setImmediate()
  for (accepted of [false, true]) {
    ui.find('history-reuse-file').onChange({ target: { value: file.id } })
    await setImmediate()
    await ui.click('history-reuse-start')
    assert.equal(ui.pick(), undefined)
    assert.match(ui.text(), /历史材料.*重新选择/)
  }
  assert.deepEqual(ui.calls.filter(call => call.method === 'POST').map(call => call.path), [jobs, jobs])
})

test('历史材料候选仍需显式采纳，撤销基于新修订并重读平台回执', async () => {
  const updates = []
  const writes = []
  let revision = 5
  const controller = new PlatformImportController({
    taskId: () => taskId, guides: () => [], objectCount: () => 2, sheetCount: () => 0,
    prepare: async () => ({ ...target, revision }), getImport: async () => detail,
    applyImport: async (id, recordId, body) => {
      writes.push({ id, recordId, body })
      return { taskId, revision: ++revision }
    },
    undoImport: async (id, recordId, body) => {
      writes.push({ id, recordId, body })
      return { taskId, revision: ++revision }
    },
    fetchTask: async id => ({ id, currentRevision: revision }),
    onTaskDetail: (result, change) => updates.push([result.currentRevision, change.kind]),
  })
  assert.equal(await controller.loadCompletedImportJob(summary), true)
  assert.equal(await controller.applySelected(), false)
  assert.deepEqual(writes, [])
  assert.equal(controller.setSelected('unit', true), true)
  assert.equal(await controller.applySelected(), true)
  assert.deepEqual(updates, [[6, 'apply']])
  assert.equal(await controller.undoLast(), true)
  assert.deepEqual(updates, [[6, 'apply'], [7, 'undo']])
  assert.deepEqual(writes.map(({ id, recordId, body }) => [id, recordId, body.expectedRevision]), [
    [taskId, importId, 5], [taskId, importId, 6],
  ])
  assert.deepEqual(writes[0].body.selections, [{ proposalId: 'unit' }])
  controller.dispose()
})
