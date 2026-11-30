<script setup lang="ts">
import { computed } from 'vue'
import { Check, FileText, HelpCircle, X } from '@lucide/vue'
import {
  decisionLabels, filterItems, priorityLabels,
  type AiReviewDecision, type AiReviewFilters, type AiReviewItem, type AiReviewPriority,
} from '../../lib/aiReview'

const props = defineProps<{
  items: AiReviewItem[]
  filters: AiReviewFilters
  selectedId: string
  findingTotal: number
  gapTotal: number
  priorities: Record<'P0' | 'P1' | 'P2', number>
  pendingId: string
  draftReady: boolean
}>()
const emit = defineEmits<{
  'update:filters': [patch: Partial<AiReviewFilters>]
  select: [item: AiReviewItem]
  jump: [page: number]
  decide: [item: AiReviewItem, decision: AiReviewDecision]
  draft: []
}>()

const kindLabels: Record<string, string> = {
  REPORT_QUALITY: '报告质量', NUMERIC: '数值口径', TEXT: '文字校对',
  CROSS_PAGE: '前后矛盾', PARSER_GAP: '解析缺口', SIGNATURE: '签署核验',
}

/**
 * 用途 按当前筛选条件筛出面板可见的问题。
 * 参数 无，筛选条件来自属性。
 * 返回值 保持严重度排序的问题列表。
 */
const visible = computed(() => filterItems(props.items, props.filters))

/**
 * 用途 生成每张卡的级别、处置状态和来源标签。
 * 参数 item 为当前问题项。
 * 返回值 卡片头部展示用的标签集合。
 */
function labelsOf(item: AiReviewItem) {
  const decision = item.decision?.decision
  return {
    priority: item.priority,
    priorityText: priorityLabels[item.priority],
    kind: kindLabels[item.kind] || item.kind,
    decision: decision ? decisionLabels[decision] : '待复核',
    done: decision === 'CONFIRMED' || decision === 'DISMISSED',
  }
}

/**
 * 用途 选出卡片中需要展示的原文摘录，优先显示当前页对应的那一条。
 * 参数 item 为当前问题项。
 * 返回值 最多两条摘录及是否为主证据。
 */
function quotesOf(item: AiReviewItem) {
  const ordered = [...item.quotes].sort((left, right) => {
    if (left.pageNo === props.filters.page) return -1
    if (right.pageNo === props.filters.page) return 1
    return (left.role === 'PRIMARY' ? -1 : 1) - (right.role === 'PRIMARY' ? -1 : 1)
  })
  return ordered.slice(0, 2)
}

/** 用途 判断页码胶囊是否指向主证据页。 */
function isPrimary(item: AiReviewItem, page: number) {
  return item.primaryPage === page
}
</script>

<template>
  <aside class="ar-panel ar-issues" aria-label="审核问题列表">
    <header class="ar-panel-head">
      <div class="ar-issues-tabs" role="tablist" aria-label="结果分类">
        <button type="button" role="tab" class="ar-issues-tab"
          :class="{ active: filters.tab === 'finding' }" :aria-selected="filters.tab === 'finding'"
          @click="emit('update:filters', { tab: 'finding' })">
          审核发现 <b>{{ findingTotal }}</b>
        </button>
        <button type="button" role="tab" class="ar-issues-tab"
          :class="{ active: filters.tab === 'gap' }" :aria-selected="filters.tab === 'gap'"
          @click="emit('update:filters', { tab: 'gap' })">
          解析缺口 <b>{{ gapTotal }}</b>
        </button>
      </div>
      <span class="ar-issues-actions">
        <button class="ar-icon-button" type="button" title="整理补正意见" :disabled="!draftReady"
          @click="emit('draft')"><FileText :size="15" aria-hidden="true" /></button>
      </span>
    </header>

    <div class="ar-filter-row">
      <button v-for="level in (['ALL', 'P0', 'P1', 'P2'] as const)" :key="level" type="button"
        class="ar-chip" :class="{ on: filters.priority === level }"
        @click="emit('update:filters', { priority: level })">
        {{ level === 'ALL' ? '全部' : priorityLabels[level as AiReviewPriority] }}
        <b v-if="level !== 'ALL'">{{ priorities[level as 'P0' | 'P1' | 'P2'] }}</b>
      </button>
      <label class="ar-switch">
        <input type="checkbox" :checked="filters.currentPageOnly"
          @change="emit('update:filters', { currentPageOnly: !filters.currentPageOnly })">
        <span class="ar-switch-track" aria-hidden="true"></span>
        仅看当前页
      </label>
    </div>

    <div class="ar-filter-row secondary">
      <button v-for="state in (['ALL', 'PENDING', 'CONFIRMED', 'DISMISSED'] as const)" :key="state"
        type="button" class="ar-chip small" :class="{ on: filters.decision === state }"
        @click="emit('update:filters', { decision: state })">
        {{ state === 'ALL' ? '全部状态' : state === 'PENDING' ? '待复核' : decisionLabels[state] }}
      </button>
      <span class="ar-issues-hint">
        {{ filters.currentPageOnly ? '仅第 ' + filters.page + ' 页 · ' : '共 ' }}{{ visible.length }} 条
      </span>
    </div>

    <div v-if="!items.length" class="ar-issues-empty">
      <p>本批次暂无可判定条目。</p>
      <p class="muted">如果报告尚未审核，请在报告详情触发智能审核后再查看结果。</p>
    </div>
    <ul v-else-if="!visible.length" class="ar-issues-empty">
      <p>当前筛选条件下没有条目。</p>
      <button type="button" class="text-action"
        @click="emit('update:filters', { priority: 'ALL', decision: 'ALL', currentPageOnly: false })">
        清除筛选
      </button>
    </ul>
    <ul v-else class="ar-issues-list">
      <li v-for="item in visible" :key="item.itemId">
        <article class="ar-issue-card" :class="[{ 'is-open': item.itemId === selectedId,
          'is-done': labelsOf(item).done, 'is-dismissed': item.decision?.decision === 'DISMISSED' }]"
          tabindex="0" @click="emit('select', item)" @keydown.enter="emit('select', item)">
          <header class="ar-issue-meta">
            <span class="ar-tag" :class="'tag-' + item.priority.toLowerCase()">{{ labelsOf(item).priorityText }}</span>
            <span v-if="labelsOf(item).kind" class="ar-issue-kind">{{ labelsOf(item).kind }}</span>
            <span v-if="item.ruleId" class="ar-issue-rule">{{ item.ruleId }}</span>
            <span class="ar-issue-state" :class="{ done: labelsOf(item).done }">{{ labelsOf(item).decision }}</span>
          </header>
          <h3 class="ar-issue-title">{{ item.title }}</h3>

          <dl v-if="item.numbers" class="ar-numbers">
            <div><dt>报告原值</dt><dd>{{ item.numbers.printed }}</dd></div>
            <div><dt>机器复算值</dt><dd>{{ item.numbers.computed }}</dd></div>
            <div class="is-diff"><dt>差值</dt><dd>{{ item.numbers.difference }}</dd></div>
          </dl>

          <p v-if="item.reason" class="ar-issue-reason">{{ item.reason }}</p>

          <div v-if="item.pages.length" class="ar-issue-pages">
            <button v-for="page in item.pages" :key="page" type="button" class="ar-page-pill"
              :class="{ on: page === filters.page }" @click.stop="emit('jump', page)">
              第 {{ page }} 页<span v-if="isPrimary(item, page)"> · 主证据</span>
            </button>
          </div>

          <template v-if="item.itemId === selectedId">
            <blockquote v-for="quote in quotesOf(item)" :key="quote.pageNo" class="ar-quote">
              <span class="ar-quote-page">第 {{ quote.pageNo }} 页</span>
              <p>{{ quote.quote }}</p>
            </blockquote>
          </template>

          <p v-if="item.suggestedAction && item.itemId === selectedId" class="ar-issue-action">
            <strong>建议处置</strong>{{ item.suggestedAction }}
          </p>

          <div v-if="item.itemId === selectedId" class="ar-verdict" @click.stop>
            <button type="button" class="ar-verdict-button accept"
              :class="{ on: item.decision?.decision === 'CONFIRMED' }"
              :disabled="pendingId === item.itemId"
              @click="emit('decide', item, 'CONFIRMED')">
              <Check :size="14" aria-hidden="true" />确认采纳
            </button>
            <button type="button" class="ar-verdict-button dismiss"
              :class="{ on: item.decision?.decision === 'DISMISSED' }"
              :disabled="pendingId === item.itemId"
              @click="emit('decide', item, 'DISMISSED')">
              <X :size="14" aria-hidden="true" />误报驳回
            </button>
            <button type="button" class="ar-verdict-button check"
              :class="{ on: item.decision?.decision === 'NEEDS_CHECK' }"
              :disabled="pendingId === item.itemId"
              @click="emit('decide', item, 'NEEDS_CHECK')">
              <HelpCircle :size="14" aria-hidden="true" />待核实
            </button>
          </div>
        </article>
      </li>
    </ul>
  </aside>
</template>
