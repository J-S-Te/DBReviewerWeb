import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { ApiError } from '../src/lib/api.ts'
import { CheckBlockedError } from '../src/operator/assistant/platformChecks.ts'
import { stages } from '../src/operator/assistant/interview.ts'
import {
  GUIDANCE_TURN_CONTRACT, GuidancePlanContractError, PlatformGuidanceController, guidancePlanFailure, mapGuidancePrompts,
  requestGuidanceTurn, validateGuidanceTurn,
} from '../src/operator/assistant/platformGuidance.ts'

const intro = 'form_t2_04_business_description', object = 'form_t2_01_system_name', unit = 'form_t1_01_unit_name', cloud = 'form_t4_cloud_used', impact = 'report_information_damage'
const guides = [
  { fieldId: unit, docType: 'filing_form', section: '表一 单位名称', required: true, validatorRule: { type: 'text' }, howToFill: '按证照填写', fact: 'unit' },
  { fieldId: intro, docType: 'filing_form', section: '表二 业务描述', required: true, validatorRule: { type: 'text' }, howToFill: '说明实际业务' },
  { fieldId: object, docType: 'filing_form', section: '表二 系统名称', required: true, validatorRule: { type: 'text' }, howToFill: '填写正式全称', fact: 'object' },
  { fieldId: cloud, docType: 'filing_form', section: '表四 是否上云', required: false, validatorRule: { type: 'select', options: ['是', '否'] }, howToFill: '按实际选择' },
  { fieldId: impact, docType: 'grading_report', section: '报告 影响分析', required: false, validatorRule: { type: 'text' }, howToFill: '说明实际影响' },
]
const target = { taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', extraSheets: 0 }
function q(fieldId, overrides = {}) {
  const defaults = { questionId: 'q-' + fieldId, fieldId, stage: 0, stageLabel: stages[0], section: guides.find(item => item.fieldId === fieldId)?.section || fieldId,
    prompt: '平台问题：' + fieldId, reason: 'required_missing', reasonMessage: '平台说明：请补充必答信息。', priority: 2, required: true, state: 'pending', answered: false, deferred: false }
  return { ...defaults, ...overrides }
}
function planOf(questions = [q(intro)], answered = [], deferred = [], overrides = {}) {
  return { taskId: 'task-1', revision: 5, objectIndex: 1, contractVersion: GUIDANCE_TURN_CONTRACT, guideVersion: 'guides-2026-12', guidanceVersion: 'plan-v1', resourceVersion: 'rv-1',
    questions, answered, deferred, counts: { applicable: questions.length + answered.length + deferred.length, pending: questions.length, answered: answered.length, deferred: deferred.length,
      urgent: questions.filter(item => item.priority === 1).length, required: questions.filter(item => item.priority === 2).length, optional: questions.filter(item => item.priority === 3).length }, ...overrides }
}

test('引导计划严格校验 exact只读schema、修订/对象/资源绑定、stage整数、原因/优先级/状态、全局唯一与counts/顺序', () => {
  const urgent = q(object, { stage: 2, stageLabel: stages[2], reason: 'answer_changed', priority: 1, prompt: '服务端阶段映射：请确认正式全称', options: ['甲', '乙'] })
  const optional = q(cloud, { stage: 1, stageLabel: stages[1], reason: 'optional_missing', priority: 3, required: false, options: ['是', '否'], codes: ['1', '2'], factKey: 'cloud' })
  const answered = q(object, { questionId: 'qa', stage: 0, stageLabel: stages[0], reason: 'answered', priority: 0, state: 'answered', answered: true, deferred: false, factKey: undefined })
  const deferred = q(intro, { questionId: 'qd', stage: 0, stageLabel: stages[0], reason: 'deferred', priority: 0, state: 'deferred', answered: false, deferred: true, section: '' })
  // 未排序的 pending 拒绝，单独构造按优先级排列的成功计划。
  const sorted = planOf([urgent, q(intro), optional], [q(unit, { questionId: 'qa', reason: 'answered', priority: 0, state: 'answered', answered: true })], [q(impact, { questionId: 'qd', stage: 4, stageLabel: stages[4], reason: 'deferred', priority: 0, state: 'deferred', answered: false, deferred: true })])
  const verified = validateGuidanceTurn(sorted, target, guides)
  assert.equal(verified.contractVersion, 'guidance-turn.v1'); assert.equal(verified.taskId, 'task-1'); assert.equal(verified.revision, 5); assert.equal(verified.objectIndex, 1); assert.equal(verified.resourceVersion, 'rv-1')
  assert.deepEqual(verified.questions.map(item => item.priority), [1, 2, 3]); assert.equal(verified.questions[0].prompt, '服务端阶段映射：请确认正式全称'); assert.equal(verified.questions[0].stage, 2)
  assert.deepEqual(verified.counts, { applicable: 5, pending: 3, answered: 1, deferred: 1, urgent: 1, required: 1, optional: 1 }); assert.equal(verified.answered[0].state, 'answered'); assert.equal(verified.deferred[0].reason, 'deferred')
  const empty = validateGuidanceTurn(planOf([], [], []), target, guides)
  assert.deepEqual(empty.questions, []); assert.equal(empty.counts.applicable, 0); assert.equal('nextCursor' in empty, false)
  assert.equal(validateGuidanceTurn(planOf([q(intro, { section: '' })]), target, guides).questions[0].section, '', '后端允许空section文本时不误拒')
  const bad = [
    planOf([], [], [], { state: {} }), planOf([], [], [], { guidanceState: {} }), planOf([], [], [], { passed: true }), planOf([], [], [], { nextCursor: 'x' }),
    planOf([], [], [], { taskId: 'other' }), planOf([], [], [], { revision: 4 }), planOf([], [], [], { objectIndex: 0 }), planOf([], [], [], { resourceVersion: 'rv-old' }),
    planOf([], [], [], { contractVersion: 'guidance-turn.v2' }), planOf([], [], [], { guideVersion: '' }), planOf([], [], [], { guidanceVersion: '' }),
    planOf([q(intro, { stage: 5 })]), planOf([q(intro, { stage: -1 })]), planOf([q(intro, { stage: '0' })]), planOf([q(intro, { stage: 0.5 })]),
    planOf([q('unknown_field')]), planOf([q(intro, { state: 'answered' })]), planOf([q(intro, { answered: true })]), planOf([q(intro, { priority: 1 })]),
    planOf([q(intro, { reason: 'optional_missing', priority: 2 })]), planOf([q(intro, { reason: 'answered', priority: 2 })]), planOf([q(intro, { reason: 'unknown' })]),
    planOf([q(intro, { options: ['valid', ''] })]), planOf([q(intro, { options: ['x', 1] })]), planOf([q(intro, { codes: [1] })]), planOf([q(intro, { required: 'yes' })]),
    planOf([q(intro), q(object, { questionId: 'q-' + intro })]), planOf([q(intro), q(intro, { questionId: 'duplicate-field' })]),
    planOf([q(intro), q(object)], [], [], { counts: { applicable: 2, pending: 2, answered: 0, deferred: 0, urgent: 0, required: 1, optional: 0 } }),
    planOf([q(intro), q(object)], [], [], { counts: { applicable: 3, pending: 2, answered: 0, deferred: 0, urgent: 0, required: 2, optional: 0 } }),
    planOf([q(intro, { priority: 3, reason: 'optional_missing' }), q(object)], [], []),
    planOf([], [q(object, { reason: 'answered', priority: 0, state: 'answered', answered: true })], [], { counts: { applicable: 1, pending: 0, answered: 1, deferred: 0, urgent: 1, required: 0, optional: 0 } }),
    planOf([], [], [q(intro, { reason: 'deferred', priority: 0, state: 'deferred', answered: false, deferred: true })], { counts: { applicable: 1, pending: 0, answered: 0, deferred: 1, urgent: 0, required: 0, optional: 0 }, extra: 1 }),
  ]
  for (const value of bad) assert.throws(() => validateGuidanceTurn(value, target, guides), GuidancePlanContractError)
})

test('服务端问题映射只使用返回的questions及fieldId+prompt+stage，不读取本地问题清单补齐或改阶段', () => {
  const serverOnly = q(object, { stage: 2, stageLabel: stages[2], prompt: '服务端映射：请填写正式系统全称', options: ['选项甲', '选项乙'] })
  const plan = validateGuidanceTurn(planOf([serverOnly]), target, guides)
  const rows = mapGuidancePrompts(plan, guides)
  assert.equal(rows.length, 1); assert.equal(rows[0].guide.fieldId, object); assert.equal(rows[0].stage, 2); assert.equal(rows[0].prompt, '服务端映射：请填写正式系统全称')
  assert.deepEqual(rows[0].guide.validatorRule.options, ['选项甲', '选项乙'], '选项以服务端计划为准'); assert.equal(rows[0].reasonMessage, '平台说明：请补充必答信息。'); assert.equal(rows[0].questionId, 'q-' + object)
  assert.equal(rows.some(row => row.guide.fieldId === intro || row.guide.fieldId === unit), false, '本地问题存在但服务端未返回时绝不补齐')
})

test('引导计划 POST 精确路径/两字段载荷/无query/无幂等号，只读重试无状态写入', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json(planOf([], [], [])) })
  await requestGuidanceTurn('task /1', { expectedRevision: 5, objectIndex: 1 })
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task%20%2F1/guidance/turn'); assert.equal(calls[0].method, 'POST'); assert.equal(calls[0].url.includes('?'), false)
  assert.deepEqual(JSON.parse(calls[0].body), { expectedRevision: 5, objectIndex: 1 })
})

function setup(overrides = {}) {
  const states = [], calls = { prepare: 0, post: [] }
  let requestImpl = overrides.request ?? (async () => overrides.response ?? planOf([q(intro)]))
  const controller = new PlatformGuidanceController({
    taskId: () => typeof overrides.taskId === 'function' ? overrides.taskId() : overrides.taskId ?? 'task-1', guides: () => overrides.guides ?? guides, onState: state => states.push(state),
    prepare: async () => { calls.prepare++; if (overrides.prepareError) throw overrides.prepareError; return typeof overrides.target === 'function' ? overrides.target() : overrides.target ?? target },
    requestTurn: async (taskId, input, signal) => { calls.post.push({ taskId, input: { ...input }, signal }); return await requestImpl(taskId, input, signal) },
  })
  return { controller, states, calls, setRequest(fn) { requestImpl = fn } }
}

test('控制器先保存闸门再请求；请求期间无旧计划，成功后才发布平台计划；失败零本地回退、零写值', async () => {
  let release; const s = setup({ request: () => new Promise(resolve => { release = () => resolve(planOf([q(intro)])) }) })
  const pending = s.controller.load()
  for (let i = 0; i < 5; i++) await Promise.resolve()
  assert.equal(s.calls.prepare, 1); assert.equal(s.calls.post.length, 1); assert.deepEqual(s.calls.post[0].input, { expectedRevision: 5, objectIndex: 1 }); assert.equal(s.calls.post[0].taskId, 'task-1')
  assert.equal(s.states.some(state => state.phase === 'preparing' && state.busy && !state.plan), true); assert.equal(s.states.some(state => state.phase === 'requesting' && state.busy && !state.plan), true)
  release(); const done = await pending; assert.ok(done); assert.equal(done.revision, 5); assert.equal(done.questions[0].fieldId, intro)
  assert.equal(s.states.at(-1).phase, 'ready'); assert.equal(s.states.at(-1).busy, false); assert.equal(s.states.at(-1).plan.guidanceVersion, 'plan-v1'); assert.equal(s.states.at(-1).error, '')
  s.setRequest(async () => { throw new ApiError(503, 'assistant_unavailable', '助手不可用') }); const before = s.states.at(-1).plan; const failed = await s.controller.load()
  assert.equal(failed, null); assert.equal(s.states.some(state => state.phase === 'requesting' && state.plan === undefined), true); assert.equal(s.states.at(-1).plan, undefined, '重新请求期间/失败不保留旧计划当当前'); assert.ok(before)
  assert.equal(s.states.at(-1).phase, 'error'); assert.equal(s.states.at(-1).errorKind, 'unavailable'); assert.equal(s.calls.post.length, 2)
  const noTask = setup({ taskId: '' }); assert.equal(await noTask.controller.load(), null); assert.equal(noTask.calls.prepare, 0); assert.equal(noTask.calls.post.length, 0)
})

test('保存前置冲突/失败不请求；修订冲突、资源不一致、助手不可用/失败/超时、存储、404、畸形响应均清楚报错且计划为空', async () => {
  for (const error of [new CheckBlockedError('当前任务存在版本冲突，未启动保存。', 'conflict'), new CheckBlockedError('保存失败，未继续。', 'save_failed')]) {
    const blocked = setup({ prepareError: error }); assert.equal(await blocked.controller.load(), null); assert.equal(blocked.calls.post.length, 0); assert.equal(blocked.calls.prepare, 1)
    assert.equal(blocked.states.at(-1).busy, false); assert.equal(blocked.states.at(-1).plan, undefined); assert.equal(blocked.states.at(-1).error, error.message); assert.equal(blocked.states.at(-1).phase, 'blocked')
  }
  const cases = [
    [new ApiError(409, 'revision_conflict', '冲突', { currentRevision: 6 }), 'conflict', /任务版本已变化（平台当前第 6 版）.*未取得平台引导计划.*不会沿用旧计划或自动重试/],
    [new ApiError(409, 'resource_version_mismatch', '旧资源'), 'resource_version', /任务资源版本已变化.*无法取得平台引导计划.*旧计划仍属于旧资源版本.*点击「刷新任务资源版本」.*不会自动刷新、降级或改用本机问题/],
    [new ApiError(503, 'assistant_unavailable', '不可用'), 'unavailable', /访谈引导助手暂未配置或不可用.*未取得服务端引导计划.*不会用本机问题列表冒充服务端结果或调用模型/],
    [new ApiError(502, 'assistant_failed', '协议'), 'failed', /返回无效或不合约的计划或上游异常.*响应整体未采用.*不会|不把错误响应当作平台问题计划/],
    [new ApiError(504, 'assistant_timeout', '超时'), 'timeout', /响应超时.*未取得服务端计划.*不会用本机问题列表冒充.*手动重试/],
    [new ApiError(503, 'storage_unavailable', '存储'), 'unavailable', /存储或加密读取暂不可用.*未取得服务端引导计划.*不把不可用当没有待答或全部完成/],
    [new ApiError(400, 'invalid_input', 'bad'), 'invalid', /未取得服务端计划、未修改任何字段/],
    [new ApiError(413, 'too_large', 'payload too large'), 'too_large', /超过平台 1 MiB 上限.*未取得服务端引导计划.*未截断正式值或访谈草稿.*未写入或修改任何字段.*精简.*手动重试.*不会用本机问题列表冒充/],
    [new ApiError(404, 'not_found', 'missing'), 'not_found', /不存在、已失效.*或平台尚未提供引导计划接口.*不会回退使用本机问题冒充/],
    [new ApiError(401, 'authentication_required', 'auth'), 'auth', /登录状态已失效.*不使用本机旧计划冒充/],
    [new ApiError(403, 'permission_denied', 'denied'), 'permission', /无权获取.*不会回退使用本机列表/],
    [new ApiError(429, 'rate_limited', 'busy'), 'unavailable', /引导服务正忙.*不把繁忙当作没有待答或全部完成/],
    [new TypeError('network'), 'unavailable', /无法连接平台.*不会用本机问题列表冒充.*不会自动重试或修改字段/],
    [new GuidancePlanContractError('平台引导计划格式无效：counts 不一致'), 'failed', /未取得可信的平台引导计划.*不会用本机问题列表冒充或补全服务端问题/],
  ]
  for (const [error, kind, pattern] of cases) {
    const s = setup({ request: async () => { throw error } }); assert.equal(await s.controller.load(), null); const state = s.states.at(-1)
    assert.equal(state.errorKind, kind); assert.equal(state.plan, undefined); assert.equal(state.busy, false); assert.match(state.error, pattern); assert.equal(s.calls.post.length, 1); assert.equal(s.states.some(item => item.plan), false)
  }
  assert.equal(guidancePlanFailure(new ApiError(409, 'resource_version_mismatch', 'x')).kind, 'resource_version')
})

test('任务/对象切换会中止旧计划请求，迟到响应不能覆盖新上下文；新计划失败也不保留旧任务问题', async () => {
  let currentTask = 'task-old'; const pending = []
  const s = setup({ taskId: () => currentTask, target: () => ({ ...target, taskId: currentTask }), request: (taskId, input, signal) => new Promise((resolve, reject) => {
    pending.push({ taskId, resolve }); signal?.addEventListener('abort', () => reject(Object.assign(new Error('aborted'), { name: 'AbortError' })))
  }) })
  const oldResult = s.controller.load(); for (let i = 0; i < 5; i++) await Promise.resolve()
  currentTask = 'task-new'; const newResult = s.controller.load(); for (let i = 0; i < 5; i++) await Promise.resolve()
  assert.equal(pending.length, 2); assert.equal(pending[0].taskId, 'task-old'); assert.equal(pending[1].taskId, 'task-new'); assert.equal(pending[0].resolve && s.calls.post[0].signal.aborted, true)
  const newPlan = planOf([q(object)], [], [], { taskId: 'task-new' }); pending[1].resolve(newPlan); const loaded = await newResult; assert.equal(loaded.taskId, 'task-new'); assert.equal(loaded.questions[0].fieldId, object)
  pending[0].resolve(planOf([q(intro)])); await oldResult; assert.equal(s.states.at(-1).plan.taskId, 'task-new'); assert.equal(s.states.at(-1).plan.questions[0].fieldId, object)
  currentTask = 'task-failed'; s.setRequest(async () => { throw new ApiError(503, 'assistant_unavailable', '不可用') }); await s.controller.load(); assert.equal(s.states.at(-1).plan, undefined, '新上下文失败不保留旧任务计划')
})

test('Interview/Workbench接线：平台任务由只读端点驱动、先走保存闸门、错误不本地补齐，仍沿用 guidance 草稿保存与资源刷新入口', () => {
  const view = readFileSync(new URL('../src/operator/assistant/Interview.vue', import.meta.url), 'utf8')
  const workbench = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
  const client = readFileSync(new URL('../src/operator/assistant/platformGuidance.ts', import.meta.url), 'utf8')
  assert.match(view, /new PlatformGuidanceController\(\{[\s\S]*?taskId: \(\) => props\.taskId \|\| ''[\s\S]*?prepare: async \(\) => \{[\s\S]*?props\.prepare\(\)/)
  assert.match(view, /watch\(\[\(\) => props\.taskId, \(\) => props\.batch\.selected, \(\) => current\.value\?\.current\], loadPlan, \{ immediate: true \}\)/)
  assert.match(view, /platformMode\.value\s*\?\s*serverRows\.value\.filter\(row => row\.stage === step\.value && !activeAnsweredIds\.value\.has/)
  assert.match(view, /: localView\.value\.pending\.filter\(row => row\.stage === step\.value\)/)
  assert.match(view, /mapGuidanceQuestion\(question, props\.guides\)/); assert.match(view, /\[\.\.\.plan\.value\.questions, \.\.\.plan\.value\.answered, \.\.\.plan\.value\.deferred\]\.flatMap/)
  assert.match(view, /v-if="platformMode && planReady && plan"/); assert.match(view, /待答 \{\{ plan\.counts\.pending \}\}/)
  assert.match(view, /当前没有待答问题。平台计划未返回待答项.*这不代表全部完成、通过或备案已完成/)
  assert.match(view, /当前阶段没有待答问题，可继续下一阶段.*不代表全部完成或通过/)
  assert.match(view, /重试获取平台引导计划/); assert.match(view, /emit\('refreshResource'\)/)
  assert.match(view, /未取得平台计划前不展示本机问题列表，也不会静默回退或用本地问题补齐/)
  assert.match(view, /recordGuidanceAnswer\(state\.value, props\.guides, props\.values, id, value, source\)/); assert.match(view, /emitGuidance\(\)/)
  assert.match(workbench, /:task-id="activeTask\?\.id \|\| ''" :guidance-raw="currentGuidanceRaw" :prepare="platformCheckTarget"/)
  assert.match(workbench, /@guidance="saveGuidanceState" @apply="mergeFields" @locate="jump" @refresh-resource="refreshResourceVersion"/)
  assert.match(workbench, /target\.guidanceState = checked\.state/); assert.match(workbench, /save\('更新访谈草稿', 'web-guidance'\)/)
  assert.match(client, /TASKS \+ '\/' \+ encodeURIComponent\(taskId\) \+ '\/guidance\/turn'/)
  assert.match(client, /method: 'POST', apiRoot: ROOT, body: input, signal/); assert.doesNotMatch(client, /operationId/)
  assert.doesNotMatch(client, /savePlatformTask|restoreAndLoadTask|createPlatformTask|requestGuidanceTurn\([^)]*questions|assistantRequest|\/generate|modelName/)
})