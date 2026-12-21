<script setup lang="ts">
import { computed, onScopeDispose, ref, shallowRef, watch } from 'vue'
import type { Batch } from './batch'
import { optionValues, toggleOption, type Guide, type Values } from './fields'
import {
  adoptedGuidanceState, businessFacts, clearGuidanceAnswer, confirmInterview, deferGuidanceQuestion,
  followUps, interviewGuidanceView, promptFor, questions, recordGuidanceAnswer, restoreGuidanceQuestion,
  reviewInterview, setGuidanceStep, sharedNames, stages, type PendingQuestion, type ReviewRow,
} from './interview'
import {
  decodeGuidanceState, emptyGuidanceState, validateGuidanceState, type DeferReason, type GuidanceStateV1,
} from './guidanceState'
import { CheckBlockedError, type PlatformCheckTarget } from './platformChecks'
import {
  PlatformGuidanceController, mapGuidanceQuestion, type PlatformGuidanceState, type GuidancePromptRow,
} from './platformGuidance'

const props = defineProps<{ guides: Guide[]; values: Values; batch: Batch; taskId?: string; guidanceRaw?: string; prepare?: () => Promise<PlatformCheckTarget> }>()
const emit = defineEmits<{ apply: [values: Values]; locate: [id: string]; guidance: [state: GuidanceStateV1 | null]; refreshResource: [] }>()
const selected = ref<string[]>([])
const review = shallowRef<ReviewRow[]>([])
const error = ref('')
const issue = ref('')
const activePrompt = ref<string | null>(null)
const current = computed(() => props.batch.objects[props.batch.selected]!)
/** 草稿归属当前任务、对象、表六和当前引导；本地无平台任务时仅内存，不向平台保存。 */
function expectedContext() {
  return { taskId: props.taskId || '__memory_only__', objectIndex: props.batch.selected,
    sheetIndex: current.value?.current ?? 0, guides: props.guides }
}
const state = ref<GuidanceStateV1>(emptyGuidanceState(expectedContext()))
const planState = ref<PlatformGuidanceState>({ phase: 'idle', busy: false, error: '' })
const platformMode = computed(() => !!props.taskId)
const plan = computed(() => planState.value.plan)
const planReady = computed(() => !platformMode.value || (planState.value.phase === 'ready' && !!plan.value))
const guidanceController = new PlatformGuidanceController({
  taskId: () => props.taskId || '', guides: () => props.guides,
  prepare: async () => {
    if (!props.prepare) throw new CheckBlockedError('当前访谈尚未接入平台保存闸门，不能取得服务端引导计划；不会用本机问题列表冒充。', 'invalid_target')
    return await props.prepare()
  },
  onState: next => { planState.value = next },
})
const step = computed(() => state.value.step)
const answers = computed(() => state.value.answers)
const sources = computed(() => state.value.sources)
const merged = computed(() => ({ ...props.values, ...state.value.answers }))
const guideIndex = computed(() => new Map(props.guides.map(guide => [guide.fieldId, guide])))
/** 本地状态只用于展示尚未确认的访谈草稿和交互；平台待答问题必须来自服务端计划，绝不由本地 questions 补齐。 */
const localView = computed(() => interviewGuidanceView(props.guides, props.values, state.value))
const serverMeta = computed(() => {
  const map = new Map<string, { stage: number; stageLabel: string; section: string; prompt: string }>()
  if (!plan.value) return map
  for (const item of [...plan.value.questions, ...plan.value.answered, ...plan.value.deferred]) {
    map.set(item.fieldId, { stage: item.stage, stageLabel: item.stageLabel, section: item.section, prompt: item.prompt })
  }
  return map
})
const answeredRows = computed(() => localView.value.answered.map(item => {
  const meta = serverMeta.value.get(item.id)
  return meta ? { ...item, stage: meta.stage, section: meta.section, prompt: meta.prompt } : item
}))
const deferredRows = computed(() => localView.value.deferred.map(item => {
  const meta = serverMeta.value.get(item.id)
  return meta ? { ...item, stage: meta.stage, section: meta.section, prompt: meta.prompt } : item
}))
const activeAnsweredIds = computed(() => new Set(localView.value.answered.filter(item => item.active || item.adopted).map(item => item.id)))
const activeDeferredIds = computed(() => new Set(localView.value.deferred.filter(item => item.active).map(item => item.id)))
/** 仅消费服务端三组问题：待答直接显示；已答/暂缓在本地撤销或恢复后重新显示，不读取本地 questions 补齐。 */
const serverRows = computed<GuidancePromptRow[]>(() => {
  if (!platformMode.value || !planReady.value || !plan.value) return []
  return [...plan.value.questions, ...plan.value.answered, ...plan.value.deferred].flatMap(question => {
    const row = mapGuidanceQuestion(question, props.guides); return row ? [row] : []
  })
})
const planEmpty = computed(() => platformMode.value && planReady.value && plan.value?.questions.length === 0)
const activeAnswered = computed<PendingQuestion | null>(() => {
  const id = activePrompt.value
  if (!id) return null
  const item = answeredRows.value.find(entry => entry.id === id && entry.stage === step.value)
  const guide = guideIndex.value.get(id)
  if (!item || !guide) return null
  return { stage: item.stage, guide, prompt: item.prompt, stale: false, prior: state.value.answers[id] ?? '' }
})
const prompts = computed(() => {
  const list: PendingQuestion[] = platformMode.value
    ? serverRows.value.filter(row => row.stage === step.value && !activeAnsweredIds.value.has(row.guide.fieldId) && !activeDeferredIds.value.has(row.guide.fieldId))
    : localView.value.pending.filter(row => row.stage === step.value)
  if (activeAnswered.value && !list.some(row => row.guide.fieldId === activeAnswered.value!.guide.fieldId)) list.push(activeAnswered.value)
  return list
})
function promptReason(row: PendingQuestion) { return 'originState' in row && (row as GuidancePromptRow).originState === 'pending' ? String((row as GuidancePromptRow).reasonMessage) : '' }
function serverStage(id: string) { return serverMeta.value.get(id)?.stage ?? promptFor(id)?.stage }
const names = computed(() => sharedNames(props.guides, props.values))
const facts = computed(() => businessFacts(props.guides, props.values, state.value.answers))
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

function sameState(left: GuidanceStateV1, right: GuidanceStateV1) { return JSON.stringify(left) === JSON.stringify(right) }
/**
 * 用途 仅在平台确认保存时发送未确认访谈草稿；空草稿且位于第一步时发送 null 以移除元数据。
 * 参数 无。
 * 返回值 无；本地事件不表示平台已保存，工作台仍由 Saver 决定真实状态。
 */
function emitGuidance() {
  if (!props.taskId) return
  const checked = validateGuidanceState(state.value, expectedContext())
  if (!checked.state) { issue.value = checked.issue ?? '访谈草稿归属无效，未发送保存。'; return }
  if (!Object.keys(checked.state.answers).length && !Object.keys(checked.state.deferred).length && checked.state.step === 0) emit('guidance', null)
  else emit('guidance', checked.state)
}
function commit(next: GuidanceStateV1) { state.value = next; error.value = ''; emitGuidance() }
/**
 * 用途 从当前对象/表六/任务对应元数据恢复草稿；损坏、错版或错归属只提示并忽略，不自动采用旧答案。
 * 参数 无。
 * 返回值 无。
 */
function restoreFromProps() {
  const expected = expectedContext()
  const decoded = decodeGuidanceState(props.guidanceRaw, expected)
  const next = decoded.state ?? emptyGuidanceState(expected)
  const unchanged = !!decoded.state && sameState(state.value, next)
  error.value = ''; selected.value = []; activePrompt.value = null
  if (unchanged) { issue.value = ''; return }
  state.value = next
  issue.value = decoded.issue ?? ''
  review.value = []
  if (next.step === stages.length) {
    try { review.value = reviewInterview(props.guides, props.values, next.answers, next.sources) }
    catch { state.value = { ...next, step: 0 }; issue.value = '已恢复访谈位置，但当前正式内容无法生成差异；请重新核对回答。' }
  }
}
watch([() => props.taskId, () => props.batch.selected, () => current.value?.current,
  () => props.guidanceRaw, () => props.guides], restoreFromProps, { immediate: true })
/** 平台任务打开或切换任务/对象/表六时重新保存并获取权威计划；无平台任务时仅内存本地模式。 */
function loadPlan() {
  if (!props.taskId) { guidanceController.attachTask(); return }
  void guidanceController.load()
}
watch([() => props.taskId, () => props.batch.selected, () => current.value?.current], loadPlan, { immediate: true })
onScopeDispose(() => guidanceController.dispose())

/**
 * 用途 在本次访谈草稿内记录手填答案或所选同义名称；只在草稿中，不写正式值。
 * 参数 id 为问题编号，value 为回答，source 为可选的原稿来源栏目。
 * 返回值 无；空白撤销草稿回答，依据随当前引导与正式值计算。
 */
function answer(id: string, value: string, source = '') {
  activePrompt.value = id
  commit(recordGuidanceAnswer(state.value, props.guides, props.values, id, value, source))
}
/** 沿用专业表单的选项排序、多选和排他规则，仅更新访谈草稿。 */
function choose(guide: Guide, option: string) {
  answer(guide.fieldId, toggleOption(guide.validatorRule, merged.value[guide.fieldId] ?? '', option))
}
function defer(id: string, reason: DeferReason) {
  activePrompt.value = null
  commit(deferGuidanceQuestion(state.value, props.guides, props.values, id, reason))
}
function restoreDeferred(id: string) {
  const next = restoreGuidanceQuestion(state.value, id)
  activePrompt.value = null; selected.value = []; review.value = []
  commit({ ...next, step: serverStage(id) ?? next.step })
}
function clearAnswer(id: string) {
  if (activePrompt.value === id) activePrompt.value = null
  commit(clearGuidanceAnswer(state.value, id))
}
function correctAnswer(id: string) {
  const stage = serverStage(id)
  if (stage === undefined) return
  activePrompt.value = id; selected.value = []; review.value = []
  commit({ ...state.value, step: stage })
}
/** 切换步骤或生成待核实的逐栏预览；步骤仅作访谈草稿位置保存。 */
function move(next: number) {
  if (!Number.isInteger(next) || next < 0 || next > stages.length) return
  error.value = ''; selected.value = []; activePrompt.value = null
  try {
    const rows = next === stages.length ? reviewInterview(props.guides, props.values, state.value.answers, state.value.sources) : []
    state.value = setGuidanceStep(state.value, next)
    review.value = rows
    emitGuidance()
  } catch (problem) {
    error.value = problem instanceof Error ? problem.message : '请检查访谈答案'
  }
}
function toggle(id: string) {
  selected.value = selected.value.includes(id) ? selected.value.filter(key => key !== id) : [...selected.value, id]
}
/** 用户确认差异后先把已完整采纳的回答从草稿清理，再由工作台统一写入正式字段并等待平台回执。 */
function apply() {
  try {
    const delta = confirmInterview(review.value, selected.value, props.values, props.guides)
    if (!Object.keys(delta).length) return
    const next = adoptedGuidanceState(state.value, props.guides, props.values, selected.value, delta)
    state.value = next; activePrompt.value = null
    emitGuidance()
    emit('apply', delta)
    selected.value = []
    try { review.value = reviewInterview(props.guides, { ...props.values, ...delta }, next.answers, next.sources) }
    catch { review.value = []; error.value = '已采纳所选字段；剩余访谈草稿需重新核对，未自动写入。' }
  } catch (problem) {
    error.value = problem instanceof Error ? problem.message : '请重新核对差异'
  }
}
</script>

<template>
  <section class="interview">
    <h2>智能访谈与共享事实</h2>
    <p>当前对象 {{ batch.selected + 1 }} · 表六 {{ current.current + 1 }}。
      <template v-if="taskId">未确认回答仅作为本平台任务的访谈草稿交给保存流程（未写入正式字段，也不发送给模型）；是否保存成功以平台回执和页面保存状态为准，确认保存后可跨设备恢复。待答问题来自平台按已保存任务生成的服务端确定性引导计划，不使用本机问题列表补齐；只有点击核对差异并确认写入后才更新正式表单。</template>
      <template v-else>当前未连接平台任务，未确认回答只保留在本次页面内存，关闭不保留，也不会写入正式字段。</template>
      可以稍后补、暂不清楚或改用专业表单。</p>
    <p v-if="issue" class="warning banner" role="status">{{ issue }}</p>
    <div role="group" aria-label="访谈步骤" class="row stages">
      <button v-for="(stage, i) in stages" :key="stage" type="button"
        :aria-pressed="step === i" :disabled="platformMode && !planReady" @click="move(i)">{{ i + 1 }} {{ stage }}</button>
      <button type="button" :aria-pressed="reviewing" :disabled="platformMode && !planReady" @click="move(stages.length)">核对差异</button>
    </div>
    <p v-if="error" class="error-message" role="alert">{{ error }}</p>
    <p v-if="conflicts.length" class="warning">
      表二技术选择与表四使用情况不一致。请返回“云和移动”核实
      {{ conflicts.map(item => item.section).join('、') }}。
    </p>
    <section v-if="platformMode && planReady && plan" class="guidance-plan-meta" aria-label="平台服务端引导计划">
      <p><strong>平台服务端引导计划 · {{ plan.contractVersion }}</strong> · 任务第 {{ plan.revision }} 版 · 对象序号 {{ plan.objectIndex }} · 资源版本 {{ plan.resourceVersion }}</p>
      <p>适用 {{ plan.counts.applicable }} 项 · 待答 {{ plan.counts.pending }}（紧急 {{ plan.counts.urgent }} / 必答 {{ plan.counts.required }} / 可选 {{ plan.counts.optional }}）· 已回答 {{ plan.counts.answered }} · 暂缓 {{ plan.counts.deferred }}。分组计数不代表全部完成、通过或备案已完成。</p>
      <button type="button" class="button neutral small" :disabled="planState.busy" @click="loadPlan">重新获取平台引导计划</button>
      <small>每次先经既有保存闸门保存当前访谈草稿与正式字段，再读取该已保存修订的权威计划；不调用模型，不改正式字段。手工填写/暂缓仍按任务 guidance 草稿保存，重新获取后由服务端过滤已答和有效暂缓项。</small>
    </section>

    <div v-if="!reviewing" class="columns">
      <div>
        <section v-if="!planReady" class="platform-guidance-status" :aria-busy="planState.busy">
          <p v-if="planState.busy || planState.phase === 'idle'" role="status">正在保存当前访谈草稿，经平台保存闸门确认后获取服务端引导计划；取得前不显示本地问题列表。</p>
          <template v-else-if="planState.error">
            <p class="error-message" role="alert">{{ planState.error }}</p>
            <div class="row">
              <button type="button" class="button primary small" :disabled="planState.busy" @click="loadPlan">重试获取平台引导计划</button>
              <button v-if="planState.errorKind === 'resource_version'" type="button" class="button neutral small" @click="emit('refreshResource')">刷新任务资源版本</button>
            </div>
            <p>未取得平台计划前不展示本机问题列表，也不会静默回退或用本地问题补齐服务端未返回的问题；本机已有访谈草稿仍保留，可由平台回执核对。</p>
          </template>
        </section>
        <template v-else>
        <p v-if="step === 3">不同数据类别可在专业表单新增表六。此处只填写当前一张和本对象的总体描述；数据项访谈草稿只绑定当前表六。</p>
        <p v-if="step === 4">请说明可核实的影响。等级、受损矩阵和结论须另行人工确认。</p>
        <p v-if="!prompts.length" class="empty-plan" role="status">{{ planEmpty ? '当前没有待答问题。平台计划未返回待答项（可能已答、暂缓、条件不适用或暂无可访谈字段）；这不代表全部完成、通过或备案已完成。仍可查看已回答/暂缓或核对差异，也可稍后重新获取计划。' : '当前阶段没有待答问题，可继续下一阶段；已回答的可查看或纠正，暂缓的可恢复作答。当前阶段为空不代表全部完成或通过。' }}</p>
        <div class="scroll" :key="step">
          <fieldset v-for="row in prompts" :key="row.guide.fieldId">
            <legend>{{ row.prompt }}</legend>
            <p>{{ row.guide.section }} · {{ row.guide.howToFill }}</p>
            <p v-if="row.stale" class="warning">问题依据或对应正式值已变化，旧草稿仅作参考，请重新确认；不会自动当作已采纳。</p>
            <p v-if="promptReason(row)" class="warning server-reason">{{ promptReason(row) }}</p>
            <div v-if="row.guide.validatorRule.options?.length" class="row options">
              <label v-for="option in row.guide.validatorRule.options" :key="option" class="choice">
                <input :type="row.guide.validatorRule.type === 'multi_select' ? 'checkbox' : 'radio'"
                  :name="'interview-' + row.guide.fieldId" :value="option"
                  :checked="optionValues(row.guide.validatorRule, merged[row.guide.fieldId] ?? '').includes(option)"
                  @change="choose(row.guide, option)">{{ option }}
              </label>
            </div>
            <textarea v-else-if="row.guide.docType === 'grading_report' ||
              row.guide.fieldId === 'form_t2_04_business_description'"
              rows="3" :aria-label="row.prompt" :value="merged[row.guide.fieldId] ?? ''"
              placeholder="只写已确认的事实，可稍后补"
              @input="answer(row.guide.fieldId, ($event.target as HTMLTextAreaElement).value)"></textarea>
            <input v-else :value="merged[row.guide.fieldId] ?? ''" :aria-label="row.prompt"
              :inputmode="row.guide.validatorRule.type === 'positive' ? 'numeric' : 'text'"
              @input="answer(row.guide.fieldId, ($event.target as HTMLInputElement).value)">
            <div class="row prompt-actions">
              <button v-if="activePrompt === row.guide.fieldId && Object.hasOwn(answers, row.guide.fieldId)"
                type="button" class="button neutral small" @click="activePrompt = null">完成回答</button>
              <button v-if="Object.hasOwn(answers, row.guide.fieldId)" type="button" class="text-action"
                @click="clearAnswer(row.guide.fieldId)">撤销此回答</button>
              <button type="button" class="text-action" @click="defer(row.guide.fieldId, 'later')">稍后补</button>
              <button type="button" class="text-action" @click="defer(row.guide.fieldId, 'unclear')">暂不清楚</button>
            </div>
          </fieldset>
        </div>
        <div class="row actions">
          <button v-if="step" type="button" class="button neutral" @click="move(step - 1)">上一步</button>
          <button type="button" class="button primary" @click="move(step + 1)">
            {{ step === stages.length - 1 ? '查看差异' : '下一步' }}
          </button>
          <small>未回答或留空的栏目保留原值；草稿回答只有确认写入后才进正式字段</small>
        </div>
        </template>
      </div>

      <aside class="scroll" aria-label="事实来源、暂缓与已回答">
        <template v-if="deferredRows.length">
          <h3>暂缓与不清楚 · {{ deferredRows.length }}</h3>
          <p>暂缓项不重复追问；依据变化或切回后会重新列为待答。</p>
          <article v-for="item in deferredRows" :key="item.id" class="deferred">
            <button class="text-action" type="button" @click="restoreDeferred(item.id)">恢复作答</button>
            <strong>{{ item.prompt }}</strong>
            <small>{{ item.section }} · {{ item.reason === 'later' ? '稍后补' : '暂不清楚' }}
              <template v-if="!item.active"> · 依据已变化，已重新列为待答</template>
              <template v-else-if="!item.applicable"> · 当前条件下不适用</template>
            </small>
          </article>
        </template>
        <template v-if="answeredRows.length">
          <h3>已回答草稿 · {{ answeredRows.length }}</h3>
          <p>依据未变的问题不重复作为待答；未确认写入前不会修改正式字段。</p>
          <article v-for="item in answeredRows" :key="item.id" class="answered">
            <strong>{{ item.prompt }}</strong>
            <small>{{ item.section }} · {{ item.adopted ? '正式字段已是此值' : item.active ? '已回答，未写入正式字段' : item.needsReview ? '依据已变化，待复查' : '已回答' }}
              <template v-if="!item.applicable"> · 当前条件下不适用</template>
            </small>
            <p>{{ item.answer }}</p>
            <div class="row">
              <button v-if="item.applicable" class="text-action" type="button" @click="correctAnswer(item.id)">纠正此回答</button>
              <button class="text-action" type="button" @click="clearAnswer(item.id)">撤销草稿回答</button>
            </div>
          </article>
        </template>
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
      <p v-if="!review.length">本次没有待写入的差异。已完整采纳的回答已从草稿清理；可返回访谈补充回答。</p>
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
.banner { padding: 8px 11px; border: 1px solid #d7a24c; border-radius: 7px; background: #fff7e8; }
.guidance-plan-meta, .platform-guidance-status { display: grid; gap: 6px; padding: 10px 12px; border: 1px solid #b8cce4; border-radius: 8px; background: #f3f8fe; margin: 8px 0; }
.guidance-plan-meta p, .platform-guidance-status p { margin: 0; line-height: 1.6; }
.guidance-plan-meta small { color: var(--muted); line-height: 1.55; }
.guidance-plan-meta .button, .platform-guidance-status .button { justify-self: start; white-space: normal; text-align: left; }
.empty-plan { padding: 9px 11px; border: 1px dashed var(--line); border-radius: 7px; background: var(--paper); }
.server-reason { font-size: 12px; }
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
aside article strong { display: block; }
.answered p { color: var(--text); white-space: pre-wrap; }
.prompt-actions { margin-top: 7px; gap: 12px; }
.text-action { font-size: 12px; padding: 0; font-weight: 500; }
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
