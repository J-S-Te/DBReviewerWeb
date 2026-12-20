<script setup lang="ts">
import { computed, onScopeDispose, reactive, ref, shallowRef, watch } from 'vue'
import { Download } from '@lucide/vue'
import { formatSize, formatTime } from '../../lib/domain'
import type { Session } from '../../lib/session'
import HistoryReuse from './HistoryReuse.vue'
import { portalScope } from './portal'
import type { Batch } from './batch'
import type { Guide } from './fields'
import type { TaskDetail } from './platformTasks'
import type { PlatformCheckTarget } from './platformChecks'
import {
  PlatformImportController, buildAdoptionPreview, downloadTaskImportOriginal, evidenceLocation,
  extractionStatusLabel, importErrorMessage, importHistoryBucket, importHistoryStatusLabel, ImportContractError, normalizeImportHistoryFilters,
  proposalCandidateText, proposalIsWritable, proposalReasonText,
  proposalStatusLabel, validateImportFile, validateImportSelections,
  type AdoptionContext, type AdoptionRow, type AppliedImportBatch, type CandidateStatus, type ExtractionProposal,
  type ImportAdoptionStatus, type ImportExtractionStatus, type ImportHistoryFilters, type ImportMaterialKind, type ImportSelection, type ImportTaskChange, type PlatformImportState,
  type HistorySource, type TaskImportRecord, type TaskImportSummary,
} from './platformImports'
import { PlatformImportJobsController, initialImportJobState, isImportJobUUID, type HistorySelection, type PlatformImportJobState } from './platformImportJobs'

const props = defineProps<{
  actor?: Session | null
  guides: Guide[]; batch: Batch; owner: string; taskId: string; currentRevision: number; selectedObjectIndex: number;
  prepare: () => Promise<PlatformCheckTarget>;
  commitTaskDetail: (detail: TaskDetail, change: ImportTaskChange) => void; taskArchived?: boolean;
}>()
const emit = defineEmits<{ busy: [busy: boolean] }>()
const state = ref<PlatformImportState>({ phase: 'idle', busy: false, error: '', selections: {},
  history: { items: [], loading: false, loadingMore: false, loaded: false, error: '' } })
const controller = new PlatformImportController({
  taskId: () => props.taskId || null,
  prepare: () => props.prepare(),
  guides: () => props.guides,
  sheetCount: objectIndex => props.batch.objects[objectIndex]?.sheets.length ?? 0,
  objectCount: () => props.batch.objects.length,
  currentRevision: () => props.currentRevision,
  objectIndex: () => props.selectedObjectIndex,
  onState: next => { state.value = next },
  onTaskDetail: (detail, change) => props.commitTaskDetail(detail, change),
})
const historyUnit = computed(() => portalScope(props.actor ?? null, props.owner))
const jobState = ref<PlatformImportJobState>(initialImportJobState())
/** 异步导入作业独立于候选/采纳/历史状态：轮询只更新 jobState，成功后才按 importId 重读完整详情并替换候选。 */
const jobController = new PlatformImportJobsController({
  historyScope: () => historyUnit.value && props.owner,
  taskId: () => props.taskId || null, taskArchived: () => props.taskArchived === true, prepare: () => props.prepare(), guides: () => props.guides,
  loadResult: job => controller.loadCompletedImportJob({ taskId: job.taskId, importId: job.importId!, revision: job.revision, objectIndex: job.objectIndex, resourceVersion: job.resourceVersion, materialKind: job.materialKind, historySource: job.historySource }),
  refreshHistory: () => controller.refreshHistoryAfterJob(),
  getRecentJobId: () => readRecentImportJobId(), rememberJobId: id => rememberImportJobId(id), forgetRecentJobId: () => forgetRecentImportJobId(),
  onState: next => { jobState.value = next },
})
const file = shallowRef<File>()
const fileInputKey = ref(0)
const materialKind = ref<ImportMaterialKind>('filing_form')
const localError = ref('')
const downloading = ref(false)
const filter = ref<'all' | CandidateStatus>('all')
const confirmUndo = ref(false)
const history = ref<{ importId: string; fileName: string; createdAt: string }[]>([])
const historyValue = ref('')
/** 四枚服务端 AND 筛选的界面草稿；空字符串表示不发送该参数，绝不把本地分类传给服务端。 */
const historyFilters = reactive<{ materialKind: '' | ImportMaterialKind; extractionStatus: '' | ImportExtractionStatus; adoptionStatus: '' | ImportAdoptionStatus; objectIndex: string }>({
  materialKind: '', extractionStatus: '', adoptionStatus: '', objectIndex: '',
})
const materialFilterOptions = [{ value: '', label: '全部材料类别' }, { value: 'filing_form', label: '备案表' }, { value: 'classification_report', label: '定级报告' }]
const extractionFilterOptions = [{ value: '', label: '全部提取状态' }, { value: 'extracted', label: '已提取' }, { value: 'partial', label: '部分提取' }, { value: 'ambiguous', label: '存在歧义' }, { value: 'unsupported', label: '不支持' }, { value: 'failed', label: '提取失败' }]
const adoptionFilterOptions = [{ value: '', label: '全部采纳状态' }, { value: 'never_applied', label: '未采纳（含过期）' }, { value: 'applied', label: '已采纳' }, { value: 'undone', label: '已撤销' }]

const record = computed(() => state.value.record)
const historyState = computed(() => state.value.history)
const historyFiltersLocked = computed(() => historyState.value.loading || historyState.value.loadingMore || busy.value || !!state.value.pendingKind)
const hasActiveHistoryFilters = computed(() => !!historyFilters.materialKind || !!historyFilters.extractionStatus || !!historyFilters.adoptionStatus || historyFilters.objectIndex.trim() !== '')
/** 从界面草稿构造严格服务端筛选；对象序号仅接受规范十进制0..1000000，非法时不发请求。 */
function buildHistoryFilters(): ImportHistoryFilters {
  const candidate: ImportHistoryFilters = {}
  if (historyFilters.materialKind) candidate.materialKind = historyFilters.materialKind
  if (historyFilters.extractionStatus) candidate.extractionStatus = historyFilters.extractionStatus
  if (historyFilters.adoptionStatus) candidate.adoptionStatus = historyFilters.adoptionStatus
  const raw = historyFilters.objectIndex.trim()
  if (raw !== '') {
    if (!/^(0|[1-9][0-9]*)$/.test(raw)) throw new ImportContractError('历史取件对象序号筛选必须为 0 到 1000000 的规范非负整数（不接受负数、小数、前导零或其他字符），未发送请求。')
    candidate.objectIndex = Number(raw)
  }
  return normalizeImportHistoryFilters(candidate)
}
/** 任意筛选修改即清空旧列表/cursor 并从服务端重取首屏；不改当前候选、勾选或本机最近记录。 */
function applyHistoryFilters() {
  let next: ImportHistoryFilters
  try { next = buildHistoryFilters() } catch (error) { controller.rejectHistoryFilters(error); return }
  void controller.loadHistory(next)
}
function reloadHistoryWithFilters() {
  let next: ImportHistoryFilters
  try { next = buildHistoryFilters() } catch (error) { controller.rejectHistoryFilters(error); return }
  void controller.loadHistory(next)
}
function resetHistoryFilters() {
  historyFilters.materialKind = ''; historyFilters.extractionStatus = ''; historyFilters.adoptionStatus = ''; historyFilters.objectIndex = ''
  void controller.loadHistory({})
}
function materialFiltersLabel() { return materialFilterOptions.find(item => item.value === historyFilters.materialKind)?.label || '' }
function extractionFiltersLabel() { return extractionFilterOptions.find(item => item.value === historyFilters.extractionStatus)?.label || '' }
function adoptionFiltersLabel() { return adoptionFilterOptions.find(item => item.value === historyFilters.adoptionStatus)?.label || '' }
const adoptionStatus = computed(() => {
  const current = record.value
  if (!current) return undefined
  if (state.value.undone?.importId === current.importId) return 'undone' as const
  if (state.value.applied?.importId === current.importId) return 'applied' as const
  return current.adoptionStatus
})
const adoptionLabel = computed(() => {
  const current = record.value
  if (!current) return ''
  if (adoptionStatus.value === 'applied') return '已采纳到平台第 ' + (state.value.applied?.revision ?? current.appliedRevision ?? '?') + ' 版；同一取件只能按冲突校验撤销，不能再次采纳。'
  if (adoptionStatus.value === 'undone') return '最近采纳批次已撤销（原采纳第 ' + (state.value.undone?.restoredFrom ?? current.appliedRevision ?? '?') + ' 版，撤销生成第 ' + (state.value.undone?.revision ?? current.undoneRevision ?? '?') + ' 版）；不能再次采纳或撤销，如需使用请重新取证。'
  if (props.currentRevision > 0 && current.revision !== props.currentRevision) return '未采纳但已过期：提取绑定第 ' + current.revision + ' 版，当前平台第 ' + props.currentRevision + ' 版；只能查看，不可采纳，请重新取证。'
  return '未采纳 · 提取绑定当前平台第 ' + current.revision + ' 版；仍需核对 ready 候选和目标后才可采纳。'
})
const proposals = computed(() => record.value?.proposal.proposals ?? [])
const objectSheets = computed(() => record.value ? props.batch.objects[record.value.objectIndex]?.sheets ?? [] : [])
const mainBusy = computed(() => state.value.busy)
const jobBusy = computed(() => jobState.value.busy)
const busy = computed(() => mainBusy.value || jobBusy.value)
const uploadLocked = computed(() => busy.value || !props.taskId || props.taskArchived === true)
const canCancelImportJob = computed(() => { const job = jobState.value.job; return !!job && (job.status === 'queued' || job.status === 'running') && !job.cancelRequested && !jobState.value.cancelling })
const importJobPhaseLabel = computed(() => {
  if (jobState.value.phase === 'preparing') return '正在准备导入取证 · 等待保存闸门'
  if (jobState.value.phase === 'uploading') return '正在提交原件取证 · 尚未取得候选'
  if (jobState.value.phase === 'recovering') return '正在恢复 · 从平台发现本任务最近导入作业'
  if (jobState.value.phase === 'queued') return '导入取证作业排队中 · 尚未取得候选'
  if (jobState.value.phase === 'running') return '导入取证后台执行中 · 尚未取得候选'
  if (jobState.value.phase === 'cancel_requested') return '取消请求已登记 · 等待平台最终状态'
  if (jobState.value.phase === 'fetching_result') return '导入取证作业已成功 · 正在读取完整候选'
  if (jobState.value.phase === 'succeeded') return '导入取证作业已完成 · 已读取完整候选（非自动采纳）'
  if (jobState.value.phase === 'failed') return '导入取证作业失败 · 未归档取件或候选'
  if (jobState.value.phase === 'cancelled') return '导入取证作业已取消 · 未生成取件或候选'
  if (jobState.value.phase === 'error') return '导入取证作业状态待处理 · 未确认为成功'
  if (jobState.value.phase === 'blocked') return '导入取证作业未创建 · 保存或前置条件未满足'
  return ''
})
const uploadLabel = computed(() => {
  const phase = jobState.value.phase
  if (phase === 'preparing' || phase === 'uploading') return '正在创建异步取证作业…'
  if (phase === 'queued' || phase === 'running' || phase === 'cancel_requested' || phase === 'fetching_result' || phase === 'recovering') return '异步导入取证进行中，请稍候…'
  if (busy.value && state.value.phase === 'importing') return '正在读取平台取件记录…'
  if (busy.value && state.value.phase === 'applying') return '正在提交平台采纳…'
  if (busy.value && state.value.phase === 'undoing') return '正在撤销本批…'
  return '审核取证并生成候选'
})
function importJobStatusLabel(status: string) { return status === 'queued' ? '排队中 queued' : status === 'running' ? '执行中 running' : status === 'succeeded' ? '成功 succeeded' : status === 'failed' ? '失败 failed' : status === 'cancelled' ? '已取消 cancelled' : status }
const canChoose = computed(() => !!record.value && !busy.value && !state.value.pendingKind && !staleMessage.value)
const counts = computed(() => ({
  all: proposals.value.length,
  ready: proposals.value.filter(item => item.status === 'ready').length,
  needs_review: proposals.value.filter(item => item.status === 'needs_review').length,
  unsupported: proposals.value.filter(item => item.status === 'unsupported').length,
}))
const visibleProposals = computed(() => filter.value === 'all' ? proposals.value : proposals.value.filter(item => item.status === filter.value))
const statusFilters: { value: 'all' | CandidateStatus; label: string }[] = [
  { value: 'all', label: '全部' }, { value: 'ready', label: '可确认' }, { value: 'needs_review', label: '需人工核对' }, { value: 'unsupported', label: '不支持或无法识别' },
]

function objectValues(objectIndex: number) { return props.batch.objects[objectIndex]?.values ?? {} }
/**
 * 用途 取当前对象已填写的系统名称用于匹配提示，未命名时不标注同名。
 * 参数 objectIndex 为任务内的对象序号。
 * 返回值 系统名称，未填写时为空。
 */
function systemName(objectIndex: number) {
  const values = objectValues(objectIndex)
  return values.form_t2_01_system_name?.trim() || values.report_title_name?.trim() || ''
}
/**
 * 用途 展示候选、目标和历史记录对应的对象名称。
 * 参数 objectIndex 为任务内的对象序号。
 * 返回值 对象名称或未命名提示。
 */
function objectName(objectIndex: number) {
  return systemName(objectIndex) || '未命名对象'
}
function sheetName(objectIndex: number, sheetIndex: number) {
  const values = props.batch.objects[objectIndex]?.sheets[sheetIndex]?.values ?? {}
  return values.form_t6_01_name?.trim() || values.form_t6_03_category?.trim() || '未命名表六'
}
const adoptionContext = computed<AdoptionContext>(() => ({
  objectCount: props.batch.objects.length,
  sheetCount: objectSheets.value.length,
  objectLabel: objectName,
  sheetLabel: sheetName,
  currentValue(location) {
    if (location.scope === 'shared') return props.batch.shared.values[location.fieldId] ?? ''
    const object = props.batch.objects[location.objectIndex ?? 0]
    if (!object) return ''
    if (location.scope === 'sheet') return object.sheets[location.sheetIndex ?? 0]?.values[location.fieldId] ?? ''
    return object.values[location.fieldId] ?? ''
  },
}))
const plan = computed(() => record.value ? validateImportSelections(record.value, state.value.selections,
  objectSheets.value.length, props.batch.objects.length) : { selections: [], issues: ['尚未读取任何取件记录。'] })
const preview = computed(() => record.value ? buildAdoptionPreview(record.value, state.value.selections, adoptionContext.value)
  : { rows: [], issues: [] })
const previewIssues = computed(() => [...new Set([...plan.value.issues, ...preview.value.issues])].filter(item => item !== '请先勾选至少一个 ready 且有明确候选值的候选。'))
const selectedCount = computed(() => plan.value.selections.length)
const changedCount = computed(() => preview.value.rows.filter(row => row.changed).length)
const staleMessage = computed(() => {
  const current = record.value
  if (!current) return ''
  if (adoptionStatus.value === 'applied') return '该取证最近批次已采纳为平台第 ' + (state.value.applied?.revision ?? current.appliedRevision ?? '?') + ' 版；同一取件不能再次采纳，也不能把旧候选追加到新版本。仅可按平台最新字段冲突校验尝试撤销该批；下方只读保留原候选及原因。'
  if (adoptionStatus.value === 'undone') return '该取证最近采纳批次已撤销（撤销生成第 ' + (state.value.undone?.revision ?? current.undoneRevision ?? '?') + ' 版）；不能再次采纳，也不能再次撤销。如需使用其中内容请重新取证；下方只读保留原候选及原因。'
  if (props.currentRevision > 0 && props.currentRevision !== current.revision) {
    return '该取证基于平台第 ' + current.revision + ' 版，当前平台已保存为第 ' + props.currentRevision + ' 版。旧候选已过期，不能自动写入或视为当前版本，请重新取证后再采纳；下方仍可只读查看原候选及原因。'
  }
  if (props.selectedObjectIndex !== current.objectIndex) return '该取证对应定级对象序号 ' + current.objectIndex + '，当前工作台正在编辑另一个对象。请切回原对象或重新取证，不会把候选写错对象。'
  return ''
})
const canApply = computed(() => !!record.value && !busy.value && !state.value.pendingKind && !staleMessage.value &&
  selectedCount.value > 0 && previewIssues.value.length === 0)
const showApply = computed(() => state.value.pendingKind === 'apply' || selectedCount.value > 0)
const applyLabel = computed(() => state.value.pendingKind === 'apply' ? '重试核对采纳结果（沿用原操作号）'
  : busy.value && state.value.phase === 'applying' ? '正在提交平台采纳…' : '确认采纳 ' + selectedCount.value + ' 项到新版本')
const appliedVisible = computed(() => !!state.value.applied && state.value.pendingKind !== 'reload')
const undoneVisible = computed(() => !!state.value.undone && !state.value.pendingKind)
const undoLabel = computed(() => state.value.pendingKind === 'undo' ? '重试核对撤销结果（沿用原操作号）'
  : busy.value && state.value.phase === 'undoing' ? '正在撤销本批…' : '撤销本批采纳…')
const undoDisabled = computed(() => busy.value || (!!state.value.pendingKind && state.value.pendingKind !== 'undo'))

function selection(itemId: string): ImportSelection | undefined { return state.value.selections[itemId] }
function validSheet(proposal: ExtractionProposal) {
  const choice = selection(proposal.itemId)
  return Number.isInteger(choice?.sheetIndex) && choice!.sheetIndex! >= 0 && choice!.sheetIndex! < objectSheets.value.length
}
function checkboxDisabled(proposal: ExtractionProposal) {
  return !canChoose.value || !proposalIsWritable(proposal) || (proposal.targetScope === 'data_item' && !validSheet(proposal))
}
function toggleProposal(proposal: ExtractionProposal, event: Event) {
  const input = event.target as HTMLInputElement
  localError.value = ''
  const accepted = controller.setSelected(proposal.itemId, input.checked)
  if (!accepted) {
    input.checked = !!selection(proposal.itemId)?.selected
    localError.value = proposal.targetScope === 'data_item' && proposalIsWritable(proposal) && !validSheet(proposal)
      ? '请先为「' + (proposal.source.label || proposal.itemId) + '」明确选择当前对象的目标表六，再勾选采纳。'
      : staleMessage.value || (adoptionStatus.value === 'applied' ? '该取件已采纳，不能再选择候选；如需回退仅可按平台冲突校验撤销该批。'
        : adoptionStatus.value === 'undone' ? '该取件已撤销，不能再次采纳；如需使用请重新取证。' : '只有状态为 ready、映射到明确字段且有完整候选值的候选项可以勾选。')
  }
}
function changeSheet(proposal: ExtractionProposal, event: Event) {
  const raw = (event.target as HTMLSelectElement).value
  localError.value = ''
  controller.setSheet(proposal.itemId, raw === '' ? undefined : Number(raw))
}
function scopeText(proposal: ExtractionProposal) {
  const current = record.value
  if (!current) return ''
  const object = '对象 ' + (current.objectIndex + 1) + '（' + objectName(current.objectIndex) + '）'
  if (proposal.targetScope === 'unit') return '单位级目标：共享封面与表一，以及同单位事实的报告伴随字段；伴随字段同步到全部 ' + props.batch.objects.length + ' 个定级对象，其他独立描述不跨对象。'
  if (proposal.targetScope === 'data_item') return '数据项目标：仅写入' + object + '的指定表六。必须由你在卡片中明确选择目标表六，绝不默认写第一张。'
  return '对象级目标：仅写入' + object + '的当前对象栏位，不自动同步到其他定级对象。'
}
function cardRows(proposal: ExtractionProposal): AdoptionRow[] {
  const current = record.value
  if (!current || !proposalIsWritable(proposal)) return []
  if (proposal.targetScope === 'data_item' && !validSheet(proposal)) return []
  const choice = selection(proposal.itemId)
  return buildAdoptionPreview(current, { [proposal.itemId]: { selected: true, sheetIndex: choice?.sheetIndex } }, adoptionContext.value).rows
}
function reasonList(proposal: ExtractionProposal) { return proposalReasonText(proposal) }
function displayValue(value: string) { return value || '未填写' }

// 仅记住平台取件编号与最近采纳回执编号，便于刷新后 GET 重读与撤销；不把候选正文或原件复制到 localStorage。
function historyKey() { return props.owner && props.taskId ? props.owner + '.platform-imports.' + props.taskId : '' }
function appliedKey() { return props.owner && props.taskId ? props.owner + '.platform-imports-applied.' + props.taskId : '' }
function importJobKey() { return props.owner && props.taskId ? props.owner + '.platform-import-job-last.' + props.taskId : '' }
function readRecentImportJobId() { try { return importJobKey() ? localStorage.getItem(importJobKey()) || '' : '' } catch { return '' } }
function rememberImportJobId(jobId: string) { try { if (importJobKey()) localStorage.setItem(importJobKey(), jobId) } catch { /* 最近jobId只作平台列表无果/失败时兜底，不存原件/候选或作为唯一发现。 */ } }
function forgetRecentImportJobId() { try { if (importJobKey()) localStorage.removeItem(importJobKey()) } catch { /* 平台列表仍为权威。 */ } }
function readHistory() {
  try {
    const raw = localStorage.getItem(historyKey())
    const list: unknown = raw ? JSON.parse(raw) : []
    return Array.isArray(list) ? list.filter(item => item && typeof item.importId === 'string').map(item => ({ importId: item.importId,
      fileName: typeof item.fileName === 'string' ? item.fileName : '', createdAt: typeof item.createdAt === 'string' ? item.createdAt : '' })).slice(0, 8) : []
  } catch { return [] }
}
function rememberRecord(current: TaskImportRecord) {
  history.value = [{ importId: current.importId, fileName: current.fileName, createdAt: current.createdAt },
    ...readHistory().filter(item => item.importId !== current.importId)].slice(0, 8)
  historyValue.value = current.importId
  try { localStorage.setItem(historyKey(), JSON.stringify(history.value)) } catch { /* 编号历史仅便于重读，存储失败不影响平台记录。 */ }
}
function readApplied(): AppliedImportBatch | null {
  try {
    const raw = localStorage.getItem(appliedKey())
    if (!raw) return null
    const item = JSON.parse(raw)
    if (!item || typeof item.importId !== 'string' || !Number.isInteger(item.revision) || !Array.isArray(item.proposalIds)) return null
    return { importId: item.importId, revision: item.revision, proposalIds: item.proposalIds.filter((id: unknown) => typeof id === 'string'),
      operationId: typeof item.operationId === 'string' ? item.operationId : '' }
  } catch { return null }
}
async function loadHistoryRecord(id: string) {
  if (!id || busy.value || state.value.pendingKind) return
  localError.value = ''
  confirmUndo.value = false
  historyValue.value = id
  await controller.loadImport(id)
}
async function openHistoryItem(item: TaskImportSummary) {
  if (!item.importId || busy.value) return
  await loadHistoryRecord(item.importId)
}
function refreshHistory() { reloadHistoryWithFilters() }
let scopedObject = props.selectedObjectIndex, scopedRevision = props.currentRevision
function resetForTask() {
  scopedObject = props.selectedObjectIndex; scopedRevision = props.currentRevision
  controller.attachTask(); jobController.attachTask()
  localError.value = ''; confirmUndo.value = false; file.value = undefined; fileInputKey.value += 1; filter.value = 'all'
  historyFilters.materialKind = ''; historyFilters.extractionStatus = ''; historyFilters.adoptionStatus = ''; historyFilters.objectIndex = ''
  history.value = readHistory()
  const restored = readApplied()
  if (restored) controller.restoreApplied(restored)
  const latest = history.value[0]
  if (latest) { historyValue.value = latest.importId; void controller.loadImport(latest.importId) } else historyValue.value = ''
  void controller.loadHistory()
  // 平台作业列表优先发现本任务最近作业；旧非UUID任务不作为真实平台作业恢复。
  if (props.taskId && isImportJobUUID(props.taskId)) void jobController.restore()
}
watch(() => props.taskId, resetForTask, { immediate: true })
watch(() => props.selectedObjectIndex, next => {
  if (!props.taskId || next === scopedObject) return
  scopedObject = next
  controller.contextChanged()
})
watch(() => props.currentRevision, next => {
  if (!props.taskId || next === scopedRevision) return
  scopedRevision = next
  reloadHistoryWithFilters()
})
watch(() => state.value.record?.importId, id => { if (id && record.value) rememberRecord(record.value) })
watch(() => state.value.applied, applied => {
  try {
    const key = appliedKey()
    if (!key) return
    if (!applied) localStorage.removeItem(key)
    else localStorage.setItem(key, JSON.stringify(applied))
  } catch { /* 仅影响刷新后快捷撤销入口，不影响平台撤销能力。 */ }
})
watch(() => !!(busy.value || state.value.pendingKind), value => emit('busy', value), { immediate: true, flush: 'sync' })
watch(() => state.value.applied?.revision, () => { confirmUndo.value = false })
onScopeDispose(() => { jobController.dispose(); controller.dispose(); emit('busy', false) })

/**
 * 用途 显示平台保存的历史材料来源及实际选择时间，跨设备重读时不依赖本机缓存。
 * 参数 source 为通过校验的历史备案来源。
 * 返回值 来源备案、材料版本、附件及选择时间。
 */
function sourceLabel(source: HistorySource) {
  return '历史备案 ' + source.filingId + ' · 材料第 ' + source.materialRevision +
    ' 版 · 附件 ' + source.attachmentId + ' · 选择时间 ' + formatTime(source.selectedAt)
}

/**
 * 用途 将用户主动选择的历史原件交给已有异步作业，候选须单独采纳。
 * 参数 source 为本次选择的版本和附件，kind 为从附件目录核对的材料类别。
 * 返回值 无。
 */
async function startHistoryImport(source: HistorySelection, kind: ImportMaterialKind) {
  if (uploadLocked.value || state.value.pendingKind || !historyUnit.value ||
      source.objectIndex !== props.selectedObjectIndex) return
  localError.value = ''
  confirmUndo.value = false
  await jobController.submitJob(source, kind)
}

function onFileChange(event: Event) {
  localError.value = ''
  file.value = (event.target as HTMLInputElement).files?.[0]
  if (!file.value) return
  try { validateImportFile(file.value) } catch (error) { localError.value = error instanceof Error ? error.message : '请选择有效的单个 DOCX。' }
}
async function startImport() {
  localError.value = ''; confirmUndo.value = false
  if (!props.taskId) { localError.value = '当前没有平台任务。审核取证只用于平台已保存任务，旧版本机导入请使用「导入 Word（旧版）」。'; return }
  if (!file.value) { localError.value = '请先选择单个 DOCX 原件（不超过 20 MiB）。'; return }
  try { validateImportFile(file.value) } catch (error) { localError.value = error instanceof Error ? error.message : '文件无效。'; return }
  if (busy.value || props.taskArchived === true) return
  const selected = file.value
  await jobController.submitJob(selected, materialKind.value)
  if (jobState.value.job?.status === 'succeeded') { file.value = undefined; fileInputKey.value += 1 }
}
function cancelImportJob() { if (canCancelImportJob.value) void jobController.cancel() }
function retryImportJobPoll() { if (!busy.value) void jobController.retryPoll() }
function retryImportJobResult() { if (!busy.value) void jobController.retryResultLoad() }
function recoverRecentImportJob() { if (!busy.value) void jobController.restore() }
async function applyNow() {
  localError.value = ''
  if (!canApply.value && state.value.pendingKind !== 'apply') return
  await controller.applySelected()
}
function requestUndo() {
  localError.value = ''
  if (state.value.pendingKind === 'undo') { void controller.undoLast(); return }
  if (!undoDisabled.value) confirmUndo.value = true
}
async function confirmUndoNow() {
  confirmUndo.value = false
  await controller.undoLast()
}
async function downloadOriginal() {
  const current = record.value
  if (!current || downloading.value) return
  localError.value = ''; downloading.value = true
  try {
    const blob = await downloadTaskImportOriginal(current.taskId, current.importId)
    const url = URL.createObjectURL(blob)
    try {
      const link = document.createElement('a'); link.href = url; link.download = current.fileName || 'original.docx'; link.click()
    } finally { setTimeout(() => URL.revokeObjectURL(url), 30000) }
  } catch (error) { localError.value = importErrorMessage(error, '下载原件', props.guides) }
  finally { downloading.value = false }
}
</script>

<template>
  <div class="platform-import" :aria-busy="!!busy">
    <header class="import-head">
      <div>
        <h3>审核取证（平台）</h3>
        <p>为<strong>平台已保存任务</strong>上传一份 DOCX，或从历史备案选择原件。内网审核服务读取原件并生成候选，<strong>不调用模型，不自动写入任何字段</strong>。只有你核对原文、目标范围并勾选 ready 候选后，平台才一次原子采纳并生成新修订。</p>
        <p class="legacy-note">工具栏中的「导入 Word（旧版）」是本机识别后直接合并的兼容路径，不产生平台取证记录、采纳回执和撤销批次。正式平台任务请使用这里的审核取证。</p>
      </div>
    </header>

    <p v-if="!taskId" class="error-message" role="alert">当前没有已保存的平台任务，不能上传审核取证。旧版本机草稿仍可通过「导入 Word（旧版）」识别和合并；不会自动走同步平台上传或模型。</p>
    <p v-if="taskId && taskArchived" class="job-archive-note" role="status"><strong>任务已归档只读：</strong>可以查看历史取件、历史导入作业状态及已成功归档的候选；不能上传新的取证作业（平台以 task_archived 拒绝）。本页不上传原件、不自动重传、不修改草稿或归档。</p>
    <HistoryReuse v-if="historyUnit && isImportJobUUID(taskId) && !taskArchived"
      :key="[owner, historyUnit, taskId, selectedObjectIndex].join('/')"
      :unit="historyUnit" :system-name="systemName(selectedObjectIndex)"
      :object-index="selectedObjectIndex" :disabled="uploadLocked || !!state.pendingKind"
      @submit="startHistoryImport" />
    <section class="import-controls" aria-label="上传审核取证原件">
      <div class="file-row">
        <label for="platform-import-file">单个原件 DOCX（≤20 MiB）</label>
        <input :key="fileInputKey" id="platform-import-file" type="file" accept=".docx,application/vnd.openxmlformats-officedocument.wordprocessingml.document"
          :disabled="uploadLocked" @change="onFileChange">
        <span v-if="file">{{ file.name }} · {{ formatSize(file.size) }}</span>
      </div>
      <fieldset class="kind-row" :disabled="uploadLocked">
        <legend>原件材料类别</legend>
        <label><input v-model="materialKind" type="radio" value="filing_form">备案表（filing_form）</label>
        <label><input v-model="materialKind" type="radio" value="classification_report">定级报告（classification_report）</label>
      </fieldset>
      <p v-if="taskId" class="scope-note">将保存并固定当前任务已确认修订（平台第 {{ currentRevision }} 版）和当前定级对象序号 {{ selectedObjectIndex }}；不发送给模型。</p>
      <button type="button" class="button primary" :disabled="busy || !file || !!localError || !taskId || taskArchived" @click="startImport">
        {{ uploadLabel }}
      </button>
    </section>

    <p v-if="localError" class="error-message" role="alert">{{ localError }}</p>
    <section v-if="taskId && jobState.phase !== 'idle'" class="import-job" :class="jobState.phase" aria-label="异步导入取证作业" aria-live="polite">
      <strong>{{ importJobPhaseLabel }}</strong>
      <p v-if="jobState.message" role="status">{{ jobState.message }}</p>
      <p v-if="jobState.error" class="job-error" role="alert">{{ jobState.error }}</p>
      <p v-if="jobState.cancelError" class="job-error" role="alert">{{ jobState.cancelError }}</p>
      <dl v-if="jobState.job" class="job-meta">
        <dt>作业编号（唯一身份）</dt><dd><code>{{ jobState.job.jobId }}</code></dd>
        <dt>作业状态</dt><dd>{{ importJobStatusLabel(jobState.job.status) }} · {{ jobState.created === true ? '本次新建' : jobState.created === false ? '复用已有活跃作业（未重复上传/占额）' : '从平台恢复' }} · 尝试 {{ jobState.job.attempts }} 次</dd>
        <dt>固定目标</dt><dd>平台第 {{ jobState.job.revision }} 版 · 对象序号 {{ jobState.job.objectIndex }} · {{ jobState.job.materialKind === 'classification_report' ? '定级报告' : '备案表' }}（{{ jobState.job.materialKind }}） · 资源版本 {{ jobState.job.resourceVersion }}</dd>
        <template v-if="jobState.job.historySource">
          <dt>来源</dt><dd>{{ sourceLabel(jobState.job.historySource) }}</dd>
        </template>
        <dt>原件信息</dt><dd>{{ jobState.job.fileName }} · SHA-256 <code>{{ jobState.job.fileDigest }}</code></dd>
        <dt>取消标记</dt><dd>{{ jobState.job.cancelRequested ? '已登记取消请求，等待最终状态' : '未请求取消' }}</dd>
        <template v-if="jobState.job.importId"><dt>成功归档取件编号</dt><dd><code>{{ jobState.job.importId }}</code>（仅 succeeded 才 GET 原取件完整候选）</dd></template>
        <template v-if="jobState.job.errorCode"><dt>安全错误码</dt><dd><code>{{ jobState.job.errorCode }}</code></dd></template>
        <template v-if="jobState.job.startedAt"><dt>开始时间</dt><dd>{{ jobState.job.startedAt }}</dd></template>
        <template v-if="jobState.job.finishedAt"><dt>结束时间</dt><dd>{{ jobState.job.finishedAt }}</dd></template>
        <dt>创建 / 最近更新</dt><dd>{{ jobState.job.createdAt }} / {{ jobState.job.updatedAt }}</dd>
      </dl>
      <p v-if="jobState.transientFailures > 0 && jobState.busy" class="job-retry-note" role="status">临时查询失败累计 {{ jobState.transientFailures }} 次<template v-if="jobState.nextRetryMs">，下次退避等待 {{ jobState.nextRetryMs }}ms</template>；有界重试，耗尽后停止自动轮询并可手动重新查询同一 job，绝不重传原件或伪造候选。</p>
      <div v-if="canCancelImportJob || jobState.retryable" class="job-actions">
        <button v-if="canCancelImportJob" type="button" class="button neutral" :disabled="jobState.cancelling" @click="cancelImportJob">{{ jobState.cancelling ? '正在登记取消导入作业…' : '取消导入取证作业' }}</button>
        <button v-if="jobState.retryable === 'poll'" type="button" class="button neutral" :disabled="busy" @click="retryImportJobPoll">重新查询导入作业状态</button>
        <button v-if="jobState.retryable === 'result'" type="button" class="button neutral" :disabled="busy" @click="retryImportJobResult">重试读取导入作业结果</button>
        <button v-if="jobState.retryable === 'recovery'" type="button" class="button neutral" :disabled="busy" @click="recoverRecentImportJob">重新发现最近导入作业</button>
      </div>
      <p class="job-note">提交成功只表示平台受理了异步作业；queued/running/取消请求中及 202 都不是取件或候选结果。仅 succeeded 且 importId 完整时重新 GET 原取件详情并展示既有候选/采纳界面；失败或取消不读取结果、不显示伪造候选。轮询只更新本作业区域，不清空已有历史筛选、候选选择/采纳/撤销、过期只读或旧稿/旧版提示。本页不调用同步导入 POST。</p>
    </section>
    <p v-if="state.error" class="error-message" role="alert">{{ state.error }}</p>
    <button v-if="state.pendingKind === 'reload' && !busy" type="button" class="button neutral retry-read" @click="controller.retryDetailLoad()">
      重试读取最新任务版本（不重复写入）
    </button>

    <section v-if="appliedVisible && state.applied" class="result-banner applied" role="status" aria-labelledby="applied-title">
      <strong id="applied-title">已保存到平台 · 第 {{ state.applied.revision }} 版</strong>
      <p v-if="state.applied.proposalIds.length">已按采纳回执重新读取平台最新任务内容：导入 {{ state.applied.importId }} 的 {{ state.applied.proposalIds.length }} 项候选已写入新修订。此确认来自平台回执，不是仅修改本页。</p>
      <p v-else>平台历史状态显示取件 {{ state.applied.importId }} 的最近批次已采纳到第 {{ state.applied.revision }} 版；该状态来自平台详情，未在本机保存具体候选编号。撤销仍由平台按最新字段冲突校验决定。</p>
      <p>撤销会基于当前最新修订派生一个新版本，只反向恢复本批目标字段；若这些字段在采纳后又被编辑，平台将返回冲突并保留你的新编辑，不会覆盖。</p>
      <div class="actions">
        <button type="button" class="button neutral" :disabled="undoDisabled" @click="requestUndo">{{ undoLabel }}</button>
      </div>
      <div v-if="confirmUndo && state.pendingKind !== 'undo'" class="undo-confirm" role="group" aria-label="确认撤销本批采纳">
        <strong>确认撤销该批采纳并生成平台新版本？</strong>
        <p>只恢复本批写入的字段到采纳前值；其他字段、后续其他批次的编辑、历史版本和已提交材料不会被撤销。若目标字段后来被改过，平台会拒绝并列出冲突。</p>
        <div class="actions">
          <button type="button" class="button neutral" :disabled="busy" @click="confirmUndo = false">暂不撤销</button>
          <button type="button" class="button danger" :disabled="busy" @click="confirmUndoNow">确认撤销并生成新版本</button>
        </div>
      </div>
    </section>
    <section v-if="undoneVisible && state.undone" class="result-banner undone" role="status">
      <strong>已撤销最近采纳批次 · 平台生成第 {{ state.undone.revision }} 版</strong>
      <p>已通过平台回执重新读取任务：仅恢复导入 {{ state.undone.importId }} 最近一批采纳涉及的目标字段，其他修改保持；未改写历史版本或已提交内容。</p>
    </section>

    <section v-if="taskId" class="import-history" aria-labelledby="import-history-title">
      <div class="batch-head">
        <div><h4 id="import-history-title">历史取件（跨设备）</h4>
          <p class="scope-note">从当前平台任务的服务器历史发现此前上传的取件，不依赖本机最近编号。复用历史备案生成的取件也在此列出，点击后可读取候选详情。采纳/撤销仍以平台最新校验为准。</p></div>
        <button type="button" class="button neutral small" :disabled="historyState.loading || historyState.loadingMore || busy || !!state.pendingKind" @click="refreshHistory">刷新历史</button>
      </div>
      <section class="history-filter-bar" aria-label="服务端历史取件筛选">
        <div class="filter-grid">
          <label for="import-filter-material">材料类别<select id="import-filter-material" v-model="historyFilters.materialKind" :disabled="historyFiltersLocked" @change="applyHistoryFilters"><option v-for="item in materialFilterOptions" :key="item.value" :value="item.value">{{ item.label }}</option></select></label>
          <label for="import-filter-extraction">提取状态<select id="import-filter-extraction" v-model="historyFilters.extractionStatus" :disabled="historyFiltersLocked" @change="applyHistoryFilters"><option v-for="item in extractionFilterOptions" :key="item.value" :value="item.value">{{ item.label }}</option></select></label>
          <label for="import-filter-adoption">采纳状态<select id="import-filter-adoption" v-model="historyFilters.adoptionStatus" :disabled="historyFiltersLocked" @change="applyHistoryFilters"><option v-for="item in adoptionFilterOptions" :key="item.value" :value="item.value">{{ item.label }}</option></select></label>
          <label for="import-filter-object">对象序号（0 起）<input id="import-filter-object" v-model="historyFilters.objectIndex" type="text" inputmode="numeric" autocomplete="off" placeholder="留空=全部对象" :disabled="historyFiltersLocked" @input="applyHistoryFilters"></label>
          <button type="button" class="button neutral small" :disabled="historyFiltersLocked || !hasActiveHistoryFilters" @click="resetHistoryFilters">重置筛选</button>
        </div>
        <p class="filter-note">筛选由平台服务端权威执行，四项可任意组合（AND）；只影响当前历史列表，不改变详情、候选、采纳/撤销结果或记录本身。“当前可核对/已过期”只是本页对未采纳提取的视觉提示，不是服务端筛选枚举；采纳状态筛选严格使用 never_applied / applied / undone。</p>
        <p v-if="hasActiveHistoryFilters" class="filter-note" role="status">已启用服务端筛选：{{ [materialFiltersLabel(), extractionFiltersLabel(), adoptionFiltersLabel(), historyFilters.objectIndex.trim() !== '' ? '对象序号 ' + historyFilters.objectIndex.trim() : ''].filter(Boolean).join(' · ') }}。修改或重置会清空旧列表与游标并重新首屏 GET；加载更多携带上一页 cursor 与完全相同筛选集合。</p>
        <p v-if="historyState.error && hasActiveHistoryFilters" class="filter-note">当前筛选请求失败时未显示未筛选或客户端过滤的旧结果；可调整/重置筛选或手动重试。</p>
      </section>
      <p v-if="historyState.loading" role="status">正在按当前服务端筛选读取当前任务的历史取件…已清空旧列表与旧 cursor，不使用本地过滤结果冒充服务端筛选。</p>
      <div v-else-if="historyState.error" class="history-error" role="alert">
        <p>{{ historyState.error }}</p>
        <button type="button" class="button neutral small" @click="refreshHistory">重试加载历史取件</button>
      </div>
      <template v-else-if="historyState.loaded">
        <p v-if="!historyState.items.length" class="empty">{{ hasActiveHistoryFilters ? '当前服务端筛选条件下没有历史取件（平台返回空列表，无 nextCursor）。这只表示该筛选无匹配记录，不代表没有其它历史；可调整或重置筛选重新查询，不会自动用未筛选结果补足。' : '当前任务还没有平台审核取证历史。上传并生成候选后会出现在这里，其他设备打开当前任务也可发现。' }}</p>
        <template v-else>
          <p class="history-summary">当前服务器结果共加载 {{ historyState.items.length }} 条{{ hasActiveHistoryFilters ? '（匹配当前服务端筛选）' : '' }}；以下状态/过期提示仍按当前任务第 {{ currentRevision }} 版显示，列表未做客户端二次过滤。</p>
          <ol class="import-history-list">
            <li v-for="item in historyState.items" :key="item.importId" :class="['history-item', 'bucket-' + importHistoryBucket(item, currentRevision), { current: record?.importId === item.importId }]">
              <div class="history-item-head">
                <strong>{{ item.fileName || 'DOCX 原件' }}</strong>
                <span class="status-badge">{{ importHistoryStatusLabel(item, currentRevision) }}</span>
              </div>
              <p v-if="item.historySource">{{ sourceLabel(item.historySource) }}</p>
              <p>{{ formatTime(item.createdAt) }} · {{ item.materialKind === 'classification_report' ? '定级报告' : '备案表' }} · 对象序号 {{ item.objectIndex + 1 }}（{{ objectName(item.objectIndex) }}） · 提取绑定平台第 {{ item.revision }} 版</p>
              <p>{{ extractionStatusLabel(item.extractionStatus) }} · 候选 {{ item.counts.total }} 项（可确认 {{ item.counts.ready }}、需核对 {{ item.counts.needsReview }}、不支持 {{ item.counts.unsupported }}）</p>
              <p class="digest-line">取件编号 <code>{{ item.importId }}</code> · 资源版本 {{ item.resourceVersion }} · 映射 {{ item.mappingVersion || '未记录' }}</p>
              <button type="button" class="button neutral small" :disabled="busy || !!state.pendingKind || historyState.loadingMore" :aria-label="'加载历史取件 ' + (item.fileName || item.importId) + ' 的候选详情'" @click="openHistoryItem(item)">{{ record?.importId === item.importId ? '重新读取该取件详情' : '查看候选详情' }}</button>
            </li>
          </ol>
          <button v-if="historyState.nextCursor" type="button" class="button neutral small load-more" :disabled="historyState.loadingMore || historyState.loading || busy || !!state.pendingKind" @click="controller.loadMoreHistory()">{{ historyState.loadingMore ? '正在加载更多历史取件…' : '加载更多历史取件（沿用当前筛选与 cursor）' }}</button>
        </template>
      </template>
    </section>
    <div v-if="history.length && taskId" class="history-row">
      <label for="platform-import-history">本机最近取件快捷入口（可选，只作迁移兼容；跨设备历史以上方平台列表为准）</label>
      <select id="platform-import-history" v-model="historyValue" :disabled="busy || !!state.pendingKind" @change="loadHistoryRecord(historyValue)">
        <option v-for="item in history" :key="item.importId" :value="item.importId">
          {{ item.fileName || '取件记录' }} · {{ item.importId.slice(0, 8) }}…{{ item.createdAt ? ' · ' + item.createdAt : '' }}
        </option>
      </select>
      <button type="button" class="button neutral small" :disabled="busy || !!state.pendingKind || !historyValue" @click="loadHistoryRecord(historyValue)">重新读取记录</button>
    </div>

    <template v-if="record">
      <section class="record-summary" aria-label="本次平台取证摘要">
        <div>
          <strong>{{ record.fileName || 'DOCX 原件' }}</strong>
          <span>平台第 {{ record.revision }} 版 · 对象序号 {{ record.objectIndex }}（{{ objectName(record.objectIndex) }}） · {{ record.materialKind === 'classification_report' ? '定级报告' : '备案表' }}</span>
        </div>
        <p v-if="record.historySource">{{ sourceLabel(record.historySource) }}</p>
        <p><strong>{{ extractionStatusLabel(record.extractionStatus) }}</strong> · 候选 {{ counts.all }} 项（可确认 {{ counts.ready }}、需核对 {{ counts.needs_review }}、不支持 {{ counts.unsupported }}）</p>
        <p class="adoption-line" role="status"><strong>{{ adoptionLabel }}</strong></p>
        <p class="digest-line">取件编号 <code>{{ record.importId }}</code> · 资源版本 {{ record.resourceVersion }} · 映射 {{ record.mappingVersion || '未记录' }}</p>
        <p v-if="record.proposal.extractionUnsupportedReasons?.length" class="warning">未覆盖或无法识别范围：{{ record.proposal.extractionUnsupportedReasons.join('；') }}。这些范围没有可采纳候选，请人工补填。</p>
        <button type="button" class="button neutral small" :disabled="downloading || busy" @click="downloadOriginal">
          <Download :size="15" />{{ downloading ? '正在读取原件…' : '下载本次平台留存原件 DOCX' }}
        </button>
      </section>
      <p v-if="staleMessage" class="warning banner-warning" role="alert">{{ staleMessage }}</p>

      <nav class="status-filters" aria-label="候选状态筛选">
        <button v-for="item in statusFilters" :key="item.value" type="button" :aria-pressed="filter === item.value"
          :disabled="busy" @click="filter = item.value">{{ item.label }} {{ counts[item.value] }}</button>
      </nav>

      <section class="candidate-list" aria-label="审核取证候选项">
        <p v-if="!visibleProposals.length" class="empty">该筛选下没有候选。候选只是原件线索，不会自动写入。</p>
        <article v-for="proposal in visibleProposals" :key="proposal.itemId" class="candidate" :class="['status-' + proposal.status, { selected: selection(proposal.itemId)?.selected }]">
          <header>
            <label class="pick"><input type="checkbox" :checked="!!selection(proposal.itemId)?.selected"
              :disabled="checkboxDisabled(proposal)" :aria-label="'选择采纳 ' + (proposal.source.label || proposal.itemId)"
              @change="toggleProposal(proposal, $event)"><span>选择采纳</span></label>
            <div><strong>{{ proposal.source.label || proposal.source.semantic || '未命名候选' }}</strong>
              <span class="status-badge">{{ proposalStatusLabel(proposal.status) }}</span></div>
            <small>候选编号 {{ proposal.itemId }} · 原件语义 {{ proposal.source.semantic || '未记录' }}</small>
          </header>
          <div v-if="!proposalIsWritable(proposal)" class="readonly-note">
            {{ proposal.status === 'ready' ? '标记为 ready，但映射字段或候选值不完整，禁止勾选。' : proposal.status === 'unsupported' ? '不在已支持范围或无法识别，仅供了解，不能写入。' : '待人工核对，当前不可勾选，也不会自动写入。' }}
          </div>
          <div class="candidate-grid">
            <section><h4>原件原文 rawValue</h4><p class="raw">{{ proposal.rawValue || '原件未给出可读原文' }}</p></section>
            <section><h4>规范化候选</h4><p>{{ proposal.normalizedCandidate || '无规范化文本' }}</p>
              <p class="candidate-value">可写入候选：<strong>{{ proposalCandidateText(proposal) }}</strong></p>
              <small v-if="proposal.sourceReasons?.length">原件说明：{{ proposal.sourceReasons.join('；') }}</small>
            </section>
            <section class="evidence"><h4>证据位置与原文</h4>
              <ul v-if="proposal.evidence.length"><li v-for="(ev, index) in proposal.evidence" :key="index">
                <span>{{ evidenceLocation(ev) }}</span><q v-if="ev.quote">{{ ev.quote }}</q><small v-else>未提供可复核原句</small>
              </li></ul><p v-else class="warning">未保留可核验定位，不能直接采纳。</p>
            </section>
            <section><h4>目标字段与影响范围</h4>
              <p>{{ scopeText(proposal) }}</p>
              <ul v-if="proposal.mappedFields.length" class="targets"><li v-for="field in proposal.mappedFields" :key="field.fieldId">
                <strong>{{ field.section }}</strong><small> · {{ field.docType || '字段' }}{{ field.relation === 'same_fact' ? ' · 同一事实' : field.relation ? ' · ' + field.relation : '' }}</small>
                <span>{{ field.value || '无明确候选值' }}</span></li></ul>
              <p v-else>未映射到明确字段。</p>
              <label v-if="proposal.targetScope === 'data_item' && proposalIsWritable(proposal)" class="sheet-pick">
                <span>目标表六（必须明确选择，不会自动取第一张）</span>
                <select :value="selection(proposal.itemId)?.sheetIndex ?? ''" :disabled="!canChoose || !proposalIsWritable(proposal)"
                  :aria-label="'为 ' + (proposal.source.label || proposal.itemId) + ' 选择目标表六'" @change="changeSheet(proposal, $event)">
                  <option value="">请选择对象序号 {{ record.objectIndex }} 的目标表六</option>
                  <option v-for="(sheet, index) in objectSheets" :key="index" :value="index">第 {{ index + 1 }} 张 · {{ sheet.values.form_t6_01_name || sheet.values.form_t6_03_category || '未命名表六' }}</option>
                </select>
                <small>对象：{{ objectName(record.objectIndex) }}。仅写入所选这张表六。</small>
              </label>
            </section>
          </div>
          <div v-if="reasonList(proposal).length" class="reasons warning"><strong>原因与待核事项</strong><ul><li v-for="(reason, index) in reasonList(proposal)" :key="index">{{ reason }}</li></ul></div>
          <div v-if="proposalIsWritable(proposal) && (proposal.targetScope !== 'data_item' || validSheet(proposal))" class="impact-preview">
            <h4>当前值 → 候选值（{{ cardRows(proposal).length }} 个写入项）</h4>
            <ul><li v-for="(row, index) in cardRows(proposal)" :key="index" :class="{ same: !row.changed }">
              <span>{{ row.targetLabel }}</span><small>当前：{{ displayValue(row.before) }} → 候选：{{ displayValue(row.after) }}{{ row.changed ? '' : '（相同）' }}</small>
            </li></ul>
          </div>
        </article>
      </section>

      <section class="batch-area" aria-labelledby="batch-title">
        <div class="batch-head"><h4 id="batch-title">批量采纳前核对</h4>
          <div class="actions">
            <button type="button" class="button neutral small" :disabled="!canChoose" @click="controller.selectAllEligible()">勾选可确认的非表六候选</button>
            <button type="button" class="button neutral small" :disabled="!canChoose || selectedCount === 0" @click="controller.clearSelections()">清除勾选</button>
          </div>
        </div>
        <p v-if="adoptionStatus === 'applied'">该取件最近批次已采纳：同一取件不能再次采纳，也不能把其余候选追加到新版本；仅可按平台字段冲突校验撤销最近批次。</p>
        <p v-else-if="adoptionStatus === 'undone'">该取件最近采纳批次已撤销：不能再次采纳或再次撤销；如需重新使用，请上传原件重新取证。</p>
        <p v-else-if="staleMessage">该取件当前不能采纳：{{ staleMessage }}</p>
        <p v-else-if="selectedCount === 0 && state.pendingKind !== 'apply'">尚未勾选候选。只勾选 ready 且映射明确有值的项；data_item 必须先在卡片中选择目标表六。未确认前不会写入。</p>
        <template v-else>
          <p>已选 <strong>{{ selectedCount }}</strong> 项候选，将写入 <strong>{{ preview.rows.length }}</strong> 个字段，其中 <strong>{{ changedCount }}</strong> 个值与当前不同；其余为相同值确认。平台将一次原子提交，全部成功才生成一个新修订。</p>
          <ul v-if="previewIssues.length" class="error-message" role="alert"><li v-for="item in previewIssues" :key="item">{{ item }}</li></ul>
          <div v-if="preview.rows.length" class="diff-table" role="table" aria-label="将写入的字段差异">
            <div class="diff-row head" role="row"><span role="columnheader">目标位置与字段</span><span role="columnheader">当前值</span><span role="columnheader">采纳后</span><span role="columnheader">变化</span></div>
            <div v-for="(row, index) in preview.rows" :key="index" class="diff-row" role="row" :class="{ changed: row.changed }">
              <span role="cell">{{ row.targetLabel }}</span><span role="cell">{{ displayValue(row.before) }}</span>
              <span role="cell">{{ displayValue(row.after) }}</span><span role="cell">{{ row.changed ? '将变化' : '相同' }}</span>
            </div>
          </div>
          <button v-if="showApply" type="button" class="button primary" :disabled="busy || (state.pendingKind !== 'apply' && !canApply)" @click="applyNow">
            {{ applyLabel }}
          </button>
          <small class="batch-note">采纳只使用服务端候选映射值，不向模型发送原件或正文；回执后重新读取平台任务才更新左侧表单并显示已保存到平台的版本确认。</small>
        </template>
      </section>
    </template>
  </div>
</template>

<style scoped>
.platform-import { display: grid; gap: 16px; font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
.import-head h3, .platform-import h4 { margin: 0; color: var(--text); }
.import-head h3 { font-size: 19px; }
.import-head p { margin: 5px 0 0; color: var(--muted); }
.legacy-note { padding: 8px 11px; border-left: 3px solid #d7a24c; background: #fff8ea; color: #6d3e05 !important; border-radius: 4px; }
.import-controls, .import-history, .record-summary, .batch-area, .result-banner { display: grid; gap: 9px; padding: 13px 15px; border: 1px solid var(--line); border-radius: 9px; background: var(--paper); min-width: 0; }
.import-history { background: #fbfcfe; }
.import-history-list { display: grid; gap: 9px; list-style: none; padding: 0; margin: 0; }
.history-item { display: grid; gap: 4px; padding: 10px 12px; border: 1px solid var(--line); border-radius: 8px; background: #fff; }
.history-item.current { border-color: var(--primary); box-shadow: 0 0 0 1px var(--primary) inset; }
.history-item.bucket-stale { border-left: 3px solid #d18a2e; }
.history-item.bucket-applied { border-left: 3px solid #2a855d; }
.history-item.bucket-undone { border-left: 3px solid #888; }
.history-item-head { display: flex; gap: 8px; align-items: baseline; flex-wrap: wrap; }
.history-item p { margin: 0; color: var(--muted); font-size: 12px; }
.history-item .button { justify-self: start; }
.history-error { display: grid; gap: 7px; padding: 9px 11px; border-radius: 7px; background: #fff1ed; color: #8d2c17; }
.history-error p { margin: 0; }
.history-error .button { justify-self: start; }
.load-more { justify-self: start; }
.adoption-line { padding: 7px 9px; border-radius: 6px; background: var(--paper); color: var(--text); }
.file-row { display: flex; gap: 9px; align-items: center; flex-wrap: wrap; }
.file-row label, .kind-row legend, .sheet-pick span, .history-row label { font-weight: 600; }
.file-row input { max-width: 100%; }
.kind-row { display: flex; gap: 14px; flex-wrap: wrap; border: 0; padding: 0; margin: 0; min-width: 0; }
.kind-row label { display: inline-flex; gap: 6px; align-items: center; }
.kind-row legend { padding: 0; margin-bottom: 3px; }
.scope-note, .digest-line, .batch-note, .history-row, .record-summary span, .record-summary small, .candidate small { color: var(--muted); font-size: 12px; }
.error-message { margin: 0; padding: 9px 11px; border-radius: 7px; background: #fff1ed; color: #8d2c17; }
.warning { color: #7a4708; }
.banner-warning { margin: 0; padding: 9px 12px; background: #fff7e8; border: 1px solid #d7a24c; border-radius: 7px; }
.result-banner.applied { border-color: #80b899; background: #edf8f1; color: #155736; }
.result-banner.undone { border-color: var(--primary); background: var(--c-primary-50, #eef5ff); }
.result-banner p { margin: 0; }
.undo-confirm { display: grid; gap: 6px; padding: 11px; border: 1px solid #d7a24c; border-radius: 7px; background: #fffaf0; color: #5c3506; }
.actions { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.history-row { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.history-row select { min-width: 220px; max-width: 100%; flex: 1 1 260px; }
.record-summary code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.history-filter-bar { display: grid; gap: 7px; margin: 8px 0; padding: 10px 12px; border: 1px solid #b8cce4; border-radius: 8px; background: #f3f8fe; }
.filter-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(155px, 100%), 1fr)); gap: 8px; align-items: end; }
.filter-grid label { display: grid; gap: 3px; min-width: 0; font-size: 12px; color: var(--muted); }
.filter-grid select, .filter-grid input { width: 100%; min-width: 0; padding: 6px 7px; border: 1px solid var(--line); border-radius: 6px; background: #fff; color: var(--text); font-size: 13px; }
.filter-grid .button { white-space: normal; }
.filter-note { margin: 0; font-size: 12px; line-height: 1.6; color: var(--muted); }
.history-summary { margin: 5px 0; font-size: 12px; color: var(--muted); }
.status-filters { display: flex; gap: 6px; flex-wrap: wrap; }
.status-filters button { padding: 5px 10px; font-size: 12px; color: var(--primary); background: var(--paper); border: 1px solid var(--line); border-radius: 6px; cursor: pointer; }
.status-filters button[aria-pressed="true"] { background: var(--primary); color: white; border-color: var(--primary); }
.candidate-list { display: grid; gap: 12px; min-width: 0; }
.candidate { display: grid; gap: 10px; padding: 14px; border: 1px solid var(--line); border-left-width: 4px; border-radius: 9px; background: #fff; min-width: 0; }
.candidate.selected { border-color: var(--primary); background: #f7fbff; }
.candidate.status-needs_review { border-left-color: #d18a2e; }
.candidate.status-unsupported { border-left-color: #9b9b9b; background: #fafafa; }
.candidate.status-ready { border-left-color: #2a855d; }
.candidate > header { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; }
.pick { display: inline-flex; align-items: center; gap: 6px; padding: 5px 8px; border: 1px solid var(--line); border-radius: 6px; background: var(--paper); font-weight: 600; cursor: pointer; }
.pick input:disabled { cursor: not-allowed; }
.candidate > header > div { display: flex; gap: 8px; align-items: center; flex: 1 1 220px; flex-wrap: wrap; }
.status-badge { padding: 1px 7px; border-radius: 5px; font-size: 12px; background: #eaf7ef; color: #155736; }
.status-needs_review .status-badge { background: #fff2df; color: #7d450a; }
.status-unsupported .status-badge { background: #ededed; color: #555; }
.readonly-note { padding: 7px 10px; border-radius: 6px; background: #f5f5f5; color: #555; font-size: 12px; }
.candidate-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 11px 15px; }
.candidate-grid section { display: grid; gap: 4px; align-content: start; min-width: 0; padding: 10px; border: 1px solid var(--line); border-radius: 7px; background: #fff; }
.candidate h4 { font-size: 13px; color: var(--primary); }
.candidate p, .candidate ul { margin: 0; }
.candidate ul { padding-left: 18px; display: grid; gap: 4px; }
.raw { white-space: pre-wrap; padding: 7px 9px; background: var(--paper); border-radius: 5px; }
.candidate-value strong { color: var(--text); }
.evidence q { display: block; margin-top: 2px; padding-left: 7px; border-left: 2px solid var(--line); white-space: pre-wrap; color: var(--text); }
.evidence span { font-weight: 600; }
.targets strong { font-weight: 600; }
.targets span { display: block; color: var(--text); }
.sheet-pick { display: grid; gap: 4px; margin-top: 5px; padding: 8px; border: 1px dashed #d19b4a; border-radius: 6px; background: #fffaf0; }
.sheet-pick select { width: 100%; max-width: 100%; }
.reasons { padding: 8px 10px; background: #fff8ea; border-radius: 6px; font-size: 12px; }
.reasons ul { margin-top: 3px; }
.impact-preview { padding-top: 8px; border-top: 1px dashed var(--line); font-size: 12px; }
.impact-preview ul { margin-top: 4px; }
.impact-preview li span { display: block; font-weight: 600; }
.impact-preview li.same { color: var(--muted); }
.batch-area { background: #fbfcfe; }
.batch-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; }
.batch-head h4 { font-size: 16px; }
.batch-area > .button { justify-self: start; }
.diff-table { display: grid; border: 1px solid var(--line); border-radius: 7px; overflow: auto; background: #fff; }
.diff-row { display: grid; grid-template-columns: minmax(190px, 1.35fr) minmax(100px, 1fr) minmax(100px, 1fr) 70px; gap: 8px; padding: 7px 10px; min-width: 590px; border-top: 1px solid var(--line); font-size: 12px; }
.diff-row.head { border-top: 0; background: var(--paper); font-weight: 600; }
.diff-row.changed { background: #f4fbf6; }
.diff-row span { min-width: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
.diff-row > span:last-child { color: var(--muted); }
.diff-row.changed > span:last-child { color: #155736; font-weight: 600; }
.job-archive-note { margin: 0; padding: 9px 12px; border: 1px solid #d7a24c; border-radius: 7px; background: #fff7e8; color: #6d3e05; font-size: 13px; }
.import-job { display: grid; gap: 8px; padding: 12px 14px; border: 1px solid #8ba9c9; border-radius: 9px; background: #f3f8fe; overflow-wrap: anywhere; }
.import-job strong { font-size: 16px; color: var(--primary); } .import-job p { margin: 0; color: var(--muted); }
.import-job.failed, .import-job.error, .import-job.blocked { border-color: #dca08f; background: #fff1ed; } .import-job.failed strong, .import-job.error strong, .import-job.blocked strong { color: #8d2c17; }
.import-job.cancelled, .import-job.cancel_requested { border-color: #d7a24c; background: #fff7e8; } .import-job.succeeded { border-color: #80b899; background: #edf8f1; }
.import-job .job-error { color: #8d2c17; } .import-job .job-retry-note { color: #6d3e05; }
.job-meta { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 3px 10px; margin: 0; font-size: 12px; } .job-meta dt { color: var(--muted); } .job-meta dd { margin: 0; min-width: 0; overflow-wrap: anywhere; }
.job-actions { display: flex; flex-wrap: wrap; gap: 7px; } .job-note { font-size: 12px; }
@media (max-width: 760px) {
  .job-meta { grid-template-columns: 1fr; }
  .candidate-grid { grid-template-columns: 1fr; }
  .actions .button, .import-controls > .button { min-height: 40px; white-space: normal; }
}
</style>
