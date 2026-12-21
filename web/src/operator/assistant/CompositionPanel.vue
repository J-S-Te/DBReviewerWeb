<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { ArrowUpRight, ChevronDown, FilePenLine, ListChecks, ShieldCheck } from '@lucide/vue'
import type { NumberedPage } from './batch'
import type { TaskIssue } from './closure'
import { materialSources } from './composition'
import { assistantRequest, conflictingObjects, type Guide, type MaterialItem, type Values } from './fields'

const props = defineProps<{
  objectIndex: number
  guides: Guide[]; values: Values; pages: NumberedPage[]; mode: 'draft_set' | 'selfcheck'
}>()
const emit = defineEmits<{ findings: [rows: TaskIssue[]]; apply: [delta: Values]; locate: [id: string, index?: number] }>()
const labels: Record<string,string> = {
  audience: '服务对象', scope: '范围', quantity: '数量与单位', polarity: '肯否表述',
  damage: '损害描述', data: '数据类别',
}
const draft = computed(() => props.mode === 'draft_set')
const fields = computed(() => new Map(props.guides.map(g => [g.fieldId, g])))
const conflict = computed(() => conflictingObjects(fields.value, props.values))
const documents = computed(() => {
  const rows = materialSources(props.guides, props.pages)
  return [
    { title: '备案表', rows: rows.filter(s => fields.value.get(s.fieldId)?.docType === 'filing_form') },
    { title: '定级报告', rows: rows.filter(s => fields.value.get(s.fieldId)?.docType === 'grading_report') },
  ].filter(doc => doc.rows.length)
})
// 只允许发送能在分组内看到、逐行取消的内容。
const sources = computed(() => documents.value.flatMap(doc => doc.rows))
const lookup = computed(() => new Map(sources.value.map(s => [s.key, s])))
const selected = ref(sources.value.map(s => s.key))
const chosen = computed(() => sources.value.filter(s => selected.value.includes(s.key)))
const size = computed(() => chosen.value.reduce((count, src) => count + Array.from(src.value).length, 0))
const authorized = ref(false)
const busy = ref(false)
const error = ref('')
const result = ref<{items: MaterialItem[]; discarded: number}>()
const picked = ref<string[]>([])
const missing = computed(() => props.guides.filter(g => g.materialRole === 'draft' &&
  !props.values[g.fieldId]?.trim() && !result.value?.items.some(item => item.fieldId === g.fieldId)))
const delta = computed(() => Object.fromEntries((result.value?.items ?? [])
  .filter(item => item.text && picked.value.includes(item.fieldId))
  .map(item => [item.fieldId, item.text!])))
const abort = new AbortController()
onScopeDispose(() => abort.abort())
watch([selected, sources], () => {
  authorized.value = false
  result.value = undefined
  error.value = ''
})

/**
 * 用途 将一次明确授权绑定到用户所见的原文快照，只呈现来源可核对的结果。
 * 参数 无。
 * 返回值 异步任务，取消或范围变化时丢弃结果，失败时不重试。
 */
async function request() {
  if (!authorized.value || busy.value || conflict.value) return
  const sent = chosen.value
  busy.value = true
  authorized.value = false
  error.value = ''
  result.value = undefined
  picked.value = []
  try {
    const contextValues = Object.fromEntries(sent.map(s => [s.key, s.value]))
    const output = await assistantRequest('compose', { action: props.mode, contextValues }, abort.signal, true)
    if (abort.signal.aborted || sent !== chosen.value) return
    if (!Array.isArray(output.items) || output.items.some(item =>
      !item.evidence?.length || item.evidence.some(ref =>
        !ref.quote || !contextValues[ref.fieldId]?.includes(ref.quote)) ||
      (draft.value ? !item.text || fields.value.get(item.fieldId)?.materialRole !== 'draft'
        : !item.code || !Object.hasOwn(labels, item.code) || !contextValues[item.fieldId]))) {
      throw new Error('无法核实来源，未采用本次结果。')
    }
    result.value = output
    if (!draft.value) {
      emit('findings', output.items.map(item => {
        const source = lookup.value.get(item.fieldId)!
        return {
          objectIndex: props.objectIndex, fieldId: source.fieldId,
          slot: source.fieldId.startsWith('form_t6_') ? props.pages[source.index]?.slot : undefined,
          category: '待核实', origin: '跨材料自查',
          message: '请核对' + labels[item.code!] + '的表述差异',
          evidence: item.evidence.map(ref => lookup.value.get(ref.fieldId)!.label + ' · ' + ref.quote),
        }
      }))
    }
  } catch (reason) {
    if (!abort.signal.aborted) error.value = reason instanceof Error ? reason.message : '暂时无法处理'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="compose">
    <header>
      <h2>
        <FilePenLine v-if="draft" :size="22" aria-hidden="true" />
        <ListChecks v-else :size="22" aria-hidden="true" />
        {{ draft ? '整套材料起草' : '跨材料 AI 自查' }}
      </h2>
      <p>{{ draft ? '根据所选原文起草备案表与报告正文，逐段确认后填入。不会代填等级、日期或审批意见。'
        : '比对服务对象、业务范围、数量、肯否表述、损害程度和数据类别。仅供自查，不能代替监管审核。' }}</p>
    </header>
    <p v-if="conflict" role="alert">当前对象名称不一致，请先核对表二和报告中的名称。</p>
    <p v-else-if="!sources.length">尚无适合关联的内容。请先填写业务、服务或数据情况。</p>
    <details v-else class="scope" :open="!result">
      <summary>
        <ChevronDown :size="16" aria-hidden="true" />
        本次外发内容
        <span aria-live="polite">已选 {{ chosen.length }} 项，共 {{ size }} 字</span>
      </summary>
      <div class="toolbar">
        <p>仅列出当前对象的可用栏位，请核对原文并脱敏。</p>
        <div class="bulk">
          <button type="button" class="text-action" :disabled="busy || chosen.length === sources.length"
            @click="selected = sources.map(s => s.key)">全部选择</button>
          <button type="button" class="text-action" :disabled="busy || !chosen.length"
            @click="selected = []">全部取消</button>
        </div>
      </div>
      <div class="selection">
        <fieldset v-for="doc in documents" :key="doc.title" :disabled="busy">
          <legend>{{ doc.title }}<span>{{ doc.rows.length }} 项</span></legend>
          <label v-for="s in doc.rows" :key="s.key" class="source">
            <input v-model="selected" type="checkbox" :value="s.key" :disabled="busy">
            <b>{{ s.label }}</b>
            <span>{{ s.value }}</span>
          </label>
        </fieldset>
      </div>
      <p class="privacy">
        <ShieldCheck :size="15" aria-hidden="true" />
        已排除证明图片、联系方式栏、疑似敏感或过长的文本。
      </p>
      <div class="actions">
        <p v-if="size > 10000 || chosen.length > 80" role="alert">请缩小范围至 80 项、1 万字内。</p>
        <p v-else-if="chosen.length < (draft ? 1 : 2)" role="status">至少选 {{ draft ? 1 : 2 }} 项。</p>
        <label v-else>
          <input v-model="authorized" type="checkbox" :disabled="busy">
          <span>我已核对并同意仅将所选内容发送至 AI 模型用于本次{{ draft ? '起草' : '自查' }}</span>
        </label>
        <button type="button" class="button primary" :disabled="busy || !authorized" @click="request">
          {{ busy ? '处理中…' : draft ? '生成材料初稿' : '查找表述差异' }}
        </button>
      </div>
    </details>
    <p v-if="error" role="alert">{{ error }}</p>
    <div role="status" class="outcome">
      <strong v-if="result?.items.length">{{ draft ? '候选段落' : '待核对的表述差异' }} · {{ result.items.length }} 项</strong>
      <p v-else-if="result">{{ draft ? '没有可核实的候选段落，请补充事实。' :
        '本次没有可展示的疑点。请继续核实原件及填报内容。' }}</p>
    </div>
    <template v-if="result">
      <p v-if="result.discarded">有 {{ result.discarded }} 条结果无法核实或超出范围，已排除。</p>
      <details v-if="draft && missing.length">
        <summary>还有 {{ missing.length }} 段没有可用的初稿，查看需要补充的事实</summary>
        <p v-for="g in missing" :key="g.fieldId">
          <button type="button" class="text-action" @click="emit('locate', g.fieldId)">{{ g.section }} ↗</button>
          {{ g.howToFill }}
        </p>
      </details>
      <article v-for="(item, i) in result.items" :key="i">
        <label v-if="draft"><input v-model="picked" type="checkbox" :value="item.fieldId"
          :disabled="values[item.fieldId] === item.text">
          <b>{{ fields.get(item.fieldId)?.section }}</b></label>
        <b v-else>请核对{{ labels[item.code!] }} · {{ lookup.get(item.fieldId)?.label }}</b>
        <template v-if="draft">
          <p>原文　{{ values[item.fieldId] || '空白' }}</p><p class="candidate">候选　{{ item.text }}</p>
        </template>
        <div class="evidence">
          <button v-for="(ref, n) in item.evidence" :key="n" type="button"
            @click="emit('locate', lookup.get(ref.fieldId)!.fieldId, lookup.get(ref.fieldId)!.index)">
            <b>{{ lookup.get(ref.fieldId)?.label }} <ArrowUpRight :size="14" aria-hidden="true" /></b>
            <span>{{ ref.quote }}</span>
          </button>
        </div>
      </article>
      <button v-if="draft && result.items.length" type="button" class="button primary"
        :disabled="!picked.length" @click="emit('apply', delta)">填入勾选的 {{ picked.length }} 段</button>
    </template>
  </section>
</template>

<style scoped>
.compose {
  display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px;
  font-size: 14px; line-height: 1.6; overflow-wrap: anywhere;
}
h2, p, fieldset, legend { margin: 0; padding: 0; }
h2, .privacy, .toolbar, .bulk, .actions, .scope > summary {
  display: flex; align-items: center; gap: 8px;
}
h2 { padding-right: 32px; font-size: 20px; line-height: 1.4; }
h2 svg, .privacy svg { color: var(--primary); flex: none; }
header p { margin-top: 6px; color: var(--muted); }
summary { cursor: pointer; font-weight: 600; }
.scope > summary { flex-wrap: wrap; font-size: 15px; list-style: none; }
.scope > summary::-webkit-details-marker { display: none; }
.scope:not([open]) summary svg { transform: rotate(-90deg); }
summary span {
  font-size: 13px; font-weight: 500; color: var(--primary); background: var(--c-primary-50);
  border-radius: var(--radius-sm); padding: 2px 8px; font-variant-numeric: tabular-nums;
}
.toolbar, .actions { justify-content: space-between; }
.toolbar { flex-wrap: wrap; margin: 5px 0 8px; font-size: 13px; color: var(--muted); }
.bulk { gap: 16px; }
.bulk button { min-height: 28px; }
.bulk button:disabled { color: var(--muted); text-decoration: none; cursor: default; }
.selection {
  max-height: clamp(155px, 100dvh - 420px, 46dvh);
  overflow: auto; overscroll-behavior: contain;
  border: 1px solid var(--line); border-radius: var(--radius);
}
fieldset { min-width: 0; border: 0; }
legend {
  width: 100%; padding: 7px 14px; background: var(--c-primary-50);
  font-size: 13px; font-weight: 600; color: var(--primary);
}
legend span { margin-left: 8px; font-weight: 400; }
label { display: grid; grid-template-columns: 16px minmax(0, 1fr); column-gap: 10px; cursor: pointer; }
input[type="checkbox"] {
  width: 16px; height: 16px; min-height: 0; padding: 0; margin: 3px 0 0;
  accent-color: var(--primary); cursor: pointer;
}
.source {
  grid-template-columns: 16px minmax(0, 32%) minmax(0, 1fr);
  padding: 10px 14px; border-bottom: 1px solid var(--line);
}
.source:last-child { border-bottom: 0; }
.source b { font-weight: 550; }
.source span, .evidence span { white-space: pre-wrap; }
.source:has(input:not(:checked)) { color: var(--muted); }
.source:hover, .source:focus-within { background: var(--c-surface-2); }
.privacy { margin: 10px 0 14px; font-size: 13px; color: var(--muted); }
.actions { padding-top: 14px; border-top: 1px solid var(--line); gap: 14px; }
.actions .primary { min-height: 38px; font-size: 14px; }
.outcome:empty { display: none; }
article { padding: 14px; border-radius: var(--radius); background: var(--c-surface-2); }
article p { margin-top: 8px; white-space: pre-wrap; }
.evidence { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; margin-top: 10px; }
.evidence button {
  display: flex; flex-direction: column; gap: 4px; padding: 10px; text-align: left;
  background: var(--paper); border: 1px solid var(--line); border-radius: var(--radius-sm);
  overflow-wrap: anywhere; white-space: normal; color: var(--text);
}
.evidence button:hover { border-color: var(--primary); }
.evidence b, .candidate { color: var(--primary); }
[role=alert] { color: var(--c-danger); }
@media (max-width: 760px) {
  .compose { gap: 10px; }
  .scope > summary { gap: 4px; font-size: 14px; }
  summary span { font-size: 12px; padding: 2px 5px; }
  .bulk { margin-left: auto; }
  h2 { font-size: 18px; }
  .source { grid-template-columns: 16px minmax(0, 1fr); padding: 9px 10px; row-gap: 3px; }
  .source span { grid-column: 2; }
  .source b { font-weight: 600; }
  .selection { max-height: clamp(144px, 100dvh - 555px, 38dvh); }
  .actions { flex-direction: column; align-items: stretch; gap: 10px; padding-top: 10px; }
  .evidence { grid-template-columns: minmax(0, 1fr); }
  .privacy { align-items: flex-start; margin: 8px 0; gap: 5px; }
  .privacy svg { margin-top: 3px; }
}
</style>
