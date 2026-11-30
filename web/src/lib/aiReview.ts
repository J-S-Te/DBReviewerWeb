export type AiReviewPriority = 'P0' | 'P1' | 'P2' | 'GAP'
export type AiReviewDecision = 'CONFIRMED' | 'DISMISSED' | 'NEEDS_CHECK'
export type AiReviewTab = 'finding' | 'gap'

export const priorityLabels: Record<AiReviewPriority, string> = {
  P0: 'P0 严重', P1: 'P1 较高', P2: 'P2 一般', GAP: '解析缺口',
}
export const decisionLabels: Record<AiReviewDecision, string> = {
  CONFIRMED: '已确认', DISMISSED: '已驳回', NEEDS_CHECK: '待核实',
}
export const runStatusLabels: Record<string, string> = {
  QUEUED: '排队中', PARSING: '解析中', REVIEWING: '审核中',
  COMPLETED: '审核完成', COMPLETED_WITH_GAPS: '审核完成（存在解析缺口）', FAILED: '审核失败',
}

export interface AiReviewQuote {
  pageNo: number
  role: 'PRIMARY' | 'RELATED'
  quote: string
}

export interface AiReviewNumbers {
  printed: string
  computed: string
  difference: string
}

export interface AiReviewDecisionRecord {
  decision: AiReviewDecision
  comment: string
  decidedBy: string
  decidedAt: string
}

export interface AiReviewItem {
  itemId: string
  itemType: 'FINDING' | 'GAP'
  ruleId: string
  kind: string
  priority: AiReviewPriority
  title: string
  observed: string
  expected: string
  reason: string
  suggestedAction: string
  numbers?: AiReviewNumbers
  primaryPage: number | null
  pages: number[]
  quotes: AiReviewQuote[]
  decision?: AiReviewDecisionRecord
}

export interface AiReviewPageCount {
  p0: number
  p1: number
  p2: number
  gap: number
}

export interface AiReviewSummary {
  sourcePageCount: number
  processedPageCount: number
  findingTotal: number
  p0Count: number
  p1Count: number
  p2Count: number
  gapTotal: number
  pendingDecisionCount: number
}

export interface AiReviewRun {
  runId: string
  caseId: string
  attachmentId: string
  reportSha256: string
  status: string
  startedAt: string
  finishedAt: string
  summary: AiReviewSummary
  pageIssueCounts: Map<number, AiReviewPageCount>
  limitations: string[]
  items: AiReviewItem[]
}

export interface AiReviewFilters {
  tab: AiReviewTab
  priority: AiReviewPriority | 'ALL'
  decision: AiReviewDecision | 'PENDING' | 'ALL'
  currentPageOnly: boolean
  page: number
}

interface RawRecord { [key: string]: unknown }

const isRecord = (value: unknown): value is RawRecord =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

/** 用途 读取服务端文字字段，缺失时返回空串。 */
const text = (value: unknown): string => typeof value === 'string' ? value : ''

/** 用途 读取非负整数字段，缺失时返回零。 */
const count = (value: unknown): number =>
  typeof value === 'number' && Number.isInteger(value) && value >= 0 ? value : 0

/**
 * 用途 把服务端的页级问题计数对象转成按页排序的映射，非法页号会被丢弃。
 * 参数 value 为 `page_issue_counts` 原始对象。
 * 返回值 以物理页号（1 起）为键的计数映射。
 */
export function readPageIssueCounts(value: unknown): Map<number, AiReviewPageCount> {
  const pages = new Map<number, AiReviewPageCount>()
  if (!isRecord(value)) return pages
  for (const [key, entry] of Object.entries(value)) {
    const page = Number(key)
    if (!Number.isInteger(page) || page < 1 || !isRecord(entry)) continue
    pages.set(page, {
      p0: count(entry.finding_p0), p1: count(entry.finding_p1),
      p2: count(entry.finding_p2), gap: count(entry.gap),
    })
  }
  return pages
}

/**
 * 用途 解析单条问题的页码与原文摘录，非报告页锚点不会进入跳转数组。
 * 参数 value 为服务端返回的单条问题。
 * 返回值 主跳页、关联页数组与逐页摘录。页码非法时主跳页为空。
 */
function readPages(value: RawRecord) {
  const raw = Array.isArray(value.pages) ? value.pages : []
  const pages = [...new Set(raw.filter((page): page is number =>
    typeof page === 'number' && Number.isInteger(page) && page >= 1))]
  pages.sort((left, right) => left - right)
  const quotes: AiReviewQuote[] = []
  if (Array.isArray(value.page_quotes)) {
    for (const entry of value.page_quotes) {
      if (!isRecord(entry)) continue
      const page = typeof entry.page_no === 'number' ? entry.page_no : 0
      if (!Number.isInteger(page) || page < 1) continue
      const role = entry.role === 'PRIMARY' ? 'PRIMARY' : 'RELATED'
      quotes.push({ pageNo: page, role, quote: text(entry.quote).slice(0, 200) })
    }
  }
  const primary = typeof value.primary_page === 'number' && Number.isInteger(value.primary_page) &&
    value.primary_page >= 1 ? value.primary_page : null
  return { primaryPage: primary, pages, quotes }
}

/**
 * 用途 解析人工判定记录，未判定或状态无法识别时按未处理处理。
 * 参数 value 为 `human_decision` 字段。
 * 返回值 人工判定记录或未定义。
 */
function readDecision(value: unknown): AiReviewDecisionRecord | undefined {
  if (!isRecord(value)) return undefined
  const decision = value.decision
  if (decision !== 'CONFIRMED' && decision !== 'DISMISSED' && decision !== 'NEEDS_CHECK') return undefined
  return {
    decision, comment: text(value.comment), decidedBy: text(value.decided_by),
    decidedAt: text(value.decided_at),
  }
}

/**
 * 用途 把一条页面级问题拍平为前端可直接渲染的结构。
 * 参数 value 为服务端 `items[]` 中的一项。
 * 返回值 问题项；缺少标题和标识的条目会被调用方过滤掉。
 */
export function readItem(value: unknown): AiReviewItem | undefined {
  if (!isRecord(value)) return undefined
  const itemId = text(value.item_id)
  const title = text(value.title)
  if (!itemId || !title) return undefined
  const priority = value.priority
  const numbers = isRecord(value.numeric_summary) ? {
    printed: text(value.numeric_summary.printed_total),
    computed: text(value.numeric_summary.computed),
    difference: text(value.numeric_summary.difference),
  } : undefined
  const { primaryPage, pages, quotes } = readPages(value)
  return {
    itemId,
    itemType: value.item_type === 'GAP' ? 'GAP' : 'FINDING',
    ruleId: text(value.rule_id),
    kind: text(value.kind),
    priority: priority === 'P0' || priority === 'P1' || priority === 'P2' ? priority : 'GAP',
    title,
    observed: text(value.observed),
    expected: text(value.expected),
    reason: text(value.reason),
    suggestedAction: text(value.suggested_action),
    numbers: numbers && (numbers.printed || numbers.computed) ? numbers : undefined,
    primaryPage, pages, quotes,
    decision: readDecision(value.human_decision),
  }
}

/**
 * 用途 校验并解析审核批次的完整响应，供页面和单测复用。
 * 参数 value 为 `GET /reports/{id}/ai-review/runs/{runId}` 的响应体。
 * 返回值 已排序的问题列表与页级计数；结构不合法时抛出错误。
 */
export function readRun(value: unknown): AiReviewRun {
  if (!isRecord(value)) throw new Error('审核结果结构无效')
  const runId = text(value.run_id)
  if (!runId) throw new Error('审核批次缺少标识')
  const summary = isRecord(value.summary) ? value.summary : {}
  const items: AiReviewItem[] = []
  if (Array.isArray(value.items)) {
    for (const entry of value.items) {
      const item = readItem(entry)
      if (item) items.push(item)
    }
  }
  return {
    runId,
    caseId: text(value.case_id),
    attachmentId: text(value.attachment_id),
    reportSha256: text(value.report_sha256),
    status: text(value.status),
    startedAt: text(value.started_at),
    finishedAt: text(value.finished_at),
    summary: {
      sourcePageCount: count(summary.source_page_count),
      processedPageCount: count(summary.processed_page_count),
      findingTotal: count(summary.finding_total),
      p0Count: count(summary.p0_count),
      p1Count: count(summary.p1_count),
      p2Count: count(summary.p2_count),
      gapTotal: count(summary.gap_total),
      pendingDecisionCount: count(summary.unreviewed_decision_count),
    },
    pageIssueCounts: readPageIssueCounts(value.page_issue_counts),
    limitations: Array.isArray(value.limitations) ? value.limitations.map(text).filter(Boolean) : [],
    items: sortItems(items),
  }
}

/**
 * 用途 按严重度、主跳页和标题稳定排序，保证不同批次刷新后顺序一致。
 * 参数 items 为任意顺序的问题列表。
 * 返回值 新数组，P0 在前，整报级条目排在同类末尾。
 */
export function sortItems(items: AiReviewItem[]): AiReviewItem[] {
  const rank: Record<AiReviewPriority, number> = { P0: 0, P1: 1, P2: 2, GAP: 3 }
  const pageRank = (item: AiReviewItem) => item.primaryPage ?? Number.MAX_SAFE_INTEGER
  return [...items].sort((left, right) =>
    rank[left.priority] - rank[right.priority] ||
    pageRank(left) - pageRank(right) ||
    left.title.localeCompare(right.title, 'zh-Hans-CN'))
}

/**
 * 用途 按页签、级别、处置状态和当前页联动筛选问题。
 * 参数 items 为全量问题，filters 为面板上的筛选条件。
 * 返回值 过滤后的问题列表，保持原有排序。
 */
export function filterItems(items: AiReviewItem[], filters: AiReviewFilters): AiReviewItem[] {
  return items.filter(item => {
    if ((item.itemType === 'GAP' ? 'gap' : 'finding') !== filters.tab) return false
    if (filters.priority !== 'ALL' && item.priority !== filters.priority) return false
    if (filters.decision === 'PENDING') {
      if (item.decision) return false
    } else if (filters.decision !== 'ALL' && item.decision?.decision !== filters.decision) return false
    if (filters.currentPageOnly && !item.pages.includes(filters.page)) return false
    return true
  })
}

/**
 * 用途 统计当前批次各处置状态数量，用于底栏和进度条。
 * 参数 items 为全量问题。
 * 返回值 已确认、已驳回、待处理与总数。
 */
export function decisionTally(items: AiReviewItem[]) {
  let confirmed = 0
  let dismissed = 0
  for (const item of items) {
    if (item.decision?.decision === 'CONFIRMED') confirmed += 1
    else if (item.decision?.decision === 'DISMISSED') dismissed += 1
  }
  return { confirmed, dismissed, pending: items.length - confirmed - dismissed, total: items.length }
}

/**
 * 用途 列出所有存在问题的物理页，供页地图和上一页/下一页问题页跳转使用。
 * 参数 run 为已解析的审核批次。
 * 返回值 升序页号数组。
 */
export function issuePages(run: AiReviewRun): number[] {
  return Array.from(run.pageIssueCounts.keys()).sort((left, right) => left - right)
}

/**
 * 用途 在问题页序列中查找当前位置之后或之前的相邻页。
 * 参数 pages 为升序问题页，current 为当前页，direction 为跳转方向。
 * 返回值 相邻问题页号，已到端点时返回空。
 */
export function neighborPage(pages: number[], current: number, direction: 1 | -1): number | null {
  const ordered = direction === 1 ? pages : [...pages].reverse()
  for (const page of ordered) {
    if (direction === 1 ? page >= current + 1 : page <= current - 1) return page
  }
  return null
}

/**
 * 用途 汇总某一页的问题严重度，用于页地图和页签上的颜色标记。
 * 参数 counts 为该页的分级计数。
 * 返回值 最高严重度，无问题时为空。
 */
export function pageSeverity(counts: AiReviewPageCount | undefined): AiReviewPriority | null {
  if (!counts) return null
  if (counts.p0 > 0) return 'P0'
  if (counts.p1 > 0) return 'P1'
  if (counts.p2 > 0) return 'P2'
  if (counts.gap > 0) return 'GAP'
  return null
}

/**
 * 用途 把已确认问题整理成可直接粘贴到退回补正意见的条目。
 * 参数 items 为全量问题。
 * 返回值 按主跳页排序的意见条目，无确认项时为空数组。
 */
export function correctionLines(items: AiReviewItem[]): string[] {
  const confirmed = items.filter(item => item.decision?.decision === 'CONFIRMED')
  const sorted = [...confirmed].sort((left, right) =>
    (left.primaryPage ?? Number.MAX_SAFE_INTEGER) - (right.primaryPage ?? Number.MAX_SAFE_INTEGER))
  return sorted.map((item, index) => {
    const where = item.primaryPage ? `第 ${item.primaryPage} 页` : '整报级'
    const action = item.suggestedAction || item.title
    return `${index + 1}. ${where}：${item.title}——${action}`
  })
}

/**
 * 用途 生成退回补正意见全文，供复制到案件办理意见。
 * 参数 items 为全量问题，reportTitle 为报告名称。
 * 返回值 多行文本，无确认项时为空串。
 */
export function correctionDraft(items: AiReviewItem[], reportTitle: string): string {
  const lines = correctionLines(items)
  if (!lines.length) return ''
  const head = reportTitle ? `《${reportTitle}》智能审阅意见：` : '智能审阅意见：'
  return [head, ...lines].join('\n')
}

/**
 * 用途 在本地覆盖单条问题的人工判定，保持列表顺序不变。
 * 参数 items 为全量问题，itemId 为目标条目，decision 为新判定。
 * 返回值 新数组；条目不存在时返回原数组引用。
 */
export function applyDecision(items: AiReviewItem[], itemId: string,
  decision: AiReviewDecisionRecord): AiReviewItem[] {
  let hit = false
  const next = items.map(item => {
    if (item.itemId !== itemId) return item
    hit = true
    return { ...item, decision }
  })
  return hit ? next : items
}

/**
 * 用途 判断审核批次对应的原件是否已被报告重传替换。
 * 参数 run 为审核批次，currentSha256 为当前报告正文附件的哈希。
 * 返回值 两者都有值且不一致时为真。
 */
export function runIsStale(run: AiReviewRun, currentSha256: string): boolean {
  const expected = run.reportSha256.trim().toLowerCase()
  const actual = currentSha256.trim().toLowerCase()
  return expected !== '' && actual !== '' && expected !== actual
}

/**
 * 用途 把 PDF.js 打开原件时的异常翻译成监管员能理解的提示。
 * 参数 error 为阅读器捕获的异常，读取其异常名与 HTTP 状态。
 * 返回值 接口未接入、文件无效、需要密码或通用失败对应的中文提示。
 */
export function pdfFailureText(error: unknown): string {
  const source = (typeof error === 'object' ? error : {}) as { name?: unknown; status?: unknown }
  const name = typeof source.name === 'string' ? source.name : ''
  const status = typeof source.status === 'number' ? source.status : 0
  if (status === 403 || status === 404 || name === 'UnexpectedResponseException'
    || name === 'MissingPDFException') {
    return '原件预览接口尚未接入本环境，暂时无法查看报告原件。'
  }
  if (name === 'InvalidPDFException') return '报告原件不是有效的 PDF 文件，请在报告详情重新上传。'
  if (name === 'PasswordException') return '报告原件已加密，请先在上传前解除密码保护。'
  return '连接业务服务失败，请稍后重试。'
}
