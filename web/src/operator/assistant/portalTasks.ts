import { automatic, type Batch } from './batch.ts'
import { inactiveFields, proofIDs, type Guide, type Values } from './fields.ts'
import type { FilingCorrectionItem } from '../../lib/domain.ts'
import type { PublicCorrectionRound } from '../../lib/filingCorrections.ts'
import { loadFiling, returnedOpinionRecord, type PortalFiling } from './portal.ts'
import { draftFingerprint, guideSignature } from './guidanceState.ts'
import {
  correctionFilingSummary, decodeCorrectionState, revalidateCorrectionState,
  type AppliedCorrectionDifference, type CorrectionExpected, type CorrectionStateV1,
} from './correctionState.ts'

export interface CorrectionIssue extends FilingCorrectionItem {
  filingId: string
  returnVersion: number
  itemIndex: number
  fieldId: string
  section: string
  done: boolean
  changed: boolean
}

interface CorrectionTask {
  itemIndex?: number
  fieldId: string
  quote: string
  title: string
  advice: string
  confirmed?: Values | null
}

export interface PortalState {
  text: string
  selected?: PortalFiling
  opinionSource?: PortalFiling
  planOpinionAt?: string
  plan?: ReturnType<typeof correctionPlan>
  sheet?: Batch['objects'][number]['sheets'][number]
  opinionEventAt?: string
  opinionRound?: PublicCorrectionRound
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
 * 用途 优先匹配公开位置，再尝试要求里的唯一栏位，歧义和跨材料位置留给人工指定。
 * 参数 item 为一项公开要求，fields 为当前允许定位的字段。
 * 返回值 对应栏位标识，未取得唯一匹配时为空。
 */
function correctionField(item: FilingCorrectionItem, fields: Map<string, Guide>) {
  const target = item.target.replace(/\s/g, '')
  const exact = [...fields.values()].filter(guide => guide.section.replace(/\s/g, '') === target)
  if (exact.length === 1) return exact[0]!.fieldId
  const report = /报告/.test(target)
  const form = /备案表|表[一二三四五六]/.test(target) && !report
  const table = target.match(/表[一二三四五六]/)?.[0]
  for (const text of [item.target, item.requirement]) {
    const candidates = new Set(decompose(text, fields).map(task => task.fieldId).filter(Boolean))
    if (candidates.size > 1) return ''
    for (const id of candidates) {
      const guide = fields.get(id)!
      if ((report && guide.docType === 'filing_form') || (form && guide.docType === 'grading_report') ||
          (form && table && !guide.section.replace(/\s/g, '').includes(table))) return ''
      return id
    }
  }
  return ''
}

/**
 * 用途 为图片保留可比较的草稿变更标记，避免复制整张证明图片到补正记录。
 * 参数 fieldId 为字段位置，value 为当前填写内容或旧版已保存标记。
 * 返回值 普通栏位原文或图片变更标记，空值保持为空。
 */
function evidence(fieldId: string, value = '') {
  if (!proofIDs.includes(fieldId) || !value || value.startsWith('proof:')) return value
  return 'proof:' + draftFingerprint(value)
}

/**
 * 用途 建立逐项公开要求与材料的对应关系，旧版原文和人工输入沿用自由文本拆解。
 * 参数 text 为平台或手动意见，guides 为字段指引，values 为建单时草稿，source 为来源备案。
 * 参数 round 为本轮有版本的公开事项，逐项保留，不从原文猜测序号。
 * 返回值 任务、完整原文及补正前对照。
 */
export function correctionPlan(
  text: string, guides: Guide[], values: Values, source?: PortalFiling, round?: PublicCorrectionRound,
) {
  const fields = new Map(guides.filter(g => !automatic.test(g.fieldId)).map(g => [g.fieldId, g]))
  const tasks: CorrectionTask[] = round ? round.items.map((item, itemIndex) => ({
    itemIndex, fieldId: correctionField(item, fields), quote: item.requirement, title: item.target, advice: '',
  })) : text.split(/[。；;\r\n]+|(?=\b\d{1,2}、)/u).map(item => item.trim()).filter(Boolean)
    .flatMap(item => decompose(item, fields))
  const before = Object.fromEntries(Object.entries(values).map(([id, value]) => [id, evidence(id, value)]))
  return { original: text, source, before, tasks, round }
}

/**
 * 用途 根据最新填写内容派生逐项对照、人工核对状态和只含位置与修改类型的答复草稿。
 * 参数 plan 为本次补正，values 为当前填写值，guides 为现行指引。
 * 返回值 任务行和复核快照；仅已核对且确有变更的正式事项可产生建议。
 */
export function correctionRows(
  plan: { before: Values; tasks: CorrectionTask[]; round?: PublicCorrectionRound },
  values: Values, guides: Guide[],
) {
  const fields = new Map(guides.map(g => [g.fieldId, g]))
  const inactive = inactiveFields(guides, values)
  return plan.tasks.map((task, index) => {
    const { fieldId, confirmed } = task
    const guide = fields.get(fieldId)
    const before = evidence(fieldId, plan.before[fieldId])
    const after = evidence(fieldId, values[fieldId])
    const image = proofIDs.includes(fieldId)
    const hidden = inactive.has(fieldId)
    const when = guide?.showWhen
    const controls = when ? [when.fieldId, ...(when.fallback ?? [])] : []
    const keys = guide ? [fieldId, ...(guide.contextFields ?? []), ...controls] : []
    const snapshot = Object.fromEntries(keys.map(key => [key, evidence(key, values[key])]))
    const done = Boolean(confirmed && !hidden && (guide || fieldId === 'external') &&
      keys.every(key => Object.hasOwn(confirmed, key) && evidence(key, confirmed[key]) === snapshot[key]))
    const changed = before !== after
    const section = guide?.section ?? (fieldId === 'external' ? '线下或其他材料' : '待选择位置')
    const action = !before ? '补充' : image ? '替换' : '修改'
    const reply = plan.round && task.itemIndex === index && guide && done && after.trim() &&
      before.trim() !== after.trim() ? '填报草稿中，' + section + '已' + action + '，请核对本次送审材料。' : ''
    return {
      fieldId, task, snapshot, done, changed, section, reply, hidden,
      advice: task.advice || guide?.howToFill || '请对照原文确认处理方式。',
      before: image && before ? '已有证明图片' : before,
      after: image && after ? (before === after ? '原证明图片' : '新证明图片') : after,
    }
  })
}

/**
 * 用途 汇总逐项公开要求和核对状态，不向统一清单传递填写值、图片或草稿。
 * 参数 round 为核实的退回轮次，rows 为按公开事项顺序生成的核对行。
 * 返回值 带有原办件、退回版本和原序号的清单。
 */
function issueRows(round: PublicCorrectionRound, rows: ReturnType<typeof correctionRows>): CorrectionIssue[] {
  return round.items.map((item, itemIndex) => {
    const { fieldId, done, changed, section } = rows[itemIndex]!
    return { ...item, filingId: round.filingId, returnVersion: round.returnVersion,
      itemIndex, fieldId: fieldId === 'external' ? '' : fieldId, section, done, changed }
  })
}

/**
 * 用途 为当前任务的关联办件读取尚未建单的公开要求，不自动写入工作草稿。
 * 参数 filingId 为关联原案，unit 为当前单位，guides 为现行指引，signal 用于取消过期读取。
 * 返回值 逐项待办；旧版无可绑定事项返回空列表，无法核实则抛错。
 */
export async function linkedCorrectionItems(
  filingId: string, unit: string, guides: Guide[], signal: AbortSignal,
): Promise<CorrectionIssue[]> {
  const filing = await loadFiling(unit, filingId, signal)
  const { comment, round } = await returnedOpinionRecord(filing, signal)
  if (!round) return []
  const plan = correctionPlan(comment, guides, {}, filing, round)
  return issueRows(round, correctionRows(plan, {}, guides))
}

/**
 * 用途 为统一清单读取已建单的当前公开退回事项，跨设备恢复时必须重核正式轮次。
 * 参数 raw 为补正元数据，expected 为任务上下文，values 为对应表六当前值，signal 用于中止过期请求。
 * 返回值 逐项核对状态；无结构化计划时为空，草稿或轮次无法核实时抛错。
 */
export async function currentCorrectionItems(
  raw: string | undefined, expected: CorrectionExpected, values: Values, signal: AbortSignal,
): Promise<CorrectionIssue[]> {
  const decoded = decodeCorrectionState(raw, expected)
  if (decoded.issue) throw new Error(decoded.issue)
  const saved = decoded.state
  if (!saved?.plan?.round) return []
  const result = await revalidateCorrectionState(saved, expected, signal)
  if (result.status !== 'valid') throw new Error(result.message)
  return issueRows(saved.plan.round, correctionRows(saved.plan, values, expected.guides))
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
    const title = row.task.itemIndex === undefined ? row.task.title : '公开补正项'
    return (index + 1) + '、' + row.section + ' · ' + title + '（' + action + '，' + status + '）'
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
    ...(task.itemIndex !== undefined ? { itemIndex: task.itemIndex } : {}),
    confirmed: task.confirmed ? Object.fromEntries(Object.entries(task.confirmed).filter(([id, value]) =>
      allowed.has(id) && typeof value === 'string').map(([id, value]) => [id, evidence(id, value)])) : null,
  })) : []
  const plan = state.plan ? {
    original: state.plan.original,
    source: state.plan.source ? correctionFilingSummary(state.plan.source) : null,
    opinionEventAt: state.planOpinionAt ?? '',
    ...(state.plan.round ? { round: state.plan.round } : {}),
    before: Object.fromEntries(Object.entries(state.plan.before)
      .filter(([id, value]) => allowed.has(id) && typeof value === 'string')
      .map(([id, value]) => [id, evidence(id, value)])),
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
    opinionEventAt: state.opinionEventAt ?? '', ...(state.opinionRound ? { opinionRound: state.opinionRound } : {}),
    plan, applied, links }
}
