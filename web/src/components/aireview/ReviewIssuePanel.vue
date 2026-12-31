<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { Copy, Download, Filter, ListChecks, Quote, Search, X } from '@lucide/vue'
import {
  correctionText, decisionLabels, formatDecisionTime, formatDomain, priorityLabels,
  reportObservation, reviewSummary, reviewVerdict, sourceLabels, verdictLabels, verificationLabels,
  type Decision, type DraftSort, type Issue, type ReviewGroup, type ReviewRun, type ReviewVerdict,
} from '../../lib/reportAiReview'

const autoAdvanceKey = 'review.autoAdvance'
function readAutoAdvance() {
  try {
    return typeof localStorage !== 'undefined' && localStorage.getItem(autoAdvanceKey) === '1'
  } catch {
    return false
  }
}

const props = defineProps<{
  run: ReviewRun | null
  page: number
  linked: boolean
  active: string
  busy: string
  writable: boolean
  markdownUrl?: string
  scrollToken?: number
}>()
const emit = defineEmits<{
  select: [item: Issue, targetPage?: number, quote?: string]
  decide: [item: Issue, decision: Decision, comment: string]
  unsavedChange: [dirty: boolean]
}>()

const contentRef = ref<HTMLElement>()
const keyword = ref('')
const priority = ref('')
const domain = ref('')
const verdictFilter = ref<'' | ReviewVerdict>('')
const location = ref('')
const filtersOpen = ref(false)
const focus = computed(() => new Set(props.run?.focus_pages ?? []))
const limit = ref(40)
const notes = ref<Record<string, string>>(Object.create(null))
const selected = ref<Set<string>>(new Set())
const expandedPages = ref<Set<string>>(new Set())
const draftOpen = ref(false)
const draftSort = ref<DraftSort>('page')
const autoAdvance = ref(readAutoAdvance())
const copyStatus = ref('')

const verdicts = ['CONFIRMED', 'DISMISSED'] as const
const group = defineModel<ReviewGroup>('group', { required: true })
const queued = computed(() => group.value === 'review_queue')
const items = computed(() => props.run?.[group.value] ?? [])
const summary = computed(() => reviewSummary(items.value))
const allItems = computed(() => props.run ? [...props.run.items, ...props.run.review_queue] : [])
const confirmedIds = computed(() => allItems.value
  .filter(item => reviewVerdict(item) === 'CONFIRMED')
  .map(item => item.item_id))
const draft = computed(() => correctionText(allItems.value, selected.value, draftSort.value))

const domains = computed(() => {
  const seen = new Set<string>()
  const list: string[] = []
  for (const item of items.value) {
    if (item.domain && !seen.has(item.domain)) {
      seen.add(item.domain)
      list.push(item.domain)
    }
  }
  return list
})

const counts = computed(() => {
  let p0 = 0
  let p1 = 0
  let p2 = 0
  let unlocated = 0
  for (const item of items.value) {
    if (item.priority === 'P0') p0++
    else if (item.priority === 'P1') p1++
    else if (item.priority === 'P2') p2++
    if (!item.pages.length) unlocated++
  }
  return { p0, p1, p2, unlocated }
})

const visible = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return items.value.filter(item => {
    if (priority.value && item.priority !== priority.value) return false
    if (domain.value && item.domain !== domain.value) return false
    if (verdictFilter.value && reviewVerdict(item) !== verdictFilter.value) return false
    if (location.value === 'page' && !(props.linked && item.pages.includes(props.page))) return false
    if (location.value === 'focus' && !item.pages.some(page => focus.value.has(page))) return false
    if (location.value === 'document' && item.pages.length) return false
    if (q) {
      const hay = [
        item.title,
        item.reason ?? '',
        item.observed ?? '',
        item.expected ?? '',
        item.verification_note ?? '',
        item.numeric_summary?.printed_total ?? '',
        item.numeric_summary?.computed ?? '',
        item.numeric_summary?.difference ?? '',
        item.numeric_summary?.formula ?? '',
        item.suggested_action ?? '',
        item.code ?? '',
        formatDomain(item.domain),
        item.pages.map(p => `第${p}页 ${p}`).join(' '),
        item.page_quotes.map(x => x.quote).join(' '),
      ].join(' ').toLowerCase()
      if (!hay.includes(q)) return false
    }
    return true
  })
})

const visibleCards = computed(() => visible.value.slice(0, limit.value).map(item => {
  const observation = reportObservation(item)
  const quotes = props.active === item.item_id ? item.page_quotes : item.page_quotes.slice(0, 2)
  const recordQuotePages = new Set<number>()
  const otherQuotes: Issue['page_quotes'] = []
  for (const quote of quotes) {
    if (!item.numeric_summary && observation.text && quote.quote.trim() === observation.text) {
      recordQuotePages.add(quote.page_no)
    } else {
      otherQuotes.push(quote)
    }
  }
  const operands = item.numeric_summary?.operands
    ? Object.entries(item.numeric_summary.operands).sort(([a], [b]) => a.localeCompare(b, 'zh-CN'))
    : []
  return { item, observation, recordQuotePages, otherQuotes, operands }
}))

const advancedFilterCount = computed(() => {
  let n = 0
  if (priority.value) n++
  if (domain.value) n++
  if (location.value) n++
  return n
})

const hasActiveFilter = computed(() =>
  Boolean(keyword.value.trim() || priority.value || domain.value || verdictFilter.value || location.value))

const anyUnsavedNote = computed(() => allItems.value.some(hasUnsavedNote))
watch(anyUnsavedNote, dirty => emit('unsavedChange', dirty), { immediate: true })

watch([keyword, priority, domain, verdictFilter, location], () => { limit.value = 40 })
watch(() => props.run?.run_id, () => {
  resetFilters()
  if (focus.value.size) location.value = 'focus'
  limit.value = 40
  notes.value = Object.create(null)
  selected.value = new Set()
  expandedPages.value = new Set()
  draftOpen.value = false
  copyStatus.value = ''
}, { immediate: true })

// 切换清单时仅清理目标组不适用的筛选，保留关键词、复核状态与页筛选偏好。
watch(group, () => {
  priority.value = ''
  if (domain.value && !domains.value.includes(domain.value)) domain.value = ''
  limit.value = 40
})

// 改判后撤销旧勾选，再次确认时仍需明确选择。
watch(confirmedIds, ids => {
  const confirmed = new Set(ids)
  let changed = false
  const next = new Set<string>()
  for (const id of selected.value) {
    if (confirmed.has(id)) next.add(id)
    else changed = true
  }
  if (changed) selected.value = next
  if (!ids.length) draftOpen.value = false
})
watch(draft, () => { copyStatus.value = '' })

async function scrollCardIntoView(itemId: string) {
  const index = visible.value.findIndex(item => item.item_id === itemId)
  if (index >= 0 && index >= limit.value) {
    limit.value = Math.ceil((index + 1) / 40) * 40
  }
  await nextTick()
  const host = contentRef.value
  if (!host) return
  const cards = host.querySelectorAll<HTMLElement>('[data-item-id]')
  for (const card of cards) {
    if (card.dataset.itemId === itemId) {
      card.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
      break
    }
  }
}

watch(() => props.scrollToken, () => {
  if (props.active) void scrollCardIntoView(props.active)
})

function currentNote(item: Issue): string {
  return notes.value[item.item_id] ?? item.human_decision?.comment ?? ''
}

function hasUnsavedNote(item: Issue): boolean {
  return currentNote(item).trim() !== (item.human_decision?.comment ?? '').trim()
}

function verificationLabel(status?: string): string {
  if (!status) return ''
  return verificationLabels[status] ?? ''
}

function decisionMeta(item: Issue): string {
  const d = item.human_decision
  if (!d) return ''
  const parts = [d.decided_by_name, formatDecisionTime(d.decided_at)].filter(Boolean)
  return parts.join(' · ')
}

function toggleExpandedPages(id: string) {
  const next = new Set(expandedPages.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  expandedPages.value = next
}

function toggleAutoAdvance() {
  autoAdvance.value = !autoAdvance.value
  try {
    if (typeof localStorage !== 'undefined') localStorage.setItem(autoAdvanceKey, autoAdvance.value ? '1' : '0')
  } catch {
    // 忽略存储受限环境。
  }
}

/**
 * 用途：沿用已有判定更新备注，避免仅填写备注时自动确认问题。
 * 参数：item 为正在复核的条目。
 * 返回值：无，未判定时不提交。
 */
function saveNote(item: Issue) {
  const verdict = reviewVerdict(item)
  if (verdict !== 'PENDING') emit('decide', item, verdict, currentNote(item))
}

function toggleDraft(id: string, checked: boolean) {
  const next = new Set(selected.value)
  if (checked) next.add(id)
  else next.delete(id)
  selected.value = next
  copyStatus.value = ''
}

/**
 * 用途：全选两组已确认的问题，全部选中时清空勾选。
 * 参数：无。
 * 返回值：无，仅更新本次草稿的选择。
 */
function toggleAllConfirmed() {
  if (selected.value.size === confirmedIds.value.length) {
    selected.value = new Set()
  } else {
    selected.value = new Set(confirmedIds.value)
  }
  copyStatus.value = ''
}

function resetFilters() {
  keyword.value = ''
  priority.value = ''
  domain.value = ''
  verdictFilter.value = ''
  location.value = ''
}

async function copyDraft() {
  if (!draft.value) return
  try {
    await navigator.clipboard.writeText(draft.value)
    copyStatus.value = '已复制退回补正草稿。'
  } catch {
    copyStatus.value = '剪贴板不可用，可以手动复制下方草稿。'
  }
}

function downloadDraft() {
  if (!draft.value || typeof document === 'undefined') return
  const blob = new Blob([draft.value + '\n'], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = `退回补正草稿-${props.run?.run_id.slice(0, 8) || 'review'}.txt`
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

function selectRelative(delta: -1 | 1) {
  const list = visible.value
  if (!list.length) return
  const current = list.findIndex(item => item.item_id === props.active)
  const nextIndex = current < 0
    ? (delta === 1 ? 0 : list.length - 1)
    : Math.max(0, Math.min(list.length - 1, current + delta))
  const target = list[nextIndex]
  if (!target) return
  emit('select', target)
  void scrollCardIntoView(target.item_id)
}

function selectNextPending(afterId?: string): boolean {
  const list = visible.value
  if (!list.length) return false
  const start = afterId ? list.findIndex(item => item.item_id === afterId) : -1
  const ordered = start >= 0 ? [...list.slice(start + 1), ...list.slice(0, start)] : list
  const nextPending = ordered.find(item => reviewVerdict(item) === 'PENDING')
  if (!nextPending) return false
  emit('select', nextPending)
  void scrollCardIntoView(nextPending.item_id)
  return true
}

function focusActiveNote(): boolean {
  if (!props.writable || !props.active || !contentRef.value) return false
  const cards = contentRef.value.querySelectorAll<HTMLElement>('[data-item-id]')
  for (const card of cards) {
    if (card.dataset.itemId === props.active) {
      const textarea = card.querySelector<HTMLTextAreaElement>('textarea')
      if (textarea) {
        textarea.focus()
        return true
      }
    }
  }
  return false
}

function quickDecide(decision: 'CONFIRMED' | 'DISMISSED') {
  if (!props.writable || props.busy || !props.active) return
  const target = items.value.find(item => item.item_id === props.active)
  if (!target) return
  emit('decide', target, decision, currentNote(target))
}

function autoAdvanceEnabled() {
  return autoAdvance.value
}

defineExpose({
  selectRelative,
  selectNextPending,
  focusActiveNote,
  quickDecide,
  autoAdvanceEnabled,
})
</script>

<template>
  <section class="review-issues" aria-labelledby="review-issues-heading">
    <header class="issue-panel-head">
      <h2 id="review-issues-heading"><ListChecks :size="17" aria-hidden="true" />审核发现</h2>
      <div class="head-right">
        <a v-if="!queued && run?.markdown_available && markdownUrl" :href="markdownUrl" class="export-md-link" download>
          <Download :size="14" aria-hidden="true" />导出正式问题
        </a>
        <span v-if="run && hasActiveFilter" class="issue-total">筛选出 {{ visible.length }} 项</span>
      </div>
    </header>

    <div v-if="run" class="issue-groups" role="group" aria-label="审核发现分类">
      <button type="button" :aria-pressed="!queued" @click="group = 'items'">
        正式问题 <strong>{{ run.items.length }}</strong>
      </button>
      <button type="button" :aria-pressed="queued" @click="group = 'review_queue'">
        待人工核实 <strong>{{ run.review_queue.length }}</strong>
      </button>
    </div>

    <div v-if="run && items.length" class="issue-compact-summary" aria-label="人工复核进度与概览">
      <div class="issue-progress-row">
        <strong class="progress-title">已复核 {{ summary.reviewed }} / {{ summary.total }}</strong>
        <span class="issue-progress-counts">
          <button type="button" class="count-chip" :aria-pressed="verdictFilter === 'PENDING'"
            @click="verdictFilter = verdictFilter === 'PENDING' ? '' : 'PENDING'">
            {{ verdictLabels.PENDING }} {{ summary.pending }}
          </button>
          <button type="button" class="count-chip" data-tone="confirmed" :aria-pressed="verdictFilter === 'CONFIRMED'"
            @click="verdictFilter = verdictFilter === 'CONFIRMED' ? '' : 'CONFIRMED'">
            不通过 {{ summary.confirmed }}
          </button>
          <button type="button" class="count-chip" data-tone="dismissed" :aria-pressed="verdictFilter === 'DISMISSED'"
            @click="verdictFilter = verdictFilter === 'DISMISSED' ? '' : 'DISMISSED'">
            通过 {{ summary.dismissed }}
          </button>
        </span>
        <button v-if="writable" type="button" role="switch" class="auto-advance-switch"
          :aria-checked="autoAdvance" title="首次判定后自动跳至下一条待判定" @click="toggleAutoAdvance">
          <span class="switch-dot" aria-hidden="true"></span>
          <span>判后跳下条</span>
        </button>
      </div>
      <div class="issue-progress-track" aria-hidden="true">
        <span class="issue-progress-fill" :style="{ width: (summary.reviewed / summary.total * 100) + '%' }"></span>
      </div>
      <div v-if="!queued" class="issue-overview" aria-label="审核概览">
        <button type="button" class="metric-pill p0" :aria-pressed="priority === 'P0'" @click="priority = priority === 'P0' ? '' : 'P0'">
          <span>实质性错误</span><strong>{{ counts.p0 }}</strong>
        </button>
        <button type="button" class="metric-pill p1" :aria-pressed="priority === 'P1'" @click="priority = priority === 'P1' ? '' : 'P1'">
          <span>编制缺陷</span><strong>{{ counts.p1 }}</strong>
        </button>
        <button v-if="counts.p2 > 0" type="button" class="metric-pill p2" :aria-pressed="priority === 'P2'" @click="priority = priority === 'P2' ? '' : 'P2'">
          <span>建议</span><strong>{{ counts.p2 }}</strong>
        </button>
        <button v-if="linked" type="button" class="metric-pill page-filter-pill" :aria-pressed="location === 'page'"
          @click="location = location === 'page' ? '' : 'page'">
          <span>仅第 {{ page }} 页</span>
        </button>
      </div>
      <p v-else class="queue-note">请对照原件核实。判为“不通过”后可勾选纳入补正草稿。</p>
    </div>

    <div v-if="run && items.length" class="issue-filters">
      <div class="issue-search-row">
        <div class="issue-search">
          <Search :size="14" aria-hidden="true" />
          <input v-model="keyword" type="search" maxlength="120" placeholder="搜索标题、原因、规则码、页码或原文…" aria-label="搜索审核发现" />
          <button v-if="hasActiveFilter" type="button" class="clear-filters" @click="resetFilters">重置</button>
        </div>
        <button type="button" class="filter-toggle-btn" :aria-expanded="filtersOpen || advancedFilterCount > 0"
          :class="{ active: advancedFilterCount > 0 }" @click="filtersOpen = !filtersOpen">
          <Filter :size="13" aria-hidden="true" />
          <span>筛选</span>
          <strong v-if="advancedFilterCount > 0">{{ advancedFilterCount }}</strong>
        </button>
      </div>
      <div v-if="filtersOpen || advancedFilterCount > 0" class="issue-selects">
        <label v-if="!queued">级别
          <select v-model="priority" aria-label="级别">
            <option value="">全部</option>
            <option value="P0">P0 · {{ counts.p0 }}</option>
            <option value="P1">P1 · {{ counts.p1 }}</option>
            <option value="P2">P2 · {{ counts.p2 }}</option>
          </select>
        </label>
        <label v-if="domains.length > 1">章节
          <select v-model="domain" aria-label="章节">
            <option value="">全部章节</option>
            <option v-for="d in domains" :key="d" :value="d">{{ formatDomain(d) }}</option>
          </select>
        </label>
        <label>复核状态
          <select v-model="verdictFilter" aria-label="复核状态">
            <option value="">全部</option>
            <option value="PENDING">{{ verdictLabels.PENDING }} · {{ summary.pending }}</option>
            <option value="CONFIRMED">不通过 · {{ summary.confirmed }}</option>
            <option value="DISMISSED">通过 · {{ summary.dismissed }}</option>
          </select>
        </label>
        <label>物理页
          <select v-model="location" aria-label="物理页">
            <option value="">全部</option>
            <option v-if="focus.size" value="focus">所选证据页（{{ focus.size }} 页）</option>
            <option value="page" :disabled="!linked">仅当前第 {{ page }} 页</option>
            <option value="document">整报级 / 未定位（{{ counts.unlocated }}）</option>
          </select>
        </label>
      </div>
    </div>

    <div ref="contentRef" :key="group" class="issue-content">
      <p v-if="!run" class="issue-empty">审核完成后在这里查看问题、原件依据和复算对照。</p>
      <p v-else-if="!items.length" class="issue-empty">
        {{ queued ? '本次审核没有待人工核实项。' : '本次审核未发现正式问题。' }}
      </p>
      <p v-else-if="!visible.length" class="issue-empty">没有符合当前筛选条件的条目。</p>
      <ol v-else class="issue-list">
        <li v-for="{ item, observation, recordQuotePages, otherQuotes, operands } in visibleCards" :key="item.item_id"
          :data-item-id="item.item_id" class="issue-card"
          :class="{ selected: active === item.item_id }"
          :data-verdict="reviewVerdict(item)"
          :data-priority="item.priority">

          <div class="card-header">
            <div class="card-title-row">
              <h3 class="issue-title-heading">
                <button class="issue-title" type="button" :aria-pressed="active === item.item_id" @click="emit('select', item)">
                  {{ item.title }}
                </button>
              </h3>
              <span class="issue-verdict-tag" :data-verdict="reviewVerdict(item)">
                {{ verdictLabels[reviewVerdict(item)] }}
              </span>
            </div>
            <div v-if="item.priority || item.source || item.domain || item.code || verificationLabel(item.verification_status)" class="card-meta">
              <span v-if="item.priority" class="badge" :class="'badge-' + item.priority.toLowerCase()">
                {{ priorityLabels[item.priority] }}
              </span>
              <span v-if="item.source && sourceLabels[item.source]">{{ sourceLabels[item.source] }}</span>
              <span v-if="item.domain">{{ formatDomain(item.domain) }}</span>
              <code v-if="item.code" class="meta-code">{{ item.code }}</code>
              <span v-if="verificationLabel(item.verification_status)" class="meta-verify" :data-verify="item.verification_status">
                {{ verificationLabel(item.verification_status) }}
              </span>
            </div>
          </div>

          <div v-if="item.pages.length" class="card-pages" role="group" aria-label="原件页定位">
            <button v-for="p in (expandedPages.has(item.item_id) ? item.pages : item.pages.slice(0, 8))" :key="p"
              type="button" class="page-chip"
              :class="{ primary: p === item.primary_page, current: linked && p === page }"
              :disabled="!linked"
              @click="emit('select', item, p)">
              第 {{ p }} 页<template v-if="p === item.primary_page && item.pages.length > 1"> · 主</template>
            </button>
            <button v-if="item.pages.length > 8" type="button" class="page-more-btn"
              @click="toggleExpandedPages(item.item_id)">
              {{ expandedPages.has(item.item_id) ? '收起页码' : `+${item.pages.length - 8} 页` }}
            </button>
          </div>

          <p v-if="item.reason && item.reason !== item.title" class="issue-reason">{{ item.reason }}</p>

          <div v-if="item.numeric_summary" class="numeric-compare" aria-label="数值复算对照">
            <div class="num-cell">
              <span class="num-label">原报告实印</span>
              <strong class="num-val reported">{{ item.numeric_summary.printed_total || '—' }}</strong>
            </div>
            <div class="num-cell">
              <span class="num-label">系统精确复算</span>
              <strong class="num-val computed">{{ item.numeric_summary.computed || '—' }}</strong>
            </div>
            <div v-if="item.numeric_summary.difference" class="num-cell">
              <span class="num-label">偏差</span>
              <strong class="num-val diff">{{ item.numeric_summary.difference }}</strong>
            </div>
            <p v-if="item.numeric_summary.formula" class="num-formula">核对口径：{{ item.numeric_summary.formula }}</p>
          </div>

          <dl v-else-if="observation.text || item.expected" class="issue-comparison">
            <div v-if="observation.text">
              <dt>原报告记录 <span v-if="observation.reportedStatus" class="reported-status">报载：{{ observation.reportedStatus }}</span></dt>
              <dd>
                <span class="report-record-text">{{ observation.text }}</span>
                <div v-if="recordQuotePages.size" class="record-quote-links" role="group" aria-label="原报告记录出处">
                  <button v-for="p in recordQuotePages" :key="p"
                    type="button" class="quote-page-btn" :disabled="!linked"
                    @click="emit('select', item, p, observation.text)">
                    <Quote :size="12" aria-hidden="true" />第 {{ p }} 页
                  </button>
                </div>
              </dd>
            </div>
            <div v-if="item.expected">
              <dt>核对预期</dt>
              <dd>{{ item.expected }}</dd>
            </div>
          </dl>

          <ul v-if="otherQuotes.length" class="issue-quotes" aria-label="原文摘录">
            <li v-for="(quote, index) in otherQuotes" :key="`${quote.page_no}-${index}`">
              <button type="button" class="quote-page-btn" :disabled="!linked"
                @click="emit('select', item, quote.page_no, quote.quote)">
                <Quote :size="12" aria-hidden="true" />第 {{ quote.page_no }} 页
              </button>
              <span class="quote-text">{{ quote.quote }}</span>
            </li>
          </ul>

          <details v-if="item.verification_note || operands.length || (item.numeric_summary && (item.observed || item.expected))"
            class="issue-check-details">
            <summary>核对细节</summary>
            <dl>
              <div v-if="operands.length">
                <dt>复算操作数</dt>
                <dd class="operands-grid">
                  <span v-for="[k, v] in operands" :key="k"><em>{{ k }}</em> {{ v }}</span>
                </dd>
              </div>
              <div v-if="item.numeric_summary && item.observed">
                <dt>原报告记录</dt>
                <dd>{{ item.observed }}</dd>
              </div>
              <div v-if="item.numeric_summary && item.expected">
                <dt>核对预期</dt>
                <dd>{{ item.expected }}</dd>
              </div>
              <div v-if="item.verification_note">
                <dt>核证说明</dt>
                <dd>{{ item.verification_note }}</dd>
              </div>
            </dl>
          </details>

          <p v-if="item.suggested_action" class="issue-suggestion"><strong>整改建议</strong> {{ item.suggested_action }}</p>

          <div class="issue-decisions" role="group" :aria-label="'复核结果 · ' + item.title" :aria-busy="busy === item.item_id">
            <button v-for="value in verdicts" :key="value" type="button" :data-verdict="value"
              :aria-pressed="reviewVerdict(item) === value" :disabled="!writable || Boolean(busy)"
              @click="emit('decide', item, value, currentNote(item))">
              {{ decisionLabels[value] }}
            </button>
            <label v-if="linked && reviewVerdict(item) === 'CONFIRMED'" class="issue-draft-inline">
              <input type="checkbox" :checked="selected.has(item.item_id)"
                @change="toggleDraft(item.item_id, ($event.target as HTMLInputElement).checked)" />
              <span>纳入补正</span>
            </label>
            <span v-if="hasUnsavedNote(item) && active !== item.item_id" class="issue-unsaved-hint">
              未保存备注
            </span>
            <span v-else-if="item.human_decision?.comment && active !== item.item_id" class="issue-note-hint" :title="item.human_decision.comment">
              已写备注
            </span>
            <span v-if="decisionMeta(item)" class="issue-decision-meta">{{ decisionMeta(item) }}</span>
            <button v-if="active !== item.item_id && (writable || item.page_quotes.length > 2)"
              type="button" class="detail-toggle" @click="emit('select', item)">
              {{ writable ? '填写备注' : '全部摘录' }}
            </button>
          </div>

          <div v-if="writable && active === item.item_id" class="issue-inline-review">
            <label class="issue-comment">复核备注
              <textarea :value="currentNote(item)" :disabled="!linked || Boolean(busy)"
                rows="2" maxlength="1000" placeholder="填写复核说明或补正要求（最多 1000 字）"
                @input="notes[item.item_id] = ($event.target as HTMLTextAreaElement).value" />
            </label>
            <div class="issue-inline-footer">
              <span v-if="reviewVerdict(item) !== 'CONFIRMED'" class="issue-inline-tip">判为「不通过」后可纳入退回补正草稿</span>
              <span v-else class="issue-inline-tip">已在上方操作栏勾选后汇入底部退回补正草稿</span>
              <button v-if="reviewVerdict(item) !== 'PENDING'" type="button" class="inline-save-btn"
                :disabled="!linked || Boolean(busy) || !hasUnsavedNote(item)"
                @click="saveNote(item)">保存备注</button>
            </div>
          </div>
        </li>
      </ol>

      <button v-if="visible.length > limit" type="button" class="button neutral more-issues" @click="limit += 40">
        查看更多问题（剩余 {{ visible.length - limit }} 项）
      </button>
    </div>

    <div v-if="confirmedIds.length && linked" class="issue-draft-dock">
      <div class="issue-draft-bar">
        <span class="issue-draft-count">退回补正草稿（两组合计）已选 {{ selected.size }} / {{ confirmedIds.length }} 条</span>
        <div class="issue-draft-actions">
          <button type="button" class="inline-save-btn" @click="toggleAllConfirmed">
            {{ selected.size === confirmedIds.length ? '清空已选' : '全选' }}
          </button>
          <button v-if="draft" type="button" class="inline-save-btn primary" @click="copyDraft">
            <Copy :size="12" aria-hidden="true" />复制草稿
          </button>
          <button v-if="draft" type="button" class="inline-save-btn" :aria-expanded="draftOpen" @click="draftOpen = !draftOpen">
            {{ draftOpen ? '收起预览' : '预览 / 导出' }}
          </button>
        </div>
      </div>
      <p v-if="copyStatus" class="issue-copy-status" role="status">{{ copyStatus }}</p>
      <div v-if="draftOpen && draft" class="issue-draft-drawer">
        <div class="draft-drawer-head">
          <label class="draft-sort-label">排序
            <select v-model="draftSort" aria-label="补正草稿排序">
              <option value="page">按物理页升序</option>
              <option value="priority">按级别优先</option>
              <option value="default">按清单原序</option>
            </select>
          </label>
          <div class="issue-draft-actions">
            <button type="button" class="inline-save-btn" @click="downloadDraft">
              <Download :size="12" aria-hidden="true" />导出 .txt
            </button>
            <button type="button" class="inline-save-btn" aria-label="关闭补正草稿预览" @click="draftOpen = false">
              <X :size="12" aria-hidden="true" />
            </button>
          </div>
        </div>
        <textarea readonly rows="6" :value="draft" aria-label="退回补正草稿" />
      </div>
    </div>
  </section>
</template>

<style scoped>
.review-issues {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  border: 1px solid var(--review-border);
  border-radius: var(--review-radius);
  background: var(--review-surface);
  box-shadow: var(--review-shadow);
}
.issue-panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: var(--review-heading-height);
  padding: 0 14px;
  border-bottom: 1px solid #e9eef4;
}
.issue-panel-head h2 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 15px; line-height: 1.25; }
.issue-panel-head svg { color: var(--review-accent); flex: none; }
.head-right { display: flex; align-items: center; gap: 10px; }
.export-md-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 10px;
  border: 1px solid #c7d7ea;
  border-radius: 6px;
  background: #f4f8fd;
  color: #154e88;
  font-size: 12px;
  font-weight: 600;
  text-decoration: none;
}
.export-md-link:hover { background: #e6f0fb; border-color: #93b8de; }
.issue-groups {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  padding: 0 12px;
  border-bottom: 1px solid var(--review-border);
}
.issue-groups button {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 8px 0;
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--review-muted);
  font-size: 13.5px;
  cursor: pointer;
}
.issue-groups button[aria-pressed="true"] {
  color: var(--review-accent);
  border-bottom-color: currentColor;
  font-weight: 650;
}
.issue-groups strong { padding: 1px 7px; background: #edf2f9; border-radius: 10px; font-size: 12px; }
.queue-note { margin: 6px 0 0; color: #80530c; font-size: 12px; }
.issue-total { color: var(--review-muted); font-size: 12.5px; font-variant-numeric: tabular-nums; }

.issue-compact-summary {
  padding: 7px 12px;
  border-bottom: 1px solid #e9eef4;
  background: #f8fafd;
}
.issue-progress-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px 8px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.progress-title { font-size: 12px; color: var(--review-text); }
.issue-progress-counts { display: inline-flex; flex-wrap: wrap; gap: 4px; }
.count-chip {
  padding: 1px 6px;
  border: 1px solid transparent;
  border-radius: 999px;
  background: transparent;
  color: var(--review-muted);
  font: inherit;
  font-size: 11.5px;
  cursor: pointer;
}
.count-chip:hover { background: #eaf1f9; }
.count-chip[aria-pressed="true"] { border-color: currentColor; background: #fff; font-weight: 650; }
.count-chip[data-tone="confirmed"] { color: #9a2825; }
.count-chip[data-tone="dismissed"] { color: #1b623b; }

.auto-advance-switch {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  margin-left: auto;
  padding: 2px 7px;
  border: 1px solid #d4e0ec;
  border-radius: 999px;
  background: #fff;
  color: var(--review-muted);
  font: inherit;
  font-size: 11px;
  cursor: pointer;
}
.auto-advance-switch[aria-checked="true"] {
  border-color: #8fb7df;
  background: #e8f2fc;
  color: #144d85;
  font-weight: 600;
}
.switch-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #b5c5d6;
}
.auto-advance-switch[aria-checked="true"] .switch-dot { background: var(--review-accent); }

.issue-progress-track { height: 3px; margin-top: 5px; overflow: hidden; border-radius: 999px; background: #dde6f0; }
.issue-progress-fill { display: block; height: 100%; background: var(--review-accent); transition: width .2s ease; }

.issue-overview {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
  margin-top: 6px;
}
.metric-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border: 1px solid #dce4ee;
  border-radius: 999px;
  background: #fff;
  color: var(--review-text);
  font: inherit;
  font-size: 11.5px;
  cursor: pointer;
}
.metric-pill strong { font-variant-numeric: tabular-nums; }
.metric-pill.p0 { border-color: #f0b8b5; background: #fff5f5; color: #9a2825; }
.metric-pill.p1 { border-color: #f2cf9e; background: #fff9f0; color: #9a5410; }
.metric-pill.p2 { border-color: #bfd7f2; background: #f2f8ff; color: #19548f; }
.metric-pill.page-filter-pill { margin-left: auto; color: #19548f; }
.metric-pill[aria-pressed="true"] { box-shadow: 0 0 0 1.5px currentColor; font-weight: 700; }

.issue-filters { display: grid; gap: 7px; padding: 7px 12px; border-bottom: 1px solid #e9eef4; }
.issue-search-row { display: flex; align-items: center; gap: 6px; }
.issue-search {
  display: flex;
  flex: 1;
  min-width: 0;
  align-items: center;
  gap: 7px;
  padding: 0 9px;
  border: 1px solid #cdd9e6;
  border-radius: 7px;
  background: #fff;
  color: var(--review-muted);
}
.issue-search input {
  flex: 1;
  min-width: 0;
  min-height: 30px;
  border: 0;
  background: transparent;
  color: var(--review-text);
  font: inherit;
  font-size: 12.5px;
  outline: none;
}
.issue-search:focus-within { border-color: var(--review-accent); box-shadow: 0 0 0 2px #185fa520; }
.clear-filters {
  border: 0;
  background: transparent;
  color: var(--review-accent);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.filter-toggle-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-height: 32px;
  padding: 0 9px;
  border: 1px solid #cdd9e6;
  border-radius: 7px;
  background: #fff;
  color: var(--review-muted);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
  flex: none;
}
.filter-toggle-btn:hover { background: #f3f7fc; color: var(--review-text); }
.filter-toggle-btn.active { border-color: #93b8de; background: #e8f2fc; color: #154e88; font-weight: 600; }
.filter-toggle-btn strong { padding: 0 5px; border-radius: 999px; background: var(--review-accent); color: #fff; font-size: 10.5px; }

.issue-selects { display: flex; flex-wrap: wrap; gap: 6px; }
.issue-selects label, .issue-comment { display: grid; min-width: 0; gap: 3px; color: var(--review-muted); font-size: 11.5px; }
.issue-selects label { flex: 1 1 88px; }
.issue-selects select {
  width: 100%;
  min-width: 0;
  min-height: 30px;
  padding: 2px 6px;
  border: 1px solid #cdd9e6;
  border-radius: 6px;
  background: #fff;
  color: var(--review-text);
  font: inherit;
  font-size: 12.5px;
}

.issue-content { flex: 1; min-height: 0; overflow: auto; padding: 10px 12px; background: #f6f9fc; }
.issue-empty { margin: 0; padding: 26px 8px; color: var(--review-muted); font-size: 13px; text-align: center; }
.issue-list { display: grid; gap: 10px; padding: 0; margin: 0; list-style: none; }

.issue-card {
  --card-accent: #d9822b;
  border: 1px solid var(--review-border);
  border-inline-start: 3.5px solid var(--card-accent);
  border-radius: 10px;
  background: #fff;
  overflow-wrap: anywhere;
  transition: border-color .15s, box-shadow .15s;
}
.issue-card[data-priority="P0"] { --card-accent: #cb4b46; }
.issue-card[data-priority="P1"] { --card-accent: #d9822b; }
.issue-card[data-priority="P2"] { --card-accent: #2b74c2; }
.issue-card[data-verdict="DISMISSED"] { --card-accent: #3d9964; opacity: .88; }
.issue-card:hover { border-color: #a3bcd4; }
.issue-card.selected { border-color: #5b91c9; box-shadow: 0 2px 10px #185fa51f; }
.issue-card:is(:hover, .selected) { border-inline-start-color: var(--card-accent); }

.card-header { display: grid; gap: 5px; padding: 10px 12px 5px; }
.card-title-row { display: flex; align-items: flex-start; justify-content: space-between; gap: 8px; }
.card-meta { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 7px; color: var(--review-muted); font-size: 11px; }
.meta-code {
  padding: 1px 5px;
  border-radius: 4px;
  background: #f1f5f9;
  color: #465b73;
  font: 500 10.5px/1.4 ui-monospace, SFMono-Regular, Menlo, monospace;
}
.meta-verify {
  padding: 1px 6px;
  border-radius: 4px;
  background: #e9f5ef;
  color: #1f6342;
  font-size: 10.5px;
  font-weight: 600;
}
.meta-verify:is([data-verify="SOURCE_TEXT_UNVERIFIABLE"], [data-verify="SOURCE_VISUAL_UNCLEAR"], [data-verify="SEMANTIC_UNCERTAIN"]) {
  background: #fff4df;
  color: #875511;
}
.badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 7px;
  border-radius: 5px;
  font-size: 11px;
  font-weight: 650;
  line-height: 1.4;
}
.badge-p0 { background: #fdecec; color: #a12622; }
.badge-p1 { background: #fff4e5; color: #9c520d; }
.badge-p2 { background: #eaf3fd; color: #19548f; }
.issue-verdict-tag { flex: none; padding: 2px 7px; border-radius: 999px; font-size: 11px; font-weight: 600; }
.issue-verdict-tag[data-verdict="PENDING"] { background: #fff4df; color: #875511; }
.issue-verdict-tag[data-verdict="CONFIRMED"] { background: #fbe9e8; color: #9a2825; }
.issue-verdict-tag[data-verdict="DISMISSED"] { background: #e6f6eb; color: #1b623b; }

.issue-title-heading { min-width: 0; margin: 0; font-size: inherit; }
.issue-title {
  display: block;
  padding: 0;
  border: 0;
  background: transparent;
  color: #133c66;
  font: inherit;
  font-size: 14px;
  font-weight: 650;
  line-height: 1.4;
  text-align: left;
  cursor: pointer;
  overflow-wrap: anywhere;
}
.issue-title:hover { color: var(--review-accent); }

.card-pages { display: flex; flex-wrap: wrap; align-items: center; gap: 5px; padding: 2px 12px 6px; }
.page-chip {
  padding: 2px 8px;
  border: 1px solid #d0deec;
  border-radius: 999px;
  background: #f5f9fe;
  color: #18568f;
  font: inherit;
  font-size: 11.5px;
  cursor: pointer;
}
.page-chip.primary { border-color: #93bce3; background: #e8f2fc; font-weight: 650; }
.page-chip.current { border-color: #185fa5; background: #185fa5; color: #fff; }
.page-chip:disabled { opacity: .6; cursor: default; }
.page-more-btn {
  padding: 2px 7px;
  border: 1px dashed #b9cde2;
  border-radius: 999px;
  background: transparent;
  color: var(--review-accent);
  font: inherit;
  font-size: 11px;
  cursor: pointer;
}
.page-more-btn:hover { background: #eef5fc; }

.numeric-compare {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(100px, 1fr));
  gap: 6px 10px;
  margin: 4px 12px 8px;
  padding: 8px 10px;
  border: 1px solid #e5ecf4;
  border-radius: 8px;
  background: #f8fbff;
}
.num-cell { display: grid; gap: 2px; min-width: 0; }
.num-label { color: var(--review-muted); font-size: 11px; }
.num-val { font-size: 13px; font-variant-numeric: tabular-nums; }
.num-val.reported { color: #9a2825; }
.num-val.computed { color: #16568e; }
.num-val.diff { color: #9c520d; }
.num-formula { grid-column: 1 / -1; margin: 2px 0 0; color: var(--review-muted); font-size: 11.5px; }

.operands-grid { display: flex; flex-wrap: wrap; gap: 4px 10px; }
.operands-grid span { padding: 1px 6px; border-radius: 4px; background: #f2f6fb; font-size: 12px; font-variant-numeric: tabular-nums; }
.operands-grid em { font-style: normal; color: var(--review-muted); margin-right: 4px; }

.issue-reason, .issue-suggestion {
  margin: 0;
  padding: 4px 12px 9px;
  color: var(--review-text);
  font-size: 13px;
  line-height: 1.55;
  white-space: pre-line;
}
.issue-suggestion { color: #2d5575; }
.issue-suggestion strong { margin-right: 5px; font-size: 12px; }

.issue-comparison {
  margin: 4px 12px 8px;
  padding: 8px 10px;
  border: 1px solid #e5ecf4;
  border-radius: 8px;
  background: #f8fbff;
}
.issue-comparison > div + div { margin-top: 7px; padding-top: 7px; border-top: 1px solid #e5ecf4; }
.issue-comparison dt, .issue-check-details dt { color: #364b63; font-size: 12px; font-weight: 650; }
.issue-comparison dd, .issue-check-details dd {
  margin: 3px 0 0;
  color: var(--review-text);
  font-size: 13px;
  line-height: 1.55;
  white-space: pre-line;
}
.reported-status {
  display: inline-block;
  margin-left: 4px;
  padding: 1px 6px;
  border-radius: 4px;
  background: #eaf2fb;
  color: #19548f;
  font-size: 11px;
}
.issue-check-details { margin: 0 12px 8px; }
.issue-check-details summary { width: fit-content; color: var(--review-accent); font-size: 12px; cursor: pointer; }
.issue-check-details dl { display: grid; gap: 8px; margin: 6px 0 0; padding: 0 0 0 10px; border-left: 2px solid #dce8f4; }

.record-quote-links { display: flex; flex-wrap: wrap; gap: 5px; margin-top: 4px; }
.issue-quotes { display: grid; gap: 5px; margin: 0 12px 8px; padding: 7px 9px; list-style: none; border-radius: 7px; background: #f4f8fc; border: 1px solid #e3ecf5; }
.issue-quotes li { display: flex; align-items: baseline; gap: 7px; font-size: 12px; line-height: 1.5; }
.quote-page-btn { display: inline-flex; align-items: center; gap: 3px; flex: none; padding: 1px 6px; border: 1px solid #c6d8ea; border-radius: 4px; background: #fff; color: #1a548a; font: inherit; font-size: 11px; font-variant-numeric: tabular-nums; cursor: pointer; }
.quote-page-btn:enabled:hover { background: #e6f1fb; }
.quote-page-btn:disabled { opacity: .6; cursor: default; }
.quote-text { color: #364b63; }

.issue-decisions { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 8px; padding: 0 12px 10px; }
.issue-decisions button {
  min-height: 30px;
  padding: 3px 10px;
  border: 1px solid var(--review-border);
  border-radius: 6px;
  background: #fff;
  color: var(--review-muted);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.issue-decisions button[aria-pressed="true"] { font-weight: 700; }
.issue-decisions button[aria-pressed="true"][data-verdict="CONFIRMED"] { border-color: #e6aaaa; background: #fbe9e8; color: #9a2825; }
.issue-decisions button[aria-pressed="true"][data-verdict="DISMISSED"] { border-color: #95cfac; background: #e6f6eb; color: #1b623b; }
.issue-decisions button:disabled { cursor: default; }
.issue-decisions button[aria-pressed="false"]:disabled { opacity: .65; }
.issue-draft-inline {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  color: #194d80;
  cursor: pointer;
  white-space: nowrap;
}
.issue-draft-inline input { width: 14px; height: 14px; margin: 0; accent-color: var(--review-accent); }
.issue-unsaved-hint {
  padding: 1px 6px;
  border-radius: 4px;
  background: #fff3da;
  color: #8c520a;
  font-size: 11px;
  font-weight: 600;
}
.issue-note-hint { color: var(--review-muted); font-size: 11px; }
.issue-decision-meta { color: var(--review-muted); font-size: 11px; font-variant-numeric: tabular-nums; }
.detail-toggle { margin-left: auto; border-color: transparent !important; background: transparent !important; color: var(--review-accent) !important; font-size: 12px !important; }

.issue-inline-review { padding: 10px 12px; border-top: 1px solid #e9eef4; background: #fafcff; border-radius: 0 0 9px 9px; }
.issue-comment textarea, .issue-draft-drawer textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 7px 9px;
  border: 1px solid #cdd9e6;
  border-radius: 6px;
  font: inherit;
  font-size: 13px;
  resize: vertical;
}
.issue-inline-footer { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; margin-top: 8px; }
.issue-inline-tip { font-size: 12px; color: var(--review-muted); }
.inline-save-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-height: 28px;
  padding: 2px 9px;
  border: 1px solid #c6d6e6;
  border-radius: 6px;
  background: #fff;
  color: var(--review-text);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.inline-save-btn:enabled:hover { background: #eff5fb; border-color: #9eb6cd; }
.inline-save-btn.primary { border-color: transparent; background: var(--review-accent); color: #fff; }
.inline-save-btn.primary:enabled:hover { background: var(--c-primary-hover, #104c86); }
.inline-save-btn:disabled { opacity: .5; cursor: default; }

.issue-draft-dock {
  flex: none;
  padding: 8px 12px;
  border-top: 1px solid #d5e0ec;
  background: #f8fbff;
}
.issue-draft-bar { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 6px 8px; }
.issue-draft-count { font-size: 12px; font-weight: 600; color: var(--review-text); font-variant-numeric: tabular-nums; }
.issue-draft-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.issue-copy-status { margin: 5px 0 0; font-size: 12px; color: #1b623b; }
.issue-draft-drawer { margin-top: 8px; padding-top: 8px; border-top: 1px solid #e2ebf4; display: grid; gap: 7px; }
.draft-drawer-head { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; }
.draft-sort-label { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: var(--review-muted); }
.draft-sort-label select {
  min-height: 28px;
  padding: 2px 7px;
  border: 1px solid #cdd9e6;
  border-radius: 6px;
  background: #fff;
  color: var(--review-text);
  font: inherit;
  font-size: 12px;
}
.more-issues { margin-top: 12px; width: 100%; }

.review-issues :is(button, select, textarea, a, summary):focus-visible { outline: 2px solid var(--review-accent); outline-offset: 2px; }
@container review (max-width: 810px) {
  .issue-content { min-height: 100px; overflow: visible; }
}
</style>
