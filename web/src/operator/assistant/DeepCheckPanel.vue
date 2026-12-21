<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import type { Guide } from './fields'
import type { PlatformCheckTarget } from './platformChecks'
import {
  PlatformDeepCheckController, DeepCheckCompareController, deepCheckEvidenceLocation, deepCheckGapLocation, deepCheckIssueField,
  type PlatformDeepCheckState, type DeepCheckCompareState, type TaskDeepCheckRecord, type TaskDeepCheckSummary,
} from './platformDeepChecks'
import DeepCheckCompareResult from './DeepCheckCompareResult.vue'
import { PlatformDeepCheckJobsController, initialDeepCheckJobState, isDeepCheckJobUUID, type PlatformDeepCheckJobState } from './platformDeepCheckJobs'

const props = defineProps<{
  guides: Guide[]; owner: string; taskId: string; currentRevision: number; selectedObjectIndex: number;
  draftFingerprint: string; prepare: () => Promise<PlatformCheckTarget>; compareBlocked?: boolean;
}>()
const emit = defineEmits<{ busy: [busy: boolean]; locate: [fieldId: string]; refreshResource: [] }>()
const state = ref<PlatformDeepCheckState>({ phase: 'idle', busy: false, error: '',
  history: { items: [], loading: false, loadingMore: false, loaded: false, error: '' } })
const controller = new PlatformDeepCheckController({
  taskId: () => props.taskId || null,
  prepare: () => props.prepare(),
  onState: next => { state.value = next },
})
const jobState = ref<PlatformDeepCheckJobState>(initialDeepCheckJobState())
const lastCheckId = ref('')
const compareState = ref<DeepCheckCompareState>({ phase: 'idle', busy: false, error: '' })
const compareSelection = ref<string[]>([])
const compareNotice = ref('')
const compareController = new DeepCheckCompareController({ taskId: () => props.taskId || null, onState: next => { compareState.value = next } })
/** 异步作业独立于归档详情/历史/对比状态：轮询只更新 jobState，不清历史项、对比选择/结果或当前候选。 */
const jobController = new PlatformDeepCheckJobsController({
  taskId: () => props.taskId || null, prepare: () => props.prepare(),
  loadResult: (taskId, checkId, draftFingerprint) => controller.loadCompletedJob(taskId, checkId, draftFingerprint),
  refreshHistory: () => controller.refreshHistoryAfterJob(),
  getRecentJobId: () => readRecentJobId(), rememberJobId: id => rememberJobId(id), forgetRecentJobId: () => forgetRecentJobId(),
  onState: next => { jobState.value = next },
})
const guideIndex = computed(() => new Map(props.guides.map(guide => [guide.fieldId, guide])))
const mainBusy = computed(() => state.value.busy)
const jobBusy = computed(() => jobState.value.busy)
const busy = computed(() => mainBusy.value || jobBusy.value)
/** 只读历史/对比/定位只在归档详情读写阶段阻塞；后台作业排队/轮询不误清也不无故禁用这些已有只读能力。 */
const readOnlyBusy = computed(() => mainBusy.value || jobState.value.phase === 'fetching_result')
const result = computed(() => state.value.result)
const historyState = computed(() => state.value.history)
const compareDisabled = computed(() => !!props.compareBlocked || !props.taskId || readOnlyBusy.value || historyState.value.loading || historyState.value.loadingMore || compareState.value.busy)
const failure = computed(() => state.value.phase === 'error' || state.value.phase === 'blocked')
const phaseLabel = computed(() => {
  if (state.value.phase === 'preparing') return '进行中 · 正在通过保存闸门确认平台修订'
  if (state.value.phase === 'running') return '进行中 · 正在执行只读深度自查'
  if (state.value.phase === 'canceled') return '已取消等待'
  if (state.value.phase === 'blocked') return '未启动 · 保存或冲突前置未满足'
  if (state.value.phase === 'error') {
    if (state.value.failureKind === 'timeout') return '技术失败 · 超时'
    if (state.value.failureKind === 'unavailable') return '不可用 · 未取得结果'
    if (state.value.failureKind === 'quota') return '失败 · 达到深度自查记录上限'
    if (state.value.failureKind === 'conflict') return '失败 · 任务版本冲突'
    if (state.value.failureKind === 'resource_version') return '失败 · 资源版本需刷新'
    if (state.value.failureKind === 'archived') return '未执行 · 任务已归档只读'
    return '失败 · 未取得可信结果'
  }
  if (result.value?.status === 'complete') return '执行完成 · 覆盖完整'
  if (result.value?.status === 'partial') return '部分完成 · 覆盖不完整'
  return '尚未开始'
})
const oldRevision = computed(() => !!result.value && result.value.revision !== props.currentRevision)
const oldDraft = computed(() => !!result.value && (state.value.origin === 'live' || state.value.origin === 'job') && !!state.value.checkedDraftFingerprint &&
  state.value.checkedDraftFingerprint !== props.draftFingerprint)
const objectMismatch = computed(() => !!result.value && result.value.objectIndex !== props.selectedObjectIndex)

/** 仅记住当前 owner/task 的最近归档编号，便于打开面板 GET 重读；不复制结果、原文或证据。 */
function archiveKey() { return props.owner && props.taskId ? props.owner + '.deep-check-last.' + props.taskId : '' }
function readLastId() {
  try { return archiveKey() ? localStorage.getItem(archiveKey()) || '' : '' } catch { return '' }
}
function rememberId(checkId: string) {
  lastCheckId.value = checkId
  try { if (archiveKey()) localStorage.setItem(archiveKey(), checkId) } catch { /* 编号仅便于重读，平台归档仍是权威。 */ }
}
function jobKey() { return props.owner && props.taskId ? props.owner + '.deep-check-job-last.' + props.taskId : '' }
function readRecentJobId() { try { return jobKey() ? localStorage.getItem(jobKey()) || '' : '' } catch { return '' } }
function rememberJobId(jobId: string) { try { if (jobKey()) localStorage.setItem(jobKey(), jobId) } catch { /* 仅作列表失败时的兜底查询，不作为唯一发现。 */ } }
function forgetRecentJobId() { try { if (jobKey()) localStorage.removeItem(jobKey()) } catch { /* 平台列表仍为权威。 */ } }
function startCheck() {
  if (!props.taskId || busy.value) return
  // 提交新作业不触碰历史对比选择/结果或已加载历史；轮询只更新本作业区域。
  void jobController.submitJob(props.draftFingerprint)
}
function cancelCheck() { if (canCancelJob.value) void jobController.cancel() }
function retryJobPoll() { if (!busy.value) void jobController.retryPoll() }
function retryJobResult() { if (!busy.value) void jobController.retryResultLoad() }
function recoverRecentJob() { if (!busy.value) void jobController.restore() }
const canCancelJob = computed(() => { const job = jobState.value.job; return !!job && (job.status === 'queued' || job.status === 'running') && !job.cancelRequested && !jobState.value.cancelling })
const jobPhaseLabel = computed(() => {
  if (jobState.value.phase === 'preparing') return '正在准备异步深度自查 · 等待保存闸门'
  if (jobState.value.phase === 'creating') return '正在创建/复用异步作业 · 尚未取得检查结果'
  if (jobState.value.phase === 'recovering') return '正在恢复 · 从平台发现本任务最近作业'
  if (jobState.value.phase === 'queued') return '异步作业排队中 · 尚未取得结果'
  if (jobState.value.phase === 'running') return '异步作业后台执行中 · 尚未取得结果'
  if (jobState.value.phase === 'cancel_requested') return '取消请求已登记 · 等待平台最终状态'
  if (jobState.value.phase === 'fetching_result') return '异步作业已成功 · 正在读取归档详情'
  if (jobState.value.phase === 'succeeded') return '异步作业已完成 · 已读取归档结果（非自动通过）'
  if (jobState.value.phase === 'failed') return '异步作业失败 · 未归档检查结果'
  if (jobState.value.phase === 'cancelled') return '异步作业已取消 · 未归档检查结果'
  if (jobState.value.phase === 'error') return '异步作业状态待处理 · 未确认为成功'
  if (jobState.value.phase === 'blocked') return '异步作业未创建 · 保存或冲突前置未满足'
  return ''
})
function jobStatusLabel(status: string) { return status === 'queued' ? '排队中 queued' : status === 'running' ? '执行中 running' : status === 'succeeded' ? '成功 succeeded' : status === 'failed' ? '失败 failed' : status === 'cancelled' ? '已取消 cancelled' : status }
function refreshHistory() { if (readOnlyBusy.value || compareState.value.busy) return; resetCompareState(); void controller.refreshHistory() }
/** 任务/刷新历史/开始新自查时清空对比选择与服务端旧结果；绝不改变历史归档。 */
function resetCompareState() { compareController.attachTask(); compareSelection.value = []; compareNotice.value = '' }
function selectedRole(id: string) { const index = compareSelection.value.indexOf(id); return index === 0 ? '第1条 · 基准 base' : index === 1 ? '第2条 · 当前 current' : '' }
function toggleCompare(item: TaskDeepCheckSummary) {
  if (compareDisabled.value || !item.checkId) return
  compareNotice.value = ''
  const index = compareSelection.value.indexOf(item.checkId)
  if (index >= 0) compareSelection.value = compareSelection.value.filter(id => id !== item.checkId)
  else if (compareSelection.value.length >= 2) { compareNotice.value = '最多选择两条历史归档；请先取消一条已选记录，再选择另一条。同一条不能选为基准和当前两次。'; return }
  else compareSelection.value = [...compareSelection.value, item.checkId]
  // 选择变化后旧结果不再对应当前选择：立即清空旧对比，仅保留新的选择。
  compareController.attachTask()
}
function clearCompareSelection() { if (!compareState.value.busy) resetCompareState() }
async function compareSelected() {
  if (compareDisabled.value || compareSelection.value.length !== 2) return
  compareNotice.value = ''
  await compareController.compare(compareSelection.value[0]!, compareSelection.value[1]!)
}
function compareCheckedAt(id: string) { return historyState.value.items.find(item => item.checkId === id)?.createdAt }
async function openHistory(item: TaskDeepCheckSummary) {
  if (!props.taskId || readOnlyBusy.value || compareState.value.busy || !item.checkId) return
  await controller.loadArchived(props.taskId, item.checkId)
}
function historyStatusLabel(item: TaskDeepCheckSummary) {
  return item.status === 'complete' ? '执行完成 · 覆盖完整（非通过）' : '部分完成 · 覆盖不完整（非通过）'
}
function historyCountsText(item: TaskDeepCheckSummary) {
  const coverage = item.coverage
  if (coverage.reviewed === undefined && coverage.unresolved === undefined && coverage.gapCount === undefined && coverage.limitationCount === undefined) {
    return '已查/未解决/缺口/限制计数需查看详情（计数不可用，不当作0）'
  }
  const value = (count: number | undefined) => count === undefined ? '需查看详情' : String(count)
  return '已查 ' + value(coverage.reviewed) + ' · 未解决 ' + value(coverage.unresolved) + ' · 缺口 ' + value(coverage.gapCount) + ' · 限制 ' + value(coverage.limitationCount)
}
function historyScopeTags(item: TaskDeepCheckSummary) {
  const tags: string[] = []
  if (item.revision !== props.currentRevision) tags.push('旧版本 · 第 ' + item.revision + ' 版')
  if (item.objectIndex !== props.selectedObjectIndex) tags.push('旧对象 · 序号 ' + item.objectIndex)
  return tags
}
function reloadArchived() {
  if (!props.taskId || !lastCheckId.value || readOnlyBusy.value) return
  void controller.loadArchived(props.taskId, lastCheckId.value)
}
function evidenceLocations(items: { attachmentId?: string; fileName?: string; scopeId?: string; location?: string; quote?: string; kind?: string; highlightSnippet?: string; anchorRole?: string; visualRegionId?: string; wordAnchor?: { paragraph?: number; table?: number; row?: number; column?: number; tableIndex?: number; rawRow?: number; rawCol?: number } }[]) {
  return items.map(item => ({ location: deepCheckEvidenceLocation(item), quote: item.quote || item.highlightSnippet || '', kind: item.kind || item.anchorRole || '' }))
}
function target(issue: TaskDeepCheckRecord['issues'][number]) {
  return result.value ? deepCheckIssueField(issue, guideIndex.value, result.value.objectIndex, props.selectedObjectIndex) : undefined
}
function fallbackLocation(issue: TaskDeepCheckRecord['issues'][number]) {
  const guide = issue.field ? guideIndex.value.get(issue.field) : undefined
  const parts: string[] = []
  if (issue.field) parts.push(guide?.section || '字段 ' + issue.field)
  if (issue.subject) parts.push('对象/主题：' + issue.subject)
  if (issue.place) parts.push('位置：' + issue.place)
  const evidence = evidenceLocations(issue.evidence).map(item => item.location).filter(Boolean)
  if (evidence.length) parts.push('材料/证据：' + Array.from(new Set(evidence)).join('；'))
  if (parts.length) return parts.join(' · ')
  if (issue.ruleId || issue.code) return '规则 ' + [issue.ruleId, issue.code].filter(Boolean).join(' / ') + '（平台未提供可定位字段或材料位置）'
  return '平台未提供可定位字段或材料位置，请按问题说明人工核对。'
}
function go(issue: TaskDeepCheckRecord['issues'][number]) { const field = target(issue); if (field) emit('locate', field.fieldId) }

watch(() => props.taskId, () => {
  controller.attachTask(); jobController.attachTask(); resetCompareState()
  const id = readLastId()
  lastCheckId.value = id
  if (props.taskId && id) void controller.loadArchived(props.taskId, id)
  void controller.loadHistory()
  // 平台作业列表是权威发现入口；仅真实 UUID 任务查询，本机最近 jobId 只作列表无果/失败时兜底。
  if (props.taskId && isDeepCheckJobUUID(props.taskId)) void jobController.restore()
}, { immediate: true })
watch(() => state.value.result?.checkId, id => { if (id) rememberId(id) })
watch(() => historyState.value.items.map(item => item.checkId).join('|'), () => {
  const ids = new Set(historyState.value.items.map(item => item.checkId))
  if (compareSelection.value.some(id => !ids.has(id))) resetCompareState()
})
watch(busy, value => emit('busy', value), { immediate: true, flush: 'sync' })
onScopeDispose(() => { jobController.dispose(); controller.dispose(); compareController.dispose(); emit('busy', false) })
</script>

<template>
  <section class="deep-check" :aria-busy="busy">
    <header class="deep-head">
      <div>
        <h3>草稿深度自查（平台只读）</h3>
        <p>仅对<strong>平台已保存任务</strong>当前对象生成的双件草稿提交<strong>平台持久异步作业</strong>（保存闸门 → 创建/复用作业 → 定时只读查询 → 成功后读取归档结果），结果仍为不可变只读记录。202 与 queued/running 都不是检查结果；不自动改用同步检查，不写回草稿、不清除风险或核对标记、不创建正式案件或预审记录、不自动提交。</p>
        <p class="legacy-note">本工具与「导出前规则预检」及「跨材料 AI 自查」分开：规则预检只运行正式规则；跨材料 AI 自查需要在原工具中另行同意发送；这里的草稿深度自查默认不启用文字质量或图像模型授权，可能因此存在覆盖限制。</p>
      </div>
    </header>
    <p v-if="!taskId" class="error-message" role="alert">当前没有已保存的平台任务，不能启动平台深度自查。本机草稿请先继续人工核对或使用规则预检；不会回退成模型自查。</p>
    <section class="deep-controls" aria-label="启动平台深度自查">
      <button type="button" class="button primary" :disabled="busy || !taskId || compareState.busy" @click="startCheck">
        {{ busy ? '正在深度自查，请稍候…' : '开始草稿深度自查' }}
      </button>
      <button v-if="taskId && lastCheckId && !busy && result?.checkId !== lastCheckId" type="button" class="button neutral" @click="reloadArchived">重新读取最近存档</button>
      <p>启动前会经现有保存闸门确认当前修改已保存到平台、无冲突且任务资源版本一致；有冲突、保存失败或版本变化时不会发出作业请求，也不会修改当前页面或草稿。作业绑定提交时的固定修订/对象，排队或执行期间的任务后续修改不会改变该作业目标；已归档任务只读保留历史作业查询，但新作业会被平台拒绝。</p>
      <p v-if="lastCheckId" class="digest-line">本机只记最近归档编号 <code>{{ lastCheckId }}</code>，打开时仅通过平台 GET 重读；结果本身不存入 localStorage。</p>
    </section>

    <section v-if="jobState.phase !== 'idle'" class="deep-job" :class="jobState.phase" aria-label="异步深度自查作业" aria-live="polite">
      <strong>{{ jobPhaseLabel }}</strong>
      <p v-if="jobState.message" role="status">{{ jobState.message }}</p>
      <p v-if="jobState.error" class="job-error" role="alert">{{ jobState.error }}</p>
      <p v-if="jobState.cancelError" class="job-error" role="alert">{{ jobState.cancelError }}</p>
      <dl v-if="jobState.job" class="job-meta">
        <dt>作业编号（唯一身份）</dt><dd><code>{{ jobState.job.jobId }}</code></dd>
        <dt>作业状态</dt><dd>{{ jobStatusLabel(jobState.job.status) }} · {{ jobState.created === true ? '本次新建' : jobState.created === false ? '复用已有活跃作业' : '从平台恢复' }} · 尝试 {{ jobState.job.attempts }} 次</dd>
        <dt>固定目标</dt><dd>平台第 {{ jobState.job.revision }} 版 · 对象序号 {{ jobState.job.objectIndex }} · 资源版本 {{ jobState.job.resourceVersion }}</dd>
        <dt>取消标记</dt><dd>{{ jobState.job.cancelRequested ? '已登记取消请求，等待最终状态' : '未请求取消' }}</dd>
        <template v-if="jobState.job.checkId"><dt>成功归档检查编号</dt><dd><code>{{ jobState.job.checkId }}</code>（仅 succeeded 才读取详情）</dd></template>
        <template v-if="jobState.job.errorCode"><dt>安全错误码</dt><dd><code>{{ jobState.job.errorCode }}</code></dd></template>
        <template v-if="jobState.job.startedAt"><dt>开始时间</dt><dd>{{ jobState.job.startedAt }}</dd></template>
        <template v-if="jobState.job.finishedAt"><dt>结束时间</dt><dd>{{ jobState.job.finishedAt }}</dd></template>
        <dt>创建 / 最近更新</dt><dd>{{ jobState.job.createdAt }} / {{ jobState.job.updatedAt }}</dd>
      </dl>
      <p v-if="jobState.transientFailures > 0 && jobState.busy" class="job-retry-note" role="status">临时查询失败累计 {{ jobState.transientFailures }} 次<template v-if="jobState.nextRetryMs">，下次退避等待 {{ jobState.nextRetryMs }}ms</template>；有界重试，耗尽后停止自动轮询并可手动重新查询，绝不把排队/执行中当成功。</p>
      <div v-if="canCancelJob || jobState.retryable" class="job-actions">
        <button v-if="canCancelJob" type="button" class="button neutral" :disabled="jobState.cancelling" @click="cancelCheck">{{ jobState.cancelling ? '正在登记取消请求…' : '取消异步作业' }}</button>
        <button v-if="jobState.retryable === 'poll'" type="button" class="button neutral" :disabled="busy" @click="retryJobPoll">重新查询作业状态</button>
        <button v-if="jobState.retryable === 'result'" type="button" class="button neutral" :disabled="busy" @click="retryJobResult">重试读取作业结果</button>
        <button v-if="jobState.retryable === 'recovery'" type="button" class="button neutral" :disabled="busy" @click="recoverRecentJob">重新发现最近作业</button>
      </div>
      <p class="job-note">平台异步作业只在明确点击取消且状态为 queued/running 时登记取消；已终态不显示取消按钮、不调用取消。轮询仅更新本作业区域，不调用同步深度自查 POST，不清空历史列表或已有对比结果/候选；成功仅表示平台归档已生成只读检查，后续仍须人工核对，不是监管审核通过或自动提交。</p>
    </section>

    <section v-if="taskId" class="deep-history" aria-labelledby="deep-history-title">
      <div class="history-head">
        <div><h4 id="deep-history-title">历史自查（跨设备）</h4>
          <p>按当前平台任务从服务器发现全部历史的只读深度自查归档，不依赖本机最近编号。列表只是安全摘要，不含结论、问题、证据或缺口原文；点击某项后才 GET 读取对应归档详情。</p></div>
        <button type="button" class="button neutral small" :disabled="readOnlyBusy || historyState.loading || historyState.loadingMore || compareState.busy" @click="refreshHistory">刷新历史自查</button>
      </div>
      <p v-if="historyState.loading" role="status">正在读取当前任务的历史深度自查摘要…已清空旧列表与候选，避免混用。</p>
      <div v-else-if="historyState.error" class="history-error" role="alert">
        <p>{{ historyState.error }}</p>
        <button type="button" class="button neutral small" :disabled="readOnlyBusy" @click="refreshHistory">重试加载历史自查</button>
      </div>
      <template v-else-if="historyState.loaded">
        <p v-if="!historyState.items.length" class="empty">当前任务还没有已归档的历史深度自查。未归档的失败尝试不会出现在这里；没有记录不等于已经通过或完成。</p>
        <template v-else>
          <p class="history-summary">共加载 {{ historyState.items.length }} 条历史归档（含 complete 与 partial）；修订/对象为归档当时快照，不自动等于当前结果或监管通过。</p>
          <div class="compare-tools" aria-label="选择两条历史自查进行只读对比">
            <h5>只读历史对比</h5>
            <p>从下方服务器历史选择<strong>两条不同归档</strong>：第1条为基准 base（上次），第2条为当前 current（本次）。最多选两项、同一条不能重复选择；取消或切换选择会立即清空旧对比结果，需重新点击对比。</p>
            <p class="compare-current" role="status"><template v-if="compareSelection.length"><span v-for="(id, index) in compareSelection" :key="id" class="selected-chip">{{ index === 0 ? '基准 base' : '当前 current' }}：{{ historyState.items.find(item => item.checkId === id)?.revision ?? '?' }} 版 / 对象 {{ historyState.items.find(item => item.checkId === id)?.objectIndex ?? '?' }} / {{ id }}</span></template><template v-else>当前尚未选择对比归档（需恰好2条）。</template></p>
            <div class="row compare-actions">
              <button type="button" class="button primary small" :disabled="compareDisabled || compareSelection.length !== 2" @click="compareSelected">{{ compareState.busy ? '正在只读对比两份归档…' : '对比所选两条历史自查' }}</button>
              <button type="button" class="button neutral small" :disabled="!compareSelection.length || compareState.busy" @click="clearCompareSelection">清空对比选择</button>
            </div>
            <p v-if="compareBlocked && !compareState.busy" class="compare-disabled-reason">当前正在保存、切换版本或执行其他受限操作，暂不能选择或发起历史对比；已加载历史列表仍保留。</p>
            <p v-else-if="compareSelection.length === 2 && !compareState.busy" class="compare-disabled-reason">已选满两条，可发起对比；如需更换，请点击某条“取消对比”后重选。当前选择不会修改任何归档或草稿。</p>
            <p v-if="compareNotice" class="warning" role="status">{{ compareNotice }}</p>
          </div>
          <ol class="deep-history-list">
            <li v-for="item in historyState.items" :key="item.checkId" :class="['history-item', 'status-' + item.status, { current: result?.checkId === item.checkId }]">
              <div class="history-item-head">
                <span class="tag">{{ historyStatusLabel(item) }}</span>
                <span v-for="tag in historyScopeTags(item)" :key="tag" class="tag old-tag">{{ tag }}</span>
                <span v-if="!historyScopeTags(item).length" class="tag current-tag">快照对应当前修订与对象（非通过）</span>
              </div>
              <p><strong>平台第 {{ item.revision }} 版 · 对象序号 {{ item.objectIndex }} · 资源版本 {{ item.resourceVersion }}</strong></p>
              <p>{{ historyCountsText(item) }}</p>
              <p class="digest-line">检查编号 <code>{{ item.checkId }}</code> · 类型 {{ item.kind }} · 归档时间 {{ item.createdAt }}</p>
              <div class="history-item-actions">
                <button type="button" class="button neutral small" :disabled="readOnlyBusy || historyState.loadingMore || compareState.busy" :aria-label="'查看历史深度自查 ' + item.checkId + ' 详情'" @click="openHistory(item)">{{ result?.checkId === item.checkId ? '重新读取该历史详情' : '查看历史详情' }}</button>
                <button type="button" class="button neutral small compare-pick" :class="{ picked: selectedRole(item.checkId) }" :aria-pressed="selectedRole(item.checkId) !== ''" :disabled="compareDisabled || (selectedRole(item.checkId) === '' && compareSelection.length >= 2)" :aria-label="'选择对比历史 ' + item.checkId" @click="toggleCompare(item)">{{ selectedRole(item.checkId) ? selectedRole(item.checkId) + ' · 取消对比' : compareSelection.length >= 2 ? '对比已满两项' : '选择用于对比' }}</button>
              </div>
            </li>
          </ol>
          <button v-if="historyState.nextCursor" type="button" class="button neutral small load-more" :disabled="historyState.loadingMore || readOnlyBusy || compareState.busy" @click="controller.loadMoreHistory()">{{ historyState.loadingMore ? '正在加载更多历史自查…' : '加载更多历史自查' }}</button>
        </template>
      </template>
    </section>
    <section v-if="compareState.busy" class="compare-status" role="status" aria-live="polite">
      <strong>正在只读对比所选两份历史自查归档…</strong>
      <p>已清除旧对比结果；平台只读取两份已归档记录并按稳定 issueId 精确分组，不重新执行实时检查、不调用模型、不写草稿/风险/审核或正式案件，也不会改变当前查看的历史详情候选。</p>
    </section>
    <section v-else-if="compareState.error" class="history-error compare-error" role="alert" aria-labelledby="compare-error-title">
      <div><strong id="compare-error-title">历史自查对比未完成</strong><p>{{ compareState.error }}</p><p>原历史列表仍保留；未采用部分或旧对比结果，未改写任何归档、草稿、风险或当前候选。可检查权限/登录后手动重试，或重新选择两条归档。</p></div>
      <button v-if="compareSelection.length === 2" type="button" class="button neutral small" :disabled="compareDisabled" @click="compareSelected">重试只读对比</button>
    </section>
    <DeepCheckCompareResult v-else-if="compareState.phase === 'ready' && compareState.result" :result="compareState.result" :guides="guides"
      :base-checked-at="compareCheckedAt(compareState.result.baseCheckId)" :current-checked-at="compareCheckedAt(compareState.result.currentCheckId)" />
    <section v-if="jobState.phase === 'idle' || (state.phase !== 'idle' && jobState.phase !== 'fetching_result')" class="deep-status" :class="{ failure, canceled: state.phase === 'canceled', running: mainBusy }" role="status" aria-live="polite">
      <strong>{{ phaseLabel }}</strong>
      <p v-if="state.phase === 'idle'">尚未执行本次深度自查。零问题或未执行都不代表通过、审批通过、风险已清除或问题已修正。</p>
      <p v-else-if="state.phase === 'preparing' && mainBusy">正在保存当前修改并核对平台任务修订、对象与资源版本，尚未取得自查结果。</p>
      <p v-else-if="state.phase === 'running'">平台正在执行只读深度自查并等待归档。期间可以在本页继续核对，但不会把旧结果显示为本次结果。</p>
      <p v-else-if="failure" role="alert">{{ state.error }} 本次不展示旧检查冒充新结果，也不显示为通过、已修正或风险已清除。</p>
      <button v-if="failure && state.failureKind === 'resource_version' && !mainBusy" type="button" class="button neutral small" @click="emit('refreshResource')">刷新任务资源版本</button>
      <p v-else-if="state.phase === 'canceled'">{{ state.error }}</p>
    </section>

    <template v-if="result && state.phase === 'ready'">
      <section v-if="result.status === 'partial'" class="deep-alert partial" role="alert">
        <strong>部分完成 · 覆盖不完整，不能显示为通过</strong>
        <p>本次执行覆盖为 partial。即使问题列表为空，也只能说明本次未发布问题；存在未查范围、未解决事项或质量限制时，不得据此认定草稿已通过、已修正或风险已清除。</p>
      </section>
      <section v-else class="deep-alert complete" role="status">
        <strong>执行完成 · 覆盖完整</strong>
        <p>complete 仅表示本次已执行范围的覆盖状态，不是监管审核通过、批准、已修正或风险已清除。{{ result.issues.length ? '请逐项核对下列问题，它们不会自动改值。' : '本次未发布问题也不等于通过；仍须人工核实事实、附件、签章与实质内容。' }}</p>
      </section>

      <section v-if="oldRevision || oldDraft || state.origin === 'archive' || state.origin === 'job' || objectMismatch" class="deep-old" role="status">
        <template v-if="oldRevision"><p><strong>旧版本结果：</strong>仅适用于平台第 {{ result.revision }} 版；当前已保存为第 {{ currentRevision }} 版。不能当作当前版本的结果，请重新自查。</p></template>
        <template v-if="oldDraft"><p><strong>旧稿结果：</strong>检查后当前草稿已有编辑，本结果仅适用于检查时的草稿；不代表修改后的内容，旧问题与负面结论仍保留供核对。</p></template>
        <template v-else-if="state.origin === 'archive'"><p><strong>已存档结果：</strong>这是通过平台 GET 重读的不可变历史结果，仅适用于平台第 {{ result.revision }} 版当时的草稿，不代表当前草稿或当前修订。</p></template>
        <template v-else-if="state.origin === 'job'"><p><strong>异步作业归档结果：</strong>这是某次作业成功后按 checkId 重新 GET 读取的不可变只读检查（可能是此前作业的结果，不代表上方当前作业已完成或失败时产生了新结果），仅针对该检查归档时固定的平台第 {{ result.revision }} 版与对象 {{ result.objectIndex }}；不代表当前草稿、当前修订或审核通过。</p></template>
        <template v-if="objectMismatch"><p><strong>对象不同：</strong>本结果仅针对对象序号 {{ result.objectIndex }}，当前工作台正在编辑对象序号 {{ selectedObjectIndex }}。只读保留展示，不把对象 {{ result.objectIndex }} 的问题定位到当前对象。</p></template>
      </section>

      <section class="deep-meta" aria-label="深度自查归档信息">
        <h4>归档绑定信息</h4>
        <p>检查编号 <code>{{ result.checkId }}</code> · 平台第 {{ result.revision }} 版 · 对象序号 {{ result.objectIndex }} · 创建时间 {{ result.createdAt }}</p>
        <p>资源版本 {{ result.resourceVersion }} · 执行状态 {{ result.status }} · 覆盖状态 {{ result.coverage.status }} · kind {{ result.kind }}</p>
        <p class="digest-line">输入摘要 <code :title="result.inputDigest">{{ result.inputDigest }}</code> · 结果摘要 <code :title="result.resultDigest">{{ result.resultDigest }}</code></p>
      </section>

      <section class="deep-coverage" aria-labelledby="deep-coverage-title">
        <h4 id="deep-coverage-title">核验覆盖范围（不是通过率）</h4>
        <div class="coverage-grid">
          <article><h5>已查范围</h5><p>已执行综合核验明细 <strong>{{ result.coverage.reviewed }}</strong> 项，其中尚未解决 <strong>{{ result.coverage.unresolved }}</strong> 项。</p>
            <p v-if="result.coverage.unresolved > 0" class="warning">仍有未解决事项；未解决不等于已修正，也不得据此宣告通过。</p>
            <p v-else>已查数量仅描述执行范围，不等于质量已获批准或全部通过。</p></article>
          <article><h5>未查／覆盖缺口 · {{ result.coverage.gaps.length }} 项</h5>
            <p v-if="!result.coverage.gaps.length">平台未列出覆盖缺口。仍需结合质量限制及执行状态判断，不能只看问题数。</p>
            <ul v-else><li v-for="(item, index) in result.coverage.gaps" :key="index"><strong>{{ item.kind || '未分类缺口' }}</strong>：{{ item.reason || '平台未说明原因' }}
              <small v-if="deepCheckGapLocation(item)"> · {{ deepCheckGapLocation(item) }}</small></li></ul></article>
          <article><h5>质量限制 · {{ result.coverage.limitations.length }} 项</h5>
            <p v-if="!result.coverage.limitations.length">平台未列出额外质量限制。</p>
            <ul v-else><li v-for="(item, index) in result.coverage.limitations" :key="index">{{ item }}</li></ul></article>
        </div>
        <p v-if="result.coverage.materialNotice" class="material-notice">材料提示：{{ result.coverage.materialNotice }}</p>
      </section>

      <section class="deep-conclusions" aria-labelledby="deep-conclusions-title">
        <h4 id="deep-conclusions-title">最终公开结论 · {{ result.conclusions.length }} 项</h4>
        <p v-if="!result.conclusions.length">本次归档没有发布综合结论。没有结论或零问题均不等于通过。</p>
        <article v-for="item in result.conclusions" :key="item.id">
          <header><strong>{{ item.title }}</strong><span v-if="item.domainLabel || item.domain" class="tag">{{ item.domainLabel || item.domain }}</span></header>
          <p class="conclusion-text">{{ item.conclusion }}</p>
          <p v-if="item.reason">原因／依据：{{ item.reason }}</p>
          <p v-if="item.change">建议改动：{{ item.change }}</p>
          <p v-if="item.ruleIds?.length || item.sources?.length" class="small">规则：{{ item.ruleIds?.join('、') || '未标注' }} · 来源：{{ item.sources?.join('、') || '未标注' }}</p>
          <div v-if="item.evidence.length" class="evidence"><strong>相关材料与证据</strong><ul><li v-for="(ev, index) in evidenceLocations(item.evidence)" :key="index"><span>{{ ev.location || '平台未提供材料位置' }}</span><q v-if="ev.quote">{{ ev.quote }}</q></li></ul></div>
        </article>
      </section>

      <section class="deep-issues" aria-labelledby="deep-issues-title">
        <h4 id="deep-issues-title">已发布问题 · {{ result.issues.length }} 项 <small>（只读，不会自动修改草稿或清除风险）</small></h4>
        <p v-if="!result.issues.length" class="zero-note">本次归档未发布问题。此结果不等于通过、已修正或风险已清除{{ result.status === 'partial' ? '，且本次覆盖不完整。' : '，仍须人工核对实质内容。' }}</p>
        <article v-for="(issue, index) in result.issues" :key="issue.issueId || index" class="deep-issue" :class="'kind-' + (issue.kind || 'unspecified')">
          <header class="issue-head">
            <strong>{{ index + 1 }}. {{ issue.message }}</strong>
            <span class="tag">类型 {{ issue.kind || '未标注' }}</span><span class="tag">状态 {{ issue.status || '未标注' }}</span>
          </header>
          <p class="small">规则 {{ issue.ruleId || '未提供' }} · 代码 {{ issue.code || '未提供' }} · 来源 {{ issue.source || '未提供' }} · 问题编号 {{ issue.issueId }}</p>
          <p v-if="issue.subject || issue.place">关联对象／位置：{{ issue.subject || '未标注' }}{{ issue.place ? ' · ' + issue.place : '' }}</p>
          <div v-if="issue.field || issue.subject || issue.place || issue.evidence.length" class="issue-target">
            <button v-if="target(issue)" type="button" class="button neutral small" :disabled="readOnlyBusy" @click="go(issue)">定位任务字段：{{ target(issue)?.section }} →</button>
            <span v-else class="chapter-locate">章节／材料定位：{{ fallbackLocation(issue) }}</span>
          </div>
          <dl v-if="issue.expected || issue.actual || issue.wrong || issue.correct" class="issue-details">
            <template v-if="issue.expected"><dt>期望／依据</dt><dd>{{ issue.expected }}</dd></template>
            <template v-if="issue.actual"><dt>实际内容</dt><dd>{{ issue.actual }}</dd></template>
            <template v-if="issue.wrong"><dt>问题所在</dt><dd>{{ issue.wrong }}</dd></template>
            <template v-if="issue.correct"><dt>建议／纠正提示</dt><dd>{{ issue.correct }}</dd></template>
          </dl>
          <div v-if="issue.evidence.length" class="evidence"><strong>原件原句／所需材料与证据位置</strong>
            <ul><li v-for="(ev, evidenceIndex) in evidenceLocations(issue.evidence)" :key="evidenceIndex"><span>{{ ev.location || '平台未提供材料位置' }}</span><q v-if="ev.quote">{{ ev.quote }}</q></li></ul></div>
        </article>
      </section>
      <footer class="deep-footer">
        <p>以上为平台归档的只读结果。请按问题原文和材料人工核对；需要修改时由你在工作台决定并保存草稿。结果不会自动采纳建议、清除既有负面结论、自动清除风险、创建正式案件、预审记录或自动提交。</p>
        <button type="button" class="button primary" :disabled="busy || !taskId || compareState.busy" @click="startCheck">基于当前已保存草稿重新自查</button>
      </footer>
    </template>
  </section>
</template>

<style scoped>
.deep-check { display: grid; gap: 14px; font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
.deep-head h3, .deep-check h4, .deep-check h5 { margin: 0; color: var(--text); }
.deep-head h3 { font-size: 19px; }
.deep-head p { margin: 5px 0 0; color: var(--muted); }
.legacy-note { padding: 8px 11px; border-left: 3px solid #d7a24c; background: #fff8ea; color: #6d3e05 !important; border-radius: 4px; }
.deep-controls, .deep-status, .deep-meta, .deep-coverage, .deep-conclusions, .deep-issues, .deep-alert, .deep-old, .deep-footer { display: grid; gap: 8px; padding: 12px 14px; border: 1px solid var(--line); border-radius: 9px; background: var(--paper); min-width: 0; }
.deep-controls .button { justify-self: start; }
.deep-controls p, .deep-status p, .deep-alert p, .deep-old p, .deep-meta p, .deep-coverage p, .deep-conclusions p, .deep-issues p, .deep-footer p { margin: 0; color: var(--muted); }
.deep-status strong { font-size: 16px; color: var(--primary); }
.deep-status.failure { border-color: #dca08f; background: #fff1ed; } .deep-status.failure strong { color: #8d2c17; }
.deep-status.canceled { border-color: #d7a24c; background: #fff7e8; } .deep-status.running { border-color: var(--primary); background: var(--c-primary-50, #eef5ff); }
.deep-alert.partial { border-color: #d7a24c; background: #fff7e8; color: #6d3e05; } .deep-alert.partial p { color: #6d3e05; }
.deep-alert.complete { border-color: #80b899; background: #edf8f1; color: #155736; } .deep-alert.complete p { color: #155736; }
.deep-old { border-color: #d7a24c; background: #fffaf0; color: #5c3506; } .deep-old p { color: #5c3506; }
.coverage-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
.coverage-grid article, .deep-conclusions article, .deep-issue { padding: 10px 12px; border: 1px solid var(--line); border-radius: 8px; background: #fff; min-width: 0; }
.coverage-grid ul, .evidence ul { margin: 5px 0 0; padding-left: 19px; display: grid; gap: 4px; }
.deep-conclusions, .deep-issues { gap: 10px; }
.deep-conclusions article, .deep-issue { display: grid; gap: 6px; }
.deep-conclusions header, .issue-head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 7px; }
.tag { padding: 1px 7px; border-radius: 5px; font-size: 12px; background: #eaf7ef; color: #155736; }
.kind-coverage_gap .tag, .small, small { color: var(--muted); font-size: 12px; }
.conclusion-text, .deep-issue strong { color: var(--text); }
.deep-issue { border-left: 4px solid #d18a2e; }
.issue-target { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.chapter-locate { padding: 5px 8px; border-radius: 6px; background: var(--paper); color: var(--text); font-size: 13px; }
.issue-details { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 4px 10px; margin: 0; padding: 8px; background: var(--paper); border-radius: 6px; }
.issue-details dt { color: var(--muted); font-size: 12px; } .issue-details dd { margin: 0; white-space: pre-wrap; }
.evidence { font-size: 13px; } .evidence q { display: block; margin-top: 2px; padding-left: 7px; border-left: 2px solid var(--line); color: var(--text); white-space: pre-wrap; }
.warning { color: #7a4708 !important; } .material-notice { padding: 8px; background: #fff8ea; border-radius: 6px; color: #6d3e05 !important; }
.error-message { margin: 0; padding: 9px 11px; border-radius: 7px; background: #fff1ed; color: #8d2c17; }
.zero-note { padding: 8px 10px; background: #fff8ea; border-radius: 6px; color: #6d3e05 !important; }
.deep-footer { background: #fbfcfe; } .deep-footer .button { justify-self: start; }
.deep-history { display: grid; gap: 9px; padding: 12px 14px; border: 1px solid var(--line); border-radius: 9px; background: #fbfcfe; min-width: 0; }
.history-head { display: flex; align-items: start; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
.history-head > div { flex: 1 1 420px; min-width: 0; } .history-head .button { flex: none; }
.deep-history p { margin: 0; color: var(--muted); }
.deep-history-list { display: grid; gap: 9px; list-style: none; padding: 0; margin: 0; }
.history-item { display: grid; gap: 5px; padding: 10px 12px; border: 1px solid var(--line); border-radius: 8px; background: #fff; }
.history-item.current { border-color: var(--primary); box-shadow: 0 0 0 1px var(--primary) inset; }
.history-item.status-partial { border-left: 4px solid #d18a2e; } .history-item.status-complete { border-left: 4px solid #2a855d; }
.history-item-head { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.history-item .button, .load-more { justify-self: start; }
.history-item .old-tag { background: #fff1df; color: #7d450a; } .history-item .current-tag { background: var(--paper); color: var(--muted); }
.history-error { display: grid; gap: 7px; padding: 9px 11px; border-radius: 7px; background: #fff1ed; color: #8d2c17; }
.history-error .button { justify-self: start; }
.history-summary { font-size: 12px; }
.compare-tools { display: grid; gap: 8px; padding: 11px 12px; border: 1px solid #8ba9c9; border-radius: 9px; background: #f3f8fe; }
.compare-tools h5 { margin: 0; font-size: 14px; } .compare-tools p { margin: 0; }
.compare-current { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.selected-chip { padding: 3px 7px; border: 1px solid #8ba9c9; border-radius: 999px; background: #fff; color: var(--text); font-size: 12px; overflow-wrap: anywhere; }
.compare-actions { gap: 8px; flex-wrap: wrap; } .compare-disabled-reason { font-size: 12px; }
.history-item-actions { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.compare-pick.picked { background: var(--primary); border-color: var(--primary); color: #fff; }
.compare-status { display: grid; gap: 6px; padding: 12px 14px; border: 1px solid #8ba9c9; border-radius: 9px; background: #f3f8fe; }
.compare-status p { margin: 0; color: var(--muted); }
.compare-error { display: flex; align-items: start; justify-content: space-between; gap: 10px; flex-wrap: wrap; } .compare-error > div { flex: 1 1 360px; min-width: 0; } .compare-error p { margin: 4px 0 0; }
.deep-job { display: grid; gap: 8px; padding: 12px 14px; border: 1px solid #8ba9c9; border-radius: 9px; background: #f3f8fe; min-width: 0; overflow-wrap: anywhere; }
.deep-job strong { font-size: 16px; color: var(--primary); } .deep-job p { margin: 0; color: var(--muted); }
.deep-job.failed, .deep-job.error, .deep-job.blocked { border-color: #dca08f; background: #fff1ed; } .deep-job.failed strong, .deep-job.error strong, .deep-job.blocked strong { color: #8d2c17; }
.deep-job.cancelled, .deep-job.cancel_requested { border-color: #d7a24c; background: #fff7e8; }
.deep-job.succeeded { border-color: #80b899; background: #edf8f1; }
.deep-job .job-error { color: #8d2c17; } .deep-job .job-retry-note { color: #6d3e05; }
.job-meta { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 3px 10px; margin: 0; font-size: 12px; } .job-meta dt { color: var(--muted); } .job-meta dd { margin: 0; min-width: 0; overflow-wrap: anywhere; }
.job-actions { display: flex; flex-wrap: wrap; gap: 7px; } .job-note { font-size: 12px; }
@media (max-width: 760px) { .coverage-grid { grid-template-columns: 1fr; } .job-meta { grid-template-columns: 1fr; } .deep-controls .button, .deep-footer .button { white-space: normal; } }
</style>
