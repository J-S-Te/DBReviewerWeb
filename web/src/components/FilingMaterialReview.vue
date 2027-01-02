<script setup lang="ts">
import { provideFilingPdfPages } from '../lib/filingPdfPages'
import { reviewInternalsEnabled } from '../lib/filingReviewVisibility'
import { auditScopeLimitations, technicalConclusion } from '../lib/precheckProgress'
import FilingComprehensiveScope from './FilingComprehensiveScope.vue'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { Download, ListChecks, RefreshCw } from '@lucide/vue'
import { api, ApiError, errorText, isAbort } from '../lib/api'
import { filingBenchmarkSample, filingRuleCheckLabels as checkLabels,
  filingRuleExecutionLabels as executionLabels, filingRuleReviewLabels as reviewLabels,
  formatTime } from '../lib/domain'
import type { Attachment, FilingAuditCoverage, FilingAuditIssue, FilingIssueDecision, FilingMaterialReview, FilingReviewItem,
  FilingConclusionReview, FilingConclusionReviewItem, FilingConclusionReviewPage, FilingReviewStatus, FilingRuleCheck, FilingRuleEvidence, FilingRuleReview,
  FilingReviewFocus, Precheck } from '../lib/domain'

import { activateFilingEvidence, canPreviewWord, filingIdentityDifference, filingReviewRuleId, filingTopologyInventory, findFilingCitationIndex, groupFilingTopologyInventory, groupTopologyCitations, hasFilingEvidenceAnchor, issueInReviewScope,
  issueReviewCitations, matchFilingTopologyGroup, reviewRows, filingPdfPage, isFilingPdf, sameFilingCitationPosition, scopedFilingReviewCoverage, wordEvidenceTarget, wordParagraphKey, type WordEvidenceTarget } from '../lib/filingReviewEvidence'
import { filingFindingSummary } from '../lib/filingFindingSummary'
import { auditConclusionLabels, buildAuditConclusionDownload, buildFilingReviewDownload, filingAttentionRisk, filingAuditConclusions, filingEffectiveConclusions, filingIssueRisk, filingQualityCategoryLabels, filingReviewPublication,
  filingReviewRiskLabels, hasSavedFilingRuleReview, qualityFindingRepeatsAudit, auditBlockerLabels, auditFindingBlocker,
  attentionGradeLabels, auditAttentionGrade, buildAuditBenchmarkLabels, type AttentionGrade,
  type AuditConclusion, type FilingReviewRisk } from '../lib/filingReviewExport'
import { useFilingAuditIssues } from '../lib/useFilingAuditIssues'
import FilingRoutineReviewDialog from './FilingRoutineReviewDialog.vue'
import FilingCorrectionNotice from './FilingCorrectionNotice.vue'
import FilingIssueReview from './FilingIssueReview.vue'
import FilingMaterialVersionComparison from './FilingMaterialVersionComparison.vue'
import FilingReviewCitation from './FilingReviewCitation.vue'
import FilingReviewDocument from './FilingReviewDocument.vue'
import FilingReviewMessage from './FilingReviewMessage.vue'
import PrecheckBatch from './PrecheckBatch.vue'
import FilingReviewTopologyInventory from './FilingReviewTopologyInventory.vue'

const props = defineProps<{
  path: string; revision: string; filingTitle: string; attachments: Attachment[]
  checks?: FilingRuleCheck[]; source?: 'deepseek' | 'local_rules'
  jobId?: string; canReviewIssues?: boolean; focusEvidence?: FilingRuleEvidence; focusReviewRange?: boolean
  coverage?: FilingAuditCoverage
  currentJob?: boolean; canPrepareCorrection?: boolean
}>()
const emit = defineEmits<{ refresh: []; prepareCorrection: [comment: string] }>()
provideFilingPdfPages(props)
type Draft = { status: FilingReviewStatus; remark: string; baseVersion: number; saving: boolean; failure: string }
type Row = FilingReviewItem & { draft: Draft }
type ReviewPosition = { ruleId?: string; offset: number; scrollTop: number }
const form = ref<Omit<FilingMaterialReview, 'items'> & { items: Row[] }>()
const pendingMaterial = shallowRef<FilingMaterialReview>()
const loading = ref(false)
const failure = ref('')
const previewRefresh = ref(0)
let requests = new AbortController()
const attachmentId = ref('')
const scopeAttachmentId = ref('')
const riskFilter = ref<FilingReviewRisk>()
const search = ref('')
const searchTerms = computed(() => search.value.normalize('NFKC').toLowerCase().trim().split(/\s+/u).filter(Boolean))
const passedOpen = ref(false)
const showPassedReview = ref(false)
const showNotApplicableReview = ref(false)
const target = shallowRef<WordEvidenceTarget>()
const focusedSource = computed(() => props.focusEvidence && wordEvidenceTarget(props.focusEvidence, props.attachments, props.focusReviewRange))
const activeAttachment = computed(() => props.attachments.find(file => file.id === attachmentId.value) ??
  props.attachments.find(file => canPreviewWord(file)) ?? props.attachments[0])
const checks = computed(() => new Map(props.checks?.map(check => [check.ruleId, check])))
const { items: auditIssues, loading: issuesLoading, available: issuesAvailable, failure: issueFailure,
  materialRevision: issueMaterialRevision, reload: reloadIssues, review: persistIssueReview,
} = useFilingAuditIssues(() => props.path, () => props.jobId)
const activeScope = computed(() => props.attachments.find(file => file.id === scopeAttachmentId.value))
const topologyInventory = computed(() => groupFilingTopologyInventory(filingTopologyInventory(
  checks.value.get('assets')?.topologyComparisons ?? [], activeScope.value, props.coverage?.comprehensive)))
const allRows = computed(() => reviewRows(form.value?.items ?? [], checks.value, undefined, undefined, auditIssues.value))
const allUnassignedIssues = computed(() => {
  if (!form.value) return []
  const rules = new Set(form.value.items.map(item => item.ruleId))
  return auditIssues.value.filter(issue => !rules.has(filingReviewRuleId(issue.ruleId, issue.checkKey || issue.field) ?? ''))
})
const identityDifference = computed(() => props.currentJob
  ? filingIdentityDifference(props.filingTitle, props.coverage) : undefined)
const allPublication = computed(() => filingReviewPublication(allRows.value, allUnassignedIssues.value, props.coverage))
const allConclusions = computed(() =>
  filingAuditConclusions(allRows.value, allUnassignedIssues.value, props.coverage, allPublication.value.compact))
const attachmentScopes = computed(() => form.value ? props.attachments.map(file => {
  const coverage = scopedFilingReviewCoverage(props.coverage, file)
  const rows = reviewRows(form.value?.items ?? [], checks.value, file, undefined, auditIssues.value, coverage)
  const unassigned = allUnassignedIssues.value.filter(issue => issueInReviewScope(issue, file))
  const publication = filingReviewPublication(rows, unassigned, coverage, allPublication.value.compact)
  const conclusions = filingAuditConclusions(rows, unassigned, coverage, allPublication.value.compact)
  return { file, coverage, rows, unassigned, publication, conclusions,
    counts: conclusionDisplayCounts(conclusions.conclusionList) }
}) : [])
const selectedScope = computed(() => attachmentScopes.value.find(scope => scope.file.id === scopeAttachmentId.value))
const publication = computed(() => selectedScope.value?.publication ?? allPublication.value)
const conclusions = computed(() => selectedScope.value?.conclusions ?? allConclusions.value)
const allConclusionCounts = computed(() => conclusionDisplayCounts(allConclusions.value.conclusionList))
const conclusionCounts = computed(() => selectedScope.value?.counts ?? allConclusionCounts.value)
const previousUnverified = computed(() =>
  props.coverage?.conclusionDiff?.unverified?.filter(item => !technicalConclusion(item)) ?? [])
const mixedComparison = computed(() => props.coverage?.conclusions?.some(technicalConclusion) ||
  props.coverage?.conclusionDiff?.unverified?.some(technicalConclusion))
const executiveSummary = computed(() => {
  const summary = props.coverage?.executiveSummary
  if (!summary) return
  const ids = new Set(allConclusions.value.conclusionList.map(item => item.id))
  return { ...summary, topFocus: summary.topFocus?.filter(item => ids.has(item.conclusionId)) }
})
const riskLevelLabels = { high_risk: '高风险', medium_risk: '中风险', low_risk: '低风险' } as const
const conclusionCards = ref<HTMLElement[]>([])
const publishedFindings = computed(() => new Map(props.coverage?.conclusions?.map(item => [item.id, item])))
const pendingBlocker = ref('')
const conclusionRiskFilter = ref<'' | 'defect' | 'pending' | 'attention' | 'checked' | 'dismissed'>('')
const attentionFilter = ref<AttentionGrade | ''>('')

/**
 * 用途 切换结论主筛选，并清理不再适用的待核原因或关注分级条件。
 * 参数 risk 为要切换到的结论风险，toggle 表示再次点击当前项时是否取消选择。
 * 返回值 无。
 */
function chooseConclusionRisk(risk: '' | 'defect' | 'pending' | 'attention' | 'checked' | 'dismissed', toggle = true) {
  conclusionRiskFilter.value = toggle && conclusionRiskFilter.value === risk ? '' : risk
  if (conclusionRiskFilter.value !== 'pending') pendingBlocker.value = ''
  if (conclusionRiskFilter.value !== 'attention') attentionFilter.value = ''
}
const attentionGradeCounts = computed(() => {
  const counts: Record<string, number> = {}
  for (const finding of conclusions.value.conclusionList) {
    if (conclusionRisk(finding) !== 'attention') continue
    const grade = auditAttentionGrade(finding)
    if (grade) counts[grade] = (counts[grade] ?? 0) + 1
  }
  return counts
})

const showObjectChildren = ref(false)
const routinePendingOpen = ref(false)
const objectPendingFindings = computed(() => conclusions.value.conclusionList.filter(finding =>
  conclusionRisk(finding) === 'pending' && !routinePending(finding) && auditFindingBlocker(finding) === 'object'))
const objectPendingCount = computed(() => objectPendingFindings.value.reduce((total, finding) =>
  total + (finding.relatedCount ?? 1), 0))
const pendingBlockerCounts = computed(() => {
  const counts: Record<string, number> = {}
  for (const finding of conclusions.value.conclusionList) {
    if (conclusionRisk(finding) !== 'pending') continue
    const blocker = auditFindingBlocker(finding)
    counts[blocker] = (counts[blocker] ?? 0) + 1
  }
  return counts
})
const findingSummaries = computed(() => new Map(conclusions.value.conclusionList.map(finding =>
  [finding.id, filingFindingSummary(finding, topologyInventory.value)])))
const visibleConclusionGroups = computed(() => conclusions.value.conclusionGroups.flatMap(group => {

  const items = group.items.filter(finding =>
    (!conclusionRiskFilter.value || conclusionRisk(finding) === conclusionRiskFilter.value) &&
    (!pendingBlocker.value || conclusionRisk(finding) === 'pending' && auditFindingBlocker(finding) === pendingBlocker.value) &&
    (!attentionFilter.value || conclusionRisk(finding) === 'attention' && auditAttentionGrade(finding) === attentionFilter.value) &&
    (!objectPendingFindings.value.includes(finding) || showObjectChildren.value || pendingBlocker.value === 'object' ||
      searchTerms.value.length > 0) &&
    matchesSearch(group.domainLabel, finding.title, finding.reason, findingSummaries.value.get(finding.id),
      finding.conflict, ...finding.sources, ...issueReviewCitations(finding).flatMap(({ evidence }) => evidenceSearchText(evidence))))
  return items.length ? [{ ...group, items }] : []
}))
const passedCount = computed(() => publication.value.riskCounts.passed)
const conclusionRiskLabels = { defect: '发现明确缺陷', pending: '待核实', attention: '建议关注', checked: '已核对', dismissed: '不采纳', not_applicable: '不适用' } as const
const conclusionRiskOrder = ['defect', 'pending', 'attention', 'checked', 'dismissed', 'not_applicable'] as const
/**
 * 用途 决定结论在工作台的风险分区，及时显示人工确认的缺陷。
 * 参数 finding 为当前批次的统一结论。
 * 返回值 用户看到的风险分区。
 */
function conclusionRisk(finding: AuditConclusion): typeof conclusionRiskOrder[number] {
  const outcome = conclusionEffective.value[finding.id] ?? finding.conclusion
  if (outcome === 'defect' || outcome === 'conflict') return 'defect'
  if (outcome === 'pending' || outcome === 'attention' || outcome === 'checked' || outcome === 'dismissed') return outcome
  return 'not_applicable'
}

/**
 * 用途 统计应用人工确认后的卡片风险数量。
 * 参数 findings 为当前材料范围内的统一结论。
 * 返回值 各风险计数，历史已发布数据和导出统计保留原值。
 */
function conclusionDisplayCounts(findings: readonly AuditConclusion[]) {
  const counts = { defect: 0, pending: 0, attention: 0, conflict: 0, checked: 0, dismissed: 0 }
  for (const finding of findings) {
    const outcome = conclusionEffective.value[finding.id] ?? finding.conclusion
    if (outcome === 'conflict') { counts.conflict++; continue }
    const risk = conclusionRisk(finding)
    if (risk === 'not_applicable') continue
    counts[risk]++
  }
  return counts
}

/**
 * 用途 按服务端发布的分类识别常规线下查验项，历史批次缺失分类时保留逐项复核。
 * 参数 finding 为当前批次的统一结论。
 * 返回值 结论应进入默认收起的常规待核分组时为真。
 */
function routinePending(finding: AuditConclusion) {
  return conclusionRisk(finding) === 'pending' &&
    publishedFindings.value.get(finding.id)?.reviewCategory === 'routine_manual'
}

/**
 * 用途 选择结论卡片前四个独立跳转位置，同份 PDF 的同页只展示一次。
 * 参数 finding 为统一结论及其证据、人工查阅范围。
 * 返回值 优先展示可定位的精确引文，保留各位置与查阅标签。
 */
function conclusionCitations(finding: AuditConclusion) {
  const full = issueReviewCitations(finding)
  const preview = publishedFindings.value.get(finding.id)?.citationPreview
  // 预览仅决定展示顺序。定位必须用已发布的原始出处，保留经归一化的引文和完整坐标。
  const preferred = preview ? issueReviewCitations(preview).map(entry => {
    const matching = full.filter(other => entry.reviewRange === other.reviewRange &&
      entry.evidence.visualRegionId === other.evidence.visualRegionId &&
      sameFilingCitationPosition(entry.evidence, other.evidence))
    const first = matching[0]
    return matching.find(other => other.evidence.quote && other.evidence.quote === entry.evidence.quote) ??
      (first && matching.every(other => sameFilingCitationPosition(first.evidence, other.evidence))
        ? matching.find(other => other.evidence.quote) ?? first : undefined)
  }).filter(entry => entry !== undefined) : []
  const candidates = [...preferred, ...full]
  const citations: (typeof full[number] & { excerpts: string[] })[] = []
  for (const citation of candidates) {
    const { evidence, reviewRange } = citation
    if (!canLocateConclusionEvidence(evidence, reviewRange)) continue
    const pdfPage = isFilingPdf(evidence) && filingPdfPage(evidence)
    const repeated = citations.find(({ evidence: current }) => pdfPage
      ? current.attachmentId === evidence.attachmentId && current.fileName === evidence.fileName &&
        filingPdfPage(current) === pdfPage
      : sameFilingCitationPosition(current, evidence) && current.visualRegionId === evidence.visualRegionId &&
        Boolean(evidence.location || evidence.wordAnchor || evidence.pdfAnchor || current.quote === evidence.quote))
    const excerpt = !pdfPage && (evidence.quote || evidence.previewText)
    if (!repeated) citations.push({ ...citation, excerpts: excerpt ? [excerpt] : [] })
    else if (excerpt && !repeated.excerpts.includes(excerpt)) repeated.excerpts.push(excerpt)
  }
  const visible = citations.slice(0, 4)
  const attachment = activeScope.value
  if (attachment && !visible.some(({ evidence }) => evidence.attachmentId === attachment.id)) {
    const own = citations.find(({ evidence }) => evidence.attachmentId === attachment.id)
    if (own) visible.splice(3, 1, own)
  }
  return visible
}

const conclusionRiskGroups = computed(() => {
  const items = visibleConclusionGroups.value.flatMap(group => group.items.map(finding => ({
    finding, domainLabel: group.domainLabel, citations: conclusionCitations(finding),
    summary: findingSummaries.value.get(finding.id) ?? finding.reason,
    topology: topologyAssignments.value.assigned.get(finding.id),
  })))
  return conclusionRiskOrder.flatMap(risk => {
    const matches = items.filter(item => conclusionRisk(item.finding) === risk)
    const primary = matches.filter(({ finding }) => !routinePending(finding))
    const routine = matches.filter(({ finding }) => routinePending(finding))
    const partitions = [{ routine: false, items: primary }, { routine: true, items: routine }]
      .filter(partition => partition.items.length)
    return matches.length ? [{ risk, label: conclusionRiskLabels[risk], count: matches.length, partitions }] : []
  })
})

/**
 * 用途 依据原始发布标题识别核验范围卡，旧批次标题在展示时可能已转为图文差异。
 * 参数 finding 为当前可见的统一结论。
 * 返回值 允许承接拓扑核验说明时为真，具体设备的数量结论仍单独展示。
 */
function isTopologyScope(finding: AuditConclusion) {
  const title = publishedFindings.value.get(finding.id)?.title ?? finding.title
  return finding.checkKey === 'report_topology_scope' ||
    finding.checkKey === 'topology_asset_count' && /核验范围/u.test(title)
}

const topologyAssignments = computed(() => {
  const assigned = new Map<string, (typeof topologyInventory.value)[number]>()
  const placed = new Set<(typeof topologyInventory.value)[number]>()
  for (const { items } of visibleConclusionGroups.value) {
    for (const finding of items) {
      if (!isTopologyScope(finding)) continue
      const group = matchFilingTopologyGroup(topologyInventory.value, finding.evidence)
      if (!group || placed.has(group)) continue
      placed.add(group)
      assigned.set(finding.id, group)
    }
  }
  const standalone = topologyInventory.value.filter(group => !placed.has(group)).flatMap(group => {
    const rows = group.rows.filter(row => matchesSearch(row.subject, row.message, ...row.evidence.flatMap(evidenceSearchText)))
    return rows.length ? [{ ...group, rows }] : []
  })
  return { assigned, standalone }
})
function passedDetails(entry: { details: Set<string> }) { return [...entry.details] }

const unassignedKey = 'unassigned-issues'
const cards = computed(() => publication.value.cards.map(card => {
  const { row } = card
  const ruleId = card.ruleId ?? unassignedKey
  const summary = publication.value.summaries.get(ruleId)
  const showSummary = Boolean(summary?.show)
  const evidenceGroups = row ? groupTopologyCitations(row.scopeCitations, row.check?.topologyComparisons)
    .flatMap(group => {
      const references = group.citations.filter(citation => row.citations.includes(citation))
      if (!references.length || (!showSummary && !group.comparison)) return []
      return [group.comparison ? group : { citations: references }]
    }) : []
  const attention = card.attention.map((entry, index) => ({ ...entry, citationKey: 'attention:' + ruleId + ':' + index }))
  return {
    ...card, ruleId, item: row?.item, check: row?.check, evidenceGroups, showSummary, attention,
    summaryMessage: summary?.message ?? '',
  }
}))
type ReviewCard = typeof cards.value[number]
type ReviewGroup = FilingReviewRisk | 'records'
const riskOrder: readonly ReviewGroup[] = ['defect', 'pending', 'passed', 'not_applicable', 'records']
const passedGroups = computed(() => publication.value.passedGroups.flatMap(group => {
  const entries = group.entries.filter(entry => matchesSearch(group.title, entry.label, ...entry.details,
    ...entry.evidence.flatMap(evidenceSearchText)))
  return entries.length ? [{ ...group, entries }] : []
}))
const visiblePassedCount = computed(() => passedGroups.value.reduce((total, group) => total + group.entries.length, 0))
const qualitySources = computed(() => [...publication.value.visibleIssues, ...publication.value.attention])
const qualityFindings = computed(() => (publication.value.quality ?? []).filter(finding =>
  !qualityFindingRepeatsAudit(finding, qualitySources.value) &&
  matchesSearch(filingQualityCategoryLabels[finding.category], finding.message, finding.location,
    finding.wrong, finding.correct, ...(finding.evidence ?? []).flatMap(evidenceSearchText))))
type ConclusionDecision = FilingConclusionReview['decision']
type ConclusionDraft = {
  title: string; open: boolean; remark?: string; baseVersion?: number
  attempted?: ConclusionDecision; saving?: boolean; failure?: string; sample?: boolean
}
const conclusionReviews = ref<Record<string, FilingConclusionReview>>({})
const conclusionEffective = ref<Record<string, string>>({})
const reviewedAllConclusions = computed(() => filingEffectiveConclusions(allConclusions.value, conclusionEffective.value))
const reviewedCoverage = computed<FilingAuditCoverage | undefined>(() => props.coverage?.conclusions
  ? { ...props.coverage, conclusions: props.coverage.conclusions.map(item => ({ ...item, effectiveConclusion: conclusionEffective.value[item.id] ?? item.conclusion })) }
  : props.coverage)
const conclusionContext = computed(() => JSON.stringify([props.path, props.jobId, props.revision]))
const conclusionDraftBatches = ref<Record<string, Record<string, ConclusionDraft>>>({})
const conclusionDrafts = computed(() => conclusionDraftBatches.value[conclusionContext.value] ?? {})
const otherConclusionDrafts = computed(() => Object.entries(conclusionDraftBatches.value)
  .filter(([context]) => context !== conclusionContext.value)
  .flatMap(([, drafts]) => Object.values(drafts).filter(draft => draft.remark !== undefined || draft.sample)))
const conclusionDraftCount = computed(() => otherConclusionDrafts.value.length +
  Object.values(conclusionDrafts.value).filter(draft => draft.remark !== undefined || draft.sample).length)
const conclusionReviewPage = shallowRef<{ revision: number; ids: Set<string> }>()
const conclusionReviewFailure = ref('')
const conclusionReviewLoading = ref(false)
const conclusionReviewLabels = { confirmed: '确认缺陷', dismissed: '不采纳', checked: '已核对', none: '未复核' } as const
const conclusionChangeLabels = { new: '新增', changed: '已变化', existing: '仍存在', fixed: '已修复' } as const
const conclusionKinds = ['defect', 'pending', 'attention', 'conflict'] as const
const scopeIncomplete = computed(() => auditScopeLimitations(props.coverage).length > 0)
const batchPendingOpen = ref(false)
const batchDialog = ref<InstanceType<typeof FilingRoutineReviewDialog>>()
const batchNotice = ref('')
const conclusionReviewLocked = computed(() => batchPendingOpen.value || conclusionReviewLoading.value ||
  Boolean(pendingMaterial.value || conclusionReviewFailure.value))
const routineIds = computed(() => allConclusions.value.conclusionList.flatMap(finding =>
  routinePending(finding) && !conclusionReviews.value[finding.id] ? [finding.id] : []))
const batchAvailable = computed(() => Boolean(props.currentJob && props.jobId && props.canReviewIssues &&
  routineIds.value.length && routineIds.value.every(canReviewConclusion)))
const batchDisabled = computed(() => !batchAvailable.value || reviewBusy.value ||
  conclusionReviewLoading.value || Boolean(conclusionReviewFailure.value) ||
  (issueMaterialRevision.value !== undefined && issueMaterialRevision.value !== form.value?.materialRevision))
let conclusionRequest: AbortController | undefined

function conclusionRate(rate?: number) { return Math.round((rate ?? 0) * 100) }

/**
 * 用途 读取本批次的人审结果，保留正在填写的说明。
 * 参数 无。
 * 返回值 读取结束时完成，过期请求不会覆盖新批次。
 */
async function loadConclusionReviews() {
  conclusionRequest?.abort()
  conclusionReviewLoading.value = false
  const job = props.jobId
  if (!job) return
  const operation = new AbortController()
  conclusionRequest = operation
  conclusionReviewLoading.value = true
  try {
    const page = await api<FilingConclusionReviewPage>(
      props.path + '/prechecks/' + encodeURIComponent(job) + '/conclusions', { signal: operation.signal })
    if (operation.signal.aborted) return
    conclusionReviews.value = Object.fromEntries(page.items.flatMap(item => item.review ? [[item.id, item.review]] : []))
    conclusionEffective.value = Object.fromEntries(page.items.map(item => [item.id, item.effectiveConclusion ?? item.conclusion]))
    conclusionReviewPage.value = page.available
      ? { revision: page.materialRevision, ids: new Set(page.items.map(item => item.id)) } : undefined
    conclusionReviewFailure.value = ''
  } catch (error) {
    if (operation.signal.aborted || isAbort(error)) return
    if (error instanceof ApiError && error.status === 404) conclusionReviewPage.value = undefined
    else conclusionReviewFailure.value = errorText(error)
  } finally {
    if (operation === conclusionRequest) conclusionReviewLoading.value = false
  }
}

/**
 * 用途 判断当前结论是否可以提交人工复核。
 * 参数 id 为已发布结论的标识。
 * 返回值 用户有权限且接口与材料版本一致时为真。
 */
function canReviewConclusion(id: string) {
  const page = conclusionReviewPage.value
  return Boolean(props.canReviewIssues && page && page.revision === form.value?.materialRevision && page.ids.has(id))
}

/**
 * 用途 为工具栏提供当前结论的人审状态和审核人信息。
 * 参数 id 为已发布结论的标识。
 * 返回值 简短人审状态及可供查看的审核详情。
 */
function conclusionReviewSummary(id: string) {
  const review = conclusionReviews.value[id]
  return review ? [conclusionReviewLabels[review.decision], review.reviewer, formatTime(review.reviewedAt)]
    .filter(Boolean).join(' · ') : '未复核'
}

/**
 * 用途 获取一个已打开或已开始保存的结论草稿。
 * 参数 finding 为正被人工复核的统一结论。
 * 返回值 当前批次的响应式草稿。
 */
function conclusionDraft(finding: AuditConclusion) {
  const key = conclusionContext.value
  conclusionDraftBatches.value[key] ??= {}
  const drafts = conclusionDraftBatches.value[key]
  if (!drafts[finding.id]) drafts[finding.id] = { title: finding.title, open: false }
  return drafts[finding.id]!
}

/**
 * 用途 展开或收起说明编辑器，保留未提交文字。
 * 参数 finding 为正被人工复核的统一结论。
 * 返回值 无。
 */
function toggleConclusionRemark(finding: AuditConclusion) {
  const draft = conclusionDraft(finding)
  draft.open = !draft.open
}

/**
 * 用途 记录本次备注修改及开始编辑时的人审版本。
 * 参数 finding 为所属结论，remark 为审核人输入。
 * 返回值 无。
 */
function updateConclusionRemark(finding: AuditConclusion, remark: string) {
  const draft = conclusionDraft(finding)
  const review = conclusionReviews.value[finding.id]
  draft.remark = remark === (review?.remark ?? '') ? undefined : remark
  if (draft.remark === undefined && !draft.sample) draft.baseVersion = undefined
  else draft.baseVersion ??= review?.version ?? 0
}

/**
 * 用途 将回流选择与本条复核草稿和版本绑定，取消选择不会丢失备注。
 * 参数 finding 为原始结论，marked 表示是否勾选评测样本回流。
 * 返回值 无。
 */
function markConclusionSample(finding: AuditConclusion, marked: boolean) {
  const draft = conclusionDraft(finding)
  draft.sample = marked
  if (!marked && draft.remark === undefined) draft.baseVersion = undefined
  else draft.baseVersion ??= conclusionReviews.value[finding.id]?.version ?? 0
}

/**
 * 用途 判断保留的结论草稿是否仍对应服务端已保存的版本。
 * 参数 id 为所属结论标识。
 * 返回值 已有草稿且所依据的版本发生变化时为真。
 */
function conclusionDraftOutdated(id: string) {
  const version = conclusionDrafts.value[id]?.baseVersion
  return version !== undefined && version !== (conclusionReviews.value[id]?.version ?? 0)
}

/**
 * 用途 在复核繁忙、版本冲突或已勾选样本但与改判方向不符时禁用对应决定。
 * 参数 finding 为原始结论，decision 为准备提交的人工决定。
 * 返回值 不能提交该选项时为真。
 */
function decisionDisabled(finding: AuditConclusion, decision: ConclusionDecision) {
  const draft = conclusionDrafts.value[finding.id]
  return conclusionReviewLocked.value || Boolean(draft?.saving) || conclusionDraftOutdated(finding.id) ||
    Boolean(draft?.sample && !filingBenchmarkSample(true, decision, finding.conclusion))
}

/**
 * 用途 保留用户草稿并在用户核对后改用当前已读版本。
 * 参数 finding 为准备重新复核的结论。
 * 返回值 无。此操作仅更新本地草稿，后续保存仍使用乐观锁。
 */
function useCurrentConclusionVersion(finding: AuditConclusion) {
  if (!conclusionDraftOutdated(finding.id)) return
  const draft = conclusionDraft(finding)
  draft.baseVersion = conclusionReviews.value[finding.id]?.version ?? 0
  draft.failure = ''
}

/**
 * 用途 按版本保存本条意见并应用服务端返回的人审及有效结论。
 * 参数 finding 为所选结论，decision 为本次人审决定。
 * 返回值 保存结束时完成，接口失败时交由调用方呈现。
 */
async function persistConclusionReview(finding: AuditConclusion, decision: ConclusionDecision) {
  const job = props.jobId
  const current = form.value
  const context = conclusionContext.value
  if (!job || !current || pendingMaterial.value || !canReviewConclusion(finding.id)) return
  const draft = conclusionDraft(finding)
  const review = conclusionReviews.value[finding.id]
  const remark = draft.remark ?? (decision === review?.decision ? review.remark : '')
  const sample = filingBenchmarkSample(Boolean(draft.sample), decision, finding.conclusion)
  if (draft.sample && !sample) {
    throw new ApiError(400, 'sample_incompatible', '当前决定未改判该结论，请取消样本标记后再保存。')
  }
  const saved = await api<FilingConclusionReviewItem>(props.path + '/prechecks/' + encodeURIComponent(job) +
    '/conclusions/' + encodeURIComponent(finding.id) + '/review', {
    method: 'PUT',
    body: { materialRevision: current.materialRevision, expectedVersion: draft.baseVersion ?? review?.version ?? 0,
      decision, remark, ...sample },
  })
  if (saved.review) {
    draft.sample = false
    draft.remark = undefined
    draft.baseVersion = undefined
    if (conclusionContext.value === context) conclusionReviews.value[finding.id] = saved.review
  }
  if (saved.effectiveConclusion && conclusionContext.value === context) {
    conclusionEffective.value[finding.id] = saved.effectiveConclusion
  }
}

/**
 * 用途 提交工具栏选中的人审决定和草稿备注。
 * 参数 finding 为所选结论，decision 为用户选择或已保存的决定。
 * 返回值 保存结束时完成，失败时保留当前说明并显示错误。
 */
async function saveConclusionReview(finding: AuditConclusion, decision?: ConclusionDecision) {
  if (!decision || conclusionReviewLocked.value || conclusionDraftOutdated(finding.id)) return
  const draft = conclusionDraft(finding)
  if (draft.saving) return
  draft.saving = true
  draft.attempted = decision
  draft.failure = ''
  try {
    await persistConclusionReview(finding, decision)
  } catch (error) {
    draft.failure = isAbort(error) ? '' : errorText(error)
    if ((draft.remark !== undefined || draft.sample) && error instanceof ApiError && error.status === 409) {
      draft.open = true
      draft.failure += ' 重新读取后可核对最新意见，并选择使用新版本。'
    }
  } finally {
    draft.saving = false
  }
}

/**
 * 用途 撤销一条已保存的人工复核，使该结论恢复为机器初审结论。
 * 参数 finding 为要恢复原判的统一结论。
 * 返回值 撤销结束并同步本地复核状态；失败时保留意见和错误提示。
 */
async function undoConclusionReview(finding: AuditConclusion) {
  const job = props.jobId
  const current = form.value
  const context = conclusionContext.value
  const review = conclusionReviews.value[finding.id]
  if (!job || !current || conclusionReviewLocked.value || !review || !canReviewConclusion(finding.id)) return
  const draft = conclusionDraft(finding)
  if (draft.saving) return
  draft.saving = true
  draft.failure = ''
  try {
    const saved = await api<FilingConclusionReviewItem>(props.path + '/prechecks/' + encodeURIComponent(job) +
      '/conclusions/' + encodeURIComponent(finding.id) + '/review?expectedVersion=' + review.version, { method: 'DELETE' })
    if (conclusionContext.value === context) {
      delete conclusionReviews.value[finding.id]
      conclusionEffective.value[finding.id] = saved.effectiveConclusion ?? finding.conclusion
      draft.remark = undefined
      draft.baseVersion = undefined
      draft.attempted = undefined
      draft.sample = false
    }
  } catch (error) {
    draft.failure = isAbort(error) ? '' : errorText(error)
  } finally {
    draft.saving = false
  }
}

/**
 * 用途 合并当前批次的已核对回执，并刷新整批人工意见和关联计数。
 * 参数 items 为批量接口确认成功的结论及人审意见。
 * 返回值 无。
 */
function applyBatchReviews(items: FilingConclusionReviewItem[]) {
  batchPendingOpen.value = false
  for (const item of items) {
    if (item.review) conclusionReviews.value[item.id] = item.review
    conclusionEffective.value[item.id] = item.effectiveConclusion ?? 'checked'
  }
  batchNotice.value = `已批量核对 ${items.length} 项常规线下查验。`
  void loadConclusionReviews()
}

/**
 * 用途 清除用户明确放弃的非当前批次结论草稿。
 * 参数 无。
 * 返回值 无。
 */
function discardOtherConclusionDrafts() {
  conclusionDraftBatches.value = { [conclusionContext.value]: conclusionDrafts.value }
}


watch(conclusionContext, () => {
  batchPendingOpen.value = false
  batchNotice.value = ''
  conclusionReviewPage.value = undefined
  conclusionReviewFailure.value = ''
  conclusionReviews.value = {}
  conclusionEffective.value = {}
  routinePendingOpen.value = false
  void loadConclusionReviews()
}, { immediate: true })

const duplicateQualityCount = computed(() => (publication.value.quality ?? []).filter(finding =>
  qualityFindingRepeatsAudit(finding, qualitySources.value) &&
  matchesSearch(filingQualityCategoryLabels[finding.category], finding.message, finding.location,
    finding.wrong, finding.correct, ...(finding.evidence ?? []).flatMap(evidenceSearchText))).length)
const hiddenPassedCount = computed(() => cards.value.filter(({ passedOnly }) => passedOnly).length)
const cardGroups = computed(() => {
  const editedRules = new Set<string>()
  return riskOrder.flatMap(risk => {
    if (riskFilter.value && riskFilter.value !== risk && risk !== 'records') return []
    const groupedCards = cards.value.flatMap(card => {
      const entry = filterReviewCard(card, risk, editedRules.has(card.ruleId))
      if (!entry) return []
      const editRule = Boolean(entry.item) && !editedRules.has(card.ruleId)
      if (editRule) editedRules.add(card.ruleId)
      return [{ ...entry, editRule }]
    })
    return groupedCards.length || risk === 'passed' && (visiblePassedCount.value || hiddenPassedCount.value)
      ? [{ risk, cards: groupedCards }] : []
  })
})
const notApplicableRows = computed(() => cardGroups.value.find(group => group.risk === 'not_applicable')?.cards ?? [])
const visibleRowCount = computed(() => new Set(cardGroups.value.flatMap(group =>
  group.risk === 'not_applicable' && riskFilter.value !== group.risk ? [] : group.cards.map(card => card.ruleId))).size)
const scopeKey = computed(() => activeScope.value ? 'attachment:' + activeScope.value.id : 'all')
const positions = new Map<string, ReviewPosition>()
const issueEditorOpen = ref(false)
const issueEditor = ref<InstanceType<typeof FilingIssueReview>>()
const issueEditorAvailable = computed(() => Boolean(props.jobId && props.canReviewIssues && issuesAvailable.value &&
  form.value && issueMaterialRevision.value === form.value.materialRevision))
const issueEditorDisabled = computed(() => !issueEditorAvailable.value || loading.value || issuesLoading.value ||
  Boolean(failure.value || issueFailure.value || conclusionReviewLocked.value || issueSaves.value.size))
const manualIssueCount = computed(() => auditIssues.value.filter(item => item.source === 'human').length)
const issueRemarks = ref<Record<string, string>>({})
const issueSaves = ref(new Set<string>())
let issueDraftBatch = ''
const saving = computed(() => Boolean(form.value?.items.some(item => item.draft.saving)) || issueSaves.value.size > 0 ||
  Boolean(issueEditor.value?.saving || batchDialog.value?.saving) ||
  Object.values(conclusionDrafts.value).some(draft => draft.saving))
const issueDraftCount = computed(() => (issueEditor.value?.draftCount ?? 0) +
  Object.values(issueRemarks.value).filter(remark => remark.trim()).length)
const unsavedCount = computed(() => (form.value?.items.filter(dirty).length ?? 0) +
  issueDraftCount.value + conclusionDraftCount.value)
const hasUnsaved = computed(() => unsavedCount.value > 0 || saving.value || Boolean(batchDialog.value?.dirty))
const canDownload = computed(() => !loading.value && !issuesLoading.value && !saving.value &&
  !failure.value && !issueFailure.value && !pendingMaterial.value && Boolean(
    publication.value.visibleIssues.length || publication.value.attention.length || passedCount.value ||
    publication.value.cards.some(({ row }) => hasSavedFilingRuleReview(row?.item.review)) ||
    [...publication.value.summaries.values()].some(summary => summary.show) ||
    !activeScope.value && form.value?.legacyIdentityReview,
  ))
const downloadFailure = ref('')
const reviewBusy = computed(() => loading.value || issuesLoading.value || saving.value ||
  Boolean(failure.value || issueFailure.value || pendingMaterial.value || unsavedCount.value))
const correctionDisabled = computed(() => reviewBusy.value || batchPendingOpen.value)
const canShowCorrection = computed(() => Boolean(props.currentJob && props.jobId && form.value && !pendingMaterial.value &&
  issueMaterialRevision.value === form.value.materialRevision))
const topologyComparisonLabels = { matched: '已核对', different: '不一致', pending: '待核实' }
const reviewedCount = computed(() => form.value?.items.filter(item => item.review && item.review.status !== 'pending').length ?? 0)
const selection = shallowRef<{ rule: string; index: number; issueId?: string; evidence: FilingRuleEvidence; unified?: boolean; topology?: boolean }>()
const workspace = ref<HTMLElement>()
const commentPane = ref<HTMLElement>()
const commentList = ref<HTMLElement>()
const scopeTabs = ref<HTMLElement>()
const commentPanelId = useId()
const linkedAnchors = shallowRef<ReadonlySet<string>>(new Set())
const activeIndex = computed(() => form.value?.items.findIndex(item => item.ruleId === selection.value?.rule) ?? -1)
let frame = 0
let evidenceRevision = 0
let resize: ResizeObserver | undefined

/**
 * 用途 搜索审核事项、结论及可见的原件信息。
 * 参数 fields 为候选标题、说明及引文文字。
 * 返回值 所有搜索词都出现在候选信息时为真。
 */
function matchesSearch(...fields: (string | undefined)[]) {
  if (!searchTerms.value.length) return true
  const text = fields.filter(Boolean).join(' ').normalize('NFKC').toLowerCase()
  return searchTerms.value.every(term => text.includes(term))
}

/**
 * 用途 为审核批注搜索提供原件位置及当前引文。
 * 参数 evidence 为可导航的原件依据。
 * 返回值 原件名称、位置及实际引文。
 */
function evidenceSearchText(evidence: FilingRuleEvidence) {
  return [evidence.fileName, evidence.location, evidence.quote, evidence.previewText]
}

/**
 * 用途 将同一规则的独立结果放入各自的风险分区，并保留未保存的人审意见。
 * 参数 card 为发布卡片，risk 为分区，alreadyEdited 表示该规则已渲染人工意见输入。
 * 返回值 当前分区内容及匹配证据，无匹配时为空。
 */
function filterReviewCard(card: ReviewCard, risk: ReviewGroup, alreadyEdited: boolean) {
  const { title, item, check } = card
  const draft = item && hasRuleDraft(item)
  if (risk === 'passed') {
    const show = card.passedOnly && showPassedReview.value || check?.status === 'pass' && card.showSummary
    if (!show || !matchesSearch(title, card.summaryMessage)) return
    return { ...card, issues: [], attention: [] }
  }
  if (risk === 'not_applicable' && !showNotApplicableReview.value && draft) return
  const records = risk === 'records'
  const draftOnly = records && draft && !alreadyEdited
  if (records && riskFilter.value && !draftOnly) return
  const groupRisk = records ? undefined : risk
  const issues = card.issues.filter(issue => filingIssueRisk(issue) === groupRisk && matchesSearch(title,
    issue.message, issue.code, issue.place, issue.review?.remark,
    ...issueReviewCitations(issue).flatMap(citation => evidenceSearchText(citation.evidence))))
  const attention = card.attention.filter(entry => filingAttentionRisk(entry) === groupRisk &&
    matchesSearch(title, entry.label, entry.message, ...entry.evidence.flatMap(evidenceSearchText)))
  const evidenceGroups = card.evidenceGroups.filter(group => {
    const topology = group.comparison?.status === 'different' ? 'defect' : 'pending'
    if (group.comparison ? groupRisk !== topology && card.summaryRisk !== groupRisk : card.summaryRisk !== groupRisk) return false
    return matchesSearch(title, group.comparison?.message, ...group.citations.flatMap(citation => evidenceSearchText(citation.evidence)))
  })
  const summary = card.summaryRisk === groupRisk && matchesSearch(title, card.summaryMessage, item?.review?.remark)
  const neutral = records && !card.passedOnly && !card.notApplicableOnly && !card.summaryRisk && check?.status !== 'pass' &&
    !card.issues.length && !card.attention.length && summary
  if (!draftOnly && !neutral && !issues.length && !attention.length && !evidenceGroups.length && !(summary && groupRisk)) return
  const showSummary = summary && card.showSummary && check?.status !== 'pass'
  return { ...card, issues, attention, evidenceGroups, showSummary }
}

/**
 * 用途 下载当前附件或全部审核项的批注及已保存的人工意见。
 * 参数 无，使用当前材料版本和批注范围。
 * 返回值 无；无法创建文件时在批注区显示错误。
 */
function downloadComments() {
  if (!reviewInternalsEnabled) return
  const current = form.value
  if (!current || !canDownload.value) return
  downloadFailure.value = ''
  try {
    const scope = selectedScope.value
    const file = buildFilingReviewDownload(scope?.rows ?? allRows.value, scope?.unassigned ?? allUnassignedIssues.value, {
      title: props.filingTitle, revision: current.materialRevision, source: props.source,
      scope: activeScope.value ? '当前附件（' + activeScope.value.fileName + '）' : '全部审核项',
      legacyReview: activeScope.value ? undefined : current.legacyIdentityReview,
      coverage: scope ? scope.coverage : props.coverage, compact: publication.value.compact,
      topology: topologyInventory.value, conclusionReviews: conclusionReviews.value,
    })
    if (!file) return
    const link = document.createElement('a')
    const url = URL.createObjectURL(new Blob([file.text], { type: 'text/csv;charset=utf-8' }))
    link.href = url
    link.download = file.fileName
    window.setTimeout(() => URL.revokeObjectURL(url), 30000)
    link.click()
  } catch {
    downloadFailure.value = '批注下载失败，请重试。'
  }
}

/**
 * 用途 导出当前范围内经人工确认的结论作为基准标注。
 * 参数 无。
 * 返回值 无，关闭内部导出或没有已确认结论时不生成文件。
 */
function downloadBenchmarkLabels() {
  if (!reviewInternalsEnabled) return
  if (!conclusions.value.conclusionList.length ||
    !Object.values(conclusionReviews.value).some(review => review.decision === 'confirmed')) return
  const file = buildAuditBenchmarkLabels(conclusions.value.conclusionList,
    Object.fromEntries(Object.entries(conclusionReviews.value).map(([id, review]) => [id, {
      decision: review.decision, remark: review.remark, reviewer: review.reviewer, reviewedAt: review.reviewedAt,
    }])))
  const blob = new Blob([file.text], { type: 'application/json;charset=utf-8' })
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = file.fileName
  link.click()
  URL.revokeObjectURL(link.href)
}

/**
 * 用途 下载当前审阅范围的一句话结论、原文定位和已保存的复核结果。
 * 参数 无。
 * 返回值 无，导出失败时在页面提示。
 */
function downloadConclusions() {
  const current = form.value
  if (!current || !canDownload.value) return
  downloadFailure.value = ''
  try {
    const scope = selectedScope.value
    const file = buildAuditConclusionDownload(conclusions.value, {
      coverage: props.coverage, topology: topologyInventory.value,
      title: props.filingTitle, revision: current.materialRevision,
      scope: activeScope.value ? '当前附件（' + activeScope.value.fileName + '）' : '全部审核项',
    }, Object.fromEntries(Object.entries(conclusionReviews.value).map(([id, review]) => [id, {
      decision: review.decision, remark: review.remark, reviewer: review.reviewer, reviewedAt: review.reviewedAt,
    }])))
    const link = document.createElement('a')
    const url = URL.createObjectURL(new Blob([file.text], { type: 'text/csv;charset=utf-8' }))
    link.href = url
    link.download = file.fileName
    window.setTimeout(() => URL.revokeObjectURL(url), 30000)
    link.click()
  } catch {
    downloadFailure.value = '结论清单下载失败，请重试。'
  }
}

/**
 * 用途 按问题标识维护逐条复核草稿，空白时移除草稿。
 * 参数 key 为问题标识，text 为输入的复核备注。
 * 返回值 无。
 */
function editIssueRemark(key: string, text: string) {
  if (text) issueRemarks.value[key] = text
  else delete issueRemarks.value[key]
}

/**
 * 用途 在用户明确放弃过期草稿时清理该批次的逐条备注。
 * 参数 无。
 * 返回值 无。
 */
function discardIssueRemarks() {
  issueEditorOpen.value = false
  issueRemarks.value = {}
}

/**
 * 用途 离开补录窗口前保护未保存内容，需要查看证据时打开对应原件。
 * 参数 evidence 为用户选择的原件出处，普通关闭时省略。
 * 返回值 无。
 */
function closeIssueEditor(evidence?: FilingRuleEvidence) {
  if (issueSaves.value.size || issueEditor.value?.saving) return
  if (issueDraftCount.value && !window.confirm('补录或逐条复核尚未保存。确定放弃草稿并关闭？')) return
  discardIssueRemarks()
  if (evidence) {
    clearCitation()
    void openEvidence(wordEvidenceTarget(evidence, props.attachments))
  }
}

/**
 * 用途 提交逐条复核并在完成后清理此次保存的草稿。
 * 参数 issue、decision、remark 为对应事项、复核结论和说明。
 * 参数 markAsBenchmarkSample 为是否把本次误报或漏报改判标为评测样本。
 * 返回值 保存完成后的异步任务，保存失败时保留说明。
 */
async function reviewIssue(
  issue: FilingAuditIssue, decision: FilingIssueDecision, remark: string, markAsBenchmarkSample = false,
) {
  const { issueId } = issue
  if (issueEditorDisabled.value) throw new ApiError(409, 'issue_snapshot_changed', '请等待材料及问题列表就绪。')
  if (issueSaves.value.has(issueId)) throw new ApiError(409, 'issue_review_pending', '该条复核正在保存。')
  const original = auditIssues.value.find(item => item.issueId === issueId && item.review?.version === issue.review?.version)
  if (!original) throw new ApiError(409, 'issue_snapshot_changed', '问题列表已更新，请重新读取后再复核。')
  const batch = issueDraftBatch
  const submittedDraft = issueRemarks.value[issueId]
  issueSaves.value.add(issueId)
  try {
    await persistIssueReview(original, decision, remark, markAsBenchmarkSample)
    if (issueDraftBatch === batch && issueRemarks.value[issueId] === submittedDraft) delete issueRemarks.value[issueId]
  } finally {
    issueSaves.value.delete(issueId)
  }
}

/**
 * 用途 激活某条审核依据并跳转原文，保留右侧批注当前的滚动位置。
 * 参数 rule、index、evidence、issueId 为规则、位置、出处和事项标识，reviewRange 表示查阅线索。
 * 参数 unified、topology 分别表示引用来自统一结论、拓扑逐设备表。
 * 返回值 无。
 */
async function selectEvidence(rule: string, index: number, evidence: FilingRuleEvidence, issueId?: string,
  reviewRange = false, unified = false, topology = false) {
  selection.value = { rule, index, evidence, issueId, unified, topology }
  await openEvidence(wordEvidenceTarget(evidence, props.attachments, reviewRange))
  queueHighlights()
}

/**
 * 用途 通过逐设备清单打开原图或 R02 段落，沿用原有的预览和高亮逻辑。
 * 参数 evidence 为相应一侧的实际原件出处。
 * 返回值 完成预览切换的异步任务。
 */
function selectTopologyEvidence(evidence: FilingRuleEvidence) {
  return selectEvidence('assets', 0, evidence, undefined, false, false, true)
}

/**
 * 用途 判断某一侧证据是否为用户当前选中的原件位置。
 * 参数 evidence 为设备清单中的候选出处。
 * 返回值 位置和摘录均与当前点击一致时为真。
 */
function isSelectedTopologyEvidence(evidence: FilingRuleEvidence) {
  const current = selection.value?.evidence
  return Boolean(current && findFilingCitationIndex([evidence], current) === 0)
}

/**
 * 用途 等附件状态生效后再给当前预览器交付引文。
 * 参数 source 为当前引用对应的附件、归档成员及物理位置。
 * 返回值 完成附件切换及视图更新的异步任务。
 */
async function openEvidence(source?: WordEvidenceTarget) {
  const revision = ++evidenceRevision
  if (!source || source.attachment.id !== activeAttachment.value?.id) target.value = undefined
  if (!source) return
  const next = await activateFilingEvidence(source, () => activeAttachment.value?.id,
    id => { attachmentId.value = id }, nextTick, () => revision === evidenceRevision)
  if (next) target.value = next
}

/**
 * 用途 点击问题正文时跳到该事项第一条可访问的实际出处。
 * 参数 rule、issue 分别为正式规则索引和要查看的问题。
 * 返回值 原件切换的异步任务。没有可访问出处时为空。
 */
function locateIssue(rule: string, issue: FilingAuditIssue) {
  const citations = issueReviewCitations(issue)
  const index = citations.findIndex(item => props.attachments.some(attachment => attachment.id === item.evidence.attachmentId))
  const citation = citations[index]
  if (citation) return selectEvidence(rule, index, citation.evidence, issue.issueId, citation.reviewRange)
}

/**
 * 用途 判断问题是否至少有一处当前允许打开的原件。
 * 参数 issue 为问题卡使用的审核结果。
 * 返回值 有证据或人工查阅位置属于当前材料时为真。
 */
function canLocateIssue(issue: FilingAuditIssue) {
  return issueReviewCitations(issue).some(item => props.attachments.some(attachment => attachment.id === item.evidence.attachmentId))
}

/**
 * 用途 从材料版本差异找到本版已发布事项，打开它的确切原件位置。
 * 参数 issue 为对比接口返回的本版未修复或新增事项。
 * 返回值 完成本版原件导航的异步任务。
 */
async function locateVersionIssue(issue: FilingAuditIssue) {
  changeRisk()
  search.value = ''
  await changeScope()
  const current = allPublication.value.visibleIssues.find(entry => entry.issueId === issue.issueId)
  if (current) {
    await locateIssue(filingReviewRuleId(current.ruleId, current.checkKey || current.field) ?? unassignedKey, current)
    return
  }
  const target = issueReviewCitations(issue).find(citation =>
    props.attachments.some(file => file.id === citation.evidence.attachmentId))
  if (target) {
    clearCitation()
    await openEvidence(wordEvidenceTarget(target.evidence, props.attachments, target.reviewRange))
  }
}

/**
 * 用途 从全局简报跳出局部筛选，展开结论并优先打开焦点指定的原文。
 * 参数 focus 为服务端发布的重点结论及可选证据。
 * 返回值 完成卡片和原件定位的异步任务，无可定位原件时仅聚焦对应卡片。
 */
async function locateFocus(focus: FilingReviewFocus) {
  const finding = allConclusions.value.conclusionList.find(item => item.id === focus.conclusionId)
  if (!finding) return
  const context = conclusionContext.value
  clearCitation()
  search.value = ''
  chooseConclusionRisk('')
  if (routinePending(finding)) routinePendingOpen.value = true
  if (auditFindingBlocker(finding) === 'object') showObjectChildren.value = true
  await changeScope()
  await nextTick()
  if (context !== conclusionContext.value) return
  const card = conclusionCards.value.find(node => node.getAttribute('data-audit-conclusion') === finding.id)
  card?.focus({ preventScroll: true })
  card?.scrollIntoView({ block: 'nearest' })
  const references = conclusionCitations(finding)
  const preferred = focus.evidenceRef
  const index = preferred ? findFilingCitationIndex(references.map(entry => entry.evidence), preferred) : -1
  const citation = references[index]
  if (preferred && canLocateConclusionEvidence(preferred, citation?.reviewRange)) {
    await selectEvidence(finding.ruleIds[0] ?? '', index, preferred, finding.id, citation?.reviewRange, true)
  } else if (references[0]) {
    await selectEvidence(finding.ruleIds[0] ?? '', 0, references[0].evidence, finding.id, references[0].reviewRange, true)
  }
}

/**
 * 用途 清除此前的原文锚点和批注激活态。
 * 参数 无。
 * 返回值 无。
 */
function clearCitation() {
  evidenceRevision++
  selection.value = target.value = undefined
  linkedAnchors.value = new Set()
}

/**
 * 用途 为当前附件中可定位的审核依据生成段落标识。
 * 参数 evidence 为审核依据，包含附件标识和原始出处。
 * 返回值 当前预览可匹配的段落标识，其他附件或无段号时为空。
 */
function citationParagraph(evidence: FilingRuleEvidence) {
  const attachment = activeAttachment.value
  if (!attachment || attachment.id !== evidence.attachmentId) return
  const source = wordEvidenceTarget(evidence, [attachment])
  return wordParagraphKey(source?.member, source?.paragraph)
}

/**
 * 用途 判断结论能否回查原件，PDF 禁止仅凭引文或坐标猜页。
 * 参数 evidence 为结论的附件与原文位置，reviewRange 表示允许打开原件查阅。
 * 返回值 出处可作为定位操作时为真。
 */
function canLocateConclusionEvidence(evidence: FilingRuleEvidence, reviewRange = false) {
  const anchor = wordEvidenceTarget(evidence, props.attachments, reviewRange)
  if (isFilingPdf(evidence)) return Boolean(anchor?.page)
  return hasFilingEvidenceAnchor(anchor) || Boolean(reviewRange && anchor)
}

/**
 * 用途 从预览器选择需要阅读的原件，保留当前批注筛选。
 * 参数 id 为用户选择的备案附件标识。
 * 返回值 更新原件后的异步任务。
 */
async function chooseAttachment(id: string) {
  clearCitation()
  attachmentId.value = id
  await nextTick()
  queueHighlights()
}

/**
 * 用途 在附件批注与整份备案的审核表之间切换。
 * 参数 id 为附件标识，省略时回到整案。
 * 返回值 恢复批注滚动位置后的异步任务。
 */
async function changeScope(id = '') {
  if (scopeAttachmentId.value === id) return
  const previous = rememberPosition()
  clearCitation()
  scopeAttachmentId.value = id
  if (id) attachmentId.value = id
  const next = scopeKey.value
  await nextTick()
  if (next !== scopeKey.value) return
  restorePosition(previous, positions.get(next))
  queueHighlights()
}

/**
 * 用途 用方向键、Home 或 End 在整案和各份附件的标签页间移动。
 * 参数 event 为标签页收到的键盘事件。
 * 返回值 无；匹配的目标获得焦点并切换批注范围。
 */
function navigateAttachmentScopes(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  const tabs = Array.from(scopeTabs.value?.querySelectorAll<HTMLButtonElement>('[role=tab]') ?? [])
  if (!tabs.length) return
  const current = tabs.findIndex(tab => tab === event.target)
  const step = event.key === 'ArrowLeft' ? -1 : 1
  const index = event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 :
    (current + step + tabs.length) % tabs.length
  const next = tabs[index]
  if (!next) return
  event.preventDefault()
  next.focus()
  void changeScope(next.dataset.attachmentScope)
}

/**
 * 用途 切换批注结论筛选并展开所选的已通过或不适用区域。
 * 参数 risk 为批注结论，省略时显示当前材料范围的全部批注。
 * 返回值 无。
 */
function changeRisk(risk?: FilingReviewRisk) {
  if (riskFilter.value !== risk && commentPane.value) commentPane.value.scrollTop = 0
  riskFilter.value = risk
  if (risk === 'passed') passedOpen.value = true
  if (risk === 'not_applicable') showNotApplicableReview.value = true
}

/**
 * 用途 记录当前阅读的审核项及其在滚动区内的位置。
 * 参数 无。
 * 返回值 当前作用域的位置，滚动区未挂载时为空。
 */
function rememberPosition(): ReviewPosition | undefined {
  const pane = commentPane.value
  if (!pane) return
  const bounds = pane.getBoundingClientRect()
  const visible = [...pane.querySelectorAll<HTMLElement>('[data-review-item]')]
    .filter(card => isVerticallyVisible(card.getBoundingClientRect(), bounds))
  const anchor = visible.find(card => card.dataset.reviewItem === selection.value?.rule) ?? visible[0]
  const position = {
    ruleId: anchor?.dataset.reviewItem, offset: anchor ? anchor.getBoundingClientRect().top - bounds.top : 0,
    scrollTop: pane.scrollTop,
  }
  positions.set(scopeKey.value, position)
  return position
}

/**
 * 用途 尽量把相同审核项保留在原位置，找不到时恢复目标范围的阅读位置。
 * 参数 preferred、fallback 为优先和备用的滚动锚点。
 * 返回值 无。
 */
function restorePosition(preferred?: ReviewPosition, fallback?: ReviewPosition) {
  const pane = commentPane.value
  if (!pane) return
  const cards = [...pane.querySelectorAll<HTMLElement>('[data-review-item]')]
  for (const position of [preferred, fallback]) {
    if (!position?.ruleId) continue
    const card = cards.find(item => item.dataset.reviewItem === position.ruleId)
    if (!card) continue
    pane.scrollTop += card.getBoundingClientRect().top - pane.getBoundingClientRect().top - position.offset
    return
  }
  pane.scrollTop = fallback?.scrollTop ?? 0
}

/**
 * 用途 在窄屏上从文档回到正在核对的审核项依据。
 * 参数 无。
 * 返回值 必要时展开折叠区域后定位引文的异步任务。
 */
async function returnToCitation() {
  const rule = selection.value?.rule
  const finding = conclusions.value.conclusionList.find(item => item.id === selection.value?.issueId)
  if (finding && !workspace.value?.querySelector('[data-current-citation]')) {
    conclusionRiskFilter.value = attentionFilter.value = pendingBlocker.value = ''
    if (routinePending(finding)) routinePendingOpen.value = true
    if (auditFindingBlocker(finding) === 'object') showObjectChildren.value = true
  }
  if (riskFilter.value && !workspace.value?.querySelector('[data-current-citation]')) {
    changeRisk()
    await nextTick()
  }
  if (search.value && !workspace.value?.querySelector('[data-current-citation]')) search.value = ''
  if (selection.value?.issueId?.startsWith('passed:')) passedOpen.value = true
  if (!showNotApplicableReview.value && notApplicableRows.value.some(card => card.ruleId === rule)) {
    showNotApplicableReview.value = true
  }
  await nextTick()
  const button = workspace.value?.querySelector<HTMLElement>('[data-current-citation]')
  button?.focus({ preventScroll: true })
  button?.scrollIntoView({ block: 'center' })
}

/**
 * 用途 合并预览和批注的滚动及尺寸变化，在下一帧更新原文高亮。
 * 参数 无。
 * 返回值 无。
 */
function queueHighlights() {
  if (!frame) frame = requestAnimationFrame(updateHighlights)
}

/**
 * 用途 判断内容是否至少有一部分位于滚动面板的垂直可见范围。
 * 参数 bounds、pane 分别为内容和面板的边界。
 * 返回值 两个垂直范围相交时为真。
 */
function isVerticallyVisible(bounds: DOMRect, pane: DOMRect) {
  return Math.min(bounds.bottom, pane.bottom) > Math.max(bounds.top, pane.top)
}

/**
 * 用途 收集两侧都可见的审核依据对应的原文段落标识。
 * 参数 preview、comments 为原文与批注的滚动区，pane、column 为各自边界。
 * 返回值 当前需要高亮的段落标识集合。
 */
function visibleAnchors(preview: HTMLElement, comments: HTMLElement, pane: DOMRect, column: DOMRect) {
  const origins = new Map(Array.from(preview.querySelectorAll<HTMLElement>('[data-review-paragraph]'),
    paragraph => [paragraph.dataset.reviewParagraph, paragraph]))
  const anchors = new Set<string>()
  for (const button of comments.querySelectorAll<HTMLElement>('[data-review-citation]')) {
    const anchor = button.dataset.reviewCitation
    if (!anchor || !isVerticallyVisible(button.getBoundingClientRect(), column)) continue
    const origin = origins.get(anchor)
    if (origin && isVerticallyVisible(origin.getBoundingClientRect(), pane)) anchors.add(anchor)
  }
  return anchors
}

/**
 * 用途 在原文和批注的可见范围变化时同步段落高亮。
 * 参数 无。
 * 返回值 无。
 */
function updateHighlights() {
  frame = 0
  const root = workspace.value
  const preview = root?.querySelector<HTMLElement>('[data-review-preview]')
  const comments = commentPane.value
  if (!root || !preview || !comments) return
  const pane = preview.getBoundingClientRect()
  const right = comments.getBoundingClientRect()
  const anchors = visibleAnchors(preview, comments, pane, right)
  if (linkedAnchors.value.size !== anchors.size || [...anchors].some(key => !linkedAnchors.value.has(key))) {
    linkedAnchors.value = anchors
  }
}

/**
 * 用途 重新读取人工审核、材料预览及所属备案的预审状态。
 * 参数 无。
 * 返回值 无。
 */
function refresh() {
  if (issueDraftCount.value && !window.confirm('还有未保存的逐条复核说明。若读取到新批次，旧批次草稿会被清除。是否继续？')) return
  previewRefresh.value++
  emit('refresh')
  void load()
  void reloadIssues()
  void loadConclusionReviews()
}

/**
 * 用途 从业务接口读取当前材料版本的审核规则和已保存的人审意见。
 * 参数 无。
 * 返回值 读取完成后的异步任务。
 */
async function load() {
  if (loading.value) return
  const operation = requests
  const path = props.path
  loading.value = true
  failure.value = ''
  try {
    const result = await api<FilingMaterialReview>(path + '/prechecks/review', { signal: operation.signal })
    if (requests !== operation) return
    applyReviews(result)
  } catch (error) {
    if (requests === operation && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (requests === operation) loading.value = false
  }
}

/**
 * 用途 应用服务端审核记录，同时保留需要继续核对的草稿。
 * 参数 result 为当前材料及其最新审核意见。
 * 返回值 无。
 */
function applyReviews(result: FilingMaterialReview) {
  const previous = form.value
  const sameMaterial = previous?.materialRevision === result.materialRevision
  if (previous && !sameMaterial && hasUnsaved.value) {
    pendingMaterial.value = result
    return
  }
  pendingMaterial.value = undefined
  const items = result.items.map(item => {
    const old = sameMaterial ? previous?.items.find(entry => entry.ruleId === item.ruleId) : undefined
    if (old && dirty(old) && !matchesReview(old.draft, item.review)) {
      return { ...item, draft: { ...old.draft, saving: false, failure: '' } }
    }
    const draft: Draft = {
      status: item.review?.status ?? 'pending', remark: item.review?.remark ?? '',
      baseVersion: item.review?.version ?? 0, saving: false, failure: '',
    }
    return { ...item, draft }
  })
  form.value = { ...result, items }
}

/**
 * 用途 在用户确认放弃旧草稿后应用新材料的审核记录。
 * 参数 无。
 * 返回值 无。
 */
function acceptNewMaterial() {
  const next = pendingMaterial.value
  if (!next) return
  discardIssueRemarks()
  conclusionDraftBatches.value = {}
  form.value = undefined
  applyReviews(next)
}

/**
 * 用途 判断草稿内容是否已经与保存记录一致。
 * 参数 draft、review 为当前草稿和最新保存的意见。
 * 返回值 审核结论和备注均一致时为真。
 */
function matchesReview(draft: Draft, review?: FilingRuleReview) {
  return draft.status === (review?.status ?? 'pending') &&
    draft.remark.trim() === (review?.remark ?? '')
}

/**
 * 用途 保持正在编辑、保存或需重试的人工意见可见。
 * 参数 item 为绑定人工审核草稿的规则。
 * 返回值 当前项还有需继续处理的人工修改时为真。
 */
function hasRuleDraft(item: Row) {
  return Boolean(dirty(item) || item.draft.saving || item.draft.failure)
}

/**
 * 用途 同步不适用项折叠状态，收起时把尚未办结的人工草稿留在主列表。
 * 参数 event 为不适用项原生折叠区域发出的切换事件。
 * 返回值 无。
 */
function toggleNotApplicable(event: Event) {
  const details = event.currentTarget as HTMLDetailsElement
  showNotApplicableReview.value = details.open
}

/**
 * 用途 判断当前项是否有待保存的审核修改。
 * 参数 item 是服务端当前保存的审核。
 * 返回值 结论或备注与保存值不同时为真。
 */
function dirty(item: Row) {
  return !matchesReview(item.draft, item.review)
}

/**
 * 用途 检查同一条草稿是否基于过期的人工审核意见。
 * 参数 item 为当前审核项及其草稿。
 * 返回值 有未保存修改且审核意见版本已变化时为真。
 */
function reviewConflict(item: Row) {
  return dirty(item) && item.draft.baseVersion !== (item.review?.version ?? 0)
}

/**
 * 用途 人工核对并发变更后，按所选意见解除冲突。
 * 参数 item 为冲突项，keepDraft 表示是否继续保留自己的草稿。
 * 返回值 无，后续由用户主动保存。
 */
function resolveReviewConflict(item: Row, keepDraft: boolean) {
  const latest = item.review
  if (!keepDraft) {
    item.draft.status = latest?.status ?? 'pending'
    item.draft.remark = latest?.remark ?? ''
  }
  item.draft.baseVersion = latest?.version ?? 0
  item.draft.failure = ''
}

/**
 * 用途 保存单项人工审核，同时核对材料版本和意见版本。
 * 参数 item 为当前编辑的规则行。
 * 返回值 保存完成后的异步任务。
 */
async function save(item: Row) {
  const draft = item.draft
  const current = form.value
  if (!current || loading.value || pendingMaterial.value || draft.saving ||
    !dirty(item) || reviewConflict(item)) return
  const operation = requests
  draft.saving = true
  draft.failure = ''
  try {
    const result = await api<FilingRuleReview>(props.path + '/prechecks/review/' + encodeURIComponent(item.ruleId), {
      method: 'PUT', signal: operation.signal,
      body: { status: draft.status, remark: draft.remark, materialRevision: current.materialRevision,
        expectedVersion: draft.baseVersion },
    })
    if (requests !== operation || form.value !== current) return
    item.review = result
    draft.status = result.status
    draft.remark = result.remark
    draft.baseVersion = result.version
  } catch (error) {
    if (requests !== operation || isAbort(error)) return
    draft.failure = error instanceof ApiError && error.status === 409
      ? '材料或审核意见已更新。请重新读取后核对再保存。'
      : errorText(error)
  } finally {
    draft.saving = false
  }
}

/**
 * 用途 在离开审阅页面前保护尚未保存的人工审核。
 * 参数 无。
 * 返回值 允许离开时为真。
 */
function confirmLeaving() {
  return !hasUnsaved.value || window.confirm('有未保存的人工审核修改。确定离开材料审阅？')
}

/**
 * 用途 在浏览器刷新、关闭或离开站点时请求原生确认。
 * 参数 event 为浏览器准备离开当前页面的事件。
 * 返回值 无。
 */
function protectBeforeUnload(event: BeforeUnloadEvent) {
  if (!hasUnsaved.value) return
  event.preventDefault()
  event.returnValue = ''
}

onBeforeRouteLeave(confirmLeaving)
onBeforeRouteUpdate((to, from) => to.params.id === from.params.id || confirmLeaving())
watch(hasUnsaved, enabled => {
  if (enabled) window.addEventListener('beforeunload', protectBeforeUnload)
  else window.removeEventListener('beforeunload', protectBeforeUnload)
})

watch(() => [props.path, props.revision] as const, ([path], before) => {
  clearCitation()
  downloadFailure.value = ''
  requests.abort()
  requests = new AbortController()
  if (path !== before?.[0]) {
    form.value = pendingMaterial.value = undefined
    attachmentId.value = ''
    scopeAttachmentId.value = ''
    search.value = ''
    riskFilter.value = undefined
    passedOpen.value = showPassedReview.value = showNotApplicableReview.value = false
    positions.clear()
    if (commentPane.value) commentPane.value.scrollTop = 0
  }
  loading.value = false
  void load()
}, { immediate: true })
watch(() => [props.path, props.jobId] as const, ([path, job], previous) => {
  const batch = job ? `${path}:${job}` : ''
  if (path !== previous?.[0] || batch && batch !== issueDraftBatch) {
    discardIssueRemarks()
    issueDraftBatch = batch
  }
}, { immediate: true })
watch(focusedSource, (source, previous) => {
  if (!source) {
    if (previous && !selection.value) clearCitation()
    return
  }
  clearCitation()
  void openEvidence(source)
}, { immediate: true })
watch(cardGroups, queueHighlights, { flush: 'post' })
watch(commentList, (list, previous) => {
  if (previous) resize?.unobserve(previous)
  if (list) resize?.observe(list)
})
watch([() => props.checks, () => props.coverage, auditIssues], () => {
  const chosen = selection.value
  if (!chosen) return
  if (chosen.topology) {
    const refs = topologyInventory.value.flatMap(group => group.rows.flatMap(row => row.evidence))
    if (findFilingCitationIndex(refs, chosen.evidence) < 0) clearCitation()
    return
  }
  if (chosen.unified) {
    const finding = allConclusions.value.conclusionList.find(item => item.id === chosen.issueId)
    const refs = finding ? conclusionCitations(finding).map(citation => citation.evidence) : []
    const index = findFilingCitationIndex(refs, chosen.evidence)
    if (index < 0) clearCitation()
    else if (chosen.index !== index) selection.value = { ...chosen, index }
    return
  }
  if (chosen.issueId?.startsWith('passed:') || chosen.issueId?.startsWith('attention:')) {
    const { passedGroups, attention } = allPublication.value
    const entries = chosen.issueId.startsWith('passed:')
      ? passedGroups.find(group => group.ruleId === chosen.rule)?.entries ?? []
      : attention.filter(entry => (entry.ruleId ?? unassignedKey) === chosen.rule)
    if (!entries.some(entry => entry.evidence.some(evidence =>
      evidence.quote === chosen.evidence.quote && sameFilingCitationPosition(evidence, chosen.evidence)))) {
      clearCitation()
    }
    return
  }
  const issue = chosen.issueId ? allPublication.value.visibleIssues.find(item => item.issueId === chosen.issueId) : undefined
  const current = chosen.issueId
    ? issue && issueReviewCitations(issue)[chosen.index]?.evidence
    : checks.value.get(chosen.rule)?.evidence?.[chosen.index]
  const { attachmentId, fileName, scopeId, location, quote, kind, visualRegionId } = chosen.evidence
  if (current?.attachmentId !== attachmentId || current.fileName !== fileName ||
    current.scopeId !== scopeId || current.location !== location || current.quote !== quote ||
    current.kind !== kind || current.visualRegionId !== visualRegionId) clearCitation()
})
onMounted(() => {
  resize = new ResizeObserver(queueHighlights)
  if (workspace.value) resize.observe(workspace.value)
  if (commentList.value) resize.observe(commentList.value)
})
onBeforeUnmount(() => {
  conclusionRequest?.abort()
  requests.abort()
  resize?.disconnect()
  cancelAnimationFrame(frame)
  window.removeEventListener('beforeunload', protectBeforeUnload)
})
</script>

<template>
  <div class="material-review">
    <div class="review-heading">
      <h3>逐项审核</h3>
      <PrecheckBatch v-if="jobId" :key="jobId" :job-id="jobId" />
      <template v-if="form">
        <span class="muted">已保存审核 {{ reviewedCount }} / {{ form.items.length }} 项</span>
        <div class="review-progress" aria-hidden="true">
          <span v-for="item in form.items" :key="item.ruleId" :data-status="item.review?.status"
            :class="{ 'progress-current': item.ruleId === selection?.rule }" />
        </div>
        <span v-if="activeIndex >= 0" class="muted">当前第 {{ activeIndex + 1 }} 项</span>
        <span v-if="unsavedCount" class="review-unsaved" role="status">{{ unsavedCount }} 项未保存</span>
      </template>
      <button type="button" class="button neutral small" :disabled="loading || saving"
        @click="refresh"><RefreshCw :size="15" aria-hidden="true" />重新读取</button>
    </div>
    <p v-if="failure" class="form-message error-message" role="alert">{{ failure }}</p>
    <p v-if="downloadFailure" class="form-message error-message" role="alert">{{ downloadFailure }}</p>
    <p v-if="focusEvidence && !focusedSource?.paragraph && !focusedSource?.page && !focusedSource?.quote"
      class="form-message warning-message" role="status">
      这处证据暂时无法定位原文，请从材料列表查看原件。
    </p>
    <p v-if="loading && !form" class="hint-row" role="status">正在读取逐项审核…</p>
    <div v-if="pendingMaterial" class="form-message warning-message review-material-update" role="alert">
      <p>材料已更新。以下草稿属于上一个材料版本，请先核对或复制需要保留的内容。</p>
      <button type="button" class="button neutral small" :disabled="loading || saving"
        @click="acceptNewMaterial">放弃旧草稿并读取新材料</button>
    </div>
    <div v-else-if="!jobId && issueDraftCount" class="form-message warning-message review-material-update" role="alert">
      <p>旧预审批次还有 {{ issueDraftCount }} 条未保存的复核说明。</p>
      <button type="button" class="button neutral small" :disabled="saving" @click="discardIssueRemarks">
        放弃旧批次的逐条草稿
      </button>
    </div>
    <details v-if="otherConclusionDrafts.length" class="form-message warning-message review-material-update">
      <summary>其他批次还有 {{ otherConclusionDrafts.length }} 条未保存的结论备注</summary>
      <p v-for="(draft, index) in otherConclusionDrafts" :key="index">
        <strong>{{ draft.title }}</strong> · {{ draft.remark || (draft.sample ? '已勾选评测样本' : '已清空原备注') }}
      </p>
      <button type="button" class="button neutral small" @click="discardOtherConclusionDrafts">放弃这些草稿</button>
    </details>
    <details v-if="form?.legacyIdentityReview" class="legacy-identity-review">
      <summary>历史人工审核 · 系统信息和单位信息</summary>
      <p class="review-record">
        <strong>{{ reviewLabels[form.legacyIdentityReview.status] }}</strong>
        <span>{{ form.legacyIdentityReview.reviewer }} · {{ formatTime(form.legacyIdentityReview.reviewedAt) }}</span>
      </p>
      <p v-if="form.legacyIdentityReview.remark">{{ form.legacyIdentityReview.remark }}</p>
    </details>
    <div v-if="canShowCorrection && jobId && form" class="review-correction-tools">
      <FilingMaterialVersionComparison :key="`${path}:${jobId}:${previewRefresh}`" :path="path" :job-id="jobId"
        :attachments="attachments" @locate="locateVersionIssue"
        @select="selectEvidence('', 0, $event)" />
      <FilingCorrectionNotice :key="`${path}:${jobId}`" :title="filingTitle" :revision="form.materialRevision"
        :conclusions="reviewedAllConclusions" :disabled="correctionDisabled" :can-prepare="Boolean(canPrepareCorrection)"
        @prepare="emit('prepareCorrection', $event)" />
    </div>
    <details v-if="previousUnverified.length" class="material-review-update">
      <summary>同版上批事项 · 本次未核验 {{ previousUnverified.length }} 项</summary>
      <ul>
        <li v-for="(item, index) in previousUnverified" :key="index">
          {{ item.title }} · {{ filingFindingSummary(item) }}
        </li>
      </ul>
    </details>
    <FilingIssueReview v-if="issueEditorOpen && form && jobId" ref="issueEditor"
      :path="path" :job-id="jobId" :material-revision="form.materialRevision" :attachments="attachments"
      :rules="form.items" :issues="auditIssues" :remarks="issueRemarks" :review="reviewIssue"
      :reload="reloadIssues" :disabled="issueEditorDisabled" :issue-failure="issueFailure"
      @remark="editIssueRemark" @close="closeIssueEditor()" @evidence="closeIssueEditor" />
    <FilingRoutineReviewDialog v-if="batchPendingOpen && jobId && form" ref="batchDialog"
      :key="conclusionContext" :path="path" :job-id="jobId" :material-revision="form.materialRevision"
      :conclusion-ids="routineIds" :disabled="batchDisabled"
      @close="batchPendingOpen = false" @saved="applyBatchReviews" />
    <div ref="workspace" class="review-workspace" @scroll.capture="queueHighlights">
      <FilingReviewDocument :key="`${path}:${revision}:${previewRefresh}`" :path="path" :attachments="attachments"
        :attachment="activeAttachment" :target="target" :linked-anchors="linkedAnchors"
        @select-attachment="chooseAttachment" @return-to-citation="returnToCitation" @geometry="queueHighlights" />
      <section class="review-comments" aria-labelledby="review-comments-title">
        <header class="review-toolbar">
          <div class="review-toolbar-title">
            <ListChecks :size="19" aria-hidden="true" />
            <div>
              <h3 id="review-comments-title">审核结论</h3>
              <p v-if="form" class="muted" aria-live="polite">
                显示 {{ conclusions.conclusionList.length }} 项结论（按卡片计）
              </p>
            </div>
          </div>
          <div class="review-toolbar-actions">
            <button v-if="issueEditorAvailable" type="button" class="button neutral small"
              :disabled="issueEditorDisabled || saving" title="补录遗漏的缺陷，或按原始问题逐条复核"
              @click="issueEditorOpen = true">
              补录缺陷<span v-if="manualIssueCount">（{{ manualIssueCount }}）</span>
            </button>
            <button v-if="reviewInternalsEnabled" type="button" class="button neutral small" :disabled="!canDownload"
              title="下载当前范围的批注和已保存的意见" @click="downloadComments">
              <Download :size="15" aria-hidden="true" />下载批注
            </button>
            <button type="button" class="button neutral small" :disabled="!canDownload"
              title="按统一结论下载一行一个事项" @click="downloadConclusions">
              <Download :size="15" aria-hidden="true" />下载结论清单
            </button>
            <button v-if="reviewInternalsEnabled" type="button" class="button neutral small"
              :disabled="!Object.values(conclusionReviews).some(review => review.decision === 'confirmed')"
              title="仅导出人工确认的结论作为绝对召回基准" @click="downloadBenchmarkLabels">
              <Download :size="15" aria-hidden="true" />下载基准标注
            </button>
          </div>
        </header>
        <p v-if="issueFailure" class="form-message error-message" role="alert">{{ issueFailure }}</p>
        <section v-if="form && executiveSummary" class="review-brief" aria-label="全局预审简报">
          <header>
            <h4>全局预审简报</h4>
            <span class="review-risk-mark" :data-risk-level="executiveSummary.riskLevel">
              {{ riskLevelLabels[executiveSummary.riskLevel] }}
            </span>
            <span v-if="executiveSummary.routineManualCount" class="muted">
              预审列出常规线下查验 {{ executiveSummary.routineManualCount }} 项
              <template v-if="conclusionReviewPage && !conclusionReviewLoading && !conclusionReviewFailure">
                · 尚未处理 {{ routineIds.length }} 项
              </template>
            </span>
          </header>
          <p>{{ executiveSummary.headline }}</p>
          <div v-if="executiveSummary.topFocus?.length" class="review-focus">
            <button v-for="focus in executiveSummary.topFocus.slice(0, 3)" :key="focus.conclusionId"
              type="button" :title="focus.description" :aria-description="focus.description"
              :disabled="!publishedFindings.has(focus.conclusionId)" @click="locateFocus(focus)">
              {{ focus.title }}
            </button>
          </div>
        </section>
        <div v-if="form" ref="scopeTabs" class="review-scope review-scope-tabs" role="tablist"
          aria-label="按材料筛选审核批注" @keydown="navigateAttachmentScopes">
          <button type="button" role="tab" :aria-controls="commentPanelId" :aria-selected="!activeScope"
            :tabindex="activeScope ? -1 : 0" :data-count="allConclusions.conclusionList.length"
            :aria-label="'全部审核项 · ' + allConclusions.conclusionList.length + ' 项'" @click="changeScope()">
            <span>全部审核项</span>
          </button>
          <button v-for="scope in attachmentScopes" :key="scope.file.id" type="button" role="tab"
            :data-attachment-scope="scope.file.id" :aria-controls="commentPanelId" :aria-selected="activeScope?.id === scope.file.id"
            :tabindex="activeScope?.id === scope.file.id ? 0 : -1" :data-count="scope.conclusions.conclusionList.length"
            :aria-label="scope.file.fileName + ' · ' + scope.conclusions.conclusionList.length + ' 项'" :title="scope.file.fileName"
            @click="changeScope(scope.file.id)"><span>{{ scope.file.fileName }}</span></button>
        </div>
        <div v-if="form" class="review-search review-conclusion-search">
          <input v-model="search" type="search" aria-label="搜索审核结论" placeholder="搜索结论、原文或材料名称" />
        </div>
        <section v-if="form" class="review-conclusions" aria-labelledby="audit-conclusions-title">
          <header class="review-conclusions-heading">
            <h4 id="audit-conclusions-title">结论明细</h4>
            <div class="review-conclusion-metrics" aria-label="审核通过统计">
              <span class="review-metric is-pass">已通过 {{ conclusions.passedCount }} 项</span>
              <template v-if="conclusions.diff && !mixedComparison">
                <span class="review-metric">新增 {{ conclusions.diff.new }}</span>
                <span class="review-metric">变化 {{ conclusions.diff.changed }}</span>
                <span class="review-metric">修复 {{ conclusions.diff.fixed }}</span>
                <span v-if="conclusions.diff.recalls?.all" class="review-metric is-recall">历史结论召回 {{ conclusionRate(conclusions.diff.recalls.all.rate) }}%（{{ conclusions.diff.recalls.all.matched }}/{{ conclusions.diff.recalls.all.expected }}）</span>
                <span v-else class="review-metric">召回基准不足</span>
              </template>
            </div>
          </header>
          <div v-if="identityDifference" class="form-message warning-message review-identity-warning" role="status">
            办件登记名为“{{ filingTitle }}”，备案表和定级报告均为“{{ identityDifference.name }}”。
            <FilingReviewCitation v-for="(ref, index) in identityDifference.evidence" :key="index"
              :evidence="ref" compact :accessible="canLocateConclusionEvidence(ref)"
              @select="selectEvidence('system_information', index, $event)" />
          </div>
          <FilingComprehensiveScope :key="jobId" :coverage="reviewedCoverage" />
          <div class="review-conclusion-filters" role="group" aria-label="审核结论统计与筛选">
            <div class="review-conclusion-counts" aria-label="按结论筛选">
              <button type="button" :aria-pressed="!conclusionRiskFilter" @click="chooseConclusionRisk('')">全部 {{ conclusions.conclusionList.length }}</button>
              <button type="button" data-conclusion="defect" :aria-pressed="conclusionRiskFilter === 'defect'"
                @click="chooseConclusionRisk('defect')">明确缺陷 {{ conclusionCounts.defect }}</button>
              <button type="button" data-conclusion="pending" :aria-pressed="conclusionRiskFilter === 'pending'"
                @click="chooseConclusionRisk('pending')">待核实 {{ conclusionCounts.pending }}</button>
              <button type="button" data-conclusion="attention" :aria-pressed="conclusionRiskFilter === 'attention'"
                @click="chooseConclusionRisk('attention')">建议关注 {{ conclusionCounts.attention }}</button>
              <button v-if="conclusionCounts.checked" type="button" data-conclusion="checked" :aria-pressed="conclusionRiskFilter === 'checked'"
                @click="chooseConclusionRisk('checked')">已核对 {{ conclusionCounts.checked }}</button>
              <button v-if="conclusionCounts.dismissed" type="button" data-conclusion="dismissed" :aria-pressed="conclusionRiskFilter === 'dismissed'"
                @click="chooseConclusionRisk('dismissed')">不采纳 {{ conclusionCounts.dismissed }}</button>
              <button v-if="conclusionCounts.conflict" type="button" data-conclusion="conflict"
                :aria-pressed="conclusionRiskFilter === 'defect'" @click="chooseConclusionRisk('defect', false)">结论冲突 {{ conclusionCounts.conflict }}</button>
            </div>
            <div v-if="conclusionRiskFilter === 'pending' && (pendingBlockerCounts.material || pendingBlockerCounts.evidence || pendingBlockerCounts.manual || pendingBlockerCounts.execution || pendingBlockerCounts.other)"
              class="review-filter-subrow">
              <span class="review-filter-label">待核原因</span>
              <div class="review-blocker-filters" role="group" aria-label="待核原因筛选">
                <button type="button" :aria-pressed="!pendingBlocker" @click="pendingBlocker = ''">全部待核</button>
                <button v-for="(label, blocker) in auditBlockerLabels" :key="blocker" type="button"
                  :aria-pressed="pendingBlocker === blocker" @click="pendingBlocker = pendingBlocker === blocker ? '' : blocker">
                  {{ label }} <span>{{ pendingBlockerCounts[blocker] ?? 0 }}</span>
                </button>
              </div>
            </div>
            <div v-if="conclusionRiskFilter === 'attention' && (attentionGradeCounts.check || attentionGradeCounts.text || attentionGradeCounts.hint)"
              class="review-filter-subrow">
              <span class="review-filter-label">关注分级</span>
              <div class="review-grade-filters" role="group" aria-label="建议关注分级筛选">
                <button type="button" :aria-pressed="!attentionFilter" @click="attentionFilter = ''">全部关注</button>
                <button v-for="(label, grade) in attentionGradeLabels" :key="grade" type="button"
                  :aria-pressed="attentionFilter === grade" @click="attentionFilter = attentionFilter === grade ? '' : grade">
                  {{ label }} <span>{{ attentionGradeCounts[grade] ?? 0 }}</span>
                </button>
              </div>
            </div>
          </div>
          <p v-if="batchNotice" class="form-message" role="status">{{ batchNotice }}</p>
          <details v-if="objectPendingFindings.length && pendingBlocker !== 'object'" class="review-object-parent">
            <summary>对象未确认 · {{ objectPendingCount }} 项</summary>
            <p class="muted">两份材料的对象尚未确认，以下差异不能直接认定为填报错误。</p>
            <p v-if="objectPendingFindings[0]?.blockedChecks?.length" class="muted">
              涉及：{{ objectPendingFindings[0].blockedChecks.join('、') }}
            </p>
            <button type="button" class="text-action" @click="showObjectChildren = true; pendingBlocker = 'object'">查看关联待核</button>
          </details>
          <p v-if="!conclusions.conclusionList.length" class="review-empty muted">
            {{ scopeIncomplete ? '当前范围暂无已发布问题，仍有内容未核验。' : '当前范围没有需要处理的审核结论。' }}
          </p>
          <p v-if="conclusionReviewFailure" class="form-message error-message" role="status">{{ conclusionReviewFailure }}</p>
          <FilingReviewTopologyInventory v-for="group in topologyAssignments.standalone"
            :key="group.rows[0]?.index" :group="group" :can-locate="canLocateConclusionEvidence"
            :paragraph="citationParagraph" :selected="isSelectedTopologyEvidence" :unavailable="!target"
            @select="selectTopologyEvidence" />
          <section v-for="risk in conclusionRiskGroups" :key="risk.risk" class="review-conclusion-group"
            :data-conclusion-risk="risk.risk">
            <h5><span class="review-risk-mark" :class="`is-${risk.risk}`">{{ risk.label }}</span>
              <span class="muted">{{ risk.count }}</span></h5>
            <component :is="partition.routine ? 'details' : 'div'" v-for="partition in risk.partitions"
              :key="String(partition.routine)" :class="{ 'review-routine-pending': partition.routine }"
              :open="partition.routine ? routinePendingOpen || searchTerms.length > 0 : undefined">
              <summary v-if="partition.routine" @click.prevent="routinePendingOpen = !routinePendingOpen">
                常规线下查验 · {{ partition.items.length }} 项
                <button v-if="batchAvailable" type="button" class="button neutral small"
                  :disabled="batchDisabled" :title="batchDisabled ? '请先保存草稿，并确认材料和复核记录已就绪' : '核对本批次全部未处理的常规项'"
                  @click.stop="!batchDisabled && (batchPendingOpen = true)">
                  一键批量确认已核（全批次 {{ routineIds.length }} 项）
                </button>
              </summary>
              <ol v-if="!partition.routine || routinePendingOpen || searchTerms.length" class="review-conclusion-list">
                <li v-for="{ finding, domainLabel, citations, topology, summary } in partition.items" :key="finding.id" class="review-conclusion"
                  ref="conclusionCards" tabindex="-1"
                  :data-audit-conclusion="finding.id" :data-audit-rule="finding.ruleIds[0] ?? finding.domain">
                  <header class="review-conclusion-title">
                    <span class="review-status" :data-status="risk.risk">
                      {{ risk.risk === 'pending' && topology?.rows.some(row => row.status === 'matched')
                        ? '部分待核' : risk.risk === 'attention' ? auditConclusionLabels.attention : risk.risk === 'defect' ? auditConclusionLabels.defect : risk.label }}
                    </span>
                    <strong>{{ topology ? '拓扑资产图文核验' : finding.title }}</strong>
                  </header>
                  <p v-if="!isTopologyScope(finding) || summary !== finding.reason" class="review-finding-summary">
                    {{ summary }}
                  </p>
                  <FilingReviewTopologyInventory v-if="isTopologyScope(finding)" :group="topology"
                    :scope-reason="finding.reason"
                    :can-locate="canLocateConclusionEvidence" :paragraph="citationParagraph"
                    :selected="isSelectedTopologyEvidence" :unavailable="!target" @select="selectTopologyEvidence" />
                  <p v-if="finding.conflict" class="review-conclusion-conflict">结论冲突：{{ finding.conflict }}</p>
                  <details class="review-finding-detail">
                    <summary>核对详情</summary>
                    <p v-if="summary !== finding.reason && !isTopologyScope(finding)">{{ finding.reason }}</p>
                    <p class="review-conclusion-meta muted">
                      {{ [domainLabel, finding.change && conclusionChangeLabels[finding.change],
                        finding.conclusion === 'pending' && auditBlockerLabels[auditFindingBlocker(finding)],
                        attentionGradeLabels[auditAttentionGrade(finding) as AttentionGrade],
                        finding.carriedOver && '历史待复查', ...(finding.quality ? ['语义质量'] : []),
                        ...finding.sources.filter(source => source !== '语义质量')].filter(Boolean).join(' · ') }}
                    </p>
                  </details>
                  <ul v-if="citations.length" class="review-citations review-conclusion-evidence">
                    <li v-for="({ evidence, label, reviewRange, excerpts }, index) in citations" :key="index">
                      <FilingReviewCitation :evidence="evidence" :paragraph="citationParagraph(evidence)"
                        :label="label" :review-range="reviewRange" :excerpts="excerpts" compact
                        :active="selection?.issueId === finding.id && selection?.index === index"
                        :unavailable="!target"
                        @select="selectEvidence(finding.ruleIds[0] ?? '', index, $event, finding.id, reviewRange, true)" />
                    </li>
                  </ul>
                  <div v-if="conclusionReviewPage?.ids.has(finding.id) || conclusionReviews[finding.id]"
                    class="review-conclusion-review" aria-label="人工复核">
                    <span class="review-human-status" :data-decision="conclusionReviews[finding.id]?.decision"
                      :title="conclusionReviewSummary(finding.id)" role="status">
                      {{ conclusionDrafts[finding.id]?.saving ? '保存中…' :
                        conclusionReviewLabels[conclusionReviews[finding.id]?.decision ?? 'none'] }}
                    </span>
                    <template v-if="canReviewConclusion(finding.id)">
                      <button type="button" class="text-action review-confirm"
                        :disabled="decisionDisabled(finding, 'confirmed')"
                        @click="saveConclusionReview(finding, 'confirmed')">确认缺陷</button>
                      <button type="button" class="text-action"
                        :disabled="decisionDisabled(finding, finding.conclusion === 'pending' ? 'checked' : 'dismissed')"
                        @click="saveConclusionReview(finding, finding.conclusion === 'pending' ? 'checked' : 'dismissed')">
                        {{ finding.conclusion === 'pending' ? '标记已核对' : '不采纳' }}
                      </button>
                      <button v-if="conclusionReviews[finding.id]" type="button" class="text-action"
                        :disabled="conclusionReviewLocked || conclusionDrafts[finding.id]?.saving || conclusionDraftOutdated(finding.id)"
                        @click="undoConclusionReview(finding)">撤销复核</button>
                      <button type="button" class="text-action"
                        :aria-expanded="conclusionDrafts[finding.id]?.open ?? false"
                        :disabled="conclusionReviewLocked" @click="toggleConclusionRemark(finding)">备注</button>
                      <label v-if="finding.ruleIds.length || finding.quality" class="review-sample">
                        <input type="checkbox" :checked="Boolean(conclusionDrafts[finding.id]?.sample)"
                          :disabled="conclusionReviewLocked || conclusionDrafts[finding.id]?.saving"
                          @change="markConclusionSample(finding, ($event.target as HTMLInputElement).checked)" />
                        标记为评测样本
                        <small v-if="conclusionDrafts[finding.id]?.sample">
                          {{ finding.conclusion === 'attention' ? '不采纳为误报，确认缺陷为漏报' :
                            finding.conclusion === 'defect' ? '不采纳为误报' : '确认缺陷为漏报' }}
                        </small>
                      </label>
                      <div v-if="conclusionDrafts[finding.id]?.open" class="review-conclusion-remark">
                        <div v-if="conclusionDraftOutdated(finding.id)" class="review-conclusion-version" role="status">
                          <p>最新意见：{{ conclusionReviewSummary(finding.id) }}
                            <template v-if="conclusionReviews[finding.id]?.remark">
                              · {{ conclusionReviews[finding.id]?.remark }}
                            </template>
                          </p>
                          <button type="button" class="button neutral small" :disabled="conclusionReviewLocked"
                            @click="useCurrentConclusionVersion(finding)">使用新版本</button>
                        </div>
                        <textarea :value="conclusionDrafts[finding.id]?.remark ?? conclusionReviews[finding.id]?.remark ?? ''"
                          rows="2" maxlength="2000" aria-label="统一结论复核备注"
                          :disabled="conclusionReviewLocked || conclusionDrafts[finding.id]?.saving"
                          :placeholder="conclusionReviews[finding.id] || conclusionDrafts[finding.id]?.attempted ?
                            '复核说明' : '填写说明后选择复核结论保存'"
                          @input="updateConclusionRemark(finding, ($event.target as HTMLTextAreaElement).value)" />
                        <button v-if="conclusionReviews[finding.id] || conclusionDrafts[finding.id]?.attempted"
                          type="button" class="button neutral small"
                          :disabled="conclusionReviewLocked || conclusionDrafts[finding.id]?.saving ||
                            conclusionDrafts[finding.id]?.remark === undefined || conclusionDraftOutdated(finding.id)"
                          @click="saveConclusionReview(finding,
                            conclusionReviews[finding.id]?.decision ?? conclusionDrafts[finding.id]?.attempted)">保存备注</button>
                        <button type="button" class="text-action"
                          :disabled="decisionDisabled(finding, finding.conclusion === 'pending' ? 'dismissed' : 'checked')"
                          @click="saveConclusionReview(finding, finding.conclusion === 'pending' ? 'dismissed' : 'checked')">
                          {{ finding.conclusion === 'pending' ? '不采纳' : '标记已核对' }}
                        </button>
                      </div>
                    </template>
                    <p v-if="conclusionReviews[finding.id]?.remark && !conclusionDrafts[finding.id]?.open"
                      class="review-saved-remark" :title="conclusionReviews[finding.id]?.remark">{{ conclusionReviews[finding.id]?.remark }}</p>
                    <p v-if="conclusionDrafts[finding.id]?.failure" class="form-message error-message" role="alert">
                      {{ conclusionDrafts[finding.id]?.failure }}
                    </p>
                  </div>
                </li>
              </ol>
            </component>
          </section>
          <details v-if="conclusions.passedCount" class="review-passed-summary">
            <summary>已通过汇总 · {{ conclusions.passedCount }} 项（默认收起，点击展开）</summary>
            <p v-if="!passedGroups.length" class="muted">已通过项已纳入汇总，无单独逐项明细。</p>
            <section v-for="group in passedGroups" :key="group.ruleId" class="review-passed-group">
              <h6>{{ group.title }}</h6>
              <ul>
                <li v-for="entry in group.entries" :key="entry.label">
                  <span>{{ entry.label }}</span>
                  <small v-if="passedDetails(entry).length">{{ passedDetails(entry).join('；') }}</small>
                </li>
              </ul>
            </section>
          </details>
          <details v-if="conclusions.diff?.previousTotal" class="review-diff">
            <summary class="review-diff-heading">
              <strong v-if="mixedComparison">原始批次对比（含技术项）</strong>
              <strong v-else>批次对比（按核对事实计，合并卡片分项统计）</strong>
              <span>上次 {{ conclusions.diff.previousTotal }} 项 → 本次 {{ conclusions.diff.currentTotal }} 项</span>
              <span>保留 {{ conclusions.diff.matched }} 项（{{ conclusionRate(conclusions.diff.consistencyRate) }}%）</span>
            </summary>
            <ul class="review-diff-list">
              <li v-for="kind in conclusionKinds" :key="kind">
                <span>{{ auditConclusionLabels[kind] }}</span>
                <span>{{ conclusions.diff.previousCounts?.[kind] ?? 0 }} → {{ conclusions.diff.currentCounts?.[kind] ?? 0 }}</span>
                <span v-if="conclusions.diff.recalls?.[kind]">召回 {{ conclusionRate(conclusions.diff.recalls[kind].rate) }}%（{{ conclusions.diff.recalls[kind].matched }}/{{ conclusions.diff.recalls[kind].expected }}）</span>
                <span v-else class="muted">无基准</span>
              </li>
            </ul>
          </details>
        </section>
      </section>
    </div>
  </div>
</template>

<style scoped>
.material-review { margin-block-start: 1rem; --review-toolbar-height: 4rem;
  --review-pane-height: clamp(27rem, 68dvh, 56rem); --review-accent: #285bb5;
  --review-border: #cfdeec; --review-panel: #f8fbff; }
.review-heading, .review-save { display: flex; flex-wrap: wrap; align-items: center; gap: .65rem; }
.review-heading { min-height: 2.5rem; margin-block-end: .65rem; }
.review-heading h3, .review-rule h4, .review-item p { margin: 0; }
.review-heading button { margin-inline-start: auto; }
.review-progress { display: flex; gap: 3px; }
.review-progress span { width: .65rem; height: .35rem; border-radius: 2px; background: #b6c3d2; }
.review-progress [data-status="pass"] { background: #22853d; }
.review-progress [data-status="fail"] { background: #b52239; }
.review-progress .progress-current { outline: 1px solid var(--review-accent); outline-offset: 1px; }
.review-unsaved { color: #795014; background: #fff3d9; padding: .1rem .45rem; border-radius: 4px;
  font-size: .82rem; font-weight: 600; }
.review-material-update { display: flex; align-items: center; flex-wrap: wrap; gap: .6rem; }
.review-material-update p { margin: 0; }
.legacy-identity-review { margin-block-end: .65rem; overflow-wrap: anywhere; }
.legacy-identity-review summary { cursor: pointer; }
.material-review-update { margin-block: .35rem; font-size: .85rem; }
.material-review-update summary { cursor: pointer; }
.material-review-update ul { max-height: 20dvh; overflow: auto; margin-block: .35rem; }
.review-correction-tools { display: grid; gap: .55rem; margin-block-end: .85rem; }
.review-workspace { position: relative; display: grid; align-items: start; gap: 1.35rem; }
.review-comments { min-width: 0; align-self: start; border: 1px solid var(--review-border); border-radius: 14px;
  background: #eef4fb; overflow: clip; box-shadow: 0 6px 18px #1734590d; }
.review-toolbar, .review-toolbar-title { display: flex; align-items: center; gap: .65rem; }
.review-toolbar { justify-content: space-between; flex-wrap: wrap; min-height: var(--review-toolbar-height);
  padding: .6rem .9rem; background: var(--review-panel); border-bottom: 1px solid var(--review-border); }
.review-toolbar-title > svg { color: var(--review-accent); flex: none; }
.review-toolbar h3, .review-toolbar p { margin: 0; }
.review-toolbar h3 { font-size: 1rem; }
.review-toolbar p { margin-block-start: .1rem; font-size: .8rem; }
.review-toolbar-actions { display: flex; flex-wrap: wrap; align-items: center; gap: .4rem .65rem; }
.review-scope { display: inline-flex; padding: 2px; background: #ecf2fa;
  border: 1px solid var(--review-border); border-radius: 8px; }
.review-scope button { padding: .32rem .55rem; color: #314a69; border: 0; border-radius: 5px;
  background: transparent; white-space: nowrap; font-size: .84rem; cursor: pointer; }
.review-scope button:is([aria-pressed="true"], [aria-selected="true"]) { color: #214f9f; background: #fff; font-weight: 600;
  box-shadow: 0 1px 3px #17345926; }
.review-scope-tabs { position: sticky; inset-block-start: 0; z-index: 1;
  display: flex; align-items: center; gap: .2rem; padding: .2rem; margin: .5rem .9rem;
  overflow-x: auto; background: #eaf2fb; border-color: #d6e2ef; border-radius: 9px; }
.review-scope-tabs button { display: inline-flex; align-items: center; flex: none; max-width: 15rem;
  padding: .32rem .6rem; border-radius: 6px; font-size: .82rem; }
.review-scope-tabs button > span { overflow: hidden; text-overflow: ellipsis; }
.review-scope-tabs button::after { content: attr(data-count); margin-inline-start: .35rem;
  flex: none; min-width: 1.25rem; padding: .02rem .32rem; border-radius: 5px; background: #dae7f5;
  color: #4b6682; font-size: .72rem; font-weight: 600; text-align: center; font-variant-numeric: tabular-nums; }
.review-scope-tabs button[aria-selected="true"]::after { background: #d3e4fa; color: #27598f; }
.review-conclusion-search { margin-top: .4rem; }
.review-conclusion-search input { min-height: 1.9rem; }
.review-identity-warning { display: flex; flex-wrap: wrap; align-items: center; gap: .25rem .4rem;
  margin: .55rem 0 0; padding: .55rem .7rem; border: 1px solid #f0d9a9; border-radius: 8px;
  background: #fff8e9; color: #71521d; font-size: .82rem; line-height: 1.55; }
.review-identity-warning :deep(.evidence-button) { margin-block: .1rem; }
.review-risk-filters { display: flex; flex-wrap: wrap; gap: .2rem; margin: .5rem .9rem; }
.review-risk-filters span { margin-inline-start: .2rem; font-variant-numeric: tabular-nums; font-weight: 700; }
.review-risk-filters [data-review-risk="defect"] span { color: #9b2437; }
.review-risk-filters [data-review-risk="pending"] span { color: #7f5319; }
.review-risk-filters [data-review-risk="passed"] span { color: #176346; }
.review-search { margin: .5rem .9rem; }
.review-search input { box-sizing: border-box; width: 100%; min-height: 2rem; }
.review-scroll { max-height: var(--review-pane-height); min-height: 12rem; overflow: auto; scrollbar-gutter: stable; }
.review-empty { margin: .85rem; padding: 1rem; border: 1px dashed var(--review-border); border-radius: 9px; }
.review-risk-title { margin: .65rem .8rem 0; font-size: .95rem; }
.review-items { display: grid; gap: .7rem; list-style: none; margin: 0; padding: .8rem; }
.review-item { min-width: 0; padding: .9rem 1rem; background: var(--surface, #fff);
  border: 1px solid var(--review-border); border-radius: 11px; box-shadow: 0 2px 7px #1734590b; }
.review-passed > summary, .review-not-applicable > summary { padding: .65rem .8rem; font-weight: 600; cursor: pointer; }
.review-passed > details, .review-passed-action { margin: .45rem .8rem; }
.review-passed-body { display: grid; gap: .5rem; margin: .45rem .8rem .8rem; }
.review-passed-body .review-rule-details { margin: 0; }
.review-passed-list { display: grid; gap: .5rem; margin: .45rem 0 0; padding: 0; list-style: none; }
.review-passed-entry { padding: .65rem .75rem; border: 1px solid #d7eadf; border-radius: 8px; background: #f7fcf9; }
.review-passed-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .5rem; }
.review-passed-reason { margin: .4rem 0 0; font-size: .87rem; line-height: 1.55; }
.review-passed-reason-label { margin-inline-end: .4rem; color: #176346; font-weight: 600; }
.review-passed-evidence { margin-block-start: .5rem; }
.review-conclusions { max-height: calc(var(--review-pane-height) - 8rem); overflow: auto; padding: .9rem .95rem 1.1rem; border-bottom: 1px solid var(--review-border); background: #f8fbff; scrollbar-gutter: stable; }
.review-conclusions-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .45rem .9rem; }
.review-conclusions-heading h4 { margin: 0; color: #233b54; font-size: .95rem; letter-spacing: .01em; }
.review-conclusion-metrics { display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-end; gap: .3rem; }
.review-metric { display: inline-flex; align-items: center; padding: .14rem .42rem; border-radius: 5px; background: #eef3f9; color: #526b82; font-size: .75rem; line-height: 1.4; white-space: nowrap; }
.review-metric.is-pass { color: #1f6a4d; background: #e8f5ee; font-weight: 600; }
.review-metric.is-recall { color: #2c5a8d; background: #eaf3fc; }
.review-conclusion-filters { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem .75rem; margin-block: .65rem; padding: .6rem .68rem; border: 1px solid #dfe9f3; border-radius: 10px; background: #fff; box-shadow: 0 1px 2px #17345908; }
.review-conclusion-counts { display: flex; flex-wrap: wrap; gap: .3rem; margin: 0; }
.review-conclusion-counts button { padding: .3rem .58rem; border: 1px solid #dce7f1; border-radius: 6px; background: #f6f9fc; color: #3f5a75; font-size: .79rem; line-height: 1.35; cursor: pointer; transition: background .15s ease, border-color .15s ease, color .15s ease; }
.review-conclusion-counts button:hover { border-color: #adc6e0; background: #f0f6fd; }
.review-conclusion-counts button[aria-pressed="true"] { border-color: currentColor; background: #fff; font-weight: 700; box-shadow: 0 1px 4px #1734591c; }
.review-conclusion-counts [data-conclusion="defect"] { color: #9b2437; background: #fff3f4; border-color: #f0d5d9; }
.review-conclusion-counts [data-conclusion="pending"] { color: #7f5319; background: #fdf5e3; border-color: #eedfc0; }
.review-conclusion-counts [data-conclusion="attention"] { color: #9a4516; background: #fff3ea; border-color: #f0dccb; }
.review-conclusion-counts [data-conclusion="conflict"] { color: #8a3d1e; background: #fff4ed; border-color: #edd6c5; }
.review-conclusion-counts [data-conclusion="defect"][aria-pressed="true"] { background: #fffafa; border-color: #c65b69; }
.review-conclusion-counts [data-conclusion="pending"][aria-pressed="true"] { background: #fffdf7; border-color: #b88a35; }
.review-conclusion-counts [data-conclusion="attention"][aria-pressed="true"] { background: #fffdf9; border-color: #b97442; }
.review-diff { margin-block: .55rem 0; padding: .5rem .65rem; border: 1px solid #dce7f2; border-radius: 8px; background: #ffffffd9; }
.review-diff-heading { display: flex; flex-wrap: wrap; gap: .2rem .7rem; color: #5e748a; font-size: .79rem; }
.review-diff-heading strong { color: #35526d; font-weight: 600; }
.review-diff-list { display: grid; gap: .25rem; margin: .4rem 0 0; padding: 0; list-style: none; font-size: .78rem; }
.review-diff-list li { display: grid; grid-template-columns: 5rem 4rem 1fr; gap: .5rem; align-items: baseline; }
.review-conclusion-group { margin-block-start: .85rem; }
.review-conclusion-group h5 { display: flex; align-items: center; gap: .45rem; margin: .05rem 0 .45rem; font-size: .84rem; color: #315b86; letter-spacing: .01em; }
.review-conclusion-group h5 .muted { color: #74899e; font-size: .76rem; font-weight: 400; }
.review-conclusion-list { display: grid; gap: .55rem; margin: 0; padding: 0; list-style: none; }
.review-conclusion { min-width: 0; padding: .8rem .9rem; border: 1px solid #dbe6f1; border-radius: 10px; background: #fff; box-shadow: 0 2px 7px #1734590a; }
.review-conclusion-title { display: flex; flex-wrap: wrap; align-items: center; gap: .4rem .5rem; }
.review-conclusion-title strong { color: #1f344b; font-size: .95rem; font-weight: 650; line-height: 1.45; }
.review-conclusion-title .review-status { flex: none; padding: .14rem .45rem; font-size: .76rem; font-weight: 600; }
.review-conclusion > p { margin: .42rem 0 0; color: #324a62; font-size: .88rem; line-height: 1.6; overflow-wrap: anywhere; }
.review-finding-detail { margin-block-start: .42rem; font-size: .78rem; overflow-wrap: anywhere; }
.review-finding-detail > summary { display: inline-block; cursor: pointer; color: #315b86; font-weight: 500; }
.review-finding-detail p { margin: .35rem 0 0; padding: .4rem .55rem; border-radius: 6px; background: #f6f9fc; line-height: 1.55; white-space: pre-line; }
.review-conclusion-conflict { margin-block-start: .42rem; padding: .4rem .55rem; border-inline-start: 3px solid #b42318; border-radius: 4px; color: #7a1d16; background: #fff1ef; }
.review-conclusion-review {
  display: flex; flex-wrap: wrap; align-items: center; gap: .15rem .6rem;
  margin-block-start: .5rem; padding-block-start: .45rem; border-top: 1px dashed #dde8f3; font-size: .78rem;
}
.review-conclusion-review > button { min-height: 26px; }
.review-conclusion-review .review-confirm { color: #9b2437; }
.review-human-status { color: #526273; font-weight: 600; }
.review-human-status[data-decision='confirmed'] { color: #9b2437; }
.review-human-status[data-decision='checked'] { color: #176346; }
.review-conclusion-remark { display: flex; flex-wrap: wrap; align-items: center; gap: .4rem; flex: 1 1 100%; }
.review-conclusion-version {
  flex-basis: 100%;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: .35rem;
}
.review-conclusion-version > p { flex: 1 1 12rem; overflow-wrap: anywhere; }
.review-conclusion-remark textarea { min-width: 0; flex: 1 1 12rem; min-height: 2rem; }
.review-conclusion-review p { flex-basis: 100%; margin: 0; }
.review-saved-remark { color: #526273; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.review-conclusion-evidence { display: flex; flex-wrap: wrap; gap: .3rem; margin: .55rem 0 0; padding: .5rem 0 0; border-top: 1px dashed #e3ebf4; list-style: none; }
.review-routine-pending { margin-block-start: .4rem; padding: .35rem .55rem; border: 1px solid #eadbbd; border-radius: 6px; }
.review-routine-pending > summary { cursor: pointer; color: #7b5118; font-size: .83rem; font-weight: 600; }
.review-routine-pending > ol { margin-block-start: .35rem; }
.review-filter-subrow { display: flex; flex: 1 1 100%; align-items: flex-start; gap: .6rem; padding-top: .55rem; border-top: 1px dashed #dce7f2; }
.review-filter-label { flex: none; padding-top: .2rem; color: #6c8299; font-size: .75rem; font-weight: 600; white-space: nowrap; }
.review-blocker-filters, .review-grade-filters { display: flex; flex-wrap: wrap; gap: .3rem; margin: 0; min-width: 0; }
.review-grade-filters button { padding: .2rem .5rem; border: 1px solid #dce7f3; border-radius: 5px; background: #fff; color: #45617d; font-size: .77rem; cursor: pointer; }
.review-grade-filters button[aria-pressed="true"] { background: #eaf2fb; border-color: #90afd0; color: #214f83; font-weight: 600; }
.review-routine-pending summary button { margin-inline-start: .4rem; }
.review-brief { padding: .75rem .9rem; background: #fff; border-block-end: 1px solid var(--review-border); }
.review-brief header, .review-focus, .review-sample {
  display: flex; flex-wrap: wrap; align-items: center; gap: .35rem .55rem;
}
.review-brief h4 { margin: 0; font-size: .93rem; color: #1f344b; }
.review-brief header { font-size: .8rem; }
.review-brief [data-risk-level="high_risk"] { color: #8d1f32; background: #fdecef; }
.review-brief [data-risk-level="medium_risk"] { color: #7b5118; background: #fff4dc; }
.review-brief [data-risk-level="low_risk"] { color: #176346; background: #eaf7f1; }
.review-brief p { color: #324a62; margin: .38rem 0 0; line-height: 1.55; font-size: .88rem; overflow-wrap: anywhere; }
.review-focus { margin-top: .5rem; }
.review-focus button {
  padding: .25rem .6rem; font-size: .8rem; max-width: 100%; overflow-wrap: anywhere;
  color: #205397; background: #f0f6fd; border-radius: 999px; border: 1px solid #bed5ed;
}
.review-focus button:enabled:is(:hover, :focus-visible) { border-color: currentColor; cursor: pointer; }
.review-conclusion:focus { outline: 2px solid var(--review-accent); outline-offset: 1px; }
.review-sample { font-size: .78rem; gap: .25rem; color: #385675; }
.review-sample input { margin: 0; }
.review-blocker-filters button { padding: .2rem .5rem; border: 1px solid #dce7f3; border-radius: 5px; background: #fff; color: #45617d; font-size: .77rem; cursor: pointer; }
.review-blocker-filters button[aria-pressed="true"] { background: #eaf2fb; border-color: #90afd0; color: #214f83; font-weight: 600; }
.review-blocker-filters button span, .review-grade-filters button span { margin-inline-start: .1rem; color: #6e8499; font-variant-numeric: tabular-nums; }
.review-object-parent { margin-block: .55rem; padding: .55rem .65rem; border: 1px solid #d8c9a8; border-radius: 8px; background: #fffbf1; }
.review-object-parent > summary { cursor: pointer; color: #6b4f1b; font-weight: 600; }
.review-object-parent > p { margin: .35rem 0; font-size: .82rem; }
.review-object-parent .text-action { font-size: .8rem; }
.review-source-details { margin: .65rem .8rem; }
.review-source-details > summary { cursor: pointer; color: #315b86; font-weight: 600; }
.review-quality-list { display: grid; gap: .55rem; margin: .65rem .8rem .8rem; padding: 0; list-style: none; }
.review-quality-entry { padding: .7rem .8rem; border: 1px solid #e4d9c5; border-radius: 8px; background: #fffbf3; }
.review-quality-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .5rem; }
.review-quality-entry > p { margin: .4rem 0 0; font-size: .88rem; line-height: 1.55; }
.review-item:has([data-current-citation]) { border-color: #80a7e4; box-shadow: inset 3px 0 #3771cd, 0 3px 12px #254b8720; }
.review-row { display: grid; gap: .8rem; }
.review-rule, .review-rule-result { min-width: 0; overflow-wrap: anywhere; }
.review-rule h4 { font-size: 1rem; }
.review-card-heading, .review-record { display: flex; flex-wrap: wrap; align-items: baseline; gap: .45rem; }
.review-record { margin-block-start: .35rem; color: #344d6b; font-size: .87rem; line-height: 1.45; }
.review-rule p { margin-block-start: .25rem; font-size: .88rem; line-height: 1.55; }
.review-rule-result { margin-block-start: .65rem; }
.review-status { display: inline-block; padding: .16rem .45rem; border-radius: 5px;
  font-size: .8rem; background: #edf2f8; }
.review-status[data-status="fail"], .review-status[data-status="pass"] { color: #176346; background: #eaf7f1; }
.review-status[data-status="manual"], .review-status[data-status="pending"] { color: #7f5319; background: #fdf3da; }
.review-status[data-status="attention"] { color: #9a4516; background: #fff0e5; }
.review-input { display: grid; gap: .45rem; padding-block-start: .65rem; border-top: 1px solid #e2eaf3; }
.review-input label { display: grid; gap: .24rem; min-width: 0; }
.review-input label span { font-size: .86rem; font-weight: 600; }
.review-input select { max-width: 14rem; }
.review-input textarea { width: 100%; }
.review-conflict { display: grid; gap: .55rem; padding: .65rem; border: 1px solid #e9cb8e;
  border-radius: 7px; background: #fff9eb; overflow-wrap: anywhere; }
.review-conflict-comparison { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 12rem), 1fr));
  gap: .5rem; }
.review-conflict-comparison > div { padding: .5rem; background: #fff; border-radius: 5px; }
.review-conflict-comparison p { white-space: pre-wrap; }
.review-evidence, .review-issue-cards {
  display: grid; list-style: none; gap: .45rem; margin: .55rem 0 0; padding: 0;
}
.review-citations { display: flex; flex-wrap: wrap; }
.review-citations li { min-width: 0; max-width: 100%; }
.review-rule-details { margin-block-start: .55rem; font-size: .875rem; }
.review-rule-details summary { cursor: pointer; color: #274b79; }
.review-rule-details p { margin-block: .35rem; }
.review-original-message { white-space: pre-wrap; overflow-wrap: anywhere; }
.review-no-anchor { font-size: .8rem; margin-block-start: .4rem; }
@media (min-width: 861px) {
  .review-workspace { grid-template-columns: minmax(0, 1.45fr) minmax(0, 1fr); }
}
@media (max-width: 860px) {
  .material-review { --review-pane-height: 55dvh; }
}
.review-risk-mark { display: inline-block; padding: .05rem .4rem; border-radius: 999px; font-size: .8rem; }
.review-risk-mark.is-defect { color: #8d1f32; background: #fdecef; }
.review-risk-mark.is-pending { color: #7b5118; background: #fff4dc; }
.review-risk-mark.is-attention { color: #9a4516; background: #fff0e5; }
.review-risk-mark.is-not_applicable { color: #526273; background: #eef1f5; }
.review-risk-mark.is-checked { color: #176346; background: #eaf7f1; }
.review-risk-mark.is-dismissed { color: #526273; background: #eef1f5; }
.review-passed-summary { margin-block-start: .8rem; border: 1px solid #cfe6d9; border-radius: 10px; background: #f7fcf9; }
.review-passed-summary > summary { padding: .55rem .75rem; cursor: pointer; color: #176346; font-weight: 600; }
.review-passed-group { padding: .2rem .75rem .55rem; }
.review-passed-group h6 { margin: .25rem 0; font-size: .84rem; }
.review-passed-group ul { margin: .2rem 0; padding-inline-start: 1.2rem; }
.review-passed-group li { font-size: .82rem; line-height: 1.5; }
.review-passed-group small { display: block; color: #526273; }
</style>
