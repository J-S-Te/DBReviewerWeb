<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { api, ApiError, errorText } from '../lib/api'
import type { FilingRuleEvidence as Quote } from '../lib/domain'
import FilingCorrectionRecheckQuotes from './FilingCorrectionRecheckQuotes.vue'
import V2RouteDialog from './V2RouteDialog.vue'

const props = defineProps<{ path: string; compact?: boolean; disabled?: boolean }>()
const labels = {
  unresolved: '未解决', partial: '部分解决', introduced: '新增',
  unverified: '证据不足', resolved: '已解决',
}
const changes = { modified: '修改', added: '新增', removed: '删除' }
const modes = { ai: 'AI 复审', local: '仅本地核对', partial: '复审不完整，需人工核对' }
const progress = { queued: '排队中', running: '复审中', failed: '复审失败', succeeded: '复审完成' }
type Verdict = keyof typeof labels
interface Recheck {
  status: keyof typeof progress
  version: number
  returnVersion: number
  previousRevision: number
  revision: number
  mode?: keyof typeof modes
  canRetry?: boolean
  warnings?: string[]
  items?: {
    source: 'requirement' | 'issue'
    title: string
    status: Verdict
    reason: string
    before?: Quote[]
    after?: Quote[]
  }[]
  changes?: {
    kind: 'field' | 'paragraph'
    change: keyof typeof changes
    label: string
    before?: Quote
    after?: Quote
  }[]
}

const result = shallowRef<Recheck>()
const failure = ref('')
const busy = ref(false)
const confirming = ref(false)
const expanded = ref(!props.compact)
const showDialog = computed(() => props.compact && expanded.value)
const filter = ref<Verdict>()
const pending = computed(() => result.value?.status === 'queued' || result.value?.status === 'running')
const canRetry = computed(() => result.value?.canRetry && !pending.value)
const items = computed(() => result.value?.items ?? [])
const counts = computed(() => (Object.keys(labels) as Verdict[]).map(status => ({
  status, label: labels[status], count: items.value.filter(item => item.status === status).length,
})))
const summary = computed(() => counts.value.filter(row => row.count)
  .map(row => row.label + ' ' + row.count).join(' · '))
const visibleItems = computed(() => items.value.filter(item => !filter.value || item.status === filter.value))
const groups = computed(() => [
  { title: '字段差异', rows: result.value?.changes?.filter(row => row.kind === 'field') },
  { title: '段落差异', rows: result.value?.changes?.filter(row => row.kind === 'paragraph') },
])
let timer: ReturnType<typeof setTimeout> | undefined
let request: AbortController | undefined

/**
 * 用途 获取最近一次正式重提的复审，或按已确认的权限重新提交本轮任务。
 * 参数 authorizeText 未传表示只读，传入布尔值表示本次重试是否授权外部文字复审。
 * 返回值 请求处理任务，只有排队与运行中的任务继续轮询。
 */
async function load(authorizeText?: boolean) {
  if (busy.value) return
  const retry = authorizeText !== undefined
  if (retry && (!confirming.value || !canRetry.value || props.disabled)) return
  confirming.value = false
  clearTimeout(timer)
  busy.value = true
  failure.value = ''
  const current = new AbortController()
  request = current
  try {
    const data = await api<Recheck | { status: 'none' }>(props.path + '/correction-recheck', {
      signal: current.signal,
      ...(retry ? { method: 'POST', body: { expectedVersion: result.value?.version, authorizeText } } : {}),
    })
    if (current.signal.aborted) return
    result.value = data.status === 'none' ? undefined : data
    if (props.compact && data.status !== 'succeeded') expanded.value = false
    filter.value = undefined
    if (pending.value) timer = setTimeout(() => void load(), 3000)
  } catch (error) {
    if (current.signal.aborted) return
    failure.value = errorText(error)
    if (!retry && pending.value && (!(error instanceof ApiError) || error.status >= 500)) {
      timer = setTimeout(() => void load(), 6000)
    } else {
      result.value = undefined
      expanded.value = !props.compact
    }
  } finally {
    busy.value = false
  }
}

// 两个入口按案卷路径和办件版本重新挂载，切换后旧请求即使晚到也不能恢复证据。
onMounted(() => void load())
onBeforeUnmount(() => {
  clearTimeout(timer)
  request?.abort()
})
</script>

<template>
  <section v-if="result || failure" class="panel recheck" :class="{ compact }" aria-label="补正复审">
    <component :is="showDialog ? V2RouteDialog : 'div'"
      v-bind="showDialog ? { label: '补正复审逐项对照', width: 1024 } : {}"
      @close="expanded = false">
      <header class="row" :class="{ 'dialog-heading': showDialog }">
        <div class="row">
          <h2>补正复审</h2>
          <span v-if="result" role="status" :class="{ attention: result.status === 'failed' }">
            {{ result.status === 'succeeded' && result.mode ? modes[result.mode] : progress[result.status] }}
          </span>
          <span v-if="result" class="muted">
            最近一次重新提交 ·
            {{ result.previousRevision ? '材料第 ' + result.previousRevision + ' 版' : '上轮无材料版本记录' }}
            → 第 {{ result.revision }} 版
          </span>
          <span v-if="!expanded && summary">{{ summary }}</span>
        </div>
        <div class="row">
          <button v-if="result?.status === 'succeeded' && !showDialog" type="button" class="text-action"
            :aria-expanded="expanded" :aria-haspopup="compact ? 'dialog' : undefined"
            @click="expanded = !expanded">
            {{ expanded ? '收起对照' : '查看逐项对照' }}
          </button>
          <button type="button" class="text-action" :disabled="busy" @click="load()">刷新复审</button>
          <button v-if="canRetry" type="button" class="text-action" :disabled="busy || disabled"
            @click="confirming = true">重新复审</button>
        </div>
      </header>
      <p v-if="failure" class="form-message error-message" role="alert">{{ failure }}</p>
      <p v-if="result?.mode === 'local' && canRetry" class="muted">
        本轮仅在本地比对。如需 AI 复审，请点击“重新复审”并确认本次文字授权。
      </p>
      <p v-if="result?.status === 'failed'" class="form-message warning-message">
        本次未取得有效复审结果，请核实材料可读性和审核服务状态后重试。
      </p>
      <template v-if="result">
        <p v-for="(warning, index) in result.warnings" :key="index"
          class="form-message warning-message">{{ warning }}</p>
      </template>
      <div v-if="result?.status === 'succeeded' && expanded" class="comparison">
        <p class="muted">逐项判定仅供参考，请核对原文后再作审核决定。</p>
        <div v-if="items.length" class="segmented" role="group" aria-label="按复审判定筛选">
          <button type="button" :aria-pressed="!filter" @click="filter = undefined">
            全部 {{ items.length }}
          </button>
          <button v-for="row in counts" :key="row.status" type="button" :disabled="!row.count"
            :aria-pressed="filter === row.status" @click="filter = row.status">
            {{ row.label }} {{ row.count }}
          </button>
        </div>
        <p v-else class="attention">暂无逐项判定，请人工核对补正要求和原件。</p>
        <details v-for="(item, index) in visibleItems" :key="(filter || 'all') + index"
          :open="index === 0" class="item">
          <summary>
            <strong :class="item.status">{{ labels[item.status] }}</strong>
            <span class="muted">{{ item.source === 'requirement' ? '补正要求' : '问题' }}</span>
            {{ item.title }}
          </summary>
          <p>{{ item.reason }}</p>
          <FilingCorrectionRecheckQuotes :before="item.before" :after="item.after" />
        </details>
        <h3>材料原文差异</h3>
        <p v-if="!result.changes?.length" class="muted">暂无可展示的差异，请以原件为准。</p>
        <template v-for="group in groups" :key="group.title">
          <details v-if="group.rows?.length" class="group" :open="group.rows.length <= 3">
            <summary>{{ group.title }} · {{ group.rows.length }} 处</summary>
            <div v-for="(row, index) in group.rows" :key="index" class="change">
              <strong>{{ changes[row.change] }} · {{ row.label }}</strong>
              <FilingCorrectionRecheckQuotes :change="row.change"
                :before="row.before && [row.before]" :after="row.after && [row.after]" />
            </div>
          </details>
        </template>
      </div>
    </component>
    <V2RouteDialog v-if="confirming" label="确认重新复审" :width="500" @close="confirming = false">
      <h2>重新复审本轮补正</h2>
      <p>仅本地核对不会外发材料。选择授权后，仅本次将脱敏后的补正前后原文片段、补正要求及上轮问题发送到外部模型，
        不含图片。复审不会自动通过备案。</p>
      <div class="form-actions">
        <button type="button" class="button neutral" @click="confirming = false">取消</button>
        <button type="button" class="button neutral" :disabled="busy || disabled"
          @click="load(false)">仅本地重试</button>
        <button type="button" class="button primary" :disabled="busy || disabled"
          @click="load(true)">授权本次 AI 复审</button>
      </div>
    </V2RouteDialog>
  </section>
</template>

<style scoped>
.recheck { margin-block: .8rem; padding: .9rem 1.1rem; overflow-wrap: anywhere; }
.recheck.compact { margin-block: .45rem 0; padding: .45rem .8rem; max-height: 22dvh; overflow: auto; }
.row { display: flex; gap: .4rem 1rem; flex-wrap: wrap; align-items: center; }
header { justify-content: space-between; }
.dialog-heading { margin-right: 2rem; }
.comparison { display: grid; gap: .65rem; margin-top: .6rem; grid-template-columns: minmax(0, 1fr); }
.segmented { flex-wrap: wrap; justify-self: start; }
.segmented button:disabled { opacity: .65; }
summary { cursor: pointer; padding-block: .35rem; font-weight: 600; }
summary strong { display: inline-block; padding: .1rem .5rem; margin-right: .5rem;
  color: var(--c-purple); background: var(--c-purple-bg); border-radius: 5px; }
summary .muted { margin-right: .45rem; font-weight: 400; }
.resolved { color: var(--c-teal); background: var(--c-teal-50); }
.unresolved, .introduced { color: var(--c-danger); background: var(--c-danger-bg); }
.partial { color: #80500b; background: var(--c-warn-bg); }
.attention { color: var(--c-danger); }
.item, .group { border-top: 1px solid var(--line); }
.item p { white-space: pre-wrap; }
h3 { font-size: 1rem; margin-top: .4rem; }
.change { padding-block: .5rem; }
.group > summary { color: var(--primary); }
</style>
