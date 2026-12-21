import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, h, nextTick } from 'vue'

// 同一份打包结果确保工作台和测试使用同一个会话对象。
const entry = fileURLToPath(new URL('virtual-knowledge-workbench.ts', import.meta.url))
const output = await build({
  root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
  plugins: [vue(), {
    name: 'knowledge-workbench',
    resolveId: id => id === entry ? entry : null,
    load: id => id === entry ? `
      export { default as Workbench } from '/src/operator/assistant/FilingAssistantWorkbench.vue'
      export { session } from '/src/lib/session.ts'
    ` : null,
  }],
  build: {
    write: false, lib: { entry, formats: ['es'] },
    rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } },
  },
})
const chunk = output[0].output.find(file => file.type === 'chunk' && file.isEntry)
const { Workbench, session } = await import(
  'data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64')
)

/**
 * 用途 在内存中提供 Vue 组件挂载、表单更新和弹窗所需的宿主节点。
 * 参数 tag 是元素类型，text 是文字节点内容。
 * 返回值 带有子节点和事件监听能力的测试节点。
 */
function host(tag, text = '') {
  const item = new EventTarget()
  return Object.assign(item, {
    tag, text, children: [], props: {}, options: [], style: {},
    showModal: () => { item.open = true },
    getRootNode: () => item,
  })
}

const renderer = createRenderer({
  createElement: tag => host(tag),
  createText: value => host('#text', value),
  createComment: () => host('#comment'),
  setText: (node, text) => { node.text = text },
  setElementText: (node, text) => {
    node.children = []
    node.text = text
  },
  patchProp: (node, key, old, value) => { node.props[key] = value },
  parentNode: node => node.parent,
  nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
  insert: (node, parent, anchor) => {
    node.parent = parent
    parent.children.splice(anchor ? parent.children.indexOf(anchor) : parent.children.length, 0, node)
  },
  remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1),
})

/**
 * 用途 按渲染顺序收集工作台元素和文字。
 * 参数 root 是查询起点。
 * 返回值 根节点及其全部后代。
 */
function nodes(root) {
  return [root, ...root.children.flatMap(nodes)]
}

/**
 * 用途 读取用户看到的工作台内容。
 * 参数 root 是要检查的控件或业务区域。
 * 返回值 区域内全部文本。
 */
function textOf(root) {
  return nodes(root).map(item => item.text).join('').trim()
}

const fieldId = 'form_t6_07_records'
const prefix = '/api/operator/filing-assistant/'
const citation = {
  id: '00000000-0000-4000-8000-000000000001', label: 'S1', key: 'records', revision: 2,
  sourceId: '00000000-0000-4000-8000-000000000002', sourceVersion: 3,
  clauseId: '00000000-0000-4000-8000-000000000003', digest: '9'.repeat(64),
  fieldId, code: '模板', number: '表六 07', locator: '第 7 页', edition: '2025',
  quote: '个人信息条数（万条）', title: '备案表', relation: 'template', region: 'CN',
  effective: '2025-01-01', expires: '', conditions: '', scope: { action: 'filing' },
}
const release = {
  knowledgeReleaseId: '00000000-0000-4000-8000-000000000004', catalogVersion: '2026.5',
}
const answer = {
  ...release, answerId: '00000000-0000-4000-8000-000000000005',
  status: 'answered', applicability: 'applicable', modelStatus: 'local', tokens: null,
  answer: '折算为 1.25 万条 [S1]', facts: ['已核实 12500 条'], missing: [], citations: [citation],
}
const question = '个人信息条数已核实有 12500 条记录，如何填写？'
const receipt = { feedbackId: '00000000-0000-4000-8000-000000000006', state: 'new', version: 1 }

/**
 * 用途 用已登录运营者及隔离的填报指引载入工作台，记录知识面板发出的同源请求。
 * 参数 t 是单测上下文，responses 是显式操作按顺序收到的 HTTP 响应。
 * 返回值 实际工作台的控件操作、文本查询及请求记录。
 */
async function openPanel(t, responses) {
  const root = host('main')
  const calls = []
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: { length: 0, getItem: () => null, removeItem: () => {} },
  })
  globalThis.window = Object.assign(new EventTarget(), { location: { search: '' } })
  globalThis.Document = EventTarget
  session.value = {
    id: 'operator-test', roleCode: 'ROLE_OPERATOR', subjectId: 'unit-test',
    subjectName: '不得发送的单位名称', portal: 'operator',
  }
  t.after(() => {
    renderer.render(null, root)
    session.value = null
    delete globalThis.window
    delete globalThis.Document
    if (original) Object.defineProperty(globalThis, 'localStorage', original)
    else delete globalThis.localStorage
  })
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    if (url === prefix + 'guides') return Response.json([{
      fieldId, docType: 'filing_form', section: '表六 07 个人信息条数', required: false,
      validatorRule: { type: 'text' }, howToFill: '按实填写', goodExample: '1.25',
      standardBasis: [], pitfalls: [],
    }])
    if (url === prefix + 'tasks?limit=20') return Response.json({}, { status: 503 })
    calls.push({ url, init, body: init.body && JSON.parse(init.body) })
    return responses.shift()
  })
  renderer.render(h(Workbench), root)
  await new Promise(resolve => setImmediate(resolve))

  /**
   * 用途 通过可见文字取得操作按钮，避免测试误触隐藏的业务操作。
   * 参数 name 是按钮文字。
   * 返回值 按钮节点，缺失时触发断言。
   */
  function button(name) {
    const target = nodes(root).find(item => item.tag === 'button' && textOf(item) === name)
    assert.ok(target, '工作台缺少按钮 ' + name)
    return target
  }

  /**
   * 用途 设置指定表单项并等待 Vue 刷新。
   * 参数 name 为控件的无障碍名称，value 为要设置的值。
   * 返回值 无。
   */
  async function input(name, value) {
    const target = nodes(root).find(item => item.props['aria-label'] === name)
    assert.ok(target, '缺少输入控件 ' + name)
    target.props['onUpdate:modelValue'](value)
    await nextTick()
  }

  button('知识问答').props.onClick()
  await nextTick()
  assert.ok(nodes(root).find(item => item.tag === 'dialog' && item.open))
  return { button, input, calls, root, text: () => textOf(root) }
}

test('运营者手动提问和按需回查原文，只有勾选时才发送当前字段标识', async t => {
  const { button, input, calls, text } = await openPanel(t, [
    Response.json(answer), Response.json({ ...citation, ...release }), Response.json(answer),
  ])
  assert.equal(button('提问').props.disabled, true)
  await input('知识问题', question)
  assert.equal(calls.length, 0)
  await button('提问').props.onClick()
  assert.equal(calls.length, 1)
  assert.equal(calls[0].url, prefix + 'knowledge/answers')
  assert.equal(calls[0].init.method, 'POST')
  assert.equal(calls[0].init.credentials, 'same-origin')
  assert.equal(calls[0].init.headers.has('X-Authorize-External-Processing'), false)
  const { operationId } = calls[0].body
  assert.match(operationId, /^[\w.:-]{8,100}$/)
  assert.deepEqual(calls[0].body, { question, operationId })
  assert.match(text(), /已找到依据.*1\.25 万条.*已核实 12500 条/)
  await button('回查原文 S1').props.onClick()
  assert.equal(calls[1].url, prefix + 'knowledge/citations/' + citation.id)
  assert.equal(calls[1].init.method, 'GET')
  assert.equal(calls[1].body, undefined)
  assert.match(text(), /原文已核验.*第 7 页/)
  assert.ok(text().includes(citation.digest))
  await input('关联当前字段', true)
  assert.doesNotMatch(text(), /已找到依据|原文已核验/)
  await button('提问').props.onClick()
  assert.notEqual(calls[2].body.operationId, operationId)
  assert.deepEqual(calls[2].body, { question, fieldId, operationId: calls[2].body.operationId })
})

test('缺少依据、需澄清或冲突时不显示结论，允许无引用反馈', async t => {
  const refused = {
    ...answer, knowledgeReleaseId: undefined, status: 'insufficient', applicability: 'unverified',
    answer: '', facts: [], missing: ['没有足够的适用依据'], citations: [],
  }
  const { button, input, calls, text } = await openPanel(t, [
    Response.json({ ...answer, status: 'clarify', applicability: 'needs_confirmation',
      answer: '', missing: ['请补充信息'] }),
    Response.json({ ...answer, status: 'conflict', applicability: 'manual_review',
      answer: '', missing: ['请逐条核对'] }),
    Response.json(refused), Response.json(receipt, { status: 201 }),
  ])
  await input('知识问题', question)
  await button('提问').props.onClick()
  assert.match(text(), /需要补充信息.*请补充信息/)
  await button('提问').props.onClick()
  assert.match(text(), /需人工核对.*请逐条核对/)
  await button('提问').props.onClick()
  assert.match(text(), /依据不足.*没有足够的适用依据/)
  assert.doesNotMatch(text(), /已找到依据|回查原文|折算为/)
  await input('问题类型', 'no_answer')
  await input('问题说明', ' 请补充填报要求 ')
  await button('提交反馈').props.onClick()
  assert.deepEqual(calls[3].body, {
    kind: 'no_answer', detail: '请补充填报要求', operationId: calls[3].body.operationId,
  })
  assert.ok(text().includes(receipt.feedbackId))
})

test('关联反馈只传所选引用定位，回执缺失时不报成功，手动重试复用操作号', async t => {
  const { button, input, calls, text } = await openPanel(t, [
    Response.json(answer), Response.json({}, { status: 201 }), Response.json(receipt, { status: 201 }),
  ])
  await input('知识问题', question)
  await button('提问').props.onClick()
  await input('问题类型', 'wrong_citation')
  await input('关联依据', citation.id)
  await input('问题说明', '请核对计量单位')
  await button('提交反馈').props.onClick()
  assert.equal(calls[1].url, prefix + 'knowledge/feedback')
  assert.equal(calls[1].init.method, 'POST')
  assert.match(calls[1].body.operationId, /^[\w.:-]{8,100}$/)
  assert.deepEqual(calls[1].body, {
    operationId: calls[1].body.operationId, kind: 'wrong_citation', detail: '请核对计量单位',
    pageKey: 'records', revision: 2, clauseId: citation.clauseId, releaseId: release.knowledgeReleaseId,
  })
  assert.doesNotMatch(text(), /反馈已提交/)
  assert.match(text(), /未收到有效反馈回执/)
  await button('提交反馈').props.onClick()
  assert.deepEqual(calls[2].body, calls[1].body)
  assert.match(text(), /反馈已提交/)
  assert.ok(text().includes(receipt.feedbackId))
  assert.equal(button('提交反馈').props.disabled, true)
})

test('回查时引用失效或原文变化立即撤下旧回答，服务不可用时仍可返回填报', async t => {
  const { button, input, calls, text } = await openPanel(t, [
    Response.json(answer), Response.json({}, { status: 404 }),
    Response.json(answer), Response.json({ ...citation, ...release, quote: '变更后的引文' }),
    Response.json({ ...answer, citations: [] }), Response.json({}, { status: 503 }),
  ])
  await input('知识问题', question)
  for (let i = 0; i < 2; i++) {
    await button('提问').props.onClick()
    await button('回查原文 S1').props.onClick()
    assert.match(text(), /重新提问/)
    assert.doesNotMatch(text(), /已找到依据|折算为|原文已核验|变更后的引文/)
  }
  await button('提问').props.onClick()
  assert.doesNotMatch(text(), /已找到依据|折算为/)
  await button('提问').props.onClick()
  assert.match(text(), /知识服务暂时不可用/)
  assert.match(text(), /继续填报/)
  assert.equal(calls.length, 6)
})

test('明确关联字段时拒收其他栏位的依据，原文回查也须匹配原字段', async t => {
  const other = { ...citation, fieldId: 'form_t2_05_users' }
  const { button, input, text } = await openPanel(t, [
    Response.json({ ...answer, citations: [other] }),
    Response.json(answer), Response.json({ ...other, ...release }),
  ])
  await input('关联当前字段', true)
  await input('知识问题', question)
  await button('提问').props.onClick()
  assert.doesNotMatch(text(), /已找到依据|折算为/)
  assert.match(text(), /重新提问/)
  await button('提问').props.onClick()
  await button('回查原文 S1').props.onClick()
  assert.doesNotMatch(text(), /已找到依据|原文已核验|折算为/)
  assert.match(text(), /重新提问/)
})

test('等待问答时不会并发提交，关闭后取消请求，不把迟回结果带到下一次窗口', async t => {
  const pending = Promise.withResolvers()
  const { button, input, text, calls, root } = await openPanel(t, [pending.promise])
  await input('知识问题', question)
  const ask = button('提问').props.onClick
  const first = ask()
  await ask()
  assert.equal(calls.length, 1)
  assert.equal(calls[0].init.signal.aborted, false)
  nodes(root).find(item => item.props['aria-label'] === '关闭业务窗口').props.onClick()
  await nextTick()
  assert.equal(calls[0].init.signal.aborted, true)
  assert.ok(nodes(root).some(item => item.props['aria-label'] === '填写材料'))
  button('知识问答').props.onClick()
  await nextTick()
  pending.resolve(Response.json(answer))
  await first
  assert.equal(button('提问').props.disabled, true)
  assert.doesNotMatch(text(), /已找到依据|折算为/)
  assert.equal(calls.length, 1)
})
