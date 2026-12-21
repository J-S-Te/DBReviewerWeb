<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { BookOpenText, ChevronDown, ListChecks } from '@lucide/vue'
import { type LiveReview, verifyRepair } from './closure'
import { reviewPages, type NumberedPage } from './batch'
import { proofIDs, type Guide, type Values } from './fields'
import type { PlatformCheckTarget } from './platformChecks'
import {
  collectAlerts, loadTopics, matchTopics, repairOptions,
  type Alert, type Recommendation, type Repair, type Topic, type TopicIndex,
} from './proactive'

const props = defineProps<{
  guides: Map<string, Guide>
  pages: NumberedPage[]
  fieldId?: string
  values: Values
  target: PlatformCheckTarget
  objectCount: number
  blocked: boolean
}>()
const emit = defineEmits<{
  locate: [fieldId: string, issue: Alert]
  read: [topic: Recommendation]
  confirm: [repair: Repair, target: PlatformCheckTarget]
}>()
const opened = ref(false)
const paused = ref(false)
const root = ref<HTMLElement>()
const requested = shallowRef<Alert>()
const confirmed = shallowRef<Repair>()
const recheckStatus = ref('')

/**
 * 用途 从统一清单展开最新可复查的名称选项，必须再次选择并确认。
 * 参数 issue 为原清单对应的规则提示。
 * 返回值 无，不复用清单中的填写值或旧预览。
 */
function showRepair(issue: Alert) {
  opened.value = true
  requested.value = issue
  if (paused.value) toggle()
  retry.value++
  root.value?.scrollIntoView({ block: 'center' })
}

/**
 * 用途 保存成功后启动新一轮规则核对，旧检查不得用来证明整改结果。
 * 参数 plan 为刚经用户确认同步的名称方案。
 * 返回值 无，核对失败或范围变化时显示待核实。
 */
function recheck(plan: Repair) {
  confirmed.value = plan
  requested.value = undefined
  retry.value++
}

const review = shallowRef<LiveReview>()
const retry = ref(0)
const limit = ref(4)
const checking = ref(false)
const error = ref('')
const knowledgeError = ref(false)
const directory = shallowRef<TopicIndex>()
defineExpose({ showRepair, recheck, review, directory })
const issues = shallowRef<Alert[]>([])
const preview = shallowRef<{
  issue: Alert
  plan: Repair
  target: PlatformCheckTarget
  basis: Recommendation
}>()
const verifying = ref(false)
const previewError = ref('')
const field = computed(() => props.fieldId ?? '')
const current = computed(() =>
  matchTopics(directory.value?.items ?? [], [field.value], props.values, props.guides))
const selectedKind = ref('')
const kinds = computed(() => [...new Set(issues.value.map(item => item.kind))])
const shown = computed(() => issues.value.filter(item => !selectedKind.value || selectedKind.value === item.kind))
const head = computed(() => issues.value[0])
const summary = computed(() => {
  if (paused.value) return '已暂停，仍可正常填报'
  if (error.value) return error.value
  if (checking.value) return '正在核对当前对象…'
  if (!head.value) return '暂未发现触发提醒的事项，送审前请完整预检'
  return issues.value.length + ' 项提醒 · ' + section(head.value.fieldId)
})
let topicsRequest: AbortController | undefined
let confirmedRequest: AbortController | undefined
let lastLoad = 0

/**
 * 用途 读取生效版标题与问法，刷新失败时立即丢弃过期依据。
 * 参数 无。
 * 返回值 无，只更新当前任务的目录状态。
 */
async function refreshTopics() {
  topicsRequest?.abort()
  const request = new AbortController()
  topicsRequest = request
  lastLoad = Date.now()
  knowledgeError.value = false
  try {
    const data = await loadTopics(props.target.resourceVersion, request.signal)
    if (!request.signal.aborted) directory.value = data
  } catch {
    if (request.signal.aborted) return
    directory.value = undefined
    knowledgeError.value = true
  }
}

/**
 * 用途 重新进入页面后检查是否已发布新版，后台页面不轮询。
 * 参数 无。
 * 返回值 无。
 */
function resume() {
  if (!paused.value && Date.now() - lastLoad > 60000) void refreshTopics()
}

onMounted(() => {
  void refreshTopics()
  window.addEventListener('focus', resume)
})
onScopeDispose(() => {
  window.removeEventListener('focus', resume)
  topicsRequest?.abort()
  confirmedRequest?.abort()
})

/**
 * 用途 撤销旧的用户选择和仍在等待的目录核对。
 * 参数 无。
 * 返回值 无，不影响草稿及已发出的平台事实确认。
 */
function cancelPreview() {
  confirmedRequest?.abort()
  verifying.value = false
  preview.value = undefined
  previewError.value = ''
}

watch(() => directory.value?.knowledgeReleaseId, (release) => {
  if (preview.value && preview.value.basis.release !== release) {
    cancelPreview()
    previewError.value = '参考知识已变化，请重新查看。'
  }
})
watch([() => props.target.revision, () => props.blocked, opened, selectedKind], cancelPreview)
watch([() => props.pages, paused, retry], ([pages], _old, cleanup) => {
  cancelPreview()
  issues.value = []
  error.value = ''
  selectedKind.value = ''
  limit.value = 4
  checking.value = false
  recheckStatus.value = ''
  review.value = { pages, paused: paused.value }
  if (paused.value || !pages.length) return
  const request = new AbortController()
  checking.value = true
  const timer = setTimeout(async () => {
    try {
      const result = await reviewPages(pages, props.guides, request.signal)
      if (request.signal.aborted) return
      const alerts = collectAlerts(result.issues, pages, props.guides)
      const wanted = requested.value
      if (wanted) {
        const index = alerts.findIndex(a => a.fieldId === wanted.fieldId && a.slot === wanted.slot &&
          a.code === wanted.code && a.message === wanted.message)
        if (index >= 0) alerts.unshift(...alerts.splice(index, 1))
        else recheckStatus.value = '原问题状态已变化，请以本次检查为准。'
        requested.value = undefined
      }
      issues.value = alerts
      review.value = { pages, issues: result.issues }
      if (confirmed.value) {
        recheckStatus.value = '名称同步 · ' +
          verifyRepair(confirmed.value, pages[0]!.values, props.guides, result.issues)
        confirmed.value = undefined
      }
    } catch {
      if (request.signal.aborted) return
      review.value = { pages, failed: true }
      error.value = confirmed.value
        ? '已保存修改，未完成复查，请重试' : '自动核对暂不可用，请重试或手动预检'
    } finally {
      if (!request.signal.aborted) checking.value = false
    }
  }, 750)
  cleanup(() => {
    request.abort()
    clearTimeout(timer)
  })
}, { immediate: true })

/**
 * 用途 显示指引中登记的定位文字。
 * 参数 id 为当前字段编号。
 * 返回值 字段标题。
 */
function section(id: string) {
  return props.guides.get(id)?.section ?? '关联栏'
}

/**
 * 用途 只显示当前问题对应那张表的字段摘要，证明图片不展示编码。
 * 参数 item 是预检问题，id 是相关栏目。
 * 返回值 用于区分左右两侧的简短当前值。
 */
function excerpt(item: Alert, id: string) {
  const page = props.pages[id.startsWith('form_t6_') ? item.sheetIndex ?? 0 : 0]
  const value = page?.values[id]?.trim()
  if (!value) return '未填'
  if (proofIDs.includes(id)) return '请核实附件'
  return value.length > 60 ? value.slice(0, 60) + '…' : value
}

/**
 * 用途 为一个问题匹配原文入口，不使用其他张次的值。
 * 参数 item 是当前问题。
 * 返回值 最相关的已发布主题。
 */
function topicFor(item: Alert) {
  const ids = [item.fieldId, ...item.relatedFieldIds ?? []]
  const page = props.pages[item.sheetIndex ?? 0]
  if (!page) return
  return matchTopics(directory.value?.items ?? [], ids, page.values, props.guides)[0]
}

/**
 * 用途 用户点击后才按审核过的公开问法查阅知识，草稿内容不拼入问题。
 * 参数 topic 为选中的索引项。
 * 返回值 无，目录已过期时不打开。
 */
function read(topic?: Topic) {
  const index = directory.value
  if (topic && index?.knowledgeReleaseId && index.items.includes(topic)) {
    emit('read', { ...topic, release: index.knowledgeReleaseId, catalog: index.catalogVersion })
  }
}

/**
 * 用途 只为存在可核验依据的提示提供名称同步预览。
 * 参数 item 为问题。
 * 返回值 当前可选择的来源。
 */
function options(item: Alert) {
  if (!topicFor(item)) return []
  return repairOptions(item, props.pages[0]!.values, props.guides, props.objectCount)
}

/**
 * 用途 在用户选定参考值时绑定所见发布版本和修订，预览不调用写接口。
 * 参数 issue 是当前问题，plan 是用户选取的候选。
 * 返回值 无，依据不可用或草稿未保存时不展示可提交预览。
 */
function preparePreview(issue: Alert, plan: Repair) {
  const topic = topicFor(issue)
  const index = directory.value
  if (!topic || !index?.knowledgeReleaseId || props.blocked || verifying.value) return
  previewError.value = ''
  preview.value = {
    issue, plan, target: props.target,
    basis: { ...topic, release: index.knowledgeReleaseId, catalog: index.catalogVersion },
  }
}

/**
 * 用途 二次确认时复查知识有效性，保持平台侧修订号校验。
 * 参数 无。
 * 返回值 无，切换任务、修改草稿或来源失效均阻止提交。
 */
async function confirm() {
  const chosen = preview.value
  const old = chosen?.basis
  if (!chosen || !old || props.blocked || verifying.value) return
  const request = new AbortController()
  confirmedRequest = request
  verifying.value = true
  try {
    const next = await loadTopics(chosen.target.resourceVersion, request.signal)
    if (request.signal.aborted || preview.value !== chosen || props.blocked) return
    directory.value = next
    if (next.knowledgeReleaseId !== old.release || next.catalogVersion !== old.catalog ||
        !next.items.some(t => t.key === old.key && t.revision === old.revision)) {
      preview.value = undefined
      previewError.value = '参考知识已变化，请重新查看。'
      return
    }
    preview.value = undefined
    emit('confirm', chosen.plan, chosen.target)
  } catch {
    if (!request.signal.aborted) previewError.value = '暂时不能核实知识版本，未修改草稿。请稍后重试。'
  } finally {
    if (!request.signal.aborted) verifying.value = false
  }
}

/**
 * 用途 主动暂停或恢复核对，暂停时终止仍未完成的后台请求。
 * 参数 无。
 * 返回值 无，暂停只影响当前工作区。
 */
function toggle() {
  paused.value = !paused.value
  if (paused.value) {
    topicsRequest?.abort()
    directory.value = undefined
  } else void refreshTopics()
}
</script>

<template>
  <section ref="root" class="proactive" aria-label="随填自查">
    <div class="bar">
      <button class="fold" type="button" :aria-expanded="opened" @click="opened = !opened">
        <ListChecks :size="18" /><strong>随填自查</strong>
        <span class="summary" :class="{ attention: head }" aria-live="polite">{{ summary }}</span>
        <span class="toggle-label">{{ opened ? '收起' : '展开' }}</span>
        <ChevronDown :size="16" :class="{ up: opened }" />
      </button>
      <button v-if="current[0] && !opened" class="link" type="button" @click="read(current[0])">
        <BookOpenText :size="16" />参考 · {{ current[0].title }}
      </button>
    </div>
    <p v-if="recheckStatus" role="status" class="recheck">{{ recheckStatus }}</p>
    <div v-if="opened" class="body">
      <div class="row note">
        <span>仅在内网核对当前对象及已填表六，不调用外部模型。确认前不会改动草稿。</span>
        <button type="button" class="link" @click="toggle">{{ paused ? '恢复核对' : '暂停核对' }}</button>
        <button v-if="!paused" type="button" class="link" @click="retry++; refreshTopics()">重新核对</button>
      </div>
      <template v-if="!paused">
        <div v-if="current.length" class="row topics">
          <strong>本栏参考</strong>
          <button v-for="item in current.slice(0, 3)" :key="item.key" class="link" type="button" @click="read(item)">
            <BookOpenText :size="15" />{{ item.title }}
          </button>
        </div>
        <details v-if="current.length > 3">
          <summary>还有 {{ current.length - 3 }} 个相关主题</summary>
          <div class="row topics">
            <button v-for="item in current.slice(3)" :key="item.key" type="button"
              class="link" @click="read(item)">{{ item.title }}</button>
          </div>
        </details>
        <p v-if="knowledgeError || directory && !directory.items.length" role="status">
          {{ knowledgeError ? '暂时无法核实知识目录。' : '当前没有适用的已发布知识。' }}仍可按表单规则核对和手动填写。
        </p>
        <p v-if="previewError" role="alert">{{ previewError }}</p>
        <div v-if="kinds.length > 1" class="row filters">
          <button v-for="kind in ['', ...kinds]" :key="kind" type="button"
            :aria-pressed="selectedKind === kind" @click="selectedKind = kind; limit = 4">
            {{ kind || '全部' }} {{ issues.filter(item => !kind || item.kind === kind).length }}
          </button>
        </div>
        <article v-for="item in shown.slice(0, limit)" :key="[item.slot, item.fieldId, item.code, item.message, item.relatedFieldIds].join('-')">
          <div class="row">
            <strong class="kind">{{ item.kind }}</strong>
            <strong>{{ section(item.fieldId) }}</strong>
            <span v-if="item.slot !== undefined">表六第 {{ item.slot + 1 }} 张</span>
          </div>
          <p>{{ item.message }}</p>
          <div class="row">
            <button v-for="id in [item.fieldId, ...item.relatedFieldIds ?? []]" :key="id" type="button"
              class="locate" @click="emit('locate', id, item)">
              {{ section(id) }} · {{ excerpt(item, id) }} →
            </button>
          </div>
          <div class="row actions">
            <button v-if="topicFor(item)" type="button" class="link" @click="read(topicFor(item))">
              <BookOpenText :size="15" />{{ topicFor(item)?.title }}
            </button>
            <button v-for="option in options(item)" :key="option.source" type="button" class="link"
              :disabled="blocked || verifying" @click="preparePreview(item, option)">
              按「{{ section(option.source) }}」预览整改
            </button>
          </div>
          <div v-if="preview?.issue === item" class="preview">
            <strong>确认同步{{ guides.get(preview.plan.source)?.fact === 'unit' ? '本批单位' : '当前对象' }}名称</strong>
            <p>采用「{{ section(preview.plan.source) }}」的值「{{ preview.plan.value }}」</p>
            <ul>
              <li v-for="change in preview.plan.changes" :key="change.fieldId">
                {{ section(change.fieldId) }} · {{ change.before || '未填' }} → {{ preview.plan.value }}
              </li>
            </ul>
            <div class="row">
              <button type="button" class="button primary" :disabled="blocked || verifying" @click="confirm">
                {{ verifying ? '正在核实…' : '确认同步到草稿' }}
              </button>
              <button type="button" class="link" @click="cancelPreview">取消整改</button>
            </div>
          </div>
        </article>
        <button v-if="shown.length > limit" type="button" class="link" @click="limit += 6">
          再看 {{ Math.min(6, shown.length - limit) }} 项
        </button>
      </template>
    </div>
  </section>
</template>

<style scoped>
.proactive { border:1px solid #c7dfdc; background:#f2faf8; border-radius:10px; margin:12px 0; color:#173f3e; font-size:14px; overflow-wrap:anywhere; }
.bar,.row,.fold,.link { display:flex; align-items:center; gap:8px; flex-wrap:wrap; min-width:0; }
.recheck { padding:0 14px 6px; font-weight:600; }
.bar { justify-content:space-between; padding:6px 14px; }
button { font:inherit; cursor:pointer; max-width:100%; text-align:left; overflow-wrap:anywhere; }
button:disabled { cursor:default; opacity:.55; }
.link,.fold { border:0; background:none; color:#096958; font-weight:600; min-height:34px; padding:3px 0; }
.fold { flex:1; text-align:left; }
.summary,.note { color:#486464; font-weight:400; font-size:13px; }
.attention,.kind { color:#90510d; }
.up { transform:rotate(180deg); }
.body { border-top:1px solid #d3e8e3; padding:12px 14px; display:grid; gap:10px; grid-template-columns:minmax(0,1fr); }
.note span { flex:1 1 320px; }
.topics,.actions { column-gap:18px; }
.filters button,.locate { background:white; color:#18594f; border:1px solid #cce2df; padding:6px 10px; border-radius:6px; }
.filters [aria-pressed=true] { background:#17695e; color:white; border-color:#17695e; }
article { background:white; padding:13px; border:1px solid #d8e7e4; border-radius:8px; }
p,ul { margin:6px 0; line-height:1.65; }
.preview { margin-top:8px; background:#f3f7f6; border-left:3px solid #167465; padding:12px; }
@media(max-width:720px) {
  .bar { align-items:stretch; flex-direction:column; gap:0; }
  .summary { order:3; flex-basis:100%; }
  .fold svg:last-child { margin-left:auto; }
}
</style>
