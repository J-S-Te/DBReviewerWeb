import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { createRenderer, h, nextTick } from 'vue'
import { RouterView, createMemoryHistory, createRouter } from 'vue-router'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'

const entry = fileURLToPath(new URL('virtual-handoff-resubmit-entry.ts', import.meta.url))
const [bundle] = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent', plugins: [vue(), { name: 'handoff-resubmit-test', resolveId: id => id === entry ? entry : null, load: id => id === entry ? ["export { default as Submission } from '/src/views/FilingSubmission.vue'", "export { default as Scoped } from '/src/views/ScopedBusinessDetail.vue'", "export { session } from '/src/lib/session.ts'"].join('\n') : null }], build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue', 'vue-router'], output: { codeSplitting: false, paths: { vue: import.meta.resolve('vue'), 'vue-router': import.meta.resolve('vue-router') } } } } })
const views = await import('data:text/javascript;base64,' + Buffer.from(bundle.output.find(chunk => chunk.type === 'chunk' && chunk.isEntry).code).toString('base64'))
function element(tag, text = '') { const node = Object.assign(new EventTarget(), { tag, text, children: [], props: {}, style: {}, getRootNode: () => document, showModal: () => { node.open = true }, close: () => { node.open = false } }); Object.defineProperty(node, 'options', { get: () => node.children }); return node }
const renderer = createRenderer({ createElement: tag => element(tag), createText: text => element('#text', text), createComment: () => element('#comment'), setText: (node, value) => { node.text = value }, setElementText: (node, value) => { node.children = []; node.text = value }, patchProp: (node, key, old, value) => { node.props[key] = value }, parentNode: node => node.parent, nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1], insert: (node, parent, before) => { node.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node) }, remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1) })
const nodes = node => [node, ...node.children.flatMap(nodes)], text = node => nodes(node).map(item => item.text).join('')
const taskId = '31313131-aaaa-4111-8111-000000000001', handoffId = '31313131-bbbb-4111-8111-000000000002', exportId = '31313131-cccc-4111-8111-000000000003', filingId = 'f1111111-1111-4111-8111-111111111111', linkId = '31313131-dddd-4111-8111-000000000004', ownerId = '31313131-eeee-4111-8111-000000000005'
const returned = { version: 4, action: 'return_for_correction', toStatus: 'returned', fromStatus: 'pending_initial', comment: '请修订两份材料', operator: '合成审核员', occurredAt: '2026-12-18T01:00:00Z', correctionItems: [{ target: '备案表第 2 页', requirement: '核对地址' }, { target: '定级报告第 3 页', requirement: '补全依据' }] }
const handoff = () => ({ handoffId, kind: 'handoff_manifest', taskId, revision: 5, objectIndex: 0, resourceVersion: 'rv-1', exportCheckId: exportId, inputDigest: 'a'.repeat(64), resultDigest: 'c'.repeat(64), manifest: { contractVersion: 'handoff.v1', objectName: '教务系统', confirmedLevel: '第三级', materialCount: 2, sheetCount: 0, export: { checkId: exportId, inputDigest: 'a'.repeat(64), resultDigest: 'b'.repeat(64), createdAt: '2026-12-20T11:30:00Z' } }, createdAt: '2026-12-20T12:00:00Z' })
const task = () => ({ id: taskId, title: '助手任务', status: 'active', resourceVersion: 'rv-1', currentRevision: 5, createdAt: '2026-12-20T10:00:00Z', updatedAt: '2026-12-20T11:00:00Z', content: { schemaVersion: 1, shared: {}, objects: [{ values: { form_t2_01_system_name: '教务系统' }, sheets: [] }], selected: 0 } })
const link = status => ({ linkId, taskId, objectIndex: 0, filingId, systemName: '教务系统', organizationName: 'unit', status, note: '', createdBy: ownerId, createdAt: '2026-12-20T12:10:00Z' })

/** 真实工作台 CTA 的路径与参数（HandoffPanel 运行测试已断言实际 href）：从这里进入 Submission → Scoped。 */
function ctaHref() { return '/operator/filings/new?' + new URLSearchParams({ organization: 'unit', taskId, handoffId }).toString() }
async function settle() { for (let i = 0; i < 5; i++) await setImmediate() }
async function mountChain(t, scenario) {
  const backend = { status: scenario, consumed: new Set(scenario === 'draft' ? [] : [handoffId]), writes: [], conflicts: 0, detail: { id: filingId, version: 5, systemName: '教务系统', number: '', organizationName: 'unit', assessmentOrg: 'org', status: scenario, allowedActions: scenario === 'withdrawn' ? ['submit'] : ['edit', 'submit'] } }
  t.mock.method(globalThis, 'fetch', async (url, options = {}) => {
    const target = String(url), parsed = new URL(target, 'http://fixture'), method = options.method ?? 'GET'
    if (method === 'POST' && parsed.pathname === '/api/v1/operator/filings/' + filingId + '/submit') {
      const body = JSON.parse(options.body); backend.writes.push({ url: target, body }); const triesHandoff = Object.hasOwn(body, 'handoffId') || Object.hasOwn(body, 'taskId')
      // 模拟后端 submission.go / handoff_submissions：一份清单只成功绑定一次，且仅首次送审可绑定；旧清单重现返回 409。
      if (triesHandoff && (backend.consumed.has(body.handoffId) || backend.status !== 'draft' || body.taskId !== taskId)) { backend.conflicts++; return Response.json({ code: 'conflict', message: '送审清单已使用或不属于首次草稿提交' }, { status: 409 }) }
      if (triesHandoff) backend.consumed.add(body.handoffId); backend.status = 'pending_initial'; backend.detail.status = 'pending_initial'; backend.detail.allowedActions = []; backend.detail.version++; return Response.json({ id: filingId, version: backend.detail.version })
    }
    if (method === 'GET' && parsed.pathname === '/api/operator/filing-assistant/tasks/' + taskId) return Response.json(task())
    if (method === 'GET' && parsed.pathname === '/api/operator/filing-assistant/tasks/' + taskId + '/handoffs/' + handoffId) return Response.json(handoff())
    if (method === 'GET' && parsed.pathname === '/api/operator/filing-assistant/tasks/' + taskId + '/formal-links') return Response.json({ items: [link(scenario)] })
    if (method === 'GET' && parsed.pathname === '/api/v1/operator/filings/' + filingId + '/attachments') return Response.json({ items: [] })
    if (method === 'GET' && parsed.pathname === '/api/v1/operator/filings/' + filingId + '/review-history') return Response.json({ items: scenario === 'returned' ? [returned] : [] })
    if (method === 'GET' && parsed.pathname.startsWith('/api/v1/operator/filings/' + filingId + '/deadlines/')) return Response.json({})
    if (method === 'GET' && parsed.pathname === '/api/v1/operator/filings/' + filingId) return Response.json(backend.detail)
    throw new Error('unexpected request ' + method + ' ' + target)
  })
  globalThis.Document = EventTarget; globalThis.document = Object.assign(new EventTarget(), { visibilityState: 'visible' }); globalThis.window = new EventTarget(); views.session.value = { pages: [], permissions: [] }
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/operator/filings/new', component: views.Submission, props: { audience: 'operator' } }, { path: '/:audience?/:resource/:id', component: views.Scoped, props: { audience: 'operator' } }, { path: '/:pathMatch(.*)*', component: views.Scoped, props: { audience: 'operator' } }] }); await router.push(ctaHref())
  const root = element('main'), app = renderer.createApp({ render: () => h(RouterView) }).use(router); t.after(() => { app.unmount(); delete globalThis.document; delete globalThis.Document; delete globalThis.window }); app.mount(root); await settle()
  const all = tag => nodes(root).filter(node => node.tag === tag), button = label => all('button').find(node => text(node).trim() === label), submit = () => nodes(all('dialog').find(node => node.open)).find(node => node.tag === 'form').props.onSubmit({ preventDefault: () => {} }); return { root, all, button, submit, state: backend, router }
}

for (const scenario of ['withdrawn']) test('工作台CTA进入已消费清单对应原办件 ' + scenario + '：重定向不带旧taskId/handoffId；重提仅提交实际所需答复/普通体，后端式409防线通过', async t => {
  assert.equal(new URL(ctaHref(), 'http://fixture').searchParams.get('handoffId'), handoffId); const { root, all, button, submit, state, router } = await mountChain(t, scenario)
  assert.equal(router.currentRoute.value.path, '/operator/filings/' + filingId); assert.deepEqual({ ...router.currentRoute.value.query }, { organization: 'unit' }, '原办件URL不再携带已消费清单 taskId/handoffId'); const page = text(root); assert.doesNotMatch(page, /提交后将关联所选送审清单|所选送审清单链接无效/)
  if (scenario === 'returned') { const replies = all('textarea').filter(node => node.props['aria-label']?.includes('补正答复')); assert.equal(replies.length, 2); replies[0].props['onUpdate:modelValue']('已按退回要求核对备案表'); replies[1].props['onUpdate:modelValue']('已补充定级依据'); await nextTick() }
  const action = button('重新提交'); assert.ok(action); assert.equal(action.props.disabled, false); action.props.onClick(); await nextTick(); assert.doesNotMatch(text(all('dialog').find(node => node.open)), /关联所选送审清单/); await submit(); await settle()
  assert.equal(state.writes.length, 1); assert.equal(state.writes[0].url, '/api/v1/operator/filings/' + filingId + '/submit?organization=unit'); assert.equal(state.writes[0].body.expectedVersion, 5); assert.equal('taskId' in state.writes[0].body || 'handoffId' in state.writes[0].body, false)
  if (scenario === 'returned') assert.deepEqual(state.writes[0].body, { expectedVersion: 5, correctionResponse: { returnVersion: 4, answers: [{ itemIndex: 0, reply: '已按退回要求核对备案表' }, { itemIndex: 1, reply: '已补充定级依据' }] } }); else assert.deepEqual(state.writes[0].body, { expectedVersion: 5 }, 'withdrawn 无逐项要求，仅普通重提版本体；不伪造答复也不带旧清单')
  assert.equal(state.conflicts, 0); assert.deepEqual([...state.consumed], [handoffId], '首次消费记录未被覆盖或再次写入'); assert.match(text(root), /备案已重新提交，等待初审/); assert.doesNotMatch(text(root), /送审清单已使用或不属于首次草稿提交/)
})
