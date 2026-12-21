import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, h, nextTick } from 'vue'
import { newBatch } from '../src/operator/assistant/batch.ts'
import { emptyGuidanceState } from '../src/operator/assistant/guidanceState.ts'
import { stages, recordGuidanceAnswer, deferGuidanceQuestion } from '../src/operator/assistant/interview.ts'
import { CheckBlockedError } from '../src/operator/assistant/platformChecks.ts'

let panelPromise
async function loadInterview() {
  if (!panelPromise) panelPromise = (async () => {
    const entry = fileURLToPath(new URL('../src/operator/assistant/Interview.vue', import.meta.url))
    const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, plugins: [vue()], logLevel: 'silent',
      build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } } })
    const chunk = output[0].output.find(file => file.type === 'chunk' && file.isEntry)
    return (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).default
  })()
  return await panelPromise
}
function hostNode(tag, text = '') { return { tag, text, props: {}, children: [], parent: null } }
function nodes(node) { return [node, ...node.children.flatMap(nodes)] }
function textOf(node) { return nodes(node).map(item => item.text).join('') }
function buttons(root, pattern) { return nodes(root).filter(item => item.tag === 'button' && pattern.test(textOf(item).trim())) }
function fieldsets(root) { return nodes(root).filter(item => item.tag === 'fieldset') }
function makeRenderer() {
  return createRenderer({
    createElement: tag => hostNode(tag), createText: text => hostNode('#text', text), createComment: () => hostNode('#comment'), setText: (node, text) => { node.text = text },
    setElementText: (node, text) => { node.children = []; node.text = text }, patchProp: (node, key, old, value) => { node.props[key] = value },
    parentNode: node => node.parent, nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
    insert: (node, parent, before) => { node.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node) },
    remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1),
  })
}
async function settle(count = 10) { for (let i = 0; i < count; i++) { await Promise.resolve(); await nextTick() } }

const intro = 'form_t2_04_business_description', object = 'form_t2_01_system_name', unit = 'form_t1_01_unit_name', cloud = 'form_t4_cloud_used'
const guides = [
  { fieldId: unit, docType: 'filing_form', section: '表一 单位名称', required: true, validatorRule: { type: 'text' }, howToFill: '按证照填写', fact: 'unit' },
  { fieldId: intro, docType: 'filing_form', section: '表二 业务描述', required: true, validatorRule: { type: 'text' }, howToFill: '说明实际业务' },
  { fieldId: object, docType: 'filing_form', section: '表二 系统名称', required: true, validatorRule: { type: 'text' }, howToFill: '填写正式全称', fact: 'object' },
  { fieldId: cloud, docType: 'filing_form', section: '表四 是否上云', required: false, validatorRule: { type: 'select', options: ['是', '否'] }, howToFill: '按实际选择' },
]
const target = { taskId: 'task-plan', revision: 7, objectIndex: 0, resourceVersion: 'rv-plan', extraSheets: 0 }
function q(fieldId, overrides = {}) {
  return { questionId: 'q-' + fieldId, fieldId, stage: 0, stageLabel: stages[0], section: guides.find(item => item.fieldId === fieldId)?.section || fieldId,
    prompt: '服务端问题：' + fieldId, reason: 'required_missing', reasonMessage: '平台说明：请补充必答信息。', priority: 2, required: true, state: 'pending', answered: false, deferred: false, ...overrides }
}
function planOf(questions = [], answered = [], deferred = [], overrides = {}) {
  return { taskId: 'task-plan', revision: 7, objectIndex: 0, contractVersion: 'guidance-turn.v1', guideVersion: 'guide-hash-7', guidanceVersion: 'guidance-hash-11', resourceVersion: 'rv-plan',
    questions, answered, deferred, counts: { applicable: questions.length + answered.length + deferred.length, pending: questions.length, answered: answered.length, deferred: deferred.length,
      urgent: questions.filter(item => item.priority === 1).length, required: questions.filter(item => item.priority === 2).length, optional: questions.filter(item => item.priority === 3).length }, ...overrides }
}
const firstPlan = () => planOf([
  q(object, { stage: 2, stageLabel: stages[2], priority: 1, reason: 'answer_changed', prompt: '服务端阶段2：系统正式全称是什么？', reasonMessage: '平台说明：正式名称与旧回答不一致。' }),
  q(intro, { prompt: '服务端阶段0：请说明谁用系统办理什么业务？', reasonMessage: '平台说明：业务介绍缺失。' }),
  q(cloud, { stage: 1, stageLabel: stages[1], priority: 3, required: false, reason: 'optional_missing', prompt: '服务端阶段1：是否实际使用云平台？', reasonMessage: '平台说明：可选确认上云情况。' }),
])

test('平台任务先保存闸门再POST expectedRevision/objectIndex，按服务端 questions/prompt/stage 渲染且不补齐本地问题', async t => {
  const Panel = await loadInterview(), renderer = makeRenderer(), root = hostNode('main')
  const calls = [], emitted = [], applied = []; let prepared = 0, refreshed = 0
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json(firstPlan()) })
  renderer.render(h(Panel, { guides, values: {}, batch: newBatch(), taskId: 'task-plan', prepare: async () => { prepared++; return target },
    onGuidance: state => emitted.push(state), onApply: delta => applied.push(delta), onRefreshResource: () => { refreshed++ } }), root)
  await settle()
  assert.equal(prepared, 1); assert.equal(calls.length, 1); assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task-plan/guidance/turn'); assert.equal(calls[0].method, 'POST'); assert.equal(calls[0].url.includes('?'), false)
  assert.deepEqual(JSON.parse(calls[0].body), { expectedRevision: 7, objectIndex: 0 }); assert.equal('operationId' in JSON.parse(calls[0].body), false)
  let text = textOf(root)
  assert.match(text, /平台服务端引导计划 · guidance-turn\.v1 · 任务第 7 版 · 对象序号 0 · 资源版本 rv-plan/)
  assert.match(text, /适用 3 项 · 待答 3（紧急 1 \/ 必答 1 \/ 可选 1）· 已回答 0 · 暂缓 0。分组计数不代表全部完成、通过或备案已完成。/)
  assert.match(text, /重新获取平台引导计划/); assert.match(text, /每次先经既有保存闸门保存当前访谈草稿与正式字段，再读取该已保存修订的权威计划；不调用模型/)
  // 阶段0只显示服务端 stage0 的1题；本地问题清单里的单位/对象名称等不由本地补齐，也不按本地阶段展示 object。
  let list = fieldsets(root); assert.equal(list.length, 1); assert.match(textOf(list[0]), /服务端阶段0：请说明谁用系统办理什么业务？/); assert.match(textOf(list[0]), /平台说明：业务介绍缺失。/)
  assert.doesNotMatch(textOf(root), /请用自己的话介绍一下|哪家单位承担备案责任|这个系统或定级对象的正式全称是什么/)
  // 服务端把 object 映射到 stage 2；点击现有阶段页签即在该阶段出现，prompt 使用服务端问题。
  buttons(root, /^3 云和移动$/)[0].props.onClick(); await settle(2)
  list = fieldsets(root); assert.equal(list.length, 1); assert.match(textOf(list[0]), /服务端阶段2：系统正式全称是什么？/); assert.match(textOf(list[0]), /平台说明：正式名称与旧回答不一致。/)
  assert.equal(emitted.at(-1).step, 2); assert.equal(calls.length, 1, '切换阶段不重复请求计划')
  buttons(root, /^2 服务与访问$/)[0].props.onClick(); await settle(2)
  list = fieldsets(root); assert.equal(list.length, 1); assert.match(textOf(list[0]), /服务端阶段1：是否实际使用云平台？/)
  assert.equal(nodes(list[0]).filter(item => item.tag === 'label' && /是|否/.test(textOf(item))).length >= 2, true, '选项按服务端计划与现有指引控件渲染')
  // 保留答案输入/完成/纠正/撤销、稍后补/恢复；回答只走 guidance 草稿事件，不改正式值或再调平台计划。
  buttons(root, /^1 业务介绍$/)[0].props.onClick(); await settle(2)
  let introField = fieldsets(root)[0], input = nodes(introField).find(item => item.tag === 'textarea')
  input.props.onInput({ target: { value: '平台问题的真实回答，待人工确认写入。' } }); await nextTick()
  assert.equal(emitted.at(-1).answers[intro], '平台问题的真实回答，待人工确认写入。'); assert.deepEqual(applied, []); assert.equal(calls.length, 1)
  buttons(introField, /^完成回答$/)[0].props.onClick(); await nextTick()
  assert.equal(fieldsets(root).length, 0, '完成回答后已答字段不再作为待答重复追问'); assert.match(textOf(root), /已回答草稿 · 1/); assert.match(textOf(root), /平台问题的真实回答，待人工确认写入。/)
  buttons(root, /^纠正此回答$/)[0].props.onClick(); await nextTick()
  introField = fieldsets(root)[0]; assert.ok(introField, '纠正回答回到服务端映射阶段并显示原草稿答案'); assert.equal(nodes(introField).find(item => item.tag === 'textarea').props.value, '平台问题的真实回答，待人工确认写入。')
  buttons(root, /^撤销草稿回答$/)[0].props.onClick(); await nextTick()
  assert.equal(emitted.at(-1) === null || !Object.hasOwn(emitted.at(-1).answers || {}, intro), true, '撤销后清除草稿回答或发送 null 清除元数据'); introField = fieldsets(root)[0]; assert.ok(introField, '撤销后同一服务端问题重新列为待答')
  buttons(introField, /^稍后补$/)[0].props.onClick(); await nextTick()
  assert.equal(fieldsets(root).length, 0, '暂缓字段不重复问'); assert.equal(emitted.at(-1).deferred[intro].reason, 'later'); assert.match(textOf(root), /暂缓与不清楚 · 1/)
  buttons(root, /^恢复作答$/)[0].props.onClick(); await nextTick()
  assert.equal(fieldsets(root).length, 1, '恢复暂缓后服务端原问题重新待答'); assert.equal(emitted.at(-1), null); assert.equal(emitted.at(-1)?.answers, undefined)
  assert.deepEqual(applied, []); assert.equal(refreshed, 0)
  assert.equal(calls.every(call => call.method === 'POST' && call.url.endsWith('/guidance/turn')), true, '没有写任务/调用模型/回退本地计划请求')
})

test('已答/有效暂缓来自平台 guidance 草稿：只显示服务端未重复的问题与分区计数，仍可纠正/恢复；服务端空计划不报全部完成', async t => {
  const Panel = await loadInterview(), renderer = makeRenderer(), root = hostNode('main')
  const expected = { taskId: 'task-plan', objectIndex: 0, sheetIndex: 0, guides }
  let state = emptyGuidanceState(expected, 2)
  state = recordGuidanceAnswer(state, guides, {}, object, '某市教务平台'); state = deferGuidanceQuestion(state, guides, {}, intro, 'later')
  const answered = q(object, { questionId: 'qa-object', stage: 0, stageLabel: stages[0], prompt: '服务端已回答：系统正式名称', reason: 'answered', reasonMessage: '平台：已答。', priority: 0, state: 'answered', answered: true })
  const deferred = q(intro, { questionId: 'qd-intro', stage: 3, stageLabel: stages[3], prompt: '服务端已暂缓：业务介绍', reason: 'deferred', reasonMessage: '平台：暂缓。', priority: 0, state: 'deferred', answered: false, deferred: true })
  const plan = planOf([q(cloud, { stage: 2, stageLabel: stages[2], priority: 3, required: false, reason: 'optional_missing', prompt: '服务端仅剩可选问题：是否上云？' })], [answered], [deferred])
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json(plan) })
  renderer.render(h(Panel, { guides, values: {}, batch: newBatch(), taskId: 'task-plan', guidanceRaw: JSON.stringify(state), prepare: async () => target, onGuidance: () => {}, onApply: () => {} }), root)
  await settle()
  assert.equal(calls.length, 1); assert.deepEqual(JSON.parse(calls[0].body), { expectedRevision: 7, objectIndex: 0 })
  let text = textOf(root)
  assert.match(text, /适用 3 项 · 待答 1（紧急 0 \/ 必答 0 \/ 可选 1）· 已回答 1 · 暂缓 1/)
  assert.equal(fieldsets(root).length, 1); assert.match(textOf(fieldsets(root)[0]), /服务端仅剩可选问题：是否上云？/); assert.match(textOf(fieldsets(root)[0]), /平台说明：请补充必答信息。/)
  assert.doesNotMatch(text, /服务端问题：form_t2_01_system_name|服务端问题：form_t2_04_business_description|服务端问题：form_t1_01_unit_name/)
  assert.match(text, /已回答草稿 · 1/); assert.match(text, /服务端已回答：系统正式名称/); assert.match(text, /某市教务平台/); assert.match(text, /纠正此回答/)
  assert.match(text, /暂缓与不清楚 · 1/); assert.match(text, /服务端已暂缓：业务介绍/); assert.match(text, /稍后补/); assert.match(text, /恢复作答/)
  assert.doesNotMatch(text, /请用自己的话介绍一下|这个系统或定级对象的正式全称是什么|哪家单位承担备案责任/)
  // 切到服务端映射的暂缓阶段不会重复显示已暂缓问题；恢复后才重新列为待答。
  buttons(root, /^4 承载数据$/)[0].props.onClick(); await settle(2); assert.equal(fieldsets(root).length, 0); assert.match(textOf(root), /当前阶段没有待答问题，可继续下一阶段.*不代表全部完成或通过/)
  buttons(root, /^恢复作答$/)[0].props.onClick(); await nextTick(); await settle(2); assert.ok(fieldsets(root).length >= 1, '恢复暂缓后该题重新待答'); assert.equal(calls.length, 1)
  // 服务端返回空计划（例如条件不适用/无可访谈字段）：明确没有待答，不宣称全部完成或通过；绝不补本地问题。
  const emptyRoot = hostNode('main'); t.mock.method(globalThis, 'fetch', async () => Response.json(planOf([], [], [])))
  renderer.render(h(Panel, { guides, values: {}, batch: newBatch(), taskId: 'task-plan', prepare: async () => target, onGuidance: () => {}, onApply: () => {} }), emptyRoot); await settle()
  text = textOf(emptyRoot); assert.equal(fieldsets(emptyRoot).length, 0); assert.match(text, /待答 0（紧急 0 \/ 必答 0 \/ 可选 0）· 已回答 0 · 暂缓 0/)
  assert.match(text, /当前没有待答问题。平台计划未返回待答项.*这不代表全部完成、通过或备案已完成/)
  assert.match(text, /这不代表全部完成、通过或备案已完成/)
  assert.doesNotMatch(text, /请用自己的话介绍一下|哪家单位承担备案责任|服务端阶段0：/)
})

test('保存闸门冲突不发计划请求；助手不可用/资源版本不一致清楚报错不本地回退，手动重试成功或转刷新资源版本', async t => {
  const Panel = await loadInterview(), renderer = makeRenderer(), root = hostNode('main')
  let prepared = 0, fetched = 0, refreshed = 0; const emitted = []
  let prepareError = new CheckBlockedError('当前任务存在版本冲突，尚未保存，未启动引导计划。', 'conflict')
  t.mock.method(globalThis, 'fetch', async (url, init) => { fetched++; return Response.json(firstPlan()) })
  renderer.render(h(Panel, { guides, values: {}, batch: newBatch(), taskId: 'task-plan', prepare: async () => { prepared++; if (prepareError) throw prepareError; return target },
    onGuidance: state => emitted.push(state), onApply: () => {}, onRefreshResource: () => { refreshed++ } }), root); await settle()
  let text = textOf(root); assert.equal(prepared, 1); assert.equal(fetched, 0); assert.equal(fieldsets(root).length, 0)
  assert.match(text, /当前任务存在版本冲突，尚未保存，未启动引导计划。/); assert.match(text, /重试获取平台引导计划/); assert.doesNotMatch(text, /请用自己的话介绍一下|服务端阶段0：/)
  buttons(root, /^重试获取平台引导计划$/)[0].props.onClick(); await settle(); assert.equal(prepared, 2); assert.equal(fetched, 0, '保存前置仍失败不请求计划')
  // 保存恢复后，同组件手动重试成功才发布服务端计划。
  prepareError = null; buttons(root, /^重试获取平台引导计划$/)[0].props.onClick(); await settle(); assert.equal(prepared, 3); assert.equal(fetched, 1); assert.equal(fieldsets(root).length, 1); assert.match(textOf(root), /服务端阶段0：请说明谁用系统办理什么业务？/)
  // 新上下文返回资源版本不一致：不展示旧计划/本地问题，提供刷新资源版本入口。
  let mode = 'mismatch'; const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method }); if (mode === 'mismatch') return Response.json({ code: 'resource_version_mismatch', message: '填报资源版本已更新' }, { status: 409 }); if (mode === 'unavailable') return Response.json({ code: 'assistant_unavailable', message: '助手不可用' }, { status: 503 }); return Response.json(firstPlan()) })
  const other = hostNode('main'); let otherPrepare = 0, otherRefreshed = 0
  renderer.render(h(Panel, { guides, values: {}, batch: newBatch(), taskId: 'task-plan', prepare: async () => { otherPrepare++; return target }, onGuidance: () => {}, onApply: () => {}, onRefreshResource: () => { otherRefreshed++ } }), other); await settle()
  text = textOf(other); assert.equal(otherPrepare, 1); assert.equal(fieldsets(other).length, 0); assert.doesNotMatch(text, /请用自己的话介绍一下|服务端阶段0：|哪家单位承担备案责任/)
  assert.match(text, /任务资源版本已变化.*旧计划仍属于旧资源版本.*点击「刷新任务资源版本」.*不会自动刷新、降级或改用本机问题/)
  assert.ok(buttons(other, /^重试获取平台引导计划$/)[0]); buttons(other, /^刷新任务资源版本$/)[0].props.onClick(); assert.equal(otherRefreshed, 1); assert.equal(calls.length, 1)
  mode = 'unavailable'; buttons(other, /^重试获取平台引导计划$/)[0].props.onClick(); await settle()
  text = textOf(other); assert.equal(calls.length, 2); assert.equal(fieldsets(other).length, 0); assert.match(text, /访谈引导助手暂未配置或不可用.*不会用本机问题列表冒充服务端结果或调用模型/)
  assert.equal(buttons(other, /^刷新任务资源版本$/).length, 0, '助手不可用只提示重试，不误报资源版本问题'); assert.ok(buttons(other, /^重试获取平台引导计划$/)[0])
  mode = 'ok'; buttons(other, /^重试获取平台引导计划$/)[0].props.onClick(); await settle()
  assert.equal(calls.length, 3); assert.equal(fieldsets(other).length, 1); assert.match(textOf(other), /服务端阶段0：请说明谁用系统办理什么业务？/); assert.equal(otherRefreshed, 1)
  assert.equal(calls.every(call => call.method === 'POST' && call.url.endsWith('/guidance/turn')), true, '仅只读计划请求，无写任务/模型调用')
})
