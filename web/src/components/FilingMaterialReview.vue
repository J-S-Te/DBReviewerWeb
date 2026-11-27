<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { ListChecks, Quote, RefreshCw } from '@lucide/vue'
import { api, ApiError, errorText, isAbort } from '../lib/api'
import { formatTime } from '../lib/domain'
import type { Attachment, FilingMaterialReview, FilingReviewItem, FilingReviewStatus,
  FilingRuleCheck, FilingRuleEvidence, FilingRuleReview } from '../lib/domain'
import { canPreviewWord, reviewRows, wordEvidenceTarget, type WordEvidenceTarget } from '../lib/filingReviewEvidence'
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
const connector = shallowRef<{ path: string; x: number; y: number; endX: number; endY: number }>()
const connectorGradient = useId()
let frame = 0
let resize: ResizeObserver | undefined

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
  connector.value = undefined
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
  queueLink()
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
  cancelAnimationFrame(frame)
  frame = requestAnimationFrame(drawLink)
}

/**
 * 用途 根据当前可见的文字与批注位置绘制连线。
 * 参数 无。
 * 返回值 无，任一端滚出面板时清除连线。
 */
function drawLink() {
  connector.value = undefined
  const root = workspace.value
  const origin = root?.querySelector('[data-review-anchor]')
  const destination = root?.querySelector('[data-current-citation]')
  if (!root || !origin || !destination) return
  const a = origin.getBoundingClientRect()
  const b = destination.getBoundingClientRect()
  if (!visibleInPane(origin, a) || !visibleInPane(destination, b) || a.right >= b.left) return
  const area = root.getBoundingClientRect()
  const x = a.right - area.left
  const y = a.top + a.height / 2 - area.top
  const endX = b.left - area.left
  const endY = b.top + b.height / 2 - area.top
  const bend = (endX - x) * 0.46
  const path = `M ${x} ${y} C ${x + bend} ${y}, ${endX - bend} ${endY}, ${endX} ${endY}`
  connector.value = { path, x, y, endX, endY }
}

/**
 * 用途 核对连线端点是否仍在各自可滚动面板内。
 * 参数 node 是端点元素，bounds 是端点矩形。
 * 返回值 端点的垂直中心可见时为真。
 */
function visibleInPane(node: Element, bounds: DOMRect) {
  const pane = node.closest('[data-review-scroll]')?.getBoundingClientRect()
  const midpoint = bounds.top + bounds.height / 2
  return pane && midpoint >= pane.top && midpoint <= pane.bottom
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
        :attachment="activeAttachment" :target="target" @select-attachment="chooseAttachment"
        @return-to-citation="returnToCitation" @geometry="queueLink" />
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
        <div ref="commentPane" class="review-scroll" data-review-scroll tabindex="0" aria-label="逐项审核批注">
          <p v-if="form && !rows.length" class="review-empty muted" role="status">当前附件暂无关联的审核批注。</p>
          <ol v-if="rows.length" class="review-items">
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
      <svg v-if="connector" class="review-connector" aria-hidden="true" focusable="false">
        <defs>
          <linearGradient :id="connectorGradient" gradientUnits="userSpaceOnUse"
            :x1="connector.x" :x2="connector.endX">
            <stop stop-color="#087e9c" />
            <stop offset="100%" stop-color="#315cc6" />
          </linearGradient>
        </defs>
        <path :d="connector.path" class="connector-track" />
        <path :d="connector.path" class="connector-line" :stroke="'url(#' + connectorGradient + ')'" />
        <circle :cx="connector.x" :cy="connector.y" r="4" fill="#087e9c" />
        <circle :cx="connector.endX" :cy="connector.endY" r="4" fill="#315cc6" />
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
.connector-track { stroke: #f7fbff; stroke-width: 7; }
.connector-line { stroke-width: 2.4; }
.review-connector circle { stroke: white; stroke-width: 1.7; }
@media (min-width: 861px) {
  .review-workspace { grid-template-columns: minmax(0, 1.45fr) minmax(0, 1fr); }
}
@media (max-width: 860px) {
  .material-review { --review-pane-height: 55dvh; }
  .review-connector { display: none; }
}
</style>
