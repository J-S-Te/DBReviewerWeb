import { auditCheckpointLabel } from './filingAuditCheckpointLabels.ts'
import type { FilingAuditConclusion, FilingAuditCoverage, FilingAuditSubcheck, FilingWindowObligation, Precheck } from './domain'

export type PrecheckCoverageGap = NonNullable<NonNullable<Precheck['coverage']>['gaps']>[number]

type PDFReceipt = NonNullable<FilingAuditCoverage['pdfParses']>[number]

/**
 * 用途 区分有可用证据的局部解析与已完整解析的回执。
 * 参数 receipt 为本批单份材料或包内成员的解析状态。
 * 返回值 有结构化回包但不能确认整件完整时为真，兼容旧版 OPEN。
 */
export function partialPDF(receipt: PDFReceipt) {
  return receipt.status === 'parsed' && (receipt.incomplete || receipt.coverage === 'OPEN')
}

/**
 * 用途 用原始终审分类阻止技术故障被人工旧意见重新计入业务问题。
 * 参数 card 为审核器发布的原始结论及去向。
 * 返回值 仅技术未完成待核为真，缺陷和关注项保留。
 */
export function technicalConclusion(card: FilingAuditConclusion) {
  return card.conclusion === 'pending' && card.reviewKind === 'technical'
}

const approvedTopologyLocation = / · assets 图像区域 \(\d+,\d+ [1-9]\d*×[1-9]\d*\)$/
const approvedTopologyGapReason = '该处批准的图像区域缺少可复核的结论'

const checkingMessages = {
  materials: '正在读取材料',
  deepseek: 'AI 正在独立审核材料',
  deepseek_compare: 'AI 正在续审和核对主材料',
  deepseek_vision: 'AI 正在核验已批准的图像区域',
  deepseek_summary: 'AI 正在汇总审核结论',
  local_rules: '正在执行本地规则检查',
  fallback: '正在执行本地规则检查',
}

const checkingDetails = {
  materials: '正在读取附件和提取可核对的原文，识别备案表、定级报告和可用证据。',
  deepseek: '独立核对备案表填报要求和定级报告正文，保留各自的原文依据。',
  deepseek_compare: '用双方原文对照同一定级对象的字段、业务和服务含义。',
  deepseek_vision: '正在读取已批准的局部图像或将观察结果补入材料审核。',
  deepseek_summary: '汇集单件审核和跨材料证据，生成并核验全部适用规则的结论。',
  local_rules: '使用本地规则核对必传材料、可读字段及对应原文。',
  fallback: '模型阶段未完整完成，正在使用可读原文执行本地规则。',
}

const flowStages = [
  ['queued', '首次排队'],
  ['materials', '读取材料'],
  ['deepseek', '独立审核'],
  ['deepseek_vision', '图像核验'],
  ['deepseek_compare', '跨材料核对'],
  ['deepseek_summary', '汇总终审'],
  ['local_rules', '本地规则'],
  ['fallback', '本地兜底'],
] as const satisfies ReadonlyArray<readonly [keyof NonNullable<Precheck['stageDurationsMs']>, string]>

const defaultFlow = new Set(['queued', 'materials', 'deepseek', 'deepseek_compare', 'deepseek_summary'])
const visualFlow = new Set(['queued', 'materials', 'deepseek_vision'])

type FlowStage = typeof flowStages[number][0] | 'resume_wait'
type FlowNode = {
  stage: FlowStage
  label: string
  status: 'complete' | 'current' | 'pending' | 'skipped' | 'partial'
  duration?: number
  reason?: string
  imageCount?: number
}

const secondsFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 })

/**
 * 用途 识别当前已完成的 AI 预审中可以单独复核的定级报告拓扑缺口。
 * 参数 job 为当前批次状态，gap 为该批次已发布的待核验记录。
 * 返回值 请求所需的原件身份和原始裁切位置，无合格缺口时为空。
 */
export function visualRecheckTarget(
  job: Pick<Precheck, 'status' | 'stale' | 'checkSource'> | undefined, gap: PrecheckCoverageGap,
) {
  if (!job || job.stale || job.status !== 'succeeded' || job.checkSource !== 'deepseek') return

  const { attachmentId, fileName, scopeId, location, reason, visualRecheck } = gap
  if (!attachmentId?.trim() || !location || scopeId === 'filing_form' || visualRecheck === 'unsupported' ||
      reason !== approvedTopologyGapReason || !approvedTopologyLocation.test(location)) return

  return { attachmentId, location, ...(fileName && { fileName }), ...(scopeId && { scopeId }) }
}

/**
 * 用途 按规则、字段和材料范围统计可独立核验的字段进度。
 * 参数 subchecks 为已发布的子项，无范围标识的明细作为独立项统计。
 * 返回值 计划字段数、已核对数和待核对数，无计划字段时为空。
 */
export function precheckFieldProgress(subchecks?: readonly FilingAuditSubcheck[]) {
  const fields = new Map<string, 'done' | 'evidence' | 'execution'>()
  for (const [index, { ruleId, key, scopeKey, status }] of (subchecks ?? []).entries()) {
    const identity = JSON.stringify([ruleId, key, scopeKey || index])
    const previous = fields.get(identity)
    if (status === 'execution_failed' || previous === 'execution') fields.set(identity, 'execution')
    else if (status === 'insufficient_evidence' || previous === 'evidence') fields.set(identity, 'evidence')
    else fields.set(identity, 'done')
  }
  if (!fields.size) return
  const statuses = Array.from(fields.values())
  const checked = statuses.filter(status => status === 'done').length
  const evidencePending = statuses.filter(status => status === 'evidence').length
  const executionPending = statuses.filter(status => status === 'execution').length
  return { total: fields.size, checked, remaining: fields.size - checked, evidencePending, executionPending }
}

/**
 * 用途 汇总长文窗口中可观测的执行步骤和业务待核状态。
 * 参数 obligations 为当前窗口或批次的实际义务回执。
 * 返回值 计划和各阶段累计数量，以及执行缺项和已验证的证据待核数。
 */
export function precheckWindowProgress(obligations: readonly FilingWindowObligation[]) {
  const result = { planned: 0, sent: 0, parsed: 0, verified: 0, evidencePending: 0, executionPending: 0, restored: 0 }
  for (const item of obligations) {
    if (!item.planned) continue
    result.planned++
    if (item.legacyCheckpoint && item.verified) {
      result.restored++
      continue
    }
    if (item.contextSent) result.sent++
    if (item.contextSent && item.parsed) result.parsed++
    if (!item.contextSent || !item.parsed || !item.verified) {
      result.executionPending++
      continue
    }
    result.verified++
    if (item.outcome === 'business_pending') result.evidencePending++
  }
  return result
}

/**
 * 用途 把窗口回执的最远可证明执行步骤显示在对应义务上。
 * 参数 obligation 为该窗口已经登记的一项审核回执。
 * 返回值 区分历史恢复、模型执行缺项、证据不足和确定结论的标签。
 */
export function precheckWindowObligationLabel(obligation: FilingWindowObligation) {
  if (obligation.legacyCheckpoint && obligation.verified) return '历史检查点已核'
  if (!obligation.contextSent) return '未完整送审'
  if (!obligation.parsed) return '未取得完整回执'
  if (!obligation.verified) return '回执未通过证据校验'
  if (obligation.outcome === 'business_pending') return '证据不足'
  if (obligation.outcome === 'issue_found') return '发现问题'
  if (obligation.outcome === 'not_applicable') return '不适用'
  return '已验证'
}

/**
 * 用途 将阶段和预审总耗时显示为秒或分钟加秒。
 * 参数 ms 为任务已经计量的时长，单位毫秒。
 * 返回值 秒数或整分钟加剩余秒数的文字。
 */
export function formatPrecheckDuration(ms: number) {
  if (ms < 60_000) return `${secondsFormat.format(Math.min(ms / 1000, 59.9))}秒`
  const seconds = Math.floor(ms / 1000)
  return `${Math.floor(seconds / 60)}分钟${seconds % 60}秒`
}

/**
 * 用途 以已显示的服务端时点衔接同一在途批次的下一次观测。
 * 参数 previous、next、elapsed 为前后批次观测和浏览器的单调经过时间。
 * 返回值 新观测需要沿用的非负经过时间，终态或新批次从零开始。
 */
export function precheckObservationOffset(previous: Precheck | undefined, next: Precheck, elapsed: number) {
  if (!previous || previous.id !== next.id || previous.stale || next.stale ||
      (previous.status !== 'queued' && previous.status !== 'running') ||
      (next.status !== 'queued' && next.status !== 'running')) return 0
  return precheckTimeBetween(next.observedAt, previous.observedAt, elapsed) ?? 0
}

/**
 * 用途 计算批次从提交到当前观测或终止的实际经过时间。
 * 参数 job 为当前批次，elapsedSinceObservation 为浏览器收到观测后经过的毫秒数。
 * 返回值 总用时毫秒数，过期或旧终态缺失结束时间时为空。
 */
export function precheckTotalDuration(job?: Precheck, elapsedSinceObservation = 0) {
  if (!job || job.stale) return
  if (job.status === 'queued' || job.status === 'running') {
    return precheckTimeBetween(job.createdAt, job.observedAt, elapsedSinceObservation)
  }
  return precheckTimeBetween(job.createdAt, job.finishedAt)
}

/**
 * 用途 单独统计已经结算和当前正在经历的自动续审等待。
 * 参数 job 为当前批次，elapsedSinceObservation 为浏览器收到观测后经过的毫秒数。
 * 返回值 续审等待毫秒数，未观测到等待时为空。
 */
export function precheckResumeWaitDuration(job?: Precheck, elapsedSinceObservation = 0) {
  if (!job || job.stale) return
  const current = job.status === 'running'
    ? precheckTimeBetween(job.resumeWaitStartedAt, job.observedAt, elapsedSinceObservation)
    : undefined
  if (job.resumeWaitDurationMs != null || current !== undefined) {
    return (job.resumeWaitDurationMs ?? 0) + (current ?? 0)
  }
}

/**
 * 用途 使用服务端时刻计算耗时，并补上浏览器收到观测后经过的时间。
 * 参数 start、end 为服务器给出的起止时刻，elapsed 为本地单调计时的毫秒数。
 * 返回值 已知的非负毫秒数，缺少起止点时为空。
 */
function precheckTimeBetween(start?: string, end?: string, elapsed = 0) {
  const startTime = Date.parse(start ?? '')
  const endTime = Date.parse(end ?? '')
  if (Number.isFinite(startTime) && Number.isFinite(endTime)) {
    return Math.max(0, endTime - startTime + elapsed)
  }
}

/**
 * 用途 判断在途批次是否在等待后台续审。
 * 参数 job 为当前预审批次。
 * 返回值 仍在等待可用执行时为真，已结束的批次为假。
 */
function waitingForPrecheckResume(job: Precheck) {
  return job.status === 'running' && Boolean(job.resumeWaitStartedAt || !job.stageStartedAt && job.fallbackReason)
}

/**
 * 用途 为首次排队节点生成当前等待原因，兼容旧批次的材料准备状态。
 * 参数 job 为当前预审批次，排队数量来自服务端观测。
 * 返回值 等待提示，非排队状态或未取得原因时为空。
 */
function precheckQueueHint(job: Precheck) {
  if (job.status !== 'queued') return
  if (job.queueReason === 'preprocessing' || (!job.queueReason && job.preparingMaterials)) {
    return '正在等待同版特征预处理就绪'
  }
  if (job.queueReason === 'capacity') {
    return job.queueAhead === undefined ? '等待并发槽位' : `等待并发槽位，前方还有 ${job.queueAhead} 个任务`
  }
}

/**
 * 用途 按已结算的阶段、当前阶段和在途可执行阶段展示流转节点。
 * 参数 job 为当前批次，elapsedSinceObservation 为浏览器收到观测后经过的毫秒数。
 * 返回值 按业务流程排列的节点及各自的已知毫秒数，过期无节点。
 */
export function precheckFlowNodes(job?: Precheck, elapsedSinceObservation = 0): FlowNode[] {
  if (!job || job.stale) return []
  const queueHint = precheckQueueHint(job)
  if (job.reviewStages) return job.reviewStages.map(node => {
    const { stage, label, status, durationMs, reason, imageCount, failedImageCount = 0 } = node
    if (stage === 'deepseek_vision' && status === 'completed' && failedImageCount > 0) {
      const success = imageCount ?? 0
      return { stage, label, status: 'partial', duration: durationMs, imageCount,
        reason: `共 ${success + failedImageCount} 张，成功 ${success} 张，失败 ${failedImageCount} 张` }
    }
    return {
      stage, label, status: status === 'completed' ? 'complete' : status, imageCount,
      reason: stage === 'queued' && status === 'current' ? queueHint ?? reason : reason,
      duration: status === 'skipped' ? 0 : status === 'current' && durationMs !== undefined
        ? durationMs + Math.max(0, elapsedSinceObservation) : durationMs,
    }
  })
  const queued = job.status === 'queued'
  const running = job.status === 'running'
  const waiting = waitingForPrecheckResume(job)
  const active = queued ? 'queued' : running && !waiting ? job.progressStage : undefined
  const elapsed = active && precheckTimeBetween(queued ? job.createdAt : job.stageStartedAt,
    job.observedAt, elapsedSinceObservation)
  const local = active === 'local_rules' || active === 'fallback'
  // 在途已有审核来源的是单处图像复核，普通批次在发布结论时才记录来源。
  const anticipated = job.checkSource === 'deepseek' ? visualFlow : defaultFlow
  const durations = job.stageDurationsMs ?? {}
  const reached = flowStages.reduce((last, [stage], index) =>
    stage === active || durations[stage] !== undefined ? index : last, -1)
  const nodes = flowStages.flatMap(([stage, label], index): FlowNode[] => {
    const settled = durations[stage]
    if (stage === active) return [{ stage, label, status: 'current',
      ...(stage === 'queued' && queueHint ? { reason: queueHint } : {}),
      duration: elapsed === undefined ? settled : (settled ?? 0) + elapsed }]
    if (settled !== undefined) return [{ stage, label, status: 'complete', duration: settled }]
    if ((queued || running) && !local && index > reached && anticipated.has(stage)) {
      return [{ stage, label, status: 'pending' }]
    }
    return []
  })
  const wait = precheckResumeWaitDuration(job, elapsedSinceObservation)
  if (waiting || wait) {
    nodes.push({ stage: 'resume_wait', label: '累计续审等待', status: waiting ? 'current' : 'complete', duration: wait })
  }
  return nodes
}

/**
 * 用途 根据预审状态和真实材料件数生成面板说明。
 * 参数 job 为当前预审批次。
 * 返回值 适用的状态、说明和材料件数。
 */
/**
 * 用途 汇总 PDF 解析器已完成并验源的视觉任务，避免被误读为未做图像核验。
 * 参数 job 为当前预审批次。
 * 返回值 有成功视觉任务时的说明，否则为空。
 */
export function precheckPdfVisionSummary(job?: Precheck) {
  let pages = 0
  let tasks = 0
  let done = 0
  for (const parse of job?.coverage?.pdfParses ?? []) {
    if (parse.status !== 'parsed') continue
    pages += parse.visualPages ?? 0
    tasks += parse.visualTasks ?? 0
    done += parse.visualDone ?? 0
  }
  if (!tasks || !done) return ''
  const pageText = pages > 0 ? `${pages} 页视觉识别，` : ''
  return `PDF 图像已随材料读取执行：解析器完成 ${pageText}${done}/${tasks} 项视觉任务。`
}

export function precheckProgress(job?: Precheck) {
  if (!job || job.stale || job.status === 'failed' || job.status === 'cancelled') return
  if (job.status === 'queued') {
    if (job.queueReason === 'preprocessing') return { message: '正在准备审核材料' }
    if (job.queueReason === 'capacity') return { message: '等待后台检查' }
    if (job.preparingMaterials) {
      return { message: '正在准备审核材料', detail: '后台正在生成本版材料的审核特征，就绪后会自动开始预审。' }
    }
    return { message: '等待后台检查', detail: '预审请求已受理，正在等待后台领取。' }
  }

  const waitingToResume = waitingForPrecheckResume(job)
  const total = job.materialReviewTotal ?? 0
  const processed = job.materialReviews?.filter(material =>
    material.status === 'reviewed' || material.status === 'unreadable' ||
    (!waitingToResume && material.status === 'failed')).length ?? 0
  const count = total > 0 ? { total, processed: Math.min(processed, total) } : undefined
  if (job.status === 'succeeded') return { ...completedPrecheck(job), count }
  if (waitingToResume) {
    return { message: '等待自动续审', detail: '后台将继续审核尚未完成的项目。', count }
  }
  const stage = job.progressStage
  return { message: stage ? checkingMessages[stage] : '正在检查',
    detail: stage ? checkingDetails[stage] : undefined, count }
}

/**
 * 用途 区分后台执行结束、材料覆盖和人工待核状态。
 * 参数 job 为当前已返回结论的预审批次。
 * 返回值 执行是否完成及后续人工事项，不能据此判定材料通过。
 */
function completedPrecheck(job: Precheck) {
  const ai = job.checkSource === 'deepseek'
  const label = ai ? 'AI 审核' : '规则检查'
  if (ai && job.fallbackReason) {
    return { message: 'AI 已保留部分审核结果，仍有待核验范围', complete: false }
  }
  if (ai && job.materialReviews?.some(material => material.status === 'unreadable' || material.status === 'failed')) {
    return { message: 'AI 已汇总可读材料，部分材料需人工复核', complete: false }
  }
  if (job.coverage?.status === 'unknown') {
    return { message: `${label}已返回结论，覆盖范围待确认`, complete: false }
  }
  if (auditScopeLimitations(job.coverage).length ||
    job.gapCodes?.some(code => code !== 'field_unverified' && code !== 'visual_unverified')) {
    return { message: `${label}已返回结论，覆盖不完整`, complete: false }
  }
  const materialNotice = job.coverage?.comprehensive?.materialNotice
  if (materialNotice) return { message: materialNotice, complete: false }
  if (job.recommendation?.ruleCounts?.withoutResult) {
    return { message: `${label}已返回部分结论，仍有规则未出结论`, complete: false }
  }
  if (job.coverage?.gaps?.length && job.coverage.gaps.every(gap =>
    gap.reviewKind === 'material' || gap.reviewKind === 'external')) {
    return { message: `${label}执行完成，仍有事项待人工复核`, complete: true }
  }
  if (job.recommendation?.incomplete) {
    return { message: `${label}已返回结论，覆盖不完整`, complete: false }
  }
  if (job.recommendation?.action === 'manual_review' || job.recommendation?.ruleCounts?.pending ||
    job.recommendation?.pendingIssueCount) {
    return { message: `${label}已汇总，部分事项待人工复核`, complete: true }
  }
  return { message: `${label}已完成`, complete: true }
}

/**
 * 用途 识别本版可补审的技术中断，保留人工待核及超长原文的查阅状态。
 * 参数 job 为当前用户可见的最近一次预审。
 * 返回值 可以重新走普通授权和同版检查点恢复时为真。
 */
export function canResumePrecheck(job?: Precheck) {
  if (!job || job.stale || job.status !== 'succeeded') return false
  // 新批次由服务按可恢复窗口判定，历史回执才使用缺口推断。
  if (typeof job.coverage?.resumeEligible === 'boolean') return job.coverage.resumeEligible
  const quality = job.coverage?.quality
  if (quality?.status === 'partial' &&
    quality.unfinishedRanges?.some(range => range.retryable)) return true
  return Boolean(job.coverage?.comprehensive?.relationRetryable ||
    job.coverage?.gaps?.some(gap => gap.reviewKind === 'technical') ||
    job.coverage?.ruleExecutions?.some(rule => rule.status === 'execution_failed'))
}

/**
 * 用途 只统计本页提交后实际呈现完整 AI 终审的耗时，人工待核仍由审核员处理。
 * 参数 job 为本次终态，elapsed 为提交到页面渲染完成的单调时钟毫秒差。
 * 返回值 可核对的时间及目标达成情况，缺少完整终审证据时不报达标。
 */
export function completePrecheckTiming(job: Precheck, elapsed: number) {
  if (job.stale || job.status !== 'succeeded' || job.checkSource !== 'deepseek' ||
    job.coverage?.quality?.status !== 'complete' || job.coverage.comprehensive?.status !== 'complete' ||
    !job.coverage.comprehensive.published || !completedPrecheck(job).complete ||
    !Number.isFinite(elapsed) || elapsed < 0) return
  const seconds = Math.ceil(elapsed / 100) / 10
  return '完整结果用时 ' + seconds + ' 秒，' + (elapsed <= 180_000 ? '达到' : '超出') + ' 3 分钟目标'
}

/**
 * 用途 为审核进度、审阅页和下载文件统一未核验范围，已核实后存疑的记录不计为漏审。
 * 参数 coverage 为批次覆盖记录，历史批次可能没有全面复核明细。
 * 返回值 去重后的实际限制原因，无缺口时为空。
 */
export function auditScopeLimitations(coverage?: Precheck['coverage']) {
  const detail = coverage?.comprehensive
  const reasons = new Set(detail?.limitations?.filter(reason => reason.trim()))
  if (needsReviewPublication(detail)) reasons.add('旧批次有全面审核疑点，可能未生成可处理的卡片，请重新发起审核。')
  if (detail?.status === 'partial' && !reasons.size) reasons.add('全面审核未完整执行，未返回详细原因。')
  if (coverage?.quality?.status === 'disabled') {
    reasons.delete('文字质量复核未完整执行。')
    reasons.add('文字质量复核未启用。')
  } else if (coverage?.quality && !['complete', 'skipped'].includes(coverage.quality.status)) {
    const ranges = coverage.quality.unfinishedRanges ?? []
    if (!ranges.length) reasons.add('文字质量复核未完整执行。')
    else reasons.delete('文字质量复核未完整执行。')
    const sources = new Map<string, Map<string, number>>()
    for (const range of ranges) {
      const files = sources.get(range.fileName) ?? new Map<string, number>()
      const id = range.attachmentId || range.objectId || ''
      if (!files.has(id)) files.set(id, files.size + 1)
      sources.set(range.fileName, files)
    }
    for (const range of ranges) {
      const files = sources.get(range.fileName)
      const order = files?.get(range.attachmentId || range.objectId || '')
      const file = files && files.size > 1 ? range.fileName + '（同名材料 ' + order + '）' : range.fileName
      const location = [range.start, range.end].filter(Boolean).join('至')
      reasons.add(['文字质量', file, range.scopeId, location, range.reason].filter(Boolean).join(' · '))
    }
  }
  if (coverage?.ruleExecutions?.some(rule => rule.status === 'execution_failed')) reasons.add('部分规则执行失败。')
  for (const [index, receipt] of (coverage?.pdfParses ?? []).entries()) {
    const partial = partialPDF(receipt)
    if (!partial && receipt.status !== 'failed') continue
    const file = coverage?.gaps?.find(g => g.attachmentId === receipt.attachmentId &&
      g.scopeId === receipt.scopeId && !receipt.memberId)?.fileName
    const label = file || (receipt.memberId ? '包内成员 ' + receipt.memberId : '材料 ' + (index + 1))
    const state = partial ? 'PDF 解析不完整，仅核对有依据的内容' : 'PDF 解析未完成'
    reasons.add([label, state, receipt.initialJob && '首次作业 ' + receipt.initialJob,
      receipt.job && (receipt.initialJob ? '补偿作业 ' : '作业 ') + receipt.job].filter(Boolean).join(' · '))
  }
  const gaps = coverage?.gaps ?? []
  for (const gap of gaps) {
    if (gap.reviewKind === 'technical') {
      const checkpoint = gap.scopeOnly && gap.subcheckKey ? auditCheckpointLabel(gap.subcheckKey) : ''
      const location = [gap.fileName, gap.location, checkpoint].filter(Boolean).join(' · ')
      const reason = checkpoint ? '解析证据不足，未完成核验'
        : gap.reason?.replace(/待人工核验$/u, '未取得完整的核验依据') || '基础审核未取得有效回执。'
      reasons.add([location, reason].filter(Boolean).join(' · '))
    } else if (gap.reviewKind !== 'external' && gap.reviewKind !== 'material') reasons.add('基础审核尚有未覆盖项，详见审核缺口。')
  }
  const represented = new Set(gaps.filter(g => g.reviewKind === 'technical').map(g => g.reason))
  for (const card of coverage?.conclusions ?? []) {
    if (technicalConclusion(card) && !represented.has(card.reason)) {
      reasons.add([card.title, card.reason].filter(Boolean).join(' · '))
    }
  }
  if (coverage?.status === 'partial' && !gaps.length && !reasons.size) reasons.add('基础审核尚有未覆盖项，详见审核缺口。')
  if (!reasons.size && detail?.relationTotal &&
    (detail.relationChecked ?? 0) + (detail.relationPending ?? 0) < detail.relationTotal) {
    reasons.add('部分跨章复核未取得可验收的结论。')
  }
  if (coverage?.status === 'unknown') reasons.add('本次审核覆盖范围待确认。')
  return [...reasons]
}

/**
 * 用途 识别旧版保存了独立疑点却没有执行卡片汇总的批次。
 * 参数 detail 为当时的全面审核记录。
 * 返回值 需重新发布为真，仅有首轮字段记录的历史版本不受影响。
 */
export function needsReviewPublication(detail?: NonNullable<Precheck['coverage']>['comprehensive']) {
  return !detail?.published && Boolean(detail?.items?.some(item => item.status === 'pending' &&
    ['data', 'reasoning', 'consistency', 'topology'].includes(item.domain) && !item.key.startsWith('core_')))
}

/**
 * 用途 分列一级规则执行状态，避免把不适用或已发现缺陷计为通过。
 * 参数 coverage 为当前批次覆盖记录。
 * 返回值 规则状态摘要，无逐项执行记录的旧批次返回空串。
 */
export function auditRuleSummary(coverage?: Precheck['coverage']) {
  const rules = coverage?.ruleExecutions
  if (!rules?.length) return ''
  const counts = { checked: 0, issue_found: 0, insufficient_evidence: 0, execution_failed: 0, not_applicable: 0 }
  for (const rule of rules) counts[rule.status]++
  return [`${rules.length} 项规则`, `通过 ${counts.checked}`, `发现缺陷 ${counts.issue_found}`,
    `待核 ${counts.insufficient_evidence}`, `未完成 ${counts.execution_failed}`, `不适用 ${counts.not_applicable}`].join(' · ')
}

/**
 * 用途 将缺少正文或回执的跨章关系与有双边证据的存疑项分开。
 * 参数 detail 为服务端保存的全面审核记录。
 * 返回值 跨章关系明细，历史批次未记录计划数量时不推算。
 */
export function auditRelationSummary(detail?: NonNullable<Precheck['coverage']>['comprehensive']) {
  if (!detail?.relationTotal) return ''
  const { relationTotal, relationChecked = 0, relationPending = 0 } = detail
  const missing = Math.max(0, relationTotal - relationChecked - relationPending)
  return `跨章复核 ${relationTotal} 组 · 一致 ${relationChecked} · 存疑 ${relationPending} · 未完成 ${missing}`
}

/**
 * 用途 将后台标记的实际核验去向转成审批员可见的类别，旧记录不猜测归属。
 * 参数 gap 为一条未通过核验的原件记录。
 * 返回值 该条记录的处置类别。
 */
export function auditGapLabel(gap: Pick<PrecheckCoverageGap, 'reviewKind'>) {
  switch (gap.reviewKind) {
    case 'material': return '材料待核'
    case 'external': return '外部待查'
    case 'technical': return '技术未完成'
    default: return '待核验'
  }
}

/**
 * 用途 统计终审实际发布的独立事项，同一事项的多个证据、数据类别不重复计数。
 * 参数 coverage 为同批次的终审卡片和分流标记。
 * 返回值 只统计已发布卡片，未发布的历史结果留空。
 */
export function auditReviewSummary(coverage?: Precheck['coverage']) {
  if (!coverage?.conclusions?.length) return ''
  const kinds = new Map<string, Set<string>>()
  for (const gap of coverage.gaps ?? []) {
    if (gap.scopeOnly || !gap.subcheckKey) continue
    const key = JSON.stringify([gap.subcheckKey, gap.subcheckScopeKey])
    const group = kinds.get(key) ?? new Set<string>()
    group.add(auditGapLabel(gap))
    kinds.set(key, group)
  }
  const totals = new Map<string, number>([['明确缺陷', 0], ['建议关注', 0], ['材料待核', 0], ['外部待查', 0]])
  for (const card of coverage.conclusions) {
    const outcome = technicalConclusion(card) ? card.conclusion : card.effectiveConclusion ?? card.conclusion
    let label = '待核实'
    if (outcome === 'defect') label = '明确缺陷'
    else if (outcome === 'attention') label = '建议关注'
    else if (outcome === 'conflict') label = '结论冲突'
    else if (outcome === 'pending') {
      const group = kinds.get(JSON.stringify([card.checkKey, card.scopeKey]))
      // 历史批次没有卡片级去向，才按当时的范围回执兼容展示。
      if (card.reviewKind) label = auditGapLabel(card)
      else if (group?.size === 1) label = [...group][0] ?? label
      else if (!group && card.evidence?.length) label = '材料待核'
    } else if (outcome === 'checked') label = '已核对'
    else if (outcome === 'dismissed') label = '不采纳'
    else continue
    totals.set(label, (totals.get(label) ?? 0) + 1)
  }
  return [...totals].map(([label, count]) => `${label} ${count}`).join(' · ')
}
