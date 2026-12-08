import { auditCheckpointLabel, localizeAuditCheckpointText } from './filingAuditCheckpointLabels.ts'
import {
  filingAuditScopeLabels, filingIssueDecisionLabels, filingIssueSourceLabels, filingIssueStatusLabels,
  filingRuleCheckLabels, filingRuleExecutionLabels, filingRuleReviewLabels, formatTime,
} from './domain.ts'
import type {
  FilingAuditCoverage, FilingAuditIssue, FilingAuditSubcheck, FilingRuleEvidence, FilingRuleReview,
} from './domain.ts'
import { filingReviewRuleId, hasPhysicalFilingLocation, issueReviewCitations, sameFilingCitationPosition } from './filingReviewEvidence.ts'
import type { reviewRows } from './filingReviewEvidence.ts'

type ExportRow = ReturnType<typeof reviewRows>[number]
type ExportContext = {
  title: string
  scope: string
  revision: number
  source?: 'deepseek' | 'local_rules'
  legacyReview?: FilingRuleReview
  coverage?: FilingAuditCoverage
  compact?: boolean
}

const header = [
  '备案对象', '批注范围', '材料版本', '审核项', '记录类型', '状态', '来源',
  '批注内容', '原件出处', '人工结论', '人工备注', '审核人', '审核时间',
]

type ReviewAttention = {
  ruleId?: string
  kind: 'receipt' | 'pending' | 'gap'
  label?: string
  message: string
  status?: FilingAuditSubcheck['status']
  evidence: FilingRuleEvidence[]
}

type PassedEntry = { label: string; details: Set<string>; evidence: FilingRuleEvidence[] }

/**
 * 用途 从同一批结果整理供审阅卡片和 CSV 共用的通过、问题及待核记录。
 * 参数 rows、unassigned、coverage 为当前范围的规则、独立问题及原子回执。
 * compact 为整批结果的展示口径，缩小附件范围时沿用。
 * 返回值 按业务规则归属并保留同一回执原件依据的展示数据。
 */
export function filingReviewPublication<Row extends ExportRow>(rows: readonly Row[], unassigned: readonly FilingAuditIssue[],
  coverage?: FilingAuditCoverage,
  compact = Boolean(coverage?.subchecks?.some(item => item.key.startsWith('core_')) ||
    coverage?.gaps?.some(gap => gap.subcheckKey && gap.subcheckScopeKey)),
) {
  const titles = new Map(coverage?.ruleExecutions?.map(rule => [rule.ruleId, rule.title]))
  for (const { item } of rows) titles.set(item.ruleId, item.title)
  const subchecks = coverage?.subchecks ?? []
  const gaps = coverage?.gaps ?? []
  const passed = subchecks.filter(item => item.status === 'checked')
  const issues = mergeExportIssues([...rows.flatMap(row => row.issues), ...unassigned]).filter(issue =>
    issue.review || !isUnlocatedSummaryPlaceholder(issue) && !matchesDateSubcheck(issue, subchecks) &&
      (issue.source !== 'summary' || !passed.some(item => filingReviewRuleId(item.ruleId, item.key) ===
        filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field) && item.message && equalNote(item.message, issue.message))))
  const visibleIssues = issues.filter(issue => issue.review || issue.source !== 'coverage' ||
    !gaps.some(gap => matchesGapIssue(gap, issue)))
  const attention: ReviewAttention[] = []
  const ruleTitle = (ruleId?: string) => titles.get(ruleId ?? '') ??
    (ruleId === 'carried_data' ? '承载数据准确性' : '未归属到具体规则的事项')

  for (const item of subchecks) {
    if (compact && item.status === 'checked') continue
    const ruleId = filingReviewRuleId(item.ruleId, item.key)
    if (visibleIssues.some(issue => filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field) === ruleId &&
      (!issue.checkKey || issue.checkKey === item.key) && !!item.message &&
      equalNote(issue.message, item.message) && sameEvidenceRange(issue.evidence, item.evidence))) continue
    const label = auditCheckpointLabel(item.key, item.title)
    if (!compact || item.status === 'issue_found' || item.status === 'not_applicable') {
      attention.push({ ruleId, kind: 'receipt', label, message: localizeAuditCheckpointText(item.message ?? ''),
        status: item.status, evidence: item.evidence ?? [] })
      continue
    }
    const gap = gaps.find(entry => entry.subcheckRuleId === item.ruleId && entry.subcheckKey === item.key &&
      (entry.subcheckScopeKey ?? '') === (item.scopeKey ?? ''))
    if (gap && visibleIssues.some(issue => matchesGapIssue(gap, issue))) continue
    attention.push({ ruleId, kind: 'pending', label,
      message: localizeAuditCheckpointText(gap?.reason ?? item.message ?? '未完成'), status: item.status,
      evidence: item.evidence?.length ? item.evidence : gapEvidence(gap) })
  }
  for (const gap of gaps) {
    const represented = subchecks.some(item => item.ruleId === gap.subcheckRuleId && item.key === gap.subcheckKey &&
      (gap.subcheckScopeKey ?? '') === (item.scopeKey ?? ''))
    if (represented || visibleIssues.some(issue => matchesGapIssue(gap, issue))) continue
    attention.push({ ruleId: filingReviewRuleId(gap.subcheckRuleId, gap.subcheckKey),
      kind: compact ? 'pending' : 'gap', label: compact && gap.subcheckKey ? auditCheckpointLabel(gap.subcheckKey) : undefined,
      message: localizeAuditCheckpointText(gap.reason), evidence: gapEvidence(gap) })
  }
  const tableSixNotes = [
    ...issues.filter(issue => (issue.checkKey || issue.field) === 'filing_table_6_count').map(issue => issue.message),
    ...subchecks.filter(item => item.key === 'filing_table_6_count').map(item => item.message ?? ''),
    ...gaps.filter(gap => gap.subcheckKey === 'filing_table_6_count').map(gap => gap.reason),
  ].map(ruleSummaryLineKey).filter(Boolean)
  const summaries = new Map<string, { message: string; show: boolean; detail: boolean }>()
  for (const { item, check } of rows) {
    const represented = passed.filter(subcheck => filingReviewRuleId(subcheck.ruleId, subcheck.key) === item.ruleId)
      .map(subcheck => ruleSummaryLineKey(subcheck.message ?? '')).filter(Boolean)
    if (item.ruleId === 'object_number') represented.push(...tableSixNotes)
    const message = filingRuleSummaryText(check?.message ?? '', represented, check?.status === 'manual')
    const detail = visibleIssues.some(issue => filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field) === item.ruleId) ||
      attention.some(entry => entry.ruleId === item.ruleId && entry.status !== 'checked')
    const show = Boolean(check && message && (check.status === 'pass' ? !compact : !detail))
    summaries.set(item.ruleId, { message, show, detail })
  }
  const passedGroups = filingReviewPassedGroups(rows, passed, ruleTitle)
  const cards = filingReviewCards(rows, visibleIssues, attention, summaries, passedGroups, ruleTitle)
  return { compact, visibleIssues, attention, titles, ruleTitle, summaries, passedGroups, cards }
}

/**
 * 用途 用已发布的逐条问题和待核回执补全大类卡片，并识别已收入通过汇总的空卡。
 * 参数 rows、issues、attention 为当前范围的规则与已发布事项，summaries、passedGroups、title 为规则摘要、通过汇总及标题查询。
 * 返回值 带原规则审核记录和原件引用的卡片；历史结果可以独立于当前规则清单显示。
 */
function filingReviewCards<Row extends ExportRow>(rows: readonly Row[], issues: readonly FilingAuditIssue[],
  attention: readonly ReviewAttention[], summaries: ReadonlyMap<string, { show: boolean; message: string }>,
  passedGroups: readonly { ruleId: string }[], title: (ruleId?: string) => string,
) {
  const rowsByRule = new Map(rows.map(row => [row.item.ruleId, row]))
  const pending = attention.filter(entry => entry.status !== 'checked')
  const issueRuleIds = issues.map(issue => filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field))
  const passed = new Set(passedGroups.map(group => group.ruleId))
  const ruleIds = new Set([...rowsByRule.keys(), ...issueRuleIds, ...pending.map(entry => entry.ruleId)])
  return [...ruleIds].map(ruleId => {
    const row = ruleId === undefined ? undefined : rowsByRule.get(ruleId)
    const ruleIssues = issues.filter((_, index) => issueRuleIds[index] === ruleId)
    const ruleAttention = pending.filter(entry => entry.ruleId === ruleId)
    const summary = ruleId === undefined ? undefined : summaries.get(ruleId)
    const review = row?.item.review
    const substantiveReview = review && (review.status !== 'pending' || review.remark?.trim())
    const emptyManualSummary = row?.check?.status === 'manual' && !summary?.message
    const passedOnly = Boolean(row && (passed.has(row.item.ruleId) || emptyManualSummary) && !substantiveReview &&
      !ruleIssues.length && !ruleAttention.some(entry => entry.status !== 'not_applicable') && !summary?.show &&
      !row.check?.topologyComparisons?.some(comparison => comparison.status !== 'matched'))
    return { ruleId, title: title(ruleId), row, issues: ruleIssues, attention: ruleAttention, passedOnly }
  })
}

/**
 * 用途 将当前可见的审核结论和已保存意见整理为可下载的 CSV。
 * 参数 rows、unassigned 为页面已筛选的规则和未归属事项，context 为备案及批注范围。
 * 返回值 CSV 内容和文件名；没有审核记录时返回空。
 */
export function buildFilingReviewDownload(rows: readonly ExportRow[], unassigned: readonly FilingAuditIssue[],
  context: ExportContext,
) {
  const records: string[][] = []
  const ruleSource = context.source === 'deepseek' ? 'AI 规则级预审' : '规则预审'
  const model = filingReviewPublication(rows, unassigned, context.coverage, context.compact)
  const { compact, visibleIssues, titles, ruleTitle } = model
  for (const { item, check, citations } of rows) {
    const summary = model.summaries.get(item.ruleId)
    const saved = item.review
    const showSummary = Boolean(check && summary?.message &&
      (compact ? summary.show && !summary.detail : summary.show || saved))
    if (showSummary || saved) {
      records.push([
        item.title, '规则结论', showSummary && check ? filingRuleCheckLabels[check.status] : '',
        showSummary ? ruleSource : '', showSummary ? (summary?.message ?? '') : '',
        showSummary ? citations.map(formatCitation).join('\n') : '', ...savedRuleReview(saved),
      ])
    }
  }
  if (compact) {
    for (const group of model.passedGroups) {
      const notes = group.entries.map(entry => [entry.label, ...entry.details].join(' · '))
      const anchors = new Set(group.entries.flatMap(entry => entry.evidence.map(evidence => formatCitation({ evidence }))))
      records.push([group.title, '已通过汇总', '已通过', '原件核验',
        notes.join('\n'), [...anchors].filter(Boolean).join('\n'), '', '', '', ''])
    }
  }
  for (const issue of visibleIssues) records.push(issueCells(ruleTitle(filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field)), issue))

  const pending = new Map<string | undefined, { notes: Map<string, Set<string>>; anchors: Set<string> }>()
  for (const entry of model.attention) {
    const anchor = entry.evidence.map(evidence => formatCitation({ evidence })).join('\n')
    if (entry.kind === 'receipt') {
      records.push([titles.get(entry.ruleId ?? '') ?? (entry.ruleId === 'carried_data' ? ruleTitle(entry.ruleId) : entry.label ?? ''),
        '子项回执', entry.status ? filingRuleExecutionLabels[entry.status] : '', '本地核验',
        [entry.label, entry.message].filter(Boolean).join(' · '), anchor, '', '', '', ''])
    } else if (entry.kind === 'gap') {
      records.push([ruleTitle(entry.ruleId), '覆盖缺口', '未完成', '覆盖缺口', entry.message, anchor, '', '', '', ''])
    } else {
      const group = pending.get(entry.ruleId) ?? { notes: new Map(), anchors: new Set() }
      const labels = group.notes.get(entry.message) ?? new Set<string>()
      if (entry.label) labels.add(entry.label)
      group.notes.set(entry.message, labels)
      if (anchor) group.anchors.add(anchor)
      pending.set(entry.ruleId, group)
    }
  }
  for (const [ruleId, group] of pending) {
    const notes = [...group.notes].map(([message, labels]) =>
      labels.size ? [...labels].join('、') + ' · ' + message : message)
    records.push([ruleTitle(ruleId), '待核事项', '待核实', '覆盖回执',
      notes.join('\n'), [...group.anchors].join('\n'), '', '', '', ''])
  }
  if (context.legacyReview) {
    records.push(['系统信息和单位信息', '历史人工审核', '', '', '', '', ...savedRuleReview(context.legacyReview)])
  }
  if (!records.length) return

  const common = [context.title, context.scope, String(context.revision)]
  const lines = [csvRow(header), ...records.map(record => csvRow([...common, ...record]))]
  const base = [context.title, context.scope].filter(Boolean).join('-').replace(/[<>:"/\\|?*\u0000-\u001f]/gu, '-')
  return { text: '\ufeff' + lines.join('\r\n') + '\r\n', fileName: [...base].slice(0, 58).join('') + '-审核批注.csv' }
}

/**
 * 用途 归一摘要行的排版标记，便于识别已发布的同一句结论。
 * 参数 line 为原有规则说明或已归属的子项结论。
 * 返回值 忽略分行序号、状态标记及末尾标点的比较键。
 */
function ruleSummaryLineKey(line: string) {
  return line.normalize('NFKC').replace(/^\s*(?:\d+[.、)]\s*)?(?:【[^】]+】\s*)?/u, '')
    .replace(/\s+/gu, '').replace(/[。.!！]+$/u, '')
}

// 历史接口仍会返回已入库的旧摘要，使用相同的模板判定清理页面和下载。
const summaryPlaceholders = new Set([
  '原件内有独立事项需继续核实',
  '请核对原件中本项的实填内容',
  '目前无法确认引用位置或字段对应关系',
  '请核对原件中本项的实填内容;目前无法确认引用位置或字段对应关系',
  '请核对原件是否明确记载本检查项所需内容',
  '请核对原件中承担本系统数据安全管理职责的部门及分工',
])

/**
 * 用途 滤除历史批次中没有检查点及可定位原件的预审摘要占位。
 * 参数 issue 为存量的自动审核问题。
 * 返回值 无可核对内容的预审摘要待核为真。
 */
function isUnlocatedSummaryPlaceholder(issue: FilingAuditIssue) {
  return issue.source === 'summary' && issue.status === 'pending' && !issue.terminalFinding &&
    !issue.checkKey && !issue.field && !issue.code &&
    (!ruleSummaryLineKey(issue.message) || summaryPlaceholders.has(ruleSummaryLineKey(issue.message))) &&
    !issueReviewCitations(issue).some(({ evidence }) => evidence.attachmentId && hasPhysicalFilingLocation(evidence))
}

/**
 * 用途 清理正式摘要中的占位说明和已有独立归属的同一句结论。
 * 参数 message 为原有说明，represented 为已有结论比较键，removePlaceholders 表示待核摘要。
 * 返回值 保持顺序的实际业务结论。
 */
function filingRuleSummaryText(message: string, represented: readonly string[], removePlaceholders = false) {
  const seen = new Set(represented)
  const lines = message.split(/\r?\n/u).flatMap(line => {
    const key = ruleSummaryLineKey(line)
    if (!key || key === '已核对本检查点的原件依据' || seen.has(key) ||
      removePlaceholders && summaryPlaceholders.has(key)) return []
    seen.add(key)
    return [line.trim()]
  })
  return localizeAuditCheckpointText(lines.join('\n'))
}

/**
 * 用途 将已通过的规则和子项按审核大类汇总并合并同职责的复述。
 * 参数 rows、passed、title 为规则、通过回执及大类名称查询。
 * 返回值 页面及 CSV 共用的大类、子项和实际引文。
 */
function filingReviewPassedGroups(rows: readonly ExportRow[], passed: readonly FilingAuditSubcheck[],
  title: (ruleId?: string) => string,
) {
  const groups = new Map<string, Map<string, PassedEntry>>()
  for (const { item, check, citations } of rows) {
    if (check?.status === 'pass') {
      addPassedEntry(groups, item.ruleId, item.title, '', citations.map(citation => citation.evidence))
    }
  }
  for (const item of passed) {
    const ruleId = filingReviewRuleId(item.ruleId, item.key) ?? ''
    const label = /^(设备名称|设备数量|设备部署位置) · /u.test(item.title)
      ? item.title : passedCheckpointLabel(item.key, item.title)
    addPassedEntry(groups, ruleId, label, filingRuleSummaryText(item.message ?? '', []), item.evidence ?? [])
  }
  return [...groups].map(([ruleId, entries]) => ({ ruleId, title: title(ruleId), entries: [...entries.values()] }))
}

/**
 * 用途 合并同大类同业务子项的结论与原件出处。
 * 参数 groups、ruleId、label、note、evidence 分别为大类汇总、规则、子项名、结论和引文。
 * 返回值 无。相同出处及引文只记录一次。
 */
function addPassedEntry(groups: Map<string, Map<string, PassedEntry>>, ruleId: string,
  label: string, note: string, evidence: readonly FilingRuleEvidence[],
) {
  const group = groups.get(ruleId) ?? new Map<string, PassedEntry>()
  const entry = group.get(label) ?? { label, details: new Set<string>(), evidence: [] }
  if (note && note !== label) entry.details.add(note)
  for (const ref of evidence) {
    if (!entry.evidence.some(prior => sameFilingCitationPosition(prior, ref) && prior.quote === ref.quote)) entry.evidence.push(ref)
  }
  group.set(label, entry)
  groups.set(ruleId, group)
}

/**
 * 用途 合并已核通过的同职责子项名称，同时保留各份原件引用。
 * 参数 key、fallback 为检查点标识和原回执标签。
 * 返回值 导出使用的业务子项名称。
 */
function passedCheckpointLabel(key: string, fallback: string) {
  if (key === 'report_technology_usage' || key === 'form_report_technology_usage') {
    return 'R02-08 新技术新应用采用情况'
  }
  if (key === 'report_system_data_call') return 'R03-06 系统和数据调用'
  return auditCheckpointLabel(key, fallback)
}

/**
 * 用途 在同一原件中用当前日期回执代表旧链路的待核事项。
 * 参数 issue、subchecks 为带原件出处的问题和当前批次子项。
 * 返回值 同对象、同一日期检查点的重复待核时为真。
 */
function matchesDateSubcheck(issue: FilingAuditIssue, subchecks: NonNullable<FilingAuditCoverage['subchecks']>) {
  const key = issue.checkKey ?? issue.field
  if (issue.ruleId !== 'classification_date' || issue.status !== 'pending' ||
    (key !== 'form_report_classification_date' && key !== 'form_report_commission_date')) return false
  const coreKey = key.replace('form_report_', 'core_')
  return subchecks.some(item => item.key === coreKey && item.ruleId === issue.ruleId &&
    sameEvidenceRange(issue.evidence, item.evidence))
}

type ExportGap = NonNullable<FilingAuditCoverage['gaps']>[number]

/**
 * 用途 判定旧批次拆分的同一句结论是否和覆盖记录重合。
 * 参数 left、right 为已发布的结论或缺口原因。
 * 返回值 仅有排版标点或首尾空白差异时为真。
 */
function equalNote(left: string, right: string) {
  const key = (value: string) => value.normalize('NFKC').replace(/\\s+/gu, '').replace(/[。.]$/u, '')
  return key(left) === key(right)
}

/**
 * 用途 对账重复的逐条问题和缺口，原件位置不同的独立事项继续保留。
 * 参数 gap 为覆盖缺口，issue 为已有逐条问题。
 * 返回值 同一检查点和原件范围时为真。
 */
function matchesGapIssue(gap: ExportGap, issue: FilingAuditIssue) {
  if ((gap.subcheckRuleId && issue.ruleId && gap.subcheckRuleId !== issue.ruleId) ||
    (gap.subcheckKey && issue.checkKey && gap.subcheckKey !== issue.checkKey) ||
    !equalNote(gap.reason, issue.message)) return false
  if (!gap.attachmentId) return !(issue.evidence?.length || issue.reviewLocations?.length)
  return issueReviewCitations(issue).some(({ evidence }) => evidence.attachmentId === gap.attachmentId &&
    (evidence.scopeId ?? '') === (gap.scopeId ?? '') &&
    (!gap.fileName || evidence.fileName === gap.fileName) &&
    (!gap.location || evidence.location === gap.location))
}

/**
 * 用途 匹配有同一物理出处的重复问题和子项回执。
 * 参数 left、right 为同一规则下待核对的两组证据。
 * 返回值 可以由同一原件位置代表时为真。
 */
function sameEvidenceRange(left: readonly FilingRuleEvidence[] = [], right: readonly FilingRuleEvidence[] = []) {
  return !left.length && !right.length || left.length > 0 && right.length > 0 &&
    left.every(a => right.some(b => sameFilingCitationPosition(a, b))) &&
    right.every(b => left.some(a => sameFilingCitationPosition(a, b)))
}

/**
 * 用途 合并同一事实的重复机器批注并保留各处引文。
 * 参数 issues 为规则和未归属区域中可见的问题。
 * 返回值 按原顺序输出的问题。已有人工意见的记录独立保留。
 */
function mergeExportIssues(issues: readonly FilingAuditIssue[]) {
  const positions = new Map<string, number>()
  const merged: FilingAuditIssue[] = []
  for (const issue of issues) {
    const key = issue.review || issue.source === 'human' ? undefined : issue.occurrenceKey
    const position = key ? positions.get(key) : undefined
    const prior = position === undefined ? undefined : merged[position]
    if (prior && position !== undefined) {
      const main = issue.status === 'confirmed' && prior.status !== 'confirmed' ? issue : prior
      merged[position] = {
        ...main,
        evidence: [...(prior.evidence ?? []), ...(issue.evidence ?? [])],
        reviewLocations: [...(prior.reviewLocations ?? []), ...(issue.reviewLocations ?? [])],
      }
    } else {
      if (key) positions.set(key, merged.length)
      merged.push(issue)
    }
  }
  return merged
}

/**
 * 用途 保留缺口自己的原件范围，供页面打开附件及 CSV 展示。
 * 参数 gap 为服务端记录的材料或字段缺口。
 * 返回值 原件范围引用，缺少任何位置线索时为空。
 */
function gapEvidence(gap?: ExportGap): FilingRuleEvidence[] {
  if (!gap || !gap.attachmentId && !gap.fileName && !gap.location) return []
  return [{ attachmentId: gap.attachmentId ?? '', fileName: gap.fileName ?? '', scopeId: gap.scopeId,
    location: localizeAuditCheckpointText(gap.location ?? ''), quote: '' }]
}

/**
 * 用途 输出单条问题及页面可见的完整证据和最近一次人工复核。
 * 参数 title 为问题所在的审核项，issue 为服务器返回的已发布问题。
 * 返回值 可写入 CSV 的问题字段。
 */
function issueCells(title: string, issue: FilingAuditIssue) {
  const { code, place, review } = issue
  const position = [...new Set([code && localizeAuditCheckpointText(code), place && localizeAuditCheckpointText(place)].filter(Boolean))].join(' · ')
  const references = issueReviewCitations(issue).map(formatCitation)
  return [
    title, '逐条问题', filingIssueStatusLabels[issue.status], filingIssueSourceLabels[issue.source], localizeAuditCheckpointText(issue.message),
    [position, ...references].filter(Boolean).join('\n'),
    review ? filingIssueDecisionLabels[review.decision] : '', review?.remark ?? '',
    review?.reviewer ?? '', review?.reviewedAt ? formatTime(review.reviewedAt) : '',
  ]
}

/**
 * 用途 输出审核人已经保存的规则级意见。
 * 参数 review 为服务器返回的最新规则意见，可为空。
 * 返回值 结论、备注、审核人和时间四列。
 */
function savedRuleReview(review?: FilingRuleReview) {
  return review ? [filingRuleReviewLabels[review.status], review.remark, review.reviewer, formatTime(review.reviewedAt)]
    : ['', '', '', '']
}

/**
 * 用途 将证据或人工查阅范围表示为可离线查找的原件位置。
 * 参数 citation 为页面可见的引文及可选查阅提示。
 * 返回值 文件、范围、位置和引文组成的文本。
 */
function formatCitation({ evidence, label }: { evidence: FilingRuleEvidence; label?: string }) {
  return [label, evidence.fileName, evidence.scopeId && filingAuditScopeLabels[evidence.scopeId],
    evidence.location, evidence.quote].filter(Boolean).join(' · ')
}

/**
 * 用途 为 Excel 兼容的 CSV 处理引号、逗号、换行和可能被当成公式的文本。
 * 参数 cells 为同一行的文本单元格。
 * 返回值 已引用且公式起始字符已转为文本的 CSV 行。
 */
function csvRow(cells: readonly string[]) {
  return cells.map(value => {
    const safe = /^(?:[\t\r\n]|\s*[=+@-])/u.test(value) ? "'" + value : value
    return '"' + safe.replaceAll('"', '""') + '"'
  }).join(',')
}
