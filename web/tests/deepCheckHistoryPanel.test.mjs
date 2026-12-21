import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, h, nextTick, reactive } from 'vue'

async function loadPanel() {
  const entry = fileURLToPath(new URL('virtual-deep-history-panel.ts', import.meta.url))
  const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), { name: 'deep-history-panel', resolveId(id) { return id === entry ? entry : null },
      load(id) { return id === entry ? "export { default as Panel } from '/src/operator/assistant/DeepCheckPanel.vue'" : null } }],
    build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).Panel
}
function host(tag, text = '') { return { tag, text, props: {}, children: [], parent: null } }
function nodes(item) { return [item, ...item.children.flatMap(nodes)] }
function textOf(item) { return nodes(item).map(node => node.text).join('') }
function buttons(root) { return nodes(root).filter(node => node.tag === 'button') }
async function settle() { for (let i = 0; i < 10; i++) { await Promise.resolve(); await nextTick() } }
const guides = [{ fieldId: 'form_t2_04_business_description', section: '表二 04 业务描述', howToFill: '说明实际用途', validatorRule: { type: 'text' } }]
const target = { taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', extraSheets: 1 }
function summary(checkId, overrides = {}) {
  return { checkId, kind: 'deep_check', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', status: 'partial',
    coverage: { status: 'partial', reviewed: 12, unresolved: 2, gapCount: 1, limitationCount: 2 }, createdAt: '2026-12-18T12:00:00Z', ...overrides }
}
function detail(checkId, { taskId = 'task-1', revision = 5, objectIndex = 1, status = 'partial', message = '历史负面问题仍保留' } = {}) {
  const partial = status === 'partial'
  return { checkId, kind: 'deep_check', taskId, revision, objectIndex, resourceVersion: revision === 5 ? 'rv-1' : 'rv-old',
    inputDigest: 'a'.repeat(64), resultDigest: 'b'.repeat(64), status,
    coverage: partial ? { status: 'partial', gaps: [{ kind: 'unreviewed_scope', reason: '历史未覆盖范围' }], limitations: ['历史质量限制'], reviewed: 12, unresolved: 2 }
      : { status: 'complete', gaps: [], limitations: [], reviewed: 8, unresolved: 0 },
    conclusions: [], issues: partial ? [{ issueId: 'hist-i1', field: 'form_t2_04_business_description', kind: 'quality', status: 'unresolved',
      message, source: 'local_rule', evidence: [{ fileName: '历史备案表.docx', quote: '历史原句' }] }] : [],
    createdAt: '2026-12-18T12:00:00Z' }
}
function rendererFactory() {
  return createRenderer({
    createElement: tag => host(tag), createText: text => host('#text', text), createComment: () => host('#comment'),
    setText: (node, text) => { node.text = text }, setElementText: (node, text) => { node.children = []; node.text = text },
    patchProp: (node, key, old, value) => { node.props[key] = value }, parentNode: node => node.parent,
    nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
    insert: (node, parent, before) => { node.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node) },
    remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1),
  })
}

test('打开即按任务首屏加载跨设备历史，不依赖localStorage；缺失覆盖计数不补0，旧版本/旧对象标签明确，加载更多只用上页cursor', async t => {
  const Panel = await loadPanel(), renderer = rendererFactory(), root = host('main')
  const d = summary('check-d'), c = summary('check-c', { revision: 4, objectIndex: 0, resourceVersion: 'rv-old', createdAt: '2026-12-18T11:59:00Z', coverage: { status: 'partial' } })
  const b = summary('check-b', { status: 'complete', coverage: { status: 'complete', reviewed: 8, unresolved: 0, gapCount: 0, limitationCount: 0 }, createdAt: '2026-12-18T11:58:00Z' })
  const a = summary('check-a', { createdAt: '2026-12-18T11:57:00Z' })
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    const text = String(url); calls.push({ url: text, method: init.method, body: init.body })
    assert.equal(init.method, 'GET', '只读历史列表不得有写调用')
    if (text.includes('cursor=opaque_next_1')) return Response.json({ items: [b, a] })
    return Response.json({ items: [d, c], nextCursor: 'opaque_next_1' })
  })
  const app = renderer.createApp({ render: () => h(Panel, { guides, owner: 'owner-a', taskId: 'task-1', currentRevision: 5, selectedObjectIndex: 1,
    draftFingerprint: 'fp1', prepare: async () => target, onBusy: () => {}, onLocate: () => {} }) })
  app.mount(root); await settle()
  assert.equal(calls.length, 1); assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task-1/deep-checks'); assert.equal(calls[0].url.includes('?'), false)
  let pageText = textOf(root)
  assert.match(pageText, /历史自查（跨设备）/)
  assert.match(pageText, /共加载 2 条历史归档（含 complete 与 partial）/)
  assert.match(pageText, /部分完成 · 覆盖不完整（非通过）.*平台第 5 版 · 对象序号 1 · 资源版本 rv-1.*已查 12 · 未解决 2 · 缺口 1 · 限制 2/)
  assert.match(pageText, /check-d.*归档时间 2026-12-18T12:00:00Z/)
  assert.match(pageText, /部分完成 · 覆盖不完整（非通过）.*旧版本 · 第 4 版.*旧对象 · 序号 0.*平台第 4 版 · 对象序号 0 · 资源版本 rv-old.*已查\/未解决\/缺口\/限制计数需查看详情（计数不可用，不当作0）/)
  assert.doesNotMatch(pageText, /检查编号 check-c.*已查 0/)
  assert.match(pageText, /快照对应当前修订与对象（非通过）/)
  // 分页只使用上一页完整 nextCursor；第二页包含 complete 与 partial，complete 也仅标执行完成、非通过。
  buttons(root).find(item => /^加载更多历史自查$/.test(textOf(item).trim())).props.onClick(); await settle()
  assert.equal(calls.length, 2); assert.equal(calls[1].url, '/api/operator/filing-assistant/tasks/task-1/deep-checks?cursor=opaque_next_1'); assert.equal(calls[1].method, 'GET')
  pageText = textOf(root)
  assert.match(pageText, /共加载 4 条历史归档/)
  for (const id of ['check-d', 'check-c', 'check-b', 'check-a']) assert.match(pageText, new RegExp(id))
  assert.match(pageText, /执行完成 · 覆盖完整（非通过）.*平台第 5 版 · 对象序号 1 · 资源版本 rv-1.*已查 8 · 未解决 0 · 缺口 0 · 限制 0/)
  assert.equal(buttons(root).some(item => /加载更多历史自查/.test(textOf(item))), false, '末页无 nextCursor 不显示加载更多')
  assert.equal(calls.every(call => call.method === 'GET' && call.url.includes('/deep-checks')), true)
  app.unmount()
})

test('点击历史摘要才 GET 详情并复用只读结果；旧修订/旧对象结果仍显示旧版/旧对象警告且保留旧负面问题', async t => {
  const Panel = await loadPanel(), renderer = rendererFactory(), root = host('main')
  const d = summary('check-d'), c = summary('check-c', { revision: 4, objectIndex: 0, resourceVersion: 'rv-old', createdAt: '2026-12-18T11:59:00Z' })
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    const text = String(url); calls.push({ url: text, method: init.method })
    if (text.endsWith('/deep-checks')) return Response.json({ items: [d, c] })
    if (text.endsWith('/deep-checks/check-d')) return Response.json(detail('check-d', { message: '当前归档中的负面问题仍保留' }))
    if (text.endsWith('/deep-checks/check-c')) return Response.json(detail('check-c', { revision: 4, objectIndex: 0, message: '旧版本负面问题仍保留' }))
    throw new Error('unexpected ' + text)
  })
  const app = renderer.createApp({ render: () => h(Panel, { guides, owner: 'owner-a', taskId: 'task-1', currentRevision: 5, selectedObjectIndex: 1,
    draftFingerprint: 'fp1', prepare: async () => target, onBusy: () => {}, onLocate: () => {} }) })
  app.mount(root); await settle()
  assert.equal(calls.length, 1, '仅打开列表不自动读取详情或解密')
  await buttons(root).find(item => item.props['aria-label'] === '查看历史深度自查 check-d 详情').props.onClick(); await settle()
  assert.equal(calls.length, 2); assert.equal(calls[1].url, '/api/operator/filing-assistant/tasks/task-1/deep-checks/check-d'); assert.equal(calls[1].method, 'GET')
  let pageText = textOf(root)
  assert.match(pageText, /已存档结果：.*通过平台 GET 重读的不可变历史结果.*不代表当前草稿或当前修订/)
  assert.match(pageText, /部分完成 · 覆盖不完整，不能显示为通过/)
  assert.match(pageText, /历史未覆盖范围/); assert.match(pageText, /历史质量限制/); assert.match(pageText, /当前归档中的负面问题仍保留/); assert.match(pageText, /历史原句/)
  // 选择另一条旧修订/旧对象历史：旧结果先被新 GET 替换，不把旧负面结论清除或套成当前。
  await buttons(root).find(item => item.props['aria-label'] === '查看历史深度自查 check-c 详情').props.onClick(); await settle()
  assert.equal(calls.length, 3); assert.equal(calls[2].url, '/api/operator/filing-assistant/tasks/task-1/deep-checks/check-c'); assert.equal(calls[2].method, 'GET')
  pageText = textOf(root)
  assert.match(pageText, /旧版本结果：.*仅适用于平台第 4 版；当前已保存为第 5 版/)
  assert.match(pageText, /旧稿结果：|已存档结果：/)
  assert.match(pageText, /对象不同：.*仅针对对象序号 0.*当前工作台正在编辑对象序号 1/)
  assert.match(pageText, /旧版本负面问题仍保留/); assert.match(pageText, /旧版本负面结论|旧版本负面问题仍保留/)
  assert.doesNotMatch(pageText, /当前归档中的负面问题仍保留/)
  assert.match(pageText, /平台第 4 版 · 对象序号 0 · 创建时间/)
  assert.equal(calls.every(call => call.method === 'GET'), true, '查看历史只 GET 列表/详情，无 POST、写草稿、清风险或提交')
  app.unmount()
})

test('历史首屏加载错误明确重试且无旧内容；切换任务立即清空旧列表与候选，任务2结果/列表不混入任务1', async t => {
  const Panel = await loadPanel(), renderer = rendererFactory(), root = host('main')
  let stage = 'fail', releaseTask2
  const d = summary('check-d'), e = summary('check-e', { createdAt: '2026-12-18T12:30:00Z' })
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    const text = String(url); calls.push({ url: text, method: init.method })
    if (text.includes('/tasks/task-2/deep-checks')) {
      if (!text.endsWith('/deep-checks')) return Response.json(detail('check-e', { taskId: 'task-2', message: '任务2历史问题' }))
      return await new Promise(resolve => { releaseTask2 = () => resolve(Response.json({ items: [e] })) })
    }
    if (text.endsWith('/deep-checks')) {
      if (stage === 'fail') return Response.json({ code: 'storage_unavailable', message: '历史存储暂不可用' }, { status: 503 })
      return Response.json({ items: [d] })
    }
    if (text.endsWith('/deep-checks/check-d')) return Response.json(detail('check-d', { message: '任务1历史问题仍保留' }))
    throw new Error('unexpected ' + text)
  })
  const config = reactive({ taskId: 'task-1' })
  const app = renderer.createApp({ render: () => h(Panel, { guides, owner: 'owner-a', taskId: config.taskId, currentRevision: 5, selectedObjectIndex: 1,
    draftFingerprint: 'fp1', prepare: async () => target, onBusy: () => {}, onLocate: () => {} }) })
  app.mount(root); await settle()
  let pageText = textOf(root)
  assert.match(pageText, /历史自查存储或加密归档暂不可用.*未完成加载历史自查.*不等于没有自查或已经通过/)
  assert.match(pageText, /重试加载历史自查/)
  assert.doesNotMatch(pageText, /check-d|共加载/)
  assert.equal(calls.length, 1); assert.equal(calls[0].method, 'GET')
  // 重试成功后只显示真实列表；再读取详情产生候选结果。
  stage = 'ok'
  buttons(root).find(item => /^重试加载历史自查$/.test(textOf(item).trim())).props.onClick(); await settle()
  pageText = textOf(root); assert.match(pageText, /check-d/); assert.doesNotMatch(pageText, /历史自查存储或加密归档暂不可用/)
  await buttons(root).find(item => item.props['aria-label'] === '查看历史深度自查 check-d 详情').props.onClick(); await settle()
  assert.match(textOf(root), /任务1历史问题仍保留/)
  // 切换任务：立即清空旧列表和已显示候选，即使新任务列表尚未返回也不保留任务1内容。
  config.taskId = 'task-2'; await nextTick()
  pageText = textOf(root)
  assert.match(pageText, /正在读取当前任务的历史深度自查摘要…已清空旧列表与候选/)
  assert.doesNotMatch(pageText, /check-d|任务1历史问题仍保留|共加载 1 条历史归档/)
  assert.equal(typeof releaseTask2, 'function')
  releaseTask2(); await settle()
  pageText = textOf(root)
  assert.match(pageText, /check-e/); assert.doesNotMatch(pageText, /check-d|任务1历史问题仍保留/)
  assert.match(pageText, /共加载 1 条历史归档/)
  // 任务2点历史详情只请求任务2路径，不读取任务1缓存。
  await buttons(root).find(item => item.props['aria-label'] === '查看历史深度自查 check-e 详情').props.onClick(); await settle()
  assert.match(textOf(root), /任务2历史问题/)
  assert.equal(calls.some(call => call.url.includes('/tasks/task-2/deep-checks/check-e') && call.method === 'GET'), true)
  assert.equal(calls.every(call => call.method === 'GET'), true, '错误/重试/切换/详情全流程均无写调用')
  app.unmount()
})
