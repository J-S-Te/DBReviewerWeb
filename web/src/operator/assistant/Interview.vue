<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import type { Batch } from './batch'
import { optionValues, toggleOption, type Guide, type Values } from './fields'
import {
  businessFacts, confirmInterview, followUps, questions, reviewInterview, sharedNames, stages,
  type ReviewRow,
} from './interview'

const props = defineProps<{ guides: Guide[]; values: Values; batch: Batch }>()
const emit = defineEmits<{ apply: [values: Values]; locate: [id: string] }>()
const step = ref(0)
const answers = ref<Values>({})
const sources = ref<Values>({})
const selected = ref<string[]>([])
const review = shallowRef<ReviewRow[]>([])
const error = ref('')
const current = computed(() => props.batch.objects[props.batch.selected]!)
const merged = computed(() => ({ ...props.values, ...answers.value }))
const visible = computed(() => questions(props.guides, props.values, answers.value))
const prompts = computed(() => visible.value.filter(row => row.stage === step.value))
const names = computed(() => sharedNames(props.guides, props.values))
const facts = computed(() => businessFacts(props.guides, props.values, answers.value))
const conflicts = computed(() => facts.value.filter(item => item.conflict))
const hints = computed(() => followUps(merged.value))
const reviewing = computed(() => step.value === stages.length)
const affected = computed(() => {
  const peers = new Map<string, Guide>()
  for (const row of review.value) {
    if (!selected.value.includes(row.id)) continue
    for (const field of row.affected) {
      if (!selected.value.includes(field.fieldId)) peers.set(field.fieldId, field)
    }
  }
  return Array.from(peers.values())
})

watch([current, () => current.value?.current], () => {
  answers.value = {}
  sources.value = {}
  move(0)
})

/**
 * 用途 在本次访谈内记录手填答案或所选同义名称，清空时会保留原稿。
 * 参数 id 为问题编号，value 为回答，source 为可选的原稿来源栏目。
 * 返回值 无。
 */
function answer(id: string, value: string, source = '') {
  answers.value[id] = value
  sources.value[id] = source
  error.value = ''
}

/**
 * 用途 沿用专业表单的选项排序、多选和排他规则。
 * 参数 guide 为问题对应的原件指引，option 为点击的选项名称。
 * 返回值 无，仅更新访谈内的候选答案。
 */
function choose(guide: Guide, option: string) {
  const id = guide.fieldId
  answer(id, toggleOption(guide.validatorRule, merged.value[id] ?? '', option))
}

/**
 * 用途 切换步骤或生成待核实的逐栏预览，重新预览时清空上次勾选。
 * 参数 next 为目标步骤，末步进入复核。
 * 返回值 无，预览失败时停留在回答页。
 */
function move(next: number) {
  error.value = ''
  selected.value = []
  try {
    review.value = next === stages.length
      ? reviewInterview(props.guides, props.values, answers.value, sources.value) : []
    step.value = next
  } catch (problem) {
    error.value = problem instanceof Error ? problem.message : '请检查访谈答案'
  }
}

/**
 * 用途 切换单个差异的人工确认状态。
 * 参数 id 为原件栏位编号。
 * 返回值 无。
 */
function toggle(id: string) {
  selected.value = selected.value.includes(id)
    ? selected.value.filter(key => key !== id) : [...selected.value, id]
}

/**
 * 用途 用户确认差异后将已选字段交给工作台统一编辑并保留原风险。
 * 参数 无。
 * 返回值 无，条件未满足时保持预览供调整。
 */
function apply() {
  try {
    const delta = confirmInterview(review.value, selected.value, props.values, props.guides)
    if (Object.keys(delta).length) emit('apply', delta)
  } catch (problem) {
    error.value = problem instanceof Error ? problem.message : '请重新核对差异'
  }
}
</script>

<template>
  <section class="interview">
    <h2>智能访谈与共享事实</h2>
    <p>当前对象 {{ batch.selected + 1 }} · 表六 {{ current.current + 1 }}。
      回答仅供本机整理，可以跳过或改用专业表单。关闭后不保留尚未采纳的回答。</p>
    <div role="group" aria-label="访谈步骤" class="row stages">
      <button v-for="(stage, i) in stages" :key="stage" type="button"
        :aria-pressed="step === i" @click="move(i)">{{ i + 1 }} {{ stage }}</button>
      <button type="button" :aria-pressed="reviewing" @click="move(stages.length)">核对差异</button>
    </div>
    <p v-if="error" class="error-message" role="alert">{{ error }}</p>
    <p v-if="conflicts.length" class="warning">
      表二技术选择与表四使用情况不一致。请返回“云和移动”核实
      {{ conflicts.map(item => item.section).join('、') }}。
    </p>

    <div v-if="!reviewing" class="columns">
      <div>
        <p v-if="step === 3">不同数据类别可在专业表单新增表六。此处只填写当前一张和本对象的总体描述。</p>
        <p v-if="step === 4">请说明可核实的影响。等级、受损矩阵和结论须另行人工确认。</p>
        <p v-if="!prompts.length">这一步没有适用的追问，可以继续。</p>
        <div class="scroll" :key="step">
          <fieldset v-for="{ guide, prompt } in prompts" :key="guide.fieldId">
            <legend>{{ prompt }}</legend>
            <p>{{ guide.section }} · {{ guide.howToFill }}</p>
            <div v-if="guide.validatorRule.options?.length" class="row options">
              <label v-for="option in guide.validatorRule.options" :key="option" class="choice">
                <input :type="guide.validatorRule.type === 'multi_select' ? 'checkbox' : 'radio'"
                  :name="'interview-' + guide.fieldId" :value="option"
                  :checked="optionValues(guide.validatorRule, merged[guide.fieldId] ?? '').includes(option)"
                  @change="choose(guide, option)">{{ option }}
              </label>
            </div>
            <textarea v-else-if="guide.docType === 'grading_report' ||
              guide.fieldId === 'form_t2_04_business_description'"
              rows="3" :aria-label="prompt" :value="merged[guide.fieldId] ?? ''"
              placeholder="只写已确认的事实，可先留空"
              @input="answer(guide.fieldId, ($event.target as HTMLTextAreaElement).value)"></textarea>
            <input v-else :value="merged[guide.fieldId] ?? ''" :aria-label="prompt"
              :inputmode="guide.validatorRule.type === 'positive' ? 'numeric' : 'text'"
              @input="answer(guide.fieldId, ($event.target as HTMLInputElement).value)">
            <button v-if="Object.hasOwn(answers, guide.fieldId)" type="button" class="text-action"
              @click="delete answers[guide.fieldId]">撤销此回答</button>
          </fieldset>
        </div>
        <div class="row actions">
          <button v-if="step" type="button" class="button neutral" @click="move(step - 1)">上一步</button>
          <button type="button" class="button primary" @click="move(step + 1)">
            {{ step === stages.length - 1 ? '查看差异' : '下一步' }}
          </button>
          <small>未回答或留空的栏目保留原值</small>
        </div>
      </div>

      <aside class="scroll" aria-label="事实来源和追问">
        <h3>已有名称与出处</h3>
        <p>选用一个名称后，仍需逐栏确认要同步的位置。</p>
        <article v-for="group in names" :key="group.fact">
          <strong>{{ group.label }}</strong>
          <span v-if="group.conflict" class="warning"> · 多处名称不一致</span>
          <p v-if="!group.sources.length">原稿尚未填写</p>
          <div v-for="item in group.sources" :key="item.guide.fieldId" class="fact">
            <small>{{ item.guide.section }}</small>
            <div>{{ item.value }}</div>
            <button class="text-action" type="button"
              @click="answer(group.id, item.value, item.guide.fieldId)">
              {{ sources[group.id] === item.guide.fieldId ? '已选用' : '使用此名称' }}
            </button>
          </div>
        </article>
        <template v-if="hints.length">
          <h3>根据业务介绍，请再确认</h3>
          <p v-for="hint in hints" :key="hint">{{ hint }}</p>
        </template>
        <details :open="!!conflicts.length">
          <summary>业务事实与出处 · {{ facts.length }} 项</summary>
          <div v-for="item in facts" :key="item.id" class="fact">
            <button class="text-action" type="button" @click="move(item.stage)">
              {{ item.section }}
            </button>
            <small>{{ item.source === item.section ? ' · 原稿' : ' · ' + item.source }}</small>
            <p :class="{ warning: item.conflict }">{{ item.value }}</p>
          </div>
        </details>
      </aside>
    </div>

    <template v-else>
      <p>单位名称会影响整批 {{ batch.objects.length }} 个对象的封面和表一。
        报告与表二只修改当前对象，请另行检查其他报告的单位落款。</p>
      <p v-if="!review.length">本次没有待写入的差异。可以返回访谈补充回答。</p>
      <div v-else class="columns">
        <div>
          <div class="row">
            <strong>{{ review.length }} 处差异</strong>
            <button class="text-action" type="button"
              @click="selected = review.filter(row => !row.before.trim()).map(row => row.id)">
              仅选空栏
            </button>
            <button class="text-action" type="button" @click="selected = []">取消勾选</button>
          </div>
          <div class="scroll">
            <label v-for="row in review" :key="row.id" class="choice change">
              <input type="checkbox" :checked="selected.includes(row.id)" @change="toggle(row.id)">
              <span>
                <strong>{{ row.section }}</strong>
                <small>{{ row.source }}</small>
                <span :class="{ warning: row.before }">当前　{{ row.before || '未填' }}</span>
                <span>候选　{{ row.after }}</span>
              </span>
            </label>
          </div>
        </div>
        <aside class="scroll">
          <h3>需要另外核对 · {{ affected.length }} 栏</h3>
          <p>这里列出与已选变更相关、仍有原值的栏目及使用旧称的正文。
            正文不自动替换，返回专业表单会离开访谈。</p>
          <article v-for="item in affected" :key="item.fieldId">
            <button class="text-action" type="button" @click="emit('locate', item.fieldId)">
              查看{{ item.section }}
            </button>
            <p>{{ values[item.fieldId] }}</p>
          </article>
        </aside>
      </div>
      <div class="row actions">
        <button type="button" class="button neutral" @click="move(0)">返回访谈</button>
        <button type="button" class="button primary" :disabled="!selected.length" @click="apply">
          确认写入 {{ selected.length }} 项
        </button>
      </div>
    </template>
  </section>
</template>

<style scoped>
.interview { display: grid; gap: 12px; font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
h2, h3, p { margin: 0; }
h2 { font-size: 18px; color: var(--primary); padding-right: 35px; }
h3 { font-size: 15px; }
p, small { color: var(--muted); font-size: 13px; }
.warning { color: #8a450a; }
.error-message { color: #b42318; }
.columns { display: grid; grid-template-columns: minmax(0, 2fr) minmax(255px, 1fr); gap: 18px; }
.columns > *, .interview > * { min-width: 0; }
.scroll { max-height: 53dvh; overflow: auto; }
.row { display: flex; align-items: center; gap: 9px; flex-wrap: wrap; }
.stages button, .options label {
  background: var(--paper); border: 1px solid var(--line); border-radius: 7px;
  padding: 6px 11px; color: var(--primary); cursor: pointer;
}
.stages button[aria-pressed="true"] { background: var(--primary); color: white; }
aside { background: var(--c-primary-50); border-radius: 9px; padding: 14px; }
aside article, details, .actions { margin-top: 12px; padding-top: 8px; border-top: 1px solid var(--line); }
aside article + h3 { margin-top: 14px; }
.fact, aside p { margin-top: 6px; }
summary { cursor: pointer; }
fieldset { min-width: 0; margin: 10px 0 15px; border: 0; padding: 0 6px 0 0; }
legend { font-weight: 600; padding: 0; }
fieldset p { margin: 4px 0 7px; }
input, textarea { width: 100%; min-width: 0; background: var(--paper); }
.choice { display: flex; align-items: baseline; gap: 7px; cursor: pointer; }
.choice input { min-height: 0; width: 15px; height: 15px; flex: none; accent-color: var(--primary); }
.change { padding: 10px 0; border-bottom: 1px solid var(--line); }
.change span, .change small { display: block; white-space: pre-wrap; }
@media (max-width: 720px) {
  .columns { grid-template-columns: minmax(0, 1fr); }
  .scroll { max-height: none; }
}
</style>
