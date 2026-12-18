import { automatic, type Batch } from './batch.ts'
import { proofIDs, type Guide, type Values } from './fields.ts'
import type { PortalFiling } from './portal.ts'
import { guideSignature } from './guidanceState.ts'
import {
  correctionFilingSummary, type AppliedCorrectionDifference, type CorrectionExpected, type CorrectionStateV1,
} from './correctionState.ts'

interface CorrectionTask {
  fieldId: string
  quote: string
  title: string
  advice: string
  confirmed?: Values
}

export interface PortalState {
  text: string
  selected?: PortalFiling
  opinionSource?: PortalFiling
  planOpinionAt?: string
  plan?: ReturnType<typeof correctionPlan>
  sheet?: Batch['objects'][number]['sheets'][number]
  opinionEventAt?: string
  applied: AppliedCorrectionDifference[]
  links: Set<string>
}

interface AccountCorrections {
  subjects: WeakMap<object, PortalState>
  links: Set<string>
}

const sessions = new WeakMap<Batch, Map<string, AccountCorrections>>()

/**
 * 用途 关闭面板后在当前页继续补正，按账号、单位及对象引用隔离，删除对象后可回收。
 * 参数 owner 为当前账号及单位的键，batch 为当前草稿批次。
 * 返回值 仅存于内存的面板状态，不参与草稿序列化。
 */
export function portalState(owner: string, batch: Batch): PortalState {
  const subject = batch.objects[batch.selected]!
  const accounts = sessions.get(batch) ?? new Map<string, AccountCorrections>()
  // 同一办理链接只为进入时的对象建单，切换对象后仍可主动选择同一备案。
  const account = accounts.get(owner) ?? {
    subjects: new WeakMap<object, PortalState>(), links: new Set<string>(),
  }
  const state = account.subjects.get(subject) ?? { text: '', applied: [], links: account.links }
  account.subjects.set(subject, state)
  accounts.set(owner, account)
  sessions.set(batch, accounts)
  return state
}

// 仅匹配含义明确的常用说法，字段仍须在本版指引中存在。
const locations: [RegExp, string][] = [
  [/单位名称|备案单位/, 'form_t1_01_unit_name'],
  [/社会信用代码/, 'form_t1_02_credit_code'],
  [/单位地址/, 'form_t1_03_address'],
  [/本次备案数量|本次备案.*合计/, 'form_t1_14_total'],
  [/累计.*数量|定级对象总数/, 'form_t1_15_total'],
  [/系统名称|定级对象名称/, 'form_t2_01_system_name'],
  [/业务描述/, 'form_t2_04_business_description'],
  [/服务对象/, 'form_t2_05_users'],
  [/服务范围/, 'form_t2_05_scope'],
  [/投运时间|上线日期/, 'form_t2_08_operation_date'],
  [/定级时间|定级日期/, 'form_t3_04_date'],
  [/最终等级|定级结论|表三\s*03/, 'form_t3_03_level'],
  [/定级结论|结论中的安全保护等级/, 'report_conclusion_level'],
  [/云.*备案证明/, 'form_t4_cloud_proof'],
  [/大数据.*备案证明/, 'form_t4_bigdata_proof'],
  [/拓扑图|网络拓扑/, 'form_t5_01_provided'],
  [/数据名称/, 'form_t6_01_name'],
  [/数据类别/, 'form_t6_03_category'],
  [/数据级别/, 'form_t6_02_grade'],
  [/报告标题|定级对象名称/, 'report_title_name'],
  [/责任主体/, 'report_r01_responsibility'],
  [/承载业务/, 'report_r03_business'],
  [/承载数据/, 'report_r04_data'],
  [/系统服务描述|服务对象.*报告|报告.*服务对象/, 'report_service_description'],
]

/**
 * 用途 将同一条退回意见中的损害分析、分项等级和矩阵核对分别定位。
 * 参数 quote 为一条退回意见，guides 为当前版本可定位的字段。
 * 返回值 带原文的补正任务；无法判定的位置交由用户手工指定。
 */
function decompose(quote: string, guides: Map<string, Guide>): CorrectionTask[] {
  const tasks: CorrectionTask[] = []
  /**
   * 用途 仅对现行指引存在的字段创建任务，保留同栏不同核对目标。
   * 参数 fieldId 为候选栏，title 为任务标题，advice 为针对退回原因的建议。
   * 返回值 无。
   */
  function add(fieldId: string, title = '核对填写内容', advice = '') {
    if (guides.has(fieldId)) tasks.push({ fieldId, quote, title, advice })
  }
  for (const [kind, number, subject, matches] of [
    ['information', '01', '业务信息', /业务信息|业务影响|表三\s*01|报告\s*表一/],
    ['service', '02', '系统服务', /系统服务|服务中断|表三\s*02|报告\s*表二/],
  ] as const) {
    if (!matches.test(quote)) continue
    if (/损害程度|侵害程度|影响|实际后果|服务中断/.test(quote)) {
      add('report_' + kind + '_damage', '补充' + subject + '影响范围',
        '结合承载业务说明受影响的对象、范围和持续时间，无法确认的数字请先核实。')
      add('report_' + kind + '_damage', '说明损害的实际后果',
        '说明具体损失、服务影响及恢复难度，再核对侵害程度的判断依据。')
    }
    if (/侵害客体|损害客体|侵害的客体/.test(quote)) {
      add('report_' + kind + '_subject')
      if (quote.includes('表三')) add('form_t3_' + number + '_impact')
    }
    if (/表三|等级|矩阵/.test(quote)) {
      add('form_t3_' + number + '_level', '核对' + subject + '等级')
      add('report_' + kind + '_matrix', '核对' + subject + '矩阵')
    }
  }
  for (const [pattern, fieldId] of locations) if (pattern.test(quote)) add(fieldId)
  if (!tasks.length) {
    const text = quote.replace(/\s/g, '')
    for (const { fieldId, section } of guides.values()) {
      const chapter = section.replace(/\s/g, '').match(/^报告二（[一二]）[1-4]/)?.[0]
      if (chapter && text.includes(chapter)) add(fieldId)
    }
  }
  if (!tasks.length) tasks.push({ fieldId: '', quote, title: '人工确认补正位置', advice: '' })
  return tasks
}

/**
 * 用途 建立退回意见与当时材料的对应关系，保留逐条原文供用户核实。
 * 参数 text 为平台或手动意见，guides 为字段指引，values 为建单时草稿，source 为来源备案。
 * 返回值 任务、完整原文及仅供本页对照的补正前快照。
 */
export function correctionPlan(text: string, guides: Guide[], values: Values, source?: PortalFiling) {
  const fields = new Map(guides.filter(g => !automatic.test(g.fieldId)).map(g => [g.fieldId, g]))
  const parts = text.split(/[。；;\r\n]+|(?=\b\d{1,2}、)/u).map(item => item.trim()).filter(Boolean)
  return {
    original: text, source, before: { ...values },
    tasks: parts.flatMap(item => decompose(item, fields)),
  }
}

/**
 * 用途 根据最新填写内容派生对照和进度，已核对的本栏或关联事实变化时要求重新核对。
 * 参数 plan 为本次补正，values 为当前填写值，guides 为现行指引。
 * 返回值 补正前后对照、当前核对快照和进度，证明图片不作为正文展示。
 */
export function correctionRows(plan: ReturnType<typeof correctionPlan>, values: Values, guides: Guide[]) {
  const fields = new Map(guides.map(g => [g.fieldId, g]))
  return plan.tasks.map(task => {
    const { fieldId, confirmed } = task
    const guide = fields.get(fieldId)
    const before = plan.before[fieldId] ?? ''
    const after = values[fieldId] ?? ''
    const image = proofIDs.includes(fieldId)
    const keys = [fieldId, ...(guide?.contextFields ?? [])]
    const snapshot = Object.fromEntries(keys.map(key => [key, values[key] ?? '']))
    const done = Boolean(confirmed && keys.every(key => confirmed[key] === snapshot[key]))
    return {
      fieldId, task, snapshot, done, changed: before !== after,
      section: guide?.section ?? (fieldId === 'external' ? '线下或其他材料' : '待选择位置'),
      advice: task.advice || guide?.howToFill || '请对照原文确认处理方式。',
      before: image && before ? '已有证明图片' : before,
      after: image && after ? (before === after ? '原证明图片' : '新证明图片') : after,
    }
  })
}

/**
 * 用途 生成可复制的补正说明，只列位置、处理状态和修改类型。
 * 参数 rows 为用户当前看到的补正对照记录。
 * 返回值 不含退回原文、附件及敏感填写值的纯文本。
 */
export function correctionSummary(rows: ReturnType<typeof correctionRows>): string {
  return rows.map((row, index) => {
    const action = row.changed ? '已修改' : '未改动本栏'
    const status = row.done ? '已核对' : '待核对'
    return (index + 1) + '、' + row.section + ' · ' + row.task.title + '（' + action + '，' + status + '）'
  }).join('\n')
}

/**
 * 用途 把本页补正进度规范化为平台任务元数据；只导出公开正式摘要、当前补正原文/计划、完成快照和已应用差异，不读取或调用接口。
 * 参数 state 为本页内存状态，expected 为当前任务/对象/表六/引导，boundSheetIndex 为建单时表六对象在对象内的下标。
 * 返回值 可保存草稿或 null（尚无任何进度）；正式状态是否仍有效由恢复时向平台重新核实。
 */
export function correctionStateSnapshot(state: PortalState, expected: CorrectionExpected, boundSheetIndex = expected.sheetIndex): CorrectionStateV1 | null {
  const allowed = new Set(expected.guides.map(guide => guide.fieldId))
  const tasks = state.plan ? state.plan.tasks.map(task => ({
    fieldId: task.fieldId, quote: task.quote, title: task.title, advice: task.advice,
    confirmed: task.confirmed ? Object.fromEntries(Object.entries(task.confirmed).filter(([id, value]) =>
      allowed.has(id) && typeof value === 'string')) : null,
  })) : []
  const needed = new Set(tasks.map(task => task.fieldId))
  const plan = state.plan ? {
    original: state.plan.original,
    source: state.plan.source ? correctionFilingSummary(state.plan.source) : null,
    opinionEventAt: state.planOpinionAt ?? '',
    // 保留全部普通字段建单前值以支持之后调整任务位置；证明图仅在本任务实际引用时保留，避免无关附件重复占用草稿体积。
    before: Object.fromEntries(Object.entries(state.plan.before).filter(([id, value]) => allowed.has(id) && typeof value === 'string' &&
      (needed.has(id) || !proofIDs.includes(id)))),
    tasks,
  } : null
  const applied = (state.applied ?? []).filter(item => allowed.has(item.fieldId)).map(item => ({ ...item }))
  const links = Array.from(new Set(Array.from(state.links).filter(id =>
    /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(id)))).sort()
  if (!state.text.trim() && !state.selected && !state.opinionSource && !plan && !applied.length && !links.length) return null
  return { version: 1, taskId: expected.taskId, objectIndex: expected.objectIndex, sheetIndex: boundSheetIndex,
    guideSignature: guideSignature(expected.guides),
    text: state.text, selected: state.selected ? correctionFilingSummary(state.selected) : null,
    opinionSource: state.opinionSource ? correctionFilingSummary(state.opinionSource) : null,
    opinionEventAt: state.opinionEventAt ?? '', plan, applied, links }
}
