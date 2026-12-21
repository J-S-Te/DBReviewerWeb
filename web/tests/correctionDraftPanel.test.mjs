import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createRenderer, h, nextTick } from 'vue'
import { validateCorrectionState } from '../src/operator/assistant/correctionState.ts'
import { newBatch } from '../src/operator/assistant/batch.ts'
import { draftKey } from '../src/operator/assistant/fields.ts'

/**
 * 用途 在内存中编译实际助手和答复交接模块，隔离浏览器与业务服务。
 * 参数 无。
 * 返回值 与面板同一实例的状态函数和组件。
 */
async function loadPortal() {
  const entry = fileURLToPath(new URL('virtual-correction-panel.ts', import.meta.url))
  const source = [
    "export { default as Portal } from '/src/operator/assistant/PortalCorrection.vue'",
    "export { session } from '/src/lib/session.ts'",
    "export { takeOperatorReplies } from '/src/lib/filingCorrections.ts'",
    "export { portalState, correctionPlan, correctionRows, correctionStateSnapshot } from '/src/operator/assistant/portalTasks.ts'",
  ].join('\n')
  const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), { name: 'correction-panel', resolveId(id) { return id === entry ? entry : null },
      load(id) { return id === entry ? source : null } }],
    build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue', 'vue-router'],
      output: { paths: { vue: import.meta.resolve('vue'), 'vue-router': import.meta.resolve('vue-router') } } } },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))
}
function hostNode(tag, text = '') { return { tag, text, props: {}, children: [], parent: null } }
function nodes(node) { return [node, ...node.children.flatMap(nodes)] }
function textOf(node) { return nodes(node).map(item => item.text).join('') }
async function settle() { for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() } }
function factory() {
  return createRenderer({
    createElement: tag => hostNode(tag), createText: text => hostNode('#text', text), createComment: () => hostNode('#comment'),
    setText: (node, text) => { node.text = text }, setElementText: (node, text) => { node.children = []; node.text = text },
    patchProp: (node, key, old, value) => { node.props[key] = value }, parentNode: node => node.parent,
    nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
    insert: (node, parent, before) => { node.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node) },
    remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1),
  })
}
async function mountPortal(portal, props) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: portal.Portal }] })
  await router.push('/')
  const renderer = factory(), root = hostNode('main')
  const app = renderer.createApp(portal.Portal, props)
  app.use(router); app.mount(root)
  return { root, app, router }
}

const unit = '甲单位', owner = draftKey('A', '甲'), taskId = 'task-correction-ui'
const filingId = '17171717-0000-0000-0000-000000000001'
const occurredAt = '2026-12-18T08:00:00Z', opinion = '请核对服务对象并补充业务描述。'
const guides = [
  { fieldId: 'form_t2_05_users', section: '表二 05 服务对象', howToFill: '填写实际服务对象', validatorRule: { type: 'text' } },
  { fieldId: 'form_t2_04_business_description', section: '表二 04 业务描述', howToFill: '说明业务用途', validatorRule: { type: 'text' } },
  { fieldId: 'form_t1_01_unit_name', section: '表一 01 单位名称', howToFill: '填写单位全称', validatorRule: { type: 'text' } },
]
const filing = { id: filingId, number: '备20260001', organizationName: unit, systemName: '示例系统', status: 'returned', level: '2' }
test('平台补正草稿跨设备恢复后显示公开原文、完成/已应用记录；人工勾选或编辑经 correction 事件发出，不直接写正式值', async t => {
  const portal = await loadPortal()
  portal.session.value = { roleCode: 'ROLE_OPERATOR', portal: 'operator', dataScope: 'UNIT', id: 'A', subjectId: '甲', subjectName: unit, pages: ['/operator/filings'] }
  const origin = newBatch(); origin.objects[0].values.form_t2_05_users = '旧对象'
  const memory = portal.portalState(owner, origin)
  memory.text = opinion; memory.selected = filing; memory.opinionSource = filing; memory.opinionEventAt = occurredAt
  memory.plan = portal.correctionPlan(opinion, guides, origin.objects[0].values, filing); memory.planOpinionAt = occurredAt; memory.sheet = origin.objects[0].sheets[0]
  memory.plan.tasks[0].confirmed = portal.correctionRows(memory.plan, origin.objects[0].values, guides)[0].snapshot
  memory.applied = [{ fieldId: 'form_t2_05_users', before: '旧对象', after: '历史新对象' }]; memory.links.add(filingId)
  const saved = portal.correctionStateSnapshot(memory, { taskId, objectIndex: 0, sheetIndex: 0, guides, unit })
  const calls = []
  t.mock.method(globalThis, 'fetch', async url => {
    const text = String(url); calls.push(text)
    if (text.includes('/review-history')) return Response.json({ items: [{ action: 'return_for_correction', fromStatus: 'pending_final', toStatus: 'returned', operator: '审核员', comment: opinion, occurredAt }] })
    return Response.json(filing)
  })
  const batch = newBatch(); batch.objects[0].values.form_t2_05_users = '旧对象'
  const emitted = [], applied = []
  const mounted = await mountPortal(portal, { owner, guides, values: batch.objects[0].values, batch, taskId, correctionRaw: JSON.stringify(saved),
    onCorrection: state => emitted.push(state), onApply: delta => applied.push(delta) })
  assert.match(textOf(mounted.root), /正在向当前账号单位重新核实/, '只读等待核实，不直接恢复可编辑进度')
  await settle()
  assert.equal(calls.length, 2, '分别重新读取正式备案与公开退回事件')
  assert.match(textOf(mounted.root), /1 \/ 2 项已人工核对/)
  assert.match(textOf(mounted.root), /已由本补正草稿带入 1 项历史摘要差异，其中 0 项仍与当前草稿一致/)
  const textarea = nodes(mounted.root).find(node => node.tag === 'textarea' && node.props['aria-label'] === '退回意见原文')
  assert.equal(textarea.props.value, opinion)
  assert.deepEqual(emitted, [], '仅打开恢复不自动保存或清除草稿')
  const unmatched = nodes(mounted.root).filter(node => node.tag === 'input' && node.props.type === 'checkbox' && !node.props.checked)
  assert.equal(unmatched.length, 1)
  unmatched[0].props.onChange({ target: { checked: true } })
  await nextTick()
  assert.match(textOf(mounted.root), /2 \/ 2 项已人工核对/, '人工核对完成反映在界面')
  assert.equal(emitted.length, 1, '人工核对完成触发草稿更新')
  const checkedState = validateCorrectionState(emitted.at(-1), { taskId, objectIndex: 0, sheetIndex: 0, guides, unit }).state
  assert.ok(checkedState.plan.tasks[1].confirmed, '完成快照随草稿保存')
  assert.equal(batch.objects[0].values.form_t2_05_users, '旧对象', '不直接写正式字段')
  assert.deepEqual(applied, [])
  textarea.props.onInput({ target: { value: '更新后的补正文本' } })
  await nextTick()
  assert.equal(emitted.length, 2)
  const edited = validateCorrectionState(emitted.at(-1), { taskId, objectIndex: 0, sheetIndex: 0, guides, unit }).state
  assert.equal(edited.text, '更新后的补正文本')
  assert.equal(edited.plan.original, opinion, '仅改原文，未拆解替换前旧计划仍保留')
  assert.equal(batch.objects[0].values.form_t2_05_users, '旧对象')
  assert.deepEqual(applied, [])
  mounted.app.unmount()
})

test('正式案件已批准时只读降级：显示最新公开状态与原因、不套用可编辑进度、不自动清除草稿或写正式值', async t => {
  const portal = await loadPortal()
  portal.session.value = { roleCode: 'ROLE_OPERATOR', portal: 'operator', dataScope: 'UNIT', id: 'A', subjectId: '甲', subjectName: unit, pages: ['/operator/filings'] }
  const origin = newBatch(); origin.objects[0].values.form_t2_05_users = '旧对象'
  const memory = portal.portalState(owner, origin)
  memory.text = opinion; memory.selected = filing; memory.opinionSource = filing; memory.opinionEventAt = occurredAt
  memory.plan = portal.correctionPlan(opinion, guides, origin.objects[0].values, filing); memory.planOpinionAt = occurredAt; memory.sheet = origin.objects[0].sheets[0]
  const saved = portal.correctionStateSnapshot(memory, { taskId, objectIndex: 0, sheetIndex: 0, guides, unit })
  const calls = []
  t.mock.method(globalThis, 'fetch', async url => { calls.push(String(url)); return Response.json({ ...filing, status: 'approved' }) })
  const batch = newBatch(); batch.objects[0].values.form_t2_05_users = '旧对象'
  const emitted = [], applied = []
  const mounted = await mountPortal(portal, { owner, guides, values: batch.objects[0].values, batch, taskId, correctionRaw: JSON.stringify(saved),
    onCorrection: state => emitted.push(state), onApply: delta => applied.push(delta) })
  await settle()
  const text = textOf(mounted.root)
  assert.match(text, /关联备案当前状态为“已通过”，不再是可继续补正的退回案件/)
  assert.match(text, /当前仅只读降级：不会套用旧补正进度，不会自动修改、写入或清除平台正式决定/)
  assert.match(text, /示例系统.*备20260001.*已通过/, '显示从平台重新核实的最新状态而非旧草稿的退回标记')
  assert.match(text, /重试核实/); assert.match(text, /清除本任务补正草稿并重新开始/)
  assert.equal(nodes(mounted.root).some(node => node.tag === 'textarea' && node.props['aria-label'] === '退回意见原文'), false)
  assert.equal(calls.length, 1, '已批准后不再读取旧退回意见或把其当可编辑')
  assert.deepEqual(emitted, [], '不自动清除草稿元数据')
  assert.deepEqual(applied, [])
  assert.equal(batch.objects[0].values.form_t2_05_users, '旧对象')
  mounted.app.unmount()
})

test('平台损坏草稿立即只读提示与重新开始入口，不崩溃、不套用、不清除正式决定', async t => {
  const portal = await loadPortal()
  portal.session.value = { roleCode: 'ROLE_OPERATOR', portal: 'operator', dataScope: 'UNIT', id: 'A', subjectId: '甲', subjectName: unit, pages: ['/operator/filings'] }
  const fetch = t.mock.method(globalThis, 'fetch', async () => { throw new Error('坏草稿不应触发读取或写入') })
  const batch = newBatch(), emitted = []
  const mounted = await mountPortal(portal, { owner, guides, values: batch.objects[0].values, batch, taskId, correctionRaw: '{broken',
    onCorrection: state => emitted.push(state) })
  await settle()
  const text = textOf(mounted.root)
  assert.match(text, /补正草稿已损坏，无法解析，已忽略/)
  assert.match(text, /当前仅只读降级/)
  assert.match(text, /清除本任务补正草稿并重新开始/)
  assert.equal(nodes(mounted.root).some(node => node.tag === 'textarea' && node.props['aria-label'] === '退回意见原文'), false)
  assert.equal(fetch.mock.callCount(), 0)
  assert.deepEqual(emitted, [])
  const restart = nodes(mounted.root).find(node => node.tag === 'button' && /清除本任务补正草稿并重新开始/.test(textOf(node)))
  assert.ok(restart)
  restart.props.onClick()
  await nextTick()
  assert.deepEqual(emitted, [null], '仅经用户明确操作清除本任务的补正草稿元数据')
  assert.ok(nodes(mounted.root).some(node => node.tag === 'textarea' && node.props['aria-label'] === '退回意见原文'))
  assert.equal(fetch.mock.callCount(), 0, '清理前端草稿不调用任何正式案件写接口或读取接口')
  assert.equal(batch.objects[0].values.form_t2_05_users, undefined)
  mounted.app.unmount()
})

test('从问题清单进入指定事项，确认后仅把本轮不含填写值的建议交给同页原办件', async t => {
  const portal = await loadPortal()
  portal.session.value = { roleCode: 'ROLE_OPERATOR', portal: 'operator', dataScope: 'UNIT',
    id: 'A', subjectId: '甲', subjectName: unit, pages: ['/operator/filings'] }
  const batch = newBatch()
  const values = batch.objects[0].values
  values.form_t2_05_users = '合成旧主体'
  const source = { ...filing, version: 7 }
  const latest = { action: 'return_for_correction', toStatus: 'returned', version: 5,
    occurredAt, comment: '逐项修订', correctionItems: [
      { target: '表二 04 业务描述', requirement: '补充。' },
      { target: '表二 05 服务对象', requirement: '核对；补充。' },
    ] }
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    assert.equal(options.method, 'GET')
    return Response.json(url.includes('/review-history') ? { items: [latest] } : source)
  })
  const emitted = []
  const focusItem = { filingId, returnVersion: 5, itemIndex: 1 }
  const mounted = await mountPortal(portal, { owner, guides, values, batch, taskId, focusItem,
    onCorrection: state => emitted.push(state) })
  await settle()
  const articles = nodes(mounted.root).filter(node => node.tag === 'article')
  assert.equal(articles.length, 2)
  assert.equal(articles[1].props['aria-current'], 'true')
  assert.equal(emitted.at(-1).plan.tasks[1].itemIndex, 1)
  assert.equal(portal.takeOperatorReplies(), undefined)
  mounted.app.unmount()
  values.form_t2_05_users = '合成新主体'
  const second = await mountPortal(portal, {
    owner, guides, values, batch: structuredClone(batch), taskId, correctionRaw: JSON.stringify(emitted.at(-1)),
    onCorrection: state => emitted.push(state),
  })
  t.after(() => second.app.unmount())
  await settle()
  const changed = nodes(second.root).filter(node => node.tag === 'article')[1]
  assert.match(textOf(changed), /合成旧主体.*合成新主体/s)
  assert.doesNotMatch(textOf(changed), /答复草稿/)
  nodes(changed).find(node => node.tag === 'input').props.onChange()
  await nextTick()
  assert.match(textOf(changed), /答复草稿/)
  assert.equal(portal.takeOperatorReplies(), undefined)
  const button = nodes(second.root).find(node => node.tag === 'button' && textOf(node).includes('携带答复草稿'))
  assert.ok(button)
  second.router.addRoute({ path: '/operator/filings/:id', component: {} })
  button.props.onClick()
  await settle()
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(second.router.currentRoute.value.path, '/operator/filings/' + filingId)
  assert.deepEqual(second.router.currentRoute.value.query, { organization: unit })
  const staged = portal.takeOperatorReplies()
  assert.equal(staged.round.returnVersion, 5)
  assert.deepEqual(staged.proposals.map(item => item.itemIndex), [1])
  assert.doesNotMatch(JSON.stringify(staged.proposals), /合成旧主体|合成新主体|核对；补充/)
  assert.equal(portal.takeOperatorReplies(), undefined)
})

test('已选原办件但尚未建单时等待核实后定位，不覆盖不匹配的原草稿', async t => {
  const portal = await loadPortal()
  portal.session.value = { roleCode: 'ROLE_OPERATOR', portal: 'operator', dataScope: 'UNIT',
    id: 'A', subjectId: '甲', subjectName: unit, pages: ['/operator/filings'] }
  const source = { ...filing, version: 7 }
  const latest = { action: 'return_for_correction', toStatus: 'returned', version: 5,
    occurredAt, comment: '逐项修订', correctionItems: [
      { target: '表二 04 业务描述', requirement: '补充。' },
    ] }
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    assert.equal(options.method, 'GET')
    return Response.json(url.includes('/review-history') ? { items: [latest] } : source)
  })
  const focusItem = { filingId, returnVersion: 5, itemIndex: 0 }
  for (const text of ['旧的人工填报意见', '']) {
    const batch = newBatch()
    const memory = portal.portalState(owner, batch)
    memory.selected = source
    memory.text = text
    const snapshot = portal.correctionStateSnapshot(memory, { taskId, objectIndex: 0, sheetIndex: 0, guides, unit })
    const emitted = []
    const mounted = await mountPortal(portal, { owner, guides, values: {}, batch, taskId, focusItem,
      correctionRaw: JSON.stringify(snapshot), onCorrection: state => emitted.push(state) })
    t.after(() => mounted.app.unmount())
    await new Promise(resolve => setImmediate(resolve))
    if (text) {
      assert.match(textOf(mounted.root), /已保留原草稿/)
      assert.equal(emitted.length, 0)
    } else {
      const card = nodes(mounted.root).find(node => node.tag === 'article')
      assert.equal(card?.props['aria-current'], 'true')
    }
  }
})
