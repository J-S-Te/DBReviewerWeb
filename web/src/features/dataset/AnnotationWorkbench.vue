<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ClipboardCheck } from '@lucide/vue'
import { api, errorText, isAbort } from '../../lib/api'
import { annotationPath, lanes, partitions, reviewPath, root, stages, type Batch, type Stage } from './model'
import ExpertDesk from './ExpertDesk.vue'

const query = new URLSearchParams(location.hash.split('?')[1])
const stage = query.get('stage')
const lane = query.get('lane') ?? ''
const taskID = query.get('task') ?? ''
const task = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(taskID) ? taskID : ''
const filter = ref<Stage | ''>('open')
const selected = ref(query.get('batch') ?? '')
const batches = ref<Batch[]>([])
const current = computed(() => batches.value.find(b => b.id === selected.value))
const reasons = ref<Record<string, string[]>>({})
const error = ref('')
const loading = ref(true)
const controller = new AbortController()
const { signal } = controller
let revision = 0

// refresh 仅更新批次计数，保留专家正在编辑的裁决和筛选。
async function refresh(initial = false) {
  const seq = ++revision
  error.value = ''
  try {
    const [rows, options] = await Promise.all([
      api<Batch[]>(root + '/batches', { signal }),
      initial ? api<Record<string, string[]>>(root + '/reasons', { signal }) : reasons.value,
    ])
    if (seq !== revision || signal.aborted) return
    batches.value = rows.filter(b => !b.revoked)
    reasons.value = options
    if (initial && !selected.value) {
      const start = batches.value.find(b => b.external && b.kind === 'filing' && b.open)
        ?? batches.value.find(b => b.open) ?? batches.value[0]
      selected.value = start?.id ?? ''
    }
    if (initial) filter.value = stage === '' || (stage && Object.hasOwn(stages, stage))
      ? stage as Stage | '' : current.value?.open ? 'open' : ''
    if (selected.value && !current.value) error.value = '当前批次不存在或已撤回，请选择其他批次。'
  } catch (err) {
    if (!isAbort(err) && seq === revision) error.value = errorText(err)
  } finally {
    if (seq === revision) loading.value = false
  }
}
function switchBatch(event: Event) {
  const id = (event.target as HTMLSelectElement).value
  const next = batches.value.find(b => b.id === id)
  if (next) location.assign(annotationPath(id, next.open ? 'open' : ''))
}
onMounted(() => refresh(true))
onUnmounted(() => controller.abort())
</script>

<template>
  <section class="dc" aria-labelledby="annotation-title">
    <header class="dc-top">
      <div class="dc-brand"><span><ClipboardCheck :size="23" /></span>
        <div><h2 id="annotation-title">标注工作台</h2><p>报告审核与备案审核 · 专家标注</p></div>
      </div>
      <a href="/system/dataset">AI 数据中心 ↗</a>
    </header>
    <p v-if="error" class="dc-error" role="alert">{{ error }}</p>
    <p v-if="loading" class="dc-notice" role="status">正在读取标注批次…</p>
    <div v-else-if="batches.length" class="dc-actions dc-select">
      <label for="dc-batch">当前批次</label>
      <select id="dc-batch" :value="selected" @change="switchBatch">
        <option v-if="!current" value="" disabled>请选择批次</option>
        <option v-for="b in batches" :key="b.id" :value="b.id">{{ partitions[b.partition] }} · {{ b.title }} · {{ b.job.slice(0,8) }}</option>
      </select>
      <a v-if="current && !current.external && current.partition !== 'blind'" :href="reviewPath(current)" target="_blank" rel="noopener">查看业务审核 ↗</a>
    </div>
    <p v-else-if="!error" class="dc-card dc-empty">暂无有效批次，请在 AI 数据中心接入审核结果。</p>
    <ExpertDesk v-if="current" :key="current.id" :batch="current" :initial="filter"
      :initial-lane="Object.hasOwn(lanes,lane) ? lane : ''" :initial-task="task" :reasons="reasons" @changed="refresh()" />
  </section>
</template>

<style src="./center.css"></style>
