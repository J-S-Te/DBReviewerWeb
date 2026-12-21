import { toRaw } from 'vue'

export type DocumentType = 'filing_form' | 'grading_report'
export type Values = Record<string, string>
export const proofIDs = ['form_t4_cloud_proof', 'form_t4_bigdata_proof']
export const proofData = /^data:image\/(png|jpeg);base64,[a-zA-Z0-9+/]+=*$/
export interface Rule {
  type: string
  min_length?: number
  options?: string[]
  codes?: string[]
}
export interface Guide {
  fieldId: string
  materialRole?: 'draft' | 'source'
  matrix?: Record<string, {template:string;standard?:string;caution?:string}>
  cellId?: string
  docType: DocumentType
  section: string
  required: boolean
  validatorRule: Rule
  howToFill: string
  standardBasis: { code: string; clause: string; summary: string }[]
  goodExample: string
  pitfalls: string[]
  contextFields?: string[]
  fact?: string
  showWhen?: {
    fieldId: string
    option: string
    required: boolean
    alternatives?: string[]
    fallback?: string[]
  }
}
export interface Validation {
  fieldId: string
  valid: boolean
  errors: string[]
  warnings: string[]
}
export interface Suggestion {
  fieldId: string
  pass: boolean
  missingElements: string[]
  suggestionText: string
  basisNote: string
}

export interface MaterialItem {
  fieldId: string
  text?: string
  code?: string
  evidence: {fieldId:string; quote:string}[]
}
interface Results {
  compose: {items: MaterialItem[]; discarded: number}
  guides: Guide[]
  validate: Validation
  assist: Suggestion
  preflight: PreflightReport
  export: Blob
  import: {
    fieldValues: Values
    wordDetails?: Values
    proofImages?: Values
    additionalDataSheets?: Values[]
    warnings: string[]
  }
  ocr: {text: string; warnings: string[]}
  preview: {blob: Blob; warnings: string[]}
}

/**
 * 用途 将浏览器草稿限定在平台认证账号和当前单位。
 * 参数 id 为账号标识，subject 为所属单位标识。
 * 返回值 本次会话使用的独立存储键。
 */
export function draftKey(id: string, subject: string) {
  return 'grade-business.filing-assistant.v1.' + JSON.stringify([id, subject])
}

interface PendingCheck {
  message: string
  sources?: string[]
  // 只在本页比较上次检查过的内容，避免把原始快照、模型反馈或关联选择写入草稿。
  original?: Values
  sourceSheet?: Values
  slot?: number
  edited: boolean
}
export type PendingChecks = Record<string, PendingCheck>

/**
 * 用途 快照本空与本次实际使用的关联项，空白和零宽空格变化不改变风险描述。
 * 参数 ids 为参与比较的字段编号，values 为当前草稿。
 * 返回值 仅供内存比较的规范化文字。
 */
function checkSnapshot(ids: string[], values: Values): Values {
  return Object.fromEntries(ids.map(id => [id, (values[id] ?? '').replace(/[\s\u200B]/gu, '')]))
}

/**
 * 用途 区分原检查仍适用与内容变动后需要复查两种状态。
 * 参数 item 为单个未解决的检查，无记录时省略。
 * 返回值 供表单和导出预检共同显示的提示。
 */
export function checkMessage(item?: PendingCheck) {
  if (!item) return ''
  return item.edited
    ? '内容已修改，待复查。请重新核对本栏内容。'
    : item.message
}

/**
 * 用途 保留旧版待核对编号，另记需要复查的编号，不持久化反馈、关联选择及授权。
 * 参数 values 为填写值，pending 为当前风险，sheets 为所属对象各张表六的原值引用。
 * 返回值 可由旧版按字段读取的草稿 JSON。
 */
export function encodeDraft(values: Values, pending: PendingChecks, sheets?: Values[]) {
  const ids = Object.keys(pending)
  const scopes: Record<string, {keys: string[]; slot?: number}> = {}
  for (const id of ids) {
    const risk = pending[id]!
    // 只持久化已登记的风险依赖编号，不记录原文、模型回执及用户勾选历史。
    const keys = risk.sources?.filter(key => /^(?:form|report)_[a-z0-9_]+$/.test(key))
    if (!keys?.length) continue
    const slot = risk.sourceSheet && sheets ? sheets.indexOf(risk.sourceSheet) : risk.slot
    scopes[id] = {keys, slot}
  }
  const edited = ids.filter(id => pending[id]?.edited)
  return JSON.stringify({
    ...values, _riskScope: Object.keys(scopes).length ? JSON.stringify(scopes) : undefined,
    _pendingChecks: ids.length ? ids : undefined,
    _recheckFields: edited.length ? edited : undefined,
  })
}

/**
 * 用途 仅用完整的检查回执更新风险，生成、取消和失败均不解除旧风险。
 * 参数 pending 为本机风险，action 为操作，result 为回执，sources 为实际来源。
 *      values 为本次填写内容，sheet 为当前表六，用于在本页保留引用关系。
 * 返回值 风险是否需要保存，回执不完整时抛错并保留原状态。
 */
export function recordCheck(
  pending: PendingChecks, action: 'generate' | 'check',
  result: Suggestion, sources: string[], values: Values, sheet?: Values,
) {
  if (action !== 'check') return false
  const { fieldId, pass, missingElements, suggestionText, basisNote } = result
  if (typeof pass !== 'boolean' || !Array.isArray(missingElements) ||
      missingElements.some(text => typeof text !== 'string') || typeof suggestionText !== 'string' ||
      typeof basisNote !== 'string' || !basisNote.trim()) throw new Error('检查结果不完整，请重试')
  const previous = pending[fieldId]
  const required = previous?.sources ?? []
  const wrongSheet = previous?.sourceSheet && toRaw(previous.sourceSheet) !== toRaw(sheet)
  if (previous && (wrongSheet || required.some(id => !sources.includes(id)))) {
    previous.message = '本次没有覆盖原问题涉及的全部关联栏或原表六，仍需按原范围复查。'
    return true
  }
  if (pass && !missingElements.length) {
    const hadRisk = Object.hasOwn(pending, fieldId)
    delete pending[fieldId]
    return hadRisk
  }
  pending[fieldId] = {
    // 存底层对象，保留引用关系，避免批量预览克隆到不可序列化的响应式代理。
    sourceSheet: sources.some(id => id.startsWith('form_t6_')) ? toRaw(sheet) : undefined,
    sources, edited: false, original: checkSnapshot([fieldId, ...sources], values),
    message: missingElements.join('；') || '上次检查未通过，请核实本栏。',
  }
  return true
}

/**
 * 用途 对照上次未通过的整组输入，恢复原文或关联值时恢复对应提示。
 * 参数 pending 为待核对项，id 为刚修改的字段，values 为编辑后的当前草稿。
 * 返回值 无。刷新后没有原快照的待复查项继续保留，直至复查通过。
 */
export function refreshCheckState(pending: PendingChecks, id: string, values: Values) {
  for (const item of Object.values(pending)) {
    const original = item.original
    if (!original || !Object.hasOwn(original, id)) continue
    const keys = Object.keys(original)
    const current = checkSnapshot(keys, item.sourceSheet ? { ...values, ...item.sourceSheet } : values)
    item.edited = keys.some(key => current[key] !== original[key])
  }
}

/**
 * 用途 仅恢复指引中仍存在的值和风险标记，旧草稿按可能关联的范围保守比较。
 * 参数 raw 为浏览器缓存，guides 为本版字段目录，pending 为接收风险标记的空对象。
 * 返回值 可安全编辑的草稿对象，存储内容损坏时抛错。
 */
export function decodeDraft(
  raw: string | null, guides: Pick<Guide, 'fieldId' | 'contextFields'>[], pending?: PendingChecks,
): Values {
  const draft = JSON.parse(raw ?? '{}')
  if (!draft || typeof draft !== 'object' || Array.isArray(draft)) throw new Error('草稿格式无效')
  const values: Values = Object.fromEntries(guides.filter(g => typeof draft[g.fieldId] === 'string')
    .map(g => [g.fieldId, draft[g.fieldId]]))
  if (pending && Array.isArray(draft._pendingChecks)) {
    const scopes = draft._riskScope ? JSON.parse(draft._riskScope) : {}
    const marked = new Set(draft._pendingChecks)
    const revised = new Set(Array.isArray(draft._recheckFields) ? draft._recheckFields : [])
    for (const { fieldId, contextFields } of guides) {
      if (!marked.has(fieldId)) continue
      const edited = revised.has(fieldId)
      const scope = scopes?.[fieldId]
      if (scope && (!Array.isArray(scope.keys) || scope.keys.length > 212 ||
          scope.keys.some((key: unknown) => typeof key !== 'string' || !/^(?:form|report)_[a-z0-9_]{1,99}$/.test(key)) ||
          (scope.slot !== undefined && !Number.isInteger(scope.slot)))) throw new Error('草稿关联范围异常')
      // 旧指引的关联范围只用于追踪风险，不加入下一次请求。
      const sources: string[] | undefined = scope?.keys
      pending[fieldId] = {
        sources, slot: scope?.slot,
        message: '上次 AI 检查未通过，请核实本栏或重新检查。', edited,
        original: edited ? undefined : checkSnapshot([fieldId, ...(contextFields ?? [])], values),
      }
    }
  }
  return values
}

/**
 * 用途 接受模型、草稿或范例给出的名称及印刷编号。
 * 参数 rule 为单组选项，value 是分号分隔的字段内容。
 * 返回值 选项名称数组，编号不按连续整数推断。
 */
export function optionValues(rule: Rule, value: string) {
  return value.split('；').map(v => v.trim()).filter(Boolean)
    .map(v => rule.options?.[rule.codes?.indexOf(v) ?? -1] ?? v)
}

/**
 * 用途 在本组单选、多选和排他选项之间切换。
 * 参数 rule 为选择规则，value 是当前文本，label 为点击的选项。
 * 返回值 按母版顺序拼接的单空文本。
 */
export function toggleOption(rule: Rule, value: string, label: string) {
  if (rule.type !== 'multi_select') return label
  const selected = new Set(optionValues(rule, value))
  const exclusive = ['无交互', '不涉及']
  if (selected.has(label)) selected.delete(label)
  else if (exclusive.includes(label)) return label
  else {
    exclusive.forEach(item => selected.delete(item))
    selected.add(label)
  }
  return rule.options?.filter(item => selected.has(item)).join('；') ?? ''
}

/**
 * 用途 按固定路径调用平台同源代理，按序列化后请求大小限制预览和下载。
 * 参数 action 为操作名，body 为业务参数，signal 支持取消，authorized 只表示本次外发授权，kind 指预览文档。
 * 返回值 本操作的 JSON、PDF 预览和提示或 ZIP，失败时抛出可读错误。
 */
export async function assistantRequest<A extends keyof Results>(
  action: A, body?: object, signal?: AbortSignal, authorized = false, kind?: 'doc' | 'docx' | 'report',
): Promise<Results[A]> {
  const headers = new Headers()
  if (body) headers.set('Content-Type', action === 'import' ? 'application/octet-stream' : 'application/json')
  if (action === 'assist' || action === 'compose') {
    if (!authorized) throw new Error('请先确认本次外发授权')
    headers.set('X-Authorize-External-Processing', 'true')
  }
  const query = action === 'preview' ? '?kind=' + (kind ?? 'docx') : ''
  const payload = action === 'import' && body instanceof Blob ? body : JSON.stringify(body)
  if ((action === 'preview' || action === 'export') && new Blob([payload]).size > 4 * 1024 * 1024) {
    throw new Error('预览和导出请求超过 4 MiB，请压缩证明图片、移除拓扑图或精简附加内容后再试。')
  }
  const res = await fetch('/api/operator/filing-assistant/' + (action === 'compose' ? 'assist' : action) + query, {
    method: action === 'guides' ? 'GET' : 'POST',
    credentials: 'same-origin', redirect: 'error', headers, signal, body: payload,
  })
  if (!res.ok) {
    const problem = await res.json().catch(() => null)
    if (problem?.code === 'authentication_required') {
      window.dispatchEvent(new Event('grade-business-session-expired'))
    }
    const message = typeof problem?.error === 'string' ? problem.error
      : problem?.error?.message ?? problem?.message
    throw new Error(message || '填报服务暂时不可用，请稍后重试')
  }
  if (action === 'preview') {
    const blob = await res.blob()
    if (blob.type !== 'application/pdf' || !blob.size) throw new Error('预览文档无效')
    const raw = res.headers.get('X-Layout-Warnings') ?? '[]'
    const warnings = JSON.parse(decodeURIComponent(raw.replace(/\+/g, ' ')))
    if (!Array.isArray(warnings) || warnings.some(msg => typeof msg !== 'string')) throw new Error('版式检查响应不完整')
    return {blob, warnings} as Results[A]
  }
  if (action !== 'export') return await res.json()
  if (res.headers.get('Content-Type')?.split(';')[0] !== 'application/zip') {
    throw new Error('未收到标准 Word 材料包，请重试')
  }
  const blob = await res.blob()
  if (!blob.size) throw new Error('材料包为空，请重试')
  return blob as Results[A]
}

export interface RelatedPreview {
  items: { id: string; section: string; value: string }[]
  note: string
}

/**
 * 用途 确认两份材料中已填写的定级对象名称是否一致。
 * 参数 guides 是本次指引索引，values 是当前账号和单位的草稿。
 * 返回值 发现多个不同名称时为真。
 */
export function conflictingObjects(guides: Map<string, Guide>, values: Values) {
  const names = new Set<string>()
  for (const field of guides.values()) {
    const name = field.fact === 'object' && values[field.fieldId]?.trim()
    if (name) names.add(name)
  }
  return names.size > 1
}

// 提前排除明显的敏感片段，助手服务仍独立校验所有来源和值。
export const sensitive = /@|:\/\/|(?:[a-z0-9-]+\.)+[a-z]{2,}\b|(?:\d{1,3}\.){3}\d{1,3}|(?:[0-9a-f]{0,4}:){2,}[0-9a-f:]+|(?:\d[ -]?){7}|[0-9a-z]{18}/i

/**
 * 用途 按服务端指引筛选可预览的事实，跳过异常项，不截断用户填写的事实。
 * 参数 target 为目标空，guides 为指引索引，values 为当前草稿，conflict 表示对象名称冲突，inactive 为暂不适用的字段。
 * 返回值 当前可关联的文字和跳过原因，未提供关联指引时按单空运行。
 */
export function relatedFields(
  target: Guide, guides: Map<string, Guide>, values: Values, conflict: boolean,
  inactive: Set<string> = new Set(),
): RelatedPreview {
  const items: RelatedPreview['items'] = []
  if (conflict && target.contextFields?.length) {
    return { items, note: '定级对象名称不一致，已暂停关联。请核对表二、报告标题及结论。' }
  }
  let total = 0
  let note = ''
  for (const id of target.contextFields ?? []) {
    const source = guides.get(id)
    const raw = values[id]?.trim()
    if (!source || !raw || proofIDs.includes(id) || id === target.fieldId || inactive.has(id)) continue
    const rule = source.validatorRule
    const options = rule.options ? optionValues(rule, raw) : []
    const value = rule.options ? options.join('；') : raw
    const size = Array.from(value).length
    if (sensitive.test(value) || size < (rule.min_length ?? 1) || size > 800 ||
        total + size > 2400 || items.length >= 8 ||
        options.some(label => !rule.options?.includes(label))) {
      note = '已跳过格式、长度不符或可能包含敏感信息的关联项。'
      continue
    }
    items.push({ id, section: source.section, value })
    total += size
  }
  return { items, note }
}

export interface PreflightIssue {
  sheetIndex?: number
  fieldId: string
  relatedFieldIds?: string[]
  code: 'missing' | 'format' | 'invalid_option' | 'conflict' | 'level' | 'warning' | 'ai'
  message: string
}

export interface PreflightReport {
  checkedCount: number
  issues: PreflightIssue[]
}

export const issueLabels = {
  missing: '待补填', format: '格式', invalid_option: '选框',
  conflict: '不一致', level: '等级', warning: '请核对', ai: 'AI 待核对',
}

/**
 * 用途 防止不完整或过期的检查响应显示为预检通过。
 * 参数 report 为规则结果，guides 为字段索引，pending 为本机风险，extra 为追加表六的风险。
 * 返回值 可定位的完整报告，字段范围或结果异常时抛出提示。
 */
export function checkedReport(
  report: PreflightReport, guides: Map<string, Guide>, pending: PendingChecks = {},
  extra: PendingChecks[] = [],
) {
  const sheetSize = [...guides.keys()].filter(id => id.startsWith('form_t6_')).length
  if (report?.checkedCount !== guides.size + sheetSize * extra.length || !Array.isArray(report.issues) ||
    report.issues.some(issue => !guides.has(issue?.fieldId) ||
      (issue.sheetIndex !== undefined && (!Number.isInteger(issue.sheetIndex) ||
        issue.sheetIndex < 0 || issue.sheetIndex > extra.length)) ||
      (issue.code === 'invalid_option' && !guides.get(issue.fieldId)?.validatorRule.options?.length) ||
      issue.code === 'ai' || !Object.hasOwn(issueLabels, issue.code) || typeof issue.message !== 'string' ||
      !issue.message.trim() || (issue.relatedFieldIds !== undefined &&
        (!Array.isArray(issue.relatedFieldIds) || issue.relatedFieldIds.some(id => !guides.has(id)))))) {
    throw new Error('预检结果与当前指引不匹配，请刷新后重试')
  }
  return { ...report, issues: [...pendingIssues(pending, guides, extra), ...report.issues] }
}

/**
 * 用途 为本机尚未解决的检查建立定位入口，服务不可用时也可回看。
 * 参数 pending 为首张和公共项，guides 为当前字段索引，extra 为追加表六风险。
 * 返回值 按表单顺序排列的本机问题列表。
 */
export function pendingIssues(
  pending: PendingChecks, guides: Map<string, Guide>, extra: PendingChecks[] = [],
): PreflightIssue[] {
  const issues: PreflightIssue[] = []
  for (const [sheetIndex, checks] of [pending, ...extra].entries()) {
    for (const fieldId of guides.keys()) {
      const item = checks[fieldId]
      if (item) issues.push({
        fieldId, code: 'ai', message: checkMessage(item), relatedFieldIds: item.sources, sheetIndex,
      })
    }
  }
  return issues
}

/**
 * 用途 按助手保证的父项在前顺序计算当前不适用的填写空，不改动草稿。
 * 参数 guides 为原始有序指引，values 为当前草稿。
 * 返回值 未触发或上级尚未启用的字段标识集合。
 */
export function inactiveFields(guides: Guide[], values: Values) {
  const inactive = new Set<string>()
  const rules = new Map(guides.map(field => [field.fieldId, field.validatorRule]))
  for (const guide of guides) {
    const when = guide.showWhen
    if (!when) continue
    const id = [when.fieldId, ...(when.fallback ?? [])].find(key => values[key]?.trim())
    const rule = id ? rules.get(id) : undefined
    if (!id || !rule?.options || inactive.has(id)) {
      inactive.add(guide.fieldId)
      continue
    }
    const raw = values[id]!
    const names = optionValues(rule, raw)
    // 与助手选框校验一致，旧草稿中的非法组合不能激活下级。
    const invalid = names.length !== raw.split('；').length || new Set(names).size !== names.length ||
      names.some(name => !rule.options!.includes(name)) || (names.length > 1 &&
        (rule.type !== 'multi_select' || names.some(name => ['无交互', '不涉及'].includes(name))))
    if (invalid || !names.some(name => name === when.option || when.alternatives?.includes(name))) {
      inactive.add(guide.fieldId)
    }
  }
  return inactive
}

/**
 * 用途 将已收起的旧值归到最近仍可见的控制项，避免把保留草稿误报为选项错误。
 * 参数 guides 为按依赖排序的字段，values 为未过滤的草稿，inactive 为不适用字段。
 * 返回值 控制项标识到保留字段的映射，不复制草稿。
 */
export function retainedFields(guides: Guide[], values: Values, inactive: Set<string>) {
  const owners = new Map<string, string>()
  const retained = new Map<string, Guide[]>()
  for (const field of guides) {
    if (!field.showWhen || !inactive.has(field.fieldId)) continue
    const parent = field.showWhen.fieldId
    const owner = owners.get(parent) ?? parent
    owners.set(field.fieldId, owner)
    if (!values[field.fieldId]?.trim()) continue
    const list = retained.get(owner) ?? []
    list.push(field)
    retained.set(owner, list)
  }
  return retained
}

/**
 * 用途 从同一次预检提取当前栏、同格内容、适用下级及关联冲突，不混用不同张表六。
 * 参数 id 为目标，guides 为有序指引，inactive 为收起项，issues 为预检结果，sheet 为提交顺序。
 * 返回值 属于本栏的规则问题与下级待复查提示，本栏旧 AI 风险允许重新核对。
 */
export function fieldIssues(
  id: string, guides: Guide[], inactive: Set<string>, issues: PreflightIssue[], sheet: number,
) {
  const group = new Set([id])
  for (const field of guides) {
    if (inactive.has(field.fieldId)) continue
    if (field.cellId === id || (field.showWhen && group.has(field.showWhen.fieldId))) {
      group.add(field.fieldId)
    }
  }
  return issues.filter(issue => {
    if (id.startsWith('form_t6_') && (issue.sheetIndex ?? 0) !== sheet) return false
    if (issue.code === 'ai') return issue.fieldId !== id && group.has(issue.fieldId)
    return group.has(issue.fieldId) || issue.relatedFieldIds?.some(key => group.has(key))
  })
}

/**
 * 用途 仅在本机汇总同一事实的已有取值，按原文去重，禁止跨对象复用等级。
 * 参数 target 为当前空，guides 为指引索引，values 为草稿，conflict 表示对象名称不同。
 * 返回值 可明确选择的值和出处，不写入当前空或触发模型。
 */
export function reuseOptions(
  target: Guide, guides: Map<string, Guide>, values: Values, conflict: boolean,
) {
  const options = new Map<string, { value: string; sections: string[] }>()
  if (!target.fact || (conflict && target.fact !== 'object')) return []
  for (const id of target.contextFields ?? []) {
    const source = guides.get(id)
    const value = values[id]?.trim()
    if (!source || source.fact !== target.fact || id === target.fieldId || !value) continue
    const rule = target.validatorRule
    if ((rule?.options && !rule.options.includes(value)) ||
      Array.from(value).length < (rule?.min_length ?? 1)) continue
    const item = options.get(value) ?? { value, sections: [] }
    item.sections.push(source.section)
    options.set(value, item)
  }
  return [...options.values()]
}

/**
 * 用途 将原文与建议中首个差异至最后一个差异之间的范围标出，避免切断 Unicode 码点。
 * 参数 before 为点击时的原文，after 为模型返回的建议。
 * 返回值 共同前后缀及原文、建议中间的变化区段。
 */
export function compareText(before: string, after: string) {
  const old = Array.from(before)
  const next = Array.from(after)
  const size = Math.min(old.length, next.length)
  let head = 0
  let tail = 0
  while (head < size && old[head] === next[head]) head++
  while (tail < size - head && old[old.length - tail - 1] === next[next.length - tail - 1]) tail++
  return {
    start: old.slice(0, head).join(''), end: old.slice(old.length - tail).join(''),
    removed: old.slice(head, old.length - tail).join(''),
    added: next.slice(head, next.length - tail).join(''),
  }
}

export interface Advice extends Suggestion {
  action: 'generate' | 'check'
  original: string
  sources: { fieldId?: string; section: string; value: string }[]
  keywords: string
}
