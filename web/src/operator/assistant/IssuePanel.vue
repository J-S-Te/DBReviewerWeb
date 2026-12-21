<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { BookOpenText, ChevronRight, RefreshCw } from '@lucide/vue'
import type { Batch } from './batch'
import type { Guide } from './fields'
import { inspectTask } from './taskIssues'
import { distinctIssues, issueTopics, type TaskIssue } from './closure'
import { loadTopics, repairOptions, type Recommendation, type TopicIndex } from './proactive'

const props = defineProps<{
  batch: Batch
  guides: Guide[]
  unit: string
  taskId: string
  revision: number
  resourceVersion: string
  fingerprint: string
  saved: boolean
  supplemental: TaskIssue[]
}>()
const emit = defineEmits<{
  select: [row: TaskIssue, action: 'locate' | 'portal' | 'deepcheck' | 'repair']
  read: [topic: Recommendation, fieldId?: string]
}>()
const index = computed(() => new Map(props.guides.map(item => [item.fieldId, item])))
const directory = shallowRef<TopicIndex>()
const report = shallowRef<Awaited<ReturnType<typeof inspectTask>>>()
const progress = ref(0)
const attempt = ref(0)
const failed = ref(false)
const selected = ref(-1)
const origin = ref('')
const limit = ref(10)
const rows = computed(() => distinctIssues([...(report.value?.rows ?? []), ...props.supplemental]))
const scoped = computed(() => rows.value.filter(row => selected.value < 0 || row.objectIndex === selected.value))
const groups = computed(() => [...new Set(scoped.value.map(row => row.origin))])
const filtered = computed(() => scoped.value.filter(row => !origin.value || origin.value === row.origin))
const visible = computed(() => filtered.value.slice(0, limit.value).map(row => {
  const object = props.batch.objects[row.objectIndex]!
  const values = { ...props.batch.shared.values, ...object.values,
    ...(row.slot !== undefined ? object.sheets[row.slot]?.values : {}) }
  const topics = issueTopics(directory.value?.items ?? [], [row.fieldId ?? '', ...row.related ?? []], values, index.value, row.message)
  const canRepair = !!(row.alert && topics.length && props.saved &&
    repairOptions(row.alert, values, index.value, props.batch.objects.length).length)
  return { row, topics, canRepair }
}))
watch(selected, () => { origin.value = '' })
watch([selected, origin], () => { limit.value = 10 })

watch([attempt, () => props.taskId, () => props.revision, () => props.resourceVersion,
  () => props.unit, () => props.saved, () => props.fingerprint], async (_, _old, cleanup) => {
  const controller = new AbortController()
  const signal = controller.signal
  cleanup(() => controller.abort())
  report.value = undefined
  directory.value = undefined
  progress.value = 0
  failed.value = false
  origin.value = ''
  limit.value = 10
  if (!props.taskId || !props.unit) return
  const knowledge = loadTopics(props.resourceVersion, signal).catch(() => undefined)
  try {
    const data = await inspectTask({ ...props, signal }, count => { progress.value = count })
    const catalog = await knowledge
    if (signal.aborted) return
    directory.value = catalog
    report.value = data
  } catch {
    if (!signal.aborted) failed.value = true
  }
}, { immediate: true })

/**
 * 用途 查阅当前目录中匹配的已发布问法，不发送公开退回原文或业务值。
 * 参数 key 为当前页面选中的主题键，fieldId 为问题所在栏位。
 * 返回值 无，目录失效时不打开问答。
 */
function read(key: string, fieldId?: string) {
  const catalog = directory.value
  const item = catalog?.items.find(topic => topic.key === key)
  if (item && catalog?.knowledgeReleaseId) {
    emit('read', { ...item, release: catalog.knowledgeReleaseId, catalog: catalog.catalogVersion }, fieldId)
  }
}
</script>

<template>
  <section class="issues" aria-label="任务问题清单">
    <header>
      <div><h3>统一问题清单</h3>
        <p>检查本批 {{ batch.objects.length }} 个定级对象及已填表六。仅供自查，不代替审核决定。</p>
      </div>
      <button type="button" class="button neutral" @click="attempt++"><RefreshCw :size="15" />重新检查</button>
    </header>
    <p v-if="!taskId || !unit" role="status">请先载入本单位可编辑的平台任务。</p>
    <p v-else-if="failed" role="alert">未能完成检查，请重试或使用原有预检入口。</p>
    <p v-else-if="!report" role="status">正在检查对象 {{ progress }} / {{ batch.objects.length }}…</p>
    <template v-else>
      <div class="summary" role="status">
        <strong>{{ saved ? '平台第 ' + revision + ' 版' : '当前编辑稿' }} · {{ rows.length }} 项待核对</strong>
        <p v-if="rows[0]">建议先处理对象 {{ rows[0].objectIndex + 1 }} 的{{ rows[0].category }}事项。</p>
        <p v-else>本次检查范围内暂无提醒，仍需检查最终送审件。</p>
        <p>按对象和来源分别列示。仅合并同版深度自查与本页有效的跨材料疑点，不自动调用模型。</p>
      </div>
      <p v-if="!directory?.items.length" class="warning">没有可核实的知识目录，可继续定位和手工整改。</p>
      <details v-if="report.warnings.length" class="warning">
        <summary>查看未核实范围（{{ report.warnings.length }}） · {{ report.warnings[0] }}</summary>
        <p v-for="(note, n) of report.warnings.slice(1)" :key="n">{{ note }}</p>
      </details>
      <div class="filters">
        <select v-model="selected" aria-label="按定级对象筛选">
          <option :value="-1">全部对象</option>
          <option v-for="(item, i) in batch.objects" :key="i" :value="i">
            {{ i + 1 }} · {{ item.values.form_t2_01_system_name || item.values.report_title_name || '未命名对象' }}
          </option>
        </select>
        <button v-for="name in ['', ...groups]" :key="name" type="button"
          :aria-pressed="origin === name" @click="origin = name">
          {{ name || '全部来源' }} {{ scoped.filter(item => !name || item.origin === name).length }}
        </button>
      </div>
      <p v-if="!filtered.length">当前范围没有可列出的事项。</p>
      <article v-for="({row, topics, canRepair}, i) in visible" :key="i">
        <div class="meta">
          <strong>{{ row.origin }}</strong>
          <span>对象 {{ row.objectIndex + 1 }}</span>
          <span v-if="row.slot !== undefined && row.fieldId?.startsWith('form_t6_')">表六第 {{ row.slot + 1 }} 张</span>
          <span v-if="row.focus">退回版本 {{ row.focus.returnVersion }} · 第 {{ row.focus.itemIndex + 1 }} 项</span>
          <span v-if="row.fieldId">{{ index.get(row.fieldId)?.section }}</span>
          <b>{{ row.category }}</b>
        </div>
        <p>{{ row.message }}</p>
        <blockquote v-for="(quote,n) in row.evidence" :key="n">{{ quote }}</blockquote>
        <div class="actions">
          <button v-if="row.focus" type="button" @click="emit('select', row, 'portal')">逐项补正与答复</button>
          <button v-if="row.fieldId && !(row.slot === undefined && row.fieldId.startsWith('form_t6_'))"
            type="button" @click="emit('select', row, 'locate')">定位修改 <ChevronRight :size="15" /></button>
          <button v-if="canRepair" type="button" @click="emit('select', row, 'repair')">选择整改值</button>
          <button v-if="row.origin === '深度自查' || row.origin === '检查缺口'" type="button"
            @click="emit('select', row, 'deepcheck')">查看深度自查</button>
          <button v-for="topic of topics.slice(0, 2)" :key="topic.key" type="button" @click="read(topic.key, row.fieldId)">
            <BookOpenText :size="15" />{{ topic.title }}
          </button>
        </div>
      </article>
      <button v-if="filtered.length > limit" class="button neutral" type="button"
        @click="limit += 10">查看更多（剩余 {{ filtered.length - limit }} 项）</button>
    </template>
  </section>
</template>

<style scoped>
.issues { display:grid; gap:14px; grid-template-columns:minmax(0,1fr); overflow-wrap:anywhere; color:#173b39; }
header,.meta,.actions,.filters { display:flex; gap:10px; flex-wrap:wrap; align-items:center; }
header { justify-content:space-between; }
h3,p { margin:0; }
p { font-size:14px; line-height:1.7; }
header p,.meta { font-size:13px; color:#526968; }
.summary,.warning,article { border-radius:10px; padding:14px 16px; }
.summary { background:#edf8f5; }
.warning,b { color:#86450b; }
.warning { background:#fff7e9; font-size:14px; }
summary,button { cursor:pointer; }
article { border:1px solid #d9e5e3; display:grid; gap:8px; }
.meta strong,.actions button { color:#106557; }
.actions button,.filters button,select { display:inline-flex; align-items:center; gap:6px; max-width:100%; text-align:left;
  border:1px solid #cee1dd; padding:6px 10px; border-radius:7px; background:white; font:inherit; font-size:14px; }
.filters button[aria-pressed=true] { background:#11685c; color:white; }
blockquote { font-size:14px; border-left:3px solid #6fa8a0; padding-left:10px; margin:0; }
</style>
