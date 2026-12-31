<script setup lang="ts">
import { computed, inject, ref, watch } from 'vue'
import { filingPdfPagesKey } from '../lib/filingPdfPages'
import { filingLogicalPage, filingPdfPage, isFilingPdf } from '../lib/filingReviewEvidence'
import { filingAuditScopeLabels } from '../lib/domain'
import type { FilingRuleEvidence } from '../lib/domain'

const props = withDefaults(defineProps<{
  evidence: FilingRuleEvidence
  paragraph?: string
  active?: boolean
  unavailable?: boolean
  accessible?: boolean
  label?: string
  reviewRange?: boolean
  showExcerpt?: boolean
  compact?: boolean
  excerpts?: string[]
}>(), { accessible: true })
const emit = defineEmits<{ select: [evidence: FilingRuleEvidence] }>()
const attachment = computed(() => props.evidence.fileName ||
  (props.evidence.scopeId && filingAuditScopeLabels[props.evidence.scopeId]) || props.label || '备案原件')
const pdf = computed(() => isFilingPdf(props.evidence))
const index = inject(filingPdfPagesKey, null)
const chip = ref<HTMLElement>()
const page = computed(() => pdf.value ? filingPdfPage(props.evidence) : undefined)
const url = computed(() => page.value && props.accessible && index ? index.resolve(props.evidence) : '')
const pages = computed(() => index?.pages.get(url.value))
const logical = computed(() => page.value && filingLogicalPage(page.value, pages.value))
const outOfRange = computed(() => Boolean(page.value && pages.value?.total && page.value > pages.value.total))
const disabled = computed(() => !props.evidence.attachmentId || !props.accessible ||
  !page.value || outOfRange.value || Boolean(index && !url.value))
const missingLabel = computed(() => {
  if (outOfRange.value) return '超出范围'
  if ((index && !url.value) || pages.value?.total === 0) return '不可用'
  return url.value && !pages.value ? '读取中' : '未标注'
})

// 折叠的核验回执和屏幕外的结论不预读附件。
watch([chip, url, () => index?.active.value, pages], ([element, address, active, known], _, cleanup) => {
  if (!element || !index || !address || address === active || known) return
  if (typeof IntersectionObserver === 'undefined') return void index.request(address)
  const observer = new IntersectionObserver(entries => {
    if (address === url.value && element === chip.value && entries.some(entry => entry.isIntersecting)) {
      observer.disconnect()
      void index.request(address)
    }
  })
  observer.observe(element)
  cleanup(() => observer.disconnect())
}, { flush: 'post' })
const position = computed(() => {
  const { location, kind, wordAnchor } = props.evidence
  if (kind && kind !== 'text') return location || '图像'
  const paragraph = wordAnchor?.paragraph || location.match(/^第\s*(\d+)\s*段/)?.[1]
  if (paragraph) return `第${paragraph}段`
  return location || (props.reviewRange ? '打开原件' : '位置待确认')
})
const anchorRole = computed(() => props.evidence.anchorRole === 'source' ? '备案表依据' :
  props.evidence.anchorRole === 'target' ? '定级报告对照依据' : '')
const shortAttachment = computed(() => attachment.value.split(/[\/\\]/u).at(-1)?.trim())
const compactRole = computed(() => props.label || (props.evidence.anchorRole === 'source' ? '备案表' :
  props.evidence.anchorRole === 'target' ? '报告对照' : props.reviewRange ? '查阅' :
  props.evidence.scopeId === 'filing_form' ? '备案表' :
  props.evidence.scopeId === 'classification_report' ? '定级报告' : ''))
const tooltip = computed(() => [...new Set([attachment.value, anchorRole.value, props.label, props.evidence.location || position.value,
  props.evidence.quote || props.evidence.previewText, ...(props.excerpts ?? [])].filter(Boolean))].join('\n'))
</script>

<template>
  <span v-if="pdf" ref="chip" class="pdf-citation" :class="{ compact }">
    <span v-if="logical">物理页 {{ page }}</span>
    <button type="button" class="evidence-button pdf-page" :class="{ compact }"
      :disabled="disabled" :aria-pressed="Boolean(active)" :title="attachment"
      :data-current-citation="active ? '' : undefined"
      @click="emit('select', evidence)">{{ logical ? '逻辑页 ' + logical : '物理页 ' + (page ?? '未知') }}</button>
    <span v-if="!logical">逻辑页 {{ missingLabel }}</span>
  </span>
  <button v-else type="button" class="evidence-button" :class="{ compact }" :data-review-citation="paragraph" :aria-pressed="Boolean(active)"
    :data-current-citation="active ? '' : undefined" :disabled="!evidence.attachmentId || accessible === false"
    :title="tooltip" @click="emit('select', evidence)">
    <span v-if="compact" class="citation-label">
      <span v-if="compactRole" class="citation-role">{{ compactRole }}</span>
      <span class="citation-file">{{ shortAttachment }}</span>
      <span class="citation-position">{{ position }}</span>
    </span>
    <span v-else class="citation-label">{{ attachment }} · {{ position }}</span>
    <span v-if="anchorRole && !compact" class="citation-quote">{{ anchorRole }}</span>
    <span v-if="compact && excerpts?.length" class="citation-quote">{{ excerpts.join('；') }}</span>
    <span v-else-if="evidence.quote && !reviewRange" class="citation-quote">{{ evidence.quote }}</span>
  </button>
  <details v-if="!pdf && !compact && showExcerpt && (evidence.quote || evidence.previewText)" class="citation-excerpt">
    <summary>{{ evidence.quote ? '原文摘录' : '查阅摘录' }}</summary>
    <blockquote>{{ evidence.quote || evidence.previewText }}</blockquote>
  </details>
  <small v-if="!pdf && active && unavailable" class="muted" role="status">这处原文暂时无法定位，请核对预审记录。</small>
</template>

<style scoped>
.evidence-button {
  position: relative;
  display: inline-block;
  max-width: 100%;
  min-height: 28px;
  padding: .2rem .5rem;
  text-align: start;
  font-size: .83rem;
  color: var(--review-accent, #274b79);
  background: #f3f7fc;
  border: 1px solid #e0e9f3;
  border-radius: 5px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: middle;
}
.evidence-button.compact { min-height: 26px; padding: .12rem .42rem; font-size: .78rem; }
.compact .citation-label { display: flex; align-items: baseline; gap: .3rem; min-width: 0; }
.compact .citation-label > span { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.citation-role { max-width: 6.5em; font-weight: 600; }
.citation-file { max-width: 12em; }
.citation-position { max-width: 8.5em; color: #47627d; }
.citation-quote { position: absolute; inset: 0 auto auto 0; width: 1px; height: 1px;
  overflow: hidden; clip-path: inset(50%); }
.citation-excerpt { margin: .2rem 0 .35rem; font-size: .83rem; }
.citation-excerpt summary { cursor: pointer; color: var(--review-accent, #274b79); }
.citation-excerpt blockquote { margin: .2rem 0 0; padding: .3rem .5rem; border-inline-start: 2px solid #c8d9ec; }
.evidence-button:hover, .evidence-button[aria-pressed='true'] { background: #eaf2ff; border-color: #7fa9e8; }
.pdf-citation { display: inline-flex; align-items: center; flex-wrap: wrap; gap: .35rem;
  font-size: .83rem; color: #47627d; max-width: 100%; }
.pdf-citation.compact { font-size: .78rem; }
.pdf-page { white-space: normal; overflow-wrap: anywhere; }
.pdf-page:not(:disabled) { text-decoration: underline; text-underline-offset: .15em; }
</style>
