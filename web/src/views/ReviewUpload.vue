<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowLeft, ExternalLink, FileText, RefreshCw, Search, Upload, X } from '@lucide/vue'
import { api, errorText, isAbort, params } from '../lib/api'
import type { Attachment } from '../lib/domain'
import { runLabels, type UploadedReportSummary } from '../lib/reportAiReview'
import { reportImportMaxSize } from '../lib/reportImport'
import { session } from '../lib/session'
import { createRequestId } from '../lib/requestId'

const router = useRouter()
const selected = ref<File>()
const dragging = ref(false)
const busy = ref(false)
const error = ref('')
const uploadLoaded = ref(0)
const uploadTotal = ref(0)
const uploadPercent = computed(() =>
  uploadTotal.value > 0 ? Math.min(100, Math.round(uploadLoaded.value / uploadTotal.value * 100)) : 0)
const verifyingUpload = computed(() => busy.value && uploadTotal.value > 0 && uploadLoaded.value >= uploadTotal.value)
const history = ref<UploadedReportSummary[]>([])
const nextCursor = ref('')
const historyLoading = ref(false)
const historyError = ref('')
const filterKeyword = ref('')
const filterStatus = ref('')
const activeKeyword = ref('')
const activeStatus = ref('')
const hasActiveFilter = computed(() => Boolean(activeKeyword.value || activeStatus.value))

const statusFilterOptions = [
  ['NEW', '未审核'],
  ['QUEUED', '排队中'],
  ['PARSING', '解析中'],
  ['REVIEWING', '审核中'],
  ['VALIDATING', '结果校验中'],
  ['COMPLETED', '审核完成'],
  ['FAILED', '审核失败'],
  ['CANCELLED', '已取消'],
  ['INTERRUPTED', '已中断'],
] as const

let requestId = ''
let uploadRequest: AbortController | undefined
let historyRequest: AbortController | undefined

function formatBytes(size: number) {
  if (!Number.isSafeInteger(size) || size < 0) return '—'
  if (size >= 1048576) return (size / 1048576).toFixed(1) + ' MiB'
  if (size >= 1024) return (size / 1024).toFixed(1) + ' KiB'
  return size + ' B'
}

function formatRecordTime(value: string) {
  const date = new Date(value)
  return value && Number.isFinite(date.valueOf())
    ? date.toLocaleString('zh-CN', { hour12: false, timeZone: 'Asia/Shanghai' })
    : '—'
}

function isCompleted(status?: string) {
  return status === 'COMPLETED' || status === 'COMPLETED_WITH_GAPS'
}

function itemIssueTotal(item: UploadedReportSummary) {
  return (item.p0Count ?? 0) + (item.p1Count ?? 0) + (item.p2Count ?? 0) + (item.reviewQueueCount ?? 0)
}

function selectFile(file: File | undefined, input?: HTMLInputElement) {
  selected.value = undefined
  error.value = ''
  uploadLoaded.value = 0
  uploadTotal.value = 0
  if (!file) return
  if (!/\.pdf$/i.test(file.name) || file.size < 1 || file.size > reportImportMaxSize) {
    error.value = '请选择非空且不超过 200 MiB 的 PDF。'
    if (input) input.value = ''
    return
  }
  selected.value = file
  requestId = createRequestId()
}

/** 选择新文件时建立独立请求身份，同一文件的重试沿用该身份。 */
function choose(event: Event) {
  const input = event.target as HTMLInputElement
  selectFile(input.files?.[0], input)
}

function handleDrop(event: DragEvent) {
  dragging.value = false
  if (busy.value) return
  selectFile(event.dataTransfer?.files?.[0])
}

/**
 * 用途 按服务端授权范围和当前筛选条件读取独立报告。
 * 参数 cursor 为空时刷新首页，否则读取更早的上传记录。
 * 返回值 请求完成后更新列表和下一页游标，失败时显示错误。
 */
async function loadHistory(cursor = '') {
  historyRequest?.abort()
  const current = new AbortController()
  historyRequest = current
  historyLoading.value = true
  historyError.value = ''
  try {
    const response = await api<{ items: UploadedReportSummary[]; nextCursor?: string }>(
      '/ai-review/uploads' + params({
        q: activeKeyword.value || undefined,
        status: activeStatus.value || undefined,
        cursor: cursor || undefined,
      }),
      { signal: current.signal },
    )
    if (current.signal.aborted) return
    history.value = cursor ? history.value.concat(response.items) : response.items
    nextCursor.value = response.nextCursor || ''
  } catch (failure) {
    if (!current.signal.aborted && !isAbort(failure)) historyError.value = errorText(failure)
  } finally {
    if (!current.signal.aborted) historyLoading.value = false
  }
}

function applyHistoryFilter() {
  activeKeyword.value = filterKeyword.value.trim()
  activeStatus.value = filterStatus.value
  void loadHistory()
}

function resetHistoryFilter() {
  filterKeyword.value = ''
  filterStatus.value = ''
  activeKeyword.value = ''
  activeStatus.value = ''
  void loadHistory()
}

function cancelUpload() {
  uploadRequest?.abort()
}

/** 保存独立原件并报告字节级上传进度，成功后使用服务器返回的标识直接打开审阅。 */
async function upload() {
  if (busy.value || !selected.value) return
  const current = new AbortController()
  uploadRequest = current
  const body = new FormData()
  body.append('file', selected.value)
  busy.value = true
  error.value = ''
  uploadLoaded.value = 0
  uploadTotal.value = selected.value.size
  try {
    const material = await api<Attachment>('/ai-review/uploads' + params({ requestId }), {
      method: 'POST',
      body,
      signal: current.signal,
      onUploadProgress(loaded, total) {
        uploadLoaded.value = loaded
        uploadTotal.value = total
      },
    })
    if (current.signal.aborted) return
    if (material?.kind !== 'report_file' || typeof material.id !== 'string' || !material.id) {
      error.value = '未取得报告的审阅地址，请重试。'
      return
    }
    await router.replace('/reports/review-upload/' + encodeURIComponent(material.id) + '/ai-review')
  } catch (failure) {
    if (isAbort(failure)) error.value = '已取消本次上传，可随时重新上传。'
    else error.value = errorText(failure)
  } finally {
    busy.value = false
  }
}

onMounted(() => void loadHistory())
onBeforeUnmount(() => {
  uploadRequest?.abort()
  historyRequest?.abort()
})
</script>

<template>
  <main class="review-upload">
    <a class="back-link" href="/review/#reports"><ArrowLeft :size="16" aria-hidden="true" />返回报告审核</a>
    <form class="upload-panel" aria-labelledby="upload-title" @submit.prevent="upload">
      <h1 id="upload-title">上传审核报告</h1>
      <div class="drop-zone" :class="{ dragging }"
        @dragover.prevent="dragging = !busy" @dragleave.prevent="dragging = false" @drop.prevent="handleDrop">
        <label class="drop-label" for="review-pdf">
          <Upload :size="20" aria-hidden="true" />
          <span>拖拽报告 PDF 到此处，或点击选择文件</span>
        </label>
        <input id="review-pdf" type="file" accept=".pdf,application/pdf" aria-describedby="review-pdf-help"
          :disabled="busy" @change="choose" />
        <p v-if="selected" class="selected-file">
          <FileText :size="15" aria-hidden="true" />
          <strong>{{ selected.name }}</strong>
          <span>{{ formatBytes(selected.size) }}</span>
        </p>
      </div>
      <p id="review-pdf-help">单份 PDF，最大 200 MiB。上传后自动进入智能对照审阅。
        {{ session?.roleCode === 'ROLE_SYS_ADMIN' ? '管理员上传的报告仅系统管理员可见。'
          : '原件及审核结果按上传时的辖区共享，所属市级监管员和系统管理员也可查看。' }}</p>
      <div v-if="busy" class="upload-progress" role="status" aria-live="polite">
        <div class="upload-progress-head">
          <span>{{ verifyingUpload ? '上传已完成，正在校验 PDF 原件与摘要…' : `正在上传原件 ${uploadPercent}%` }}</span>
          <span v-if="uploadTotal > 0">{{ formatBytes(Math.min(uploadLoaded, uploadTotal)) }} / {{ formatBytes(uploadTotal) }}</span>
        </div>
        <progress :value="verifyingUpload ? undefined : uploadPercent" max="100" aria-label="PDF 上传进度" />
      </div>
      <p v-if="error" class="upload-error" role="alert">{{ error }}</p>
      <div class="upload-actions">
        <button class="button primary" type="submit" :disabled="!selected || busy">
          <Upload :size="16" aria-hidden="true" />{{ busy ? (verifyingUpload ? '正在校验…' : `上传中 ${uploadPercent}%`) : '上传并打开审阅' }}
        </button>
        <button v-if="busy" type="button" class="button neutral" @click="cancelUpload">
          <X :size="15" aria-hidden="true" />取消上传
        </button>
      </div>
    </form>

    <section class="upload-history" aria-labelledby="upload-history-title">
      <header class="history-head">
        <div>
          <h2 id="upload-history-title">独立上传记录</h2>
          <p>{{ session?.roleCode === 'ROLE_SYS_ADMIN' ? '显示所有上传报告，包含未分配辖区的历史记录。'
            : '显示当前辖区内的上传报告，按上传时间倒序排列。' }}</p>
        </div>
        <button type="button" class="button neutral small" :disabled="historyLoading" @click="loadHistory()">
          <RefreshCw :size="14" aria-hidden="true" />刷新
        </button>
      </header>
      <form class="history-filters" @submit.prevent="applyHistoryFilter">
        <div class="history-search">
          <Search :size="14" aria-hidden="true" />
          <input v-model="filterKeyword" type="search" maxlength="120" placeholder="按报告文件名搜索…" aria-label="搜索报告文件名" />
        </div>
        <select v-model="filterStatus" aria-label="按审核状态筛选">
          <option value="">全部状态</option>
          <option v-for="[code, label] in statusFilterOptions" :key="code" :value="code">{{ label }}</option>
        </select>
        <button type="submit" class="button primary small" :disabled="historyLoading">查询</button>
        <button v-if="hasActiveFilter || filterKeyword || filterStatus" type="button" class="button neutral small"
          :disabled="historyLoading" @click="resetHistoryFilter">重置</button>
      </form>
      <p v-if="historyLoading && !history.length" class="history-state" role="status">正在读取历史上传记录…</p>
      <p v-else-if="historyError" class="upload-error" role="alert">{{ historyError }}</p>
      <div v-else-if="!history.length" class="history-state">
        <p>{{ hasActiveFilter ? '没有符合当前筛选条件的上传记录。' : '暂无独立上传记录。' }}</p>
        <button v-if="hasActiveFilter" type="button" class="button neutral small" @click="resetHistoryFilter">清空筛选</button>
      </div>
      <ul v-else class="history-list">
        <li v-for="item in history" :key="item.id" class="history-item">
          <div class="history-meta">
            <strong>{{ item.fileName }}</strong>
            <span>{{ item.areaName || '未分配辖区' }} · {{ item.uploaderName }}</span>
            <span>{{ formatBytes(item.size) }} · 上传于 {{ formatRecordTime(item.uploadedAt) }}</span>
            <span v-if="item.latestRunStatus === 'FAILED' && item.latestRunAt" class="history-failed-at">
              失败批次提交于 {{ formatRecordTime(item.latestRunAt) }}
            </span>
            <div v-if="isCompleted(item.latestRunStatus) && item.p0Count !== undefined" class="history-summary">
              <span v-if="(item.p0Count ?? 0) > 0" class="sum-pill p0">P0 {{ item.p0Count }}</span>
              <span v-if="(item.p1Count ?? 0) > 0" class="sum-pill p1">P1 {{ item.p1Count }}</span>
              <span v-if="(item.p2Count ?? 0) > 0" class="sum-pill p2">P2 {{ item.p2Count }}</span>
              <span v-if="(item.reviewQueueCount ?? 0) > 0" class="sum-pill rq">待核实 {{ item.reviewQueueCount }}</span>
              <span v-if="itemIssueTotal(item) === 0" class="sum-pill ok">无正式问题</span>
              <span v-if="itemIssueTotal(item) > 0 && item.reviewedCount !== undefined" class="sum-progress">
                已复核 {{ Math.min(item.reviewedCount, itemIssueTotal(item)) }} / {{ itemIssueTotal(item) }}
              </span>
            </div>
          </div>
          <div class="history-actions">
            <span class="history-status" :data-status="item.latestRunStatus || 'NONE'">
              {{ item.latestRunStatus ? (runLabels[item.latestRunStatus] ?? item.latestRunStatus) : '未审核' }}
            </span>
            <RouterLink class="button neutral small" :to="'/reports/review-upload/' + encodeURIComponent(item.id) + '/ai-review'">
              打开审阅
            </RouterLink>
            <a class="button neutral small" :href="'/api/v1/ai-review/uploads/' + encodeURIComponent(item.id) + '/pdf'"
              target="_blank" rel="noopener" title="在新标签页查看 PDF 原件">
              原件<ExternalLink :size="12" aria-hidden="true" />
            </a>
          </div>
        </li>
      </ul>
      <button v-if="nextCursor && !historyError" type="button" class="button neutral small"
        :disabled="historyLoading" @click="loadHistory(nextCursor)">
        {{ historyLoading ? '正在读取…' : '加载更早的报告' }}
      </button>
    </section>
  </main>
</template>

<style scoped>
.review-upload { max-width: 820px; margin: 0 auto; padding: 24px 20px 40px; display: grid; gap: 18px; }
.back-link { display: inline-flex; align-items: center; gap: 6px; width: fit-content; color: #52647a; text-decoration: none; font-size: 14px; }
.back-link:hover { color: var(--c-primary, #185fa5); }
.upload-panel, .upload-history { display: grid; gap: 12px; padding: clamp(18px, 3vw, 28px); border: 1px solid #dce4ee; border-radius: 12px; background: #fff; }
.upload-panel h1 { margin: 0; font-size: 22px; color: #1f334b; }
.drop-zone { display: grid; gap: 10px; padding: 16px; border: 1.5px dashed #b9cbe0; border-radius: 10px; background: #f8fbff; transition: border-color .15s, background .15s; }
.drop-zone.dragging { border-color: var(--c-primary, #185fa5); background: #ebf4fc; }
.drop-label { display: inline-flex; align-items: center; gap: 8px; font-weight: 650; color: #1f334b; cursor: pointer; }
.drop-zone input { width: 100%; box-sizing: border-box; padding: 10px; border: 1px solid #cdd9e6; border-radius: 8px; background: #fff; }
.selected-file { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 10px; margin: 0; padding: 8px 10px; border-radius: 7px; background: #eaf3fc; color: #164878; font-size: 13px; }
.selected-file strong { overflow-wrap: anywhere; }
.upload-panel p { margin: 0; color: #52647a; font-size: 13px; }
.upload-progress { display: grid; gap: 6px; padding: 10px 12px; border: 1px solid #cfe0f2; border-radius: 8px; background: #f4f9fe; }
.upload-progress-head { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 6px; font-size: 12.5px; color: #164878; font-variant-numeric: tabular-nums; }
.upload-progress progress { width: 100%; height: 7px; accent-color: var(--c-primary, #185fa5); }
.upload-error { margin: 0; color: #a32929; font-size: 13px; }
.upload-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; margin-top: 4px; }
.history-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; }
.history-head h2 { margin: 0; font-size: 17px; color: #1f334b; }
.history-head p { margin: 4px 0 0; color: #52647a; font-size: 13px; }
.history-filters { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.history-search { display: flex; flex: 1 1 200px; min-width: 0; align-items: center; gap: 7px; padding: 0 10px; border: 1px solid #cdd9e6; border-radius: 7px; background: #fff; color: #52647a; }
.history-search input { flex: 1; min-width: 0; min-height: 34px; border: 0; background: transparent; color: #1f334b; font: inherit; font-size: 13px; outline: none; }
.history-filters select { min-height: 36px; padding: 4px 8px; border: 1px solid #cdd9e6; border-radius: 7px; background: #fff; color: #1f334b; font: inherit; font-size: 13px; }
.history-state { display: grid; justify-items: center; gap: 8px; margin: 0; padding: 14px 0; color: #52647a; font-size: 13px; text-align: center; }
.history-state p { margin: 0; }
.history-list { display: grid; gap: 0; margin: 0; padding: 0; list-style: none; border-top: 1px solid #e9eef4; }
.history-item { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 10px 16px; padding: 12px 0; border-bottom: 1px solid #e9eef4; }
.history-meta { display: grid; gap: 3px; min-width: 0; flex: 1 1 280px; }
.history-meta strong { font-size: 14px; color: #1f334b; overflow-wrap: anywhere; }
.history-meta > span { overflow-wrap: anywhere; font-size: 12px; color: #52647a; font-variant-numeric: tabular-nums; }
.history-failed-at { color: #9a2825 !important; }
.history-summary { display: flex; flex-wrap: wrap; align-items: center; gap: 5px; margin-top: 3px; }
.sum-pill { display: inline-flex; align-items: center; padding: 1px 6px; border-radius: 4px; font-size: 11px; font-weight: 600; font-variant-numeric: tabular-nums; }
.sum-pill.p0 { background: #fdecec; color: #a12622; }
.sum-pill.p1 { background: #fff4e5; color: #9c520d; }
.sum-pill.p2 { background: #eaf3fd; color: #19548f; }
.sum-pill.rq { background: #f0f3f7; color: #4b6077; }
.sum-pill.ok { background: #e7f4ec; color: #216947; }
.sum-progress { font-size: 11.5px; color: #52647a; font-variant-numeric: tabular-nums; }
.history-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; flex: none; }
.history-status { display: inline-flex; align-items: center; padding: 2px 9px; border-radius: 999px; background: #eef3f8; color: #4d6278; font-size: 12px; font-weight: 600; }
.history-status:is([data-status="COMPLETED"], [data-status="COMPLETED_WITH_GAPS"]) { background: #e7f4ec; color: #256140; }
.history-status:is([data-status="QUEUED"], [data-status="PARSING"], [data-status="REVIEWING"], [data-status="VALIDATING"]) { background: #e6f1fb; color: #18568f; }
.history-status:is([data-status="FAILED"], [data-status="INTERRUPTED"]) { background: #fbe9e8; color: #9a2825; }
</style>
