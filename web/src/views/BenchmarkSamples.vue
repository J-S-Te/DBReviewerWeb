<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Download, RefreshCw } from '@lucide/vue'
import { api, errorText, isAbort, params, responseError } from '../lib/api'
import { formatTime } from '../lib/domain'

type Sample = {
  id: string
  status: 'pending' | 'processing' | 'ready' | 'failed'
  correctionCategory: 'ai_false_positive' | 'ai_false_negative'
  ruleId: string
  ruleTitle?: string
  createdAt: string
}
const root = '/admin/benchmark-samples'
const statusLabels = { pending: '等待脱敏', processing: '正在脱敏', ready: '可导出', failed: '脱敏未完成' }
const categories = { ai_false_positive: '误报', ai_false_negative: '漏报' }
const samples = ref<Sample[]>([])
const ready = computed(() => samples.value.filter(row => row.status === 'ready'))
const cursors = ref([''])
const more = ref(false)
const loading = ref(false)
const exporting = ref(false)
const error = ref('')
const controller = new AbortController()
let timer: number | undefined

/**
 * 用途 读取样本元数据，仅在本页有任务未完成时自动更新。
 * 参数 target 为翻页后使用的游标历史，未传时刷新当前页。
 * 返回值 读取完成的异步结果，失败时保留原页。
 */
async function load(target = cursors.value) {
  if (loading.value) return
  window.clearTimeout(timer)
  loading.value = true
  error.value = ''
  try {
    const page = await api<{ items: Sample[], hasMore: boolean }>(
      root + params({ before: target.at(-1) }), { signal: controller.signal },
    )
    samples.value = page.items
    more.value = page.hasMore
    cursors.value = target
    if (!controller.signal.aborted && page.items.some(row => ['processing', 'pending'].includes(row.status))) {
      timer = window.setTimeout(() => load(), 5000)
    }
  } catch (cause) {
    if (!isAbort(cause)) error.value = errorText(cause)
  } finally {
    loading.value = false
  }
}

/**
 * 用途 仅将通过二次脱敏校验的 ZIP 交给浏览器下载，拒绝将失败响应保存为文件。
 * 参数 rows 为当前页已完成任务，也可以只选一条。
 * 返回值 请求完成的异步结果，失败原因显示在页面内。
 */
async function download(rows: Sample[]) {
  if (!rows.length || exporting.value) return
  exporting.value = true
  error.value = ''
  try {
    const query = params({ ids: rows.map(row => row.id).join(',') })
    const response = await fetch('/api/v1' + root + '/export' + query, {
      redirect: 'error', cache: 'no-store', signal: controller.signal,
    })
    if (!response.ok) throw await responseError(response)
    if (response.headers.get('content-type') !== 'application/zip') {
      error.value = '未收到有效的样本包，请刷新后重试。'
      return
    }
    const url = URL.createObjectURL(await response.blob())
    const link = document.createElement('a')
    link.href = url
    link.download = 'benchmark-samples.zip'
    link.click()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch (cause) {
    if (!isAbort(cause)) error.value = errorText(cause)
  } finally {
    exporting.value = false
  }
}

onMounted(() => load())
onUnmounted(() => {
  window.clearTimeout(timer)
  controller.abort()
})
</script>

<template>
  <section class="v2-list samples" aria-labelledby="sample-heading">
    <header class="v2-list-header">
      <h2 id="sample-heading">纠偏样本</h2>
      <div class="actions">
        <button type="button" class="button neutral" :disabled="loading" @click="load()">
          <RefreshCw :size="15" />刷新
        </button>
        <button type="button" class="button primary" :disabled="!ready.length || exporting || loading"
          @click="download(ready)">
          <Download :size="15" />{{ exporting ? '正在打包' : `导出本页 ZIP（${ready.length}）` }}
        </button>
      </div>
    </header>
    <p class="muted">仅导出脱敏后的主材料和评测断言。原图、自由文本及人工备注不会导出。</p>
    <p v-if="error" role="alert" class="error-message">{{ error }}</p>
    <p v-if="!samples.length && !error" role="status">{{ loading ? '正在读取样本…' : '暂无已标记的纠偏样本。' }}</p>
    <div v-if="samples.length" class="sample-table">
      <table>
        <thead><tr><th>标记时间</th><th>纠偏类型</th><th>审核规则</th><th>处理状态</th><th>样本包</th></tr></thead>
        <tbody>
          <tr v-for="row in samples" :key="row.id">
            <td>{{ formatTime(row.createdAt) }}</td>
            <td>{{ categories[row.correctionCategory] }}</td>
            <td>{{ row.ruleTitle || row.ruleId }}</td>
            <td><span :data-status="row.status">{{ statusLabels[row.status] }}</span></td>
            <td>
              <button v-if="row.status === 'ready'" class="text-action" type="button"
                :disabled="exporting" @click="download([row])">导出 ZIP</button>
              <span v-else-if="row.status === 'failed'" class="muted">无法安全生成完整样本</span>
              <span v-else>—</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <footer v-if="more || cursors.length > 1" class="actions">
      <button class="button neutral" :disabled="loading || cursors.length < 2"
        @click="load(cursors.slice(0, -1))">上一页</button>
      <span>第 {{ cursors.length }} 页</span>
      <button class="button neutral" :disabled="loading || !more"
        @click="load([...cursors, samples.at(-1)?.id || ''])">下一页</button>
    </footer>
  </section>
</template>

<style scoped>
.samples > p, .sample-table, .samples > footer { margin: 1rem; }
.actions { display: flex; gap: .6rem; align-items: center; flex-wrap: wrap; }
.sample-table { overflow-x: auto; }
table { width: 100%; text-align: left; border-collapse: collapse; white-space: nowrap; }
th, td { padding: .75rem; border-bottom: 1px solid #e0e8f1; }
th { background: #f4f7fb; }
[data-status="ready"] { color: #08714d; }
[data-status="failed"] { color: #b33d32; }
footer { justify-content: flex-end; }
</style>
