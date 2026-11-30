<script setup lang="ts">
import './reportAiReview.css'
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { ChevronLeft, ChevronRight, ClipboardCopy, Columns2, RotateCw, ZoomIn, ZoomOut } from '@lucide/vue'
import { api, ApiError, attachmentURL, errorText } from '../lib/api'
import type { Attachment, CaseDetail, Page } from '../lib/domain'
import PdfPageCanvasViewer from '../components/aireview/PdfPageCanvasViewer.vue'
import AiReviewPageMap from '../components/aireview/AiReviewPageMap.vue'
import AiReviewIssuePanel from '../components/aireview/AiReviewIssuePanel.vue'
import {
  applyDecision, correctionDraft, decisionTally, issuePages, neighborPage, readRun,
  type AiReviewDecision, type AiReviewDecisionRecord, type AiReviewFilters, type AiReviewItem, type AiReviewRun,
} from '../lib/aiReview'

const props = defineProps<{ id: string }>()

const path = computed(() => '/reports/' + encodeURIComponent(props.id))
const record = shallowRef<CaseDetail>()
const attachments = shallowRef<Attachment[]>([])
const run = shallowRef<AiReviewRun>()
const loadError = ref('')
const notice = ref('')
const pdfError = ref('')
const opening = ref(true)
const totalA = ref(0)
const totalB = ref(0)
const pageA = ref(1)
const pageB = ref(1)
const zoomIndex = ref(0)
const rotation = ref(0)
const comparing = ref(false)
const selectedId = ref('')
const pendingId = ref('')
const draftOpen = ref(false)
const copied = ref('')
const filters = ref<AiReviewFilters>({
  tab: 'finding', priority: 'ALL', decision: 'ALL', currentPageOnly: false, page: 1,
})
const zooms = [0, 0.75, 1, 1.25, 1.5]
const zoomLabel = computed(() => zoomIndex.value === 0 ? '适应宽度' : Math.round(zooms[zoomIndex.value]! * 100) + '%')
let request: AbortController | undefined

/**
 * 用途 从报告材料中挑选正文 PDF，用于左侧原件预览。
 * 参数 无，材料列表来自当前报告。
 * 返回值 最新的正文 PDF 附件或空。
 */
const reportPDF = computed(() => attachments.value
  .filter(item => item.kind === 'report_file' && /\.pdf$/i.test(item.fileName)).at(-1))

/**
 * 用途 生成阅读器实际使用的原件地址：优先走分片流，接口未接入时退回整件下载。
 * 参数 无，附件标识来自正文 PDF。
 * 返回值 同源地址，没有正文 PDF 时为空串。
 * 说明 流接口支持 Range 按需取页；下载接口在未部署流接口的环境仍可预览，只是首次要整件加载。
 */
const streamUnavailable = ref(false)
const viewerURL = computed(() => {
  const file = reportPDF.value
  if (!file) return ''
  const download = attachmentURL(path.value, file.id)
  return streamUnavailable.value ? download : download + '/pdf-stream'
})

/**
 * 用途 接收阅读器失败：记录提示，并在流接口未接入时自动退回整件下载重试一次。
 * 参数 message 为面向监管员的提示，error 为 PDF.js 抛出的原始异常。
 * 返回值 无。
 */
function onViewerFailed(message: string, error?: unknown) {
  const status = typeof error === 'object' && error ? (error as { status?: number }).status : 0
  if (!streamUnavailable.value && (status === 403 || status === 404) && reportPDF.value) {
    streamUnavailable.value = true
    pdfError.value = ''
    return
  }
  pdfError.value = message
}

/**
 * 用途 按页号选择被选中问题时的高亮页，供页地图标出关联位置。
 * 参数 无。
 * 返回值 当前选中问题的全部关联页。
 */
const relatedPages = computed(() => selectedItem.value?.pages ?? [])

/**
 * 用途 读取当前选中的问题项。
 * 参数 无。
 * 返回值 选中问题或空。
 */
const selectedItem = computed(() => run.value?.items.find(item => item.itemId === selectedId.value))

/**
 * 用途 汇总本批次的分级数量，供筛选条与页签展示。
 * 参数 无。
 * 返回值 P0、P1、P2 与解析缺口数量。
 */
const priorities = computed(() => {
  const items = run.value?.items ?? []
  const count = (level: string) => items.filter(item => item.priority === level).length
  return {
    P0: count('P0'), P1: count('P1'), P2: count('P2'),
    GAP: items.filter(item => item.itemType === 'GAP').length,
  }
})

const tally = computed(() => decisionTally(run.value?.items ?? []))

/**
 * 用途 统计待处置的 P0 条目，决定页头建议条的语气。
 * 参数 无。
 * 返回值 P0 总量与未处置数量。
 */
const p0Pending = computed(() => (run.value?.items ?? [])
  .filter(item => item.priority === 'P0' && !item.decision).length)

const draft = computed(() => correctionDraft(run.value?.items ?? [], record.value?.systemName ?? ''))
const draftReady = computed(() => tally.value.confirmed > 0)
const pagesWithIssues = computed(() => run.value ? issuePages(run.value) : [])

/**
 * 用途 读取报告详情与材料清单，确定可预览的正文 PDF。
 * 参数 无，报告标识来自路由。
 * 返回值 加载任务。
 */
async function loadReport() {
  request?.abort()
  const current = new AbortController()
  request = current
  loadError.value = ''
  pdfError.value = ''
  streamUnavailable.value = false
  try {
    const [detail, page] = await Promise.all([
      api<CaseDetail>(path.value, { signal: current.signal }),
      api<Page<Attachment>>(path.value + '/attachments', { signal: current.signal }),
    ])
    if (request !== current) return
    record.value = detail
    attachments.value = page.items
  } catch (error) {
    if (request === current && !(error instanceof DOMException && error.name === 'AbortError')) {
      loadError.value = errorText(error)
    }
  } finally {
    if (request === current) opening.value = false
  }
}

/**
 * 用途 判定审核结果接口的失败是否属于"本环境不可用"而非业务异常。
 * 参数 error 为接口抛出的错误。
 * 返回值 接口未注册（404）或网关按未授权路径拒绝（403）时为真。
 * 说明 平台会话网关对未登记的路径统一回 403 permission_denied，与账号权限不足无法区分，
 *       因此两种状态都按"尚未接入"提示，不向监管员暴露连接失败。
 */
function runUnavailable(error: unknown) {
  return error instanceof ApiError && (error.status === 404 || error.status === 403)
}

/**
 * 用途 读取最近一次智能审核批次，接口未接入时给出明确提示。
 * 参数 无，报告标识来自路由。
 * 返回值 加载任务。
 */
async function loadRun() {
  try {
    const payload = await api<unknown>(path.value + '/ai-review/runs/latest')
    run.value = readRun(payload)
  } catch (error) {
    if (runUnavailable(error)) {
      run.value = undefined
      notice.value = '该报告尚未运行智能审核，或审核接口尚未接入本环境。'
      return
    }
    notice.value = errorText(error)
  }
}

/**
 * 用途 保存单条问题的人工判定并同步刷新本地状态。
 * 参数 item 为目标问题，decision 为监管员判定。
 * 返回值 保存任务。
 */
async function decide(item: AiReviewItem, decision: AiReviewDecision) {
  const current = run.value
  if (!current || pendingId.value) return
  pendingId.value = item.itemId
  notice.value = ''
  try {
    await api(path.value + '/ai-review/runs/' + encodeURIComponent(current.runId) + '/decisions', {
      method: 'POST',
      body: { item_id: item.itemId, decision, comment: '' },
    })
    const stamp: AiReviewDecisionRecord = {
      decision, comment: '', decidedBy: '', decidedAt: new Date().toISOString(),
    }
    run.value = { ...current, items: applyDecision(current.items, item.itemId, stamp) }
  } catch (error) {
    notice.value = (error instanceof ApiError && error.status === 404
      ? '判定接口尚未接入，本次判定没有保存。' : errorText(error))
  } finally {
    pendingId.value = ''
  }
}

/**
 * 用途 选中问题并同步左侧阅读器页码，跨页问题时自动进入并排对照。
 * 参数 item 为用户点击的问题项。
 * 返回值 无。
 */
function select(item: AiReviewItem) {
  selectedId.value = item.itemId
  if (!item.pages.length) return
  if (item.pages.length > 1) {
    comparing.value = true
    pageA.value = item.pages[0]!
    pageB.value = item.pages[1]!
  } else {
    comparing.value = false
    pageA.value = item.pages[0]!
  }
  filters.value = { ...filters.value, page: item.primaryPage ?? item.pages[0]! }
}

/**
 * 用途 跳转到指定物理页，并同步筛选条上的当前页。
 * 参数 page 为目标页号。
 * 返回值 无。
 */
function goTo(page: number) {
  const upper = totalA.value || run.value?.summary.sourcePageCount || page
  if (page < 1 || page > upper) return
  pageA.value = page
  filters.value = { ...filters.value, page }
}

/**
 * 用途 在问题页序列中跳到相邻问题页，跳过无问题的原始记录页。
 * 参数 direction 为向前或向后。
 * 返回值 无。
 */
function jumpIssue(direction: 1 | -1) {
  const next = neighborPage(pagesWithIssues.value, pageA.value, direction)
  if (next === null) {
    notice.value = direction === 1 ? '已经是最后一个问题页。' : '已经是第一个问题页。'
    return
  }
  notice.value = ''
  goTo(next)
}

/**
 * 用途 调整缩放档位，适应宽度与固定百分比之间循环。
 * 参数 step 为放大或缩小的方向。
 * 返回值 无。
 */
function zoom(step: 1 | -1) {
  zoomIndex.value = Math.min(zooms.length - 1, Math.max(0, zoomIndex.value + step))
}

/**
 * 用途 把整理好的补正意见复制到剪贴板，供粘贴到案件办理意见。
 * 参数 无。
 * 返回值 复制任务。
 */
async function copyDraft() {
  copied.value = ''
  try {
    await navigator.clipboard.writeText(draft.value)
    copied.value = '已复制'
  } catch {
    copied.value = '复制失败，请手动选中文本'
  }
}

/**
 * 用途 响应阅读器快捷键：左右翻页、J/K 切换问题页、Esc 退出对照。
 * 参数 event 为键盘事件，输入框内不拦截。
 * 返回值 无。
 */
function onKeydown(event: KeyboardEvent) {
  const target = event.target as HTMLElement | null
  if (target && ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName)) return
  if (event.key === 'ArrowRight') goTo(pageA.value + 1)
  else if (event.key === 'ArrowLeft') goTo(pageA.value - 1)
  else if (event.key === 'j' || event.key === 'J') jumpIssue(1)
  else if (event.key === 'k' || event.key === 'K') jumpIssue(-1)
  else if (event.key === 'Escape') comparing.value = false
}

/** 用途 判断能否并排：选中了跨页问题，或原件已加载且不止一页（可手动对照任意两页）。 */
const canCompare = computed(() => (selectedItem.value?.pages.length ?? 0) > 1 || totalA.value > 1)

/**
 * 用途 切换并排对照；手动开启且当前问题不跨页时，右栏默认落在左栏的下一页。
 * 参数 无。
 * 返回值 无。
 */
function toggleCompare() {
  if (!comparing.value && (selectedItem.value?.pages.length ?? 0) < 2) {
    const total = totalB.value || totalA.value
    pageB.value = pageA.value < total ? pageA.value + 1 : Math.max(1, pageA.value - 1)
  }
  comparing.value = !comparing.value
}

/**
 * 用途 左右移动对照页，限制在原件页数范围内。
 * 参数 step 为页码增量，正数向后、负数向前。
 * 返回值 无。
 */
function stepComparePage(step: number) {
  const total = totalB.value || totalA.value
  pageB.value = Math.min(Math.max(1, pageB.value + step), total || 1)
}

watch(() => props.id, () => {
  run.value = undefined
  record.value = undefined
  attachments.value = []
  selectedId.value = ''
  notice.value = ''
  opening.value = true
  void loadReport()
  void loadRun()
}, { immediate: true })
watch(() => run.value, value => {
  if (value && !selectedId.value && value.items.length) select(value.items[0]!)
})
onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => {
  request?.abort()
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <article class="ar-shell">
    <header class="ar-heading">
      <div>
        <nav class="ar-crumb" aria-label="当前位置">
          <RouterLink :to="path">报告详情</RouterLink><span aria-hidden="true">/</span><span>智能审阅</span>
        </nav>
        <h1>问题与证据</h1>
        <p v-if="record" class="ar-subtitle">
          {{ record.systemName }} · {{ record.organizationName }}
          <span v-if="run"> · {{ run.summary.sourcePageCount }} 页</span>
        </p>
      </div>
      <div class="ar-heading-actions">
        <RouterLink class="button neutral" :to="path">返回报告详情</RouterLink>
        <button class="button neutral" type="button" :disabled="!draftReady" @click="draftOpen = true">
          整理补正意见<span v-if="tally.confirmed"> · {{ tally.confirmed }}</span>
        </button>
      </div>
    </header>

    <p v-if="loadError" class="form-message error-message" role="alert">
      {{ loadError }} <button type="button" class="text-action" @click="loadReport">重试</button>
    </p>
    <p v-else-if="opening" class="hint-row" role="status">正在读取报告与审核结果…</p>

    <section v-if="run" class="ar-context" aria-label="审核批次">
      <span class="ar-context-item">批次 <b>{{ run.runId }}</b></span>
      <span class="ar-context-item">原件摘要
        <b>{{ run.reportSha256.slice(0, 8) || '未登记' }}</b>
      </span>
      <span class="ar-context-item">复核进度
        <b>{{ tally.total - tally.pending }} / {{ tally.total }}</b>
      </span>
      <span class="ar-context-note" :class="{ 'is-danger': p0Pending > 0 }">
        {{ p0Pending > 0 ? '仍有 ' + p0Pending + ' 项 P0 未处置' : '全部 P0 已处置' }}
      </span>
    </section>
    <p v-else-if="notice && !loadError" class="form-message warning-message" role="status">
      {{ notice }}
      <button type="button" class="text-action" @click="notice = ''; loadRun()">重新读取</button>
    </p>

    <div class="ar-workspace" :class="{ 'is-comparing': comparing }">
      <section class="ar-panel ar-document" aria-label="报告原件">
        <header class="ar-panel-head">
          <h2>报告原件</h2>
          <span class="ar-page-indicator">
            第 <b>{{ pageA }}</b> / {{ totalA || run?.summary.sourcePageCount || '—' }} 页
            <span v-if="comparing"> · 右 {{ pageB }} / {{ totalB || run?.summary.sourcePageCount || '—' }}</span>
          </span>
          <div class="ar-tools">
            <button class="ar-icon-button" type="button" aria-label="缩小" @click="zoom(-1)">
              <ZoomOut :size="15" aria-hidden="true" />
            </button>
            <span class="ar-zoom">{{ zoomLabel }}</span>
            <button class="ar-icon-button" type="button" aria-label="放大" @click="zoom(1)">
              <ZoomIn :size="15" aria-hidden="true" />
            </button>
            <button class="ar-icon-button" type="button" aria-label="旋转 90 度"
              @click="rotation = (rotation + 90) % 360">
              <RotateCw :size="15" aria-hidden="true" />
            </button>
            <span class="ar-tools-divider" aria-hidden="true"></span>
            <button class="ar-tool" type="button" :disabled="!pagesWithIssues.length" @click="jumpIssue(-1)">
              <ChevronLeft :size="14" aria-hidden="true" />上一问题页
            </button>
            <button class="ar-tool" type="button" :disabled="!pagesWithIssues.length" @click="jumpIssue(1)">
              下一问题页<ChevronRight :size="14" aria-hidden="true" />
            </button>
            <button class="ar-tool" type="button" :disabled="!canCompare"
              :aria-pressed="comparing" @click="toggleCompare">
              <Columns2 :size="14" aria-hidden="true" />{{ comparing ? '退出对照' : '并排对照' }}
            </button>
          </div>
        </header>

        <AiReviewPageMap v-if="run" :pages="pagesWithIssues" :total="totalA || run.summary.sourcePageCount"
          :counts="run?.pageIssueCounts ?? new Map()" :current="pageA" :related="relatedPages"
          @open="goTo" @jump="page => filters = { ...filters, page }" />

        <div class="ar-stage">
          <div class="ar-pane">
            <span class="ar-pane-tag">第 {{ pageA }} 页</span>
            <PdfPageCanvasViewer v-model:page="pageA" :url="viewerURL" :zoom="zooms[zoomIndex]!"
              :rotation="rotation" @update:total="totalA = $event"
              @failed="onViewerFailed" />
          </div>
          <div v-if="comparing" class="ar-pane">
            <span class="ar-pane-tag ar-pane-tag-tool">
              <button type="button" aria-label="对照页上一页" :disabled="pageB <= 1" @click="stepComparePage(-1)">
                <ChevronLeft :size="12" aria-hidden="true" />
              </button>
              第 {{ pageB }} 页
              <button type="button" aria-label="对照页下一页" :disabled="pageB >= (totalB || totalA)"
                @click="stepComparePage(1)">
                <ChevronRight :size="12" aria-hidden="true" />
              </button>
            </span>
            <PdfPageCanvasViewer v-model:page="pageB" :url="viewerURL" :zoom="zooms[zoomIndex]!"
              :rotation="rotation" @update:total="totalB = $event"
              @failed="onViewerFailed" />
          </div>
        </div>
        <footer class="ar-doc-foot">
          <span>左右方向键翻页 · J / K 切换问题页 · Esc 退出对照</span>
          <span v-if="notice && run" class="is-danger">{{ notice }}</span>
        </footer>
      </section>

      <AiReviewIssuePanel v-if="run" :items="run.items" :filters="filters" :selected-id="selectedId"
        :finding-total="run.summary.findingTotal" :gap-total="run.summary.gapTotal"
        :priorities="priorities" :pending-id="pendingId" :draft-ready="draftReady"
        @update:filters="filters = { ...filters, ...$event }"
        @select="select" @jump="goTo" @decide="decide" @draft="draftOpen = true" />
      <aside v-else class="ar-panel ar-issues">
        <div class="ar-issues-empty">
          <p>暂无审核结果。</p>
          <p class="muted">{{ notice || pdfError || '请先在报告详情触发智能审核。' }}</p>
          <RouterLink class="button neutral" :to="path">前往报告详情</RouterLink>
        </div>
      </aside>
    </div>

    <footer v-if="run" class="ar-tally">
      <span>已确认 <b class="ok">{{ tally.confirmed }}</b></span>
      <span>已驳回 <b>{{ tally.dismissed }}</b></span>
      <span>待复核 <b class="pending">{{ tally.pending }}</b></span>
      <span class="ar-tally-note">判定结果逐条写入审核批次，原始 AI 产物不会被修改。</span>
    </footer>

    <Teleport to="body">
      <div v-if="draftOpen" class="ar-drawer-scrim" @click="draftOpen = false"></div>
      <aside v-if="draftOpen" class="ar-drawer" role="dialog" aria-modal="true" aria-label="补正意见草稿">
        <header>
          <div>
            <strong>补正意见草稿</strong>
            <small>自动汇总 {{ tally.confirmed }} 条已确认问题</small>
          </div>
          <button class="text-action" type="button" @click="draftOpen = false">关闭</button>
        </header>
        <textarea class="ar-drawer-text" readonly :value="draft"
          aria-label="补正意见草稿内容"></textarea>
        <div class="ar-drawer-foot">
          <span class="muted">{{ copied || '复制后可直接粘贴到报告退回意见。' }}</span>
          <button class="button primary" type="button" @click="copyDraft">
            <ClipboardCopy :size="14" aria-hidden="true" />复制意见
          </button>
        </div>
      </aside>
    </Teleport>
  </article>
</template>
