<script setup lang="ts">
import { BookOpenText, Check, Copy, Sparkles } from '@lucide/vue'
import { traceSuggestion } from './composition'
import { computed, ref, watch } from 'vue'
import { TASK_VALUE_LIMIT_RUNES } from './platformTasks'
import { fieldProposal, proposalAllowed } from './fieldProposal'
import { compareText, proofIDs, type Guide, type Advice } from './fields'

const props = defineProps<{ guide: Guide; result?: Advice; canUndo?: boolean; busy: boolean; inactive: boolean }>()
const plan = computed(() => props.result && fieldProposal(props.guide, props.result))
const draft = ref('')
const confirmed = ref(false)
const declined = ref(false)
const changes = computed(() => compareText(props.result?.original ?? '', draft.value))
const needsConfirmation = computed(() => plan.value?.confirm || draft.value !== plan.value?.text)
const ready = computed(() => props.result && proposalAllowed(props.guide, props.result, draft.value, confirmed.value))
const trace = computed(() => props.result ? traceSuggestion({ ...props.result, suggestionText: draft.value }) : [])
watch([() => props.result, plan], () => {
  draft.value = plan.value?.text ?? ''
  confirmed.value = false
  declined.value = false
}, { immediate: true })
watch(draft, () => { confirmed.value = false }, { flush: 'sync' })
defineEmits<{ apply: [value: string, candidate?: Advice, confirmed?: boolean]; undo: [] }>()
</script>

<template>
  <aside class="panel guide" aria-label="当前空填写指引">
    <header><BookOpenText :size="18" />填写指引
      <span class="badge">{{ guide.docType === 'filing_form' ? '备案表' : '定级报告' }}</span>
      <span class="flag">{{ guide.required || (guide.showWhen?.required && !inactive) ? '必填' : '按需填写' }}</span>
    </header>
    <h2>{{ guide.section }}</h2>
    <div aria-live="polite">
      <p v-if="inactive" class="note">本栏当前不适用。原值保留在草稿中，本次不会导出。</p>
      <p v-else-if="busy" class="result">正在分析当前填写内容…</p>
      <section v-else-if="result" class="result">
        <h3><Sparkles :size="15" />{{ result.action === 'check' ? '原文核对结果' : '候选填写内容' }}
          <span class="badge" :class="{ warn: !result.pass }">{{ result.pass ? (result.action === 'check' ? '本栏未发现问题' : '请确认') : '待完善' }}</span>
        </h3>
        <p v-if="result.action === 'check'" class="note">仅核对本栏与本次提供的事实，不代表监管审核结论。</p>
        <details v-if="result.sources.length" class="facts">
          <summary>本次关联了{{ result.sources.map(s => s.section).join('、') }}</summary>
          <div v-for="item in result.sources" :key="item.section">
            <strong>{{ item.section }}</strong><p>{{ item.value }}</p>
          </div>
        </details>
        <p v-else class="note">本次未关联其他填写项</p>
        <p v-if="result.keywords" class="note">补充关键词 · {{ result.keywords }}</p>
        <strong>本空原文</strong>
        <p v-if="result.original && plan && !declined" class="before">{{ changes.start }}<del
          v-if="changes.removed">{{ changes.removed }}</del>{{ changes.end }}</p>
        <p v-else>{{ result.original || '未填写' }}</p>
        <template v-if="result.missingElements.length">
          <strong>待确认事项</strong>
          <ul><li v-for="(text, i) in result.missingElements" :key="i">{{ text }}</li></ul>
        </template>
        <div v-if="plan && !declined" class="proposal">
          <strong v-if="plan.kind === 'manual'">补充后再采纳</strong>
          <strong v-else>建议文本 <span v-if="plan.kind === 'facts'" class="badge">本机整理</span></strong>
          <p v-if="plan.kind === 'facts'" class="note">
            根据原文和本次勾选项整理。请核实谁直接使用系统、能办理什么、是否有对外入口。
            如选项不符，请先修改关联栏。
          </p>
          <p v-else-if="plan.kind === 'manual'" class="note">
            现有信息还不足以确定改法。请按待确认事项补充已核实的事实，或先修正关联栏再起草。
          </p>
          <textarea v-if="plan.editable" v-model="draft" rows="5" aria-label="本栏建议文本"
            placeholder="在这里填写已核实的内容，确认采纳后才会写入本栏" />
          <p v-else class="after">{{ changes.start }}<mark
            v-if="changes.added">{{ changes.added }}</mark>{{ changes.end }}</p>
          <p v-if="Array.from(draft).length > TASK_VALUE_LIMIT_RUNES" class="note">内容超过一万字，请精简后再采纳。</p>
          <details v-if="draft && draft !== result.original">
            <summary>查看改动和事实来源</summary>
            <p v-if="plan.editable" class="after">{{ changes.start }}<mark
              v-if="changes.added">{{ changes.added }}</mark>{{ changes.end }}</p>
            <p v-for="(line, i) in trace" :key="i">{{ line.text }} ·
              {{ line.sources.join('、') || '未逐字匹配，请人工核实' }}</p>
          </details>
          <label v-if="needsConfirmation" class="confirm">
            <input type="checkbox" v-model="confirmed" :disabled="!draft.trim() || draft.trim() === result.original.trim()">
            我已核实建议中的事实与实际业务一致
          </label>
          <div class="actions">
            <button class="button primary small" type="button" :disabled="!ready"
              @click="$emit('apply', draft, result, confirmed)"><Check :size="15" />采纳并填入本栏</button>
            <button type="button" class="button neutral small"
              @click="declined = true; confirmed = false; draft = plan.text">不采纳，保留原文</button>
          </div>
          <p class="note">采纳只修改本栏，原有待确认事项仍需复查。</p>
        </div>
        <p v-else-if="declined" role="status">已保留原文。<button type="button"
          class="text-action" @click="declined = false">重新查看建议</button></p>
        <p v-else-if="result.original && result.original === result.suggestionText" class="note">与原文一致</p>
        <p class="note"><strong>依据说明</strong> {{ result.basisNote }}</p>
      </section>
    </div>
    <button v-if="canUndo && !busy && !inactive" type="button" class="button neutral small"
      @click="$emit('undo')">撤销本栏采纳</button>
    <section><h3>填写要求</h3><p>{{ guide.howToFill }}</p></section>
    <section>
      <h3>国家标准与政策依据</h3>
      <div v-for="(basis, i) in guide.standardBasis" :key="i" class="basis">
        <strong>{{ basis.code }} · {{ basis.clause }}</strong>
        <p>{{ basis.summary }}</p>
      </div>
    </section>
    <section v-if="!inactive && !proofIDs.includes(guide.fieldId) && guide.validatorRule.type !== 'date' && !guide.fieldId.startsWith('form_t1_03_')">
      <h3>合规参考范例</h3>
      <p class="sample">{{ guide.goodExample }}</p>
      <button type="button" class="text-action" @click="$emit('apply', guide.goodExample)">
        <Copy :size="14" />直接套用范例
      </button>
    </section>
    <section>
      <h3>常见填错避坑</h3>
      <ul><li v-for="(text, i) in guide.pitfalls" :key="i">{{ text }}</li></ul>
    </section>
  </aside>
</template>

<style scoped>
.guide {
  position: sticky; top: 86px; max-height: calc(100dvh - 105px); overflow: auto;
  min-width: 0; padding: 18px 20px; font-size: 13px; line-height: 1.7; overflow-wrap: anywhere;
}
header, h3 { display: flex; gap: 7px; align-items: center; flex-wrap: wrap; font-weight: 600; }
header { color: var(--primary); font-size: 15px; }
.badge, .flag { font-size: 12px; font-weight: 500; }
.badge { background: var(--c-primary-50); color: var(--primary); padding: 1px 8px; border-radius: 6px; }
.flag { margin-left: auto; color: var(--muted); }
h2 { margin: 12px 0 0; font-size: 16px; }
h3 { font-size: 14px; margin: 0 0 6px; }
p { white-space: pre-wrap; margin: 0; }
section { padding-top: 13px; margin-top: 13px; border-top: 1px solid var(--line); }
.basis + .basis { margin-top: 9px; }
.basis strong { color: var(--primary); font-weight: 550; }
.basis p, .note { color: var(--muted); }
.sample, .result { background: var(--c-primary-50); border-radius: 7px; padding: 12px; }
.result { border: 1px solid var(--role-line); }
.facts { margin: 8px 0; color: var(--primary); font-size: 12px; }
.facts summary { cursor: pointer; }
.facts div { margin-top: 6px; color: var(--text); }
.result > strong { display: block; margin-top: 9px; }
del { background: #ffe1df; color: #94352e; }
mark { background: #d2f1df; color: #10573c; }
.result .badge { background: var(--paper); }
.result .warn { color: #905008; }
.proposal { display: grid; gap: 8px; margin-top: 12px; min-width: 0; }
.proposal .after { padding: 8px; background: var(--paper); border-radius: 6px; }
.proposal textarea { width: 100%; box-sizing: border-box; resize: vertical; min-height: 100px;
  font: inherit; line-height: 1.65; border: 1px solid var(--role-line); background: var(--paper);
  border-radius: 6px; padding: 9px 11px; color: var(--text); }
.proposal summary { cursor: pointer; color: var(--primary); }
.actions, .confirm { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.confirm { flex-wrap: nowrap; font-size: 13px; }
.confirm input { width: 16px; height: 16px; flex: none; accent-color: var(--primary); }
.actions button { margin: 0; }
.note { font-size: 12px; margin-top: 6px; }
button { margin-top: 8px; }
ul { margin: 4px 0; padding-left: 19px; }
li::marker { color: #b77722; }
@media (max-width: 960px) {
  .guide { position: static; max-height: none; }
}
</style>
