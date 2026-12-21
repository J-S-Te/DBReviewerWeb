import { ApiError, api, apiResponse } from '../../lib/api.ts'
import { checkedReport, type Guide, type PreflightIssue, type PreflightReport } from './fields.ts'
import type { SkippedOption } from './batch.ts'
import type { SaveOutcome, SaveState } from './platformTasks.ts'
import { quotaExceededMessage } from './platformQuotas.ts'
import { isTaskArchivedError, taskArchivedMessage } from './platformArchive.ts'

const TASK_API_ROOT = '/api' as const
const TASK_PATH = '/operator/filing-assistant/tasks'
const SHA256_HEX = /^[0-9a-f]{64}$/
const CHECK_ID_MAX = 128

export interface PlatformCheckTarget {
  taskId: string; revision: number; objectIndex: number; resourceVersion: string; extraSheets: number;
}
export interface TaskPreflightInput { expectedRevision: number; objectIndex?: number }
export interface TaskExportInput extends TaskPreflightInput { skip?: SkippedOption[] }
export interface TaskCheckMeta {
  checkId: string; taskId: string; revision: number; objectIndex: number; resourceVersion: string;
  inputDigest: string; resultDigest: string; createdAt: string;
}
export interface TaskPreflightResponse extends TaskCheckMeta {
  kind: 'preflight'; report: PreflightReport;
}
export interface TaskExportArchive {
  checkId: string | null; revision: number | null; objectIndex: number | null; resultDigest: string | null;
  complete: boolean; warnings: string[];
}
export interface TaskExportResult { blob: Blob; archive: TaskExportArchive }
export interface TaskExportRecord extends TaskCheckMeta {
  kind: 'export'; skipItems: SkippedOption[];
}
export type TaskCheckRecord = TaskPreflightResponse | TaskExportRecord

/** 页面在进入平台检查前没有取得可信的已保存目标。 */
export class CheckBlockedError extends Error {
  readonly code: string
  constructor(message: string, code = 'check_blocked') {
    super(message); this.name = 'CheckBlockedError'; this.code = code
  }
}
/** 响应不符合当前任务版本、归档契约或规则报告范围，不能作为通过或归档成功。 */
export class CheckContractError extends Error {
  constructor(message: string) { super(message); this.name = 'CheckContractError' }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}
function object(value: unknown, label: string): Record<string, unknown> {
  if (!isRecord(value)) throw new CheckContractError(label + '不是有效对象，未采用该结果。')
  return value
}
function text(value: unknown, label: string) {
  if (typeof value !== 'string' || !value.trim()) throw new CheckContractError(label + '缺失或格式无效，未采用该结果。')
  return value
}
function digest(value: unknown, label: string) {
  if (typeof value !== 'string' || !SHA256_HEX.test(value)) throw new CheckContractError(label + '不是有效的 SHA-256 小写摘要，未采用该结果。')
  return value
}

export async function requestTaskPreflight(taskId: string, input: TaskPreflightInput, signal?: AbortSignal) {
  return await api<TaskPreflightResponse>(TASK_PATH + '/' + encodeURIComponent(taskId) + '/preflight', {
    method: 'POST', apiRoot: TASK_API_ROOT, body: input, signal,
  })
}

function archiveNumber(headers: Headers, name: string, label: string) {
  const raw = headers.get(name)?.trim() ?? ''
  if (!raw) return null
  if (!/^(?:0|[1-9][0-9]*)$/.test(raw)) throw new CheckContractError(label + '响应头不是有效非负整数，未交付下载。')
  return Number(raw)
}
/**
 * 用途 校验导出归档响应头。checkId 缺失只明确告警，不冒充归档成功；修订或对象与已保存目标不同则拒绝交付。
 * 参数 headers 为平台导出响应头，target 为请求前已确认的保存目标。
 * 返回值 可展示的归档信息、完整性及缺失响应头说明。
 */
export function readExportArchive(headers: Headers, target: { revision: number; objectIndex?: number }): TaskExportArchive {
  const warnings: string[] = []
  const rawId = headers.get('X-Filing-Check-Id')?.trim() ?? ''
  let checkId: string | null = rawId || null
  if (!rawId) warnings.push('响应缺少 X-Filing-Check-Id，无法确认平台已归档本次导出')
  else if (rawId.length > CHECK_ID_MAX || /[\u0000-\u001f\u007f]/.test(rawId)) {
    throw new CheckContractError('导出归档编号格式无效，未交付下载。')
  }
  const revision = archiveNumber(headers, 'X-Filing-Revision', '导出修订号')
  if (revision === null) warnings.push('响应缺少 X-Filing-Revision')
  else if (revision !== target.revision) throw new CheckContractError('平台返回的导出修订号与本次保存版本不一致，未交付下载。')
  const objectIndex = archiveNumber(headers, 'X-Filing-Object-Index', '导出对象下标')
  if (objectIndex === null) warnings.push('响应缺少 X-Filing-Object-Index')
  else if (target.objectIndex !== undefined && objectIndex !== target.objectIndex) throw new CheckContractError('平台返回的导出对象与当前对象不一致，未交付下载。')
  const rawDigest = headers.get('X-Filing-Result-Digest')?.trim() ?? ''
  const resultDigest: string | null = rawDigest || null
  if (!rawDigest) warnings.push('响应缺少 X-Filing-Result-Digest')
  else if (!SHA256_HEX.test(rawDigest)) throw new CheckContractError('导出结果摘要格式无效，未交付下载。')
  return { checkId, revision, objectIndex, resultDigest, complete: !!checkId && warnings.length === 0, warnings }
}

/**
 * 用途 通过平台任务导出端点取得 ZIP 与归档响应头；非 ZIP 或空包均不算导出成功。
 * 参数 taskId、input 为本次已保存任务、预期修订、对象和 skip；signal 用于页面离开取消。
 * 返回值 ZIP Blob 与经版本核对的归档信息。
 */
export async function requestTaskExport(taskId: string, input: TaskExportInput, signal?: AbortSignal): Promise<TaskExportResult> {
  const response = await apiResponse(TASK_PATH + '/' + encodeURIComponent(taskId) + '/exports', {
    method: 'POST', apiRoot: TASK_API_ROOT, body: input, signal,
  })
  const type = response.headers.get('Content-Type')?.split(';')[0]?.trim().toLowerCase()
  if (type !== 'application/zip') throw new CheckContractError('平台未返回 ZIP 材料包，未交付下载。')
  let blob: Blob
  try { blob = await response.blob() } catch { throw new TypeError('下载材料包时连接中断') }
  if (!blob.size) throw new CheckContractError('平台返回了空的材料包，未交付下载。')
  const archive = readExportArchive(response.headers, { revision: input.expectedRevision,
    ...(input.objectIndex !== undefined ? { objectIndex: input.objectIndex } : {}) })
  return { blob, archive }
}

export async function getTaskCheck(taskId: string, checkId: string, signal?: AbortSignal) {
  return await api<TaskCheckRecord>(TASK_PATH + '/' + encodeURIComponent(taskId) + '/checks/' + encodeURIComponent(checkId), {
    apiRoot: TASK_API_ROOT, signal,
  })
}

function normalizedIssue(issue: PreflightIssue): PreflightIssue {
  return { fieldId: issue.fieldId, code: issue.code, message: issue.message,
    ...(issue.sheetIndex !== undefined ? { sheetIndex: issue.sheetIndex } : {}),
    ...(issue.relatedFieldIds ? { relatedFieldIds: [...issue.relatedFieldIds] } : {}), }
}

/**
 * 用途 校验预检响应确实属于已保存任务、真实修订、对象和资源版本，并仅接受当前目录允许的规则报告。
 * 参数 raw 为平台响应，target 为请求前确认的保存目标，guides 为当前完整指引，extraSheets 为当前对象追加表六数。
 * 返回值 通过校验的归档元数据与规则报告；任何错版、伪造字段、非法代码或摘要格式都拒绝采用。
 */
export function validateTaskPreflight(
  raw: unknown, target: PlatformCheckTarget, guides: Map<string, Guide>, extraSheets: number,
): TaskPreflightResponse {
  const value = object(raw, '预检响应')
  if (value.kind !== 'preflight') throw new CheckContractError('预检响应类型不是 preflight，未采用该结果。')
  const checkId = text(value.checkId, '归档编号')
  if (checkId.length > CHECK_ID_MAX || /[\u0000-\u001f\u007f]/.test(checkId)) throw new CheckContractError('归档编号格式无效。')
  const taskId = text(value.taskId, '任务编号')
  if (taskId !== target.taskId) throw new CheckContractError('预检结果属于其他任务，未采用。')
  const revision = value.revision
  if (!Number.isInteger(revision) || revision !== target.revision) throw new CheckContractError('预检结果不是当前已保存修订，请重新预检。')
  const objectIndex = value.objectIndex
  if (!Number.isInteger(objectIndex) || objectIndex !== target.objectIndex) throw new CheckContractError('预检结果不是当前定级对象，请切换核对后重新预检。')
  const resourceVersion = text(value.resourceVersion, '资源版本')
  if (resourceVersion !== target.resourceVersion) throw new CheckContractError('预检结果使用的资源版本与当前任务不一致，请重新载入后再试。')
  const inputDigest = digest(value.inputDigest, '输入摘要')
  const resultDigest = digest(value.resultDigest, '结果摘要')
  const createdAt = text(value.createdAt, '检查时间')
  if (!Number.isFinite(Date.parse(createdAt))) throw new CheckContractError('检查时间格式无效，未采用该结果。')
  const rawReport = object(value.report, '规则报告')
  let checked: PreflightReport
  try {
    checked = checkedReport(rawReport as unknown as PreflightReport, guides, {},
      Array.from({ length: extraSheets }, () => ({})))
  } catch { throw new CheckContractError('预检报告与当前字段目录或对象表六范围不一致，未采用该结果，请重新预检。') }
  const report: PreflightReport = { checkedCount: checked.checkedCount, issues: checked.issues.map(normalizedIssue) }
  return { checkId, kind: 'preflight', taskId, revision: Number(revision), objectIndex: Number(objectIndex),
    resourceVersion, inputDigest, resultDigest, createdAt, report }
}

/** 仅从已经校验并存档的规则报告生成跳过项，排除本机 AI 待核与提示类问题，按字段和表六去重。 */
export function skipItemsFromReport(report: PreflightReport): SkippedOption[] {
  const seen = new Set<string>()
  const result: SkippedOption[] = []
  for (const issue of report.issues) {
    if (issue.code !== 'invalid_option') continue
    const item: SkippedOption = { fieldId: issue.fieldId,
      ...(issue.sheetIndex !== undefined && issue.sheetIndex > 0 ? { sheetIndex: issue.sheetIndex } : {}) }
    const key = item.fieldId + ':' + (item.sheetIndex ?? 0)
    if (seen.has(key)) continue
    seen.add(key); result.push(item)
  }
  return result
}

function retryableExport(error: unknown) {
  if (error instanceof TypeError) return true
  return error instanceof ApiError && (error.status >= 500 || error.status === 429)
}

/** 将平台错误和传输异常映射为明确中文说明，不用零问题或服务失败代替通过。 */
export function checkErrorMessage(error: unknown, action = '预检') {
  const quota = quotaExceededMessage(error)
  if (quota) return quota
  if (error instanceof CheckBlockedError || error instanceof CheckContractError) return error.message
  if (error instanceof ApiError) {
    if (isTaskArchivedError(error)) return taskArchivedMessage('本次' + action) + ' 预检、导出及归档均未写入。'
    if (error.code === 'revision_conflict') {
      const current = error.details.currentRevision
      return '任务版本已变化' + (typeof current === 'number' ? '（平台当前第 ' + current + ' 版）' : '') + '，未启动' + action + '。请先重新载入或保存最新版本后再试。'
    }
    if (error.code === 'resource_version_mismatch') return '填报资源版本已变化，当前页面不能继续' + action + '。本次未完成检查，旧结果仍属于旧资源版本；请到「平台任务」面板点击「刷新任务资源版本」，重新读取最新任务后再试；不会自动改用新版本、重绑或重标旧归档。'
    if (error.code === 'skip_not_allowed') return '所选跳过项不属于同一任务、修订和对象的已存档预检，未完成导出。请重新预检后再试；不会自动删减跳过项重试。'
    if (error.code === 'not_found' || error.status === 404) return '平台任务或检查归档不存在或已失效，未完成' + action + '。请刷新任务列表核对后重试。'
    if (error.code === 'authentication_required' || error.status === 401) return '登录状态已失效，未完成' + action + '。请重新登录后再试，本页内容不会显示为通过。'
    if (error.code === 'permission_denied' || error.status === 403) return '当前账号无权访问此任务或检查归档，未完成' + action + '。'
    if (error.status >= 500) return '平台任务服务暂时不可用，' + action + '未完成，请稍后重试；本次没有通过结论。'
    return action + '未完成：' + (error.message || '平台拒绝了本次请求')
  }
  if (error instanceof TypeError) return '无法连接平台任务服务，' + action + '未完成，请检查网络后重试；本次没有通过结论。'
  if (error instanceof Error) return error.message || action + '未完成，请重试。'
  return action + '未完成，请重试。'
}

export interface SavedCheckContext {
  task: () => { id: string; resourceVersion: string } | null
  unavailable: () => boolean
  changedElsewhere: () => boolean
  selectedObjectIndex: () => number
  hasSelectedObject: () => boolean
  extraSheets: () => number
  flush: () => Promise<SaveOutcome>
  hasUnsavedChanges: () => boolean
  saveState: () => SaveState
}
/**
 * 用途 在平台预检或导出前强制保存并核对目标；只有 flush 明确返回 saved、状态已保存且无未同步变化才放行。
 * 参数 context 提供当前任务、对象和保存协调器的实时只读状态。
 * 返回值 当前已保存任务、真实修订、资源版本和对象下标；否则抛 CheckBlockedError 且调用方不得请求检查。
 */
export async function requireSavedCheckTarget(context: SavedCheckContext): Promise<PlatformCheckTarget> {
  const initial = context.task()
  if (!initial || context.unavailable()) {
    throw new CheckBlockedError('当前没有已保存到平台的任务，未启动检查。平台任务暂不可用时不会回退到浏览器实时预检或导出。', 'no_task')
  }
  if (context.changedElsewhere()) {
    throw new CheckBlockedError('其他页面已更新本机草稿，当前页面状态不可靠，未启动检查。请先备份并核对平台最新版本。', 'changed_elsewhere')
  }
  const taskId = initial.id
  let outcome: SaveOutcome
  try { outcome = await context.flush() } catch (error) {
    throw new CheckBlockedError('保存当前修改时未能确认结果，未启动检查：' + checkErrorMessage(error, '保存') + ' 本页内容仍保留。', 'save_failed')
  }
  const state = context.saveState()
  if (outcome === 'conflict' || state.phase === 'conflict') {
    throw new CheckBlockedError('当前任务存在版本冲突，未启动检查。请先选择“重新载入平台版本”或“基于最新版另存我的内容”，保存成功后再预检或导出。', 'conflict')
  }
  if (outcome !== 'saved' || state.phase !== 'saved' || context.hasUnsavedChanges()) {
    const detail = state.error ? '：' + state.error : '，保存结果尚未确认'
    throw new CheckBlockedError('当前修改尚未保存到平台' + detail + '。未启动检查，本页内容仍保留；请先重试保存到平台。', 'unsaved')
  }
  const latest = context.task()
  if (!latest || latest.id !== taskId || context.unavailable() || context.changedElsewhere()) {
    throw new CheckBlockedError('保存期间任务或页面状态发生变化，未启动检查。请核对当前平台任务后重试。', 'state_changed')
  }
  const revision = state.confirmedRevision
  const objectIndex = context.selectedObjectIndex()
  if (!Number.isInteger(revision) || !latest.resourceVersion || !Number.isInteger(objectIndex) || !context.hasSelectedObject()) {
    throw new CheckBlockedError('平台任务缺少真实修订、资源版本或有效对象，未启动检查。请重新打开任务后再试。', 'invalid_target')
  }
  return { taskId, revision: revision!, objectIndex, resourceVersion: latest.resourceVersion,
    extraSheets: Math.max(0, context.extraSheets()) }
}

export type PlatformCheckPhase = 'idle' | 'preparing' | 'preflighting' | 'ready' | 'exporting' | 'exported' | 'error' | 'blocked'
export interface PlatformCheckState {
  phase: PlatformCheckPhase; report?: TaskPreflightResponse; archive?: TaskExportArchive;
  error: string; busy: boolean; canExport: boolean;
}
export interface PlatformCheckOptions {
  prepare: () => Promise<PlatformCheckTarget>
  guides: () => Map<string, Guide>
  onState?: (state: PlatformCheckState) => void
  preflight?: typeof requestTaskPreflight
  exportZip?: typeof requestTaskExport
}
export interface CheckActionState {
  retryVisible: boolean; retryDisabled: boolean; retryLabel: string;
  closeDisabled: boolean; exportVisible: boolean; exportDisabled: boolean; exportLabel: string;
}
/**
 * 用途 根据预检/导出阶段和可导出标记派生按钮可见、禁用与文案，避免失败时仍可点击重复提交或虚假归档。
 * 参数 state 为当前控制器公开状态，hasIssues 表示界面是否展示任一规则或本机待核项。
 * 返回值 重试预检、关闭和导出按钮状态。
 */
export function checkActionAvailability(state: PlatformCheckState, hasIssues = false): CheckActionState {
  const busy = state.busy
  const exportLabel = state.phase === 'exporting' ? '正在导出并归档…'
    : state.phase === 'error' ? (state.report ? '重试导出草稿' : '仍然尝试导出草稿')
    : state.phase === 'exported' ? '再次导出草稿'
    : state.report && hasIssues ? '仍然导出草稿'
    : state.report ? '下载标准 Word 材料包' : '尝试导出草稿'
  return {
    retryVisible: state.phase === 'error' || state.phase === 'blocked' || !!state.report,
    retryDisabled: busy,
    retryLabel: busy ? '正在预检…' : '重新预检',
    closeDisabled: busy,
    exportVisible: state.canExport,
    exportDisabled: busy,
    exportLabel,
  }
}

/**
 * 用途 管理平台版规则预检与归档导出：先确认已保存目标，再调用平台，验证报告和响应头，失败不冒充通过或归档。
 * 参数 options 提供保存前置、当前指引和状态监听，API/时间函数可替换以便验证。
 * 返回值 控制器；不直接修改页面表单，也不调用旧浏览器实时导出接口。
 */
export class PlatformCheckController {
  private state: PlatformCheckState = { phase: 'idle', error: '', busy: false, canExport: false }
  private target?: PlatformCheckTarget
  private report?: TaskPreflightResponse
  private controller?: AbortController
  private disposed = false
  private readonly options: PlatformCheckOptions
  private readonly preflightApi: typeof requestTaskPreflight
  private readonly exportApi: typeof requestTaskExport

  constructor(options: PlatformCheckOptions) {
    this.options = options
    this.preflightApi = options.preflight ?? requestTaskPreflight
    this.exportApi = options.exportZip ?? requestTaskExport
    this.emit()
  }
  private emit() {
    const snapshot: PlatformCheckState = { ...this.state, ...(this.report ? { report: { ...this.report,
      report: { checkedCount: this.report.report.checkedCount, issues: this.report.report.issues.map(normalizedIssue) } } } : {}),
      ...(this.state.archive ? { archive: { ...this.state.archive, warnings: [...this.state.archive.warnings] } } : {}) }
    this.options.onState?.(snapshot)
  }
  private update(next: Partial<PlatformCheckState>) { this.state = { ...this.state, ...next }; this.emit() }
  private abortCurrent() { this.controller?.abort(); this.controller = new AbortController(); return this.controller }

  async runPreflight() {
    if (this.disposed || this.state.busy) return
    this.report = undefined
    const controller = this.abortCurrent()
    this.update({ phase: 'preparing', report: undefined, archive: undefined, error: '', busy: true, canExport: false })
    let target: PlatformCheckTarget
    try { target = await this.options.prepare() } catch (error) {
      if (this.disposed) return
      this.target = undefined
      this.update({ phase: 'blocked', error: checkErrorMessage(error, '预检'), busy: false, canExport: false })
      return
    }
    if (this.disposed || controller.signal.aborted) return
    this.target = target
    this.update({ phase: 'preflighting', error: '', busy: true, canExport: false })
    try {
      const raw = await this.preflightApi(target.taskId, { expectedRevision: target.revision, objectIndex: target.objectIndex }, controller.signal)
      if (this.disposed || controller.signal.aborted) return
      const report = validateTaskPreflight(raw, target, this.options.guides(), target.extraSheets)
      this.report = report
      this.update({ phase: 'ready', report, error: '', busy: false, canExport: true })
    } catch (error) {
      if (this.disposed || controller.signal.aborted) return
      const denied = error instanceof ApiError && ['not_found', 'permission_denied', 'authentication_required', 'resource_version_mismatch', 'revision_conflict'].includes(error.code)
      this.update({ phase: 'error', report: undefined, error: checkErrorMessage(error, '预检'), busy: false,
        canExport: !denied })
    }
  }

  /** 导出前重新确认保存版本；存在旧预检时必须是同一任务、修订、对象和资源版本，否则不发送旧 skip。 */
  async exportDraft(): Promise<TaskExportResult | null> {
    if (this.disposed || this.state.busy || !this.state.canExport) return null
    const controller = this.abortCurrent()
    this.update({ phase: 'exporting', archive: undefined, error: '', busy: true, canExport: false })
    let target: PlatformCheckTarget
    try { target = await this.options.prepare() } catch (error) {
      if (this.disposed) return null
      this.target = undefined
      this.update({ phase: 'blocked', error: checkErrorMessage(error, '导出'), busy: false, canExport: false })
      return null
    }
    if (this.disposed || controller.signal.aborted) return null
    this.target = target
    if (this.report && (this.report.taskId !== target.taskId || this.report.revision !== target.revision ||
        this.report.objectIndex !== target.objectIndex || this.report.resourceVersion !== target.resourceVersion)) {
      this.update({ phase: 'error', error: '预检针对的第 ' + this.report.revision + ' 版已与当前保存状态不一致，未启动导出。请重新预检后再下载。',
        busy: false, canExport: false })
      return null
    }
    const skip = this.report ? skipItemsFromReport(this.report.report) : []
    const input: TaskExportInput = { expectedRevision: target.revision, objectIndex: target.objectIndex,
      ...(skip.length ? { skip } : {}) }
    try {
      const result = await this.exportApi(target.taskId, input, controller.signal)
      if (this.disposed || controller.signal.aborted) return null
      this.update({ phase: 'exported', archive: result.archive, error: '', busy: false, canExport: true })
      return result
    } catch (error) {
      if (this.disposed || controller.signal.aborted) return null
      this.update({ phase: 'error', archive: undefined, error: checkErrorMessage(error, '导出'), busy: false,
        canExport: retryableExport(error) })
      return null
    }
  }
  dispose() { this.disposed = true; this.controller?.abort() }
}
