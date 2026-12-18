import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, h, nextTick, reactive } from 'vue'

async function loadPanel() {
  const entry = fileURLToPath(new URL('virtual-deep-check-panel.ts', import.meta.url))
  const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), { name: 'deep-check-panel', resolveId(id) { return id === entry ? entry : null },
      load(id) { return id === entry ? "export { default as Panel } from '/src/operator/assistant/DeepCheckPanel.vue'" : null } }],
    build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue'],
      output: { paths: { vue: import.meta.resolve('vue') } } } },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).Panel
}
function host(tag, text = '') { return { tag, text, props: {}, children: [], parent: null } }
function nodes(item) { return [item, ...item.children.flatMap(nodes)] }
function textOf(item) { return nodes(item).map(node => node.text).join('') }
function buttons(root) { return nodes(root).filter(node => node.tag === 'button') }
async function settle() { for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() } }

const checkId = '99999999-1111-4111-8111-111111111111'
const target = { taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', extraSheets: 1 }
const guides = [
  { fieldId: 'form_t2_04_business_description', section: '表二 04 业务描述', howToFill: '说明实际用途', validatorRule: { type: 'text' } },
  { fieldId: 'form_t2_05_users', section: '表二 05 服务对象', howToFill: '填写服务对象', validatorRule: { type: 'text' } },
]
const evidence = { attachmentId: 'deep-filing-form', fileName: '1_网络安全等级保护备案表.docx', location: '表二第3行', quote: '仅在工作日提供给内部人员',
  kind: 'text', wordAnchor: { paragraph: 12, table: 1, row: 3, column: 2, rawRow: 4, rawCol: 3 } }
function rawCheck(overrides = {}) {
  return { checkId, kind: 'deep_check', taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1',
    inputDigest: 'a'.repeat(64), resultDigest: 'b'.repeat(64), status: 'partial',
    coverage: { status: 'partial', gaps: [{ kind: 'unreviewed_scope', reason: '未覆盖历史附件扫描页', fileName: '2_定级报告.docx', location: '附件第4页' }],
      limitations: ['未启用文字质量模型授权', '未启用图像模型授权'], reviewed: 12, unresolved: 2, materialNotice: '仅核对平台导出的本次双件草稿' },
    conclusions: [{ id: 'c1', domainLabel: '承载数据', title: '数据范围结论', conclusion: '数据描述范围需人工复核', reason: '正文与表六范围不一致',
      change: '建议补充数据范围', ruleIds: ['R-DATA-01'], sources: ['local'], evidence: [evidence] }],
    issues: [], createdAt: '2026-12-18T12:00:00Z', ...overrides }
}

test('深度自查面板运行中→部分完成：0问题仍明确不通过，显示 gaps/limitations/结论；编辑与版本前进保留旧负面结论并标旧稿/旧版', async t => {
  const Panel = await loadPanel()
  const renderer = createRenderer({
    createElement: tag => host(tag), createText: text => host('#text', text), createComment: () => host('#comment'),
    setText: (node, text) => { node.text = text }, setElementText: (node, text) => { node.children = []; node.text = text },
    patchProp: (node, key, old, value) => { node.props[key] = value }, parentNode: node => node.parent,
    nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
    insert: (node, parent, before) => { node.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node) },
    remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1),
  })
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), init });
    if (init.method === 'GET') return Response.json({ items: [] })
    return Response.json(rawCheck(), { status: 201 }) })
  const config = reactive({ currentRevision: 5, selectedObjectIndex: 1, draftFingerprint: 'draft-fp-1' })
  const busy = [], located = []
  let prepare = 0
  const root = host('main')
  const app = renderer.createApp({ render: () => h(Panel, { guides, owner: 'owner-a', taskId: 'task-1',
    currentRevision: config.currentRevision, selectedObjectIndex: config.selectedObjectIndex, draftFingerprint: config.draftFingerprint,
    prepare: async () => { prepare++; return target }, onBusy: value => busy.push(value), onLocate: id => located.push(id) }) })
  app.mount(root)
  assert.match(textOf(root), /尚未开始/)
  buttons(root).find(item => /开始草稿深度自查/.test(textOf(item))).props.onClick()
  await settle()
  const posts = () => calls.filter(call => call.init.method === 'POST')
  assert.equal(prepare, 1); assert.equal(posts().length, 1); assert.equal(posts()[0].url, '/api/operator/filing-assistant/tasks/task-1/deep-checks')
  assert.equal(calls.filter(call => call.init.method === 'GET').length, 1)
  assert.deepEqual(JSON.parse(posts()[0].init.body), { expectedRevision: 5, objectIndex: 1 })
  let pageText = textOf(root)
  assert.equal(busy.includes(true), true, '运行中锁定关闭避免丢失等待上下文'); assert.equal(busy.at(-1), false)
  assert.match(pageText, /部分完成 · 覆盖不完整，不能显示为通过/)
  assert.match(pageText, /即使问题列表为空.*不得据此认定草稿已通过、已修正或风险已清除/)
  assert.match(pageText, new RegExp(checkId)); assert.match(pageText, /平台第 5 版 · 对象序号 1/); assert.match(pageText, /资源版本 rv-1/)
  assert.match(pageText, /创建时间 2026-12-18T12:00:00Z/); assert.match(pageText, /执行状态 partial · 覆盖状态 partial/)
  assert.match(pageText, /已执行综合核验明细 12 项，其中尚未解决 2 项/)
  assert.match(pageText, /未查／覆盖缺口 · 1 项/); assert.match(pageText, /unreviewed_scope.*未覆盖历史附件扫描页.*定级报告\.docx.*附件第4页/)
  assert.match(pageText, /质量限制 · 2 项.*未启用文字质量模型授权.*未启用图像模型授权/)
  assert.match(pageText, /材料提示：仅核对平台导出的本次双件草稿/)
  assert.match(pageText, /最终公开结论 · 1 项.*数据范围结论.*数据描述范围需人工复核.*原因／依据：正文与表六范围不一致.*建议补充数据范围/)
  assert.match(pageText, /本次归档未发布问题。此结果不等于通过、已修正或风险已清除，且本次覆盖不完整/)
  assert.doesNotMatch(pageText, /执行完成 · 覆盖完整|本次自查通过|结论：通过|检查通过|审核通过/)
  // 编辑不会清掉旧结论/问题；旧稿明确提示，但仍保留原 Gaps 与结论供核对。
  config.draftFingerprint = 'draft-fp-2'; await nextTick()
  pageText = textOf(root)
  assert.match(pageText, /旧稿结果：.*检查后当前草稿已有编辑.*仅适用于检查时的草稿.*旧问题与负面结论仍保留/)
  assert.match(pageText, /数据描述范围需人工复核/); assert.match(pageText, /未覆盖历史附件扫描页/)
  assert.match(pageText, /部分完成 · 覆盖不完整，不能显示为通过/)
  // 保存后修订前进：旧版本结果明确仅适用第5版，仍不变成通过或清除旧负面结论。
  config.currentRevision = 6; await nextTick()
  pageText = textOf(root)
  assert.match(pageText, /旧版本结果：.*仅适用于平台第 5 版；当前已保存为第 6 版.*不能当作当前版本的结果/)
  assert.match(pageText, /旧稿结果/); assert.match(pageText, /数据描述范围需人工复核/)
  assert.equal(posts().length, 1, '编辑/版本变化只更新本页提示，不自动重新 POST、不清掉结果')
  // 当前对象不同：只读保留，不冒充当前对象结果。
  config.selectedObjectIndex = 0; await nextTick()
  assert.match(textOf(root), /对象不同：.*仅针对对象序号 1.*当前工作台正在编辑对象序号 0/)
  assert.equal(calls.every(call => call.url.endsWith('/deep-checks') && (call.init.method === 'POST' || call.init.method === 'GET')), true, '没有写草稿/风险/正式案件或其他接口调用')
  assert.deepEqual(located, [])
  app.unmount(); assert.equal(busy.at(-1), false)
})

test('存在问题时展示原句/规则/建议/材料证据并可定位真实字段；对象不匹配时不定位当前对象；失败不展示旧结果', async t => {
  const Panel = await loadPanel()
  const renderer = createRenderer({
    createElement: tag => host(tag), createText: text => host('#text', text), createComment: () => host('#comment'),
    setText: (node, text) => { node.text = text }, setElementText: (node, text) => { node.children = []; node.text = text },
    patchProp: (node, key, old, value) => { node.props[key] = value }, parentNode: node => node.parent,
    nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
    insert: (node, parent, before) => { node.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node) },
    remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1),
  })
  const issue = { issueId: 'i1', ruleId: 'R-USERS-02', code: 'scope_mismatch', field: 'form_t2_04_business_description', subject: '业务描述', place: '表二 04',
    kind: 'quality', status: 'unresolved', message: '服务对象描述与实际范围不一致', source: 'local_rule', expected: '实际校内用户', actual: '仅内部人员',
    wrong: '范围过窄', correct: '请补充师生及校外访问范围', evidence: [evidence] }
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), init });
    if (init.method === 'GET') return Response.json({ items: [] })
    return Response.json(rawCheck({ issues: [issue] }), { status: 201 }) })
  const config = reactive({ selectedObjectIndex: 1 }), located = []
  const root = host('main')
  const app = renderer.createApp({ render: () => h(Panel, { guides, owner: 'owner-a', taskId: 'task-1', currentRevision: 5,
    selectedObjectIndex: config.selectedObjectIndex, draftFingerprint: 'fp-1', prepare: async () => target,
    onBusy: () => {}, onLocate: id => located.push(id) }) })
  app.mount(root); await nextTick()
  buttons(root).find(item => /开始草稿深度自查/.test(textOf(item))).props.onClick(); await settle()
  let pageText = textOf(root)
  assert.match(pageText, /已发布问题 · 1 项/)
  assert.match(pageText, /服务对象描述与实际范围不一致.*类型 quality.*状态 unresolved/)
  assert.match(pageText, /规则 R-USERS-02 · 代码 scope_mismatch · 来源 local_rule · 问题编号 i1/)
  assert.match(pageText, /期望／依据.*实际校内用户/); assert.match(pageText, /实际内容.*仅内部人员/); assert.match(pageText, /问题所在.*范围过窄/)
  assert.match(pageText, /建议／纠正提示.*请补充师生及校外访问范围/)
  assert.match(pageText, /原件原句／所需材料与证据位置.*备案表.*表二第3行.*Word 段落 12.*行 4.*列 3.*仅在工作日提供给内部人员/)
  const locateButton = buttons(root).find(item => /定位任务字段：表二 04 业务描述 →/.test(textOf(item)))
  assert.ok(locateButton); locateButton.props.onClick(); await nextTick()
  assert.deepEqual(located, ['form_t2_04_business_description'], '只有字段存在且同一对象时才定位')
  assert.equal(calls.filter(call => call.init.method === 'POST').length, 1, '定位只在本页导航，不请求写接口或模型')
  // 对象不同：不把结果对象问题定位到当前对象，明确显示章节/材料定位。
  config.selectedObjectIndex = 0; await nextTick(); pageText = textOf(root)
  assert.equal(buttons(root).some(item => /定位任务字段/.test(textOf(item))), false)
  assert.match(pageText, /章节／材料定位：表二 04 业务描述.*业务描述.*表二 04.*备案表/)
  assert.match(pageText, /对象不同：.*仅针对对象序号 1/)
  app.unmount()
  // 技术失败：只显示失败状态，没有旧归档绑定/结论/问题块，不伪装完成、通过或已修正。
  const failureRoot = host('main')
  t.mock.restoreAll()
  t.mock.method(globalThis, 'fetch', async (url, init) => init.method === 'GET' ? Response.json({ items: [] }) : Response.json({ code: 'reviewer_timeout', message: '审核服务响应超时' }, { status: 504 }))
  const failureApp = renderer.createApp({ render: () => h(Panel, { guides, owner: 'owner-a', taskId: 'task-1', currentRevision: 5,
    selectedObjectIndex: 1, draftFingerprint: 'fp-1', prepare: async () => target, onBusy: () => {}, onLocate: () => {} }) })
  failureApp.mount(failureRoot); await nextTick()
  buttons(failureRoot).find(item => /开始草稿深度自查/.test(textOf(item))).props.onClick(); await settle()
  pageText = textOf(failureRoot)
  assert.match(pageText, /技术失败 · 超时/); assert.match(pageText, /本次未取得可信结果.*不会显示为完成、通过或已修正/)
  assert.match(pageText, /本次不展示旧检查冒充新结果，也不显示为通过、已修正或风险已清除/)
  assert.doesNotMatch(pageText, /归档绑定信息|已发布问题 ·|最终公开结论 ·|未查／覆盖缺口 ·|执行完成 · 覆盖完整/)
  failureApp.unmount()
})
