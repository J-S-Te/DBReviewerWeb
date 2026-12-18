import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, h, nextTick, reactive } from 'vue'

// 最小 DOM 构造器仅用于 Vue v-model 文本指令在无浏览器测试宿主中更新 el.value；不访问真实文档。
globalThis.Document ??= class Document {}
globalThis.ShadowRoot ??= class ShadowRoot {}
let panelPromise
async function loadPanel() { if (!panelPromise) panelPromise = (async () => {
  const entry = fileURLToPath(new URL('virtual-import-filter-panel.ts', import.meta.url))
  const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent', plugins: [vue(), { name: 'import-filter-panel', resolveId(id) { return id === entry ? entry : null }, load(id) { return id === entry ? "export { default as Panel } from '/src/operator/assistant/PlatformImportPanel.vue'" : null } }],
    build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } } })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry); return (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).Panel
})(); return await panelPromise }
function node(tag, text = '') { return { tag, text, value: '', options: [], props: {}, children: [], parent: null, addEventListener() {}, removeEventListener() {}, getRootNode() { let item = this; while (item.parent) item = item.parent; return item } } }
function all(item) { return [item, ...item.children.flatMap(all)] }
function textOf(item) { return all(item).map(part => part.text).join('') }
function makeRenderer() { return createRenderer({ createElement: tag => node(tag), createText: value => node('#text', value), createComment: () => node('#comment'), setText: (item, value) => { item.text = value }, setElementText: (item, value) => { item.children = []; item.text = value }, patchProp: (item, key, old, value) => { item.props[key] = value }, parentNode: item => item.parent, nextSibling: item => item.parent?.children[item.parent.children.indexOf(item) + 1], insert: (item, parent, before) => { item.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, item) }, remove: item => item.parent?.children.splice(item.parent.children.indexOf(item), 1) }) }
async function settle(count = 14) { for (let i = 0; i < count; i++) { await Promise.resolve(); await nextTick() } }

const guides = [{ fieldId: 'form_cover_unit_name', section: '封面 单位名称', docType: 'filing_form' }]
const batch = { shared: { values: {}, pending: {} }, objects: [{ values: {}, pending: {}, sheets: [{ values: {}, pending: {} }], current: 0 }], selected: 0 }
const dates = ['2026-12-18T10:05:00Z', '2026-12-18T10:04:00Z', '2026-12-18T10:03:00Z', '2026-12-18T10:02:00Z', '2026-12-18T10:01:00Z']
function summary(importId, fileName, createdAt, overrides = {}) { return { importId, taskId: 'task-1', revision: 7, objectIndex: 0, materialKind: 'filing_form', fileName, fileDigest: 'e'.repeat(64), extractionStatus: 'extracted', reviewerRevision: '', resourceVersion: 'rv-1', guideVersion: 'g1', mappingVersion: 'm1', counts: { total: 2, ready: 1, needsReview: 1, unsupported: 0 }, createdAt, adoptionStatus: 'never_applied', ...overrides } }
const dataset = [
  summary('import-a', '当前候选A.docx', dates[0]),
  summary('import-b', '定级B.docx', dates[1], { materialKind: 'classification_report', extractionStatus: 'partial', objectIndex: 1 }),
  summary('import-c', '已采纳C.docx', dates[2], { extractionStatus: 'failed', adoptionStatus: 'applied', appliedRevision: 8, appliedAt: '2026-12-18T10:06:00Z' }),
  summary('import-d', '已撤销D.docx', dates[3], { adoptionStatus: 'undone', appliedRevision: 8, appliedAt: '2026-12-18T10:06:00Z', undoneRevision: 9, undoneAt: '2026-12-18T10:07:00Z' }),
  summary('import-e', '另一份定级E.docx', dates[4], { materialKind: 'classification_report', extractionStatus: 'unsupported', objectIndex: 1 }),
]
function detailRecord(item) { return { importId: item.importId, taskId: 'task-1', revision: 7, objectIndex: 0, materialKind: 'filing_form', fileName: item.fileName, fileDigest: 'e'.repeat(64), extractionStatus: 'extracted', reviewerRevision: '', resourceVersion: 'rv-1', guideVersion: 'g1', mappingVersion: 'm1', createdAt: '2026-12-18T10:00:00Z', adoptionStatus: 'never_applied',
  proposal: { counts: { total: 2, ready: 1, needsReview: 1, unsupported: 0 }, proposals: [{ itemId: 'u1', source: { semantic: 'unit_name', label: '单位名称' }, rawValue: '新单位', normalizedCandidate: '新单位', candidateValue: '新单位', status: 'ready', targetScope: 'unit', mappedFields: [{ fieldId: 'form_cover_unit_name', section: '封面 单位名称', value: '新单位' }], affectedFieldIds: ['form_cover_unit_name'], evidence: [{ precision: 'cell', table: 1, row: 1, column: 1, quote: '新单位' }], reasons: [] }] } } }
function serverFilter(search) {
  return dataset.filter(item => (!search.has('materialKind') || item.materialKind === search.get('materialKind')) && (!search.has('extractionStatus') || item.extractionStatus === search.get('extractionStatus')) && (!search.has('adoptionStatus') || item.adoptionStatus === search.get('adoptionStatus')) && (!search.has('objectIndex') || String(item.objectIndex) === search.get('objectIndex')))
}
function control(root, id) { const found = all(root).find(item => (item.tag === 'select' || item.tag === 'input') && item.props.id === id); assert.ok(found, 'missing control ' + id); return found }
function buttons(root, pattern) { return all(root).filter(item => item.tag === 'button' && pattern.test(textOf(item).trim())) }

test('服务端筛选控件发送精确参数：修改即清旧列表/游标并重取首屏、加载更多携带同筛选+cursor、组合与重置；不丢当前候选未保存勾选', async t => {
  const Panel = await loadPanel(), renderer = makeRenderer(), root = node('main'), config = reactive({ taskId: 'task-1' })
  const calls = []; const gates = []
  t.mock.method(globalThis, 'fetch', async url => {
    const target = String(url); calls.push(target); const parsed = new URL(target, 'http://fixture.local')
    if (parsed.pathname.endsWith('/imports')) {
      const items = parsed.pathname.includes('/task-2/') ? [] : serverFilter(parsed.searchParams)
      if (parsed.searchParams.get('materialKind') === 'classification_report' && !parsed.searchParams.has('cursor') && !parsed.searchParams.has('extractionStatus') && gates.length === 0) { gates.push(true); return await new Promise(resolve => { gates.release = () => resolve(Response.json({ items: [items[0]], nextCursor: 'filtered_cursor_1' })) }) }
      if (parsed.searchParams.get('cursor') === 'filtered_cursor_1') return Response.json({ items: [dataset.find(item => item.importId === 'import-e')] })
      return Response.json({ items })
    }
    const id = parsed.pathname.split('/').pop(); const item = dataset.find(entry => entry.importId === id); if (item) return Response.json(detailRecord(item)); throw new Error('unexpected fetch ' + target)
  })
  renderer.render(h({ render: () => h(Panel, { guides, batch, owner: 'owner', taskId: config.taskId, currentRevision: 7, selectedObjectIndex: 0, prepare: async () => { throw new Error('只读列表/筛选不应触发保存闸门') }, commitTaskDetail: () => { throw new Error('筛选不应提交任务') } }) }), root); await settle()
  assert.equal(calls[0], '/api/operator/filing-assistant/tasks/task-1/imports'); let text = textOf(root); assert.match(text, /当前服务器结果共加载 5 条；/); assert.match(text, /筛选由平台服务端权威执行，四项可任意组合（AND）/)
  const material = () => control(root, 'import-filter-material'), extraction = () => control(root, 'import-filter-extraction'), adoption = () => control(root, 'import-filter-adoption'), objectIndex = () => control(root, 'import-filter-object')
  const setSelect = async (getter, value) => { getter().props['onUpdate:modelValue'](value); getter().props.onChange(); await nextTick() }
  // 先加载候选并勾选一个 ready 提议作为未保存状态，后续筛选不得丢失该候选/勾选。
  await all(root).find(item => item.tag === 'button' && item.props['aria-label'] === '加载历史取件 当前候选A.docx 的候选详情').props.onClick(); await settle()
  const pick = () => all(root).find(item => item.tag === 'input' && item.props['aria-label'] === '选择采纳 单位名称'); assert.equal(pick().props.checked, false); pick().props.onChange({ target: { checked: true } }); await nextTick(); assert.equal(pick().props.checked, true)
  // 修改材料类别：先清空旧列表/cursor，在途期间禁用控件；当前候选与勾选仍在。
  await setSelect(material, 'classification_report'); await settle(3); text = textOf(root)
  assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports?materialKind=classification_report'); assert.match(text, /正在按当前服务端筛选读取当前任务的历史取件…已清空旧列表与旧 cursor/)
  for (const oldItem of ['已采纳C.docx', '已撤销D.docx', '定级B.docx']) assert.equal(text.includes(oldItem), false, '筛选首屏 loading 已清旧列表 ' + oldItem); assert.equal(material().props.disabled, true); assert.equal(buttons(root, /^重置筛选$/)[0].props.disabled, true)
  assert.ok(text.includes('当前候选A.docx'), '候选仍在'); assert.ok(all(root).some(item => item.tag === 'input' && item.props['aria-label'] === '选择采纳 单位名称' && item.props.checked === true), '未保存勾选不丢'); assert.match(text, /已启用服务端筛选：定级报告/)
  gates.release(); await settle(); text = textOf(root); assert.equal(calls.length, 3, '初始列表 + 详情GET + 筛选首屏GET'); assert.match(text, /当前服务器结果共加载 1 条（匹配当前服务端筛选）/) ; assert.ok(text.includes('定级B.docx')); for (const other of ['当前候选A.docx','已采纳C.docx','已撤销D.docx','另一份定级E.docx']) assert.equal(all(root).filter(item => item.tag === 'li' && item.children.some(child => textOf(child).includes(other))).length, 0, '未把其它材料带入服务端筛选列表: ' + other)
  assert.equal(pick().props.checked, true, '筛选响应回来后勾选仍保留'); assert.equal(material().props.disabled, false)
  // 加载更多：带上一页 cursor 与完全相同筛选。
  const more = buttons(root, /^加载更多历史取件（沿用当前筛选与 cursor）$/)[0]; assert.ok(more); more.props.onClick(); await settle(); text = textOf(root)
  assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports?cursor=filtered_cursor_1&materialKind=classification_report'); assert.match(text, /当前服务器结果共加载 2 条（匹配当前服务端筛选）/) ; assert.ok(text.includes('定级B.docx')); assert.ok(text.includes('另一份定级E.docx')); assert.equal(pick().props.checked, true)
  // 追加其余三个筛选（AND）：每个控件变更发完整当前集合；对象序号0明确发送。
  await setSelect(extraction, 'partial'); await settle(); assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports?materialKind=classification_report&extractionStatus=partial')
  await setSelect(adoption, 'never_applied'); await settle(); assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports?materialKind=classification_report&extractionStatus=partial&adoptionStatus=never_applied'); assert.ok(textOf(root).includes('定级B.docx')); assert.equal(pick().props.checked, true)
  objectIndex().props['onUpdate:modelValue']('1'); objectIndex().props.onInput(); await settle(); assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports?materialKind=classification_report&extractionStatus=partial&adoptionStatus=never_applied&objectIndex=1'); text = textOf(root); assert.match(text, /已启用服务端筛选：定级报告 · 部分提取 · 未采纳（含过期） · 对象序号 1。/) ; assert.equal(pick().props.checked, true)
  // 重置：全部空值、不带筛选重新首屏GET，旧组合筛选清除；候选和勾选不丢。
  buttons(root, /^重置筛选$/)[0].props.onClick(); await settle(); text = textOf(root); assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports'); assert.match(text, /当前服务器结果共加载 5 条；/); assert.doesNotMatch(text, /已启用服务端筛选：/) ; assert.equal(material().props.value || material().value || '', '') ; assert.equal(pick().props.checked, true); assert.ok(text.includes('新单位'))
  assert.equal(calls.every(call => !call.includes('/apply') && !call.includes('/undo')), true, '筛选/分页只读，不采纳或写入')
})

test('筛选空态/非法数值不发请求/旧实例403与手动重试清楚且保留候选；切换任务清空筛选草稿并按新任务无筛选首屏GET', async t => {
  const Panel = await loadPanel(), renderer = makeRenderer(), root = node('main'), config = reactive({ taskId: 'task-1' }); let mode = 'ok'; const calls = []
  t.mock.method(globalThis, 'fetch', async url => {
    const target = String(url); calls.push(target); const parsed = new URL(target, 'http://fixture.local'); if (parsed.pathname.endsWith('/imports')) {
      if (parsed.pathname.includes('/task-2/')) return Response.json({ items: [summary('import-new', '新任务记录.docx', dates[0], { taskId: 'task-2' })] })
      if (parsed.searchParams.has('materialKind') && mode === 'legacy403') return Response.json({ code: 'permission_denied', message: 'forbidden' }, { status: 403 })
      return Response.json({ items: serverFilter(parsed.searchParams) })
    }
    const id = parsed.pathname.split('/').pop(); const item = dataset.find(entry => entry.importId === id); if (item) return Response.json(detailRecord(item)); throw new Error('unexpected fetch ' + target)
  })
  renderer.render(h({ render: () => h(Panel, { guides, batch, owner: 'owner', taskId: config.taskId, currentRevision: 7, selectedObjectIndex: 0, prepare: async () => { throw new Error('not needed') }, commitTaskDetail: () => { throw new Error('no write') } }) }), root); await settle()
  await all(root).find(item => item.tag === 'button' && item.props['aria-label'] === '加载历史取件 当前候选A.docx 的候选详情').props.onClick(); await settle(); const pick = () => all(root).find(item => item.tag === 'input' && item.props['aria-label'] === '选择采纳 单位名称'); pick().props.onChange({ target: { checked: true } }); await nextTick()
  const material = () => control(root, 'import-filter-material'), extraction = () => control(root, 'import-filter-extraction'), adoption = () => control(root, 'import-filter-adoption'), objectIndex = () => control(root, 'import-filter-object')
  const setSelect = async (getter, value) => { getter().props['onUpdate:modelValue'](value); getter().props.onChange(); await nextTick() }
  // 合法筛选但服务端零匹配：服务端空态，不补本地其它未筛选记录，不误报错误或自动重试。
  await setSelect(extraction, 'failed'); await setSelect(adoption, 'undone'); await settle(); let text = textOf(root); assert.ok(calls.at(-1).includes('extractionStatus=failed') && calls.at(-1).includes('adoptionStatus=undone')); assert.match(text, /当前服务端筛选条件下没有历史取件（平台返回空列表，无 nextCursor）。.*不代表没有其它历史.*不会自动用未筛选结果补足/) ; assert.equal(all(root).filter(item => item.tag === 'li' && textOf(item).includes('.docx')).length, 0); assert.equal(pick().props.checked, true); assert.equal(text.includes('已采纳C.docx'), false)
  // 非法对象序号：客户端规范化拒绝，不发请求，清空旧列表并保留当前候选勾选。
  const beforeInvalid = calls.length; objectIndex().props['onUpdate:modelValue']('01'); await nextTick(); objectIndex().props.onInput(); await settle(); text = textOf(root); assert.equal(calls.length, beforeInvalid); assert.match(text, /历史取件对象序号筛选必须为 0 到 1000000 的规范非负整数（不接受负数、小数、前导零或其他字符），未发送请求。.*已清空旧历史列表/) ; assert.equal(pick().props.checked, true); assert.ok(text.includes('当前候选A.docx'))
  // 修正并重置，回到全部列表。
  buttons(root, /^重置筛选$/)[0].props.onClick(); await settle(); assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports'); assert.ok(textOf(root).includes('当前服务器结果共加载 5 条；'))
  // 旧平台实例可能对未知筛选参数返回403 permission_denied：明确兼容提示，不本地过滤冒充，也不自动重试。
  mode = 'legacy403'; await setSelect(material, 'filing_form'); await settle(); const errorCalls = calls.length; text = textOf(root)
  assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports?materialKind=filing_form'); assert.match(text, /当前账号无权使用该历史筛选，或当前平台版本尚未支持所选筛选参数（旧实例可能以权限策略拒绝未知查询参数）。已清空旧列表，不用客户端过滤冒充服务端筛选；请重置筛选、确认权限或联系管理员升级平台后手动重试。/) ; assert.match(text, /重试加载历史取件/)
  await settle(); assert.equal(calls.length, errorCalls, '错误后不自动重试'); assert.equal(pick().props.checked, true, '筛选错误不丢当前候选未保存勾选'); assert.ok(textOf(root).includes('当前候选A.docx')); assert.equal(all(root).filter(item => item.tag === 'li' && textOf(item).includes('当前候选A.docx')).length, 0, '不把未筛选历史项当筛选结果展示'); assert.match(textOf(root), /已启用服务端筛选：备案表/)
  // 手动重试：仍携带相同筛选，不悄悄去掉筛选；成功后正常展示服务器结果并保留勾选。
  mode = 'ok'; buttons(root, /^重试加载历史取件$/)[0].props.onClick(); await settle(); assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports?materialKind=filing_form'); text = textOf(root); assert.match(text, /当前服务器结果共加载 3 条（匹配当前服务端筛选）/) ; assert.ok(text.includes('当前候选A.docx')); assert.ok(text.includes('已采纳C.docx')); assert.equal(pick().props.checked, true)
  // 在筛选仍启用时切换任务：草稿筛选重置为空、不沿用旧任务条件，按新任务无筛选GET首屏；旧候选/勾选清空。
  await setSelect(extraction, 'extracted'); await settle(); assert.ok(calls.at(-1).includes('materialKind=filing_form') && calls.at(-1).includes('extractionStatus=extracted')); config.taskId = 'task-2'; await nextTick(); await settle(); text = textOf(root)
  assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-2/imports'); assert.match(text, /当前服务器结果共加载 1 条；/) ; assert.ok(text.includes('新任务记录.docx')); assert.equal(text.includes('当前候选A.docx'), false); assert.equal(text.includes('当前候选A.docx'), false); assert.doesNotMatch(text, /已启用服务端筛选：/); assert.equal(buttons(root, /^重置筛选$/)[0].props.disabled, true)
  assert.equal(calls.every(call => !call.includes('/apply') && !call.includes('/undo')), true, '全部筛选、错误与切换仅只读 GET')
})
