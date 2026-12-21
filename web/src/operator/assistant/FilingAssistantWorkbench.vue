<script setup lang="ts">
import { computed, nextTick, onMounted, onScopeDispose, ref, shallowRef, toRaw, watch } from 'vue'
import { Download, FileCheck2, FileText, Save, Trash2 } from '@lucide/vue'
import AsyncState from '../../components/AsyncState.vue'
import V2RouteDialog from '../../components/V2RouteDialog.vue'
import { ApiError, isAbort, sessionChangeKey } from '../../lib/api'
import { session } from '../../lib/session'
import DraftLibrary from './DraftLibrary.vue'
import Interview from './Interview.vue'
import KnowledgePanel from './KnowledgePanel.vue'
import IssuePanel from './IssuePanel.vue'
import { fieldProposal, proposalAllowed } from './fieldProposal'
import type { ReturnFocus, TaskIssue } from './closure'
import ProactivePanel from './ProactivePanel.vue'
import type { Recommendation, Repair } from './proactive'
import MaterialTools from './MaterialTools.vue'
import WordDetailValue from './WordDetailValue.vue'
import { applicableDetails, linksID, wordTitle } from './wordDetails'
import PortalCorrection from './PortalCorrection.vue'
import Readiness from './Readiness.vue'
import CompositionPanel from './CompositionPanel.vue'
import PlatformTaskPanel from './PlatformTaskPanel.vue'
import PlatformImportPanel from './PlatformImportPanel.vue'
import type { ImportTaskChange } from './platformImports'
import { quotaExceededMessage } from './platformQuotas'
import { validateGuidanceState, type GuidanceStateV1 } from './guidanceState'
import { validateCorrectionState, type CorrectionStateV1 } from './correctionState'
import {
  PlatformFactConfirmController, mergeFactConfirmation, type FactConfirmSuccess, type PlatformFactConfirmState,
} from './platformFacts'
import {
  PlatformResourceRefreshController, type ResourceRefreshSuccess, type PlatformResourceRefreshState,
} from './platformResources'
import {
  TaskSaver, batchContent, batchHasContent, batchSnapshot, contentFieldChanges, contentFingerprint,
  createPlatformTask, getAssistantResources, getPlatformTask, getPlatformVersion, listPlatformTasks,
  listPlatformVersions, readTaskContent, restoreAndLoadTask, taskOperationId,
  type FieldChange, type SaveState, type TaskContent, type TaskDetail, type TaskSummary,
  type TaskVersion, type TaskVersionDetail,
} from './platformTasks'
import { isTaskArchivedError, taskArchivedMessage } from './platformArchive'
import { PlatformUnarchiveController } from './platformUnarchive'
import {
  CheckBlockedError, checkErrorMessage, requestTaskPreflight, requireSavedCheckTarget, validateTaskPreflight,
  type PlatformCheckTarget, type TaskExportArchive, type TaskExportResult,
} from './platformChecks'
import {
  PROTECTION_PLAINTEXT_NOTICE, canReleaseConfirmedBackup, clearOwnerProtectionBackups, countProtectionBackups,
  protectionBackupKey, protectionClearMessage, releaseProtectionReference, removeProtectionBackup,
} from './protectionStorage'
import { portalPrefill, portalScope } from './portal'
import { checkpoint, clearLocalDraft, readLocalDraft, writeLocalDraft } from './library'
import FieldGuidePanel from './FieldGuidePanel.vue'
import { prepareProof } from './proof'
import FilingField from './FilingField.vue'
import { automatic, batchPart, newBatch, newObject, newPage, numberedPages, type Batch } from './batch'
import { addressID, addressLine, addressParts, groupCells } from './cells'
import PreflightDialog from './PreflightDialog.vue'
import DeepCheckPanel from './DeepCheckPanel.vue'
import HandoffPanel from './HandoffPanel.vue'
import FormalLinksPanel from './FormalLinksPanel.vue'
import ExportArchiveDownload from './ExportArchiveDownload.vue'
import {
  assistantRequest, conflictingObjects, draftKey, relatedFields, inactiveFields, reuseOptions,
  fieldIssues, retainedFields, optionValues, proofIDs, proofData,
  type DocumentType, type Guide,
  checkMessage, refreshCheckState, recordCheck, type PendingChecks,
  type Advice, type PreflightIssue, type Validation, type Values,
} from './fields'

const panels = {
  knowledge: '知识问答', issues: '统一问题清单',
  interview: '访谈与事实', import: '导入 Word（旧版）', draft_set: '整套起草', grade: '定级与清单',
  extract: '审核取证（平台）', ocr: '证明识别', selfcheck: '跨材料自查', deepcheck: '草稿深度自查', handoff: '送审清单', formalLinks: '正式办件关联', portal: '历史与补正', library: '草稿与资料', preview: 'Word 预览',
}
type Tool = keyof typeof panels
const shortcuts: Tool[][] = [
  ['knowledge', 'issues'],
  ['extract', 'interview', 'import', 'draft_set'], ['grade', 'ocr', 'selfcheck', 'deepcheck'], ['handoff', 'formalLinks', 'portal', 'library'],
]
const tool = ref<Tool>()
const focusItem = ref<ReturnFocus>()
const proactivePanel = ref<InstanceType<typeof ProactivePanel>>()
const supplemental = shallowRef<TaskIssue[]>([])
const recommendation = shallowRef<Recommendation>()
const topicField = ref<string>()
const incoming = shallowRef<File>()
const panelError = ref('')
const platformImportBusy = ref(false)
const deepCheckBusy = ref(false)
const handoffBusy = ref(false)
const formalLinksBusy = ref(false)
const changedElsewhere = ref(false)
let saved: string | null = null
const activeTask = ref<TaskDetail | null>(null)
const taskArchived = computed(() => activeTask.value?.status === 'archived')
/** 关联对象取自当前平台任务已保存修订；不使用本机草稿或未保存新增对象作为可绑定范围。 */
const formalLinkObjects = computed(() => (activeTask.value?.content.objects ?? []).map((object, index) => ({ index, name: object.values.form_t2_01_system_name?.trim() || object.values.report_title_name?.trim() || '未命名对象' })))
const taskPanelOpen = ref(false)
const tasks = ref<TaskSummary[]>([])
const tasksNext = ref('')
const taskBusy = ref('')
const taskError = ref('')
const taskNotice = ref('')
const taskVersions = ref<TaskVersion[]>([])
const selectedVersion = ref<TaskVersionDetail | null>(null)
const versionChanges = ref<FieldChange[]>([])
const taskSaveState = ref<SaveState>({ phase: 'disabled', taskId: null, confirmedRevision: null, error: '', errorUnknown: false })
const platformUnavailable = ref(false)
const localProtectionError = ref('')
const localProtectionCount = ref(0)
const protectionClearOpen = ref(false)
const protectionMessage = ref('')
const lastPlatformExport = ref<TaskExportArchive>()
const factConfirmState = ref<PlatformFactConfirmState>({ phase: 'idle', busy: false, error: '' })
const factConfirmHold = computed(() => factConfirmState.value.busy || !!factConfirmState.value.pendingKind)
const resourceRefreshState = ref<PlatformResourceRefreshState>({ phase: 'idle', busy: false, error: '' })
const resourceRefreshHold = computed(() => resourceRefreshState.value.busy || !!resourceRefreshState.value.pendingKind)
interface ResourceRefreshInfo { changed: boolean; taskId: string; oldRevision: number; newRevision: number; oldVersion: string; newVersion: string; loadedRevision: number; retainedEdits: boolean }
const resourceRefreshInfo = ref<ResourceRefreshInfo>()
const migrationAvailable = ref(false)
const migrationNote = ref('')
const migrationMigratedTaskId = ref('')
let migrationCandidate: { batch: Batch; raw: string; fingerprint: string } | null = null
let pendingCreate: { operationId: string; title: string; content: TaskContent; resourceVersion: string } | null = null
interface PendingMigration { operationId: string; title: string; content: TaskContent; resourceVersion: string; fingerprint: string }
let pendingMigration: PendingMigration | null = null
let pendingRestore: { taskId: string; expectedRevision: number; fromRevision: number; operationId: string } | null = null
interface ProtectionEnvelope { version: 1; taskId: string; baseRevision: number; content: TaskContent }
interface MigrationMarker { fingerprint: string; taskId: string }

/** 平台模式的本机键与旧稿分开，旧稿只作迁入来源，不被平台保护副本覆盖。 */
function protectionKey(taskId = activeTask.value?.id) {
  return taskId ? protectionBackupKey(owner.value, taskId) : ''
}
/** 只统计当前已认证 owner 的平台备份用于提示和显式清除，不读取旧草稿或其它账号。 */
function refreshLocalProtectionCount(ownerKey = owner.value) {
  try { localProtectionCount.value = ownerKey ? countProtectionBackups(localStorage, ownerKey) : 0 }
  catch { localProtectionCount.value = 0 }
}
function migrationKey() { return owner.value + '.legacy-migration' }
function migrationPendingKey() { return owner.value + '.legacy-migration-pending' }
function readJSON(raw: string | null): unknown { try { return raw ? JSON.parse(raw) : null } catch { return null } }
function readMigrationMarker(): MigrationMarker | null {
  const raw = readJSON(localStorage.getItem(migrationKey())) as Partial<MigrationMarker> | null
  return raw && typeof raw.fingerprint === 'string' && typeof raw.taskId === 'string'
    ? { fingerprint: raw.fingerprint, taskId: raw.taskId } : null
}
function writeMigrationMarker(fingerprint: string, taskId: string) {
  try { localStorage.setItem(migrationKey(), JSON.stringify({ fingerprint, taskId } satisfies MigrationMarker)) } catch { /* 标记仅防重复提示，失败不撤销已成功迁入的平台任务。 */ }
}
function writePendingMigration(value: PendingMigration | null) {
  try {
    if (!value) localStorage.removeItem(migrationPendingKey())
    else localStorage.setItem(migrationPendingKey(), JSON.stringify({ operationId: value.operationId, title: value.title,
      resourceVersion: value.resourceVersion, fingerprint: value.fingerprint }))
  } catch { /* 幂等号持久化失败时仍在本次页面内复用；不会据此宣称迁入成功。 */ }
}
function readPendingMigrationMarker() {
  try {
    const raw = readJSON(localStorage.getItem(migrationPendingKey())) as Record<string, unknown> | null
    return raw && typeof raw.operationId === 'string' && typeof raw.title === 'string' &&
      typeof raw.resourceVersion === 'string' && typeof raw.fingerprint === 'string'
      ? { operationId: raw.operationId, title: raw.title, resourceVersion: raw.resourceVersion, fingerprint: raw.fingerprint } : null
  } catch { return null }
}
function readProtection(taskId: string): ProtectionEnvelope | null {
  const raw = readJSON(localStorage.getItem(protectionKey(taskId))) as Partial<ProtectionEnvelope> | null
  return raw && raw.version === 1 && raw.taskId === taskId && Number.isInteger(raw.baseRevision) && raw.content
    ? raw as ProtectionEnvelope : null
}
function writeProtectionRaw(batchToProtect: Batch, taskId: string, baseRevision: number) {
  const envelope: ProtectionEnvelope = { version: 1, taskId, baseRevision, content: batchSnapshot(batchToProtect) }
  const key = protectionKey(taskId)
  localStorage.setItem(key, JSON.stringify(envelope))
  refreshLocalProtectionCount()
  protectionMessage.value = ''
  return localStorage.getItem(key)
}
/** 保存成功回执更新保护副本所基于的平台版本，不改变其中可能更新的本页输入。 */
function rebindProtection(taskId: string, revision: number) {
  try {
    const raw = readJSON(localStorage.getItem(protectionKey(taskId))) as Partial<ProtectionEnvelope> | null
    if (!raw || raw.version !== 1 || raw.taskId !== taskId || !raw.content) return
    const key = protectionKey(taskId)
    localStorage.setItem(key, JSON.stringify({ version: 1, taskId, baseRevision: revision, content: raw.content } satisfies ProtectionEnvelope))
    saved = localStorage.getItem(key)
  } catch { /* 保护副本失败不改变平台已确认状态。 */ }
}
/** 当前页面是否仍有尚未被平台确认的修改；仅作为本地清除警示，不改写平台保存状态。 */
function currentPageHasUnsyncedChanges() {
  if (!activeTask.value) return false
  try { return taskSaveState.value.phase !== 'saved' || saver.hasUnsavedChanges() || changedElsewhere.value }
  catch { return true }
}
/**
 * 用途 仅当平台已确认保存且本页无未保存变化时删除当前任务的明文离页副本；保存中、失败、冲突或并发修改都保留。
 * 参数 state 为最近一次 Saver 公开状态，ownerKey 可指定切换账号前的旧 owner。
 * 返回值 是否确认删除了该副本；不会改变平台任务或已确认版本。
 */
function releaseConfirmedProtection(state: SaveState, ownerKey = owner.value) {
  const task = activeTask.value
  if (!task || !ownerKey) return false
  let unsaved = true
  try { unsaved = saver.hasUnsavedChanges() } catch { unsaved = true }
  if (!canReleaseConfirmedBackup({ phase: state.phase, taskId: state.taskId, activeTaskId: task.id,
    hasUnsavedChanges: unsaved, changedElsewhere: changedElsewhere.value })) return false
  const removed = removeProtectionBackup(localStorage, ownerKey, task.id)
  if (removed && ownerKey === owner.value) {
    saved = releaseProtectionReference(localStorage, ownerKey, task.id, saved)
    localProtectionError.value = ''
    refreshLocalProtectionCount()
  }
  return removed
}
function requestProtectionClear() {
  if (localProtectionCount.value > 0) protectionClearOpen.value = true
}
/**
 * 用途 用户确认后仅删除当前 owner 的 platform-backup.*；旧本机稿、资料库、平台任务和当前页面内容不变。
 * 参数 无。
 * 返回值 无；清理只更新本机保护引用与提示，绝不把未保存页面状态改为平台已保存。
 */
function clearPlatformProtection() {
  const currentOwner = owner.value
  if (!currentOwner) { protectionClearOpen.value = false; return }
  const unsynced = currentPageHasUnsyncedChanges()
  let result
  try { result = clearOwnerProtectionBackups(localStorage, currentOwner) } catch {
    protectionClearOpen.value = false
    localProtectionError.value = '浏览器存储不可用，未能清除本机保护副本。当前页面内容仍在；请检查浏览器权限后重试。'
    return
  }
  if (activeTask.value) saved = releaseProtectionReference(localStorage, currentOwner, activeTask.value.id, saved)
  if (result.failed.length === 0) {
    changedElsewhere.value = false
    if (taskError.value.startsWith('其他页面已更新')) taskError.value = ''
    localProtectionError.value = ''
  } else {
    localProtectionError.value = '有 ' + result.failed.length + ' 份本机保护副本未能清除，请检查浏览器存储权限后重试。'
  }
  protectionMessage.value = protectionClearMessage(result.removed.length, result.failed.length, unsynced)
  refreshLocalProtectionCount(currentOwner)
  protectionClearOpen.value = false
}

/**
 * 用途 打开或关闭独立工具，关闭时释放历史材料引用。
 * 参数 name 是工具标识，file 是本人历史备案内明确选择的文件，均可省略。
 * 返回值 无。
 */
function openTool(name?: Tool, file?: File) {
  focusItem.value = undefined
  recommendation.value = undefined
  topicField.value = undefined
  tool.value = name
  panelError.value = ''
  incoming.value = file
}

/**
 * 用途 从工具栏内的证据、差异和版式问题定位实际栏位。
 * 参数 id 为字段，sheetIndex 为当前对象导出页索引，省略时保留所选表六。
 * 返回值 无。
 */
function jump(id: string, sheetIndex?: number) {
  openTool()
  const currentPage = pages.value.findIndex(p => p.slot === subject.value.current)
  void locate(id, { fieldId: id, sheetIndex: sheetIndex ?? currentPage, message: '', code: 'warning' })
}
/** 深度自查问题仅在所属字段存在时返回工作台定位；无字段的仅展示章节/材料定位。 */
function locateDeepCheck(fieldId: string) {
  if (!guideIndex.value.has(fieldId)) return
  jump(fieldId)
}

/**
 * 用途 从清单或补正面板进入原有预检和草稿导出流程。
 * 参数 无。
 * 返回值 无。
 */
function reviewAll() {
  openTool()
  preflightOpen.value = true
}

/**
 * 用途 检测跨标签页覆盖风险，保留当前页面可备份的内容。
 * 参数 无。
 * 返回值 无，其他页面已经改写草稿时抛出冲突。
 */
function guardDraft() {
  if (changedElsewhere.value || localStorage.getItem(protectionKey() || owner.value) !== saved) {
    changedElsewhere.value = true
    throw new Error('其他页面已更新草稿。请备份本页后刷新，避免覆盖。')
  }
}

/** 有平台任务时写到独立的离页保护副本，不能覆盖仍作迁入来源的原账号草稿键。 */
function persistLocal(next: Batch): string | null {
  if (activeTask.value) {
    try {
      const value = writeProtectionRaw(next, activeTask.value.id, taskSaveState.value.confirmedRevision ?? activeTask.value.currentRevision)
      localProtectionError.value = ''
      return value
    } catch {
      localProtectionError.value = '本机离页保护副本未能更新（可能容量不足），平台保存不受影响；离开前请确认平台已保存。'
      return saved
    }
  }
  writeLocalDraft(owner.value, next)
  return localStorage.getItem(owner.value)
}

/**
 * 用途 用本机版本保护操作前的草稿，写入成功后才更新页面及对象附加项。
 * 参数 next 为已确认的批次，label 为操作说明，merge 表示保留当前对象的补正任务，
 *      destination 为保存成功后展示的材料。
 * 返回值 无，失败时保留原稿和对话框。
 */
function replaceDraft(
  next: Batch, label = '恢复版本', merge = false, destination: DocumentType = 'filing_form',
) {
  try {
    if (!owner.value || unreadable.value) throw new Error('当前草稿不可安全写入，请先备份。')
    guardDraft()
    checkpoint(owner.value, batch.value, '操作前 · ' + label)
    guardDraft()
    saved = persistLocal(next)
    cancelAll()
    if (merge) {
      // 补正任务以对象和表六实例为归属，局部带入必须保留这两个引用。
      const updated = next.objects[next.selected]!
      const current = subject.value
      batch.value.shared = next.shared
      current.values = updated.values
      current.pending = updated.pending
      current.wordDetails = updated.wordDetails
      updated.sheets.forEach((sheet, i) => {
        if (current.sheets[i]) Object.assign(current.sheets[i], sheet)
        else current.sheets.push(sheet)
      })
    } else {
      batch.value = next
    }
    checks.value = {}
    feedback.value = {}
    if (activeTask.value) {
      notice.value = label + '，已更新工作副本，正在保存到平台。可从「草稿与资料」查看本机备份。'
      saver.notifyChange({ source: 'web-batch-replace', changeSummary: label })
    } else {
      notice.value = label + '，已暂存本机，尚未同步到平台。可从「草稿与资料」恢复更改前的版本。'
      draftStatus.value = '已暂存本机，尚未同步到平台 · ' + new Date().toLocaleTimeString('zh-CN')
    }
    switchStep(destination)
  } catch (reason) {
    if (tool.value) panelError.value = message(reason)
    else notice.value = message(reason)
  }
}

/**
 * 用途 移除当前对象的一项 Word 附加内容，操作前留存可恢复版本。
 * 参数 id 为要移除的原件信息编号。
 * 返回值 无，保存失败时保留原稿并显示原因。
 */
function removeDetail(id: string) {
  if (downloading.value || !subject.value.wordDetails?.[id]) return
  const next = structuredClone(toRaw(batch.value))
  delete next.objects[next.selected]!.wordDetails![id]
  replaceDraft(next, '移除' + wordTitle(id, guides.value), true, step.value)
}

/**
 * 用途 将访谈组件产生的未确认草稿校验并附到当前对象元数据，经既有 save/Saver 持久化；不写入正式字段。
 * 参数 next 为版本 1 访谈草稿或 null（清除元数据）；归属必须仍是当前任务、对象和表六。
 * 返回值 无；本地内存保存不代表平台已确认，平台回执仍由 Saver 管理。
 */
function saveGuidanceState(next: GuidanceStateV1 | null) {
  if (!activeTask.value) return
  const index = batch.value.selected
  const target = batch.value.objects[index]
  if (!target) return
  if (next === null) {
    delete target.guidanceState; delete target.guidanceRaw
    save('清除访谈草稿', 'web-guidance')
    return
  }
  const checked = validateGuidanceState(next, { taskId: activeTask.value.id, objectIndex: index,
    sheetIndex: target.current, guides: guides.value })
  if (!checked.state) {
    panelError.value = checked.issue ?? '访谈草稿归属或版本无效，未写入任务。'
    return
  }
  target.guidanceState = checked.state
  delete target.guidanceRaw
  save('更新访谈草稿', 'web-guidance')
}
/**
 * 用途 将补正面板的补正草稿校验并附到当前对象元数据，经既有 save/Saver 保存；不写正式案件或正式字段。
 * 参数 next 为版本 1 补正草稿或 null（清除本机草稿元数据）；归属必须为当前任务、对象、表六、引导和运营者单位。
 * 返回值 无；平台是否保存成功仍只由 Saver 回执决定，恢复时还需重新核实正式状态。
 */
function saveCorrectionState(next: CorrectionStateV1 | null) {
  if (!activeTask.value) return
  const index = batch.value.selected
  const target = batch.value.objects[index]
  if (!target) return
  if (next === null) {
    delete target.correctionState; delete target.correctionRaw
    save('清除补正草稿', 'web-correction')
    return
  }
  const unit = portalScope(session.value, owner.value)
  if (!unit) { panelError.value = '当前账号或单位无权保存该补正草稿，正式案件未作修改。'; return }
  const checked = validateCorrectionState(next, { taskId: activeTask.value.id, objectIndex: index,
    sheetIndex: target.current, guides: guides.value, unit })
  if (!checked.state) {
    panelError.value = checked.issue ?? '补正草稿归属或版本无效，未写入任务。'
    return
  }
  target.correctionState = checked.state
  delete target.correctionRaw
  save('更新补正草稿', 'web-correction')
}

/**
 * 用途 合并经人工选择的字段，拒绝隐藏栏、自动张次、越界表六或无法识别的证明。
 * 参数 delta 是当前对象的差异，additional 是明确追加的表六，details 是已确认的整组附加项。
 * 返回值 无，不修改其他对象专属栏位。
 */
function mergeFields(delta: Values, additional: Values[] = [], details?: Values) {
  const next = structuredClone(toRaw(batch.value))
  const target = next.objects[next.selected]!
  if (target.sheets.length + additional.length > 100) {
    panelError.value = '当前对象的表六超过 100 张，请分批核实。'
    return
  }
  const combined = { ...values.value, ...delta }
  const hidden = inactiveFields(guides.value, combined)
  const invalid = Object.keys(delta).some(id => !guideIndex.value.has(id) || automatic.test(id) ||
    hidden.has(id) || (proofIDs.includes(id) && !proofData.test(delta[id]!)))
  const invalidSheet = additional.some(sheet => {
    const inactive = inactiveFields(guides.value, sheet)
    return Object.keys(sheet).some(id => !id.startsWith('form_t6_') ||
      !guideIndex.value.has(id) || automatic.test(id) || inactive.has(id))
  })
  if (invalid || invalidSheet) {
    panelError.value = '含不适用或无法识别的栏目，请检查上级选项及模板版本。'
    return
  }
  for (const [id, value] of Object.entries(delta)) {
    batchPart(next, id).values[id] = value
    refreshCheckState({ ...next.shared.pending, ...target.pending,
      ...target.sheets[target.current]!.pending }, id, combined)
  }
  for (const sheet of additional) target.sheets.push({ ...newPage(), values: { ...sheet } })
  const previous = target.wordDetails ?? {}
  const confirmed = tool.value === 'import' && details ? details : previous
  const nextDetails = applicableDetails(confirmed, guides.value, combined)
  target.wordDetails = Object.keys(nextDetails).length ? nextDetails : undefined
  const ids = Object.keys(delta)
  const extra = Object.keys(nextDetails).filter(id => nextDetails[id] !== previous[id])
  const count = ids.length + extra.length
  const reportOnly = tool.value === 'import' && !additional.length && count > 0 &&
    ids.every(id => guideIndex.value.get(id)?.docType === 'grading_report') &&
    extra.every(id => id.startsWith('report_'))
  const label = `填入 ${count} 项，追加表六 ${additional.length} 张`
  replaceDraft(next, label, true, reportOnly ? 'grading_report' : 'filing_form')
}

const documents = [
  { type: 'filing_form', label: '第一步 · 备案表', icon: FileText },
  { type: 'grading_report', label: '第二步 · 定级报告', icon: FileCheck2 },
] as const
const owner = computed(() => {
  const actor = session.value
  return actor?.roleCode === 'ROLE_OPERATOR' && actor.id && (actor.subjectId || actor.subjectName)
    ? draftKey(actor.id, actor.subjectId || actor.subjectName || '') : ''
})
const guides = shallowRef<Guide[]>([])
const batch = ref(newBatch())
const subject = computed(() => batch.value.objects[batch.value.selected]!)
/** 已校验的访谈草稿或尚不能识别/跨表的原始元数据都只交给访谈组件核对，不直接成为正式值。 */
const currentGuidanceRaw = computed(() => subject.value.guidanceRaw ??
  (subject.value.guidanceState ? JSON.stringify(subject.value.guidanceState) : undefined))
const currentCorrectionRaw = computed(() => subject.value.correctionRaw ??
  (subject.value.correctionState ? JSON.stringify(subject.value.correctionState) : undefined))
const pages = computed(() => numberedPages(batch.value, guides.value))
const dataSheet = computed(() => subject.value.sheets[subject.value.current]!)
const values = computed<Values>(() => ({
  ...batch.value.shared.values, ...subject.value.values, ...dataSheet.value.values,
}))
const draftFingerprint = computed(() => contentFingerprint(batchSnapshot(batch.value)))
// 已授权的跨材料核对只在本页、原快照内参与清单，不把模型内容持久化到正式值。
watch([owner, () => activeTask.value?.id, draftFingerprint], () => { supplemental.value = [] }, { flush: 'sync' })

/**
 * 用途 从整批问题回到正确对象及表六，沿用现有定位、整改确认和公开轮次核验。
 * 参数 row 为所选问题，action 为本次选择的处理方式。
 * 返回值 无，切换被阻止时不将问题定位到错误对象。
 */
async function handleTaskIssue(row: TaskIssue, action: 'locate' | 'portal' | 'deepcheck' | 'repair') {
  const object = batch.value.objects[row.objectIndex]
  if (!object || (row.slot !== undefined && !object.sheets[row.slot])) return
  openTool()
  if (batch.value.selected !== row.objectIndex) selectPart('object', row.objectIndex)
  if (subject.value !== object) return
  if (row.slot !== undefined && row.slot !== object.current) selectPart('sheet', row.slot)
  if (row.slot !== undefined && row.slot !== object.current) return
  if (action === 'portal') {
    openTool('portal')
    focusItem.value = row.focus
  } else if (action === 'deepcheck') openTool('deepcheck')
  else if (action === 'repair' && row.alert) {
    await nextTick()
    if (subject.value === object) proactivePanel.value?.showRepair(row.alert)
  } else if (row.fieldId) {
    const sheetIndex = pages.value.findIndex(page => page.slot === row.slot)
    await locate(row.fieldId, row.alert ?? { fieldId: row.fieldId, message: row.message,
      sheetIndex: sheetIndex >= 0 ? sheetIndex : undefined, code: 'warning' })
  }
}

const addressOpen = ref(false)
const addressInput = ref<string>()
const addressText = computed(() => addressInput.value ?? addressLine(values.value))
const pending = computed<PendingChecks>(() => ({
  ...batch.value.shared.pending, ...subject.value.pending, ...dataSheet.value.pending,
}))
const removing = ref<'object' | 'sheet'>()
const sheetNumber = computed(() => {
  if (filter.value || step.value !== 'filing_form') return ''
  const n = ['表二', '表三', '表四', '表五', '表六'].indexOf(group.value) + 2
  if (n < 2) return ''
  const page = n === 6 ? pages.value.find(p => p.slot === subject.value.current) : pages.value[0]
  const index = page?.values['form_t' + n + '_index']
  const total = page?.values['form_t' + n + '_total']
  if (index) return '本张序号 ' + index + ' / 总张数 ' + total + ' · 自动'
  if (n === 4) return '采用新技术的对象自动编号'
  if (n === 5) return '第三级及以上对象自动编号'
  return '填写后自动编号'
})
const omitted = ref<Record<string, string[] | null>>({})
const guideIndex = computed(() => new Map(guides.value.map(g => [g.fieldId, g])))
const objectConflict = computed(() => conflictingObjects(guideIndex.value, values.value))
const checks = ref<Record<string, Validation>>({})
const feedback = ref<Record<string, Advice>>({})
const adoption = ref<{ id: string; before: string; after: string }>()
const inactive = computed(() => inactiveFields(guides.value, values.value))
const retained = computed(() => retainedFields(guides.value, values.value, inactive.value))
const localReview = ref<{ id: string; issues: PreflightIssue[] }>()
const reviewing = ref(false)
const showAll = ref(false)
const preflightOpen = ref(false)
const located = ref<{ id: string; message: string; aiField?: string }>()
const active = ref('')
const step = ref<DocumentType>('filing_form')
const group = ref('')
const filter = ref('')
const loading = ref(true)
const unreadable = ref(false)
const failure = ref('')
const notice = ref('')
const draftStatus = ref('')
const downloading = ref(false)
const assisting = ref('')
const readingProof = ref('')
const clearOpen = ref(false)
const keywords = ref<Values>({})
const guideArea = ref<HTMLElement>()
const formArea = ref<HTMLElement>()
const jobs = new Map<string, AbortController>()
const saver = new TaskSaver({
  getContent: () => batchContent(batch.value),
  onState: state => {
    taskSaveState.value = state
    if (state.phase === 'saved') releaseConfirmedProtection(state)
  },
  onArchived: () => { void markActiveTaskArchived() },
  onSaved: detail => {
    if (activeTask.value?.id !== detail.id) return
    const { content: _content, receiptRevision: _receipt, ...metadata } = detail
    const next = { ...activeTask.value, ...metadata }
    if (metadata.status === 'active') delete next.archivedAt
    activeTask.value = next
    const summary = tasks.value.find(item => item.id === detail.id)
    if (summary) { Object.assign(summary, metadata); if (metadata.status === 'active') delete summary.archivedAt }
    rebindProtection(detail.id, detail.currentRevision)
  },
})
const platformStatus = computed(() => {
  if (!activeTask.value) {
    return platformUnavailable.value
      ? draftStatus.value || '平台任务暂不可用，当前内容仅保存在本机，尚未同步到平台。'
      : draftStatus.value || '正在读取平台任务…'
  }
  if (activeTask.value.status === 'archived') return '任务已归档 · 当前内容与历史只读，不能保存或发起新的写入；请在「平台任务」面板的 30 天恢复窗口内恢复。'
  if (changedElsewhere.value) return '其他页面已更新本机保护副本，自动同步已暂停。请先备份本页并核对，不会显示为已保存到平台。'
  const state = taskSaveState.value
  const revision = '第 ' + (state.confirmedRevision ?? activeTask.value.currentRevision) + ' 版'
  if (state.phase === 'saved') {
    if (state.savedAction === 'loaded') return '已载入平台任务 · ' + revision
    return '已保存到平台 · ' + revision + (state.savedAction === 'restored' ? '（由历史版本派生）' : '')
  }
  if (state.phase === 'dirty') return '有修改尚未保存到平台，即将自动保存…'
  if (state.phase === 'saving') return '保存中…'
  if (state.phase === 'error') {
    return state.error.startsWith('已恢复本机') ? state.error + ' 当前修改尚未同步到平台。'
      : '保存失败：' + state.error + ' 当前修改尚未同步到平台，本页内容仍保留。'
  }
  if (state.phase === 'conflict') {
    return '版本冲突：平台已更新至第 ' + (state.conflict?.serverRevision ?? '新') + ' 版，本页修改尚未同步。'
  }
  return '正在读取平台任务…'
})
const protectionHasUnsynced = computed(() => currentPageHasUnsyncedChanges())
const fields = computed(() => guides.value.filter(f => f.docType === step.value && !automatic.test(f.fieldId)))
const applicable = computed(() => fields.value.filter(f => !inactive.value.has(f.fieldId)))
const filled = computed(() => applicable.value.filter(f => values.value[f.fieldId]?.trim()).length)
const groups = computed(() => [...new Set(fields.value.map(groupName))])
const visible = computed(() => fields.value.filter(f => {
  const text = filter.value.trim().toLowerCase()
  if (!text) return (!group.value || groupName(f) === group.value) &&
    (showAll.value || !inactive.value.has(f.fieldId) || located.value?.id === f.fieldId)
  return [f.section, ...(f.validatorRule?.options ?? []), ...(f.validatorRule?.codes ?? [])]
    .some(item => item.toLowerCase().includes(text))
}))
const cells = computed(() => groupCells(visible.value, guideIndex.value))
const current = computed(() => visible.value.find(f => f.fieldId === active.value) ?? visible.value[0])
const currentGuide = computed(() => {
  const field = current.value
  if (!field || field.cellId !== addressID || addressOpen.value) return field
  return {
    ...field, section: '表一 03 单位地址',
    howToFill: '请填写单位实际办公地址，写明省、市、区县和街道门牌。系统会按原表分段，可展开分项校正。',
    pitfalls: ['误填机房地址', '遗漏街道、门牌或楼栋', '未核对区划分段'],
  }
})

/**
 * 用途 根据原表标题提供快捷分组，历史指引缺少表号时也能填写。
 * 参数 guide 为单空指引。
 * 返回值 归属的表号或报告章节分组。
 */
function groupName(guide: Guide) {
  if (guide.docType === 'filing_form') return guide.section.match(/封面|表[一二三四五六]/)?.[0] ?? '基本信息'
  if (guide.fieldId.startsWith('report_information_')) return '业务信息'
  if (guide.fieldId.startsWith('report_service_')) return '系统服务'
  if (/^report_(conclusion|summary|sign)_/.test(guide.fieldId)) return '结论与落款'
  return '对象描述'
}

/**
 * 用途 切换文档，保留另一份表单的草稿。
 * 参数 type 为目标文档。
 * 返回值 无。
 */
function switchStep(type: DocumentType) {
  step.value = type
  filter.value = ''
  group.value = groups.value[0] ?? ''
  active.value = ''
}

/**
 * 用途 随填报顺序前后翻节，表六结束后转到报告。
 * 参数 delta 为前进或返回的步长。
 * 返回值 无。
 */
function move(delta: number) {
  const target = groups.value[groups.value.indexOf(group.value) + delta]
  if (target) group.value = target
  else switchStep('grading_report')
  active.value = ''
  formArea.value?.scrollIntoView({ block: 'start' })
}

/**
 * 用途 对相同任务仅保留最新请求，防止返回的旧建议覆盖编辑内容。
 * 参数 key 为操作或字段标识。
 * 返回值 该次请求的取消信号。
 */
function begin(key: string) {
  jobs.get(key)?.abort()
  const job = new AbortController()
  jobs.set(key, job)
  return job.signal
}

/**
 * 用途 离开页面、清空或切换账号时停止所有后台请求。
 * 参数 无。
 * 返回值 无。
 */
function cancelAll(keepLoad = false, keepTool = false) {
  if (!keepTool) openTool()
  adoption.value = undefined
  const kept = keepLoad ? jobs.get('load') : undefined
  jobs.forEach((job, key) => { if (!(keepLoad && key === 'load')) job.abort() })
  jobs.clear()
  if (kept) jobs.set('load', kept)
  readingProof.value = ''
  reviewing.value = false
  localReview.value = undefined
  assisting.value = ''
  downloading.value = false
  clearOpen.value = false
  preflightOpen.value = false
  located.value = undefined
  showAll.value = false
  keywords.value = {}
  omitted.value = {}
  removing.value = undefined
  addressOpen.value = false
  addressInput.value = undefined
}

function canUseLocalFallback(error: unknown) {
  return !(error instanceof ApiError && (error.status === 401 || error.status === 403))
}
function applyRegisteredPrefill(target: Batch) {
  if (!session.value?.subjectName) return false
  const initial = { ...target.shared.values, ...target.objects[target.selected]!.values,
    ...target.objects[target.selected]!.sheets[target.objects[target.selected]!.current]!.values }
  const prefill = portalPrefill(session.value.subjectName, guides.value, initial)
  for (const [id, name] of Object.entries(prefill)) batchPart(target, id).values[id] = name
  return Object.keys(prefill).length > 0
}
function latestTask(items: TaskSummary[]) {
  let latest = items[0]!
  let time = Date.parse(latest.updatedAt)
  for (const item of items.slice(1)) {
    const next = Date.parse(item.updatedAt)
    if (Number.isFinite(next) && (!Number.isFinite(time) || next > time)) { latest = item; time = next }
  }
  return latest
}
function taskTime(value?: string) {
  if (!value) return '时间未记录'
  const time = new Date(value)
  return Number.isNaN(time.getTime()) ? value : time.toLocaleString('zh-CN', { hour12: false })
}

/** 平台不可用时保留本页可编辑能力，但所有状态只能称暂存本机，绝不显示为已保存到平台。 */
function activateLocalFallback(legacy: Batch | null, legacyRaw: string | null, unreadableLocal: boolean, error: unknown) {
  cancelAll(true)
  saver.detach()
  activeTask.value = null
  platformUnavailable.value = true
  taskError.value = '平台任务暂不可用：' + message(error) + ' 当前内容仅保存在本机，不会显示为已保存到平台。'
  taskNotice.value = ''
  tasks.value = []; tasksNext.value = ''; taskVersions.value = []; selectedVersion.value = null; versionChanges.value = []
  checks.value = {}; feedback.value = {}; notice.value = ''; changedElsewhere.value = false
  localProtectionError.value = ''
  if (legacy && !unreadableLocal) {
    batch.value = legacy
    saved = localStorage.getItem(owner.value)
    draftStatus.value = legacyRaw
      ? '平台任务暂不可用，已恢复本机保护草稿；当前仅保存在本机，尚未同步到平台。'
      : '平台任务暂不可用，当前内容仅保存在本机，尚未同步到平台。'
    if (!legacyRaw && applyRegisteredPrefill(batch.value)) {
      draftStatus.value = '平台任务暂不可用，已按登录单位暂存预填名称于本机，尚未同步到平台。'
      try { saved = persistLocal(batch.value) } catch { /* 页面仍可填写，但保存会提示本机暂存失败。 */ }
    }
  } else {
    batch.value = newBatch(); saved = null
    unreadable.value = unreadableLocal
    draftStatus.value = unreadableLocal
      ? '本机原记录损坏且平台任务暂不可用，已暂停覆盖保存。请从「草稿与资料」另存原数据。'
      : '平台任务暂不可用，当前内容仅保存在本机，尚未同步到平台。'
  }
}

/** 平台任务作为编辑主体时保留未同步离页副本；旧稿单独留在原键中等待迁入。 */
function applyPlatformTask(detail: TaskDetail, action: 'loaded' | 'created' | 'restored', discardRecovery = false, keepTool = false) {
  if (!detail || typeof detail.id !== 'string' || !Number.isInteger(detail.currentRevision)) {
    throw new Error('平台任务详情不完整，尚未打开。')
  }
  factController.attachTask(); factBaseContent = null; resourceController.attachTask(); unarchiveController.attachTask(); resourceRefreshInfo.value = undefined
  // 离开旧任务前，只有平台已确认且本页无未保存变化才自动释放旧任务的明文副本。
  releaseConfirmedProtection(taskSaveState.value)
  const loaded = readTaskContent(detail.content, guides.value)
  const canonical = batchSnapshot(loaded)
  let working = loaded
  let recovered: TaskContent | null = null
  let recoveryNotice = ''
  try {
    const backup = discardRecovery ? null : readProtection(detail.id)
    if (backup) {
      try {
        const candidate = readTaskContent(backup.content, guides.value)
        const candidateContent = batchSnapshot(candidate)
        if (contentFingerprint(candidateContent) !== contentFingerprint(canonical)) {
          working = candidate
          recovered = candidateContent
          recoveryNotice = '已恢复本机未同步的离页保护修改，尚未保存到平台。' +
            (backup.baseRevision !== detail.currentRevision
              ? ' 该副本基于平台第 ' + backup.baseRevision + ' 版，平台当前为第 ' + detail.currentRevision + ' 版，未自动覆盖服务器。' : '')
        }
      } catch { localProtectionError.value = '本机离页保护副本损坏或格式不兼容，已打开平台确认版本。' }
    }
  } catch { localProtectionError.value = '本机离页保护副本读取失败，已打开平台确认版本。' }
  cancelAll(true, keepTool)
  batch.value = working
  checks.value = {}; feedback.value = {}; notice.value = ''
  lastPlatformExport.value = undefined
  activeTask.value = { ...detail }
  platformUnavailable.value = false
  changedElsewhere.value = false
  unreadable.value = false
  taskError.value = ''
  if (recovered) {
    try { saved = localStorage.getItem(protectionKey(detail.id)) } catch { saved = null }
  } else {
    try {
      // 干净的已确认版本可从平台重新取得，不再为仅打开任务生成明文本机副本。
      const cleared = removeProtectionBackup(localStorage, owner.value, detail.id)
      saved = cleared ? null : localStorage.getItem(protectionKey(detail.id))
      localProtectionError.value = cleared ? '' : '旧的本机离页保护副本未能清除，请检查浏览器存储权限后手动清理。'
    } catch {
      saved = null
      localProtectionError.value = '旧的本机离页保护副本未能清除，请检查浏览器存储权限后手动清理。'
    }
  }
  refreshLocalProtectionCount()
  if (recovered) {
    saver.attachRecovered(detail, canonical, recovered)
    notice.value = recoveryNotice
  } else {
    saver.attach(detail, batchSnapshot(batch.value), action)
  }
  switchStep('filing_form')
}

async function initializePlatformTask(
  signal: AbortSignal, legacy: Batch | null, legacyRaw: string | null, unreadableLocal: boolean,
) {
  let page
  try { page = await listPlatformTasks({ limit: 20, signal }) }
  catch (error) {
    if (signal.aborted || isAbort(error)) return
    if (!canUseLocalFallback(error)) throw error
    activateLocalFallback(legacy, legacyRaw, unreadableLocal, error); return
  }
  if (signal.aborted) return
  if (!page || !Array.isArray(page.items)) throw new Error('平台返回的任务列表格式无效。')
  tasks.value = page.items; tasksNext.value = page.nextCursor ?? ''
  if (page.items.length) {
    // 若上次已发出旧稿迁入但未收到回执，重载后先按唯一标题与完整内容核对，确认已成功则不再重复迁入。
    if (pendingMigration) {
      const attempt = pendingMigration
      const found = page.items.find(item => item.title === attempt.title)
      if (found) {
        try {
          const existing = await getPlatformTask(found.id, signal)
          if (signal.aborted) return
          const existingContent = batchSnapshot(readTaskContent(existing.content, guides.value))
          if (contentFingerprint(existingContent) === contentFingerprint(attempt.content)) {
            writeMigrationMarker(attempt.fingerprint, found.id)
            migrationAvailable.value = false; migrationCandidate = null; migrationMigratedTaskId.value = found.id
            migrationNote.value = '来源：本账号同单位旧版本机草稿（已迁入任务 ' + found.id + '）。'
            notice.value = '已核对并确认本机旧稿此前的迁入结果：平台任务「' + existing.title + '」。不会重复创建。'
            pendingMigration = null; writePendingMigration(null)
          }
        } catch (error) { if (signal.aborted || isAbort(error)) return /* 查询失败不猜测已迁入，保留操作号供核对重试。 */ }
      }
    }
    const latest = latestTask(page.items)
    try {
      const detail = await getPlatformTask(latest.id, signal)
      if (signal.aborted) return
      applyPlatformTask(detail, 'loaded')
    } catch (error) {
      if (signal.aborted || isAbort(error)) return
      if (error instanceof Error && error.message.includes('尚未打开')) throw error
      if (!canUseLocalFallback(error)) throw error
      activateLocalFallback(legacy, legacyRaw, unreadableLocal, error)
    }
    return
  }
  // 没有平台任务时优先把有内容且可读的本机旧稿作为新任务来源；空默认稿不当作旧稿迁移。
  const migrating = !!legacy && !unreadableLocal && batchHasContent(legacy)
  const target = migrating ? legacy! : newBatch()
  const prefilled = !migrating && !legacyRaw && applyRegisteredPrefill(target)
  let content: TaskContent
  let resourceVersion: string
  try {
    content = batchContent(target)
    resourceVersion = (await getAssistantResources(signal)).resourceVersion
  } catch (error) {
    if (signal.aborted || isAbort(error)) return
    if (!canUseLocalFallback(error)) throw error
    activateLocalFallback(target, migrating ? legacyRaw : null, false, error); return
  }
  if (signal.aborted) return
  let title = (session.value?.subjectName || '本单位') + ' · 智能备案填报'
  let input: { operationId: string; title: string; content: TaskContent; resourceVersion: string }
  if (migrating) {
    const fingerprint = legacyRaw ?? ''
    const reusable = pendingMigration && pendingMigration.fingerprint === fingerprint && pendingMigration.resourceVersion === resourceVersion &&
      contentFingerprint(pendingMigration.content) === contentFingerprint(content)
    if (reusable) title = pendingMigration!.title
    else pendingMigration = { operationId: taskOperationId('migration-auto'), title, content, resourceVersion, fingerprint }
    writePendingMigration(pendingMigration)
    input = { operationId: pendingMigration!.operationId, title, content, resourceVersion }
  } else {
    const reusable = pendingCreate && pendingCreate.title === title && pendingCreate.resourceVersion === resourceVersion &&
      contentFingerprint(pendingCreate.content) === contentFingerprint(content)
    input = reusable ? pendingCreate! : { operationId: taskOperationId('create'), title, content, resourceVersion }
    pendingCreate = input
  }
  let receipt
  try { receipt = await createPlatformTask(input, signal) }
  catch (error) {
    if (signal.aborted || isAbort(error)) return
    if (!canUseLocalFallback(error)) throw error
    activateLocalFallback(target, migrating ? legacyRaw : null, false, error); return
  }
  if (signal.aborted) return
  if (migrating) {
    const fingerprint = legacyRaw ?? ''
    pendingMigration = null; writePendingMigration(null)
    writeMigrationMarker(fingerprint, receipt.taskId)
    migrationMigratedTaskId.value = receipt.taskId
    migrationAvailable.value = false
    migrationNote.value = '来源：本账号同单位旧版本机草稿（已迁入任务 ' + receipt.taskId + '）。'
  }
  let detail
  try {
    detail = await getPlatformTask(receipt.taskId, signal)
    if (!detail || detail.id !== receipt.taskId || detail.currentRevision < receipt.revision) {
      throw new Error('平台已返回新建回执，但任务详情与回执不一致。')
    }
  } catch (error) {
    pendingCreate = null
    throw new Error('平台已返回新建回执，但读取任务失败。请刷新任务列表，不会重复创建：' + message(error))
  }
  pendingCreate = null
  applyPlatformTask(detail, 'created')
  if (migrating) {
    notice.value = '已从本机旧稿迁入平台任务「' + detail.title + '」，平台第 ' + detail.currentRevision + ' 版；后续以平台版本为准，旧稿不会重复导入。'
  } else if (prefilled) {
    notice.value = '已创建平台任务并按登录单位预填名称。请按最新证照核对。'
  }
}

async function load() {
  cancelAll()
  const key = owner.value
  guides.value = []
  changedElsewhere.value = false
  saved = null
  unreadable.value = false
  batch.value = newBatch()
  checks.value = {}
  feedback.value = {}
  notice.value = ''
  failure.value = ''
  draftStatus.value = ''
  taskError.value = ''; taskNotice.value = ''; platformUnavailable.value = false
  localProtectionError.value = ''; lastPlatformExport.value = undefined
  taskVersions.value = []; selectedVersion.value = null; versionChanges.value = []
  activeTask.value = null; saver.detach()
  protectionClearOpen.value = false; protectionMessage.value = ''
  refreshLocalProtectionCount()
  migrationAvailable.value = false; migrationCandidate = null; migrationMigratedTaskId.value = ''; migrationNote.value = ''
  pendingMigration = null
  loading.value = true
  const signal = begin('load')
  try {
    if (!key) throw new Error('请使用运营者账号登录')
    const list = await assistantRequest('guides', undefined, signal)
    if (signal.aborted) return
    if (!Array.isArray(list) || !list.length) throw new Error('尚无可用的字段指引')
    guides.value = list
    switchStep('filing_form')
    let legacy: Batch | null = null
    let legacyRaw: string | null = null
    let unreadableLocal = false
    try { legacyRaw = localStorage.getItem(key); legacy = readLocalDraft(key, list) }
    catch { unreadableLocal = true }
    if (!unreadableLocal && legacyRaw && legacy && batchHasContent(legacy)) {
      let marker: MigrationMarker | null = null
      try { marker = readMigrationMarker() } catch { /* 本机元数据不可用时仍可按任务列表防重复。 */ }
      if (marker?.fingerprint === legacyRaw) {
        migrationMigratedTaskId.value = marker.taskId
        migrationNote.value = '这份本机旧稿已迁入平台任务 ' + marker.taskId + '，不会重复导入。'
        writePendingMigration(null)
      } else {
        migrationCandidate = { batch: legacy, raw: legacyRaw, fingerprint: legacyRaw }
        migrationAvailable.value = true
        migrationNote.value = '发现本账号、本单位的旧版本机草稿。平台任务优先；旧稿仅在你明确迁入时新建独立任务，原始本机副本保留。'
        const attempt = readPendingMigrationMarker()
        if (attempt && attempt.fingerprint === legacyRaw) {
          try {
            pendingMigration = { ...attempt, content: batchContent(legacy) }
            migrationNote.value = '上次旧稿迁入尚未收到确认。将先核对平台是否已生成同一任务，再决定是否重试，不会重复导入。'
          } catch { writePendingMigration(null) }
        } else if (attempt) writePendingMigration(null)
      }
    } else {
      writePendingMigration(null)
    }
    await initializePlatformTask(signal, legacy, legacyRaw, unreadableLocal)
    if (!signal.aborted && new URLSearchParams(window.location.search).get('correction')) openTool('portal')
  } catch (error) {
    if (!signal.aborted) failure.value = message(error)
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

/**
 * 用途 统一反馈断网、格式错误及代理返回的业务信息。
 * 参数 error 为请求异常。
 * 返回值 面向填报人的提示。
 */
function message(error: unknown) {
  if (isTaskArchivedError(error)) return taskArchivedMessage('本次操作') + (error instanceof ApiError && error.message ? ' 平台说明：' + error.message : '')
  const quota = quotaExceededMessage(error)
  if (quota) return quota
  return error instanceof Error && !(error instanceof TypeError || error instanceof SyntaxError)
    ? error.message : '无法获取填报服务响应，请稍后重试'
}

/**
 * 用途 每次输入或关键操作先同步更新离页保护副本，再按有界防抖排队保存平台任务。
 * 参数 reason 为可选变更摘要，source 为小写来源标识。
 * 返回值 无；平台是否已保存只由服务器回执状态决定。
 */
function save(reason?: string, source = 'web-edit') {
  if (!owner.value || unreadable.value || taskArchived.value) return
  try {
    guardDraft()
    saved = persistLocal(batch.value)
    if (activeTask.value) {
      // 事实确认/核对重试期间只写本机离页保护，不与服务端同事实确认争抢修订；成功后保留并续存这些编辑。
      if (factConfirmHold.value || resourceRefreshHold.value) return
      saver.notifyChange({ source, ...(reason ? { changeSummary: reason } : {}) })
    } else {
      draftStatus.value = '已暂存本机，尚未同步到平台 · ' + new Date().toLocaleTimeString('zh-CN')
    }
  } catch {
    const status = changedElsewhere.value ? '其他页面已更新草稿，请备份本页后刷新。' : '草稿保存失败，请在离开前备份材料'
    if (activeTask.value) taskError.value = status
    else draftStatus.value = status
  }
}

/** 立即保存本页到平台；失败或冲突时不清空输入，由状态区继续提供重试或合并入口。 */
async function saveDraftNow() {
  if (taskArchived.value) { taskError.value = taskArchivedMessage('手动保存'); return }
  if (factConfirmHold.value || resourceRefreshHold.value) return
  save('手动保存', 'web-manual')
  if (activeTask.value) await saver.flush()
}

/**
 * 用途 为平台规则预检或导出确认唯一可信输入：当前任务已保存、无冲突、无离页并发修改。
 * 参数 无。
 * 返回值 当前任务、真实修订、资源版本、当前对象下标和当前对象追加表六数。
 * 保存失败、冲突或未知结果抛 CheckBlockedError，调用方不得继续请求预检或导出。
 */
async function platformCheckTarget(): Promise<PlatformCheckTarget> {
  if (taskArchived.value) throw new CheckBlockedError(taskArchivedMessage('本次保存、预检、导出或同步请求'), 'archived')
  return await requireSavedCheckTarget({
    task: () => activeTask.value, unavailable: () => platformUnavailable.value, changedElsewhere: () => changedElsewhere.value,
    selectedObjectIndex: () => batch.value.selected, hasSelectedObject: () => !!batch.value.objects[batch.value.selected],
    extraSheets: () => Math.max(0, pages.value.length - 1),
    flush: () => saver.flush(), hasUnsavedChanges: () => saver.hasUnsavedChanges(), saveState: () => taskSaveState.value,
  })
}
let factBaseContent: TaskContent | null = null
const factController = new PlatformFactConfirmController({
  prepare: () => platformCheckTarget(),
  onTarget: () => { factBaseContent = batchSnapshot(batch.value) },
  onState: next => { factConfirmState.value = next; if (next.errorKind === 'archived') void markActiveTaskArchived() },
})
/** 事实确认期间暂停自动保存竞争；手动保存按钮也禁用，成功后保留并续存期间的新编辑。 */
function resumeFactHeldEdits() {
  if (!activeTask.value || factConfirmHold.value || resourceRefreshHold.value) return
  try { if (saver.hasUnsavedChanges()) saver.notifyChange({ source: 'web-edit', changeSummary: '继续保存事实确认期间的本页编辑' }) } catch { /* 本页编辑仍保留，现有保存失败提示继续负责。 */ }
}
/** 用新任务详情作 Saver 基线；把平台同事实写入合并到当前草稿，若期间本地又编辑则保留并继续保存。 */
function adoptFactConfirmation(result: FactConfirmSuccess) {
  const { receipt, detail, target } = result
  const confirmedCanonical = batchSnapshot(readTaskContent(detail.content, guides.value))
  const currentCanonical = batchSnapshot(batch.value)
  const merged = factBaseContent
    ? mergeFactConfirmation(factBaseContent, confirmedCanonical, currentCanonical, receipt.affectedFieldIds)
    : { content: currentCanonical, applied: [], preserved: [...receipt.affectedFieldIds] }
  const clean = contentFingerprint(merged.content) === contentFingerprint(confirmedCanonical)
  const nextBatch = readTaskContent(merged.content, guides.value)
  cancelAll(true, true)
  batch.value = nextBatch
  activeTask.value = { ...detail }
  const summary = tasks.value.find(item => item.id === detail.id)
  if (summary) Object.assign(summary, { title: detail.title, status: detail.status, currentRevision: detail.currentRevision, resourceVersion: detail.resourceVersion, updatedAt: detail.updatedAt })
  for (const id of receipt.affectedFieldIds) { delete checks.value[id]; delete feedback.value[id] }
  factBaseContent = null
  const sections = Array.from(new Set(receipt.affectedFieldIds.map(id => guideIndex.value.get(id)?.section || id)))
  const synced = receipt.revision === target.revision
    ? '平台确认同事实组 ' + receipt.affectedFieldIds.length + ' 栏均已一致，无需新增修订（仍为第 ' + receipt.revision + ' 版）'
    : '已确认当前值并同步同事实 ' + receipt.affectedFieldIds.length + ' 栏到平台第 ' + receipt.revision + ' 版'
  let message = synced + '：' + sections.join('、') + '。'
  if (detail.currentRevision > receipt.revision) message += ' 已重新读取平台最新第 ' + detail.currentRevision + ' 版任务。'
  if (clean) {
    saver.attach(detail, confirmedCanonical, 'loaded')
    taskNotice.value = message
  } else {
    saver.attachRecovered(detail, confirmedCanonical, merged.content)
    save('事实确认期间的新编辑', 'web-edit')
    taskNotice.value = message + ' 你在确认期间的新编辑已保留在本页，并继续保存到平台；最终是否保存仍以平台回执为准。'
  }
}
const proactiveTarget = computed<PlatformCheckTarget | undefined>(() => {
  const task = activeTask.value
  if (!task || taskArchived.value || !owner.value || !pages.value.length) return
  return {
    taskId: task.id, revision: task.currentRevision, resourceVersion: task.resourceVersion,
    objectIndex: batch.value.selected, extraSheets: pages.value.length - 1,
  }
})
const proactiveBlocked = computed(() => taskSaveState.value.phase !== 'saved' ||
  !!taskBusy.value || !!tool.value || taskPanelOpen.value || preflightOpen.value ||
  !!assisting.value || !!readingProof.value || downloading.value || changedElsewhere.value ||
  unreadable.value || factConfirmHold.value || resourceRefreshHold.value)

/**
 * 用途 从主动提示查阅指定发布版本，仍由知识面板核实答复和引文。
 * 参数 topic 为用户刚点击的已发布主题，fieldId 为问题关联栏位，缺省时使用当前栏。
 * 返回值 无，不携带当前输入值。
 */
function readTopic(topic: Recommendation, fieldId?: string) {
  openTool('knowledge')
  recommendation.value = topic
  topicField.value = fieldId
}

/**
 * 用途 复核预览与当前任务的对应关系，沿用同事实提交、重试及版本合并流程。
 * 参数 plan 为用户核对后的完整名称变更，preview 为预览时的修订和对象。
 * 返回值 无，条件变化时拒绝提交，保留本地编辑。
 */
async function confirmRepair(plan: Repair, preview: PlatformCheckTarget) {
  const target = proactiveTarget.value
  const fact = guideIndex.value.get(plan.source)?.fact
  if (!target || proactiveBlocked.value || saver.hasUnsavedChanges() ||
      target.taskId !== preview.taskId || target.objectIndex !== preview.objectIndex ||
      target.revision !== preview.revision || target.resourceVersion !== preview.resourceVersion ||
      !(fact === 'object' || (fact === 'unit' && batch.value.objects.length === 1)) ||
      values.value[plan.source]?.trim() !== plan.value ||
      plan.changes.some(x => (values.value[x.fieldId] ?? '') !== x.before)) {
    taskError.value = '当前草稿已变化，请保存后重新核对整改预览。'
    return
  }
  try {
    guardDraft()
  } catch {
    taskError.value = '请先核对其他页面的修改，当前草稿未变。'
    return
  }
  taskError.value = ''
  const result = await factController.confirm({ fact, value: plan.value, preview })
  if (result) {
    adoptFactConfirmation(result)
    await nextTick()
    if (result.detail.currentRevision === result.receipt.revision &&
        proactiveTarget.value?.taskId === preview.taskId && batch.value.selected === preview.objectIndex) {
      proactivePanel.value?.recheck(plan)
    }
  }
  else resumeFactHeldEdits()
}

/** 从字段指引确认当前值并同步 fact 组；失败/冲突不改值、不自动重试，未确认操作可手动沿用同号核对。 */
async function confirmFact(guide: Guide) {
  if (taskArchived.value) { taskError.value = taskArchivedMessage('本次事实确认'); return }
  const value = values.value[guide.fieldId] ?? ''
  if (!guide.fact || !value.trim() || factConfirmState.value.busy || assisting.value || readingProof.value || downloading.value || resourceRefreshHold.value) return
  if (!activeTask.value) { taskError.value = '确认当前值并同步同事实组需要已保存的平台任务；本机草稿模式不会调用平台，也未改写任何字段。'; return }
  taskError.value = ''
  const result = await factController.confirm({ fact: guide.fact, value })
  if (result) { adoptFactConfirmation(result); return }
  resumeFactHeldEdits()
}
async function retryFactConfirm() {
  if (taskArchived.value) { taskError.value = taskArchivedMessage('本次事实确认'); return }
  if (factConfirmState.value.busy) return
  const result = await factController.retry()
  if (result) { adoptFactConfirmation(result); return }
  resumeFactHeldEdits()
}
const resourceController = new PlatformResourceRefreshController({
  prepare: () => platformCheckTarget(),
  onState: next => { resourceRefreshState.value = next; if (next.errorKind === 'archived') void markActiveTaskArchived() },
})
/** 刷新成功仅采用平台最新详情/新资源版本元数据；字段不重写。若刷新期间本地又编辑，保留编辑并以新详情为 Saver 基线续存。 */
function adoptResourceRefresh(result: ResourceRefreshSuccess) {
  const { receipt, detail, target } = result
  const confirmedCanonical = batchSnapshot(readTaskContent(detail.content, guides.value))
  const currentCanonical = batchSnapshot(batch.value)
  const retainedEdits = contentFingerprint(currentCanonical) !== contentFingerprint(confirmedCanonical)
  if (!retainedEdits) {
    applyPlatformTask(detail, 'loaded', true)
  } else {
    resourceController.attachTask(); factController.attachTask(); cancelAll()
    activeTask.value = { ...detail }
    const summary = tasks.value.find(item => item.id === detail.id)
    if (summary) Object.assign(summary, { title: detail.title, status: detail.status, currentRevision: detail.currentRevision, resourceVersion: detail.resourceVersion, updatedAt: detail.updatedAt })
    saver.attachRecovered(detail, confirmedCanonical, currentCanonical)
    save('资源版本刷新期间的新编辑', 'web-edit')
  }
  const oldRevision = target.revision, oldVersion = target.resourceVersion
  let text = receipt.changed
    ? '已刷新任务资源版本：平台第 ' + oldRevision + ' 版（' + oldVersion + '）→ 第 ' + receipt.revision + ' 版（' + receipt.resourceVersion + '），并已重新读取平台最新任务详情（第 ' + detail.currentRevision + ' 版）。任务字段、待核、Word 明细与内容摘要由平台原样保留，本入口未改写任何字段。旧检查、旧导出归档和旧深度自查结果仍属于刷新前的旧版本，不会自动重标为当前；请基于新版本重新预检或自查。'
    : '当前任务已是该助手最新资源版本 ' + receipt.resourceVersion + '（平台第 ' + receipt.revision + ' 版），无需刷新、未新增修订，未修改任何字段。已重新读取平台任务详情（第 ' + detail.currentRevision + ' 版）；原有检查或自查归档保持原始版本，不会虚报新版本或重标为当前。'
  if (retainedEdits) text += ' 检测到刷新期间的本页新编辑，已保留在当前页并继续保存到平台，最终是否保存以平台回执为准。'
  if (receipt.changed && detail.currentRevision > receipt.revision) text += ' 平台当前已另有更新至第 ' + detail.currentRevision + ' 版，本页显示最新详情。'
  resourceRefreshInfo.value = { changed: receipt.changed, taskId: detail.id, oldRevision, newRevision: receipt.revision, oldVersion, newVersion: receipt.resourceVersion, loadedRevision: detail.currentRevision, retainedEdits }
  taskNotice.value = text
}
/** 显式刷新资源版本：保存闸门确认后请求；失败保持原字段和任务，不伪成功、不自动重试。 */
async function refreshResourceVersion() {
  if (taskBusy.value || !activeTask.value) return
  if (taskArchived.value) { taskError.value = taskArchivedMessage('本次资源版本刷新'); return }
  if (factConfirmHold.value) { taskError.value = '事实确认或核对重试尚未完成，暂不能刷新资源版本；请先完成或核对原操作，当前字段仍保留。'; return }
  taskBusy.value = 'resource-refresh'; taskError.value = ''; taskNotice.value = ''; resourceRefreshInfo.value = undefined
  const taskId = activeTask.value.id
  try {
    const result = await resourceController.refresh()
    if (!activeTask.value || activeTask.value.id !== taskId) return
    if (result) { adoptResourceRefresh(result); return }
    taskError.value = resourceRefreshState.value.error || '刷新资源版本未完成，本次没有可信回执；任务版本、资源版本和字段均未由本入口更改。'
  } catch (error) {
    if (activeTask.value?.id === taskId) taskError.value = '刷新资源版本未完成：' + message(error) + ' 当前页内容仍保留，不宣称已刷新。'
  } finally { if (taskBusy.value === 'resource-refresh') taskBusy.value = '' }
}
/** 仅手动重试：未确认刷新沿用同操作号；已收到回执只重读 GET，不重复提交也不改字段。 */
async function retryResourceRefresh() {
  if (taskBusy.value || !activeTask.value) return
  if (taskArchived.value) { taskError.value = taskArchivedMessage('本次资源版本刷新'); return }
  taskBusy.value = 'resource-refresh'; taskError.value = ''; taskNotice.value = ''
  const taskId = activeTask.value.id
  try {
    const result = await resourceController.retry()
    if (!activeTask.value || activeTask.value.id !== taskId) return
    if (result) { adoptResourceRefresh(result); return }
    taskError.value = resourceRefreshState.value.error || '尚未取得平台刷新回执，本次不宣称已刷新，也未修改字段。'
  } catch (error) {
    if (activeTask.value?.id === taskId) taskError.value = '重试刷新资源版本未完成：' + message(error) + ' 任务与字段仍保持原样。'
  } finally { if (taskBusy.value === 'resource-refresh') taskBusy.value = '' }
}
/** 平台采纳/撤销回执后的任务重读：更新统一任务状态与 Saver 基线，但保留审核取证面板展示结果。 */
function applyImportTaskDetail(detail: TaskDetail, change: ImportTaskChange) {
  applyPlatformTask(detail, 'loaded', true, true)
  notice.value = change.kind === 'apply'
    ? '已按平台采纳回执重新读取第 ' + detail.currentRevision + ' 版任务内容。请核对变更字段；如需恢复本批可撤销。'
    : '已按平台撤销回执重新读取第 ' + detail.currentRevision + ' 版任务内容。仅恢复该批目标字段，其他修改保持不变。'
}
/** 审核取证或采纳/撤销写入进行中、结果未知时不允许关闭面板丢失核对上下文。 */
function closeToolDialog() {
  if (tool.value === 'extract' && platformImportBusy.value) return
  if (tool.value === 'deepcheck' && deepCheckBusy.value) return
  if (tool.value === 'handoff' && handoffBusy.value) return
  if (tool.value === 'formalLinks' && formalLinksBusy.value) return
  openTool()
}

/** 只有 ZIP 与归档响应头通过校验后对话框才触发下载，此处保存其回执供关闭面板后继续核对。 */
function handlePlatformArchived(result: TaskExportResult) {
  const archive = result.archive
  lastPlatformExport.value = archive
  const scope = '平台第 ' + (archive.revision ?? taskSaveState.value.confirmedRevision ?? '?') + ' 版 · 对象序号 ' + (archive.objectIndex ?? batch.value.selected)
  if (archive.checkId) {
    notice.value = archive.complete
      ? '已发起平台导出下载，' + scope + '，归档编号 ' + archive.checkId + '。请核对材料后再到原办理流程提交。'
      : '已发起平台导出下载，归档编号 ' + archive.checkId + '，但响应头不完整：' + archive.warnings.join('；') + '。不能视为完整归档回执。'
  } else {
    notice.value = '已发起平台导出下载，但平台未返回归档编号，无法确认本次导出已归档：' + archive.warnings.join('；') + '。不显示为归档成功。'
  }
}

/**
 * 用途 确认后清空工作副本。平台模式保存一个新版本，历史与已提交材料不会被删除。
 * 参数 无。
 * 返回值 无。
 */
function clearDraft() {
  if (taskArchived.value) { clearOpen.value = false; taskError.value = taskArchivedMessage('清空工作副本'); return }
  if (factConfirmHold.value || resourceRefreshHold.value) { clearOpen.value = false; taskError.value = '事实确认、资源版本刷新或核对重试进行中，暂不能清空工作副本；当前编辑仍保留。'; return }
  if (activeTask.value) {
    if (downloading.value || taskSaveState.value.phase === 'saving') return
    try {
      guardDraft()
      cancelAll()
      batch.value = newBatch()
      checks.value = {}; feedback.value = {}; adoption.value = undefined
      notice.value = '已清空当前工作副本，正在保存为平台新版本。历史版本和已提交内容不受影响。'
      saved = persistLocal(batch.value)
      saver.notifyChange({ source: 'web-clear', changeSummary: '清空当前工作副本' })
      void saver.flush()
    } catch {
      clearOpen.value = false
      taskError.value = changedElsewhere.value ? '其他页面已更新本机保护副本，请备份后刷新。' : '未能清空工作副本，请重试。'
    }
    return
  }
  try {
    guardDraft()
    clearLocalDraft(owner.value)
    saved = null
    unreadable.value = false
    cancelAll()
    batch.value = newBatch()
    checks.value = {}
    feedback.value = {}
    notice.value = ''
    draftStatus.value = '已清空本机草稿，尚未同步到平台'
  } catch {
    clearOpen.value = false
    notice.value = changedElsewhere.value ? '其他页面已更新草稿，请备份后刷新。' : '本机存储不可用，未能清空草稿'
  }
}

async function refreshTaskList(append = false) {
  if (taskBusy.value) return
  taskBusy.value = append ? 'more' : 'list'; taskError.value = ''
  try {
    const page = await listPlatformTasks({ limit: 20, cursor: append ? tasksNext.value : undefined })
    if (!page || !Array.isArray(page.items)) throw new Error('平台返回的任务列表格式无效。')
    tasks.value = append ? [...tasks.value, ...page.items.filter(item => !tasks.value.some(old => old.id === item.id))] : page.items
    tasksNext.value = page.nextCursor ?? ''
  } catch (error) { taskError.value = '读取任务列表失败：' + message(error) }
  finally { taskBusy.value = '' }
}
/** 已确认的新建、迁入或恢复不因辅助列表刷新失败而改成“失败”。 */
async function syncTaskSummaries() {
  try {
    const page = await listPlatformTasks({ limit: 20 })
    if (page && Array.isArray(page.items)) { tasks.value = page.items; tasksNext.value = page.nextCursor ?? '' }
  } catch { /* 下次手动刷新列表即可；不回滚已经确认的写入结果。 */ }
}
/** 远端归档使保存等写入返回 task_archived 时，只更新只读元数据；保留当前草稿/Saver待核对内容，不丢本页编辑。 */
async function markActiveTaskArchived() {
  const current = activeTask.value
  if (!current || current.status === 'archived') return
  activeTask.value = { ...current, status: 'archived' }
  const summary = tasks.value.find(item => item.id === current.id)
  if (summary) summary.status = 'archived'
  try {
    const detail = await getPlatformTask(current.id)
    if (activeTask.value?.id !== current.id || detail.status !== 'archived') return
    activeTask.value = { ...activeTask.value, status: 'archived', ...(detail.archivedAt ? { archivedAt: detail.archivedAt } : {}), updatedAt: detail.updatedAt }
    if (summary && detail.archivedAt) summary.archivedAt = detail.archivedAt
  } catch { /* 已从 task_archived 确认只读；详情时间读取失败不宣称可写，也不丢本页内容。 */ }
}
/** 恢复当前工作台的归档任务：回执后必须 GET 最新 active 详情；保留待核对本地编辑并在恢复后沿用原保存操作号重试。 */
async function adoptRestoredActive(detail: TaskDetail, receiptRevision: number) {
  const id = detail.id
  if (detail.status !== 'active' || detail.archivedAt !== undefined || detail.currentRevision < receiptRevision) {
    throw new Error('平台恢复回执已返回，但最新任务详情尚未达到 active 或回执修订；未确认本页可编辑，请刷新列表核对，不盲目再次恢复。')
  }
  const summary = tasks.value.find(item => item.id === id)
  if (summary) { Object.assign(summary, { title: detail.title, status: detail.status, currentRevision: detail.currentRevision, resourceVersion: detail.resourceVersion, updatedAt: detail.updatedAt }); delete summary.archivedAt }
  if (activeTask.value?.id === id) {
    const retained = saver.hasUnsavedChanges()
    if (retained) {
      const next = { ...detail }; delete next.archivedAt; activeTask.value = next
      const outcome = await saver.flush()
      if (outcome === 'saved') taskNotice.value = '任务已恢复为 active，并已保存本页在归档前保留的修改为平台第 ' + taskSaveState.value.confirmedRevision + ' 版；可继续编辑。恢复本身不新增修订、不改字段或旧历史。'
      else if (outcome === 'conflict') { taskError.value = '任务已恢复为 active，但保存本页保留的修改时遇到版本冲突；未覆盖服务器，本页内容仍保留，请核对后选择重新载入或另存。'; return }
      else { taskError.value = '任务已恢复为 active，但本页保留的修改尚未保存成功：' + (taskSaveState.value.error || '保存结果未确认') + ' 本页内容仍保留，请核对后手动重试保存。'; return }
    } else {
      applyPlatformTask(detail, 'loaded', true)
      taskNotice.value = '任务已恢复为 active，可继续编辑与保存；恢复只改归档状态与活动时间，未新增修订、未改字段/资源版本，历史与旧检查归档保留。'
    }
  } else taskNotice.value = '已恢复任务「' + detail.title + '」为 active，可在任务列表打开继续编辑；恢复未改正文或历史。'
  try { await syncTaskSummaries() } catch { /* 恢复已确认；列表稍后手动刷新即可。 */ }
}
const unarchiveController = new PlatformUnarchiveController()
async function unarchiveTask(id: string) {
  if (!id || taskBusy.value) return
  taskBusy.value = 'unarchive'; taskError.value = ''; taskNotice.value = ''
  try {
    const result = await unarchiveController.restore(id)
    if (!result) { taskError.value = unarchiveController.snapshot().error || '恢复任务未确认成功；当前任务仍保持只读，请刷新列表核对。'; return }
    await adoptRestoredActive(result.detail, result.outcome === 'restored' ? result.receipt!.revision : result.detail.currentRevision)
    if (result.outcome === 'already_active') taskNotice.value = '平台显示该任务当前未归档，无需恢复；已重新读取最新 active 状态，未重复写入。'
  } catch (error) { taskError.value = '恢复任务未确认完成：' + message(error) + ' 当前页面内容保留，请刷新列表核对最新状态。' }
  finally { taskBusy.value = '' }
}
async function openTaskPanel() {
  taskError.value = ''; taskNotice.value = ''
  taskPanelOpen.value = true
  if (!tasks.value.length) await refreshTaskList()
}
async function ensureCurrentSaved() {
  if (!activeTask.value || !saver.hasUnsavedChanges()) return true
  const outcome = await saver.flush()
  if (outcome === 'saved' || outcome === 'disabled' || outcome === 'stale') return true
  taskError.value = outcome === 'conflict'
    ? '当前任务有版本冲突，请先在页面上方选择重新载入或保留本页另存，再切换任务。'
    : '当前任务修改尚未保存到平台，请先重试保存后再切换任务；本页内容会保留。'
  return false
}
async function switchTask(id: string) {
  if (taskBusy.value || !id) return
  taskBusy.value = 'open'; taskError.value = ''; taskNotice.value = ''
  try {
    if (!await ensureCurrentSaved()) return
    const detail = await getPlatformTask(id)
    applyPlatformTask(detail, 'loaded')
    taskNotice.value = '已打开平台任务「' + detail.title + '」第 ' + detail.currentRevision + ' 版。'
  } catch (error) { taskError.value = '打开任务失败，当前页面未切换：' + message(error) }
  finally { taskBusy.value = '' }
}
async function createNewTask(title: string) {
  if (taskBusy.value) return
  taskBusy.value = 'create'; taskError.value = ''; taskNotice.value = ''
  try {
    if (!await ensureCurrentSaved()) return
    const target = newBatch(); const prefilled = applyRegisteredPrefill(target)
    const content = batchContent(target)
    const { resourceVersion } = await getAssistantResources()
    const reusable = pendingCreate && pendingCreate.title === title && pendingCreate.resourceVersion === resourceVersion &&
      contentFingerprint(pendingCreate.content) === contentFingerprint(content)
    const input = reusable ? pendingCreate! : { operationId: taskOperationId('create'), title, content, resourceVersion }
    pendingCreate = input
    const receipt = await createPlatformTask(input)
    pendingCreate = null
    const detail = await getPlatformTask(receipt.taskId)
    if (!detail || detail.id !== receipt.taskId || detail.currentRevision < receipt.revision) throw new Error('任务详情与新建回执不一致。')
    applyPlatformTask(detail, 'created')
    taskNotice.value = '已新建并打开平台任务「' + detail.title + '」，平台第 ' + detail.currentRevision + ' 版。'
    await syncTaskSummaries()
  } catch (error) {
    taskError.value = '新建任务未确认完成：' + message(error) + ' 本页内容仍保留。若平台已生成任务，请刷新列表后打开，避免重复新建。'
  } finally { taskBusy.value = '' }
}
async function migrateLegacyTask() {
  if (taskBusy.value) return
  const candidate = migrationCandidate
  if (!candidate) { taskError.value = '当前没有可迁入的本机旧稿。'; return }
  try { if (localStorage.getItem(owner.value) !== candidate.fingerprint) throw new Error('本机旧稿已变化，请刷新页面后核对再迁入。') }
  catch (error) { taskError.value = message(error); return }
  taskBusy.value = 'migrate'; taskError.value = ''; taskNotice.value = ''
  try {
    if (!await ensureCurrentSaved()) return
    const content = batchContent(candidate.batch)
    const { resourceVersion } = await getAssistantResources()
    const reusable = pendingMigration && pendingMigration.fingerprint === candidate.fingerprint &&
      pendingMigration.resourceVersion === resourceVersion &&
      contentFingerprint(pendingMigration.content) === contentFingerprint(content)
    const title = reusable ? pendingMigration!.title
      : (session.value?.subjectName || '本单位') + ' · 迁入旧稿 ' + new Date().toLocaleString('zh-CN', { hour12: false })
    const attempt: PendingMigration = reusable ? pendingMigration!
      : { operationId: taskOperationId('migrate'), title, content, resourceVersion, fingerprint: candidate.fingerprint }
    pendingMigration = attempt
    writePendingMigration(attempt)
    // 幂等号与指纹只用于本机核对，平台创建体只发送契约允许的四个字段。
    const receipt = await createPlatformTask({ operationId: attempt.operationId, title: attempt.title, content: attempt.content, resourceVersion: attempt.resourceVersion })
    pendingMigration = null; writePendingMigration(null)
    writeMigrationMarker(candidate.fingerprint, receipt.taskId)
    migrationAvailable.value = false; migrationCandidate = null; migrationMigratedTaskId.value = receipt.taskId
    migrationNote.value = '来源：本账号同单位旧版本机草稿（已迁入任务 ' + receipt.taskId + '）。'
    const detail = await getPlatformTask(receipt.taskId)
    if (!detail || detail.id !== receipt.taskId || detail.currentRevision < receipt.revision) throw new Error('任务详情与迁入回执不一致。')
    applyPlatformTask(detail, 'created')
    notice.value = '已从本机旧稿迁入平台任务「' + detail.title + '」，平台第 ' + detail.currentRevision + ' 版；后续以平台版本为准，旧稿不会重复导入。'
    taskNotice.value = notice.value
    await syncTaskSummaries()
  } catch (error) {
    taskError.value = '旧稿迁入未确认完成：' + message(error) + ' 原始本机副本和本页内容仍保留；请先刷新任务列表核对，已成功迁入的不会重复创建。'
    if (migrationMigratedTaskId.value) migrationAvailable.value = false
  } finally { taskBusy.value = '' }
}
async function viewTaskVersions() {
  if (!activeTask.value || taskBusy.value) return
  taskBusy.value = 'versions'; taskError.value = ''; taskNotice.value = ''
  try {
    const page = await listPlatformVersions(activeTask.value.id)
    taskVersions.value = Array.isArray(page.items) ? page.items : []
    selectedVersion.value = null; versionChanges.value = []
  } catch (error) { taskError.value = '读取版本历史失败：' + message(error) }
  finally { taskBusy.value = '' }
}
async function viewTaskVersion(revision: number) {
  if (!activeTask.value || taskBusy.value) return
  taskBusy.value = 'version'; taskError.value = ''
  try {
    const detail = await getPlatformVersion(activeTask.value.id, revision)
    if (!detail || detail.revision !== revision) throw new Error('版本详情与所选版本不一致。')
    versionChanges.value = contentFieldChanges(batchSnapshot(batch.value), detail.content, guides.value)
    selectedVersion.value = detail
  } catch (error) { taskError.value = '读取第 ' + revision + ' 版失败：' + message(error) }
  finally { taskBusy.value = '' }
}
async function restoreTaskVersion(revision: number) {
  if (!activeTask.value || taskBusy.value) return
  if (taskArchived.value) { taskError.value = taskArchivedMessage('恢复历史版本到工作副本'); return }
  taskBusy.value = 'restore'; taskError.value = ''; taskNotice.value = ''
  const taskId = activeTask.value.id
  try {
    if (!await ensureCurrentSaved()) return
    const expectedRevision = activeTask.value.currentRevision
    const pending = pendingRestore && pendingRestore.taskId === taskId && pendingRestore.fromRevision === revision &&
      pendingRestore.expectedRevision === expectedRevision
      ? pendingRestore : { taskId, expectedRevision, fromRevision: revision, operationId: taskOperationId('restore') }
    pendingRestore = pending
    let detail
    try { detail = await restoreAndLoadTask(taskId, {
      expectedRevision: pending.expectedRevision, operationId: pending.operationId, fromRevision: pending.fromRevision,
    }) } catch (error) {
      if (error instanceof ApiError && error.status === 409 && error.code === 'revision_conflict') {
        pendingRestore = null
        try {
          const latest = await getPlatformTask(taskId)
          applyPlatformTask(latest, 'loaded', true)
          taskError.value = '恢复未执行：平台已有更新（第 ' + latest.currentRevision + ' 版），已重新载入最新版本，请核对后重新选择要恢复的历史版本。'
          return
        } catch { /* 使用下面的原错误提示，不声称已经载入。 */ }
      }
      throw error
    }
    pendingRestore = null
    applyPlatformTask(detail, 'restored', true)
    taskNotice.value = '已从第 ' + revision + ' 版派生平台第 ' + detail.currentRevision + ' 版；全部历史仍保留，不撤销已提交内容、回执或正式审核意见。'
    taskVersions.value = []
    await syncTaskSummaries()
  } catch (error) {
    if (isTaskArchivedError(error)) { await markActiveTaskArchived(); taskError.value = taskArchivedMessage('恢复历史版本到工作副本') + ' 当前页面内容仍保留。'; return }
    taskError.value = '恢复未确认完成：' + message(error) + ' 当前页面内容保留；重试会沿用原恢复操作号。'
  }
  finally { taskBusy.value = '' }
}
async function reloadAfterConflict() {
  if (!activeTask.value || taskBusy.value) return
  const id = activeTask.value.id; taskBusy.value = 'reload'; taskError.value = ''; taskNotice.value = ''
  try {
    const detail = await getPlatformTask(id)
    applyPlatformTask(detail, 'loaded', true)
    taskNotice.value = '已重新载入平台第 ' + detail.currentRevision + ' 版，本页未保存的冲突修改已按你的选择舍弃。'
  } catch (error) { taskError.value = '重新载入失败，本页修改仍保留：' + message(error) }
  finally { taskBusy.value = '' }
}
async function keepLocalOverConflict() {
  if (!activeTask.value || taskBusy.value) return
  if (taskArchived.value) { taskError.value = taskArchivedMessage('另存本页内容'); return }
  const previous = taskSaveState.value.conflict
  if (!previous) return
  taskBusy.value = 'conflict-save'; taskError.value = ''; taskNotice.value = ''
  try {
    const outcome = await saver.saveOverConflict()
    if (outcome === 'saved') {
      taskNotice.value = '已基于平台第 ' + previous.serverRevision + ' 版另存本页内容，确认为平台第 ' + taskSaveState.value.confirmedRevision + ' 版；原服务器版本保留在历史中。'
      try { const page = await listPlatformTasks({ limit: 20 }); tasks.value = page.items; tasksNext.value = page.nextCursor ?? '' } catch { /* 保存结果已确认，列表稍后刷新即可。 */ }
    } else if (outcome === 'conflict') {
      taskError.value = '保存期间服务器版本再次变化，未覆盖新版本；本页内容仍保留，请重新核对修订号后再选择。'
    } else {
      taskError.value = taskArchived.value ? taskArchivedMessage('另存本页内容') : '另存失败，本页内容尚未同步到平台，仍保留在当前页面。请核对后重试。'
    }
  } finally { taskBusy.value = '' }
}

/**
 * 用途 切换对象或数据表时取消在途任务并清除上一页的临时建议，保留各自草稿。
 * 参数 kind 为切换范围，index 为目标下标，省略时创建新对象或表六。
 * 返回值 无，切换后立即保存选择。
 */
function selectPart(kind: 'object' | 'sheet', index?: number) {
  if (downloading.value) return
  if (taskArchived.value && index === undefined) { notice.value = taskArchivedMessage('新增对象或表六'); return }
  if (factConfirmHold.value || resourceRefreshHold.value) { notice.value = '事实确认、资源版本刷新或核对重试进行中，请先等待完成或重试核对，不会在此时切换/增删对象或表六。'; return }
  if (index === undefined && (kind === 'object' ? batch.value.objects : subject.value.sheets).length >= 100) {
    notice.value = '对象或表六已达 100 项上限，请分批填写。'
    return
  }
  cancelAll()
  checks.value = {}
  feedback.value = {}
  notice.value = ''
  if (kind === 'object') {
    if (index === undefined) batch.value.objects.push(newObject())
    batch.value.selected = index ?? batch.value.objects.length - 1
  } else {
    if (index === undefined) subject.value.sheets.push(newPage())
    subject.value.current = index ?? subject.value.sheets.length - 1
  }
  switchStep('filing_form')
  group.value = kind === 'object' ? '表二' : '表六'
  save()
}

/**
 * 用途 确认后只删除当前选中的对象或表六，并使剩余张次自动连续。
 * 参数 无。
 * 返回值 无，始终保留至少一份对象及一张可编辑的表六。
 */
function removePart() {
  const kind = removing.value
  if (!kind || downloading.value) return
  if (taskArchived.value) { removing.value = undefined; notice.value = taskArchivedMessage('移除对象或表六'); return }
  if (factConfirmHold.value || resourceRefreshHold.value) { removing.value = undefined; notice.value = '事实确认、资源版本刷新或核对重试进行中，暂不能移除对象或表六。'; return }
  const list = kind === 'object' ? batch.value.objects : subject.value.sheets
  const index = kind === 'object' ? batch.value.selected : subject.value.current
  if (list.length < 2) return
  try {
    guardDraft()
    checkpoint(owner.value, batch.value, kind === 'object' ? '移除对象前' : '移除表六前')
  } catch (reason) {
    removing.value = undefined
    notice.value = '未能保留原稿，取消移除。' + message(reason)
    return
  }
  // 删除表六会使索引指向不同数据，旧访谈草稿不得沿用到剩余或新建表六。
  if (kind === 'sheet') {
    delete subject.value.guidanceState; delete subject.value.guidanceRaw
    delete subject.value.correctionState; delete subject.value.correctionRaw
  }
  list.splice(index, 1)
  // 删除对象会让后续对象下标前移；已校验且随原对象移动的草稿同步对象下标，原始未知草稿保持不信任。
  if (kind === 'object') batch.value.objects.forEach((object, position) => {
    if (object.guidanceState) object.guidanceState = { ...object.guidanceState, objectIndex: position }
    if (object.correctionState) object.correctionState = { ...object.correctionState, objectIndex: position }
  })
  selectPart(kind, Math.min(index, list.length - 1))
}

/**
 * 用途 连续键入或粘贴完整地址时保持原始输入和光标位置，一次保存四个原件空。
 * 参数 text 为本次整栏输入。
 * 返回值 无，区划边界不明确时保留原文供校正。
 */
function inputAddress(text: string) {
  addressInput.value = text
  for (const [id, part] of Object.entries(addressParts(text))) edit(id, part, false)
  save()
}

/**
 * 用途 结束整栏编辑后展示原件分段，无法确定区划时展开校正。
 * 参数 无。
 * 返回值 无，四个子栏只做本地格式校验。
 */
function validateAddress() {
  if (addressInput.value === undefined) return
  addressOpen.value = !!addressInput.value.trim() && !values.value[addressID]
  addressInput.value = undefined
  for (const id of Object.keys(addressParts(''))) void validate(id)
}

/**
 * 用途 为旧草稿中现已取消 AI 的栏位提供人工复核出口，普通栏位仍须复查通过。
 * 参数 field 为日期、证明图片或单位地址子栏的指引。
 * 返回值 无，仅在填报人主动确认并且当前值校验通过后解除该条旧风险。
 */
async function confirmLegacy(field: Guide) {
  const id = field.fieldId
  const proof = proofIDs.includes(id)
  if (field.validatorRule.type !== 'date' && !id.startsWith('form_t1_03_') && !proof) return
  const target = batchPart(batch.value, id)
  if (!target.pending[id] || !values.value[id]?.trim()) return
  if (proof ? !proofData.test(values.value[id]!) : !await validate(id)) return
  if (target !== batchPart(batch.value, id)) return
  delete target.pending[id]
  if (located.value?.aiField === id) located.value.message = '已人工核实，请重新预检。'
  save()
}

/**
 * 用途 在本机读取证明，切换对象或取消适用条件时丢弃未处理完的图片。
 * 参数 id 为被选择的附件栏，file 为用户选中的本地图片。
 * 返回值 本次异步处理任务，失败保留原证明并提示。
 */
async function uploadProof(id: string, file: File) {
  if (inactive.value.has(id) || !proofIDs.includes(id) || !owner.value) return
  const signal = begin('proof')
  readingProof.value = id
  notice.value = ''
  try {
    const value = await prepareProof(file)
    if (!signal.aborted) edit(id, value)
  } catch (error) {
    if (!signal.aborted) notice.value = error instanceof DOMException ? '无法读取图片，请更换文件' : message(error)
  } finally {
    if (!signal.aborted) readingProof.value = ''
  }
}

/**
 * 用途 更新一空，移除已取消互联项的备注，并作废依赖旧内容或旧对象的反馈。
 * 参数 id 为字段标识，value 是编辑后的完整文本，persist 控制是否立即写入本机。
 * 返回值 无。
 */
function edit(id: string, value: string, persist = true) {
  if (inactive.value.has(id) || (values.value[id] ?? '') === value) return
  if (id === linksID && subject.value.wordDetails) {
    const details = subject.value.wordDetails
    const next = applicableDetails(details, guides.value, { [id]: value })
    if (Object.keys(details).length > Object.keys(next).length) {
      try {
        guardDraft()
        checkpoint(owner.value, batch.value, '取消网络互联选项前')
        subject.value.wordDetails = next
        notice.value = '已移除取消选项对应的互联备注，可从「草稿与资料」恢复操作前版本。'
      } catch (error) {
        notice.value = message(error)
        return
      }
    }
  }
  if (adoption.value?.id === id) adoption.value = undefined
  localReview.value = undefined
  if (reviewing.value) {
    jobs.get('assist')?.abort()
    reviewing.value = false
    assisting.value = ''
  }
  jobs.get(id)?.abort()
  batchPart(batch.value, id).values[id] = value
  if (readingProof.value && inactive.value.has(readingProof.value)) {
    jobs.get('proof')?.abort()
    readingProof.value = ''
  }
  refreshCheckState(pending.value, id, values.value)
  delete checks.value[id]
  const objectChanged = guideIndex.value.get(id)?.fact === 'object'
  const conditionalChange = guides.value.some(field =>
    field.showWhen?.fieldId === id || field.showWhen?.fallback?.includes(id))
  if (located.value) {
    const risk = located.value.aiField && pending.value[located.value.aiField]
    located.value.message = risk ? checkMessage(risk) : ''
  }
  for (const field of guides.value) {
    if (inactive.value.has(field.fieldId)) {
      jobs.get(field.fieldId)?.abort()
      delete checks.value[field.fieldId]
      delete keywords.value[field.fieldId]
      delete omitted.value[field.fieldId]
    }
    if (!inactive.value.has(field.fieldId) && feedback.value[field.fieldId]?.action !== 'check' &&
        field.fieldId !== id && !field.contextFields?.includes(id) &&
        !((objectChanged || conditionalChange) && field.contextFields?.length)) continue
    delete feedback.value[field.fieldId]
    if (assisting.value === field.fieldId) {
      jobs.get('assist')?.abort()
      assisting.value = ''
    }
  }
  if (persist) save()
}

/**
 * 用途 失焦或选择后只运行本空的本地校验。
 * 参数 id 为需要校验的字段标识。
 * 返回值 当前响应是否校验通过，取消、失败或过期返回假。
 */
async function validate(id: string) {
  if (inactive.value.has(id)) return false
  const signal = begin(id)
  try {
    const result = await assistantRequest('validate', { fieldId: id, value: values.value[id] ?? '' }, signal)
    if (signal.aborted || result.fieldId !== id) return false
    checks.value[id] = result
    return result.valid === true
  } catch (error) {
    if (!signal.aborted && !isAbort(error)) {
      checks.value[id] = { fieldId: id, valid: false, errors: [message(error)], warnings: [] }
    }
  }
  return false
}

/**
 * 用途 定位当前指引，窄屏布局下滚动至随身面板。
 * 参数 id 为用户指定的字段。
 * 返回值 无。
 */
function inspect(id: string) {
  active.value = id
  guideArea.value?.firstElementChild?.scrollTo({ top: 0 })
  if (window.matchMedia('(max-width: 960px)').matches) {
    guideArea.value?.scrollIntoView({ block: 'start' })
  }
}

/**
 * 用途 将范例或模型建议应用到当前空，并触发单空复检。
 * 参数 value 是待写文本，candidate 是本次回执（范例省略），confirmed 表示已确认事实。
 * 返回值 无。
 */
function apply(value: string, candidate?: Advice, confirmed = false) {
  const id = current.value?.fieldId
  if (!id || inactive.value.has(id) || proofIDs.includes(id)) return
  const before = values.value[id] ?? ''
  if (before === value) return
  if (candidate) {
    const guide = current.value!
    const allowed = relatedFields(guide, guideIndex.value, values.value, objectConflict.value, inactive.value)
    const changed = candidate.sources.some(source => !allowed.items.some(
      item => item.id === source.fieldId && item.value === source.value))
    if (taskArchived.value || assisting.value || factConfirmHold.value || resourceRefreshHold.value ||
        changed || candidate !== feedback.value[id] || candidate.original !== before ||
        !proposalAllowed(guide, candidate, value, confirmed)) {
      notice.value = '本栏或建议已变化，请重新核对。'
      return
    }
    try {
      if (!owner.value || unreadable.value) throw new Error('请先备份并恢复当前草稿。')
      guardDraft()
      checkpoint(owner.value, batch.value, '采纳前 · ' + current.value!.section)
    } catch (reason) {
      notice.value = '未能保留原稿，取消采纳。' + message(reason)
      return
    }
  }
  edit(id, value)
  if (candidate) {
    adoption.value = { id, before, after: value }
    notice.value = '已填入，可在填写指引撤销本栏采纳，或从草稿版本恢复。' +
      (pending.value[id] ? '请再次核对本栏内容。' : '')
  }
  void validate(id)
  formArea.value?.querySelector('.selected')?.scrollIntoView({ block: 'nearest' })
}

/**
 * 用途 撤回最近一次单栏采纳，保留其他字段的后续修改与未解决风险。
 * 参数 无。
 * 返回值 无，若当前栏目已改变或重新核对，则不再覆写。
 */
function undoAdoption() {
  const last = adoption.value
  if (!last || current.value?.fieldId !== last.id || inactive.value.has(last.id) ||
      values.value[last.id] !== last.after || assisting.value) return
  edit(last.id, last.before)
  notice.value = '已恢复本栏原文，其他栏位保持不变。'
  void validate(last.id)
}

/**
 * 用途 使用同一份导出预检核对本栏，先定位确定的问题，缺少补充事实的选框仅做规则核对。
 * 参数 id 为当前目标，hasFacts 表示有关键词或勾选事实，signal 为本次请求的取消信号。
 * 返回值 是否继续单空模型核对，已收起、已改动或存在本栏问题时为假。
 */
async function reviewField(id: string, hasFacts: boolean, signal: AbortSignal) {
  let target: PlatformCheckTarget
  try { target = await platformCheckTarget() } catch (error) {
    if (signal.aborted) return false
    throw new Error(checkErrorMessage(error, '本栏规则预检'))
  }
  if (signal.aborted) return false
  try {
    const raw = await requestTaskPreflight(target.taskId, {
      expectedRevision: target.revision, objectIndex: target.objectIndex,
    }, signal)
    const validated = validateTaskPreflight(raw, target, guideIndex.value, target.extraSheets)
    if (signal.aborted || inactive.value.has(id)) return false
    const snapshot = pages.value
    const report = { checkedCount: validated.report.checkedCount, issues: [...validated.report.issues] }
    // 证明图缺失是当前本页可确定的本地提示，附加在已校验的平台报告副本上，不写回归档报告。
    for (const fieldId of proofIDs) {
      const value = snapshot[0]!.values[fieldId]
      if (value?.trim() && !proofData.test(value)) report.issues.push({
        fieldId, code: 'warning', message: '草稿中只有旧文件名或无效图片，请重新上传证明。导出草稿时本栏将留空。',
      })
    }
    const sheet = snapshot.findIndex(page => page.slot === subject.value.current)
    const issues = fieldIssues(id, guides.value, inactive.value, report.issues, sheet)
    const selection = guideIndex.value.get(id)?.validatorRule.options?.length
    if (issues.length || (selection && !hasFacts && !pending.value[id])) {
      localReview.value = { id, issues }
      return false
    }
    return true
  } catch (error) {
    if (signal.aborted || isAbort(error)) return false
    throw new Error(checkErrorMessage(error, '本栏规则预检'))
  }
}

/**
 * 用途 仅取本次内网预检中属于目标栏的提示，避免把未执行的模型核对记为已通过。
 * 参数 fieldId 为目标栏位标识。
 * 返回值 当前本栏提示，状态已变化时为空。
 */
function currentRuleReview(fieldId: string) {
  return localReview.value?.id === fieldId ? localReview.value.issues : undefined
}

/**
 * 用途 响应生成或检查操作，仅将本空和预览勾选的事实用于模型分析。
 * 参数 fieldId 为点击所在字段，action 为生成或检查，contextValues 为本次关联项。
 * 返回值 模型请求任务，结果只归属于原字段。
 */
async function assist(fieldId: string, action: 'generate' | 'check', contextValues?: Values) {
  if (proofIDs.includes(fieldId) || inactive.value.has(fieldId) || !owner.value || assisting.value ||
      (action === 'check' && !values.value[fieldId]?.trim())) return
  active.value = fieldId
  const prior = pending.value[fieldId]
  if (action === 'check' && prior && (prior.sourceSheet && prior.sourceSheet !== dataSheet.value.values ||
      prior.sources?.some(id => !contextValues?.[id]))) {
    const sheet = subject.value.sheets.findIndex(s => s.values === prior.sourceSheet)
    const names = prior.sources?.map(id => guideIndex.value.get(id)?.section ?? id).join('、')
    notice.value = '原问题需按原范围复查，请核对并关联' + (names || '原始资料') +
      (prior.sourceSheet ? (sheet < 0 ? '。原表六已删除，请从历史版本恢复。' : '，切换至表六第 ' + (sheet + 1) + ' 张。') : '。')
    return
  }
  const body = {
    fieldId, action, contextValues,
    currentText: values.value[fieldId] ?? '',
    userKeywords: keywords.value[fieldId] ?? '',
  }
  const signal = begin('assist')
  reviewing.value = action === 'check'
  localReview.value = undefined
  notice.value = ''
  assisting.value = fieldId
  delete feedback.value[fieldId]
  try {
    const sources = Object.entries(contextValues ?? {}).map(([id, value]) => ({
      fieldId: id, section: guideIndex.value.get(id)?.section ?? id, value,
    }))
    if (action === 'check') {
      const hasFacts = !!body.userKeywords.trim() || !!Object.keys(contextValues ?? {}).length
      const proceed = await reviewField(fieldId, hasFacts, signal)
      if (signal.aborted) return
      if (!proceed) {
        const review = currentRuleReview(fieldId)
        if (review?.length && guideIndex.value.get(fieldId)?.validatorRule.type === 'text') {
          feedback.value[fieldId] = {
            fieldId, action, sources, original: body.currentText, keywords: '', pass: false,
            missingElements: review.map(item => item.message), suggestionText: '',
            basisNote: '本次内网预检发现本栏问题，未调用 AI。请先处理提示并重新核对。',
          }
          await nextTick(() => inspect(fieldId))
        }
        return
      }
    }
    delete keywords.value[fieldId]
    const result = await assistantRequest('assist', body, signal, true)
    if (signal.aborted) return
    if (result.fieldId !== fieldId) throw new Error('建议与当前填写空不符，已忽略')
    if (typeof result.pass !== 'boolean' || !Array.isArray(result.missingElements) ||
        typeof result.suggestionText !== 'string' || typeof result.basisNote !== 'string') {
      throw new Error('本栏建议不完整，请重新核对。')
    }
    const sourcesUsed = Object.keys(contextValues ?? {})
    const target = batchPart(batch.value, fieldId)
    if (action === 'check' && adoption.value?.id === fieldId) adoption.value = undefined
    if (recordCheck(target.pending, action, result, sourcesUsed, values.value, dataSheet.value.values)) {
      save()
      if (located.value?.aiField === fieldId) {
        located.value.message = pending.value[fieldId]?.message ?? '本栏复查已通过，请重新预检。'
      }
    }
    feedback.value[fieldId] = {
      ...result, action, sources, original: body.currentText, keywords: body.userKeywords,
    }
    if (current.value?.fieldId === fieldId) await nextTick(() => inspect(fieldId))
  } catch (error) {
    if (!signal.aborted) notice.value = message(error)
  } finally {
    if (!signal.aborted) {
      assisting.value = ''
      reviewing.value = false
    }
  }
}

/**
 * 用途 关闭预检并跨文档、跨章节定位，即使目标条件未触发也允许查看。
 * 参数 id 为点击的填写空，issue 是本次预检发现的问题。
 * 返回值 等待表单刷新后进行键盘聚焦与滚动的任务。
 */
async function locate(id: string, issue: PreflightIssue) {
  const field = guideIndex.value.get(id)
  if (!field) return
  preflightOpen.value = false
  const slot = pages.value[issue.sheetIndex ?? 0]?.slot
  if (slot !== undefined && slot !== subject.value.current &&
      (id.startsWith('form_t6_') || issue.relatedFieldIds?.some(peer => peer.startsWith('form_t6_')))) {
    selectPart('sheet', slot)
  }
  if (field.cellId === addressID) addressOpen.value = true
  switchStep(field.docType)
  group.value = groupName(field)
  located.value = {
    id, message: id === issue.fieldId ? issue.message :
      '关联问题在「' + guideIndex.value.get(issue.fieldId)?.section + '」中。' + issue.message,
    aiField: issue.code === 'ai' ? issue.fieldId : undefined,
  }
  active.value = id
  await nextTick()
  const input = document.getElementById(id)
  if (!input || !formArea.value?.contains(input)) return
  const entry = input.closest('.entry')
  const checked = entry?.querySelector<HTMLInputElement>('.choices input:checked')
  const target = checked ?? input
  target.focus({ preventScroll: true })
  entry?.scrollIntoView({ block: 'start' })
  guideArea.value?.firstElementChild?.scrollTo({ top: 0 })
}

/**
 * 用途 其他标签页切换登录身份时，清除旧页面并重新经过路由会话校验。
 * 参数 event 为同源存储变更事件。
 * 返回值 无。
 */
function changed(event: StorageEvent) {
  const key = protectionKey() || owner.value
  if ((event.key === key || event.key === null) && event.newValue !== saved) {
    changedElsewhere.value = true
    if (activeTask.value) taskError.value = '其他页面已更新本任务的本机保护副本，自动同步已暂停；请先备份本页并核对平台状态。'
    else draftStatus.value = '其他页面已更新草稿，暂停自动保存。请在「草稿与资料」备份本页后刷新。'
  }
  if (event.key === sessionChangeKey) {
    releaseConfirmedProtection(taskSaveState.value)
    cancelAll()
    batch.value = newBatch()
    window.location.reload()
  }
  if (event.key === null || (event.key && event.key.startsWith(owner.value + '.platform-backup.'))) refreshLocalProtectionCount()
}

watch(owner, (_next, previous) => {
  if (previous) releaseConfirmedProtection(taskSaveState.value, previous)
  void load()
}, { immediate: true, flush: 'sync' })
onMounted(() => window.addEventListener('storage', changed))
onScopeDispose(() => {
  releaseConfirmedProtection(taskSaveState.value)
  cancelAll()
  factController.dispose()
  resourceController.dispose()
  unarchiveController.dispose()
  saver.dispose()
  window.removeEventListener('storage', changed)
})
</script>

<template>
  <section class="assistant" aria-labelledby="assistant-title">
    <header class="v2-page-head">
      <div>
        <h1 id="assistant-title">智能备案填报助手</h1>
        <p role="status">{{ platformStatus }}</p>
      </div>
      <div v-if="guides.length" class="actions">
        <button class="button neutral" type="button" @click="openTaskPanel">
          平台任务{{ activeTask ? ' · 第' + activeTask.currentRevision + '版' : platformUnavailable ? '（未连接）' : '' }}
        </button>
        <button class="button neutral" type="button" :disabled="taskArchived || unreadable || taskSaveState.phase === 'saving' || factConfirmHold || resourceRefreshHold" @click="saveDraftNow">
          <Save :size="15" />{{ taskSaveState.phase === 'saving' ? '保存中…' : activeTask ? '保存到平台' : '暂存本机' }}
        </button>
        <button class="button neutral" type="button" :disabled="taskArchived" @click="clearOpen = true">
          <Trash2 :size="15" />{{ activeTask ? '清空工作副本' : '清空本机草稿' }}
        </button>
        <button class="button primary" type="button" :disabled="taskArchived || downloading || !!assisting || !!readingProof || factConfirmHold || resourceRefreshHold" @click="preflightOpen = true">
          <Download :size="16" />{{ downloading ? '正在导出…' : readingProof ? '正在处理图片…' : assisting ? '等待核对完成…' : '导出标准 Word 材料包' }}
        </button>
      </div>
    </header>

    <section v-if="activeTask || localProtectionCount > 0 || protectionMessage" class="protection-banner" aria-label="本机明文离页保护副本">
      <div>
        <strong>{{ PROTECTION_PLAINTEXT_NOTICE }}</strong>
        <p v-if="localProtectionCount > 0">当前账号在此浏览器留有 {{ localProtectionCount }} 份平台任务离页保护副本，未加密保存。清除仅删除本机这些明文副本，不会删除平台已确认任务、版本历史、旧版本机草稿或资料库。</p>
        <p v-else>当前没有留存平台任务离页保护副本。编辑时为离页恢复可能临时生成明文副本，平台确认保存且当前无未保存修改后会自动清理；保存中、失败或冲突时会保留以保护恢复。</p>
        <p v-if="localProtectionError" class="protection-error" role="status">{{ localProtectionError }}</p>
        <p v-if="protectionMessage" class="protection-result" role="status">{{ protectionMessage }}</p>
      </div>
      <button v-if="localProtectionCount > 0" type="button" class="button neutral" @click="requestProtectionClear">清除本机保护副本…</button>
    </section>

    <section v-if="taskArchived" class="task-alert archive-banner" role="status" aria-labelledby="task-archive-title">
      <div>
        <strong id="task-archive-title">任务已归档 · 当前内容与历史只读</strong>
        <p>归档时间：{{ taskTime(activeTask?.archivedAt) }}。归档任务仍可查看当前内容、版本历史和已有只读检查结果，但不能保存本页修改、恢复历史版本、清空工作副本、采纳/撤销导入、确认事实、刷新资源版本或发起新的预检、导出、深度自查及送审清单冻结。</p>
        <p>仅拥有者可在归档后 30 天恢复窗口内恢复任务；过期会明确拒绝且不删除任何数据。归档/恢复本身不改字段内容、修订或资源版本。恢复后可继续编辑保存。{{ taskSaveState.phase === 'error' ? ' 本页仍保留归档前未保存的修改，恢复后可重试原保存。' : '' }}</p>
      </div>
      <div class="task-alert-actions"><button type="button" class="button primary" :disabled="!!taskBusy" @click="openTaskPanel">前往任务面板恢复</button></div>
    </section>
    <section v-if="activeTask && taskSaveState.phase === 'conflict' && taskSaveState.conflict"
      class="task-alert conflict-alert" role="alert" aria-labelledby="task-conflict-title">
      <div>
        <strong id="task-conflict-title">版本冲突：未自动覆盖服务器内容</strong>
        <p>平台当前为<strong>第 {{ taskSaveState.conflict.serverRevision }} 版</strong>，更新于 {{ taskTime(taskSaveState.conflict.serverUpdatedAt) }}；
          本页尝试保存时预期第 {{ taskSaveState.conflict.expectedRevision }} 版。
          本页尚未同步的修改：{{ taskSaveState.conflict.localSummary.text }}。</p>
        <p>可舍弃本页未保存修改并重新载入平台版本；或保留本页全部内容，基于服务器第 {{ taskSaveState.conflict.serverRevision }} 版另存为下一新版本（服务器现有版本保留在历史中）。</p>
        <p v-if="taskSaveState.errorUnknown" role="status">上次保存结果未能确认，仍保留相同操作号；核对后再重试，不会直接覆盖。</p>
      </div>
      <div class="task-alert-actions">
        <button type="button" class="button neutral" :disabled="!!taskBusy" @click="reloadAfterConflict">
          {{ taskBusy === 'reload' ? '正在重新载入…' : '重新载入平台版本（舍弃本页修改）' }}
        </button>
        <button type="button" class="button primary" :disabled="!!taskBusy" @click="keepLocalOverConflict">
          {{ taskBusy === 'conflict-save' ? '正在另存…' : '基于最新版另存我的内容（第 ' + taskSaveState.conflict.serverRevision + ' 版 → 下一版）' }}
        </button>
      </div>
    </section>
    <section v-else-if="activeTask && taskSaveState.phase === 'error'" class="task-alert error-alert" role="alert" aria-labelledby="task-save-error-title">
      <div>
        <strong id="task-save-error-title">{{ taskSaveState.error.startsWith('已恢复本机') ? '尚未同步的本机修改已恢复' : '保存失败：内容尚未保存到平台' }}</strong>
        <p v-if="localProtectionCount > 0">{{ taskSaveState.error }} 当前修改保留在本页和本机明文离页保护副本中，平台最后确认版本仍是第 {{ taskSaveState.confirmedRevision }} 版。</p>
        <p v-else>{{ taskSaveState.error }} 当前修改仅保留在本页内存中，本机保护副本已清除或未写入；离开、刷新可能丢失。清除不等于已保存，平台最后确认版本仍是第 {{ taskSaveState.confirmedRevision }} 版。</p>
        <p v-if="taskSaveState.errorUnknown">保存请求可能已经到达平台；重试会沿用同一操作号核对结果，不会重复写入。</p>
      </div>
      <div class="task-alert-actions">
        <button type="button" class="button primary" :disabled="!!taskBusy || !!assisting || downloading" @click="saveDraftNow">
          重试保存到平台
        </button>
      </div>
    </section>
    <p v-if="taskError && !taskPanelOpen && !resourceRefreshState.error" class="task-inline-error" role="alert">{{ taskError }}</p>
    <section v-if="factConfirmState.error" class="task-alert fact-confirm-alert" role="alert" aria-labelledby="fact-confirm-error-title">
      <div>
        <strong id="fact-confirm-error-title">{{ factConfirmState.pendingKind === 'confirm' ? '事实确认结果待核对' : factConfirmState.pendingKind === 'reload' ? '平台已确认但最新详情尚未载入' : '事实确认未完成' }}</strong>
        <p>{{ factConfirmState.error }}</p>
        <p v-if="factConfirmState.pendingKind === 'confirm'">本页编辑仍保留；核对重试会沿用原操作号与完全相同的事实键、值和对象，不自动重复提交，也不提前改写其他栏。</p>
        <p v-if="factConfirmState.pendingKind === 'reload' && factConfirmState.receipt">已收到平台第 {{ factConfirmState.receipt.revision }} 版回执；重试只读取最新任务，不会再次确认提交。</p>
      </div>
      <div class="task-alert-actions">
        <button v-if="factConfirmState.pendingKind" type="button" class="button primary" :disabled="factConfirmState.busy || !!assisting || downloading" @click="retryFactConfirm">
          {{ factConfirmState.pendingKind === 'confirm' ? '重试核对事实确认结果（沿用原操作号）' : '重试读取最新任务（不重复提交）' }}
        </button>
      </div>
    </section>
    <section v-if="resourceRefreshInfo && !taskPanelOpen" class="task-alert resource-refresh-result" role="status" aria-labelledby="resource-refresh-result-title">
      <div>
        <strong id="resource-refresh-result-title">{{ resourceRefreshInfo.changed ? '任务资源版本已刷新 · 字段内容未改' : '任务资源版本已是最新 · 未新增修订' }}</strong>
        <p v-if="resourceRefreshInfo.changed">平台第 {{ resourceRefreshInfo.oldRevision }} 版（{{ resourceRefreshInfo.oldVersion }}）→ 第 {{ resourceRefreshInfo.newRevision }} 版（{{ resourceRefreshInfo.newVersion }}），并已重新读取平台任务详情。旧检查、旧导出归档和旧深度自查结果仍属于刷新前的旧版本，不会重标为当前；请基于新版本重新预检或自查。</p>
        <p v-else>当前任务第 {{ resourceRefreshInfo.newRevision }} 版已使用助手最新资源版本 {{ resourceRefreshInfo.newVersion }}；未新增修订、未改字段，不虚报新版本。旧检查或旧自查归档保持原始版本。</p>
        <p>本入口未自动修改任何字段内容，也未清除旧结论或风险提示。{{ resourceRefreshInfo.retainedEdits ? '刷新期间的本地新编辑已保留在本页并继续保存。' : '' }}<template v-if="resourceRefreshInfo.loadedRevision > resourceRefreshInfo.newRevision"> 平台已另有更新，本页按最新详情重新读取第 {{ resourceRefreshInfo.loadedRevision }} 版任务。</template></p>
      </div>
    </section>
    <section v-if="resourceRefreshState.error && !taskPanelOpen" class="task-alert resource-refresh-alert" role="alert" aria-labelledby="resource-refresh-error-title">
      <div>
        <strong id="resource-refresh-error-title">{{ resourceRefreshState.pendingKind === 'refresh' ? '刷新资源版本结果待核对' : resourceRefreshState.pendingKind === 'reload' ? '刷新已回执但最新详情尚未载入' : '刷新资源版本未完成' }}</strong>
        <p>{{ resourceRefreshState.error }}</p>
        <p v-if="resourceRefreshState.pendingKind === 'refresh'">原操作号与 expectedRevision 已保留，当前页内容不变；请手动重试核对，不会自动重试、换号或修改字段。</p>
        <p v-if="resourceRefreshState.pendingKind === 'reload' && resourceRefreshState.receipt">重试只读取最新任务详情，不会再次提交刷新，也不会自动修改字段。</p>
      </div>
      <div v-if="resourceRefreshState.pendingKind" class="task-alert-actions">
        <button type="button" class="button primary" :disabled="resourceRefreshState.busy || !!assisting || downloading" @click="retryResourceRefresh">
          {{ resourceRefreshState.pendingKind === 'refresh' ? '重试刷新资源版本（沿用原操作号）' : '重试读取最新任务（不重复提交）' }}
        </button>
      </div>
    </section>
    <p v-if="taskNotice && !taskPanelOpen && !resourceRefreshInfo" class="task-inline-notice" role="status">{{ taskNotice }}</p>
    <div v-if="lastPlatformExport" class="platform-archive-notice" :class="{ incomplete: !lastPlatformExport.complete }">
      <template v-if="lastPlatformExport.checkId">
        最近平台导出归档编号 <code>{{ lastPlatformExport.checkId }}</code>
        <template v-if="lastPlatformExport.revision !== null"> · 第 {{ lastPlatformExport.revision }} 版</template>
        <template v-if="lastPlatformExport.objectIndex !== null"> · 对象序号 {{ lastPlatformExport.objectIndex }}</template>。
        {{ lastPlatformExport.complete ? '归档响应头齐全。' : '响应头不完整：' + lastPlatformExport.warnings.join('；') + '。不能视为完整归档回执。' }}
        <ExportArchiveDownload v-if="activeTask" :task-id="activeTask.id" :check-id="lastPlatformExport.checkId" label="下载已归档导出件" />
      </template>
      <template v-else>最近一次平台导出已发起下载，但响应缺少 X-Filing-Check-Id，未取得归档编号，不能显示为归档成功。</template>
    </div>

    <AsyncState :loading="loading" :error="failure" @retry="load">
      <nav class="suite" aria-label="填报工具">
        <div v-for="(links,i) in shortcuts" :key="i">
          <button v-for="name in links" :key="name" type="button" :disabled="!!assisting || downloading || !!readingProof"
            @click="openTool(name)">{{ panels[name] }}</button>
        </div>
      </nav>
      <div class="batch-row">
        <label>当前定级对象
          <select aria-label="当前定级对象" :value="batch.selected" :disabled="downloading"
            @change="selectPart('object', Number(($event.target as HTMLSelectElement).value))">
            <option v-for="(item, i) in batch.objects" :key="i" :value="i">
              {{ i + 1 }} · {{ item.values.form_t2_01_system_name || item.values.report_title_name || '未命名对象' }}
            </option>
          </select>
        </label>
        <button type="button" class="text-action" :disabled="downloading || taskArchived" @click="selectPart('object')">＋ 添加对象</button>
        <button v-if="batch.objects.length > 1" type="button" class="text-action" :disabled="downloading || taskArchived"
          @click="removing = 'object'">移除当前对象</button>
        <small>本批共享封面和表一，导出仅包含当前对象及其表六。</small>
        <small v-if="subject.wordDetails?.form_layout">
          {{ Number(pages[0]?.values.form_t2_total) > 1
            ? '本批有多个已填对象，原件版式已保留，备案表采用 2025 模板及本批张次。'
            : '原件版式匹配时沿用其印刷张次，请核对是否另有续表。' }}
        </small>
      </div>
      <details v-if="subject.wordDetails && Object.keys(subject.wordDetails).length" class="word-details">
        <summary>当前对象的 Word 附加内容 · {{ Object.keys(subject.wordDetails).length }} 项 · 查看或移除</summary>
        <p>仅随当前对象预览或导出，不送至 AI、证明识别或预检。取消网络互联选项会移除对应备注。</p>
        <section v-for="(value, id) in subject.wordDetails" :key="id">
          <div>
            <strong>{{ wordTitle(id, guides) }}</strong>
            <button type="button" class="text-action" :aria-label="'移除' + wordTitle(id, guides)"
              :disabled="downloading || !!assisting || !!readingProof" @click="removeDetail(id)">移除</button>
          </div>
          <WordDetailValue :id="id" :value="value" />
        </section>
      </details>
      <ProactivePanel v-if="proactiveTarget" ref="proactivePanel"
        :key="[owner, proactiveTarget.taskId, proactiveTarget.resourceVersion, batch.selected, subject.current].join(':')"
        :guides="guideIndex" :pages="pages" :values="values" :target="proactiveTarget"
        :object-count="batch.objects.length" :blocked="proactiveBlocked"
        :field-id="current && !inactive.has(current.fieldId) ? current.fieldId : undefined"
        @locate="locate" @read="readTopic" @confirm="confirmRepair" />
      <nav class="v2-tabs" aria-label="材料步骤">
        <button v-for="doc in documents" :key="doc.type" type="button"
          class="v2-tab" :class="{ active: doc.type === step }" :aria-pressed="doc.type === step"
          @click="switchStep(doc.type)">
          <component :is="doc.icon" :size="16" />{{ doc.label }}
          <small>{{ guides.filter(f => f.docType === doc.type).length }} 项</small>
        </button>
        <button type="button" class="v2-tab" :disabled="!!assisting || downloading || !!readingProof"
          @click="openTool('preview')"><FileText :size="16" />第三步 · 材料预览</button>
      </nav>
      <div class="selection">
        <nav class="groups" aria-label="填写章节">
          <button v-for="name in groups" :key="name" type="button" :aria-pressed="!filter && group === name"
            @click="filter = ''; group = name; active = ''">{{ name }}</button>
        </nav>
        <label class="toggle-all"><input v-model="showAll" type="checkbox">显示全部条件项</label>
        <input v-model="filter" type="search" aria-label="查找字段或选项" placeholder="查找字段或选项">
      </div>
      <div v-if="notice" role="status" class="notice">
        <span>{{ notice }}</span><button type="button" aria-label="关闭通知" @click="notice = ''">×</button>
      </div>
      <div v-if="current" class="columns">
        <section ref="formArea" class="panel sheet" aria-label="填写材料">
          <header>
            <strong>{{ filter.trim() ? '匹配结果' : group }} · {{ visible.length }} 项</strong>
            <small v-if="sheetNumber" class="numbering">{{ sheetNumber }}</small>
            <span>本份已填 {{ filled }} / {{ applicable.length }}</span>
            <progress :value="filled" :max="applicable.length" aria-label="已填进度" />
          </header>
          <div v-if="group === '表六' && !filter.trim()" class="batch-row sheet-bar">
            <label>数据类别
              <select aria-label="当前表六" :value="subject.current" :disabled="downloading"
                @change="selectPart('sheet', Number(($event.target as HTMLSelectElement).value))">
                <option v-for="(part, i) in subject.sheets" :key="i" :value="i">
                  {{ i + 1 }} · {{ part.values.form_t6_01_name || part.values.form_t6_03_category || '未填数据名称' }}
                </option>
              </select>
            </label>
            <button type="button" class="text-action" :disabled="downloading || taskArchived || subject.sheets.length >= 100"
              @click="selectPart('sheet')">＋ 添加表六</button>
            <button v-if="subject.sheets.length > 1" type="button" class="text-action"
              :disabled="downloading || taskArchived" @click="removing = 'sheet'">移除当前表六</button>
            <small>每类数据填写一张，每个对象最多 100 张，空白预留表不计入张数。</small>
          </div>
          <div v-for="cell in cells" :key="cell.key" :class="{ combined: cell.combined,
            address: cell.key === addressID }" :role="cell.combined ? 'group' : undefined"
            :aria-label="cell.combined ? cell.label : undefined">
            <div v-if="cell.combined" class="cell-heading">
              <strong>{{ cell.label }}</strong>
              <button v-if="cell.key === addressID" type="button" class="text-action"
                :aria-expanded="addressOpen" @click="addressOpen = !addressOpen">
                {{ addressOpen ? '收起分项' : '分项核对' }}
              </button>
            </div>
            <div v-if="cell.key === addressID && cell.combined" class="whole-address">
              <input type="text" aria-label="单位完整地址" aria-required="true" :disabled="taskArchived" :value="addressText"
                autocomplete="off" placeholder="例如 浙江省杭州市西湖区示例路18号2幢"
                @focus="active = addressID" @input="inputAddress(($event.target as HTMLInputElement).value)"
                @blur="validateAddress">
              <small>一次填写完整地址，或用 / 分隔省、市、区县和详细地址。请核对分段。</small>
            </div>
            <FilingField v-for="field in cell.items" :key="field.fieldId + '-' + batch.selected"
              v-show="cell.key !== addressID || !cell.combined || addressOpen || !!pending[field.fieldId]"
              :compact="cell.combined" :group-label="cell.label" :guide="field"
              :selected="current.fieldId === field.fieldId" :value="values[field.fieldId] ?? ''"
              :validation="checks[field.fieldId]" :busy="taskArchived || !!assisting || !!readingProof || downloading || factConfirmHold || resourceRefreshHold"
              @proof="uploadProof(field.fieldId, $event)"
              @focus="active = field.fieldId" @inspect="inspect(field.fieldId)"
              @edit="edit(field.fieldId, $event)" @validate="validate(field.fieldId)"
              :related="relatedFields(field, guideIndex, values, objectConflict, inactive)"
              :reuse="reuseOptions(field, guideIndex, values, objectConflict)"
              :inactive="inactive.has(field.fieldId) || taskArchived"
              v-model:omitted="omitted[field.fieldId]" v-model:keywords="keywords[field.fieldId]"
              @update:omitted="delete feedback[field.fieldId]"
              @update:keywords="delete feedback[field.fieldId]"
              @assist="(action, contextValues) => assist(field.fieldId, action, contextValues)"
              @confirm-fact="confirmFact(field)">
              <div v-if="located?.id === field.fieldId && !inactive.has(field.fieldId)" class="review-return">
                <span>{{ located.message || '填写已变动，请重新预检。' }}</span>
                <button type="button" class="text-action" :disabled="downloading || !!assisting || !!readingProof"
                  @click="preflightOpen = true">重新预检</button>
              </div>
              <div v-if="localReview?.id === field.fieldId" class="rule-review" role="status">
                <template v-if="localReview.issues.length">
                  <strong>本栏有 {{ localReview.issues.length }} 处待核对，点击定位。未调用 AI。</strong>
                  <button v-for="(issue, i) in localReview.issues" :key="i" type="button"
                    class="text-action" @click.stop="locate(issue.fieldId, issue)">
                    {{ guideIndex.get(issue.fieldId)?.section }} · {{ issue.message }} →
                  </button>
                </template>
                <span v-else>本栏规则核对通过，已检查选项和适用的关联栏。未调用 AI，请核实实际情况。</span>
              </div>
              <p v-if="!inactive.has(field.fieldId) && pending[field.fieldId] &&
                (located?.id !== field.fieldId || located.aiField !== field.fieldId)"
                class="warning-message">{{ checkMessage(pending[field.fieldId]) }}</p>
              <button v-if="!taskArchived && feedback[field.fieldId] && fieldProposal(field, feedback[field.fieldId]!)"
                type="button" class="text-action" @click="inspect(field.fieldId)">查看本栏建议与采纳选项</button>
              <button v-if="pending[field.fieldId] && (field.validatorRule.type === 'date' ||
                field.fieldId.startsWith('form_t1_03_') || proofIDs.includes(field.fieldId))" type="button" class="text-action"
                :disabled="!values[field.fieldId]?.trim() ||
                  (proofIDs.includes(field.fieldId) && !proofData.test(values[field.fieldId]!))" @click="confirmLegacy(field)">
                已对照原始材料核实本栏，复核旧提示
              </button>
              <details v-if="retained.has(field.fieldId)" class="retained">
                <summary>当前{{ values[field.fieldId]?.trim() ?
                  '已选「' + optionValues(field.validatorRule, values[field.fieldId]!).join('、') + '」' : '未选择' }}，
                  {{ retained.get(field.fieldId)?.length }} 项旧内容仅保留在草稿，本次不会导出。</summary>
                <p v-for="item in retained.get(field.fieldId)" :key="item.fieldId">
                  {{ item.section }} · {{ proofIDs.includes(item.fieldId) ? '已保留附件信息' : values[item.fieldId] }}
                </p>
                <p>重新选择对应选项即可恢复填写和核对。</p>
              </details>
            </FilingField>
          </div>
          <footer v-if="!filter.trim()">
            <button v-if="groups.indexOf(group) > 0" type="button" class="text-action"
              @click="move(-1)">上一节</button>
            <button v-if="groups.indexOf(group) < groups.length - 1 || step === 'filing_form'"
              type="button" class="text-action" @click="move(1)">
              {{ groups.indexOf(group) < groups.length - 1 ? '下一节' : '填写定级报告' }} →
            </button>
          </footer>
        </section>
        <div ref="guideArea" class="guide-area">
          <FieldGuidePanel v-if="currentGuide" :key="current.fieldId" :guide="currentGuide" :busy="assisting === current.fieldId"
            :can-undo="!assisting && adoption?.id === current.fieldId" @undo="undoAdoption"
            :inactive="inactive.has(current.fieldId)" :result="feedback[current.fieldId]" @apply="apply" />
        </div>
      </div>
      <p v-else-if="!filter.trim() && group === '表五'" class="panel empty">
        表五适用于第三级及以上的定级对象。请先核对表三等级。已填内容仅保留在草稿，本次不会导出。
        <button type="button" class="text-action" @click="showAll = true">查看已收起栏位</button>
      </p>
      <p v-else class="panel empty">未找到匹配的填写空，请尝试其他字段名或选项编号。</p>
    </AsyncState>

    <V2RouteDialog v-if="tool" :key="tool" :label="panels[tool]" :width="tool === 'knowledge' ? 720 : 1080"
      :class="{ 'composition-dialog': tool === 'selfcheck' || tool === 'draft_set' }" @close="closeToolDialog">
      <KnowledgePanel v-if="tool === 'knowledge'" :topic="recommendation"
        :field-id="topicField ?? current?.fieldId"
        :section="topicField ? guideIndex.get(topicField)?.section : current?.section" />
      <div v-else class="suite-panel">
        <p v-if="panelError" class="error" role="alert">{{ panelError }}</p>
        <IssuePanel v-if="tool === 'issues'" :batch="batch" :guides="guides"
          :unit="portalScope(session, owner)" :task-id="proactiveTarget?.taskId ?? ''"
          :revision="proactiveTarget?.revision ?? 0" :resource-version="proactiveTarget?.resourceVersion ?? ''"
          :fingerprint="draftFingerprint" :supplemental="supplemental"
          :saved="taskSaveState.phase === 'saved' && !changedElsewhere && !taskBusy"
          @read="readTopic" @select="handleTaskIssue" />
        <DraftLibrary v-else-if="tool === 'library'" :unreadable="unreadable" :owner="owner" :guides="guides" :values="values"
          :batch="batch" @restore="replaceDraft" @apply="mergeFields" />
        <Interview v-else-if="tool === 'interview'" :guides="guides" :values="values" :batch="batch"
          :task-id="activeTask?.id || ''" :guidance-raw="currentGuidanceRaw" :prepare="platformCheckTarget"
          @guidance="saveGuidanceState" @apply="mergeFields" @locate="jump" @refresh-resource="refreshResourceVersion" />
        <PortalCorrection v-else-if="tool === 'portal'" :owner="owner" :guides="guides"
          :values="values" :batch="batch" @apply="mergeFields" @locate="jump"
          :task-id="activeTask?.id || ''" :correction-raw="currentCorrectionRaw" :focus-item="focusItem"
          :review-result="proactivePanel?.review" :directory="proactivePanel?.directory" @read="readTopic"
          :pending-save="taskSaveState.phase !== 'saved' || changedElsewhere || !!taskBusy"
          @correction="saveCorrectionState" @review="reviewAll" @import="openTool('import', $event)" />
        <PlatformImportPanel v-else-if="tool === 'extract'" :actor="session" :guides="guides" :batch="batch" :owner="owner"
          :task-id="activeTask?.id || ''" :current-revision="taskSaveState.confirmedRevision ?? activeTask?.currentRevision ?? 0"
          :selected-object-index="batch.selected" :prepare="platformCheckTarget" :commit-task-detail="applyImportTaskDetail"
          :task-archived="taskArchived" @busy="platformImportBusy = $event" />
        <DeepCheckPanel v-else-if="tool === 'deepcheck'" :guides="guides" :owner="owner" :task-id="activeTask?.id || ''"
          :current-revision="taskSaveState.confirmedRevision ?? activeTask?.currentRevision ?? 0"
          :selected-object-index="batch.selected" :draft-fingerprint="draftFingerprint" :prepare="platformCheckTarget"
          :compare-blocked="taskSaveState.phase === 'saving' || taskSaveState.phase === 'dirty' || taskSaveState.phase === 'conflict' || taskBusy === 'version' || taskBusy === 'open' || factConfirmHold || resourceRefreshHold"
          @busy="deepCheckBusy = $event" @locate="locateDeepCheck" @refresh-resource="refreshResourceVersion" />
        <HandoffPanel v-else-if="tool === 'handoff'" :actor="session" :owner="owner" :task-id="activeTask?.id || ''"
          :current-revision="taskSaveState.confirmedRevision ?? activeTask?.currentRevision ?? 0"
          :selected-object-index="batch.selected" :draft-fingerprint="draftFingerprint" :prepare="platformCheckTarget"
          :last-export="lastPlatformExport" @busy="handoffBusy = $event" @export="reviewAll" />
        <FormalLinksPanel v-else-if="tool === 'formalLinks'" :actor="session" :owner="owner" :task-id="activeTask?.id || ''"
          :task-archived="taskArchived" :objects="formalLinkObjects" @busy="formalLinksBusy = $event" />
        <MaterialTools v-else-if="tool === 'import' || tool === 'ocr' || tool === 'preview'"
          :guides="guides" :values="values" :pages="pages" :mode="tool"
          :incoming="incoming" @merge="mergeFields" @reset-error="panelError = ''" @locate="jump" />
        <Readiness v-else-if="tool === 'grade'" :guides="guides" :values="values" @locate="jump" @review="reviewAll" />
        <CompositionPanel v-else :object-index="batch.selected" @findings="supplemental = $event"
          :guides="guides" :values="values" :pages="pages" :mode="tool"
          @apply="mergeFields" @locate="jump" />
      </div>
    </V2RouteDialog>
    <PreflightDialog v-if="preflightOpen" :guides="guideIndex" :pages="pages" :prepare="platformCheckTarget"
      @close="preflightOpen = false" @locate="locate" @archived="handlePlatformArchived" @refresh-resource="refreshResourceVersion" />
    <V2RouteDialog v-if="removing" :width="460" label="移除草稿" @close="removing = undefined">
      <div class="prompt">
        <h2>{{ removing === 'object' ? '移除当前对象和所属全部表六？' : '移除当前这张表六？' }}</h2>
        <p>仅删除所选草稿，其他材料将自动重新编号。移除前会保存本机版本。</p>
        <div class="actions">
          <button type="button" class="button neutral" @click="removing = undefined">取消</button>
          <button type="button" class="button danger" @click="removePart">确认移除</button>
        </div>
      </div>
    </V2RouteDialog>
    <V2RouteDialog v-if="clearOpen" :width="490" label="清空草稿" @close="clearOpen = false">
      <div class="prompt">
        <h2>{{ activeTask ? '清空当前工作副本？' : '清空当前账号的本机草稿？' }}</h2>
        <p v-if="activeTask">会将当前任务的工作副本清空并保存为平台新版本。全部历史版本仍可恢复，不会删除已提交材料、既有回执或正式审核意见；本机旧稿来源和其他资料库保留。</p>
        <p v-else>将删除本浏览器中当前单位本批次所有对象、表六和定级报告草稿，本机版本、分工备份和资料库将保留。当前内容尚未同步到平台。</p>
        <div class="actions">
          <button class="button neutral" type="button" @click="clearOpen = false">取消</button>
          <button type="button" class="button danger" @click="clearDraft">确认清空</button>
        </div>
      </div>
    </V2RouteDialog>
    <V2RouteDialog v-if="protectionClearOpen" :width="580" label="清除本机保护副本" @close="protectionClearOpen = false">
      <div class="prompt protection-clear-prompt">
        <h2>清除本机平台明文保护副本？</h2>
        <p>将删除当前账号在此浏览器留下的 <strong>{{ localProtectionCount }} 份 platform-backup.*</strong> 离页保护副本。这些副本是浏览器明文存储，可能包含证明图、单位信息和填报原文。</p>
        <p>不会删除旧版本机草稿、资料库、本机历史版本、平台已确认任务、版本历史或已提交材料；当前页面内容也不会被清空。</p>
        <p v-if="protectionHasUnsynced" class="warning-message"><strong>当前页面仍有未保存到平台的修改。</strong>清除后这些修改仍留在本页内存并可继续编辑，但不再有本机离页恢复副本，刷新、离开或崩溃可能丢失；清除不等于已保存，平台保存状态不会因此变为已保存。</p>
        <p v-else>当前页面没有超出平台确认版本的未保存修改，清除不会改变平台“已保存”所依据的服务器版本；当前页仍可继续编辑和保存。</p>
        <p>后续新的未保存编辑为了离页恢复可能重新生成明文保护副本；待平台确认保存且当前无未保存修改后会自动清理。</p>
        <div class="actions">
          <button type="button" class="button neutral" @click="protectionClearOpen = false">保留副本并返回</button>
          <button type="button" class="button danger" :disabled="localProtectionCount === 0" @click="clearPlatformProtection">确认清除本机明文副本</button>
        </div>
      </div>
    </V2RouteDialog>
    <V2RouteDialog v-if="taskPanelOpen" class="task-dialog" label="平台填报任务" :width="1040" @close="taskPanelOpen = false">
      <PlatformTaskPanel :active-task="activeTask" :tasks="tasks" :has-more="!!tasksNext" :busy="taskBusy"
        :error="taskError" :notice="taskNotice" :versions="taskVersions" :selected-version="selectedVersion"
        :version-changes="versionChanges" :migration-available="migrationAvailable" :migration-note="migrationNote"
        :migrated-task-id="migrationMigratedTaskId" :save-state="taskSaveState" :protection-count="localProtectionCount"
        :protection-message="protectionMessage"
        :resource-refresh-blocked="factConfirmHold || resourceRefreshHold || !!assisting || downloading || !!readingProof"
        :resource-refresh-pending-kind="resourceRefreshState.pendingKind"
        @close="taskPanelOpen = false" @refresh="refreshTaskList()" @more="refreshTaskList(true)"
        @open="switchTask" @create="createNewTask" @migrate="migrateLegacyTask"
        @versions="viewTaskVersions" @version="viewTaskVersion" @restore="restoreTaskVersion"
        @refresh-resource="refreshResourceVersion" @retry-resource="retryResourceRefresh" @unarchive="unarchiveTask"
        @clear-protection="requestProtectionClear" />
    </V2RouteDialog>
  </section>
</template>

<style scoped>
.word-details { padding: 10px 14px; font-size: 14px; background: var(--paper); overflow-wrap: anywhere; }
.word-details summary { cursor: pointer; color: var(--primary); font-weight: 600; }
.word-details p { color: var(--muted); margin-top: 8px; }
.word-details section { display: grid; gap: 8px; margin-top: 12px; max-height: 55vh; overflow: auto; }
.word-details section div { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.word-details button { flex: none; }
.suite, .suite div { display: flex; align-items: center; flex-wrap: wrap; gap: 5px; }
.suite { background: var(--paper); padding: 7px 12px; border-radius: 10px; border: 1px solid var(--line); }
.suite div + div { border-left: 1px solid var(--line); padding-left: 5px; }
.suite button { border: 0; color: var(--primary); background: transparent; padding: 8px; font-size: 14px; font-weight: 600; cursor: pointer; }
.suite button:hover { background: var(--c-primary-50); border-radius: 6px; }
.suite-panel { max-height: 82dvh; padding: 28px; overflow: auto; }
.suite-panel .error { position: sticky; top: 0; background: #fff4ed; color: #933516; padding: 8px; z-index: 2; }
@media (max-width: 690px) {
  .suite div + div { border-left: 0; padding-left: 0; }
  .suite-panel { padding: 36px 14px 14px; }
}
.composition-dialog :deep(.v2-route-close) { position: absolute; top: 19px; right: 19px; }
.composition-dialog .suite-panel { max-height: none; overflow: visible; padding: 8px 12px; }
@media (max-width: 760px) {
  .composition-dialog .suite-panel { padding: 0; }
}
.retained, .rule-review { padding: 8px 0; font-size: 13px; line-height: 1.7; overflow-wrap: anywhere; }
.retained summary { cursor: pointer; }
.rule-review { display: grid; justify-items: start; gap: 5px; }
.rule-review button { white-space: normal; text-align: left; }
.protection-warning { display: block; margin-top: 4px; color: #8a4a08; font-size: 12px; line-height: 1.5; }
.protection-banner { display: flex; align-items: start; justify-content: space-between; gap: 14px; flex-wrap: wrap; margin: 0 0 14px; padding: 12px 15px; border: 1px solid #d7a24c; border-radius: 9px; background: #fff7e8; color: #6d3e05; font-size: 13px; line-height: 1.65; }
.protection-banner > div { flex: 1 1 480px; min-width: 0; }
.protection-banner p { margin: 4px 0 0; }
.protection-banner .button { flex: none; white-space: normal; text-align: left; }
.protection-banner .protection-error { color: #8d2c17; }
.protection-banner .protection-result { color: #155736; }
.protection-clear-prompt .warning-message { color: #7a4708; }
.task-alert { display: flex; justify-content: space-between; align-items: start; gap: 14px; flex-wrap: wrap; margin: 0 0 14px; padding: 13px 16px; border-radius: 9px; border: 1px solid var(--line); }
.fact-confirm-alert { background: #fff7e8; border-color: #d7a24c; color: #6d3e05; }
.fact-confirm-alert p { color: #6d3e05; }
.resource-refresh-result { background: #eef8f1; border-color: #7bb596; color: #225b3c; }
.resource-refresh-result p { color: #225b3c; }
.resource-refresh-alert { background: #fff7e8; border-color: #d7a24c; color: #6d3e05; }
.resource-refresh-alert p { color: #6d3e05; }
.archive-banner { background: #fff7e8; border-color: #d7a24c; color: #6d3e05; }
.archive-banner p { color: #6d3e05; }
.archive-banner .button { white-space: normal; text-align: left; }
.task-alert > div:first-child { flex: 1 1 420px; min-width: 0; }
.task-alert strong { display: block; }
.task-alert p { margin: 4px 0 0; font-size: 13px; line-height: 1.65; overflow-wrap: anywhere; }
.conflict-alert { background: #fff7e8; border-color: #d7a24c; color: #6d3e05; }
.error-alert { background: #fff1ed; border-color: #d9a08f; color: #7f2717; }
.task-alert-actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
.task-alert-actions .button { white-space: normal; text-align: left; }
.task-inline-error { margin: 0 0 12px; padding: 9px 12px; border-radius: 7px; color: #8d2c17; background: #fff1ed; }
.task-inline-notice { margin: 0 0 12px; padding: 9px 12px; border-radius: 7px; color: #17613e; background: #edf8f1; }
.platform-archive-notice { margin: 0 0 12px; padding: 9px 12px; border-radius: 7px; color: #17613e; background: #edf8f1; font-size: 13px; line-height: 1.65; overflow-wrap: anywhere; }
.platform-archive-notice.incomplete { color: #6d3e05; background: #fff7e8; }
.platform-archive-notice code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.assistant { min-width: 0; }
.batch-row, .batch-row label, .cell-heading {
  display: flex; gap: 10px; align-items: center; flex-wrap: wrap; font-size: 14px;
}
.batch-row { padding: 10px 0; }
.batch-row label { min-width: 0; max-width: 100%; font-weight: 600; }
.batch-row select { max-width: 100%; width: min(290px, 62vw); background: var(--paper); }
.batch-row small, .cell-heading small { color: var(--muted); font-size: 12px; }
.sheet-bar { padding: 10px 19px; border-bottom: 1px solid var(--line); }
.numbering { color: var(--primary); }
.sheet > div + div { border-top: 1px solid var(--line); }
.combined { padding: 15px 19px; display: grid; grid-template-columns: repeat(2,minmax(0,1fr)); gap: 12px; }
.combined:focus-within { background: var(--c-primary-50); }
.cell-heading, .combined :deep(.has-options) { grid-column: 1/-1; }
.whole-address { grid-column: 1/-1; display: grid; gap: 5px; }
.whole-address input { width: 100%; min-width: 0; background: var(--paper); }
.whole-address small { color: var(--muted); font-size: 12px; }
.address { grid-template-columns: repeat(3,minmax(0,1fr)); }
.address :deep(.entry:last-child) { grid-column: 1/-1; }
@media (max-width: 560px) { .combined { grid-template-columns: 1fr; } }
.v2-page-head, .actions, .selection, .groups, .sheet header, footer, .notice {
  display: flex; flex-wrap: wrap; align-items: center; gap: 9px;
}
.v2-tab { display: flex; align-items: center; gap: 6px; background: transparent; }
.v2-tab small { font-size: 12px; font-weight: 400; }
.selection { margin: 0 0 15px; justify-content: space-between; }
.selection > input { width: min(210px,100%); background: var(--paper); }
.groups { gap: 5px; }
.groups button {
  font-size: 13px; padding: 6px 12px; border-radius: 6px; color: var(--muted);
  background: var(--paper); border: 1px solid var(--line);
}
.groups button:hover { border-color: var(--primary); color: var(--primary); }
.groups [aria-pressed="true"] {
  background: var(--primary); border-color: var(--primary); color: white;
}
.toggle-all, .review-return { display: flex; align-items: center; gap: 7px; font-size: 13px; }
.toggle-all { white-space: nowrap; cursor: pointer; color: var(--muted); }
.toggle-all input { min-height: 0; height: 15px; width: 15px; accent-color: var(--primary); }
.review-return {
  padding: 10px 14px; margin-bottom: 12px; border-radius: 7px;
  justify-content: space-between; background: var(--paper); color: var(--primary);
}
.review-return button { flex: none; }
.columns { display: grid; grid-template-columns: minmax(0, 1.55fr) minmax(320px, 1fr); gap: 18px; }
.guide-area, .sheet { min-width: 0; scroll-margin-top: 90px; }
.sheet { padding: 0; overflow: hidden; align-self: start; }
.sheet header, footer { padding: 13px 19px; }
.sheet header { border-bottom: 1px solid var(--line); }
.sheet header span { margin-left: auto; font-size: 12px; color: var(--muted); }
progress { accent-color: var(--primary); width: 76px; height: 7px; }
footer { border-top: 1px solid var(--line); }
footer button:last-child { margin-left: auto; }
.notice {
  flex-wrap: nowrap; position: fixed; z-index: 15; bottom: 20px; left: 50%; transform: translateX(-50%);
  padding: 10px 16px; background: var(--text); color: white; border-radius: 7px;
  max-width: 90vw; width: max-content; box-shadow: var(--role-elevation);
}
.notice button { border: 0; color: white; background: transparent; font-size: 18px; padding: 4px 6px; }
.empty { padding: 36px; text-align: center; }
.prompt { display: grid; gap: 14px; padding: 24px; }
.prompt h2 { font-size: 17px; margin: 0; }
.prompt p { margin: 0; font-size: 13px; line-height: 1.7; color: var(--muted); }
.prompt .actions { justify-content: flex-end; }
@media (max-width: 960px) {
  .columns { grid-template-columns: 1fr; }
  .selection > input { width: 100%; }
}
@media (max-width: 560px) {
  .v2-tabs { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 2px; }
  .v2-tab { justify-content: center; font-size: 13px; padding: 9px 2px; }
  .v2-tab :deep(svg) { display: none; }
  .v2-tab small, progress { display: none; }
  .v2-tab { min-width: 0; white-space: normal; }
  .actions .button { padding: 7px 9px; }
  .groups button { padding: 6px 9px; }
}
</style>
