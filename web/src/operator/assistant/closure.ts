import { collectAlerts, matchTopics, type Topic, type Alert, type Repair } from './proactive.ts'
import type { NumberedPage } from './batch.ts'
import type { Guide, PreflightIssue, Values } from './fields.ts'
import type { TaskDeepCheckRecord } from './platformDeepChecks.ts'
import type { CorrectionIssue } from './portalTasks.ts'

export type ReturnFocus = Pick<CorrectionIssue, 'filingId' | 'returnVersion' | 'itemIndex'>
export interface IssueScope {
  taskId: string
  revision: number
  resourceVersion: string
  objectIndex: number
}
export interface TaskIssue {
  objectIndex: number
  origin: '正式退回' | '规则预检' | '单栏核对' | '深度自查' | '跨材料自查' | '检查缺口'
  category: string
  message: string
  fieldId?: string
  slot?: number
  related?: string[]
  evidence?: string[]
  focus?: ReturnFocus
  alert?: Alert
  identity?: string
}

/**
 * 用途 按办件轮次和原始序号保留每一项，手动确认不关闭正式要求。
 * 参数 items 为刚核实的公开事项，objectIndex 为任务中的对象位置，slot 为已绑定的表六位置。
 * 返回值 可返回补正面板的逐项记录。
 */
export function returnRows(items: CorrectionIssue[], objectIndex: number, slot?: number): TaskIssue[] {
  return items.map(item => ({
    objectIndex, origin: '正式退回', slot, fieldId: item.fieldId || undefined,
    category: item.done ? '已核对，待原案办理' : item.changed ? '已修改，待核对' : '待补正',
    message: item.target + ' · ' + item.requirement,
    focus: { filingId: item.filingId, returnVersion: item.returnVersion, itemIndex: item.itemIndex },
  }))
}

/**
 * 用途 沿用随填自查的适用性和定位逻辑，完整清单额外保留普通缺填。
 * 参数 issues 为已核对预检结果，pages 为检查快照，guides 为指引，objectIndex 为对象序号。
 * 返回值 含 AI 遗留风险的可定位问题。
 */
export function ruleRows(issues: PreflightIssue[], pages: NumberedPage[],
  guides: Map<string, Guide>, objectIndex: number): TaskIssue[] {
  return collectAlerts(issues, pages, guides, true).map(alert => ({
    objectIndex, alert, origin: alert.code === 'ai' ? '单栏核对' : '规则预检',
    category: alert.kind, fieldId: alert.fieldId, slot: alert.slot, message: alert.message,
    related: alert.relatedFieldIds, identity: alert.code,
  }))
}

/**
 * 用途 只把同版归档的公开结论和缺口加入清单，关联明细只用于辅助定位。
 * 参数 record 为审核归档，scope 为任务版本，pages 为本对象各张，guides 为指引。
 * 返回值 去除已核对项的结论和检查缺口，归属不符时返回空数组。
 */
export function deepRows(record: TaskDeepCheckRecord, scope: IssueScope,
  pages: NumberedPage[], guides: Map<string, Guide>): TaskIssue[] {
  const { objectIndex } = scope
  if (record.taskId !== scope.taskId || record.objectIndex !== objectIndex ||
      record.resourceVersion !== scope.resourceVersion || record.revision !== scope.revision) return []
  const rows: TaskIssue[] = []
  for (const item of record.conclusions) {
    if (item.conclusion === 'checked') continue
    const matches = record.issues.filter(i => i.ruleId && item.ruleIds?.includes(i.ruleId)
      && (i.message === item.reason || i.issueId === item.id))
    const field = matches.length === 1 ? matches[0]?.field : undefined
    const sheet = field?.startsWith('form_t6_')
    const fieldId = field && guides.has(field) && (!sheet || pages.length === 1) ? field : undefined
    rows.push({
      objectIndex, origin: '深度自查', category: /^(cross_)?defect$/.test(item.conclusion) ? '需整改' : '待核实',
      fieldId, slot: fieldId && sheet ? pages[0]?.slot : undefined, identity: item.id,
      message: [item.title, item.reason, item.change].filter(Boolean).join(' · '),
      evidence: item.evidence.map(e => [e.fileName, e.location, e.quote].filter(Boolean).join(' ')).filter(Boolean),
    })
  }
  const gaps = record.coverage.gaps.map(g => [g.fileName, g.location, g.reason].filter(Boolean).join(' '))
  gaps.push(...record.coverage.limitations)
  if (!gaps.length && record.status === 'partial') gaps.push('本次深度自查覆盖不完整，请查看检查范围。')
  if (!rows.length && (record.coverage.unresolved || record.issues.length)) {
    gaps.push('归档有未归并的明细，请打开深度自查核对。')
  }
  for (const message of gaps) rows.push({ objectIndex, origin: '检查缺口', category: '待核实', message })
  return rows
}

/**
 * 用途 保留不同来源的权威性和证据差异，避免重复显示同一事项。
 * 参数 rows 为各来源的任务记录。
 * 返回值 优先处理公开退回和矛盾的清单。
 */
export function distinctIssues(rows: TaskIssue[]) {
  const unique = new Map<string, TaskIssue>()
  const priority = (row: TaskIssue) => row.focus ? 0 : row.category === '矛盾' ? 1
    : row.origin === '检查缺口' ? 2 : row.category === '待补填' ? 4 : 3
  for (const row of rows) {
    const key = JSON.stringify([row.objectIndex, row.origin, row.focus ?? [
      row.identity, row.fieldId, row.slot, row.message, row.evidence, [...row.related ?? []].sort(),
    ]])
    if (!unique.has(key)) unique.set(key, row)
  }
  return [...unique.values()].sort((a, b) => priority(a) - priority(b))
}

/**
 * 用途 复查已确认写入的名称，要求每个关联栏位均符合预览且检查成功。
 * 参数 plan 为确认的变更，values 为回读值，guides 为当前指引，issues 为新预检结果或缺失。
 * 返回值 仅该组事实的复查结论，不影响正式办件。
 */
export function verifyRepair(plan: Repair, values: Values, guides: Map<string, Guide>, issues?: PreflightIssue[]) {
  if (!issues) return '未完成复查'
  const fact = guides.get(plan.source)?.fact
  const group = [...guides.values()].filter(item => item.fact === fact).map(item => item.fieldId)
  if ((fact !== 'object' && fact !== 'unit') || !plan.value.trim() ||
      plan.changes.some(change => !group.includes(change.fieldId)) ||
      group.some(field => values[field]?.trim() !== plan.value)) return '待重新核实'
  return issues.some(issue => [issue.fieldId, ...issue.relatedFieldIds ?? []].some(id => group.includes(id)))
    ? '仍需整改' : '已复查一致'
}

export interface LiveReview {
  pages: NumberedPage[]
  issues?: PreflightIssue[]
  failed?: boolean
  paused?: boolean
}

/**
 * 用途 逐条核对补正位置的最新规则结果，不把同名的另一张表或人工确认当作证据。
 * 参数 review 为当前快照的自动复查，field 为补正位置，slot 为建单表六在对象内的位置。
 * 返回值 规则核对范围和待处理提示，不清除原始退回要求。
 */
export function correctionReview(review: LiveReview | undefined, field: string, slot: number) {
  if (!field || field === 'external') return '请人工核实线下材料或指定补正位置。'
  if (!review || review.paused) return '自动复查未启用，请在随填自查中恢复核对。'
  if (review.failed) return '规则复查未完成，请在随填自查中重新核对。'
  if (!review.issues) return '正在复查当前内容…'
  const sheet = field.startsWith('form_t6_')
  const page = sheet ? review.pages.find(item => item.slot === slot) : review.pages[0]
  if (!page) return '未找到建单时的表六，请人工核实。'
  const relevant = review.issues.filter(item => (item.fieldId === field || item.relatedFieldIds?.includes(field))
    && (!sheet || review.pages[item.sheetIndex ?? 0]?.slot === slot))
  if (relevant.length) return '仍有提醒 · ' + [...new Set(relevant.map(item => item.message))].join(' / ')
  if (!page.values[field]?.trim()) return '没有可核实的填写值，请核实适用性。'
  return '本栏规则未发现关联问题，请人工核实公开要求和实际附件。'
}

// 行业示例只在本机按明确的业务线索推荐，通用栏目相同不足以判定行业。
const scenarioHints = new Map([
  ['kw3-school', /学校|教务|师生|校园|选课/],
  ['kw3-hospital', /医院|医疗|挂号|门诊/],
  ['kw3-retail', /零售|物流|电商/],
  ['kw3-government', /政务|政务服务|政府门户/],
  ['kw3-factory', /工厂|制造|车间|生产线/],
  ['kw3-transport', /交通|票务|闸机/],
])

/**
 * 用途 在目录已关联的位置中按公开要求或明确业务场景筛选参考，原文只参与本地匹配。
 * 参数 items 为当前目录，ids 为关联字段，values 为当前对象填写值，guides 为指引，message 为提示。
 * 返回值 优先展示有明确场景线索的知识，无法定位时不推断。
 */
export function issueTopics(items: Topic[], ids: string[], values: Values,
  guides: Map<string, Guide>, message: string) {
  const context = [message, values.form_t2_01_system_name, values.form_t2_04_business_description,
    values.report_r03_business].join(' ')
  const explicit: Topic[] = []
  const general: Topic[] = []
  for (const topic of matchTopics(items, ids, values, guides)) {
    const hint = scenarioHints.get(topic.key)
    if (hint) {
      if (hint.test(context)) explicit.push(topic)
    } else general.push(topic)
  }
  return [...explicit, ...general]
}
