<script setup lang="ts">
import { computed, nextTick, onScopeDispose, reactive, ref, toRaw, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { errorText, isAbort } from '../../lib/api'
import { formatSize, formatTime, levels, statuses, type Attachment, type Page } from '../../lib/domain'
import { replyOwner, sameCorrectionRound, stageOperatorReplies } from '../../lib/filingCorrections'
import { scopedBusinessPath } from '../../lib/scopedBusiness'
import { session } from '../../lib/session'
import { automatic, type Batch } from './batch'
import type { Guide, Values } from './fields'
import {
  historyFiles, historyPage, historyWord, loadFiling, portalDifferences, portalScope,
  returnedOpinionRecord, type PortalFiling,
} from './portal'
import {
  correctionPlan, correctionRows, correctionStateSnapshot, correctionSummary, portalState, type CorrectionIssue,
} from './portalTasks'
import {
  decodeCorrectionState, revalidateCorrectionState, validateCorrectionState, type CorrectionExpected, type CorrectionStateV1,
} from './correctionState'

import { correctionReview, issueTopics, type LiveReview } from './closure'
import type { Recommendation, TopicIndex } from './proactive'

const props = defineProps<{
  reviewResult?: LiveReview
  directory?: TopicIndex
  owner: string
  batch: Batch
  guides: Guide[]
  values: Values
  taskId?: string
  correctionRaw?: string
  pendingSave?: boolean
  focusItem?: Pick<CorrectionIssue, 'filingId' | 'returnVersion' | 'itemIndex'>
}>()
const emit = defineEmits<{
  read: [topic: Recommendation, fieldId: string]
  apply: [values: Values]
  import: [file: File]
  locate: [id: string]
  review: []
  correction: [state: CorrectionStateV1 | null]
}>()
const route = useRoute()
const router = useRouter()
const unit = computed(() => portalScope(session.value, props.owner))
const subject = computed(() => props.batch.objects[props.batch.selected]!)
const sheet = computed(() => subject.value.sheets[subject.value.current]!)
const state = computed(() => reactive(portalState(props.owner, props.batch)))
const record = computed(() => state.value.selected)
const plan = computed(() => state.value.plan)
const changes = computed(() => record.value ? portalDifferences(props.guides, props.values, record.value) : [])
const fieldOptions = computed(() => props.guides.filter(g => !automatic.test(g.fieldId)))
const rows = computed(() => {
  if (!plan.value) return []
  const values = { ...props.batch.shared.values, ...subject.value.values, ...state.value.sheet?.values }
  return correctionRows(plan.value, values, props.guides)
})
const wrongSheet = computed(() => toRaw(state.value.sheet) !== toRaw(sheet.value) &&
  rows.value.some(row => row.fieldId.startsWith('form_t6_')))
const reviewSlot = computed(() => subject.value.sheets.findIndex(s => toRaw(s) === toRaw(state.value.sheet)))
const guideIndex = computed(() => new Map(props.guides.map(guide => [guide.fieldId, guide])))
const references = computed(() => {
  const directory = props.directory
  const release = directory?.knowledgeReleaseId
  if (!release || !directory || !editable.value || wrongSheet.value) return []
  return rows.value.map(row => {
    if (row.hidden || !row.fieldId || row.fieldId === 'external') return
    const topic = issueTopics(directory.items, [row.fieldId], props.values, guideIndex.value,
      row.task.title + ' ' + row.task.quote)[0]
    if (topic) return { ...topic, release, catalog: directory.catalogVersion }
  })
})
const done = computed(() => rows.value.filter(row => row.done).length)
const appliedConsistent = computed(() => (state.value.applied ?? []).filter(item =>
  (props.values[item.fieldId] ?? '') === item.after).length)
const link = computed(() => {
  const source = plan.value?.source ?? (!plan.value ? record.value : undefined)
  const path = source?.status === 'returned'
    ? scopedBusinessPath('operator', 'filings', source.id) : '/operator/filings'
  return { path, query: { organization: unit.value } }
})

const page = ref<Page<PortalFiling>>()
const files = ref<Attachment[]>()
const checked = ref<string[]>([])
const busy = ref(false)
const failure = ref('')
const replace = ref(false)
const locating = ref<number>()
const verification = ref<'valid' | 'pending' | 'stale' | 'unavailable'>('valid')
const restoreIssue = ref('')
let pending: AbortController | undefined
let restorePending: AbortController | undefined
let restoreGeneration = 0
let suppressWatch = 0
let lastPublished: string | null | undefined
const editable = computed(() => verification.value === 'valid')
const proposals = computed(() => rows.value.flatMap(({ task, reply }) =>
  task.itemIndex !== undefined && reply ? [{ itemIndex: task.itemIndex, reply }] : []))
const focusIndex = computed(() => {
  const focus = props.focusItem
  const round = plan.value?.round
  if (editable.value && focus && round && focus.filingId === round.filingId &&
      focus.returnVersion === round.returnVersion && round.items[focus.itemIndex]) return focus.itemIndex
})
const panel = ref<HTMLElement>()
watch(focusIndex, async index => {
  if (index === undefined) return
  await nextTick()
  const card = panel.value?.querySelector?.<HTMLElement>('[data-correction-index="' + index + '"]')
  card?.focus({ preventScroll: true })
  card?.scrollIntoView({ block: 'center' })
}, { immediate: true })

function expectedContext(): CorrectionExpected {
  return { taskId: props.taskId || '', objectIndex: props.batch.selected, sheetIndex: subject.value?.current ?? 0,
    guides: props.guides, unit: unit.value }
}
function toFiling(value: CorrectionStateV1['selected']): PortalFiling | undefined {
  return value ? { id: value.id, number: value.number, organizationName: value.organizationName, systemName: value.systemName,
    status: value.status as PortalFiling['status'], ...(value.level ? { level: value.level } : {}),
    ...(value.cancelledAt ? { cancelledAt: value.cancelledAt } : {}) } : undefined
}
function quietly<T>(work: () => T): T { suppressWatch++; try { return work() } finally { suppressWatch-- } }
/**
 * 用途 清理本页补正内存草稿，不修改正式备案。
 * 参数 clearLinks 表示是否同时清除已经处理的办理入口。
 * 返回值 无。
 */
function resetMemory(clearLinks = false) {
  quietly(() => {
    const current = state.value
    current.text = ''; current.selected = undefined; current.opinionSource = undefined
    current.opinionEventAt = undefined; current.planOpinionAt = undefined; current.plan = undefined; current.sheet = undefined
    current.opinionRound = undefined
    current.applied = []
    if (clearLinks) current.links.clear()
  })
}
/**
 * 用途 将已校验的草稿恢复到本页内存，不写正式字段或调用接口。
 * 参数 snapshot 为补正快照，replaceLinks 表示是否重置既有办理入口。
 * 返回值 无。
 */
function applySnapshot(snapshot: CorrectionStateV1, replaceLinks = false) {
  quietly(() => {
    const current = state.value
    current.text = snapshot.text
    current.selected = toFiling(snapshot.selected)
    current.opinionSource = toFiling(snapshot.opinionSource)
    current.opinionEventAt = snapshot.opinionEventAt || undefined
    current.opinionRound = snapshot.opinionRound
    current.planOpinionAt = snapshot.plan?.opinionEventAt || undefined
    current.plan = snapshot.plan ? { original: snapshot.plan.original, source: toFiling(snapshot.plan.source),
      round: snapshot.plan.round, before: { ...snapshot.plan.before },
      tasks: snapshot.plan.tasks.map(task => ({
        itemIndex: task.itemIndex,
        fieldId: task.fieldId, quote: task.quote, title: task.title, advice: task.advice,
        confirmed: task.confirmed ? { ...task.confirmed } : undefined,
      })) } : undefined
    current.sheet = snapshot.plan ? subject.value.sheets[snapshot.sheetIndex] : undefined
    current.applied = snapshot.applied.map(item => ({ ...item }))
    if (replaceLinks) current.links.clear()
    for (const id of snapshot.links) current.links.add(id)
  })
}
function currentSnapshot(): CorrectionStateV1 | null | undefined {
  if (!props.taskId || !unit.value) return undefined
  let bound = subject.value.current
  if (state.value.plan) {
    const rawSheet = toRaw(state.value.sheet)
    bound = subject.value.sheets.findIndex(item => toRaw(item) === rawSheet)
    if (bound < 0) return undefined
  }
  const expected = expectedContext()
  if (bound !== expected.sheetIndex) return undefined
  return correctionStateSnapshot(state.value, expected, bound)
}
function serializedMemory() {
  const snapshot = currentSnapshot()
  return snapshot === undefined ? undefined : snapshot ? JSON.stringify(snapshot) : null
}
/** 仅在当前上下文可编辑时发出补正草稿；工作台校验后再经 save/Saver 保存，不代表平台已确认。 */
function publishState(force = false) {
  if (!props.taskId || verification.value !== 'valid' || !unit.value) return
  const snapshot = currentSnapshot()
  if (snapshot === undefined) return
  const encoded = snapshot ? JSON.stringify(snapshot) : null
  if (!force && encoded === lastPublished) return
  lastPublished = encoded
  emit('correction', snapshot)
}
function cancelRestore() {
  restoreGeneration++
  restorePending?.abort()
  restorePending = undefined
}
function memoryMatchesRaw() {
  const memory = serializedMemory()
  if (memory === undefined || memory !== (props.correctionRaw ?? null)) return false
  return memory === null || !!validateCorrectionState(JSON.parse(memory), expectedContext()).state
}
/** 正在重新核实最新正式状态与公开退回事件；拒绝切换上下文后的迟到回执。 */
async function verifySaved(saved: CorrectionStateV1, generation: number) {
  restorePending = new AbortController()
  const { signal } = restorePending
  try {
    const result = await revalidateCorrectionState(saved, expectedContext(), signal)
    if (signal.aborted || generation !== restoreGeneration) return
    if (result.status === 'valid') {
      applySnapshot(result.state, true)
      verification.value = 'valid'; restoreIssue.value = ''
      lastPublished = serializedMemory() ?? null
    } else {
      verification.value = result.status; restoreIssue.value = result.message
      applySnapshot(result.state, true)
    }
  } catch {
    if (signal.aborted || generation !== restoreGeneration) return
    verification.value = 'unavailable'
    restoreIssue.value = '无法从当前账号单位重新核实关联备案及公开退回记录，旧补正草稿已降级为只读；不会自动采用、写入或清除平台正式决定。请检查权限或网络后重试或重新选择。'
  } finally {
    if (generation === restoreGeneration) restorePending = undefined
  }
}
/**
 * 用途 按当前任务/对象/表六/单位/引导解码平台草稿；坏稿或错归属只读忽略，旧原始元数据不自动清除。
 * 参数 force 为真时重试向平台核实；合法草稿在确认前不允许编辑或应用。
 * 返回值 无。
 */
function restoreFromProps(force = false) {
  if (!props.taskId) {
    cancelRestore(); verification.value = 'valid'; restoreIssue.value = ''; lastPublished = undefined
    return
  }
  // 只跳过本次在已核实面板内发出的回显。重新打开面板时仍须重读正式事件。
  if (!force && lastPublished !== undefined && verification.value === 'valid' && memoryMatchesRaw()) return
  cancelRestore()
  if (!unit.value) {
    resetMemory(true); verification.value = 'stale'; lastPublished = null
    restoreIssue.value = '当前账号或单位无权恢复该补正草稿，已保持只读；不会采用旧进度，也不会修改或清除正式案件。'
    return
  }
  const decoded = decodeCorrectionState(props.correctionRaw, expectedContext())
  if (!decoded.state) {
    resetMemory(true)
    if (props.correctionRaw !== undefined && props.correctionRaw !== '') {
      verification.value = 'stale'; lastPublished = null
      restoreIssue.value = decoded.issue ?? '补正草稿版本或归属无效，已忽略；不会套用旧进度，也不会修改或清除正式案件。'
    } else { verification.value = 'valid'; restoreIssue.value = ''; lastPublished = null }
    return
  }
  applySnapshot(decoded.state, true)
  verification.value = 'pending'; restoreIssue.value = ''
  lastPublished = serializedMemory() ?? null
  const generation = restoreGeneration
  void verifySaved(decoded.state, generation)
}
function retryVerification() { restoreFromProps(true) }
/** 明确由用户丢弃当前补正草稿并重新开始；只清除本任务的前端补正元数据，不操作正式案件。 */
function discardDraft() {
  cancelRestore()
  resetMemory(true)
  verification.value = 'valid'; restoreIssue.value = ''; lastPublished = undefined
  publishState(true)
}

/**
 * 用途 统一管理面板只读请求，拒绝关闭、切换单位或对象后的迟到回执。
 * 参数 work 为接受取消信号的读取操作。
 * 返回值 请求任务，错误保留在当前面板供重试。
 */
async function read(work: (signal: AbortSignal) => Promise<void>) {
  if (!unit.value || busy.value) return
  pending = new AbortController()
  const { signal } = pending
  busy.value = true
  failure.value = ''
  try {
    await work(signal)
  } catch (error) {
    if (!signal.aborted && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (!signal.aborted) busy.value = false
  }
}

/** 根据用户请求分页查看本人单位的备案。 */
function browse(cursor?: string) {
  void read(async signal => {
    const result = await historyPage(unit.value, signal, cursor)
    if (!signal.aborted) page.value = result
  })
}

/**
 * 用途 从当前单位重新读取指定正式记录，核实中或已冻结的草稿不能被选择操作替换。
 * 参数 id 为备案标识，fromDetail 表示从本人退回记录跳转并直接读取公开意见。
 * 返回值 无。
 */
function choose(id: string, fromDetail = false) {
  if (!editable.value || busy.value) return
  quietly(() => { checked.value = []; files.value = undefined; state.value.selected = undefined })
  void read(async signal => {
    const selected = await loadFiling(unit.value, id, signal)
    if (signal.aborted) return
    quietly(() => { state.value.selected = selected })
    page.value = undefined
    if (fromDetail) {
      await loadOpinion(signal, selected)
      if (!signal.aborted) { quietly(() => state.value.links.add(id)); publishState() }
    } else publishState()
  })
}

/**
 * 用途 加载本人最新公开退回原文及公开事件时间；已有补正进度时只更新待解析文本，不自动替换旧计划。
 * 参数 signal 为本次读取的取消信号，fresh 为本次刚读取的正式记录，省略时重查当前状态。
 * 返回值 异步读取任务，错误交给面板显示。
 */
async function loadOpinion(signal: AbortSignal, fresh?: PortalFiling) {
  const selected = fresh ?? await loadFiling(unit.value, record.value!.id, signal)
  if (signal.aborted) return
  const original = await returnedOpinionRecord(selected, signal)
  if (signal.aborted) return
  const focus = props.focusItem
  if (focus && !plan.value && focus.filingId === selected.id &&
      (focus.returnVersion !== original.round?.returnVersion || !original.round.items[focus.itemIndex])) {
    throw new Error('该退回事项已更新，未按旧位置建单。请刷新问题清单。')
  }
  quietly(() => {
    state.value.selected = selected
    state.value.text = original.comment
    state.value.opinionSource = selected
    state.value.opinionEventAt = original.occurredAt
    state.value.opinionRound = original.round
    replace.value = false
    if (!state.value.plan) {
      const next = correctionPlan(state.value.text, props.guides, props.values, selected, original.round)
      if (next.tasks.length) {
        state.value.plan = next; state.value.planOpinionAt = original.occurredAt
        state.value.sheet = sheet.value; locating.value = undefined
      }
    }
  })
  publishState()
}

/**
 * 用途 按手动输入或平台原文建单，重建前必须再次确认；计划绑定建单时表六与公开退回事件。
 * 参数 无。
 * 返回值 无。
 */
function parseOpinion() {
  const current = state.value
  failure.value = ''
  const next = correctionPlan(current.text, props.guides, props.values, current.opinionSource, current.opinionRound)
  if (!next.tasks.length) { failure.value = '请先填写具体退回意见。'; return }
  if (current.plan && !replace.value) { replace.value = true; return }
  quietly(() => {
    current.plan = next; current.planOpinionAt = current.opinionSource ? current.opinionEventAt : undefined
    current.sheet = sheet.value; locating.value = undefined; replace.value = false
  })
  publishState()
}

/**
 * 用途 用户编辑退回原文后解除公开轮次绑定，保留既有计划直到用户确认替换。
 * 参数 value 为手动输入的补正文本。
 * 返回值 无。
 */
function onOpinionInput(value: string) {
  quietly(() => {
    state.value.text = value
    state.value.opinionSource = undefined
    state.value.opinionEventAt = undefined
    state.value.opinionRound = undefined
    replace.value = false
  })
  publishState()
}

/**
 * 用途 只将用户勾选且有差异的字段送到工作台统一编辑，并记录已带入的历史摘要差异。
 * 参数 无。
 * 返回值 无；不调用正式案件接口。
 */
function apply() {
  if (!unit.value || busy.value || !editable.value) return
  const items = changes.value.filter(item => checked.value.includes(item.fieldId))
  if (!items.length) return
  quietly(() => {
    const kept = state.value.applied.filter(item => !items.some(next => next.fieldId === item.fieldId))
    state.value.applied = [...kept, ...items.map(item => ({ fieldId: item.fieldId, before: item.before, after: item.after }))]
  })
  publishState()
  emit('apply', Object.fromEntries(items.map(item => [item.fieldId, item.after])))
}

/**
 * 用途 在用户主动请求时读取可用于导入比对的原件目录或指定文件；仅只读正式附件摘要。
 * 参数 file 为选中的单份原件，不传时只读取目录。
 * 返回值 无。
 */
function materials(file?: Attachment) {
  const selected = record.value!
  void read(async signal => {
    if (file) {
      const incoming = await historyWord(selected, file, signal)
      if (!signal.aborted && editable.value) emit('import', incoming)
    } else {
      const items = await historyFiles(selected, signal)
      if (!signal.aborted) files.value = items
    }
  })
}
/** 人工勾选/取消核对完成时显式发布草稿；核对快照随计划任务保存，正式字段不变。 */
function toggleConfirmed(row: ReturnType<typeof correctionRows>[number]) {
  row.task.confirmed = row.done ? undefined : row.snapshot
  publishState()
}
/** 人工调整补正任务位置时清除旧确认快照并发布草稿；可指定空位或线下材料。 */
function relocateTask(row: ReturnType<typeof correctionRows>[number], event: Event) {
  row.task.fieldId = (event.target as HTMLSelectElement).value
  row.task.confirmed = undefined
  publishState()
}

/**
 * 用途 返回原办件时再次核对最新事件，仅传递不含填写值的答复建议。
 * 参数 无。
 * 返回值 无；读取失败或在途状态变化时保留当前页面，绝不调用提交流程。
 */
function returnToFiling() {
  const current = plan.value
  const round = current?.round
  const owner = replyOwner(session.value, unit.value)
  if (!round || current?.source?.id !== round.filingId || !owner || !editable.value ||
      props.pendingSave || wrongSheet.value || !proposals.value.length) return
  void read(async signal => {
    const latest = await loadFiling(unit.value, round.filingId, signal)
    const original = await returnedOpinionRecord(latest, signal)
    if (signal.aborted || plan.value !== current || !editable.value || props.pendingSave ||
        owner !== replyOwner(session.value, unit.value) || !proposals.value.length) return
    if (current.original !== original.comment || !sameCorrectionRound(round, original.round)) {
      restoreFromProps(true)
      throw new Error('公开退回事项已变化，请重新核实本轮要求。')
    }
    const cancel = stageOperatorReplies(owner, round, proposals.value)
    const target = link.value
    try {
      const failed = await router.push(target)
      if (failed || router.currentRoute.value.path !== target.path) {
        throw new Error('未能打开原办件，请核实登录状态后重试。')
      }
    } catch (error) {
      cancel()
      throw error
    }
  })
}

watch([state, () => props.taskId, () => props.correctionRaw, () => props.batch.selected, () => subject.value?.current,
  () => props.guides, () => unit.value], () => restoreFromProps(), { immediate: true, flush: 'sync' })
watch([
  unit, state, () => route.query.correction, () => props.focusItem, () => verification.value === 'pending',
], ([name, current, id, focus]) => {
  pending?.abort()
  busy.value = false
  page.value = undefined
  files.value = undefined
  checked.value = []
  failure.value = ''
  replace.value = false
  locating.value = undefined
  if (!name || !editable.value || current.plan || current.text) return
  if (focus) {
    if (!current.selected || current.selected.id === focus.filingId) choose(focus.filingId, true)
    return
  }
  if (typeof id === 'string' && id && route.query.organization === name && !current.links.has(id)) {
    choose(id, true)
  }
}, { immediate: true })
onScopeDispose(() => { pending?.abort(); cancelRestore() })
</script>

<template>
  <div ref="panel" class="portal">
    <p v-if="!unit" role="alert">请使用已绑定单位并有备案办理权限的运营者账号。</p>
    <template v-else>
      <section>
        <div class="bar">
          <h3>历史备案复用</h3>
          <button type="button" class="button neutral small" :disabled="busy" @click="browse()">
            {{ page ? '回到首页' : '查看本单位备案' }}
          </button>
        </div>
        <p>登录单位为 {{ unit }}。名称变更请核对最新证照。封面和表一由本批对象共享。</p>
        <p v-if="busy" role="status">正在读取运营者记录…</p>
        <p v-if="failure" class="error-message" role="alert">{{ failure }}</p>
        <div v-if="page" class="history">
          <p v-if="!page.items.length">本页没有可用记录。</p>
          <button v-for="item in page.items" :key="item.id" class="entry" type="button" :disabled="busy || !editable"
            @click="choose(item.id)">
            <strong>{{ item.systemName }}</strong>
            <span>{{ item.number || '待分配编号' }} · {{ item.cancelledAt ? '已注销' : statuses[item.status] }}</span>
          </button>
          <button v-if="page.nextCursor" type="button" class="text-action" :disabled="busy"
            @click="browse(page.nextCursor)">下一页</button>
        </div>

        <template v-if="record">
          <div class="bar">
            <strong>{{ record.systemName }} · {{ record.number || '待分配编号' }} ·
              {{ record.cancelledAt ? '已注销' : statuses[record.status] }}
              {{ levels[record.level ?? ''] }}</strong>
            <a v-if="record.status === 'returned' && !record.cancelledAt" class="button neutral small"
              :href="'/operator/filings/' + encodeURIComponent(record.id) + '?organization=' + encodeURIComponent(record.organizationName)">
              查看公开要求并在原办件答复
            </a>
            <button v-if="record.status === 'returned' && !record.cancelledAt" type="button"
              class="button neutral small" :disabled="busy || !editable" @click="read(loadOpinion)">载入最新退回意见</button>
            <button type="button" class="button neutral small" :disabled="busy" @click="materials()">
              查看可导入的历史原件
            </button>
          </div>
          <div v-if="files" class="history">
            <p>仅支持 12 MiB 以内的 DOC、DOCX 和备案 ZIP。选择后在导入页核对差异。</p>
            <p v-if="!files.length">未找到符合条件的历史原件。</p>
            <button v-for="file in files" :key="file.id" class="entry" type="button" :disabled="busy || !editable"
              @click="materials(file)">
              <strong>{{ file.fileName }}</strong>
              <span>{{ formatTime(file.uploadedAt) }} · {{ formatSize(file.size) }} · 导入比对</span>
            </button>
          </div>
          <details v-if="changes.length">
            <summary>查看 {{ changes.length }} 处基本信息差异，逐栏确认后带入</summary>
            <p>当前对象为 {{ values.form_t2_01_system_name || '未命名对象' }}。历史等级须重新核实。</p>
            <label v-for="item in changes" :key="item.fieldId" class="difference">
              <input v-model="checked" type="checkbox" :value="item.fieldId" :disabled="!editable">
              <span>{{ item.section }}</span>
              <span>{{ item.before || '未填写' }} → <b>{{ item.after }}</b></span>
            </label>
            <button type="button" class="button primary small" :disabled="busy || !editable || !checked.length" @click="apply">
              带入勾选的 {{ checked.length }} 项
            </button>
          </details>
          <p v-else>没有可带入的基本信息差异。</p>
        </template>
      </section>

      <section>
        <h3>根据退回意见继续修改</h3>
        <p v-if="taskId">补正原文、任务拆解和人工核对进度只作为本平台任务的补正草稿，经保存回执确认后可跨设备续办，不写入正式字段或正式案件。恢复时会用当前账号单位重新核实正式状态与公开退回记录；无法核实或已变化时只读保留，不自动采用。</p>
        <p v-else>旧版本机模式：规则只在本页内存拆解，关闭面板可继续，刷新或离开工作台后原文和进度会清除，不写入平台任务或正式案件。</p>
        <p v-if="taskId && verification === 'pending'" class="verification" role="status">正在向当前账号单位重新核实所选正式备案及公开退回记录…核实完成前不会采用旧草稿，也不能继续修改或带入。</p>
        <template v-else-if="taskId && !editable">
          <div class="verification stale">
            <p role="alert">{{ restoreIssue }}</p>
            <p>当前仅只读降级：不会套用旧补正进度，不会自动修改、写入或清除平台正式决定；正式办理请以办理页最新状态为准。</p>
            <div class="bar">
              <button type="button" class="button neutral small" :disabled="busy" @click="retryVerification">重试核实</button>
              <button type="button" class="button neutral small" :disabled="busy" @click="discardDraft">清除本任务补正草稿并重新开始</button>
            </div>
          </div>
          <details v-if="state.text || state.plan">
            <summary>查看已冻结的旧草稿（只读，不套用）</summary>
            <p v-if="state.text">原补正文本：{{ state.text }}</p>
            <template v-if="state.plan">
              <p>原计划原文：{{ state.plan.original }}</p>
              <p>原计划 {{ state.plan.tasks.length }} 项补正任务、{{ state.applied.length }} 项已带入记录；当前均未启用，不会写入或提交正式材料。</p>
            </template>
          </details>
        </template>
        <template v-else>
        <textarea :value="state.text" rows="3" aria-label="退回意见原文" maxlength="4000"
          placeholder="粘贴退回意见，或从上方退回记录载入。可按行或分号分隔。"
          :disabled="busy" @input="onOpinionInput(($event.target as HTMLTextAreaElement).value)" />
        <div class="bar">
          <button class="button neutral small" type="button" :disabled="busy || !state.text.trim()"
            @click="parseOpinion">{{ replace ? '确认替换现有任务' : '拆解补正任务' }}</button>
          <template v-if="replace">
            <span>原对照与进度将被替换。</span>
            <button class="text-action" type="button" @click="replace = false">取消</button>
          </template>
        </div>
        <p v-if="focusItem && !busy && focusIndex === undefined && (plan || state.text || record)" role="alert">
          当前补正草稿与所选事项不匹配，已保留原草稿。请核实办件和轮次，再决定是否重建。
        </p>
        <template v-if="plan">
          <div class="bar">
            <strong v-if="plan.round">公开退回 · 版本 {{ plan.round.returnVersion }}</strong>
            <strong>{{ done }} / {{ rows.length }} 项已人工核对</strong>
            <progress :value="done" :max="rows.length" aria-label="补正进度" />
            <details><summary>查看本次原文</summary><p>{{ plan.original }}</p></details>
          </div>
          <p v-if="plan.source">
            原退回记录为 {{ plan.source.systemName }}，当前对象为
            {{ values.form_t2_01_system_name || values.report_title_name || '未命名对象' }}。
            请确认两者对应，再替换材料。
          </p>
          <p v-if="wrongSheet" role="alert">
            表六任务属于建单时的数据表，请切回原表。已删除原表时请重新拆解。
          </p>
          <article v-for="(row, index) in rows" :key="index" tabindex="-1"
            :aria-current="focusIndex === index ? 'true' : undefined"
            :data-correction-index="row.task.itemIndex">
            <div class="bar">
              <strong>{{ index + 1 }}. {{ row.task.title }}</strong>
              <button v-if="row.fieldId && row.fieldId !== 'external' && !row.hidden" type="button" class="text-action"
                :disabled="wrongSheet && row.fieldId.startsWith('form_t6_')"
                @click="emit('locate', row.fieldId)">{{ row.section }} →</button>
              <span v-else>{{ row.section }}</span>
              <label class="check">
                <input type="checkbox" :checked="row.done"
                  :aria-label="'核对第 ' + (index + 1) + ' 项补正'"
                  :disabled="busy || row.hidden || !row.fieldId || (wrongSheet && row.fieldId.startsWith('form_t6_'))"
                  @change="toggleConfirmed(row)">
                {{ row.done ? '已核对' : row.task.confirmed || row.changed ? '待复核' : '待核对' }}
              </label>
            </div>
            <p>退回原文 · {{ row.task.quote }}</p>
            <p v-if="row.hidden">当前选项下此栏不适用，请核对前置选项或调整位置。</p>
            <p>{{ row.advice }}</p>
            <p v-if="plan.round && !row.hidden" class="recheck" role="status">
              自动复查 · {{ correctionReview(reviewResult, row.fieldId, reviewSlot) }}
            </p>
            <button v-if="references[index]" type="button" class="text-action"
              @click="emit('read', references[index]!, row.fieldId)">填写参考 · {{ references[index]?.title }}</button>
            <button type="button" class="text-action" @click="locating = locating === index ? undefined : index">
              {{ locating === index ? '收起定位' : row.fieldId ? '调整位置' : '指定补正位置' }}
            </button>
            <select v-if="locating === index" :value="row.task.fieldId" :disabled="busy"
              :aria-label="'指定第' + (index + 1) + '项补正位置'" @change="relocateTask(row, $event)">
              <option value="" disabled>请选择位置</option>
              <option value="external">线下或其他材料</option>
              <option v-for="field in fieldOptions" :key="field.fieldId" :value="field.fieldId">
                {{ field.section }}
              </option>
            </select>
            <details v-if="row.fieldId && row.fieldId !== 'external'">
              <summary>{{ row.changed ? '已修改' : '未改动' }} · 查看补正对照</summary>
              <div class="compare">
                <p>建单时<br>{{ row.before || '未填写' }}</p>
                <p>当前<br>{{ row.after || '未填写' }}</p>
              </div>
            </details>
            <p v-if="row.reply" class="draft"><strong>答复草稿</strong> · {{ row.reply }}</p>
            <p v-else-if="plan.round && row.done">未检测到可说明的新增或修改，请在原办件手填答复。</p>
          </article>
          <div v-if="proposals.length" class="draft">
            <strong>已生成 {{ proposals.length }} 项答复草稿</strong>
            <p>只带入已核对的修改位置和类型。返回原办件后逐项确认、核实换件，再自行提交。</p>
            <p v-if="pendingSave" role="status">请等待平台保存成功后再返回原办件。</p>
            <button class="button primary small" type="button" :disabled="busy || wrongSheet || pendingSave"
              @click="returnToFiling">携带答复草稿返回原办件</button>
          </div>
          <details>
            <summary>查看并复制本次修改说明</summary>
            <textarea readonly aria-label="本次修改说明" :value="correctionSummary(rows)" rows="5"
              @focus="($event.target as HTMLTextAreaElement).select()" />
          </details>
        </template>
        <p v-if="state.applied.length" class="applied" role="status">已由本补正草稿带入 {{ state.applied.length }} 项历史摘要差异，其中 {{ appliedConsistent }} 项仍与当前草稿一致；仅改工作草稿，未修改正式案件。</p>
        </template>
      </section>
      <section>
        <h3>重新提交前复核</h3>
        <p>逐项核对后运行预检并导出。请到办理页核实系统名称、等级、签章及最新附件，替换材料后再提交。</p>
        <div class="bar">
          <button class="button primary" type="button" :disabled="busy" @click="emit('review')">
            复核当前对象并导出
          </button>
          <RouterLink class="button neutral" :to="link" target="_blank" rel="noopener">打开备案办理页</RouterLink>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.portal { display: grid; font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
section { padding: 12px 0; min-width: 0; }
section + section, article { border-top: 1px solid var(--line); }
article { padding: 12px 0; }
article[aria-current="true"] { border-inline-start: 3px solid var(--primary); padding-inline-start: 12px; }
.draft { margin: 8px 0; padding: 10px 12px; background: var(--c-primary-50); color: var(--text); }
.draft p { margin-block: 5px; }
h3, p { margin: 0; }
p { color: var(--muted); white-space: pre-wrap; }
.bar, .check { display: flex; align-items: center; flex-wrap: wrap; gap: 9px; }
.bar { margin: 6px 0; }
.check { margin-left: auto; }
input[type="checkbox"] { min-height: 0; width: 16px; height: 16px; accent-color: var(--primary); }
progress { accent-color: var(--primary); }
textarea, select { width: 100%; margin-top: 6px; }
.history { max-height: 220px; overflow: auto; }
.entry { display: flex; flex-wrap: wrap; text-align: left; justify-content: space-between; width: 100%;
  background: var(--paper); padding: 9px; border: 0; border-bottom: 1px solid var(--line); }
.entry:hover, .difference:hover, .compare p { background: var(--c-primary-50); }
summary { color: var(--primary); cursor: pointer; padding: 4px 0; }
.difference, .compare { display: grid; gap: 6px; align-items: start; padding: 6px; }
.difference { grid-template-columns: auto 1fr 1fr; }
.compare { grid-template-columns: 1fr 1fr; }
.compare p { padding: 8px; max-height: 14em; overflow: auto; color: var(--text); }
.verification { margin-top: 9px; padding: 10px 12px; border: 1px solid #d7a24c; border-radius: 8px; background: #fff7e8; color: #6d3e05; }
.verification p + p { margin-top: 5px; }
.verification .bar { margin-bottom: 0; }
.applied { margin-top: 8px; color: #155736; font-size: 13px; }
@media (max-width: 580px) {
  .difference { grid-template-columns: auto 1fr; }
  .difference span:last-child { grid-column: 2; }
  .compare { grid-template-columns: 1fr; }
}
</style>
