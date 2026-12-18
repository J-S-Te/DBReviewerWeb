<script setup lang="ts">
import { BookOpenText, Check, Copy, Sparkles } from '@lucide/vue'
import { traceSuggestion } from './composition'
import { computed } from 'vue'
import { compareText, proofIDs, type Guide, type Advice } from './fields'

const props = defineProps<{ guide: Guide; result?: Advice; canUndo?: boolean; busy: boolean; inactive: boolean }>()
const changes = computed(() => compareText(props.result?.original ?? '', props.result?.suggestionText ?? ''))
defineEmits<{ apply: [value: string, candidate?: Advice]; undo: [] }>()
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
        <p v-if="result.original && result.suggestionText" class="before">{{ changes.start }}<del
          v-if="changes.removed">{{ changes.removed }}</del>{{ changes.end }}</p>
        <p v-else>{{ result.original || '未填写' }}</p>
        <template v-if="result.missingElements.length">
          <strong>待确认事项</strong>
          <ul><li v-for="(text, i) in result.missingElements" :key="i">{{ text }}</li></ul>
        </template>
        <template v-if="result.suggestionText">
          <strong>建议文本</strong>
          <p class="after">{{ changes.start }}<mark v-if="changes.added">{{ changes.added }}</mark>{{ changes.end }}</p>
          <p class="note">{{ result.original === result.suggestionText ? '与原文一致' :
            '标色处为建议改动范围，请核实其中的事实。' }}</p>
          <details v-if="result.original !== result.suggestionText">
            <summary>逐句核对事实来源</summary>
            <p v-for="(line, i) in traceSuggestion(result)" :key="i">{{ line.text }} ·
              {{ line.sources.join('、') || '未逐字匹配，请人工核实' }}</p>
          </details>
        </template>
        <p class="note"><strong>依据说明</strong> {{ result.basisNote }}</p>
        <button v-if="result.suggestionText && result.original !== result.suggestionText" class="button primary small" type="button"
          @click="$emit('apply', result.suggestionText, result)"><Check :size="15" />采纳并填入左侧输入框</button>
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
.note { font-size: 12px; margin-top: 6px; }
button { margin-top: 8px; }
ul { margin: 4px 0; padding-left: 19px; }
li::marker { color: #b77722; }
@media (max-width: 960px) {
  .guide { position: static; max-height: none; }
}
</style>
