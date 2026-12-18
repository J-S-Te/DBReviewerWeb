import { inactiveFields, optionValues, proofIDs, type Guide, type Values } from './fields.ts'
import { selectedChanges } from './librarySelection.ts'
import type { DeferReason, GuidanceStateV1 } from './guidanceState.ts'

export const stages = ['业务介绍', '服务与访问', '云和移动', '承载数据', '影响分析'] as const

// 问句仅定义访谈顺序和业务用途，是否显示、可选值和印刷编号始终取自当前指引。
const prompts: [number, string, string][] = [
  [0, 'form_t2_04_business_description', '请用自己的话介绍一下，谁会用这个系统办理哪些事？'],
  [0, 'form_t2_01_system_name', '这个系统或定级对象的正式全称是什么？'],
  [0, 'form_t1_01_unit_name', '哪家单位承担备案责任？请按证照填写全称。'],
  [0, 'form_t2_03_type', '这次备案的对象包括哪些类型？'],
  [0, 'form_t2_04_business_type', '最主要的业务属于哪一类？'],
  [0, 'form_t2_04_business_type_other', '请具体说明其他业务类型。'],
  [1, 'form_t2_05_users', '谁能使用这些服务？'],
  [1, 'form_t2_05_users_other', '还有哪些人会使用？'],
  [1, 'form_t2_05_scope', '实际用户分布在哪些地区？'],
  [1, 'form_t2_05_scope_other', '请补充实际覆盖的地区。'],
  [1, 'form_t2_05_cross_province_count', '实际覆盖几个省级行政区？'],
  [1, 'form_t2_05_cross_city_count', '实际覆盖几个地市？'],
  [1, 'form_t2_06_network', '可以从互联网访问吗？请选出实际使用的网络。'],
  [1, 'form_t2_06_network_other', '还通过哪些网络访问？'],
  [1, 'form_t2_06_deployment', '网络部署范围有多大？'],
  [1, 'form_t2_06_deployment_other', '请说明其他部署范围。'],
  [1, 'report_service_description', '实际服务哪些用户、用户数和业务量是多少？'],
  [2, 'form_t4_cloud_used', '系统是否使用云平台或提供云服务？'],
  [2, 'form_t4_cloud_role', '你们提供云服务，还是使用云服务？'],
  [2, 'form_t4_cloud_deployment', '云平台采用哪种部署方式？'],
  [2, 'form_t4_cloud_deployment_other', '请说明实际部署方式。'],
  [2, 'form_t4_cloud_service', '使用或提供哪些云服务？'],
  [2, 'form_t4_cloud_service_other', '请说明其他云服务。'],
  [2, 'form_t4_cloud_provider', '云服务商的全称是什么？'],
  [2, 'form_t4_cloud_name', '使用的云平台叫什么？'],
  [2, 'form_t4_mobile_used', '是否使用手机 App、小程序等移动互联技术？'],
  [2, 'form_t4_mobile_app', '实际发布的 App 或小程序叫什么？'],
  [2, 'form_t4_mobile_channel', '移动终端通过哪些无线网络访问？'],
  [2, 'form_t2_03_technology', '对照刚才的回答，信息系统实际采用了哪些技术？'],
  [2, 'form_t2_03_technology_other', '请说明其他实际应用的技术。'],
  [3, 'form_t6_01_name', '请先选一组数据，它在目录里叫什么？'],
  [3, 'form_t6_03_category', '按单位的数据目录，它属于什么类别？'],
  [3, 'form_t6_06_privacy', '是否处理姓名、电话等个人信息？请核对实际涉及的类型。'],
  [3, 'form_t6_09_source', '这些数据是怎么取得的？'],
  [3, 'form_t6_09_source_other', '请说明其他来源。'],
  [3, 'report_r04_data', '系统整体承载哪些数据？如何处理、共享或流转？'],
  [4, 'report_service_subject', '服务中断会影响谁的哪些权益或公共利益？'],
  [4, 'report_service_damage', '中断多久会造成什么后果？影响多大，有没有替代渠道？'],
  [4, 'report_information_subject', '信息泄露、被篡改或损毁会直接影响谁？'],
  [4, 'report_information_damage', '会造成哪些具体损失？涉及哪些人、业务和范围？'],
]

/**
 * 用途 将最新回答叠加在本页副本上，只追问当前适用的业务问题。
 * 参数 guides 为实际加载的指引，values 为本页原值，answers 为未提交回答。
 * 返回值 带步骤和原始指引的问题序列。
 */
export function questions(guides: Guide[], values: Values, answers: Values) {
  const index = new Map(guides.map(guide => [guide.fieldId, guide]))
  const hidden = inactiveFields(guides, { ...values, ...answers })
  return prompts.flatMap(([stage, id, prompt]) => {
    const guide = index.get(id)
    return guide && !hidden.has(id) ? [{ stage, guide, prompt }] : []
  })
}

/**
 * 用途 按原话提示可能遗漏的细节，关键词不能代替用户的明确回答。
 * 参数 values 为当前业务介绍等已填内容。
 * 返回值 仅供阅读的追问，不产生任何可回填事实。
 */
export function followUps(values: Values) {
  const text = values.form_t2_04_business_description ?? ''
  const hints: string[] = []
  if (/支付|收费|付款|缴费|结算|交易/.test(text)) {
    hints.push('是否实际办理线上支付？请在业务介绍里说明系统与支付渠道各自承担的环节。')
  }
  if (/姓名|电话|手机|业主|用户资料|个人信息|身份证|住址|病历/.test(text)) {
    hints.push('实际处理哪些个人信息？请在承载数据环节核实类别，不要填写个人样本。')
  }
  if (/小程序|[Aa][Pp][Pp]|移动端|手机/.test(text)) {
    hints.push('是否使用移动互联技术？请核实实际发布的应用名称和访问网络。')
  }
  if (/云上|云平台|云计算|云服务|公有云|私有云|混合云/.test(text)) {
    hints.push('是否采用云服务？请在云和移动环节核实服务角色与部署方式。')
  }
  return hints
}

const names = [
  { fact: 'unit', id: 'form_t1_01_unit_name', label: '备案单位' },
  { fact: 'object', id: 'form_t2_01_system_name', label: '定级对象' },
]

/**
 * 用途 汇总当前单位或对象各名称的真实来源，区分缺少值和多值冲突。
 * 参数 guides 为本版指引，values 为当前对象与共享页原值。
 * 返回值 可供经办人选用的名称与来源栏目，不合并其他事实组。
 */
export function sharedNames(guides: Guide[], values: Values) {
  return names.flatMap(group => {
    const peers = guides.filter(field => field.fact === group.fact)
    if (!peers.some(field => field.fieldId === group.id)) return []
    const sources = peers.flatMap(guide => {
      const value = values[guide.fieldId]?.trim()
      return value ? [{ guide, value }] : []
    })
    const conflict = new Set(sources.map(source => source.value)).size > 1
    return [{ ...group, peers, sources, conflict }]
  })
}

/**
 * 用途 按实际适用范围对照业务事实来源，提示表二与表四的矛盾但不代替用户改选。
 * 参数 guides 为当前指引，values 为原稿，answers 为本次尚未采纳的回答。
 * 返回值 有原文出处的事实与冲突状态，未答或被收起的内容不作为新事实。
 */
export function businessFacts(guides: Guide[], values: Values, answers: Values) {
  const active = Object.fromEntries(Object.entries(answers).filter(([, value]) => value.trim()))
  const merged = { ...values, ...active }
  const facts = questions(guides, values, active).flatMap(({ guide, stage }) => {
    const id = guide.fieldId
    const value = merged[id]?.trim()
    if (guide.fact || !value) return []
    const rule = guide.validatorRule
    const selected = rule.options ? optionValues(rule, value) : []
    return [{ id, stage, section: guide.section, value: selected.length ? selected.join('；') : value,
      selected, source: active[id] ? '本次回答' : guide.section, conflict: false }]
  })
  const technology = facts.find(item => item.id === 'form_t2_03_technology')
  if (!technology) return facts
  for (const [id, option] of [
    ['form_t4_cloud_used', '云计算技术'], ['form_t4_mobile_used', '移动互联技术'],
  ] as const) {
    const used = facts.find(item => item.id === id)
    if (!used || !['是', '否'].includes(used.value)) continue
    if (technology.selected.includes(option) !== (used.value === '是')) {
      technology.conflict = true
      used.conflict = true
    }
  }
  return facts
}

/**
 * 用途 校验每个回应的真实选项和互斥关系，避免旧指引或未知答案进入草稿。
 * 参数 guide 为当前字段规则，value 为待复核答案。
 * 返回值 无，非法选项或数量直接提示复核。
 */
function checkAnswer(guide: Guide, value: string) {
  const rule = guide.validatorRule
  if (rule.options) {
    const selected = optionValues(rule, value)
    const exclusive = rule.type !== 'multi_select' || selected.includes('不涉及')
    if (selected.some(entry => !rule.options!.includes(entry)) ||
        new Set(selected).size !== value.split('；').length || (exclusive && selected.length > 1)) {
      throw new Error(guide.section + ' 选项已变化，请重新选择')
    }
  }
  if (rule.type === 'positive' && !/^[1-9]\d*$/.test(value)) {
    throw new Error(guide.section + ' 请填写正整数')
  }
}

export interface ReviewRow {
  id: string
  section: string
  before: string
  after: string
  source: string
  affected: Guide[]
}

/**
 * 用途 仅对明确回答生成候选变更。名称可按平台同义组同步，正文中的旧称只定位。
 * 参数 guides 为字段目录，values 为当前原稿，answers 为本次回复，
 *      sources 为用户明确选择的同义事实来源编号。
 * 返回值 每栏变更、出处和其他受影响的已填栏目，不改写原稿。
 */
export function reviewInterview(
  guides: Guide[], values: Values, answers: Values, sources: Values = {},
): ReviewRow[] {
  const groups = sharedNames(guides, values)
  const rows: ReviewRow[] = []
  for (const { guide, prompt } of questions(guides, values, answers)) {
    const id = guide.fieldId
    const after = answers[id]?.trim()
    if (!after) continue
    const group = groups.find(item => item.id === id)
    const source = group?.sources.find(item => item.guide.fieldId === sources[id] && item.value === after)
    for (const target of group?.peers ?? [guide]) {
      const key = target.fieldId
      const before = values[key] ?? ''
      if (before === after) continue
      checkAnswer(target, after)
      const affected = guides.filter(field => {
        const other = values[field.fieldId]?.trim()
        if (!other || field.fieldId === key || proofIDs.includes(field.fieldId)) return false
        if (field.contextFields?.includes(key) || field.showWhen?.fieldId === key) return true
        return !!group && !!before.trim() && other.includes(before.trim())
      })
      rows.push({ id: key, section: target.section, before, after, affected,
        source: source?.guide.section ?? '访谈回答 · ' + prompt })
    }
  }
  return rows
}

/**
 * 用途 在采纳时再次核对原文与子栏适用条件，未选择、过期及非访谈内容不可写入。
 * 参数 rows 为差异预览，selected 为人工确认栏位，values 为当前原稿，guides 为当前指引。
 * 返回值 仅已复核的变化，原文发生变化时要求重新预览。
 */
export function confirmInterview(
  rows: ReviewRow[], selected: string[], values: Values, guides: Guide[],
) {
  if (rows.some(row => (values[row.id] ?? '') !== row.before)) {
    throw new Error('原稿已变化，请重新核对差异')
  }
  const source = Object.fromEntries(rows.map(row => [row.id, row.after]))
  return selectedChanges(selected, source, values, guides)
}

/** 返回访谈问题的阶段与问句；非访谈问题返回 undefined。 */
export function promptFor(id: string) {
  const entry = prompts.find(([, fieldId]) => fieldId === id)
  return entry ? { stage: entry[0], prompt: entry[2] } : undefined
}

/**
 * 用途 计算一个回答或暂缓项的事实依据指纹：指引规则、当前原件值、适用条件和所选来源。
 * 参数 guides、values、answers、sources 与 id 描述当前访谈上下文。
 * 返回值 稳定字符串；依据变化后旧回答不会被当成已答，也不会自动采用。
 */
export function answerBasis(guides: Guide[], values: Values, answers: Values, sources: Values, id: string) {
  const guide = guides.find(item => item.fieldId === id)
  if (!guide) return ''
  const merged = { ...values, ...answers }
  const hidden = inactiveFields(guides, merged)
  const parent = guide.showWhen ? { fieldId: guide.showWhen.fieldId, value: merged[guide.showWhen.fieldId] ?? '' } : null
  const sourceId = sources[id] ?? ''
  const source = sourceId ? { fieldId: sourceId, value: merged[sourceId] ?? '' } : null
  return JSON.stringify({ guide: { fieldId: guide.fieldId, docType: guide.docType ?? '', section: guide.section ?? '',
    validatorRule: guide.validatorRule ?? null, showWhen: guide.showWhen ?? null, fact: guide.fact ?? '' },
    applicable: !hidden.has(id), formal: values[id] ?? '', parent, source })
}

export interface PendingQuestion { stage: number; guide: Guide; prompt: string; stale: boolean; prior: string }
export interface AnsweredQuestion { id: string; stage: number; section: string; prompt: string; answer: string; source: string;
  active: boolean; adopted: boolean; needsReview: boolean; applicable: boolean }
export interface DeferredQuestion { id: string; stage: number; section: string; prompt: string; reason: DeferReason;
  active: boolean; applicable: boolean }
/**
 * 用途 从未确认草稿派生待答、已回答和暂缓列表：答案/依据未变的问题不重复作为待答，旧回答不被误当已确认。
 * 参数 guides、values 为当前上下文，state 为已校验的访谈草稿。
 * 返回值 仅供展示和交互，不修改正式字段。
 */
export function interviewGuidanceView(guides: Guide[], values: Values, state: GuidanceStateV1) {
  const visible = questions(guides, values, state.answers)
  const visibleIds = new Set(visible.map(item => item.guide.fieldId))
  const index = new Map(guides.map(guide => [guide.fieldId, guide]))
  const basisFor = (id: string) => answerBasis(guides, values, state.answers, state.sources, id)
  const answered: AnsweredQuestion[] = []
  const activeAnswered = new Set<string>()
  for (const [id, answer] of Object.entries(state.answers)) {
    const prompt = promptFor(id), guide = index.get(id)
    if (!prompt || !guide || !answer.trim()) continue
    const active = state.basis[id] === basisFor(id)
    const adopted = (values[id] ?? '').trim() === answer.trim()
    if (active || adopted) activeAnswered.add(id)
    answered.push({ id, stage: prompt.stage, section: guide.section ?? id, prompt: prompt.prompt, answer,
      source: state.sources[id] ?? '', active, adopted, needsReview: !active && !adopted, applicable: visibleIds.has(id) })
  }
  for (const [id, value] of Object.entries(state.adopted)) {
    if (Object.hasOwn(state.answers, id)) continue
    const prompt = promptFor(id), guide = index.get(id)
    if (!prompt || !guide || !value.trim()) continue
    const matches = (values[id] ?? '').trim() === value.trim()
    if (matches) activeAnswered.add(id)
    answered.push({ id, stage: prompt.stage, section: guide.section ?? id, prompt: prompt.prompt, answer: value,
      source: '', active: matches, adopted: matches, needsReview: !matches, applicable: visibleIds.has(id) })
  }
  const deferred: DeferredQuestion[] = []
  const activeDeferred = new Set<string>()
  for (const [id, entry] of Object.entries(state.deferred)) {
    const prompt = promptFor(id), guide = index.get(id)
    if (!prompt || !guide) continue
    const active = entry.basis === basisFor(id)
    if (active) activeDeferred.add(id)
    deferred.push({ id, stage: prompt.stage, section: guide.section ?? id, prompt: prompt.prompt, reason: entry.reason,
      active, applicable: visibleIds.has(id) })
  }
  const pending: PendingQuestion[] = visible.flatMap(({ stage, guide, prompt }) => {
    const id = guide.fieldId
    if (activeAnswered.has(id) || activeDeferred.has(id)) return []
    const prior = state.answers[id] ?? ''
    return [{ stage, guide, prompt, stale: !!prior.trim(), prior }]
  })
  return { pending, answered: answered.sort((a, b) => a.stage - b.stage),
    deferred: deferred.sort((a, b) => a.stage - b.stage), visible }
}

function cloneState(state: GuidanceStateV1): GuidanceStateV1 {
  return { ...state, answers: { ...state.answers }, sources: { ...state.sources }, basis: { ...state.basis }, adopted: { ...state.adopted },
    deferred: Object.fromEntries(Object.entries(state.deferred).map(([id, entry]) => [id, { ...entry }])) }
}
/** 记录或更新未确认回答；空白视为撤销回答，不写入正式字段。 */
export function recordGuidanceAnswer(state: GuidanceStateV1, guides: Guide[], values: Values, id: string, value: string, source = '') {
  const next = cloneState(state)
  delete next.deferred[id]
  delete next.adopted[id]
  if (!value.trim()) { delete next.answers[id]; delete next.sources[id]; delete next.basis[id]; return next }
  next.answers[id] = value
  next.sources[id] = source
  next.basis[id] = answerBasis(guides, values, next.answers, next.sources, id)
  return next
}
/** 将问题标为稍后补或不清楚，保存当前依据；若有草稿回答则移除未确认答案。 */
export function deferGuidanceQuestion(state: GuidanceStateV1, guides: Guide[], values: Values, id: string, reason: DeferReason) {
  const next = cloneState(state)
  delete next.adopted[id]
  delete next.answers[id]; delete next.sources[id]; delete next.basis[id]
  next.deferred[id] = { reason, basis: answerBasis(guides, values, next.answers, next.sources, id) }
  return next
}
export function restoreGuidanceQuestion(state: GuidanceStateV1, id: string) {
  const next = cloneState(state)
  delete next.deferred[id]
  return next
}
export function clearGuidanceAnswer(state: GuidanceStateV1, id: string) {
  const next = cloneState(state)
  delete next.adopted[id]
  delete next.answers[id]; delete next.sources[id]; delete next.basis[id]
  return next
}
export function setGuidanceStep(state: GuidanceStateV1, step: number) { return { ...state, step } }
/**
 * 用途 人工确认写入后清理已完整采纳的回答；部分采纳保留草稿并按采纳后值更新依据，避免重复写入已填字段或重复追问。
 * 参数 state 为当前草稿，guides/valuesBefore 为确认前上下文，selected 为已采纳字段，delta 为实际写入值。
 * 返回值 清理后的访谈草稿；不等于平台保存成功，仍需经工作台保存回执确认。
 */
export function adoptedGuidanceState(state: GuidanceStateV1, guides: Guide[], valuesBefore: Values, selected: string[], delta: Values) {
  const next = cloneState(state)
  const after = { ...valuesBefore, ...delta }
  for (const id of Object.keys(state.answers)) {
    const answer = state.answers[id]!
    const rows = reviewInterview(guides, valuesBefore, { [id]: answer }, { [id]: state.sources[id] ?? '' })
    const fullySelected = rows.length > 0 && rows.every(row => selected.includes(row.id))
    const formalAdopted = (after[id] ?? '').trim() === answer.trim()
    if (fullySelected || (rows.length === 0 && formalAdopted)) {
      delete next.answers[id]; delete next.sources[id]; delete next.basis[id]
      next.adopted[id] = after[id] ?? answer
    }
  }
  for (const id of Object.keys(next.answers)) {
    next.basis[id] = answerBasis(guides, after, next.answers, next.sources, id)
  }
  return next
}
