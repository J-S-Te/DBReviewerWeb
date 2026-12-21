import { api } from '../../lib/api.ts'
import { inactiveFields, optionValues, proofData, proofIDs, type Guide, type PreflightIssue, type Values } from './fields.ts'
import { automatic, type NumberedPage } from './batch.ts'

export interface Topic {
  key: string
  title: string
  revision: number
  question: string
  fields: string[]
}
export interface TopicIndex {
  catalogVersion: string
  knowledgeReleaseId: string | null
  items: Topic[]
}
export interface Recommendation extends Topic {
  release: string
  catalog: string
}
export interface Alert extends PreflightIssue {
  slot?: number
  kind: '矛盾' | '材料' | '待补填' | '核对'
}
export interface Repair {
  source: string
  value: string
  changes: { fieldId: string; before: string }[]
}
const uuid = /^[a-f\d]{8}-(?:[a-f\d]{4}-){3}[a-f\d]{12}$/i
const frozen = /^(form_t1_15_total$|form_t3_0[789]_)/
const material = /^form_t5_\d+_(?:provided|filename)$|_proof$|_attachment$/

/**
 * 用途 核实索引为同版目录，限制用户主动查阅时可以发送的问法。
 * 参数 raw 为只读目录响应，version 为当前助手指引版本。
 * 返回值 完整目录，结构、版本或问法异常时抛错，不沿用旧版本。
 */
export function parseTopics(raw: TopicIndex, version: string): TopicIndex {
  const keys = new Set<string>()
  if (!version || raw?.catalogVersion !== version || !Array.isArray(raw.items) ||
      raw.items.length > 256 || (!raw.items.length ? raw.knowledgeReleaseId !== null :
        typeof raw.knowledgeReleaseId !== 'string' || !uuid.test(raw.knowledgeReleaseId))) {
    throw new Error('填报知识版本不匹配')
  }
  for (const item of raw.items) {
    if (!item || Object.keys(item).length !== 5 || typeof item.key !== 'string' ||
        !/^[a-z][a-z0-9_.-]{0,79}$/.test(item.key) || keys.has(item.key) ||
        !Number.isSafeInteger(item.revision) || item.revision < 1 ||
        typeof item.title !== 'string' || !item.title.trim() ||
        typeof item.question !== 'string' || !item.question.trim() ||
        item.question !== item.question.trim() || /\p{Cc}/u.test(item.question) ||
        Array.from(item.question).length > 500 || !Array.isArray(item.fields) ||
        item.fields.some(id => typeof id !== 'string' || !/^[a-zA-Z0-9_]+$/.test(id))) {
      throw new Error('填报主题无效')
    }
    keys.add(item.key)
  }
  return raw
}

/**
 * 用途 校验任务绑定的资源及生效的主题清单，两个请求都不携带草稿。
 * 参数 resourceVersion 为任务使用的指引资源，signal 用于取消旧任务请求。
 * 返回值 可用目录，任一服务失效或版本不符时拒绝匹配。
 */
export async function loadTopics(resourceVersion: string, signal: AbortSignal) {
  const root = '/operator/filing-assistant/'
  const options = { apiRoot: '/api' as const, signal }
  const [resources, topics] = await Promise.all([
    api<{ resourceVersion: string; guideVersion: string }>(root + 'resources', options),
    api<TopicIndex>(root + 'knowledge/filing-topics', options),
  ])
  if (!resourceVersion || resources.resourceVersion !== resourceVersion) throw new Error('资源已变更')
  return parseTopics(topics, resources.guideVersion)
}

// 仅给已生效主题排序。无直接锚点的复合栏位沿用页面键，不在客户端保存知识正文。
const related: [RegExp, string[]][] = [
  [/^form_cover_unit_name$|^form_t1_01_|^report_sign_unit$/, ['kw2-entity', 'legal-unit']],
  [/^form_t2_01_|^report_(title|conclusion|summary)_name$/, ['kw2-object', 'report-name']],
  [/^form_cover_unit_name$/, ['cover-number', 'form-integrity', 'form-basis']],
  [/^form_cover_date$/, ['kw2-deadline', 'receiver', 'form-copies']],
  [/^form_t2_01_system_name$/, ['object-number']],
  [/^form_t2_03_type$/, ['form-scope']],
  [/^form_t5_01_/, ['kw2-topology', 'topology-file']],
  [/^form_t5_/, ['kw2-materials']],
  [/^form_t3_01_|^report_(information_level|summary_information)/, ['kw2-business']],
  [/^form_t3_02_|^report_(service_level|summary_service)/, ['kw2-service']],
  [/^form_t3_03_|^report_(conclusion|summary)_level/, ['kw2-final', 'grade-crosscheck']],
  [/^form_t6_07_(units|records)$/, ['records-unit', 'kw2-amount']],
  [/^form_t6_1[01]_/, ['kw2-flow', 'data-flow']],
  [/^form_t4_cloud_/, ['kw2-cloud', 'kw2-tenant']],
  [/^form_t4_mobile_/, ['kw2-mobile']],
  [/^form_t3_04_/, ['kw2-classified', 'kw2-deadline']],
  [/^form_t2_08_/, ['kw2-commissioned', 'kw2-deadline']],
  [/^report_sign_date$/, ['kw2-stamp', 'report-sign']],
  [/_other$/, ['kw2-other', 'form-other']],
]

/**
 * 用途 按当前选择、问题涉及的栏目和发布证据的字段关联推荐主题。
 * 参数 items 为有效主题，ids 为按优先级排列的字段，values 仅用于本机判断选项，
 * index 提供模板选项代码。
 * 返回值 去重且按优先级排列的主题，不生成新的问题或回答。
 */
export function matchTopics(
  items: Topic[], ids: string[], values: Values, index?: Map<string, Guide>,
) {
  const keys = new Set<string>()
  const role = 'form_t4_cloud_role'
  const usage = 'form_t4_cloud_used'
  const roles = optionValues(index?.get(role)?.validatorRule ?? { type: 'text' }, values[role] ?? '')
  const cloud = optionValues(index?.get(usage)?.validatorRule ?? { type: 'text' }, values[usage] ?? '')
  const tenant = roles.includes('云服务客户') && !cloud.includes('否')
  for (const id of ids) {
    if (frozen.test(id)) continue
    const choices = optionValues(index?.get(id)?.validatorRule ?? { type: 'text' }, values[id] ?? '')
    if (id === 'form_t6_07_units' && choices.includes('容量') && !choices.includes('个人信息条数')) continue
    if (id === 'form_t2_03_technology') {
      if (choices.includes('移动互联技术')) keys.add('kw2-mobile')
      if (choices.includes('云计算技术')) keys.add('kw2-cloud')
    }
    if (id.startsWith('form_t4_cloud_') && tenant) {
      keys.add('kw2-tenant')
    }
    for (const [pattern, matches] of related) {
      if (pattern.test(id)) matches.forEach(key => keys.add(key))
    }
    items.filter(item => item.fields.includes(id)).forEach(item => keys.add(item.key))
  }
  if (!tenant && (roles.length || cloud.includes('否'))) keys.delete('kw2-tenant')
  const available = new Map(items.map(item => [item.key, item]))
  return [...keys].map(key => available.get(key)).filter((item): item is Topic => !!item)
}

/**
 * 用途 只保留适用的预检问题，按真实表六槽位定位，不将所有空白必填项视为缺材料。
 * 参数 issues 是现有规则的结果，pages 是同次预检快照，index 为当前指引，full 表示包含普通空白必填项。
 * 返回值 按矛盾、材料、补填及其他风险排列的提示。
 */
export function collectAlerts(issues: PreflightIssue[], pages: NumberedPage[], index: Map<string, Guide>, full = false) {
  const guides = [...index.values()]
  const values = pages[0]!.values
  const inactive = inactiveFields(guides, values)
  const found = new Map<string, Alert>()
  const alerts = [...issues]
  for (const id of proofIDs) {
    if (!index.has(id) || inactive.has(id) || proofData.test(values[id] ?? '')) continue
    if (!issues.some(issue => issue.fieldId === id)) {
      alerts.push({ fieldId: id, code: 'missing', message: '草稿中没有有效的证明图片，请核实是否需要随附。' })
    }
  }
  for (const field of guides) {
    const id = field.fieldId
    if (/^form_t5_\d+_provided$/.test(id) && !inactive.has(id) && !values[id]?.trim()) {
      alerts.push({ fieldId: id, code: 'missing', message: '表五已适用，请根据实际随附材料选择有或无。' })
    }
  }
  const sheetStates = new Map<number, Set<string>>([[0, inactive]])
  for (const issue of alerts) {
    const id = issue.fieldId
    const field = index.get(id)
    if (!field || automatic.test(id) || frozen.test(id) || issue.relatedFieldIds?.some(key => frozen.test(key))) continue
    const n = issue.sheetIndex ?? 0
    const page = pages[n]
    if (!page) continue
    const sheet = [id, ...issue.relatedFieldIds ?? []].some(key => key.startsWith('form_t6_'))
    if (sheet && !sheetStates.has(n)) sheetStates.set(n, inactiveFields(guides, page.values))
    if ((id.startsWith('form_t6_') ? sheetStates.get(n)! : inactive).has(id)) continue
    const kind = alertKind(field, issue, values, guides) ?? (full ? '待补填' : undefined)
    if (!kind) continue
    const key = JSON.stringify([sheet ? page.slot : null, id, issue.code, issue.message,
      [...new Set(issue.relatedFieldIds)].sort()])
    found.set(key, { ...issue, kind, slot: sheet ? page.slot : undefined })
  }
  const priority = { 矛盾: 0, 材料: 1, 待补填: 2, 核对: 3 }
  return [...found.values()].sort((a, b) => priority[a.kind] - priority[b.kind])
}

/**
 * 用途 区分条件触发、同事实缺项和真正的矛盾。
 * 参数 field 是主栏，issue 是预检提示，values 是当前对象，guides 为字段目录。
 * 返回值 展示分类，未触发的普通空白字段不主动打扰。
 */
function alertKind(field: Guide, issue: PreflightIssue, values: Values, guides: Guide[]): Alert['kind'] | undefined {
  if (issue.code === 'conflict' || issue.code === 'level') return '矛盾'
  if (material.test(field.fieldId)) return '材料'
  if (issue.code !== 'missing') return '核对'
  if (field.showWhen?.required || issue.relatedFieldIds?.length ||
      (field.fact && guides.some(g => g.fact === field.fact && values[g.fieldId]?.trim()))) return '待补填'
  return undefined
}

/**
 * 用途 根据指引的统一事实组生成待选方案，只允许已有名称，不代填等级、日期或证明。
 * 参数 issue 为提示，values 为本对象快照，index 为指引，objectCount 为任务内对象数。
 * 返回值 可供逐项核对的来源和所有变动栏，多对象共享单位交给原有事实管理。
 */
export function repairOptions(issue: PreflightIssue, values: Values, index: Map<string, Guide>, objectCount: number) {
  const fact = index.get(issue.fieldId)?.fact
  if (issue.code !== 'missing' && issue.code !== 'conflict') return []
  if (fact !== 'object' && !(fact === 'unit' && objectCount === 1)) return []
  const group = [...index.values()].filter(guide => guide.fact === fact)
  const choices = new Map<string, Repair>()
  for (const source of group) {
    const value = values[source.fieldId]?.trim()
    if (!value || choices.has(value) ||
        group.some(field => Array.from(value).length < (field.validatorRule.min_length ?? 1))) continue
    const changes = group.filter(g => (values[g.fieldId] ?? '') !== value)
      .map(g => ({ fieldId: g.fieldId, before: values[g.fieldId] ?? '' }))
    if (changes.length) choices.set(value, { source: source.fieldId, value, changes })
  }
  return [...choices.values()]
}
