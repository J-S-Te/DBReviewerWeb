<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import type { NumberedPage } from './batch'
import { materialSources } from './composition'
import { assistantRequest, conflictingObjects, type Guide, type MaterialItem, type Values } from './fields'

const props = defineProps<{
  guides: Guide[]; values: Values; pages: NumberedPage[]; mode: 'draft_set' | 'selfcheck'
}>()
const emit = defineEmits<{ apply: [delta: Values]; locate: [id: string, index?: number] }>()
const labels: Record<string,string> = {
  audience: '服务对象', scope: '范围', quantity: '数量与单位', polarity: '肯否表述',
  damage: '损害描述', data: '数据类别',
}
const draft = computed(() => props.mode === 'draft_set')
const fields = computed(() => new Map(props.guides.map(g => [g.fieldId, g])))
const conflict = computed(() => conflictingObjects(fields.value, props.values))
const sources = computed(() => materialSources(props.guides, props.pages))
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
  } catch (reason) {
    if (!abort.signal.aborted) error.value = reason instanceof Error ? reason.message : '暂时无法处理'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="compose">
    <h2>{{ draft ? '整套材料起草' : '跨材料 AI 自查' }}</h2>
    <p>{{ draft ? '根据已选事实整理备案表与报告正文，逐项核对后再填入。不会代填等级、日期或审批意见。'
      : '对照已填原文，提示服务对象、范围、数量、肯否、损害描述和数据类别疑点。仅供自查，不能代替监管审核。' }}</p>
    <p v-if="conflict" role="alert">当前对象名称不一致，请先核对表二和报告中的名称。</p>
    <p v-else-if="!sources.length">尚无适合关联的内容。请先填写业务、服务或数据情况。</p>
    <template v-else>
      <details :open="!result">
        <summary>选择本次外发内容 · 已选 {{ chosen.length }} 项，共 {{ size }} 字</summary>
        <p>仅列出当前对象可用栏位。已排除证明图、联系方式栏、疑似敏感或过长的文本。请自行检查并脱敏。</p>
        <button type="button" class="text-action" :disabled="busy"
          @click="selected = selected.length ? [] : sources.map(s => s.key)">{{ selected.length ? '全部取消' : '全部选择' }}</button>
        <div class="selection">
          <label v-for="s in sources" :key="s.key">
            <input v-model="selected" type="checkbox" :value="s.key" :disabled="busy">
            <span><b>{{ s.label }}</b><br>{{ s.value }}</span>
          </label>
        </div>
      </details>
      <p v-if="size > 10000 || chosen.length > 80">请缩小范围至 80 项、1 万字内。</p>
      <p v-else-if="chosen.length < (draft ? 1 : 2)">至少选 {{ draft ? 1 : 2 }} 项。</p>
      <div v-else class="actions">
        <label><input v-model="authorized" type="checkbox" :disabled="busy">
          我已核对并同意仅将所选内容发送至 AI 模型用于本次{{ draft ? '起草' : '自查' }}</label>
        <button type="button" class="button primary" :disabled="busy || !authorized" @click="request">
          {{ busy ? '处理中…' : draft ? '生成材料初稿' : '查找表述差异' }}
        </button>
      </div>
    </template>
    <p v-if="error" role="alert">{{ error }}</p>
    <template v-if="result">
      <p v-if="result.discarded">有 {{ result.discarded }} 条结果无法核实或超出范围，已排除。</p>
      <p v-if="!result.items.length">{{ draft ? '没有可核实的候选段落，请补充事实。' :
        '本次没有可展示的疑点。请继续核实原件及填报内容。' }}</p>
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
        <button v-for="(ref, n) in item.evidence" :key="n" class="text-action" type="button"
          @click="emit('locate', lookup.get(ref.fieldId)!.fieldId, lookup.get(ref.fieldId)!.index)">
          {{ lookup.get(ref.fieldId)?.label }}　「{{ ref.quote }}」 ↗
        </button>
      </article>
      <button v-if="draft && result.items.length" type="button" class="button primary"
        :disabled="!picked.length" @click="emit('apply', delta)">填入勾选的 {{ picked.length }} 段</button>
    </template>
  </section>
</template>

<style scoped>
.compose { display: grid; gap: 14px; line-height: 1.65; overflow-wrap: anywhere; }
h2, p { margin: 0; }
.selection { max-height: 32vh; overflow: auto; border-block: 1px solid var(--line, #dde6e6); }
label, .actions { display: flex; align-items: baseline; gap: 10px; padding: 8px 0; }
.actions { flex-wrap: wrap; justify-content: space-between; align-items: center; }
summary { cursor: pointer; font-weight: 600; }
article { padding: 14px; border-radius: 8px; background: #f5f8f8; }
article button { display: block; margin-top: 8px; text-align: left; white-space: normal; }
.candidate { color: #116558; white-space: pre-wrap; }
[role=alert] { color: #a23b2a; }
</style>
