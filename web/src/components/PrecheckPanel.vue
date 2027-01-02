<script setup lang="ts">
import FilingComprehensiveScope from './FilingComprehensiveScope.vue'
import { auditCheckpointLabel, localizeAuditCheckpointText } from '../lib/filingAuditCheckpointLabels'
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { Check, CheckCircle2, Clock3, FileSearch, LoaderCircle } from '@lucide/vue'
import { api, ApiError, attachmentURL, errorText, isAbort, params } from '../lib/api'
import { filingAuditScopeLabels, filingRuleExecutionLabels as ruleExecutionLabels } from '../lib/domain'
import { canReuseCompletedAudit } from '../lib/filingReviewExport'
import { filingFindingSummary } from '../lib/filingFindingSummary'
import { filingTopologyInventory, groupFilingTopologyInventory, isFilingPdf,
  wordEvidenceTarget, type WordEvidenceTarget } from '../lib/filingReviewEvidence'
import { provideFilingPdfPages } from '../lib/filingPdfPages'
import FilingReviewCitation from './FilingReviewCitation.vue'
import FilingReviewDocument from './FilingReviewDocument.vue'
import { precheckAdviceText } from '../lib/precheckAdvice'
import type { Attachment, FilingAuditIssue, FilingRuleEvidence, Precheck } from '../lib/domain'
import {
  canResumePrecheck, completePrecheckTiming, formatPrecheckDuration, precheckFlowNodes, precheckObservationOffset,
  auditGapLabel, auditRuleSummary, auditScopeLimitations, partialPDF, precheckPdfVisionSummary, precheckProgress, precheckTotalDuration, precheckWindowObligationLabel, precheckWindowProgress,
} from '../lib/precheckProgress'
import PrecheckBatch from './PrecheckBatch.vue'
import V2RouteDialog from './V2RouteDialog.vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ path: string; revision: string; reviewLink?: string; attachments?: Attachment[] }>()
provideFilingPdfPages(props)
const previewPDF = shallowRef<WordEvidenceTarget>()
const previewLinkedAnchors: ReadonlySet<string> = new Set()
const latest = shallowRef<Precheck>()
const loading = ref(false)
type PrecheckStartMode = 'regular' | 'fresh'
const starting = ref<PrecheckStartMode>()
const reuseNotice = ref('')
const authorizeTargetImages = ref(false)
const authorizePDF = ref(false)
const authorizeOCR = ref(false)
const parseWithoutModels = ref(false)
const hasPDFCandidate = computed(() => props.attachments?.some(file =>
  file.kind === 'filing_package' ? /\.zip$/i.test(file.fileName)
    : ['filing_form', 'classification_report', 'filing_document'].includes(file.kind) &&
      /\.pdf$/i.test(file.fileName)) ?? false)
watch(authorizePDF, enabled => {
  if (!enabled) {
    authorizeOCR.value = false
    parseWithoutModels.value = false
  }
})
watch(parseWithoutModels, withoutModels => {
  if (withoutModels) authorizeTargetImages.value = false
})
const pendingStart = ref<boolean>()
const resumable = computed(() => canResumePrecheck(latest.value))
const completionTiming = ref('')
let submission: { id: string; start: number } | undefined
const cancelling = ref(false)
const hasActiveJob = computed(() =>
  latest.value?.status === 'queued' || latest.value?.status === 'running')
const startDisabled = computed(() =>
  Boolean(starting.value) || cancelling.value || loading.value || isActive.value)
const failure = ref('')
const retryingRead = ref(false)
const published = computed(() => latest.value && !latest.value.stale &&
  (latest.value.status === 'succeeded' || latest.value.status === 'failed') ? latest.value : undefined)
let timer: ReturnType<typeof setTimeout> | undefined
let request: AbortController | undefined
let observationReceivedAt = performance.now()
const timeSinceObservation = ref(0)
let elapsedTimer: ReturnType<typeof setInterval> | undefined
const isActive = computed(() => !latest.value?.stale && hasActiveJob.value)
const initialReview = computed(() => isActive.value ? latest.value?.initialReview : undefined)
const initialUploadedMaterials = computed(() => initialReview.value?.findings?.filter(finding =>
  finding.ruleId.endsWith('.present') && finding.attachmentId) ?? [])
const initialMissingMaterials = computed(() => initialReview.value?.findings?.filter(finding =>
  finding.ruleId.endsWith('.missing')) ?? [])
const initialReceipts = computed(() => initialReview.value?.coverage.subchecks?.filter(item =>
  (item.status === 'checked' || item.status === 'issue_found' || item.status === 'not_applicable') &&
  item.evidence?.some(evidence => evidence.attachmentId && evidence.location)) ?? [])
const activeMaterialCount = computed(() => latest.value?.materialReviews?.filter(item =>
  item.status === 'reviewing' || item.status === 'retrying').length ?? 0)
const progress = computed(() => precheckProgress(latest.value))
const flowNodes = computed(() => precheckFlowNodes(latest.value, timeSinceObservation.value))
const pdfVisionSummary = computed(() => precheckPdfVisionSummary(latest.value))
const flowElement = ref<HTMLOListElement>()
const currentFlowStage = computed(() => flowNodes.value.find(node => node.status === 'current')?.stage)
const windowRows = computed(() => latest.value?.coverage?.windowLedger?.map(window => ({
  ...window,
  progress: precheckWindowProgress(window.obligations),
})) ?? [])
const windowProgress = computed(() => precheckWindowProgress(windowRows.value.flatMap(window => window.obligations)))
const windowSubcheckTitles: Record<string, string> = {
  business_matrix: '业务信息等级矩阵', service_matrix: '系统服务等级矩阵',
}
const totalDuration = computed(() => latest.value?.elapsed_ms ?? precheckTotalDuration(latest.value, timeSinceObservation.value))
const executionSummary = computed(() => auditRuleSummary(latest.value?.coverage))
const ruleCounts = computed(() => latest.value?.recommendation?.ruleCounts)
const ruleTotal = computed(() => Object.values(ruleCounts.value ?? {}).reduce((sum, count) => sum + count, 0))
const ruleTitles = computed(() => new Map(latest.value?.coverage?.ruleExecutions?.map(rule => [rule.ruleId, rule.title])))
const adviceText = computed(() => precheckAdviceText(latest.value?.recommendation, ruleTitles.value))
const adviceTitles = { correct: '建议补正', manual_review: '建议人工复核', pass: '建议通过材料审核' }
const gapCodeLabels: Record<string, string> = {
  model_incomplete: '模型未完成规则',
  comprehensive_incomplete: '全面审核范围不完整',
  quality_incomplete: '文字质量复核未完成',
  publication_incomplete: '历史疑点需重新发布',
  field_unverified: '字段未核验',
  visual_unverified: '图像未核验',
  budget_skipped: '预算耗尽跳过',
  unreadable: '原件不可读',
  no_text_layer: '无可读文本层',
  execution_failed: '执行中断',
}
const technicalGaps = computed(() => auditScopeLimitations(latest.value?.coverage).length > 0)
const gapSummary = computed(() => (latest.value?.gapCodes ?? []).map(code => gapCodeLabels[code] ?? code))
const integrityProblems = computed(() => latest.value?.integrityProblems ?? [])
const issueGroups = computed(() => groupFilingTopologyInventory(filingTopologyInventory(
  latest.value?.checks?.find(check => check.ruleId === 'assets')?.topologyComparisons ?? [],
  undefined, latest.value?.coverage?.comprehensive,
)))

/**
 * 用途 在预审清单中分开显示问题摘要和可展开的原始说明。
 * 参数 issue 为本批次初审或终审的一条问题。
 * 返回值 原问题、短句以及内容不同才需展开的原始说明。
 */
function presentIssue(issue: FilingAuditIssue) {
  const summary = filingFindingSummary(issue, issueGroups.value)
  const raw = issue.source === 'human' ? issue.message : localizeAuditCheckpointText(issue.message)
  return { issue, summary, detail: summary === raw ? '' : raw }
}

/**
 * 用途 显示具体原件、合订材料范围和证据位置，便于区分同一附件的双方引用。
 * 参数 evidence 为当前预审发布的原文依据。
 * 返回值 证据链接文字，缺少可展示描述时使用查看材料。
 */
function evidenceLabel(evidence: FilingRuleEvidence) {
  const label = [evidence.fileName, evidence.scopeId && filingAuditScopeLabels[evidence.scopeId], evidence.location]
    .filter(Boolean).join(' · ') || '查看材料'
  // 引文回查开启后，未能在原件中定位的依据需要提示复核。
  return evidence.verificationStatus === 'unverifiable' ? `${label} · 未能定位` : label
}

/**
 * 用途 停止前一项预审的查询和计时。
 * 参数 无。
 * 返回值 新请求控制器。
 */
function renewRequest(): AbortController {
  clearTimeout(timer)
  request?.abort()
  request = new AbortController()
  return request
}

/**
 * 用途 查询预审任务并在当前任务遇到临时查询错误时继续刷新。
 * 参数 identifier 为任务标识或 latest，quiet 表示是否为后台刷新。
 * 返回值 异步查询任务，更新结果或错误提示。
 */
async function read(identifier = 'latest', quiet = false) {
  const next = renewRequest()
  const path = props.path
  if (!quiet) loading.value = true
  if (!retryingRead.value) failure.value = ''
  try {
    const result = await api<Precheck>(path + '/prechecks/' + encodeURIComponent(identifier), { signal: next.signal })
    if (request === next) update(result)
  } catch (error) {
    if (request !== next || isAbort(error)) return
    if (identifier === 'latest' && error instanceof ApiError && error.status === 404) {
      latest.value = undefined
      failure.value = ''
      retryingRead.value = false
      return
    }
    failure.value = errorText(error)
    const active = latest.value
    retryingRead.value = Boolean(active && isActive.value &&
      (!(error instanceof ApiError) || error.status === 408 || error.status === 429 || error.status >= 500))
    if (retryingRead.value && active) timer = setTimeout(() => void read(active.id, true), 2000)
  } finally {
    if (request === next) loading.value = false
  }
}

/**
 * 用途 将任务状态呈现在当前记录上，并在等待或运行中继续刷新。
 * 参数 result 为已经确认属于当前记录的任务。
 * 返回值 无。
 */
function update(result: Precheck) {
  const receivedAt = performance.now()
  const offset = precheckObservationOffset(latest.value, result, receivedAt - observationReceivedAt)
  observationReceivedAt = receivedAt - offset
  timeSinceObservation.value = offset
  failure.value = ''
  retryingRead.value = false
  latest.value = result
  const active = submission
  if (active && active.id === result.id && result.status === 'succeeded') {
    void nextTick(() => requestAnimationFrame(() => {
      if (submission !== active || latest.value?.id !== active.id) return
      completionTiming.value = completePrecheckTiming(result, performance.now() - active.start) ?? ''
      submission = undefined
    }))
  }
  if (!result.stale && (result.status === 'queued' || result.status === 'running')) {
    timer = setTimeout(() => void read(result.id, true), 700)
  }
}

/**
 * 用途 提交预审或局部复核，沿用同一任务刷新机制。
 * 参数 endpoint 为当前备案的提交地址，mode 为本次操作，body 为可选请求数据。
 * 返回值 提交任务，成功后更新页面和轮询状态。
 */
async function submit(endpoint: string, mode: PrecheckStartMode, body?: object) {
  if (startDisabled.value) return
  const current = renewRequest()
  starting.value = mode
  const start = performance.now()
  const measure = mode === 'fresh' || mode === 'regular' && !resumable.value
  submission = undefined
  completionTiming.value = ''
  reuseNotice.value = ''
  failure.value = ''
  try {
    const result = await api<Precheck>(endpoint, { method: 'POST', body, signal: current.signal })
    if (request === current) {
      if (measure && result.id && result.id !== latest.value?.id) submission = { id: result.id, start }
      update(result)
    }
  } catch (error) {
    if (request === current && !isAbort(error)) {
      const message = errorText(error)
      failure.value = message
    }
  } finally {
    if (request === current) starting.value = undefined
  }
}

/**
 * 用途 为当前备案打开普通预审或从头重审的外部处理确认弹窗。
 * 参数 fromScratch 表示是否忽略历史 AI 审核结果。
 * 返回值 无。
 */
function start(fromScratch = false) {
  if (startDisabled.value) return
  reuseNotice.value = ''
  if (!hasPDFCandidate.value && !fromScratch && !resumable.value && latest.value?.status === 'succeeded' &&
    canReuseCompletedAudit(latest.value.stale, latest.value.coverage)) {
    const notice = latest.value.coverage?.comprehensive?.materialNotice
    reuseNotice.value = notice ? '已复用上次审核结果。' + notice : technicalGaps.value
      ? '已复用上次审核结果，未完成的核验见审核范围说明。'
      : '已复用上次审核结果。如需重新生成，请点“从头重新预审”。'
    return
  }
  authorizeTargetImages.value = false
  authorizePDF.value = false
  authorizeOCR.value = false
  parseWithoutModels.value = false
  pendingStart.value = fromScratch
}

/**
 * 用途 用户确认外部处理后提交当前备案预审。
 * 参数 无。
 * 返回值 已确认时的异步提交任务，否则为空。
 */
function confirmStart() {
  const fromScratch = pendingStart.value
  if (fromScratch === undefined || startDisabled.value) return
  pendingStart.value = undefined
  const endpoint = props.path + '/prechecks' + params({ force_refresh: fromScratch ? 'true' : undefined })
  const pdf = hasPDFCandidate.value && authorizePDF.value
  const models = !(pdf && parseWithoutModels.value)
  return submit(endpoint, fromScratch ? 'fresh' : 'regular', {
    authorizeExternalProcessing: models,
    ...(models && authorizeTargetImages.value ? { authorizeTargetImages: true } : {}),
    ...(pdf ? { authorizePDF: true, authorizeOCR: authorizeOCR.value } : {}),
  })
}

/**
 * 用途 结束当前备案选中的待领或在途批次，更新其显示状态。
 * 参数 无。
 * 返回值 异步操作，失败时在预审面板显示错误。
 */
async function cancel() {
  const job = latest.value
  if (!job || !hasActiveJob.value || cancelling.value || loading.value) return
  const current = renewRequest()
  cancelling.value = true
  failure.value = ''
  retryingRead.value = false
  try {
    const endpoint = props.path + '/prechecks/' + encodeURIComponent(job.id) + '/cancel'
    const result = await api<Precheck>(endpoint, { method: 'POST', signal: current.signal })
    if (request === current) update(result)
  } catch (error) {
    if (request !== current || isAbort(error)) return
    if (error instanceof ApiError && error.status === 409) {
      cancelling.value = false
      void read()
    } else {
      failure.value = errorText(error)
    }
  } finally {
    if (request === current) cancelling.value = false
  }
}

watch(() => [props.path, props.revision], () => {
  previewPDF.value = undefined
  latest.value = undefined
  submission = undefined
  completionTiming.value = ''
  reuseNotice.value = ''
  starting.value = undefined
  pendingStart.value = undefined
  cancelling.value = false
  retryingRead.value = false
  void read()
}, { immediate: true })
watch(currentFlowStage, () => {
  const scroller = flowElement.value
  const current = scroller?.querySelector<HTMLElement>('[aria-current="step"]')
  if (!scroller || !current || scroller.scrollWidth <= scroller.clientWidth) return
  const view = scroller.getBoundingClientRect()
  const step = current.getBoundingClientRect()
  if (step.left < view.left || step.right > view.right) {
    scroller.scrollLeft += step.left - view.left - (view.width - step.width) / 2
  }
}, { flush: 'post' })
watch(isActive, active => {
  clearInterval(elapsedTimer)
  if (active) elapsedTimer = setInterval(() => {
    timeSinceObservation.value = performance.now() - observationReceivedAt
  }, 1000)
})
onBeforeUnmount(() => {
  clearInterval(elapsedTimer)
  clearTimeout(timer)
  request?.abort()
})
</script>

<template>
  <section v-if="!$slots.default" v-bind="$attrs" class="panel detail-panel" aria-labelledby="precheck-title">
    <header class="panel-heading panel-compact precheck-heading">
      <div class="heading-icon"><FileSearch :size="20" aria-hidden="true" /><h2 id="precheck-title">材料规则预审</h2></div>
      <PrecheckBatch v-if="latest?.id" :key="latest.id" :job-id="latest.id" />
      <div class="precheck-actions">
        <RouterLink v-if="reviewLink" class="button primary small precheck-review-link"
          :to="latest?.id ? { path: reviewLink, query: { batch: latest.id } } : reviewLink">
          进入材料审阅
        </RouterLink>
        <button class="button neutral small" type="button" :disabled="startDisabled" @click="start()">
          <LoaderCircle v-if="starting === 'regular'" class="spinner" :size="16" aria-hidden="true" />
          {{ resumable ? '继续未完成的审核' : '发起预审' }}
        </button>
        <button v-if="latest" class="button neutral small" type="button" :disabled="startDisabled" @click="start(true)">
          <LoaderCircle v-if="starting === 'fresh'" class="spinner" :size="16" aria-hidden="true" />从头重新预审
        </button>
        <button v-if="hasActiveJob" class="button neutral small" type="button"
          :disabled="cancelling || loading" @click="cancel">
          <LoaderCircle v-if="cancelling" class="spinner" :size="16" aria-hidden="true" />立即结束审核
        </button>
      </div>
    </header>
    <div class="precheck-body">
      <p v-if="failure" class="form-message error-message" role="alert">
        {{ failure }}
        <template v-if="retryingRead"> 正在自动重新查询。</template>
        <button class="text-action" type="button" :disabled="Boolean(starting) || loading" @click="read()">
          重新查询
        </button>
      </p>
      <p v-if="loading && !isActive && !failure" class="hint-row" role="status">正在读取预审状态…</p>
      <p v-else-if="cancelling" class="hint-row" role="status">正在结束本次预审…</p>
      <p v-else-if="starting" class="hint-row" role="status">正在提交预审…</p>
      <p v-if="reuseNotice" class="hint-row" role="status">{{ reuseNotice }}</p>
      <p v-if="!latest && !failure" class="hint-row">提交后可先查看预审首版，审核完成后本页自动更新。</p>
      <template v-else-if="latest && (!failure || retryingRead)" :key="latest.id">
        <p v-if="latest.status === 'cancelled'" class="hint-row" role="status">本次预审已结束，可重新发起。</p>
        <p v-else-if="latest.stale" class="form-message warning-message" role="status">材料或规则已更新，请重新预审。</p>
        <p v-if="!latest.stale && latest.fallbackReason" class="form-message warning-message" role="status">
          {{ latest.fallbackReason.replace(/DeepSeek/g, 'AI') }}
        </p>
        <template v-if="!latest.stale">
          <p v-for="(receipt, index) in latest.coverage?.pdfParses" :key="index" class="hint-row">
            {{ attachments?.find(file => file.id === receipt.attachmentId)?.fileName || 'PDF 材料' }}
            <span v-if="receipt.memberId">（包内成员 {{ receipt.memberId }}）</span>
            <span v-if="partialPDF(receipt)">PDF 解析不完整，仅核对有依据的内容。请查看审核范围。</span>
            <span v-else-if="receipt.status === 'parsed'">已解析，审核范围以核验结果为准。</span>
            <span v-else-if="receipt.status === 'rejected' && receipt.code === 'ZERO_CHECKBOX'">
              物理页 {{ receipt.page }} 的复选框字体异常，请修复后重新导出 PDF。
            </span>
            <span v-else>解析未完成，请核实作业状态后再发起预审。</span>
          </p>
        </template>
        <div v-if="progress || flowNodes.length" class="precheck-progress">
          <div v-if="progress" class="precheck-progress-heading" role="status">
            <span class="precheck-progress-label">
              <CheckCircle2 v-if="'complete' in progress && progress.complete" :size="17" aria-hidden="true" />
              <Clock3 v-else :size="17" aria-hidden="true" />{{ progress.message }}
            </span>
            <span v-if="executionSummary" class="precheck-progress-count">基础规则 · {{ executionSummary }}</span>
            <span v-else-if="latest.checked_rule_count !== undefined" class="precheck-progress-count">
              已核 {{ latest.checked_rule_count }} 条 · 通过 {{ latest.passed_rules?.length ?? 0 }} 条
            </span>
            <span v-else-if="ruleCounts" class="precheck-progress-count">
              共 {{ ruleTotal }} 项 · 已判定 {{ ruleCounts.verified }} 项
              · 待人工复核 {{ ruleCounts.pending }} 项
              <template v-if="ruleCounts.notApplicable">
                · 不适用 {{ ruleCounts.notApplicable }} 项
              </template>
              <template v-if="ruleCounts.withoutResult">
                · 未出结论 {{ ruleCounts.withoutResult }} 项
              </template>
            </span>
            <span v-else-if="latest.status === 'succeeded' && latest.checks?.length" class="precheck-progress-count">
              已返回 {{ latest.checks.length }} 条规则结果
            </span>
            <span v-else-if="progress.count" class="precheck-progress-count">
              <template v-if="latest.progressStage === 'deepseek' && activeMaterialCount">
                审核中 {{ activeMaterialCount }} 份 ·
              </template>
              已处理 {{ progress.count.processed }} / {{ progress.count.total }} 份
            </span>
          </div>
          <p v-if="progress && 'detail' in progress && progress.detail" class="precheck-stage-detail">
            {{ progress.detail }}
          </p>
          <ol v-if="flowNodes.length" ref="flowElement" class="precheck-flow" role="list" tabindex="0"
            aria-label="预审流转节点">
            <li v-for="node in flowNodes" :key="node.stage" class="precheck-flow-step"
              :data-stage="node.stage" :data-state="node.status" :aria-current="node.status === 'current' ? 'step' : undefined">
              <div class="precheck-flow-trigger"
                :title="node.imageCount && node.status === 'complete' ? '已处理图像，证据状态见核验结果' : node.reason">
                <span class="precheck-flow-time">
                  {{ node.status === 'skipped' ? '0.0 秒' : node.duration !== undefined ? formatPrecheckDuration(node.duration)
                    : node.status === 'pending' ? '未开始' : node.status === 'current' ? '计时中' : '—' }}
                </span>
                <span class="precheck-flow-dot" aria-hidden="true">
                  <Check v-if="node.status === 'complete'" :size="11" :stroke-width="3" />
                  <strong v-else-if="node.status === 'partial'">!</strong>
                </span>
                <span class="precheck-flow-label">{{ node.label }}</span>
                <small v-if="node.status === 'skipped'">{{ node.reason || '已跳过' }}</small>
                <small v-else-if="node.status === 'partial' || (node.stage === 'queued' && node.status === 'current' && node.reason)">
                  {{ node.reason }}
                </small>
                <small v-else-if="node.status === 'complete' && node.imageCount !== undefined">{{ node.imageCount }} 张图像</small>
                <span v-if="node.status === 'complete'" class="precheck-flow-status">已结束</span>
              </div>
            </li>
          </ol>
        </div>
        <p v-if="latest.status === 'failed'" class="form-message error-message" role="alert">
          {{ latest.failure || '本次预审失败，请重新发起。' }}
        </p>
        <p v-if="flowNodes.some(node => node.stage.startsWith('deepseek'))" class="precheck-stage-detail">
          阶段用时包含等待时间。模型请求可并行执行。
          <template v-if="flowNodes.some(node => node.imageCount)">
            图像张数表示处理进度，证据是否充分请查看核验结果。
          </template>
        </p>
        <p v-if="pdfVisionSummary" class="precheck-stage-detail">{{ pdfVisionSummary }}</p>
        <dl v-if="totalDuration !== undefined" class="precheck-total-time" aria-label="预审总耗时">
          <dt>总用时</dt>
          <dd>{{ formatPrecheckDuration(totalDuration) }}</dd>
        </dl>
        <p v-if="completionTiming" class="precheck-stage-detail">{{ completionTiming }}</p>
        <section v-if="initialReview" class="precheck-advice" aria-labelledby="precheck-initial-title">
          <h3 id="precheck-initial-title">本地核验首版</h3>
          <p class="precheck-stage-detail" role="status">
            <template v-if="totalDuration !== undefined && totalDuration >= 180_000">自提交已满 3 分钟。</template>
            <template v-if="latest?.preparingMaterials">材料就绪后将补齐正文核验结果。</template>
            <template v-else>其余项目在后台核验，完成后本页自动更新。</template>
          </p>
          <details class="material-checklist">
            <summary>已核回执 · {{ initialUploadedMaterials.length + initialReceipts.length }} 项</summary>
            <ul v-if="initialUploadedMaterials.length || initialReceipts.length" class="finding-list precheck-rule-status">
              <li v-for="(finding, index) in initialUploadedMaterials" :key="'finding:' + finding.ruleId + ':' + index">
                <strong>必传材料</strong> · {{ finding.message }}
                <a v-if="finding.attachmentId" class="text-action"
                  :href="attachmentURL(path, finding.attachmentId)">查看材料</a>
              </li>
              <li v-for="(item, index) in initialReceipts" :key="'receipt:' + index">
                <strong>{{ auditCheckpointLabel(item.key, item.title) }}</strong> · {{ ruleExecutionLabels[item.status] }}
                <p v-if="item.message">{{ localizeAuditCheckpointText(item.message) }}</p>
                <ul v-if="item.evidence?.length" class="precheck-issue-evidence">
                  <li v-for="(evidence, evidenceIndex) in item.evidence" :key="evidenceIndex">
                    <FilingReviewCitation v-if="isFilingPdf(evidence)" :evidence="evidence" compact
                      @select="previewPDF = wordEvidenceTarget($event, attachments ?? [])" />
                    <template v-else>
                      <a v-if="evidence.attachmentId" class="text-action"
                        :href="attachmentURL(path, evidence.attachmentId)">{{ evidenceLabel(evidence) }}</a>
                      <span v-else>{{ evidenceLabel(evidence) }}</span>
                      <span v-if="evidence.quote"> {{ evidence.quote }}</span>
                    </template>
                  </li>
                </ul>
              </li>
            </ul>
            <p v-else class="precheck-stage-detail">暂未取得可定位的核验回执。</p>
          </details>
          <details class="material-checklist">
            <summary>已确认缺陷 ·
              {{ initialMissingMaterials.length + (initialReview.confirmedIssues?.length ?? 0) }} 项
            </summary>
            <ul v-if="initialMissingMaterials.length || initialReview.confirmedIssues?.length"
              class="finding-list precheck-rule-status">
              <li v-for="(finding, index) in initialMissingMaterials" :key="'finding:' + finding.ruleId + ':' + index">
                <strong>必传材料</strong> · {{ finding.message }}
                <a v-if="finding.attachmentId" class="text-action"
                  :href="attachmentURL(path, finding.attachmentId)">查看材料</a>
              </li>
              <li v-for="{ issue, summary, detail } in initialReview.confirmedIssues?.map(presentIssue)" :key="'issue:' + issue.issueId">
                <span>{{ summary }}</span>
                <template v-if="issue.place && !issue.evidence?.some(isFilingPdf)"> · {{ localizeAuditCheckpointText(issue.place) }}</template>
                <details v-if="issue.evidence?.length || detail">
                  <summary>核对详情与原文</summary>
                  <p v-if="detail">{{ detail }}</p>
                  <ul v-if="issue.evidence?.length" class="precheck-issue-evidence">
                    <li v-for="(evidence, index) in issue.evidence" :key="index">
                      <FilingReviewCitation v-if="isFilingPdf(evidence)" :evidence="evidence" compact
                        @select="previewPDF = wordEvidenceTarget($event, attachments ?? [])" />
                      <template v-else>
                        <a v-if="evidence.attachmentId" class="text-action"
                          :href="attachmentURL(path, evidence.attachmentId)">{{ evidenceLabel(evidence) }}</a>
                        <span v-else>{{ evidenceLabel(evidence) }}</span>
                        <span v-if="evidence.quote"> {{ evidence.quote }}</span>
                      </template>
                    </li>
                  </ul>
                </details>
              </li>
            </ul>
            <p v-else class="precheck-stage-detail">当前暂无已确认缺陷。</p>
          </details>
          <details class="material-checklist">
            <summary>待核范围 · {{ initialReview.coverage.gaps?.length ?? 0 }} 处</summary>
            <ul v-if="initialReview.coverage.gaps?.length" class="finding-list">
              <li v-for="(gap, index) in initialReview.coverage.gaps" :key="index" class="precheck-gap">
                <span>{{ [auditGapLabel(gap), gap.fileName, gap.scopeId && filingAuditScopeLabels[gap.scopeId], gap.location && localizeAuditCheckpointText(gap.location),
                  gap.subcheckKey && auditCheckpointLabel(gap.subcheckKey), localizeAuditCheckpointText(gap.reason)]
                  .filter(Boolean).join(' · ') }}</span>
                <a v-if="gap.attachmentId" class="text-action"
                  :href="attachmentURL(path, gap.attachmentId)">查看材料</a>
              </li>
            </ul>
            <p v-else class="precheck-stage-detail">具体待核范围将随后台审核更新。</p>
          </details>
        </section>
        <template v-if="!latest.stale &&
          (latest.status === 'succeeded' || latest.status === 'failed' && latest.checkSource === 'local_rules')">
          <FilingComprehensiveScope :key="latest.id" :coverage="latest.coverage" />
          <details v-if="windowRows.length" class="material-checklist">
            <summary>长文执行记录 · {{ windowRows.length }} 个窗口 · 已验证 {{ windowProgress.verified }} /
              {{ windowProgress.planned }} 项
              <template v-if="windowProgress.executionPending"> · 执行缺项 {{ windowProgress.executionPending }} 项</template>
              <template v-if="windowProgress.evidencePending"> · 证据不足 {{ windowProgress.evidencePending }} 项</template>
              <template v-if="windowProgress.restored"> · 历史已核 {{ windowProgress.restored }} 项</template>
            </summary>
            <ul class="finding-list precheck-rule-status">
              <li v-for="window in windowRows" :key="window.windowId">
                <details>
                  <summary>
                    {{ [window.fileName, window.scopeId && filingAuditScopeLabels[window.scopeId],
                      '窗口 ' + window.windowNumber, window.first,
                      window.last && window.last !== window.first && '至 ' + window.last].filter(Boolean).join(' · ') }}
                    · 已送审 {{ window.progress.sent }} · 已解析 {{ window.progress.parsed }} · 已验证 {{ window.progress.verified }}
                  </summary>
                  <p v-if="window.attachmentId">
                    <a class="text-action" :href="attachmentURL(path, window.attachmentId)">查看原件</a>
                  </p>
                  <ul class="finding-list">
                    <li v-for="obligation in window.obligations"
                      :key="[obligation.ruleId, obligation.subcheckId, obligation.scopeDigest].join(':')">
                      {{ ruleTitles.get(obligation.ruleId) ?? '审核规则' }}
                      <span v-if="obligation.subcheckId">
                        · {{ windowSubcheckTitles[obligation.subcheckId] ?? auditCheckpointLabel(obligation.subcheckId) }}
                      </span>
                      · {{ precheckWindowObligationLabel(obligation) }}
                    </li>
                  </ul>
                </details>
              </li>
            </ul>
          </details>
          <details v-if="latest.findings?.length" class="material-checklist">
            <summary>必传材料检查</summary>
            <ul class="finding-list">
              <li v-for="(finding, index) in latest.findings" :key="finding.ruleId + ':' + index">
                <span>{{ finding.message }}</span>
                <a v-if="finding.attachmentId" class="text-action" :href="attachmentURL(path, finding.attachmentId)">查看材料</a>
              </li>
            </ul>
          </details>
          <section v-if="latest.recommendation" class="precheck-advice" aria-labelledby="precheck-advice-title">
            <h3 id="precheck-advice-title">{{ latest.checkSource === 'deepseek' ? 'AI 审核结论' : '预审结论' }}</h3>
            <strong>{{ adviceTitles[latest.recommendation.action] }}</strong>
            <p v-if="adviceText">{{ adviceText }}</p>
            <p v-else-if="latest.recommendation.action === 'pass'">必传材料齐全，适用的审核项均通过。</p>
            <p v-if="latest.completedWithGaps" class="precheck-progress-count">
              <template v-if="technicalGaps">仍有核验未完成，请查看审核范围说明。</template>
              <template v-else-if="latest.coverage?.gaps?.length">仍有待核事项，未核实内容不计为通过。</template>
              <template v-else>{{ gapSummary.join('、') || '存在尚未核验的内容' }}</template>
            </p>
            <details v-if="integrityProblems.length" class="material-checklist">
              <summary>自洽校验提示 · {{ integrityProblems.length }} 项</summary>
              <ul class="finding-list">
                <li v-for="(problem, index) in integrityProblems" :key="problem.code + ':' + index">
                  {{ problem.message }}
                  <template v-if="problem.code">（{{ problem.code }}）</template>
                </li>
              </ul>
            </details>
            <p v-if="latest.recommendation.confirmedIssueCount || latest.recommendation.pendingIssueCount"
              class="precheck-progress-count">
              已确认 {{ latest.recommendation.confirmedIssueCount ?? 0 }} 个问题
              · 待核实 {{ latest.recommendation.pendingIssueCount ?? 0 }} 个事项
            </p>
            <small>备案审核结果以监管员复核为准。</small>
          </section>
          <p v-if="!latest.checks?.length" class="hint-row">请重新发起预审以获取审核结论。</p>
        </template>
      </template>
    </div>
  </section>
  <slot :job="latest" :checks="published?.checks" :coverage="published?.coverage" :loading="loading" :failure="failure" :refresh="() => read()" />
  <V2RouteDialog v-if="previewPDF" label="初审材料预览" :width="920" @close="previewPDF = undefined">
    <FilingReviewDocument :path="path" :attachments="[previewPDF.attachment]"
      :attachment="previewPDF.attachment" :target="previewPDF" :linked-anchors="previewLinkedAnchors"
      @select-attachment="previewPDF = undefined" @return-to-citation="previewPDF = undefined" />
  </V2RouteDialog>
  <V2RouteDialog v-if="pendingStart !== undefined" label="确认备案预审外部处理" :width="460"
    @close="pendingStart = undefined">
    <form @submit.prevent="confirmStart">
      <h2>确认备案预审外部处理</h2>
      <p v-if="resumable && !pendingStart">优先补审未完成项。材料、配置或授权变化时，相关内容会重新审核。</p>
      <fieldset v-if="hasPDFCandidate" class="pdf-consent">
        <legend>本批次 PDF 解析</legend>
        <label>
          <input v-model="authorizePDF" type="checkbox">
          同意将适用的整份 PDF 原件提交给解析服务，包括备案压缩包中的备案表和定级报告。
        </label>
        <label>
          <input v-model="authorizeOCR" :disabled="!authorizePDF" type="checkbox">
          同意解析服务对上述原件进行 OCR 文字识别。
        </label>
        <label v-if="authorizePDF">
          <input v-model="parseWithoutModels" type="checkbox">
          本批次仅使用解析服务和本地规则，不调用文本或图像模型。
        </label>
        <p v-else>解析服务未启用时，请保持未勾选，继续常规预审。</p>
      </fieldset>
      <template v-if="!parseWithoutModels">
        <p>确认后，本次预审可向外部模型发送脱敏文本。<span v-if="authorizePDF">同时允许解析服务使用文本模型处理原件。</span></p>
        <label>
          <input v-model="authorizeTargetImages" type="checkbox">
          同意将定级报告网络拓扑图和备案表表四云平台备案证明图发送至外部模型核验。发送前按 Word 段落或 PDF 页码定位，在本地用 OCR 识别并遮盖敏感内容。
          <span v-if="authorizePDF">同时允许解析服务使用图像模型处理 PDF 整页及上下文。</span>
        </label>
      </template>
      <div class="page-actions">
        <button class="button neutral" type="button" @click="pendingStart = undefined">取消</button>
        <button class="button primary" type="submit" :disabled="startDisabled">
          {{ pendingStart ? '确认并从头重审' : resumable ? '确认并继续审核' : '确认并发起预审' }}
        </button>
      </div>
    </form>
  </V2RouteDialog>
</template>

<style scoped>
.pdf-consent { display: grid; gap: .7rem; margin: 1rem 0; padding: 1rem; border: 1px solid var(--line); border-radius: .6rem; }
.pdf-consent legend { font-weight: 650; }
.pdf-consent p { margin: 0; color: var(--muted); font-size: .875rem; }
.precheck-heading { flex-wrap: wrap; align-items: center; gap: .75rem 1rem; }
.precheck-actions { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; margin-inline-start: auto; }
.precheck-review-link { font-weight: 650; box-shadow: 0 4px 12px color-mix(in srgb, var(--primary, #155f9e) 18%, transparent); }
.precheck-gap { flex-wrap: wrap; }
.precheck-progress {
  display: grid;
  gap: .7rem;
  margin-block: .8rem;
  padding: .9rem 1.05rem;
  border: 1px solid var(--line, #d8e3ed);
  border-radius: 12px;
  background: color-mix(in srgb, var(--primary, #155f9e) 3%, white);
  box-shadow: 0 1px 2px color-mix(in srgb, var(--text, #243445) 5%, transparent);
}
.precheck-progress-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between;
  gap: .35rem .9rem; }
.precheck-progress-label { display: inline-flex; align-items: center; gap: .5rem; font-weight: 650; }
.precheck-progress-label svg { flex: none; color: var(--primary, #155f9e); }
.precheck-stage-detail { margin: 0; color: var(--muted, #526476); font-size: .875rem; }
.precheck-progress-count { color: var(--muted, #526476); font-size: .875rem; font-variant-numeric: tabular-nums; }
.precheck-flow {
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: minmax(6.5rem, 1fr);
  overflow-x: auto;
  scrollbar-width: thin;
  list-style: none;
  margin: 0;
  padding: .25rem 0 .45rem;
}
.precheck-flow-step {
  position: relative;
  color: var(--muted, #526476);
  font-size: .8125rem;
}
.precheck-flow-trigger {
  position: relative;
  display: grid;
  grid-template-rows: 1.35rem 1.4rem auto;
  align-content: start;
  justify-items: center;
  align-items: center;
  gap: .25rem;
  inline-size: 100%;
  block-size: 100%;
  border: 0;
  border-radius: .4rem;
  padding: 0 .25rem;
  background: transparent;
  color: inherit;
  font: inherit;
}
button.precheck-flow-trigger:is(:hover, [aria-expanded='true']) {
  background: color-mix(in srgb, var(--primary, #155f9e) 9%, transparent);
  color: var(--primary, #155f9e);
}
.precheck-flow-trigger:focus-visible { outline-offset: -2px; }
.precheck-flow-step + .precheck-flow-step::before {
  content: '';
  position: absolute;
  inset-block-start: 2.3rem;
  inset-inline: -50% 50%;
  border-block-start: 2px solid var(--line, #d8e3ed);
}
.precheck-flow-step[data-state='complete']::before,
.precheck-flow-step[data-state='current']::before { border-color: var(--primary, #155f9e); }
.precheck-flow-step[data-stage='resume_wait']::before,
.precheck-flow-step[data-state='skipped']::before,
.precheck-flow-step[data-state='skipped'] + .precheck-flow-step::before {
  border-block-start-style: dashed;
  border-color: var(--line, #d8e3ed);
}
.precheck-flow-time { white-space: nowrap; font-variant-numeric: tabular-nums; }
.precheck-flow-dot {
  position: relative;
  display: grid;
  place-items: center;
  inline-size: 1rem;
  block-size: 1rem;
  border: 2px solid var(--line, #d8e3ed);
  border-radius: 50%;
  background: var(--surface, white);
}
.precheck-flow-step[data-state='complete'] .precheck-flow-dot {
  border-color: var(--primary, #155f9e);
  background: var(--primary, #155f9e);
  color: white;
}
.precheck-flow-step[data-state='partial'] .precheck-flow-dot {
  background: #9a5600;
  color: white;
  border-color: #9a5600;
}
.precheck-flow-step[data-state='partial'] small { color: #804900; white-space: normal; }
.precheck-flow-step[data-state='skipped'] .precheck-flow-dot { border-style: dashed; }
.precheck-flow-step[data-state='current'] { color: var(--primary, #155f9e); font-weight: 700; }
.precheck-flow-step[data-state='current'] .precheck-flow-dot {
  border-color: currentColor;
  box-shadow: 0 0 0 3px color-mix(in srgb, currentColor 18%, transparent);
}
.precheck-flow-step[data-state='current'] .precheck-flow-dot::after {
  content: '';
  inline-size: .375rem;
  block-size: .375rem;
  border-radius: 50%;
  background: currentColor;
}
.precheck-flow-label { white-space: nowrap; }
.precheck-flow-status { position: absolute; inline-size: 1px; block-size: 1px; clip-path: inset(50%); overflow: hidden; }
.precheck-total-time {
  display: inline-flex;
  align-items: center;
  gap: .45rem;
  margin-block: .55rem .85rem;
  padding: .3rem .75rem;
  border: 1px solid color-mix(in srgb, var(--primary, #155f9e) 16%, var(--line, #d8e3ed));
  border-radius: 999px;
  background: var(--surface, white);
  color: var(--text, #243445);
  font-size: .8125rem;
  font-weight: 650;
}
.precheck-total-time dt { color: var(--muted, #526476); font-weight: 600; }
.precheck-total-time dd { margin: 0; font-variant-numeric: tabular-nums; }
.precheck-advice {
  margin-block: 1rem;
  padding: 1rem 1.1rem;
  border: 1px solid var(--line, #d8e3ed);
  border-radius: 12px;
  background: var(--surface, white);
}
.precheck-advice h3 { margin: 0 0 .45rem; font-size: 1rem; }
.precheck-advice p, .precheck-advice ul { margin-block: .35rem; }
.precheck-advice > strong { display: block; margin-block: .35rem .25rem; font-size: 1.02rem; }
.precheck-advice p { line-height: 1.65; }
.precheck-issue-evidence { padding-inline-start: 1.2rem; color: var(--muted, #526476); font-size: .875rem; }
.precheck-rule-status li { display: block; overflow-wrap: anywhere; }
.precheck-rule-status .precheck-issue-evidence .text-action { margin-inline: 0 .5rem; }
.precheck-advice small { color: var(--muted, #526476); }

</style>
