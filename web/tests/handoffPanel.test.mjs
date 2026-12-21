import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, h, nextTick, reactive } from 'vue'
import { draftKey } from '../src/operator/assistant/fields.ts'

async function loadPanel() {
  const entry = fileURLToPath(new URL('virtual-handoff-panel.ts', import.meta.url))
  const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), { name: 'handoff-panel', resolveId(id) { return id === entry ? entry : null },
      load(id) { return id === entry ? "export { default as Panel } from '/src/operator/assistant/HandoffPanel.vue'" : null } }],
    build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).Panel
}
function host(tag, text = '') { return { tag, text, props: {}, children: [], parent: null } }
function nodes(item) { return [item, ...item.children.flatMap(nodes)] }
function textOf(item) { return nodes(item).map(node => node.text).join('') }
function buttons(root) { return nodes(root).filter(node => node.tag === 'button') }
async function settle() { for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() } }

const handoffId = 'aaaaaaaa-1111-4111-8111-111111111111', exportId = 'bbbbbbbb-2222-4222-8222-222222222222'
const target = { taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', extraSheets: 1 }
function rawHandoff(overrides = {}) {
  return { handoffId, kind: 'handoff_manifest', taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', exportCheckId: exportId,
    inputDigest: 'a'.repeat(64), resultDigest: 'c'.repeat(64),
    manifest: { contractVersion: 'handoff.v1', objectName: '教务系统', confirmedLevel: '第三级', materialCount: 2, sheetCount: 4,
      export: { checkId: exportId, inputDigest: 'a'.repeat(64), resultDigest: 'b'.repeat(64), createdAt: '2026-12-18T11:30:00Z' } },
    createdAt: '2026-12-18T12:00:00Z', ...overrides }
}
function dom() {
  return createRenderer({
    createElement: tag => host(tag), createText: text => host('#text', text), createComment: () => host('#comment'),
    setText: (node, text) => { node.text = text }, setElementText: (node, text) => { node.children = []; node.text = text },
    patchProp: (node, key, old, value) => { node.props[key] = value }, parentNode: node => node.parent,
    nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
    insert: (node, parent, before) => { node.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node) },
    remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1),
  })
}
const lastExport = { checkId: exportId, revision: 5, objectIndex: 1, resultDigest: 'b'.repeat(64), complete: true, warnings: [] }

test('缺同版本导出不生成假清单，明确提示先预检导出并可转到导出面板；失败不展示旧清单', async t => {
  const Panel = await loadPanel(), renderer = dom(), root = host('main'), busy = [], exported = []
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), init }); return Response.json({ code: 'export_required', message: '当前修订和对象尚无同版本的成功导出归档' }, { status: 409 }) })
  let prepare = 0
  const app = renderer.createApp({ render: () => h(Panel, { owner: 'owner-a', taskId: 'task-1', currentRevision: 5, selectedObjectIndex: 1,
    draftFingerprint: 'fp1', prepare: async () => { prepare++; return target }, onBusy: value => busy.push(value), onExport: () => exported.push(true) }) })
  app.mount(root); await nextTick()
  assert.match(textOf(root), /仅由平台自动引用同任务、同修订、同对象、同资源版本.*不会自动先导出或用旧导出替代/)
  assert.match(textOf(root), /本页内存中没有最近导出归档回执/)
  buttons(root).find(item => /冻结当前送审清单/.test(textOf(item))).props.onClick(); await settle()
  assert.equal(prepare, 1); assert.equal(calls.length, 1); assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task-1/handoffs')
  assert.equal(calls[0].init.method, 'POST'); assert.deepEqual(JSON.parse(calls[0].init.body), { expectedRevision: 5, objectIndex: 1 })
  const pageText = textOf(root)
  assert.match(pageText, /未冻结 · 缺少同版本导出归档/)
  assert.match(pageText, /缺少同任务、同修订、同对象、同资源版本的成功导出归档.*未冻结送审清单，也未自行生成假清单.*先完成导出前预检并导出/)
  assert.match(pageText, /本次未取得可信清单，不展示旧清单冒充本次结果/)
  assert.doesNotMatch(pageText, /冻结清单绑定信息|Manifest 公开快照|仅为办理准备清单 · 未提交/)
  const goExport = buttons(root).find(item => /前往预检并导出草稿/.test(textOf(item))); assert.ok(goExport)
  goExport.props.onClick(); assert.deepEqual(exported, [true])
  assert.equal(busy.includes(true), true); assert.equal(busy.at(-1), false)
  assert.equal(calls.every(call => call.init.method === 'POST' && call.url.endsWith('/handoffs')), true, '未调用导出、提交、案件或写任务接口')
  assert.equal(buttons(root).some(item => /前往预检并导出草稿/.test(textOf(item))), true)
  app.unmount()
})

test('成功冻结展示完整公开清单和办理准备声明；编辑、修订前进、对象不同保留原清单并明确旧稿/旧版标识', async t => {
  const Panel = await loadPanel(), renderer = dom(), root = host('main'), busy = []
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), init }); return Response.json(rawHandoff(), { status: 201 }) })
  const config = reactive({ currentRevision: 5, selectedObjectIndex: 1, draftFingerprint: 'fp1' })
  const app = renderer.createApp({ render: () => h(Panel, { owner: 'owner-a', taskId: 'task-1', currentRevision: config.currentRevision,
    selectedObjectIndex: config.selectedObjectIndex, draftFingerprint: config.draftFingerprint, prepare: async () => target, lastExport,
    onBusy: value => busy.push(value), onExport: () => {} }) })
  app.mount(root); await nextTick()
  assert.match(textOf(root), /本页最近导出回执：归档编号 bbbbbbbb-2222-4222-8222-222222222222 · 第 5 版 · 对象序号 1 · 响应头齐全/)
  buttons(root).find(item => /冻结当前送审清单/.test(textOf(item))).props.onClick(); await settle()
  assert.equal(calls.length, 1); assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task-1/handoffs'); assert.equal(calls[0].init.method, 'POST')
  let pageText = textOf(root)
  assert.match(pageText, /送审清单已冻结 · 办理准备清单/)
  assert.match(pageText, /仅为办理准备清单 · 未提交 · 未受理 · 未改变办理状态/)
  assert.match(pageText, /不是提交回执、受理凭证、签章或监管批准.*实际提交请到原办理页人工核对并完成/)
  assert.match(pageText, new RegExp(handoffId)); assert.match(pageText, /handoff_manifest/); assert.match(pageText, /handoff\.v1/)
  assert.match(pageText, /任务 task-1 · 平台第 5 版 · 对象序号 1/)
  assert.match(pageText, /教务系统/); assert.match(pageText, /第三级.*不代表监管确认/); assert.match(pageText, /rv-1/)
  assert.match(pageText, /生成时间.*2026-12-18T12:00:00Z/)
  assert.match(pageText, new RegExp('导出归档号.*' + exportId)); assert.match(pageText, new RegExp('a'.repeat(64) + '.*与被引用 export 的输入摘要一致'))
  assert.match(pageText, new RegExp('c'.repeat(64) + '.*冻结 manifest 规范 JSON 的 SHA-256'))
  assert.match(pageText, /主材料数量.*2.*两份主 DOCX.*不含兼容 DOC/)
  assert.match(pageText, /表六条目数.*4.*冻结时已保存的表六条目数/)
  assert.match(pageText, new RegExp('导出归档引用|被引用导出归档.*' + exportId + '.*2026-12-18T11:30:00Z'))
  assert.match(pageText, /导出输入摘要.*a{64}/); assert.match(pageText, /导出结果摘要.*b{64}.*不等同于上方清单结果摘要/)
  assert.match(pageText, /不包含字段正文、问题\/结论、具体字段或表六定位信息/)
  assert.match(pageText, /不能精确跳转到某一字段.*原导出材料及备案办理页人工核对/)
  assert.match(pageText, /不会自动送审、提交、创建或关联任何正式案件/)
  // 旧稿/旧版/对象不同均保留原冻结信息，但标识清楚不冒充当前。
  config.draftFingerprint = 'fp2'; await nextTick(); pageText = textOf(root)
  assert.match(pageText, /旧稿清单：.*冻结后当前草稿又有编辑.*不代表修改后的内容/); assert.match(pageText, new RegExp(handoffId))
  config.currentRevision = 6; await nextTick(); pageText = textOf(root)
  assert.match(pageText, /旧版本清单：.*仅冻结平台第 5 版；当前已保存为第 6 版.*不冒充当前版本/)
  assert.match(pageText, /主材料数量.*2/); assert.match(pageText, /教务系统/)
  config.selectedObjectIndex = 0; await nextTick();
  assert.match(textOf(root), /对象不同：.*对象序号 1.*当前工作台正在编辑对象序号 0/)
  assert.equal(calls.length, 1, '仅点启动发一次POST；编辑/版本/对象变化不自动重冻结或调用其他接口')
  assert.equal(calls[0].url.includes('/exports') || calls[0].url.includes('/deep-checks') || calls[0].url.includes('/submit'), false)
  app.unmount(); assert.equal(busy.at(-1), false)
})

test('同一任务打开时按本机保存的最近清单编号GET重读旧存档，不重新冻结或冒充当前新清单', async t => {
  const previous = globalThis.localStorage
  globalThis.localStorage = { getItem: key => key.includes('.handoff-last.') ? handoffId : null, setItem() {}, removeItem() {} }
  t.after(() => { if (previous === undefined) delete globalThis.localStorage; else globalThis.localStorage = previous })
  const Panel = await loadPanel(), renderer = dom(), root = host('main')
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), init }); return Response.json(rawHandoff({ revision: 4, objectIndex: 0, resourceVersion: 'rv-old' }), { status: 200 }) })
  const app = renderer.createApp({ render: () => h(Panel, { owner: 'owner-a', taskId: 'task-1', currentRevision: 5, selectedObjectIndex: 1,
    draftFingerprint: 'fp1', prepare: async () => target, onBusy: () => {}, onExport: () => {} }) })
  app.mount(root); await settle()
  assert.equal(calls.length, 1); assert.equal(calls[0].init.method, 'GET'); assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task-1/handoffs/' + handoffId)
  assert.equal(calls[0].url.includes('?'), false)
  const pageText = textOf(root)
  assert.match(pageText, /历史存档清单：.*平台 GET 重读.*平台第 4 版.*不是当前送达或提交回执/)
  assert.match(pageText, /旧版本清单：.*仅冻结平台第 4 版；当前已保存为第 5 版/)
  assert.match(pageText, /对象不同：.*对象序号 0.*当前工作台正在编辑对象序号 1/)
  assert.match(pageText, /仅冻结平台第 4 版.*办理准备清单|送审清单已冻结 · 办理准备清单/)
  assert.equal(calls.some(call => call.init.method === 'POST'), false, 'GET重读不重新冻结')
  app.unmount()
})

test('工作台成功冻结后的 CTA 携带现有运营者本人单位、当前任务和清单 UUID，仅生成站内正式入口不自动提交', async t => {
  const Panel = await loadPanel(), renderer = dom(), root = host('main'); const taskId = '41414141-aaaa-4111-8111-000000000001', id = '41414141-bbbb-4111-8111-000000000002', checkId = '41414141-cccc-4111-8111-000000000003', actor = { id: '41414141-eeee-4111-8111-000000000005', name: '合成运营者', roleCode: 'ROLE_OPERATOR', mustChangePassword: false, portal: 'operator', dataScope: 'UNIT', subjectId: '41414141-ffff-4111-8111-000000000006', subjectName: '合成单位', home: '/operator', menu: [], permissions: [], pages: ['/operator/filings'] }, owner = draftKey(actor.id, actor.subjectId), localTarget = { ...target, taskId, revision: 5, objectIndex: 1, resourceVersion: 'rv-1' }, localHandoff = rawHandoff({ handoffId: id, taskId, exportCheckId: checkId, manifest: { ...rawHandoff().manifest, export: { ...rawHandoff().manifest.export, checkId } } })
  const previous = globalThis.localStorage; globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} }; t.after(() => { if (previous === undefined) delete globalThis.localStorage; else globalThis.localStorage = previous })
  const calls = []; t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method }); assert.equal(String(url), '/api/operator/filing-assistant/tasks/' + taskId + '/handoffs'); assert.equal(init.method, 'POST'); return Response.json(localHandoff, { status: 201 }) })
  const app = renderer.createApp({ render: () => h(Panel, { actor, owner, taskId, currentRevision: 5, selectedObjectIndex: 1, draftFingerprint: 'fp1', prepare: async () => localTarget, lastExport: { ...lastExport, checkId, resultDigest: localHandoff.manifest.export.resultDigest }, onBusy: () => {}, onExport: () => {} }) }); app.mount(root); await nextTick(); assert.equal(calls.length, 0)
  buttons(root).find(item => /冻结当前送审清单/.test(textOf(item))).props.onClick(); await settle(); assert.equal(calls.length, 1)
  const link = nodes(root).find(item => item.tag === 'a' && textOf(item).trim() === '前往正式办理'); assert.ok(link, '成功冻结且当前未修改的清单显示正式办理 CTA'); const href = new URL(link.props.href, 'http://fixture'); assert.equal(href.pathname, '/operator/filings/new'); assert.deepEqual([...href.searchParams], [['organization', '合成单位'], ['taskId', taskId], ['handoffId', id]]); assert.equal(href.origin, 'http://fixture', '仅同源站内相对路径'); assert.equal(calls.length, 1, '生成 CTA 不自动调用正式提交或其他接口'); app.unmount()
})
