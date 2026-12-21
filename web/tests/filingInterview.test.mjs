import assert from 'node:assert/strict'
import test from 'node:test'
import * as interview from '../src/operator/assistant/interview.ts'

const intro = 'form_t2_04_business_description'
const object = 'form_t2_01_system_name'
const title = 'report_title_name'
const summary = 'report_summary_name'
const unit = 'form_t1_01_unit_name'
const signature = 'report_sign_unit'
const text = 'report_r03_business'
const cloud = 'form_t4_cloud_used'
const deployment = 'form_t4_cloud_deployment'
const channels = 'form_t2_06_network'
const privacy = 'form_t6_06_privacy'
const impact = 'report_information_damage'
const level = 'report_conclusion_level'
const guides = [
  { fieldId: unit, fact: 'unit', contextFields: [signature] },
  { fieldId: object, fact: 'object', contextFields: [title, summary] },
  { fieldId: intro, contextFields: [object] },
  { fieldId: channels, validatorRule: {
    type: 'multi_select', options: ['业务专网', '互联网'], codes: ['1', '2'],
  } },
  { fieldId: cloud, validatorRule: { type: 'select', options: ['是', '否'], codes: ['1', '2'] } },
  { fieldId: deployment, validatorRule: { type: 'select', options: ['私有云', '公有云'] },
    showWhen: { fieldId: cloud, option: '是' } },
  { fieldId: privacy, validatorRule: { type: 'multi_select', options: ['一般个人信息', '不涉及'] } },
  { fieldId: impact },
  { fieldId: title, fact: 'object', contextFields: [object, summary] },
  { fieldId: summary, fact: 'object', contextFields: [object, title] },
  { fieldId: text, contextFields: [object] },
  { fieldId: signature, fact: 'unit', contextFields: [unit] },
  { fieldId: level, fact: 'level', validatorRule: { type: 'enum', options: ['第三级'] } },
].map(item => ({ section: '原表 ' + item.fieldId, validatorRule: { type: 'text' }, ...item }))

test('访谈动态追问随真实条件和编号变化，改选后不写入隐藏答案', () => {
  const values = { [cloud]: '1' }
  const answers = { [deployment]: '公有云' }
  const first = interview.questions(guides, values, answers)
  assert.ok(first.some(item => item.guide.fieldId === deployment))
  answers[cloud] = '否'
  assert.ok(!interview.questions(guides, values, answers).some(item => item.guide.fieldId === deployment))
  const review = interview.reviewInterview(guides, values, answers)
  assert.deepEqual(review.map(item => item.id), [cloud])
  assert.equal(answers[deployment], '公有云')
  assert.equal(values[cloud], '1')
})

test('同组名称冲突展示原始出处和正文影响，仅更新明确勾选的同义栏，禁止级别同步', () => {
  const values = { [object]: '原平台', [title]: '新平台', [text]: '原平台提供报修', [unit]: '甲公司' }
  const groups = interview.sharedNames(guides, values)
  assert.equal(groups.find(item => item.fact === 'object').conflict, true)
  assert.equal(groups.find(item => item.fact === 'unit').conflict, false)
  const answers = { [object]: '新平台', [unit]: '甲公司', [level]: '第三级' }
  const rows = interview.reviewInterview(guides, values, answers, { [object]: title })
  assert.deepEqual(rows.map(item => item.id).sort(), [object, summary, signature].sort())
  const rename = rows.find(item => item.id === object)
  assert.match(rename.source, /report_title_name/)
  assert.equal(rename.before, '原平台')
  assert.ok(rename.affected.some(field => field.fieldId === text))
  assert.deepEqual(interview.confirmInterview(rows, [object], values, guides), { [object]: '新平台' })
  assert.equal(values[text], '原平台提供报修')
  assert.throws(() => interview.confirmInterview(rows, [level], values, guides))
  assert.throws(() => interview.confirmInterview(rows, [object], { ...values, [object]: '变了' }, guides))
})

test('关键词只触发追问，未回答不推断支付、云、个人信息或等级', () => {
  const answers = { [intro]: '业主在小程序中线上缴费，后台处理电话报修。' }
  const prompts = interview.followUps(answers).join('')
  assert.match(prompts, /个人信息/)
  assert.match(prompts, /支付/)
  assert.match(prompts, /移动/)
  const review = interview.reviewInterview(guides, {}, answers)
  assert.deepEqual(review.map(item => item.id), [intro])
  assert.deepEqual(interview.reviewInterview(guides, {}, {}), [])
})

test('有效网络选项和真实后果可以采纳，未知选项、排他组合及未确认的上级条件不可写入', () => {
  const answers = { [channels]: '业务专网；互联网', [cloud]: '是', [deployment]: '私有云',
    [privacy]: '一般个人信息', [impact]: '数据被改写会影响实际业务办理' }
  const review = interview.reviewInterview(guides, {}, answers)
  assert.deepEqual(interview.confirmInterview(review, Object.keys(answers), {}, guides), answers)
  assert.throws(() => interview.confirmInterview(review, [deployment], {}, guides))
  assert.throws(() => interview.reviewInterview(guides, {}, { [privacy]: '一般个人信息；不涉及' }))
  assert.throws(() => interview.reviewInterview(guides, {}, { [channels]: '公网' }))
})

test('业务名称变更时正文中的旧名称可定位，未关联的独立字段不批量替换', () => {
  const values = { [object]: '旧名称', [impact]: '旧名称泄露后可能导致风险' }
  const rows = interview.reviewInterview(guides, values, { [object]: '新名称' })
  assert.ok(rows.find(item => item.id === object).affected.some(item => item.fieldId === impact))
  assert.ok(rows.every(item => item.id !== impact))
})

/**
 * 用途 用生产构建插件在内存中编译访谈面板，验证真实模板事件。
 * 参数 无。
 * 返回值 可由 Vue 挂载的组件。
 */
async function loadInterview() {
  const { fileURLToPath } = await import('node:url')
  const { build } = await import('vite')
  const { default: vue } = await import('@vitejs/plugin-vue')
  const entry = fileURLToPath(new URL('../src/operator/assistant/Interview.vue', import.meta.url))
  const output = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false,
    plugins: [vue()], logLevel: 'silent',
    build: {
      write: false, lib: { entry, formats: ['es'] },
      rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } },
    },
  })
  const chunk = output[0].output.find(file => file.type === 'chunk' && file.isEntry)
  const module = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))
  return module.default
}

/**
 * 用途 提供 Vue 渲染器读写节点和事件的最小宿主。
 * 参数 tag 为节点名，text 为节点包含的文字。
 * 返回值 测试用节点。
 */
function hostNode(tag, text = '') {
  return { tag, text, props: {}, children: [], parent: null }
}

/**
 * 用途 按模板顺序读取节点。
 * 参数 node 为当前节点。
 * 返回值 节点及后代列表。
 */
function nodes(node) {
  return [node, ...node.children.flatMap(nodes)]
}

test('面板选用同义名称后仍须核对差异，单纯浏览与跳过不上报修改', async () => {
  const { createRenderer, h, nextTick } = await import('vue')
  const { newBatch } = await import('../src/operator/assistant/batch.ts')
  const Panel = await loadInterview()
  const renderer = createRenderer({
    createElement: tag => hostNode(tag), createText: text => hostNode('#text', text),
    createComment: () => hostNode('#comment'),
    setText: (node, text) => { node.text = text },
    setElementText: (node, text) => {
      node.children = []
      node.text = text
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
  const root = hostNode('main')
  const calls = []
  const values = { [object]: '原平台', [title]: '新平台' }
  renderer.render(h(Panel, { guides, values, batch: newBatch(), onApply: delta => calls.push(delta) }), root)
  /**
   * 用途 查找渲染后的按钮，按用户可见的文字触发动作。
   * 参数 pattern 为按钮文字匹配规则。
   * 返回值 匹配的按钮节点。
   */
  const buttons = pattern => nodes(root).filter(item =>
    item.tag === 'button' && pattern.test(nodes(item).map(child => child.text).join('')))
  buttons(/使用此名称/).at(-1).props.onClick()
  await nextTick()
  buttons(/核对差异/)[0].props.onClick()
  await nextTick()
  assert.equal(calls.length, 0)
  assert.equal(buttons(/确认写入/)[0].props.disabled, true)
  buttons(/仅选空栏/)[0].props.onClick()
  await nextTick()
  buttons(/确认写入/)[0].props.onClick()
  assert.deepEqual(calls, [{ [summary]: '新平台' }])
  assert.equal(values[object], '原平台')
})

test('共享事实显示原表与访谈出处，云技术冲突只提醒，隐藏的旧部署不会当作当前事实', () => {
  const tech = 'form_t2_03_technology'
  const fields = [...guides, {
    fieldId: tech, section: '信息系统技术', validatorRule: { type: 'multi_select',
      options: ['云计算技术', '移动互联技术'] },
  }]
  const current = { [cloud]: '1', [deployment]: '公有云', [tech]: '云计算技术', [channels]: '2' }
  const facts = interview.businessFacts(fields, current, { [cloud]: '否' })
  assert.ok(!facts.some(item => item.id === deployment))
  assert.equal(facts.find(item => item.id === cloud).source, '本次回答')
  assert.equal(facts.find(item => item.id === channels).value, '互联网')
  assert.equal(facts.find(item => item.id === channels).source, '原表 ' + channels)
  assert.ok(facts.find(item => item.id === cloud).conflict)
  assert.ok(facts.find(item => item.id === tech).conflict)
  assert.equal(current[cloud], '1')
})

test('访谈 SSR 从版本 1 平台草稿恢复已回答/暂缓并显示入口；坏草稿只提示不崩溃不采用', async () => {
  const { createSSRApp, h } = await import('vue')
  const { renderToString } = await import('vue/server-renderer')
  const { newBatch } = await import('../src/operator/assistant/batch.ts')
  const { emptyGuidanceState } = await import('../src/operator/assistant/guidanceState.ts')
  const { recordGuidanceAnswer, deferGuidanceQuestion } = await import('../src/operator/assistant/interview.ts')
  const Panel = await loadInterview()
  const values = { [cloud]: '1' }
  const expected = { taskId: 'task-guidance', objectIndex: 0, sheetIndex: 0, guides }
  let state = emptyGuidanceState(expected)
  state = recordGuidanceAnswer(state, guides, values, intro, '业主通过小程序办理报修，暂未涉及线上缴费。')
  state = deferGuidanceQuestion(state, guides, values, object, 'later')
  const html = await renderToString(createSSRApp({ render: () => h(Panel, { guides, values, batch: newBatch(),
    taskId: expected.taskId, guidanceRaw: JSON.stringify(state) }) }))
  assert.match(html, /未确认回答仅作为本平台任务的访谈草稿交给保存流程（未写入正式字段，也不发送给模型）/)
  assert.match(html, /是否保存成功以平台回执和页面保存状态为准/)
  assert.match(html, /已回答草稿 · 1/)
  assert.match(html, /业主通过小程序办理报修，暂未涉及线上缴费。/)
  assert.match(html, /暂缓与不清楚 · 1/)
  assert.match(html, /稍后补/)
  assert.match(html, /恢复作答/)
  assert.match(html, /更正此回答|纠正此回答/)
  const corrupt = await renderToString(createSSRApp({ render: () => h(Panel, { guides, values, batch: newBatch(),
    taskId: expected.taskId, guidanceRaw: '{not-json' }) }))
  assert.match(corrupt, /访谈草稿已损坏，无法解析，已忽略/)
  assert.match(corrupt, /智能访谈与共享事实/)
  assert.doesNotMatch(corrupt, /业主通过小程序办理报修/)
  const otherObject = await renderToString(createSSRApp({ render: () => h(Panel, { guides, values, batch: { ...newBatch(), selected: 0,
    objects: [{ ...newBatch().objects[0], guidanceRaw: JSON.stringify({ ...state, objectIndex: 1 }) }] },
    taskId: expected.taskId, guidanceRaw: JSON.stringify({ ...state, objectIndex: 1 }) }) }))
  assert.match(otherObject, /其他定级对象或对象顺序已变化，已忽略/)
  assert.doesNotMatch(otherObject, /业主通过小程序办理报修/)
})

test('访谈面板仅通过 guidance 事件发出未确认草稿；稍后补/恢复不改正式值、不触发写入确认', async t => {
  const { createRenderer, h, nextTick } = await import('vue')
  const { newBatch } = await import('../src/operator/assistant/batch.ts')
  const { validateGuidanceState } = await import('../src/operator/assistant/guidanceState.ts')
  const Panel = await loadInterview()
  const renderer = createRenderer({
    createElement: tag => hostNode(tag), createText: text => hostNode('#text', text), createComment: () => hostNode('#comment'),
    setText: (node, text) => { node.text = text },
    setElementText: (node, text) => { node.children = []; node.text = text },
    patchProp: (node, key, old, value) => { node.props[key] = value },
    parentNode: node => node.parent,
    nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
    insert: (node, parent, before) => { node.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node) },
    remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1),
  })
  const root = hostNode('main')
  const values = { [cloud]: '1' }
  const emitted = [], applied = []
  // 平台任务的面板先从只读 guidance/turn 取权威计划；此处测试数据均已保存为第 1 版。
  const target = { taskId: 'task-ui', revision: 1, objectIndex: 0, resourceVersion: 'rv-ui', extraSheets: 0 }
  const serverQuestions = interview.questions(guides, values, {}).map(({ stage, guide, prompt }) => ({ questionId: 'q-' + guide.fieldId, fieldId: guide.fieldId,
    stage, stageLabel: interview.stages[stage], section: guide.section, prompt, reason: 'required_missing', reasonMessage: '平台计划：请补充当前必答信息', priority: 2, required: true,
    state: 'pending', answered: false, deferred: false }))
  const plan = { taskId: target.taskId, revision: 1, objectIndex: 0, contractVersion: 'guidance-turn.v1', guideVersion: 'guide-fixture-1', guidanceVersion: 'guidance-fixture-1', resourceVersion: 'rv-ui',
    questions: serverQuestions, answered: [], deferred: [], counts: { applicable: serverQuestions.length, pending: serverQuestions.length, answered: 0, deferred: 0, urgent: 0, required: serverQuestions.length, optional: 0 } }
  const requests = []; let prepared = 0
  t.mock.method(globalThis, 'fetch', async (url, init) => { requests.push({ url: String(url), method: init.method, body: init.body }); return Response.json(plan) })
  renderer.render(h(Panel, { guides, values, batch: newBatch(), taskId: 'task-ui', prepare: async () => { prepared++; return target },
    onGuidance: state => emitted.push(state), onApply: delta => applied.push(delta) }), root)
  for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() }
  assert.equal(prepared, 1); assert.equal(requests.length, 1); assert.equal(requests[0].url, '/api/operator/filing-assistant/tasks/task-ui/guidance/turn'); assert.equal(requests[0].method, 'POST')
  assert.deepEqual(JSON.parse(requests[0].body), { expectedRevision: 1, objectIndex: 0 })
  const textOf = node => nodes(node).map(item => item.text).join('')
  assert.match(textOf(root), /平台服务端引导计划 · guidance-turn\.v1/)
  const buttonsIn = node => nodes(node).filter(item => item.tag === 'button')
  const fieldsets = nodes(root).filter(item => item.tag === 'fieldset')
  const introField = fieldsets.find(item => textOf(item).includes('请用自己的话介绍一下'))
  assert.ok(introField, '当前问题应是首个业务介绍问题')
  const textarea = nodes(introField).find(item => item.tag === 'textarea')
  textarea.props.onInput({ target: { value: '尚在讨论的报修范围，未决定是否写入。' } })
  await nextTick()
  const draft = emitted.at(-1)
  assert.equal(draft.version, 1)
  assert.equal(draft.answers[intro], '尚在讨论的报修范围，未决定是否写入。')
  assert.equal(Object.hasOwn(draft, '_guidanceState'), false)
  assert.equal(validateGuidanceState(draft, { taskId: 'task-ui', objectIndex: 0, sheetIndex: 0, guides }).issue, undefined)
  assert.equal(values[intro], undefined, '回答只进草稿，绝不直接改正式字段')
  assert.deepEqual(applied, [], '输入访谈草稿不会触发确认写入')
  const buttons = pattern => buttonsIn(root).filter(item => pattern.test(textOf(item)))
  const activeIntro = nodes(root).filter(item => item.tag === 'fieldset').find(item => textOf(item).includes('请用自己的话介绍一下'))
  buttonsIn(activeIntro).find(item => /稍后补/.test(textOf(item))).props.onClick()
  await nextTick()
  const deferred = emitted.at(-1)
  assert.equal(deferred.answers[intro], undefined, '暂缓移除未确认草稿答案')
  assert.equal(deferred.deferred[intro].reason, 'later')
  assert.equal(deferred.adopted[intro], undefined)
  assert.deepEqual(applied, [])
  buttons(/恢复作答/)[0].props.onClick()
  await nextTick()
  assert.equal(emitted.at(-1), null, '恢复后无草稿/暂缓且位于第一步，发送 null 清除元数据并重新列为待答')
  assert.ok(buttons(/稍后补/).length >= 1, '恢复后重新显示待答入口')
  assert.equal(values[intro], undefined)
  assert.deepEqual(applied, [])
})