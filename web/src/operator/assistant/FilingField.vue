<script setup lang="ts">
import { computed } from 'vue'
import { BookOpenText, ScanText, Sparkles } from '@lucide/vue'
import { optionValues, toggleOption, proofIDs, proofData, type Guide, type RelatedPreview, type Validation } from './fields'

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
  proof: [file: File]
  confirmFact: []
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

const isProof = computed(() => proofIDs.includes(props.guide.fieldId))
const canConfirmFact = computed(() => !!props.guide.fact && !!props.value.trim() && !props.inactive)
const factImpact = computed(() => props.guide.fact === 'unit'
  ? '单位事实：确认当前值后，平台会校验并同步全部同为单位事实的字段，包括共享封面、表一以及所有定级对象中的报告落款单位等跨对象字段。'
  : '本对象内事实（' + props.guide.fact + '）：仅同步当前定级对象内的同事实字段，不会修改单位事实、其他定级对象或表六。')

/**
 * 用途 将用户选择的单张图片交给当前对象处理，允许重复选取同一文件。
 * 参数 event 为原生文件选择事件。
 * 返回值 无，取消选择不影响已上传的证明。
 */
function chooseProof(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file && !props.inactive && !props.busy) emit('proof', file)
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

/**
 * 用途 键盘聚焦立即更新指引。指针点选时等 click 再切换，防止上栏工具收起让选框移位。
 * 参数 event 为由当前栏冒泡的焦点事件。
 * 返回值 无。
 */
function focusField(event: FocusEvent) {
  const input = event.target
  if (input instanceof HTMLInputElement &&
      (input.type === 'checkbox' || input.type === 'radio') && !input.matches(':focus-visible')) return
  emit('focus')
}
</script>

<template>
  <article class="entry" :class="{ selected, compact, 'has-options': rule.options?.length }" @focusin="focusField" @click="emit('focus')">
    <slot />
    <div class="caption">
      <label :id="'label-' + guide.fieldId" :for="guide.fieldId">
        <span v-if="required" class="required" aria-label="必填">*</span>{{ caption }}
      </label>
      <small v-if="rule.options?.length">{{ rule.type === 'multi_select' ? '可多选' : '单选' }}</small>
      <button v-if="!inactive && rule.options?.length && value" type="button" class="text-action" @click="select('')">
        取消选择
      </button>
    </div>

    <p v-if="rule.type === 'date'" class="date-hint">{{ guide.howToFill }}</p>
    <p v-if="inactive && guide.showWhen" class="warning-message">
      当前不适用。上级栏选择「{{ [guide.showWhen.option, ...(guide.showWhen.alternatives ?? [])].join('」或「') }}」后可填写。
      已填内容仅保留在草稿，不参与预检和导出。
    </p>
    <div v-if="isProof" class="proof">
      <input :id="guide.fieldId" type="file" accept="image/png,image/jpeg"
        :disabled="inactive || busy" @change="chooseProof">
      <small>上传一张 PNG 或 JPEG，最大 10 MiB。图片保存在本机草稿，导出时嵌入两种备案表。</small>
      <img v-if="proofData.test(value)" :src="value" :alt="guide.section + '预览'">
      <p v-else-if="value" class="warning-message">原草稿只有文件名或图片无效，请重新上传。</p>
      <button v-if="value && !inactive" type="button" class="text-action"
        :disabled="busy" @click="emit('edit', '')">移除证明</button>
    </div>
    <div v-else-if="rule.options?.length" role="group" :aria-labelledby="'label-' + guide.fieldId"
      class="choices" :class="{ matrix: rule.type === 'matrix' }">
      <label v-for="(option, index) in rule.options" :key="option" :class="{ chosen: checked.includes(option) }">
        <input :id="index ? undefined : guide.fieldId" :name="guide.fieldId" :disabled="inactive"
          :type="rule.type === 'multi_select' ? 'checkbox' : 'radio'"
          :value="option" :checked="checked.includes(option)" @change="select(option)"
          @blur="emit('validate')">
        <span v-if="rule.codes?.[index]">{{ rule.codes[index] }}</span>{{ option }}
      </label>
    </div>
    <textarea v-else-if="narrative" :disabled="inactive" :id="guide.fieldId" :value="value" rows="4"
      :aria-required="required" placeholder="填写本空内容，可换行"
      @input="emit('edit', ($event.target as HTMLTextAreaElement).value)" @blur="emit('validate')" />
    <input v-else :disabled="inactive" :id="guide.fieldId" class="single" :value="value" :aria-required="required"
      :type="rule.type === 'date' ? 'date' : 'text'" autocomplete="off"
      :inputmode="['positive','integer','district_code','postcode'].includes(rule.type) ? 'numeric' : 'text'"
      :placeholder="rule.type === 'credit_code' ? '18 位统一社会信用代码' : '请输入'"
      @input="emit('edit', ($event.target as HTMLInputElement).value)" @blur="emit('validate')">

    <div v-if="!inactive && validation" aria-live="polite">
      <p v-for="error in validation.errors" :key="error" class="error-message">{{ error }}</p>
      <p v-for="tip in validation.warnings" :key="tip" class="warning-message">{{ tip }}</p>
    </div>
    <div v-if="!inactive && available.length" class="reuse">
      <strong>{{ value.trim() || available.length > 1 ? '已有填写不一致，请核对后选用' : '可复用已填内容' }}</strong>
      <div v-if="value.trim()" class="fact"><span>本空</span><b>{{ value }}</b></div>
      <div v-for="item in available" :key="item.value" class="fact">
        <span>{{ item.sections.join('、') }}</span><b>{{ item.value }}</b>
        <button type="button" class="text-action" :disabled="busy"
          @click="emit('edit', item.value); emit('validate')">填入本空</button>
      </div>
    </div>
    <div v-if="canConfirmFact" class="fact-confirm">
      <p>{{ factImpact }}</p>
      <button type="button" class="button neutral small" :disabled="busy"
        :title="value.trim() ? '提交当前值与事实键到平台校验；成功后按回执重新读取最新任务修订' : '请先填写当前值'"
        @click.stop="emit('confirmFact')">确认当前值并同步同事实组</button>
      <small>提交前先保存当前编辑并确认平台修订；值校验不通过时不会提前改写其他栏，成功后按平台回执更新本页。不会替换“填入本空”操作。</small>
    </div>
    <template v-if="!isProof && !inactive && rule.type !== 'date' && !guide.fieldId.startsWith('form_t1_03_') && (!compact || selected)">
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
        核对先在内网检查当前对象材料。发现本栏问题时暂停 AI 分析。
        <span v-if="rule.options?.length">无关键词、关联项或待复查风险时，选框只做规则核对。</span>
        点击起草、推荐或核对，即同意 AI 分析本空内容、关键词、勾选的关联项、指引和校验结果。请先脱敏。
        <span v-if="related.items.length">关联选择仅对本次有效。</span>
      </p>
    </template>
  </article>
</template>

<style scoped>
.proof { display: grid; justify-items: start; gap: 10px; }
.proof input { max-width: 100%; }
.proof img { max-width: 100%; max-height: 320px; object-fit: contain; }
.proof small { line-height: 1.6; }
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
.fact-confirm { display: grid; gap: 6px; margin-top: 10px; padding: 10px; border: 1px solid #b8cce4; border-radius: 7px; background: #f3f8fe; font-size: 12px; }
.fact-confirm p { margin: 0; color: var(--text); line-height: 1.6; }
.fact-confirm .button { justify-self: start; white-space: normal; text-align: left; }
.fact-confirm small { line-height: 1.55; }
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
