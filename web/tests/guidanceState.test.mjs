import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import {
  GUIDANCE_STATE_KEY, decodeGuidanceState, emptyGuidanceState, guideSignature, validateGuidanceState,
} from '../src/operator/assistant/guidanceState.ts'
import {
  adoptedGuidanceState, answerBasis, clearGuidanceAnswer, deferGuidanceQuestion, interviewGuidanceView,
  recordGuidanceAnswer, restoreGuidanceQuestion, reviewInterview, setGuidanceStep,
} from '../src/operator/assistant/interview.ts'

const intro = 'form_t2_04_business_description', object = 'form_t2_01_system_name', title = 'report_title_name'
const summary = 'report_summary_name', unit = 'form_t1_01_unit_name', signature = 'report_sign_unit'
const cloud = 'form_t4_cloud_used', deployment = 'form_t4_cloud_deployment'
const guides = [
  { fieldId: unit, section: '表一 单位名称', docType: 'filing_form', fact: 'unit', contextFields: [signature] },
  { fieldId: object, section: '系统名称', docType: 'filing_form', fact: 'object', contextFields: [title, summary] },
  { fieldId: intro, section: '业务介绍', docType: 'filing_form', howToFill: '说明业务用途', contextFields: [object] },
  { fieldId: cloud, section: '是否上云', docType: 'filing_form', validatorRule: { type: 'select', options: ['是', '否'], codes: ['1', '2'] } },
  { fieldId: deployment, section: '云部署方式', docType: 'grading_report', validatorRule: { type: 'select', options: ['私有云', '公有云'] }, showWhen: { fieldId: cloud, option: '是' } },
  { fieldId: title, section: '报告标题', docType: 'grading_report', fact: 'object', contextFields: [object, summary] },
  { fieldId: summary, section: '报告汇总名称', docType: 'grading_report', fact: 'object', contextFields: [object, title] },
  { fieldId: signature, section: '报告落款单位', docType: 'grading_report', fact: 'unit', contextFields: [unit] },
].map(item => ({ validatorRule: { type: 'text' }, howToFill: '按实际填写', ...item }))
const expected = { taskId: 'task-1', objectIndex: 0, sheetIndex: 0, guides }

test('GuidanceState v1 往返保留未确认答案、来源、依据、暂缓与当前步骤，不写正式字段', () => {
  let state = emptyGuidanceState(expected)
  const values = { [object]: '原平台', [title]: '新平台', [cloud]: '1' }
  state = recordGuidanceAnswer(state, guides, values, object, '新平台', title)
  state = recordGuidanceAnswer(state, guides, values, intro, '业主在小程序办理报修和缴费。')
  state = deferGuidanceQuestion(state, guides, values, deployment, 'later')
  state = setGuidanceStep(state, 2)
  const raw = JSON.stringify(state)
  assert.equal(JSON.parse(raw).version, 1)
  assert.equal(raw.includes(GUIDANCE_STATE_KEY), false, '元数据内部不需要嵌套自身键名')
  assert.equal(values[intro], undefined, '未确认访谈答案不写正式字段')
  assert.equal(values[object], '原平台')
  const decoded = decodeGuidanceState(raw, { ...expected, guides: structuredClone(guides) })
  assert.equal(decoded.issue, undefined)
  assert.deepEqual(decoded.state, state)
  assert.equal(decoded.state.answers[intro], '业主在小程序办理报修和缴费。')
  assert.equal(decoded.state.sources[object], title)
  assert.equal(decoded.state.deferred[deployment].reason, 'later')
  assert.equal(decoded.state.basis[intro], answerBasis(guides, values, state.answers, state.sources, intro))
  assert.equal(decoded.state.step, 2)
})

test('损坏、未知版本、错任务/对象/表六/引导均安全忽略并给原因，不抛出也不自动采用', () => {
  const base = emptyGuidanceState(expected)
  const check = (raw, context = expected) => decodeGuidanceState(raw, context)
  assert.match(check('{broken').issue, /损坏.*已忽略/)
  assert.match(check(JSON.stringify({ ...base, version: 2 })).issue, /版本不受支持/)
  assert.match(check(JSON.stringify({ ...base, taskId: 'task-other' })).issue, /其他任务/)
  assert.match(check(JSON.stringify({ ...base, objectIndex: 1 })).issue, /其他定级对象或对象顺序已变化/)
  const wrongSheet = check(JSON.stringify({ ...base, sheetIndex: 1 }))
  assert.equal(wrongSheet.issueCode, 'sheet')
  assert.equal(wrongSheet.state, undefined)
  assert.ok(check(JSON.stringify({ ...base, sheetIndex: 1 }), { ...expected, sheetIndex: 1 }).state, '切回原表六可恢复原草稿')
  const changedGuides = structuredClone(guides)
  changedGuides.find(item => item.fieldId === cloud).validatorRule.options = ['是', '否', '其他']
  assert.notEqual(guideSignature(changedGuides), guideSignature(guides))
  assert.match(check(JSON.stringify(base), { ...expected, guides: changedGuides }).issue, /引导或选项规则已变化/)
  assert.match(check(JSON.stringify({ ...base, answers: 'bad' })).issue, /结构不完整或步骤无效/)
  assert.match(check(JSON.stringify({ ...base, step: 99 })).issue, /步骤无效/)
  const withAnswer = recordGuidanceAnswer(base, guides, {}, intro, '草稿')
  assert.match(check(JSON.stringify({ ...withAnswer, basis: {} })).issue, /内容已损坏或含无法识别的字段/)
  assert.match(check(JSON.stringify({ ...withAnswer, sources: { [intro]: 123 } })).issue, /内容已损坏/)
  assert.match(check(JSON.stringify({ ...withAnswer, answers: { ...withAnswer.answers, unknown_guide: 'x' }, sources: { ...withAnswer.sources, unknown_guide: '' }, basis: { ...withAnswer.basis, unknown_guide: 'x' } })).issue, /内容已损坏/)
  assert.match(check(JSON.stringify({ ...base, deferred: { [intro]: { reason: 'whenever', basis: 'x' } } })).issue, /内容已损坏/)
  assert.deepEqual(check(undefined), {})
})

test('草稿按任务、对象索引、表六与引导签名隔离；不同对象即使共享指引也不能互套', () => {
  const values = {}
  let first = emptyGuidanceState(expected)
  first = recordGuidanceAnswer(first, guides, values, intro, '对象一的草稿')
  const secondExpected = { ...expected, objectIndex: 1 }
  let second = emptyGuidanceState(secondExpected)
  second = recordGuidanceAnswer(second, guides, values, intro, '对象二的草稿')
  assert.equal(decodeGuidanceState(JSON.stringify(first), expected).state.answers[intro], '对象一的草稿')
  assert.equal(decodeGuidanceState(JSON.stringify(second), secondExpected).state.answers[intro], '对象二的草稿')
  assert.equal(validateGuidanceState(second, expected).issueCode, 'object')
  assert.equal(validateGuidanceState(first, { ...expected, taskId: 'task-2' }).issueCode, 'task')
  const sheetExpected = { ...expected, sheetIndex: 1 }
  let sheetDraft = emptyGuidanceState(sheetExpected)
  sheetDraft = recordGuidanceAnswer(sheetDraft, guides, values, intro, '表六2草稿')
  assert.equal(validateGuidanceState(sheetDraft, expected).issueCode, 'sheet')
  assert.equal(validateGuidanceState(first, secondExpected).issueCode, 'object')
})

test('稍后补与暂不清楚不重复追问，可恢复；正式值变化使其失效并重新列为待答', () => {
  let state = emptyGuidanceState(expected)
  const values = { [cloud]: '1' }
  assert.ok(interviewGuidanceView(guides, values, state).pending.some(item => item.guide.fieldId === deployment))
  state = deferGuidanceQuestion(state, guides, values, deployment, 'later')
  state = deferGuidanceQuestion(state, guides, values, intro, 'unclear')
  let view = interviewGuidanceView(guides, values, state)
  assert.equal(view.pending.some(item => item.guide.fieldId === deployment), false)
  assert.equal(view.deferred.find(item => item.id === deployment).reason, 'later')
  assert.equal(view.deferred.find(item => item.id === intro).reason, 'unclear')
  assert.equal(view.deferred.every(item => item.active), true)
  state = restoreGuidanceQuestion(state, deployment)
  view = interviewGuidanceView(guides, values, state)
  assert.ok(view.pending.some(item => item.guide.fieldId === deployment))
  assert.equal(view.deferred.some(item => item.id === deployment), false)
  // intro 暂缓依据含当前正式值；正式字段在其他表单或设备被填写后，旧暂缓失效并重新待答。
  view = interviewGuidanceView(guides, { ...values, [intro]: '已在正式表单填写' }, state)
  assert.ok(view.pending.some(item => item.guide.fieldId === intro))
  assert.equal(view.deferred.find(item => item.id === intro).active, false)
  // 云回答从“是”变为“否”后部署问题不适用，既不追问也不丢失原暂缓记录。
  const noDeploy = deferGuidanceQuestion(emptyGuidanceState(expected), guides, { [cloud]: '1' }, deployment, 'later')
  assert.equal(interviewGuidanceView(guides, { [cloud]: '2' }, noDeploy).pending.some(item => item.guide.fieldId === deployment), false)
  assert.equal(interviewGuidanceView(guides, { [cloud]: '1' }, noDeploy).deferred[0].active, true)
})

test('已回答且答案/依据未变不重复作为待答，仍可查看纠正；依据或正式值变化才重新待答', () => {
  let state = emptyGuidanceState(expected)
  const values = {}
  state = recordGuidanceAnswer(state, guides, values, intro, '业主通过小程序报修，不涉及缴费。')
  let view = interviewGuidanceView(guides, values, state)
  assert.equal(view.pending.some(item => item.guide.fieldId === intro), false, '主动回答后不再列为待答')
  assert.equal(view.answered.find(item => item.id === intro).active, true)
  assert.equal(view.answered.find(item => item.id === intro).needsReview, false)
  // 与问题无关的正式值变化不会使回答失效。
  assert.equal(interviewGuidanceView(guides, { [title]: '其他变化' }, state).answered.find(item => item.id === intro).active, true)
  // 同一问题的正式值变化：旧草稿仅作为待复查提示，不自动当已采纳。
  view = interviewGuidanceView(guides, { [intro]: '正式表单已改写的介绍' }, state)
  const pending = view.pending.find(item => item.guide.fieldId === intro)
  assert.ok(pending)
  assert.equal(pending.stale, true)
  assert.equal(pending.prior, '业主通过小程序报修，不涉及缴费。')
  assert.equal(view.answered.find(item => item.id === intro).needsReview, true)
  // 依据回到原值后恢复为已回答，不重复追问。
  assert.equal(interviewGuidanceView(guides, {}, state).pending.some(item => item.guide.fieldId === intro), false)
  // 显式撤销草稿回答后回到待答。
  const cleared = clearGuidanceAnswer(state, intro)
  assert.ok(interviewGuidanceView(guides, values, cleared).pending.some(item => item.guide.fieldId === intro))
})

test('人工采纳后完整采纳的回答清除；部分采纳只保留未写部分并更新依据，不重复写已正式字段', () => {
  const values = { [object]: '原平台', [title]: '新平台', [summary]: '旧摘要' }
  let state = recordGuidanceAnswer(emptyGuidanceState(expected), guides, values, object, '新平台')
  const rows = reviewInterview(guides, values, state.answers, state.sources)
  assert.deepEqual(rows.map(row => row.id).sort(), [object, summary].sort())
  // 只采纳摘要栏：本题仍有主栏差异，保留草稿但更新依据，不再以旧依据重复提问。
  const partial = adoptedGuidanceState(state, guides, values, [summary], { [summary]: '新平台' })
  assert.equal(partial.answers[object], '新平台')
  const afterPartialValues = { ...values, [summary]: '新平台' }
  const partialView = interviewGuidanceView(guides, afterPartialValues, partial)
  assert.equal(partialView.pending.some(item => item.guide.fieldId === object), false)
  assert.deepEqual(reviewInterview(guides, afterPartialValues, partial.answers, partial.sources).map(row => row.id), [object], '摘要已跳过，不重复写入')
  // 再采纳主栏：本次仅剩差异 object 且已全选，回答从草稿清除。
  const full = adoptedGuidanceState(partial, guides, afterPartialValues, [object], { [object]: '新平台' })
  assert.equal(full.answers[object], undefined)
  assert.equal(full.sources[object], undefined)
  assert.equal(full.basis[object], undefined)
  assert.equal(full.answers[object], undefined)
  assert.equal(full.adopted[object], '新平台', '仅保留已确认正式值标记，不保留未确认草稿')
  const afterAll = { ...afterPartialValues, [object]: '新平台' }
  assert.equal(interviewGuidanceView(guides, afterAll, full).pending.some(item => item.guide.fieldId === object), false)
  const adoptedEntry = interviewGuidanceView(guides, afterAll, full).answered.find(item => item.id === object)
  assert.equal(adoptedEntry.adopted, true)
  assert.equal(adoptedEntry.answer, '新平台')
  // 单栏文本回答完整采纳后同样清除。
  let introState = recordGuidanceAnswer(emptyGuidanceState(expected), guides, {}, intro, '草稿介绍')
  introState = adoptedGuidanceState(introState, guides, {}, [intro], { [intro]: '草稿介绍' })
  assert.deepEqual(introState.answers, {})
  assert.equal(introState.adopted[intro], '草稿介绍')
})

test('工作台把访谈草稿仅作为当前任务/对象/表六元数据经既有 save 防抖保存，并在删表六/对象移动时隔离', () => {
  const workbench = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
  const tasks = readFileSync(new URL('../src/operator/assistant/platformTasks.ts', import.meta.url), 'utf8')
  assert.match(workbench, /:task-id="activeTask\?\.id \|\| ''" :guidance-raw="currentGuidanceRaw"/)
  assert.match(workbench, /@guidance="saveGuidanceState" @apply="mergeFields"/)
  assert.match(workbench, /validateGuidanceState\(next, \{ taskId: activeTask\.value\.id, objectIndex: index,/)
  assert.match(workbench, /sheetIndex: target\.current, guides: guides\.value/)
  assert.match(workbench, /target\.guidanceState = checked\.state/)
  assert.match(workbench, /delete target\.guidanceRaw/)
  assert.match(workbench, /save\('更新访谈草稿', 'web-guidance'\)/)
  assert.match(workbench, /save\('清除访谈草稿', 'web-guidance'\)/)
  const handler = workbench.slice(workbench.indexOf('function saveGuidanceState('), workbench.indexOf('function mergeFields('))
  assert.doesNotMatch(handler, /batchPart\(|values\[|taskSaveState\.value\s*=/, '访谈草稿不写正式字段或伪造保存状态')
  assert.doesNotMatch(handler, /\.flush\(|.notifyChange\(/, '只调用现有 save()，由 Saver 防抖与回执决定真实保存')
  assert.match(workbench, /if \(kind === 'sheet'\) \{[\s\S]*?delete subject\.value\.guidanceState; delete subject\.value\.guidanceRaw[\s\S]*?delete subject\.value\.correctionState; delete subject\.value\.correctionRaw/)
  assert.match(workbench, /if \(object\.guidanceState\) object\.guidanceState = \{ \.\.\.object\.guidanceState, objectIndex: position \}/)
  assert.match(tasks, /const RESERVED_GUIDANCE = GUIDANCE_STATE_KEY/)
  assert.match(tasks, /id !== RESERVED_CURRENT && id !== RESERVED_GUIDANCE/)
  assert.match(tasks, /else if \(id === RESERVED_GUIDANCE\) metadata\.set\(prefix \+ '\/guidance', value\)/)
})
