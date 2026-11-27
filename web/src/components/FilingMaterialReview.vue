<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { ListChecks, Quote, RefreshCw } from '@lucide/vue'
import { api, ApiError, errorText, isAbort } from '../lib/api'
import { formatTime } from '../lib/domain'
import type { Attachment, FilingMaterialReview, FilingReviewItem, FilingReviewStatus,
  FilingRuleCheck, FilingRuleEvidence, FilingRuleReview } from '../lib/domain'
import { canPreviewWord, reviewRows, wordEvidenceTarget, wordParagraphKey,
  type WordEvidenceTarget } from '../lib/filingReviewEvidence'
import FilingReviewDocument from './FilingReviewDocument.vue'

const props = defineProps<{
  path: string; revision: string; attachments: Attachment[]
  checks?: FilingRuleCheck[]; source?: 'deepseek' | 'local_rules'
}>()
const emit = defineEmits<{ refresh: [] }>()
type Draft = { status: FilingReviewStatus; remark: string; saving: boolean; failure: string }
type Row = FilingReviewItem & { draft: Draft }
const form = ref<{ materialRevision: number; items: Row[] }>()
const loading = ref(false)
const failure = ref('')
let requests = new AbortController()
const attachmentId = ref('')
const showAll = ref(false)
const target = shallowRef<WordEvidenceTarget>()
const activeAttachment = computed(() => props.attachments.find(file => file.id === attachmentId.value) ??
  props.attachments.find(file => canPreviewWord(file)) ?? props.attachments[0])
const checks = computed(() => new Map(props.checks?.map(check => [check.ruleId, check])))
const rows = computed(() => reviewRows(form.value?.items ?? [], checks.value,
  showAll.value ? undefined : activeAttachment.value, target.value?.member))
const saving = computed(() => form.value?.items.some(item => item.draft.saving))
const checkLabels = { pass: '通过', fail: '不通过', manual: '待人工核实', not_applicable: '不适用' }
const reviewedCount = computed(() => form.value?.items.filter(item => item.review && item.review.status !== 'pending').length ?? 0)
const selection = shallowRef<{ rule: string; index: number; evidence: FilingRuleEvidence }>()
const workspace = ref<HTMLElement>()
const commentPane = ref<HTMLElement>()
const commentList = ref<HTMLOListElement>()
type VisibleCitation = {
  id: string; ruleId: string; anchor: string; source: DOMRect; x: number; y: number; active: boolean
}
type Connector = {
  id: string; ruleId: string; anchor: string; path: string; x: number; y: number; endX: number; endY: number
  active: boolean; outside?: 'above' | 'below'
}
const connectors = shallowRef<Connector[]>([])
const connectorColors = {
  pending: { start: '#087e9c', end: '#315cc6' },
  pass: { start: '#13814a', end: '#22853d' },
  fail: { start: '#c32f47', end: '#b52239' },
} satisfies Record<FilingReviewStatus, { start: string; end: string }>
const reviewStatuses = computed(() => new Map(
  form.value?.items.map(item => [item.ruleId, item.draft.status]),
))
const coloredConnectors = computed(() => connectors.value.map(link => {
  const status = reviewStatuses.value.get(link.ruleId) ?? 'pending'
  return { ...link, status, color: connectorColors[status] }
}))
const linkedAnchors = computed<ReadonlySet<string>>(previous => {
  const current = new Set(connectors.value.filter(link => !link.outside).map(link => link.anchor))
  return previous?.size === current.size && [...current].every(anchor => previous.has(anchor)) ? previous : current
})
const connectorGradient = useId()
let frame = 0
let resize: ResizeObserver | undefined
let followPending = false

/**
 * 用途 激活某条审核依据，并将相应附件交给原文预览。
 * 参数 rule、index、evidence 为审核项、该项内的依据顺序和实际出处。
 * 返回值 无。
 */
async function selectEvidence(rule: string, index: number, evidence: FilingRuleEvidence) {
  selection.value = { rule, index, evidence }
  target.value = wordEvidenceTarget(evidence, props.attachments)
  if (target.value) {
    attachmentId.value = target.value.attachment.id
    showAll.value = false
  }
  await nextTick()
  workspace.value?.querySelector<HTMLElement>('[data-current-citation]')?.scrollIntoView({ block: 'nearest' })
  queueLink()
}

/**
 * 用途 清除此前的原文锚点、批注激活态与连线。
 * 参数 无。
 * 返回值 无。
 */
function clearCitation() {
  selection.value = target.value = undefined
  connectors.value = []
}

/**
 * 用途 为当前附件中可定位的审核依据生成段落标识。
 * 参数 evidence 为审核依据，包含附件标识和原始出处。
 * 返回值 当前预览可匹配的段落标识，其他附件或无段号时为空。
 */
function citationParagraph(evidence: FilingRuleEvidence) {
  const attachment = activeAttachment.value
  if (!attachment || attachment.id !== evidence.attachmentId) return
  const source = wordEvidenceTarget(evidence, [attachment])
  return wordParagraphKey(source?.member, source?.paragraph)
}

/**
 * 用途 让附件预览与批注范围切换到同一文件。
 * 参数 id 为用户选择的备案附件标识。
 * 返回值 无。
 */
function chooseAttachment(id: string) {
  clearCitation()
  attachmentId.value = id
  showAll.value = false
  if (commentPane.value) commentPane.value.scrollTop = 0
}

/**
 * 用途 在附件批注与整份备案的审核表之间切换。
 * 参数 无。
 * 返回值 无。
 */
function toggleScope() {
  showAll.value = !showAll.value
  if (commentPane.value) commentPane.value.scrollTop = 0
  followLinks()
}

/**
 * 用途 在窄屏上从文档回到正在核对的批注。
 * 参数 无。
 * 返回值 无。
 */
function returnToCitation() {
  const button = workspace.value?.querySelector<HTMLElement>('[data-current-citation]')
  button?.focus({ preventScroll: true })
  button?.scrollIntoView({ block: 'center' })
}

/**
 * 用途 将预览或批注的滚动与尺寸变化合并到下一次绘制。
 * 参数 无。
 * 返回值 无。
 */
function queueLink() {
  if (!frame) frame = requestAnimationFrame(drawLinks)
}

/**
 * 用途 在批注位置或内容变化时允许原文跟随新的可见出处。
 * 参数 无。
 * 返回值 无。
 */
function followLinks() {
  followPending = true
  queueLink()
}

/**
 * 用途 计算段落或出处在可滚动面板内的可见位置。
 * 参数 bounds、pane 分别为内容和面板的边界。
 * 返回值 可见部分的垂直中心，完全不可见时为空。
 */
function visibleMidpoint(bounds: DOMRect, pane: DOMRect) {
  const top = Math.max(bounds.top, pane.top)
  const bottom = Math.min(bounds.bottom, pane.bottom)
  return bottom > top ? (top + bottom) / 2 : undefined
}

/**
 * 用途 为视口内每条有明确段号的批注查找对应原文位置。
 * 参数 preview、comments 为原文与批注的滚动区，commentBounds 为批注可见范围。
 * 返回值 各条批注及其可定位的原文坐标。
 */
function visibleCitations(preview: HTMLElement, comments: HTMLElement, commentBounds: DOMRect) {
  const origins = new Map(Array.from(preview.querySelectorAll<HTMLElement>('[data-review-paragraph]'),
    paragraph => [paragraph.dataset.reviewParagraph, paragraph]))
  const visible: VisibleCitation[] = []
  for (const button of comments.querySelectorAll<HTMLElement>('[data-review-citation]')) {
    const anchor = button.dataset.reviewCitation
    const id = button.dataset.reviewCitationId
    const ruleId = button.dataset.reviewRule
    const origin = origins.get(anchor)
    if (!id || !ruleId || !anchor || !origin) continue
    const bounds = button.getBoundingClientRect()
    const y = visibleMidpoint(bounds, commentBounds)
    if (y === undefined) continue
    visible.push({ id, ruleId, anchor, source: origin.getBoundingClientRect(), x: bounds.left, y,
      active: button.hasAttribute('data-current-citation') })
  }
  return visible
}

/**
 * 用途 生成单条证据连线，原文滚出视口时将端点落在对应方向的边缘。
 * 参数 citation 为批注与原文坐标，pane、area 为预览面板与画布边界。
 * 返回值 曲线、端点及原文是否在可见范围。
 */
function makeConnector(citation: VisibleCitation, pane: DOMRect, area: DOMRect): Connector {
  const midpoint = visibleMidpoint(citation.source, pane)
  const outside = midpoint === undefined ? (citation.source.bottom <= pane.top ? 'above' : 'below') : undefined
  const x = citation.source.right - area.left
  const y = (midpoint ?? (outside === 'above' ? pane.top + 9 : pane.bottom - 9)) - area.top
  const endX = citation.x - area.left
  const endY = citation.y - area.top
  const bend = (endX - x) * 0.46
  const path = `M ${x} ${y} C ${x + bend} ${y}, ${endX - bend} ${endY}, ${endX} ${endY}`
  return { id: citation.id, ruleId: citation.ruleId, anchor: citation.anchor, active: citation.active,
    path, x, y, endX, endY, outside }
}

/**
 * 用途 同时绘制可见批注的连线，必要时将原文滚动到首条对应出处。
 * 参数 无。
 * 返回值 无，窄屏或不存在有效出处时清空画布。
 */
function drawLinks() {
  frame = 0
  const follow = followPending
  followPending = false
  const root = workspace.value
  const preview = root?.querySelector<HTMLElement>('[data-review-preview]')
  const comments = commentPane.value
  if (!root || !preview || !comments) return
  const pane = preview.getBoundingClientRect()
  const right = comments.getBoundingClientRect()
  if (pane.right > right.left) {
    connectors.value = []
    return
  }
  const area = root.getBoundingClientRect()
  const citations = visibleCitations(preview, comments, right).filter(citation => citation.source.right < citation.x)
  const links = citations.map(citation => makeConnector(citation, pane, area))
  const first = citations[0]
  if (follow && first && links.every(link => link.outside)) {
    const previous = preview.scrollTop
    preview.scrollTop += first.source.top - pane.top - pane.height / 3
    if (preview.scrollTop !== previous) {
      connectors.value = []
      queueLink()
      return
    }
  }
  connectors.value = links
}

/**
 * 用途 同时刷新人工审核记录与所属材料和预审状态。
 * 参数 无。
 * 返回值 无。
 */
function refresh() {
  emit('refresh')
  void load()
}

/**
 * 用途 从业务接口读取当前材料版本的 11 项和已保存的人审意见。
 * 参数 preserve 表示是否在同一材料版本的刷新中保留用户编辑。
 * 返回值 读取完成后的异步任务。
 */
async function load(preserve = true) {
  if (loading.value) return
  const operation = requests
  const path = props.path
  loading.value = true
  failure.value = ''
  try {
    const result = await api<FilingMaterialReview>(path + '/prechecks/review', { signal: operation.signal })
    if (requests !== operation) return
    const previous = form.value
    const items = result.items.map(item => {
      const old = previous?.items.find(entry => entry.ruleId === item.ruleId)
      if (preserve && previous?.materialRevision === result.materialRevision && old && dirty(old)) {
        return { ...item, draft: { ...old.draft, failure: '' } }
      }
      const draft: Draft = {
        status: item.review?.status ?? 'pending', remark: item.review?.remark ?? '', saving: false, failure: '',
      }
      return { ...item, draft }
    })
    form.value = { materialRevision: result.materialRevision, items }
  } catch (error) {
    if (requests === operation && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (requests === operation) loading.value = false
  }
}

/**
 * 用途 判断当前项是否有待保存的审核修改。
 * 参数 item 是服务端当前保存的审核。
 * 返回值 结论或备注与保存值不同时为真。
 */
function dirty(item: Row) {
  return item.draft.status !== (item.review?.status ?? 'pending') ||
    item.draft.remark.trim() !== (item.review?.remark ?? '')
}

/**
 * 用途 保存单项人工审核，同时核对材料版本和意见版本。
 * 参数 item 为当前编辑的规则行。
 * 返回值 保存完成后的异步任务。
 */
async function save(item: Row) {
  const draft = item.draft
  const current = form.value
  if (!current || draft.saving || !dirty(item)) return
  const operation = requests
  draft.saving = true
  draft.failure = ''
  try {
    const result = await api<FilingRuleReview>(props.path + '/prechecks/review/' + encodeURIComponent(item.ruleId), {
      method: 'PUT', signal: operation.signal,
      body: { status: draft.status, remark: draft.remark, materialRevision: current.materialRevision,
        expectedVersion: item.review?.version ?? 0 },
    })
    if (requests !== operation || form.value !== current) return
    item.review = result
    draft.status = result.status
    draft.remark = result.remark
  } catch (error) {
    if (requests !== operation || isAbort(error)) return
    draft.failure = error instanceof ApiError && error.status === 409
      ? '材料或审核意见已更新。请重新读取后核对再保存。'
      : errorText(error)
  } finally {
    if (requests === operation) draft.saving = false
  }
}

watch(() => [props.path, props.revision], () => {
  clearCitation()
  requests.abort()
  requests = new AbortController()
  form.value = undefined
  loading.value = false
  void load(false)
}, { immediate: true })
watch(() => props.path, () => chooseAttachment(''))
watch(rows, followLinks, { flush: 'post' })
watch(commentList, (list, previous) => {
  if (previous) resize?.unobserve(previous)
  if (list) resize?.observe(list)
})
watch(() => props.checks, () => {
  const chosen = selection.value
  if (!chosen) return
  const current = checks.value.get(chosen.rule)?.evidence?.[chosen.index]
  const { attachmentId, fileName, location, quote, kind } = chosen.evidence
  if (current?.attachmentId !== attachmentId || current.fileName !== fileName ||
    current.location !== location || current.quote !== quote || current.kind !== kind) clearCitation()
})
onMounted(() => {
  resize = new ResizeObserver(queueLink)
  if (workspace.value) resize.observe(workspace.value)
  if (commentList.value) resize.observe(commentList.value)
})
onBeforeUnmount(() => {
  requests.abort()
  resize?.disconnect()
  cancelAnimationFrame(frame)
})
</script>

<template>
  <div class="material-review">
    <div class="review-heading">
      <h3>逐项审核</h3>
      <span v-if="form" class="muted">{{ reviewedCount }} / {{ form.items.length }} 项已人工审核</span>
      <button type="button" class="button neutral small" :disabled="loading || saving"
        @click="refresh"><RefreshCw :size="15" aria-hidden="true" />重新读取</button>
    </div>
    <p v-if="failure" class="form-message error-message" role="alert">{{ failure }}</p>
    <p v-if="loading && !form" class="hint-row" role="status">正在读取逐项审核…</p>
    <div ref="workspace" class="review-workspace" @scroll.capture="queueLink">
      <FilingReviewDocument :key="revision" :path="path" :attachments="attachments"
        :attachment="activeAttachment" :target="target" :linked-anchors="linkedAnchors"
        @select-attachment="chooseAttachment" @return-to-citation="returnToCitation" @geometry="followLinks" />
      <section class="review-comments" aria-labelledby="review-comments-title">
        <header class="review-toolbar">
          <div class="review-toolbar-title">
            <ListChecks :size="19" aria-hidden="true" />
            <div>
              <h3 id="review-comments-title">审核批注</h3>
              <p v-if="form" class="muted" aria-live="polite">
                {{ showAll || !activeAttachment ? '全部审核项' : '当前附件' }} · {{ rows.length }} 项
              </p>
            </div>
          </div>
          <button v-if="form && activeAttachment" type="button" class="button neutral small scope-button"
            @click="toggleScope">{{ showAll ? '返回当前附件' : '查看全部批注' }}</button>
        </header>
        <div ref="commentPane" class="review-scroll" data-review-scroll tabindex="0" aria-label="逐项审核批注"
          @scroll.passive="followLinks">
          <p v-if="form && !rows.length" class="review-empty muted" role="status">当前附件暂无关联的审核批注。</p>
          <ol v-if="rows.length" ref="commentList" class="review-items">
            <li v-for="{ item, check, citations } in rows" :key="item.ruleId" class="review-item">
              <div class="review-row">
                <div class="review-main">
                  <div class="review-rule">
                    <h4>{{ item.title }}</h4>
                    <p class="muted">{{ item.method }}</p>
                  </div>
                  <div class="review-rule-result">
                    <template v-if="check">
                      <strong class="review-status" :data-status="check.status">
                        {{ source === 'deepseek' ? 'AI 预审' : '规则预审' }} · {{ checkLabels[check.status] }}
                      </strong>
                      <p>{{ check.message }}</p>
                      <ul v-if="citations.length" class="review-evidence" aria-label="审核依据">
                        <li v-for="{ evidence, index } in citations" :key="index">
                          <button type="button" class="evidence-button"
                            :data-review-citation="citationParagraph(evidence)"
                            :data-review-citation-id="item.ruleId + ':' + index"
                            :data-review-rule="item.ruleId"
                            :aria-pressed="selection?.rule === item.ruleId && selection?.index === index"
                            :data-current-citation="selection?.rule === item.ruleId && selection?.index === index
                              ? '' : undefined"
                            @click="selectEvidence(item.ruleId, index, evidence)">
                            <strong><Quote :size="14" aria-hidden="true" />{{ evidence.fileName }} · {{ evidence.location }}</strong>
                            <span>{{ evidence.quote }}</span>
                          </button>
                          <small v-if="selection?.rule === item.ruleId && selection?.index === index && !target"
                            class="muted" role="status">当前备案已无此附件，请核对预审记录。</small>
                        </li>
                      </ul>
                    </template>
                    <strong v-else class="review-status muted">待预审</strong>
                  </div>
                </div>
                <div class="review-input">
                  <label>
                    <span>人工审核</span>
                    <select v-model="item.draft.status" :disabled="item.draft.saving">
                      <option value="pending">未审核</option>
                      <option value="pass">通过</option>
                      <option value="fail">不通过</option>
                    </select>
                  </label>
                  <label>
                    <span>人工备注</span>
                    <textarea v-model="item.draft.remark" rows="2" maxlength="2000" :disabled="item.draft.saving" />
                  </label>
                  <div class="review-save">
                    <button type="button" class="button neutral small"
                      :disabled="loading || item.draft.saving || !dirty(item)"
                      @click="save(item)">{{ item.draft.saving ? '保存中' : '保存本项' }}</button>
                    <small v-if="item.review" class="muted">
                      {{ item.review.reviewer }} · {{ formatTime(item.review.reviewedAt) }}
                    </small>
                  </div>
                  <p v-if="item.draft.failure" class="form-message error-message" role="alert">{{ item.draft.failure }}</p>
                </div>
              </div>
            </li>
          </ol>
        </div>
      </section>
      <svg v-if="connectors.length" class="review-connector" aria-hidden="true" focusable="false">
        <defs>
          <linearGradient v-for="(color, status) in connectorColors" :key="status"
            :id="connectorGradient + '-' + status" gradientUnits="userSpaceOnUse" x1="48%" x2="64%">
            <stop :stop-color="color.start" />
            <stop offset="100%" :stop-color="color.end" />
          </linearGradient>
        </defs>
        <g v-for="link in coloredConnectors" :key="link.id" :data-review-connection="link.id"
          :class="{ 'connector-active': link.active, 'connector-outside': link.outside }">
          <path :d="link.path" class="connector-track" />
          <path :d="link.path" class="connector-line"
            :stroke="'url(#' + connectorGradient + '-' + link.status + ')'" />
          <path v-if="link.outside" class="connector-direction" d="M -4 2 L 0 -2 L 4 2"
            :stroke="link.color.start"
            :transform="`translate(${link.x} ${link.y}) scale(1 ${link.outside === 'above' ? 1 : -1})`" />
          <circle v-else :cx="link.x" :cy="link.y" r="4" :fill="link.color.start" class="connector-endpoint" />
          <circle :cx="link.endX" :cy="link.endY" r="4" :fill="link.color.end" class="connector-endpoint" />
        </g>
      </svg>
    </div>
  </div>
</template>

<style scoped>
.material-review { margin-block-start: 1rem; --review-toolbar-height: 4rem;
  --review-pane-height: clamp(27rem, 68dvh, 56rem); --review-accent: #285bb5;
  --review-border: #cfdeec; --review-panel: #f8fbff; }
.review-heading, .review-save { display: flex; flex-wrap: wrap; align-items: center; gap: .65rem; }
.review-heading { min-height: 2.5rem; margin-block-end: .65rem; }
.review-heading h3, .review-rule h4, .review-item p { margin: 0; }
.review-heading button { margin-inline-start: auto; }
.review-workspace { position: relative; display: grid; align-items: start; gap: 1.35rem; }
.review-comments { min-width: 0; border: 1px solid var(--review-border); border-radius: 14px;
  background: #eef4fb; overflow: hidden; box-shadow: 0 6px 18px #1734590d; }
.review-toolbar, .review-toolbar-title { display: flex; align-items: center; gap: .65rem; }
.review-toolbar { justify-content: space-between; flex-wrap: wrap; min-height: var(--review-toolbar-height);
  padding: .6rem .9rem; background: var(--review-panel); border-bottom: 1px solid var(--review-border); }
.review-toolbar-title > svg { color: var(--review-accent); flex: none; }
.review-toolbar h3, .review-toolbar p { margin: 0; }
.review-toolbar h3 { font-size: 1rem; }
.review-toolbar p { margin-block-start: .1rem; font-size: .8rem; }
.scope-button { color: var(--review-accent); }
.review-scroll { height: var(--review-pane-height); overflow: auto; scrollbar-gutter: stable; }
.review-empty { margin: .85rem; padding: 1rem; border: 1px dashed var(--review-border); border-radius: 9px; }
.review-items { display: grid; gap: .7rem; list-style: none; margin: 0; padding: .8rem; }
.review-item { min-width: 0; padding: .9rem 1rem; background: var(--surface, #fff);
  border: 1px solid var(--review-border); border-radius: 11px; box-shadow: 0 2px 7px #1734590b; }
.review-item:has([data-current-citation]) { border-color: #80a7e4; box-shadow: inset 3px 0 #3771cd, 0 3px 12px #254b8720; }
.review-row { display: grid; gap: .8rem; }
.review-rule, .review-rule-result { min-width: 0; overflow-wrap: anywhere; }
.review-rule h4 { font-size: 1rem; }
.review-rule p { margin-block-start: .25rem; font-size: .88rem; line-height: 1.55; }
.review-rule-result { margin-block-start: .65rem; }
.review-rule-result > p { margin-block-start: .3rem; line-height: 1.55; }
.review-status { display: inline-block; padding: .16rem .45rem; border-radius: 5px;
  font-size: .8rem; background: #edf2f8; }
.review-status[data-status="fail"] { color: #9b2437; background: #fff0f0; }
.review-status[data-status="pass"] { color: #176346; background: #eaf7f1; }
.review-status[data-status="manual"] { color: #7f5319; background: #fdf3da; }
.review-input { display: grid; gap: .45rem; padding-block-start: .65rem; border-top: 1px solid #e2eaf3; }
.review-input label { display: grid; gap: .24rem; min-width: 0; }
.review-input label span { font-size: .86rem; font-weight: 600; }
.review-input select { max-width: 14rem; }
.review-input textarea { width: 100%; }
.review-evidence { display: grid; list-style: none; gap: .45rem; margin: .55rem 0 0; padding: 0; }
.evidence-button { display: grid; width: 100%; gap: .24rem; padding: .5rem .6rem; text-align: start;
  color: #274b79; background: #f3f7fc; border: 1px solid #e0e9f3; border-radius: 7px; overflow-wrap: anywhere; }
.evidence-button strong { font-size: .86rem; }
.evidence-button svg { vertical-align: -.16em; margin-inline-end: .3rem; }
.evidence-button span { color: var(--muted, #41576a); }
.evidence-button:hover, .evidence-button[aria-pressed="true"] { background: #eaf2ff; border-color: #7fa9e8; }
.review-connector { position: absolute; inset: 0; width: 100%; height: 100%; pointer-events: none; z-index: 1; }
.review-connector path { fill: none; stroke-linecap: round; }
.connector-track { stroke: #f7fbff; stroke-width: 5; }
.connector-line { stroke-width: 2; }
.connector-active .connector-line { stroke-width: 3; }
.connector-outside { opacity: .72; }
.connector-outside .connector-line { stroke-dasharray: 4 4; }
.connector-direction { stroke-width: 2; stroke-linejoin: round; }
.review-connector circle { stroke: white; stroke-width: 1.7; }
@media (min-width: 861px) {
  .review-workspace { grid-template-columns: minmax(0, 1.45fr) minmax(0, 1fr); }
}
@media (max-width: 860px) {
  .material-review { --review-pane-height: 55dvh; }
  .review-connector { display: none; }
}
</style>
