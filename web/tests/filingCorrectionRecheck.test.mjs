import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { createRenderer, h, nextTick, reactive } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'

/**
 * 用途 编译监管端两个真实入口，隔离与补正复审无关的原件预览编辑器。
 * 参数 无。
 * 返回值 共享测试会话、备案详情和材料审阅组件。
 */
async function compileViews() {
  const entry = fileURLToPath(new URL('recheck-entry.ts', import.meta.url))
  const source = [
    "export { default as detail } from '/src/views/CaseDetail.vue'",
    "export { default as review } from '/src/views/FilingReview.vue'",
    "export { session } from '/src/lib/session.ts'",
  ].join('\n')
  const [bundle] = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), {
      name: 'recheck-test',
      resolveId: id => id === entry || id.endsWith('/FilingMaterialReview.vue') ? id : null,
      load: id => id === entry ? source : id.endsWith('/FilingMaterialReview.vue')
        ? '<template><div>原件预览</div></template>' : null,
    }],
    build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: {
      external: ['vue', 'vue-router'],
      output: { codeSplitting: false,
        paths: { vue: import.meta.resolve('vue'), 'vue-router': import.meta.resolve('vue-router') } },
    } },
  })
  const { code } = bundle.output.find(chunk => chunk.type === 'chunk' && chunk.isEntry)
  return import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))
}

const views = await compileViews()
const audit = 'admin.grade.filing.audit'
const endpoint = '/api/v1/filings/case-a/correction-recheck'
const round = { version: 6, returnVersion: 4, previousRevision: 2, revision: 3 }
const before = { attachmentId: 'old', fileName: '旧表.docx', location: '第 2 页', quote: '原单位甲' }
const after = { attachmentId: 'new', fileName: '新表.docx', location: '第 3 页', quote: '现单位乙' }
const result = {
  ...round, status: 'succeeded', mode: 'partial', warnings: ['部分页面无法提取'],
  items: [
    { title: '核对名称', source: 'requirement', status: 'resolved', reason: '已更名',
      before: [before], after: [after] },
    { title: '核对地址', source: 'requirement', status: 'partial', reason: '尚缺门牌号' },
    { title: '核对域名', source: 'issue', status: 'unresolved', reason: '与原表相同' },
    { title: '新增疑点', source: 'issue', status: 'introduced', reason: '缺少依据' },
    { title: '核对设备', source: 'issue', status: 'unverified', reason: '图中未识别' },
  ],
  changes: [
    { label: '单位全称', kind: 'field', change: 'modified', before, after },
    { label: '业务用途', kind: 'paragraph', change: 'added', after: { ...after, quote: '承载业务' } },
    { label: '旧称', kind: 'paragraph', change: 'removed', before: { ...before, quote: '曾用名' } },
  ],
}

/**
 * 用途 提供 Vue 宿主树及原生对话框的打开、关闭状态。
 * 参数 tag 为节点名，text 为初始文字。
 * 返回值 渲染器可更新的内存节点。
 */
function element(tag, text = '') {
  const node = Object.assign(new EventTarget(), {
    tag, text, children: [], props: {}, style: {}, getRootNode: () => document,
    showModal: () => { node.open = true },
    close: () => { node.open = false },
  })
  return node
}

const renderer = createRenderer({
  createElement: tag => element(tag), createText: text => element('#text', text),
  createComment: () => element('#comment'),
  setText: (node, value) => { node.text = value },
  setElementText: (node, value) => {
    node.children = []
    node.text = value
  },
  patchProp: (node, key, old, value) => { node.props[key] = value },
  parentNode: node => node.parent,
  nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
  insert: (node, parent, before) => {
    node.parent = parent
    parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node)
  },
  remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1),
})

/**
 * 用途 按渲染顺序查找组件节点。
 * 参数 root 为待检索的宿主树根节点。
 * 返回值 当前节点和后代节点。
 */
function nodes(root) {
  return [root, ...root.children.flatMap(nodes)]
}

/**
 * 用途 汇总节点文字以验证原文顺序和归属。
 * 参数 root 为待核对节点。
 * 返回值 当前节点及后代文字。
 */
function text(root) {
  return nodes(root).map(node => node.text).join('')
}

/**
 * 用途 隔离同源请求并挂载指定监管入口。
 * 参数 t 为测试上下文，view 为入口名，response 为首轮响应，permissions 为用户权限。
 * 返回值 渲染树、请求记录、按钮查询方法、可更新的响应与路由属性。
 */
async function mount(t, view, response, permissions = [audit]) {
  const props = reactive(view === 'detail' ? { kind: 'filings' } : { id: 'case-a' })
  const state = { response, requests: [], props }
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    if (url.endsWith('/correction-recheck')) {
      state.requests.push({ url, method: options.method, body: options.body && JSON.parse(options.body) })
      const data = await state.response
      return data instanceof Response ? data : Response.json(data, {
        status: options.method === 'POST' ? 202 : 200,
      })
    }
    if (/\/(attachments|review-history)$/.test(url)) return Response.json({ items: [] })
    if (url.includes('/prechecks')) return Response.json({}, { status: 404 })
    return Response.json({ id: url.split('/').at(-1), version: 6, systemName: '合成备案',
      organizationName: '合成单位', status: 'pending_initial', allowedActions: [] })
  })
  globalThis.Document = EventTarget
  globalThis.document = Object.assign(new EventTarget(), { visibilityState: 'visible' })
  globalThis.window = new EventTarget()
  views.session.value = { portal: 'admin', pages: [], permissions }
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/filings/:id', component: views[view] },
    { path: '/:pathMatch(.*)*', component: views[view] },
  ] })
  await router.push('/filings/case-a')
  const root = element('main')
  const app = renderer.createApp({ render: () => h(views[view], props) }).use(router)
  t.after(() => {
    app.unmount()
    delete globalThis.document
    delete globalThis.Document
    delete globalThis.window
  })
  app.mount(root)
  await setImmediate()
  /**
   * 用途 根据用户可见名称定位操作。
   * 参数 label 为按钮文字开头。
   * 返回值 匹配按钮，找不到时返回空值。
   */
  const button = label => nodes(root).find(node =>
    node.tag === 'button' && text(node).trim().startsWith(label))
  return { root, state, button }
}

test('同一判定仅计一次，保留历史原题，技术故障与缺证分别筛选', async t => {
  const first = result.items[0]
  const { root, button } = await mount(t, 'detail', {
    ...result, warnings: [], items: [
      first, { ...first, source: 'issue', title: '同一旧题', groupedWith: 1 },
      { ...result.items[4], reviewKind: 'technical', priorPending: true, title: '供应商超时' },
      { ...result.items[4], reviewKind: 'missing_evidence', title: '缺新原件' },
      { ...result.items[4], reviewKind: 'routine_manual', title: '核验印章' },
    ],
  })
  assert.ok(button('全部 4'))
  assert.ok(button('已解决 1'))
  assert.ok(button('证据不足 1'))
  assert.match(text(root), /同一旧题/)
  assert.equal(nodes(root).filter(n => n.tag === 'details' && n.props.class === 'item').length, 4)
  button('技术未完成').props.onClick()
  await nextTick()
  assert.match(text(root), /供应商超时/)
  assert.match(text(root), /上轮待核/)
  assert.doesNotMatch(text(root), /核验印章|缺新原件|同一旧题/)
  button('常规线下查验').props.onClick()
  await nextTick()
  assert.match(text(root), /核验印章/)
})

test('不隐藏不一致的历史回执，原件不同不能合并', async t => {
  const first = result.items[0]
  const { root, button } = await mount(t, 'detail', { ...result, items: [
    first, { ...first, title: '其他对象', source: 'issue', groupedWith: 1,
      after: [{ ...after, attachmentId: 'new2' }] },
    { ...first, title: '判定冲突', source: 'issue', groupedWith: 1, status: 'unresolved' },
  ] })
  assert.ok(button('全部 3'))
  assert.match(text(root), /其他对象/)
  assert.match(text(root), /判定冲突/)
})

for (const view of ['detail', 'review']) {
  test(view + ' 仅有备案审核权限才读取复审，未重提不显示', async t => {
    const { root, state } = await mount(t, view, { status: 'none' }, ['admin.grade.case.edit'])
    assert.deepEqual(state.requests, [])
    views.session.value = { portal: 'admin', pages: [], permissions: [audit] }
    await setImmediate()
    assert.deepEqual(state.requests.map(row => row.url), [endpoint])
    assert.doesNotMatch(text(root), /补正复审/)
  })
}

test('备案详情按状态筛选逐项判定，原文顺序与出处独立于字段和段落差异', async t => {
  const { root, button } = await mount(t, 'detail', result)
  assert.match(text(root), /部分页面无法提取/)
  assert.doesNotMatch(text(root), /全部已解决|全部通过/)
  for (const label of ['已解决', '部分解决', '未解决', '新增', '证据不足']) {
    assert.ok(button(label), label)
  }
  const first = nodes(root).find(node => node.tag === 'details' && text(node).includes('核对名称'))
  assert.match(text(first), /已更名.*旧表.docx.*第 2 页.*原单位甲.*新表.docx.*第 3 页.*现单位乙/s)
  button('部分解决').props.onClick()
  await nextTick()
  assert.match(text(root), /尚缺门牌号/)
  assert.doesNotMatch(text(root), /核对名称|核对域名/)
  assert.match(text(root), /字段.*单位全称.*原单位甲.*现单位乙/s)
  assert.match(text(root), /段落.*业务用途.*承载业务.*旧称.*曾用名/s)
  assert.equal(button('重新复审'), undefined)
})

test('材料审阅切换案卷忽略迟到数据，离开审核权限立即移除证据', async t => {
  const pending = Promise.withResolvers()
  const { root, state, button } = await mount(t, 'review', pending.promise)
  state.response = { ...result, mode: 'local', items: [], changes: [], warnings: [] }
  state.props.id = 'case-b'
  await setImmediate()
  pending.resolve(result)
  await setImmediate()
  assert.equal(state.requests.at(-1)?.url, '/api/v1/filings/case-b/correction-recheck')
  assert.match(text(root), /本地/)
  button('查看逐项对照').props.onClick()
  await nextTick()
  assert.doesNotMatch(text(root), /原单位甲|已全部解决|全部已解决/)
  state.response = result
  button('刷新复审').props.onClick()
  await setImmediate()
  assert.match(text(root), /原单位甲/)
  views.session.value = { portal: 'admin', permissions: [] }
  await nextTick()
  assert.doesNotMatch(text(root), /原单位甲|补正复审/)
})

for (const authorizeText of [false, true]) {
  test((authorizeText ? '授权文字' : '仅本地') + ' 确认后按版本重试，受理后轮询至结束', async t => {
    t.mock.timers.enable({ apis: ['setTimeout'] })
    const { root, state, button } = await mount(t, 'detail', {
      ...round, status: 'failed', canRetry: true,
    })
    assert.match(text(root), /复审失败/)
    button('重新复审').props.onClick()
    await nextTick()
    const dialog = nodes(root).find(node => node.tag === 'dialog' && node.open)
    assert.match(text(dialog), /本次.*脱敏.*外部模型.*图片.*自动通过/s)
    assert.equal(state.requests.length, 1)
    state.response = { ...round, status: 'queued' }
    button(authorizeText ? '授权本次' : '仅本地').props.onClick()
    await setImmediate()
    assert.deepEqual(state.requests.at(-1), {
      url: endpoint, method: 'POST', body: { expectedVersion: 6, authorizeText },
    })
    assert.match(text(root), /排队/)
    state.response = { ...round, status: 'running' }
    t.mock.timers.tick(10000)
    await setImmediate()
    assert.match(text(root), /复审中/)
    state.response = { ...result, mode: 'ai' }
    t.mock.timers.tick(10000)
    await setImmediate()
    assert.match(text(root), /AI.*原单位甲/s)
    t.mock.timers.tick(10000)
    await setImmediate()
    assert.deepEqual(state.requests.map(row => row.method), ['GET', 'POST', 'GET', 'GET'])
  })
}

test('材料审阅在弹窗内核实缺口，重新复审失败后仍能刷新和再次重试', async t => {
  const { root, state, button } = await mount(t, 'review', { ...result, canRetry: true })
  button('查看逐项对照').props.onClick()
  await nextTick()
  const dialog = nodes(root).find(node => node.tag === 'dialog' && node.open)
  assert.match(text(dialog), /部分页面无法提取/)
  button('重新复审').props.onClick()
  await nextTick()
  state.response = { ...round, status: 'failed', canRetry: true }
  button('仅本地').props.onClick()
  await setImmediate()
  assert.match(text(root), /复审失败/)
  assert.ok(button('刷新复审'))
  assert.ok(button('重新复审'))
  assert.doesNotMatch(text(root), /原单位甲/)
})

test('重新读取被拒时清除已呈现的原文和重试操作，不自动重新授权', async t => {
  const { root, state, button } = await mount(t, 'detail', { ...result, canRetry: true })
  assert.match(text(root), /原单位甲/)
  state.response = Response.json({ message: '当前无权查看' }, { status: 403 })
  button('刷新复审').props.onClick()
  await setImmediate()
  assert.match(text(root), /当前无权查看/)
  assert.doesNotMatch(text(root), /原单位甲|现单位乙/)
  assert.equal(button('重新复审'), undefined)
  assert.deepEqual(state.requests.map(row => row.method), ['GET', 'GET'])
})

test('取消授权不写入，退回轮次已变更时丢弃原文并且不自动重发', async t => {
  const { root, state, button } = await mount(t, 'detail', { ...result, canRetry: true })
  button('重新复审').props.onClick()
  await nextTick()
  const dialog = nodes(root).find(node => node.tag === 'dialog' && node.open)
  nodes(dialog).find(node => node.tag === 'button' && text(node) === '取消').props.onClick()
  await nextTick()
  assert.deepEqual(state.requests.map(row => row.method), ['GET'])
  button('重新复审').props.onClick()
  await nextTick()
  state.response = Response.json({ message: '请刷新后重试' }, { status: 409 })
  button('授权本次').props.onClick()
  await setImmediate()
  assert.match(text(root), /请刷新后重试/)
  assert.doesNotMatch(text(root), /原单位甲|现单位乙/)
  state.response = { status: 'none' }
  button('刷新复审').props.onClick()
  await setImmediate()
  assert.deepEqual(state.requests.map(row => row.method), ['GET', 'POST', 'GET'])
  assert.doesNotMatch(text(root), /补正复审/)
})
