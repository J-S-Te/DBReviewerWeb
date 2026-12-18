<script setup lang="ts">
import { computed } from 'vue'
import { BookOpenText, ScanText, Sparkles } from '@lucide/vue'
import { optionValues, toggleOption, type Guide, type RelatedPreview, type Validation } from './fields'

const props = defineProps<{
  guide: Guide
  compact?: boolean
  groupLabel?: string
  related: RelatedPreview
  reuse: { value: string; sections: string[] }[]
  inactive: boolean
  value: string
  selected: boolean
  validation?: Validation
  busy: boolean
}>()
const keywords = defineModel<string>('keywords', { default: '' })
const emit = defineEmits<{
  focus: []
  edit: [value: string]
  validate: []
  assist: [action: 'generate' | 'check', contextValues?: Record<string, string>]
  inspect: []
}>()
const omitted = defineModel<string[] | null>('omitted', { default: () => [] })
const included = computed(() => props.related.items.filter(item =>
  omitted.value !== null && !omitted.value.includes(item.id)))

/**
 * 用途 仅更改本次将发送的关联项，全部排除后仍可逐个恢复。
 * 参数 id 为切换选中状态的来源字段。
 * 返回值 无。
 */
function toggleRelated(id: string) {
  const excluded = omitted.value ?? props.related.items.map(item => item.id)
  omitted.value = excluded.includes(id) ? excluded.filter(key => key !== id) : [...excluded, id]
}

/**
 * 用途 从用户可见的已勾选预览构造请求，避免额外读取草稿。
 * 参数 action 为生成或检查。
 * 返回值 无。
 */
function send(action: 'generate' | 'check') {
  const entries = included.value.map(item => [item.id, item.value])
  emit('assist', action, entries.length ? Object.fromEntries(entries) : undefined)
  omitted.value = []
}

const rule = computed(() => props.guide.validatorRule ?? { type: 'text' })
const checked = computed(() => optionValues(rule.value, props.value))
const required = computed(() => props.guide.required || (!props.inactive && props.guide.showWhen?.required))
const available = computed(() => props.reuse.filter(item => item.value !== props.value.trim()))
const caption = computed(() => {
  if (!props.compact) return props.guide.section
  if (props.guide.section === props.groupLabel && rule.value.options?.length) return '选择项'
  return props.guide.section.split(' · ').at(-1)
})
const narrative = computed(() => rule.value.type !== 'date' && (props.guide.docType === 'grading_report' ||
  (rule.value.min_length ?? 0) >= 8 || props.guide.section.includes('描述')))

/**
 * 用途 提交当前选框或清除选择，键盘与鼠标沿用同一填法。
 * 参数 label 为当前选项名称，空字符串表示清除该组。
 * 返回值 无。
 */
function select(label: string) {
  emit('focus')
  emit('edit', label ? toggleOption(rule.value, props.value, label) : '')
  emit('validate')
}
</script>

<template>
  <article class="entry" :class="{ selected, compact, 'has-options': rule.options?.length }" @focusin="emit('focus')" @click="emit('focus')">
    <slot />
    <div class="caption">
      <label :id="'label-' + guide.fieldId" :for="guide.fieldId">
        <span v-if="required" class="required" aria-label="必填">*</span>{{ caption }}
      </label>
      <small v-if="rule.options?.length">{{ rule.type === 'multi_select' ? '可多选' : '单选' }}</small>
      <button v-if="rule.options?.length && value" type="button" class="text-action" @click="select('')">
        取消选择
      </button>
    </div>

    <p v-if="rule.type === 'date'" class="date-hint">{{ guide.howToFill }}</p>
    <p v-if="inactive && guide.showWhen" class="warning-message">
      当前条件未满足。选择「{{ guide.showWhen.option }}」时适用，已填内容会保留在导出材料中。
    </p>
    <div v-if="rule.options?.length" role="group" :aria-labelledby="'label-' + guide.fieldId"
      class="choices" :class="{ matrix: rule.type === 'matrix' }">
      <label v-for="(option, index) in rule.options" :key="option" :class="{ chosen: checked.includes(option) }">
        <input :id="index ? undefined : guide.fieldId" :name="guide.fieldId"
          :type="rule.type === 'multi_select' ? 'checkbox' : 'radio'"
          :value="option" :checked="checked.includes(option)" @change="select(option)"
          @blur="emit('validate')">
        <span v-if="rule.codes?.[index]">{{ rule.codes[index] }}</span>{{ option }}
      </label>
    </div>
    <textarea v-else-if="narrative" :id="guide.fieldId" :value="value" rows="4"
      :aria-required="required" placeholder="填写本空内容，可换行"
      @input="emit('edit', ($event.target as HTMLTextAreaElement).value)" @blur="emit('validate')" />
    <input v-else :id="guide.fieldId" class="single" :value="value" :aria-required="required"
      :type="rule.type === 'date' ? 'date' : 'text'" autocomplete="off"
      :inputmode="['positive','integer','district_code','postcode'].includes(rule.type) ? 'numeric' : 'text'"
      :placeholder="rule.type === 'credit_code' ? '18 位统一社会信用代码' : '请输入'"
      @input="emit('edit', ($event.target as HTMLInputElement).value)" @blur="emit('validate')">

    <div v-if="validation" aria-live="polite">
      <p v-for="error in validation.errors" :key="error" class="error-message">{{ error }}</p>
      <p v-for="tip in validation.warnings" :key="tip" class="warning-message">{{ tip }}</p>
    </div>
    <div v-if="available.length" class="reuse">
      <strong>{{ value.trim() || available.length > 1 ? '已有填写不一致，请核对后选用' : '可复用已填内容' }}</strong>
      <div v-if="value.trim()" class="fact"><span>本空</span><b>{{ value }}</b></div>
      <div v-for="item in available" :key="item.value" class="fact">
        <span>{{ item.sections.join('、') }}</span><b>{{ item.value }}</b>
        <button type="button" class="text-action" :disabled="busy"
          @click="emit('edit', item.value); emit('validate')">填入本空</button>
      </div>
    </div>
    <template v-if="rule.type !== 'date' && !guide.fieldId.startsWith('form_t1_03_') && (!compact || selected)">
      <details class="extra">
        <summary>补充关键词（可选）</summary>
        <textarea v-model="keywords" rows="2" aria-label="补充关键词"
          placeholder="只补充本空的事实，避免输入敏感信息" />
      </details>
      <div v-if="related.items.length" class="context">
        <details class="extra">
          <summary>关联已填内容（{{ included.length }}/{{ related.items.length }}）</summary>
          <label v-for="item in related.items" :key="item.id">
            <input type="checkbox" :checked="included.includes(item)" :disabled="busy"
              @change="toggleRelated(item.id)">
            <span><strong>{{ item.section }}</strong>{{ item.value }}</span>
          </label>
        </details>
        <button type="button" class="text-action" :disabled="busy"
          @click="omitted = included.length ? null : []">
          {{ included.length ? '本次不关联' : '全部关联' }}
        </button>
      </div>
      <p v-if="related.note" class="warning-message">{{ related.note }}</p>
      <div class="tools">
        <button type="button" class="text-action" :disabled="busy"
          :aria-describedby="'ai-note-' + guide.fieldId" @click="send('generate')">
          <Sparkles :size="14" />{{ rule.options?.length ? '根据已填信息推荐选项' : '根据已填信息起草' }}
        </button>
        <button type="button" class="text-action" :disabled="busy || !value.trim()"
          :title="value.trim() ? '核对现有内容和所选事实' : '请先填写本栏内容'"
          :aria-describedby="'ai-note-' + guide.fieldId" @click="send('check')">
          <ScanText :size="14" />核对本栏内容
        </button>
        <button class="text-action inspect" type="button" @click="emit('inspect')">
          <BookOpenText :size="14" />指引
        </button>
      </div>
      <p :id="'ai-note-' + guide.fieldId" class="ai-note">
        点击起草、推荐或核对，即同意将本空内容、关键词、勾选的关联项、指引和校验结果发送给 AI。请先脱敏。
        <span v-if="related.items.length">关联选择仅对本次有效。</span>
      </p>
    </template>
  </article>
</template>

<style scoped>
.entry { padding: 16px 19px; border-left: 3px solid transparent; scroll-margin-top: 100px; }
.entry + .entry { border-top: 1px solid var(--line); }
.entry.compact { min-width: 0; border: none; padding: 0; background: transparent; }
.compact .caption { font-size: 13px; margin-bottom: 6px; }
.date-hint { font-size: 13px; margin: 6px 0; color: var(--muted); }
.selected { background: var(--c-primary-50); border-left-color: var(--primary); }
.caption, .tools { display: flex; gap: 10px; flex-wrap: wrap; align-items: center; }
.caption { margin-bottom: 9px; }
.caption label { font-weight: 600; color: var(--text); }
.required { color: #b84232; margin-right: 4px; }
small, .choices span { color: var(--muted); font-size: 12px; }
textarea, .single { display: block; width: 100%; background: var(--paper); }
textarea { min-height: 96px; resize: vertical; line-height: 1.65; }
.choices { display: grid; gap: 7px; grid-template-columns: repeat(auto-fit, minmax(min(146px,100%),1fr)); }
.matrix { grid-template-columns: repeat(3,minmax(0,1fr)); }
.choices label {
  display: flex; gap: 6px; align-items: center; font-size: 13px; cursor: pointer;
  border: 1px solid var(--line); padding: 8px; background: var(--paper); border-radius: 6px;
}
.choices label:hover, .choices .chosen { color: var(--primary); border-color: var(--primary); }
.choices input { accent-color: var(--primary); width: 15px; height: 15px; min-height: 0; margin: 0; flex: none; }
.extra, .ai-note { font-size: 12px; line-height: 1.6; color: var(--muted); }
.extra { margin-top: 8px; }
.extra summary { width: fit-content; cursor: pointer; }
.reuse { margin-top: 9px; background: var(--paper); padding: 10px; border: 1px solid var(--line);
  border-radius: 7px; font-size: 12px; }
.fact { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto; margin-top: 8px;
  gap: 8px; align-items: start; color: var(--muted); overflow-wrap: anywhere; }
.fact b { font-weight: 500; color: var(--text); }
.context { display: flex; gap: 12px; align-items: baseline; flex-wrap: wrap; }
.context details { min-width: 0; }
.context summary { color: var(--primary); }
.context label { display: flex; gap: 7px; align-items: start; margin: 7px 0; cursor: pointer; }
.context strong { display: block; color: var(--text); }
.context span { overflow-wrap: anywhere; white-space: pre-wrap; }
.context input { flex: none; width: 15px; height: 15px; min-height: 0; accent-color: var(--primary); }
.extra textarea { margin-top: 6px; min-height: 64px; }
.tools { gap: 14px; margin-top: 8px; }
.text-action { font-size: 12px; padding: 0; font-weight: 500; }
.inspect { margin-left: auto; color: var(--muted); }
p { margin: 6px 0 0; font-size: 13px; }
.warning-message { color: #955603; }
@media (max-width: 580px) {
  .entry { padding: 14px 12px; }
  .matrix { grid-template-columns: 1fr; }
  .tools { gap: 9px; }
}
</style>
