import { ApiError, api, isAbort } from '../../lib/api.ts'
import { CheckBlockedError, type PlatformCheckTarget } from './platformChecks.ts'
import { quotaExceededMessage } from './platformQuotas.ts'
import { isTaskArchivedError, taskArchivedMessage } from './platformArchive.ts'

const ROOT = '/api' as const
const TASKS = '/operator/filing-assistant/tasks'
const SHA256 = /^[0-9a-f]{64}$/
const CONTROL = /[\u0000-\u001f\u007f]/
export const HANDOFF_KIND = 'handoff_manifest' as const
export const HANDOFF_CONTRACT_VERSION = 'handoff.v1' as const
export const HANDOFF_LEVELS = ['第一级', '第二级', '第三级', '第四级', '第五级'] as const

/** 被引用的同版本导出归档公开元数据；ZIP 字节、字段正文不进入清单。 */
export type HandoffExportSnapshot = { checkId: string; inputDigest: string; resultDigest: string; createdAt: string }
/** 仅公开摘要：对象名、可选草稿明确等级、两份主材料数、对象表六条目数及导出归档引用。 */
export type HandoffManifest = {
  contractVersion: typeof HANDOFF_CONTRACT_VERSION; objectName: string; confirmedLevel?: string;
  materialCount: number; sheetCount: number; export: HandoffExportSnapshot;
}
/** 不可变送审准备清单快照；不是提交回执、受理、批准或办理状态。 */
export type TaskHandoffRecord = {
  handoffId: string; kind: typeof HANDOFF_KIND; taskId: string; revision: number; objectIndex: number;
  resourceVersion: string; exportCheckId: string; inputDigest: string; resultDigest: string;
  manifest: HandoffManifest; createdAt: string;
}
export type TaskHandoffInput = { expectedRevision: number; objectIndex?: number }
export type HandoffExpected = { taskId: string; revision?: number; objectIndex?: number; resourceVersion?: string; handoffId?: string }
export class HandoffContractError extends Error { constructor(message: string) { super(message); this.name = 'HandoffContractError' } }

function isRecord(value: unknown): value is Record<string, unknown> { return value !== null && typeof value === 'object' && !Array.isArray(value) }
function fail(label: string): never { throw new HandoffContractError('送审清单' + label + '格式无效或不属于本次请求，未采用该结果。') }
function record(value: unknown, label: string) { if (!isRecord(value)) fail(label); return value }
function noUnknown(value: Record<string, unknown>, allowed: string[], label: string) { if (Object.keys(value).some(key => !allowed.includes(key))) fail(label + '（含未知字段）') }
function text(value: unknown, label: string, allowEmpty = false) {
  if (typeof value !== 'string' || (!allowEmpty && !value.trim()) || value.length > 4096 || CONTROL.test(value)) fail(label)
  return value
}
function digest(value: unknown, label: string) { if (typeof value !== 'string' || !SHA256.test(value)) fail(label); return value }
function count(value: unknown, label: string) { if (!Number.isInteger(value) || Number(value) < 0) fail(label); return Number(value) }
function time(value: unknown, label: string) { if (typeof value !== 'string' || !Number.isFinite(Date.parse(value))) fail(label); return value }

/**
 * 用途 严格校验冻结送审清单：顶层/Manifest/export白名单字段、修订对象资源绑定、摘要一致性及公开等级；不把清单当提交回执。
 * 参数 raw 为 POST 或 GET 响应，expected 为保存闸门目标或 GET 的 taskId/handoffId。
 * 返回值 规范化不可变清单；未知字段、错任务/修订/对象/资源、摘要不一致或非法等级均拒绝。
 */
export function validateTaskHandoff(raw: unknown, expected: HandoffExpected): TaskHandoffRecord {
  const value = record(raw, '响应')
  noUnknown(value, ['handoffId', 'kind', 'taskId', 'revision', 'objectIndex', 'resourceVersion', 'exportCheckId', 'inputDigest', 'resultDigest', 'manifest', 'createdAt'], '响应')
  const handoffId = text(value.handoffId, '清单编号'); if (handoffId.length > 128) fail('清单编号')
  if (value.kind !== HANDOFF_KIND) fail('类型')
  const taskId = text(value.taskId, '任务编号'); if (taskId !== expected.taskId) throw new HandoffContractError('送审清单属于其他任务，未采用。')
  if (expected.handoffId !== undefined && handoffId.toLowerCase() !== expected.handoffId.toLowerCase()) throw new HandoffContractError('送审清单编号与所请求记录不一致，未采用。')
  const revision = count(value.revision, '任务修订'); if (revision <= 0) fail('任务修订')
  if (expected.revision !== undefined && revision !== expected.revision) throw new HandoffContractError('送审清单不是本次已保存修订的冻结结果，未采用。')
  const objectIndex = count(value.objectIndex, '对象序号')
  if (expected.objectIndex !== undefined && objectIndex !== expected.objectIndex) throw new HandoffContractError('送审清单不是本次请求定级对象的冻结结果，未采用。')
  const resourceVersion = text(value.resourceVersion, '资源版本')
  if (expected.resourceVersion !== undefined && resourceVersion !== expected.resourceVersion) throw new HandoffContractError('送审清单使用的资源版本与本次任务不一致，未采用。')
  const exportCheckId = text(value.exportCheckId, '导出归档编号'), inputDigest = digest(value.inputDigest, '输入摘要'), resultDigest = digest(value.resultDigest, '清单摘要'), createdAt = time(value.createdAt, '生成时间')
  const rawManifest = record(value.manifest, '清单 Manifest')
  noUnknown(rawManifest, ['contractVersion', 'objectName', 'confirmedLevel', 'materialCount', 'sheetCount', 'export'], '清单 Manifest')
  if (rawManifest.contractVersion !== HANDOFF_CONTRACT_VERSION) fail('契约版本')
  if (typeof rawManifest.objectName !== 'string' || rawManifest.objectName.length > 2000 || CONTROL.test(rawManifest.objectName)) fail('对象名')
  let confirmedLevel: string | undefined
  if (rawManifest.confirmedLevel !== undefined) {
    if (typeof rawManifest.confirmedLevel !== 'string' || !(HANDOFF_LEVELS as readonly string[]).includes(rawManifest.confirmedLevel)) fail('明确等级')
    confirmedLevel = rawManifest.confirmedLevel
  }
  const materialCount = count(rawManifest.materialCount, '主材料数量'), sheetCount = count(rawManifest.sheetCount, '表六条目数')
  if (materialCount !== 2) fail('主材料数量（应为平台固定两份主 DOCX）')
  const rawExport = record(rawManifest.export, '导出归档引用')
  noUnknown(rawExport, ['checkId', 'inputDigest', 'resultDigest', 'createdAt'], '导出归档引用')
  const exportRef: HandoffExportSnapshot = { checkId: text(rawExport.checkId, '导出归档编号'),
    inputDigest: digest(rawExport.inputDigest, '导出输入摘要'), resultDigest: digest(rawExport.resultDigest, '导出结果摘要'), createdAt: time(rawExport.createdAt, '导出时间') }
  if (exportRef.checkId !== exportCheckId || exportRef.inputDigest !== inputDigest) fail('导出引用或输入摘要一致性')
  const manifest: HandoffManifest = { contractVersion: HANDOFF_CONTRACT_VERSION, objectName: rawManifest.objectName,
    ...(confirmedLevel !== undefined ? { confirmedLevel } : {}), materialCount, sheetCount, export: exportRef }
  return { handoffId, kind: HANDOFF_KIND, taskId, revision, objectIndex, resourceVersion, exportCheckId, inputDigest, resultDigest, manifest, createdAt }
}

export async function requestTaskHandoff(taskId: string, input: TaskHandoffInput, signal?: AbortSignal) {
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/handoffs', { method: 'POST', apiRoot: ROOT, body: input, signal })
}
export async function getTaskHandoff(taskId: string, handoffId: string, signal?: AbortSignal) {
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/handoffs/' + encodeURIComponent(handoffId), { apiRoot: ROOT, signal })
}

export type HandoffFailureKind = 'blocked' | 'conflict' | 'archived' | 'export_required' | 'quota' | 'invalid' | 'not_found' | 'unavailable' | 'failed'
export type HandoffPhase = 'idle' | 'preparing' | 'running' | 'ready' | 'error' | 'blocked'
export interface PlatformHandoffState {
  phase: HandoffPhase; busy: boolean; error: string; failureKind?: HandoffFailureKind;
  handoff?: TaskHandoffRecord; origin?: 'live' | 'archive'; checkedDraftFingerprint?: string;
}
export interface HandoffFailure { kind: HandoffFailureKind; phase: 'error' | 'blocked'; message: string }
/** 将前置拒绝、缺少同版本导出、修订冲突、上限、权限和服务失败分开；任何失败都不生成假清单或沿用旧结果。 */
export function handoffFailure(error: unknown): HandoffFailure {
  if (error instanceof CheckBlockedError) {
    const conflict = error.code === 'conflict' || error.code === 'save_failed' && /版本冲突|冲突/.test(error.message)
    return { kind: conflict ? 'conflict' : 'blocked', phase: 'blocked', message: error.message }
  }
  if (error instanceof HandoffContractError) return { kind: 'invalid', phase: 'error', message: error.message + ' 本次没有生成可信清单，请稍后从平台重读或手工核对。' }
  const quota = quotaExceededMessage(error)
  if (quota && error instanceof ApiError && error.code === 'quota_exceeded') return { kind: 'quota', phase: 'error', message: quota }
  if (error instanceof ApiError) {
    if (isTaskArchivedError(error)) return { kind: 'archived', phase: 'error', message: taskArchivedMessage('本次送审清单冻结') + ' 不把归档任务当作已冻结、已提交、已受理或办理状态改变。' }
    if (error.code === 'export_required') return { kind: 'export_required', phase: 'error', message: '缺少同任务、同修订、同对象、同资源版本的成功导出归档，本次未冻结送审清单，也未自行生成假清单。请先完成导出前预检并导出草稿，取得平台导出归档编号后再冻结。' }
    if (error.code === 'revision_conflict') { const current = error.details.currentRevision; return { kind: 'conflict', phase: 'error', message: '任务版本已变化' + (typeof current === 'number' ? '（平台当前第 ' + current + ' 版）' : '') + '，未冻结送审清单。请重新核对当前平台版本后手动重试；不沿用旧清单或把旧修订当当前。' } }
    if (error.code === 'resource_version_mismatch') return { kind: 'conflict', phase: 'error', message: '任务资源版本已变化，旧导出归档不能复用于当前清单；本次未冻结送审清单，也未写入任务或草稿。' }
    if (error.code === 'storage_unavailable' || error.status === 503) return { kind: 'unavailable', phase: 'error', message: '平台清单存储暂不可用，本次未确认生成送审清单，不显示为已冻结或提交成功。请稍后手动重试。' }
    if (error.code === 'invalid_input' || error.status === 400) return { kind: 'invalid', phase: 'error', message: '平台未接受本次送审清单请求（请求含非法字段或当前草稿无法解码），本次未生成清单，也未修改草稿或正式案件。' }
    if (error.code === 'not_found' || error.status === 404) return { kind: 'not_found', phase: 'error', message: '平台任务或送审清单不存在、已失效，或不属于当前账号单位；本次未取得可信清单，也未修改任何办理状态。' }
    if (error.code === 'authentication_required' || error.status === 401) return { kind: 'unavailable', phase: 'error', message: '登录状态已失效，本次未取得送审清单；请重新登录后再试，不显示为已冻结或已提交。' }
    if (error.code === 'permission_denied' || error.status === 403) return { kind: 'unavailable', phase: 'error', message: '当前账号无权访问此任务或送审清单，本次未取得可信结果。' }
    return { kind: error.status >= 500 ? 'unavailable' : 'failed', phase: 'error', message: '送审清单未完成：' + (error.message || '平台拒绝了本次请求') + '。本次未确认冻结清单，不显示为提交回执。' }
  }
  if (error instanceof TypeError) return { kind: 'unavailable', phase: 'error', message: '无法连接平台或未取得完整响应，本次冻结结果未确认；不显示为已生成清单或提交成功。响应丢失不保证未产生归档，请先在平台核对后再决定是否手动重试。' }
  return { kind: 'failed', phase: 'error', message: error instanceof Error && error.message ? error.message : '送审清单未完成，本次没有可信结果。' }
}

export interface PlatformHandoffOptions {
  prepare: () => Promise<PlatformCheckTarget>
  onState?: (state: PlatformHandoffState) => void
  runHandoff?: typeof requestTaskHandoff
  getHandoff?: typeof getTaskHandoff
}
function initialHandoffState(): PlatformHandoffState { return { phase: 'idle', busy: false, error: '' } }
/**
 * 用途 管理只读冻结送审清单的同步 POST、已有归档 GET 和失败分类；不提交、不写草稿/任务/风险/正式案件。
 * 参数 options 提供既有保存闸门与可替换 API；返回值控制器。
 */
export class PlatformHandoffController {
  private state: PlatformHandoffState = initialHandoffState()
  private readonly options: PlatformHandoffOptions
  private readonly runApi: typeof requestTaskHandoff
  private readonly getApi: typeof getTaskHandoff
  private controller?: AbortController
  private disposed = false
  constructor(options: PlatformHandoffOptions) {
    this.options = options; this.runApi = options.runHandoff ?? requestTaskHandoff; this.getApi = options.getHandoff ?? getTaskHandoff; this.emit()
  }
  private emit() { this.options.onState?.({ ...this.state, ...(this.state.handoff ? { handoff: structuredClone(this.state.handoff) } : {}) }) }
  private update(next: PlatformHandoffState) { this.state = next; this.emit() }
  private abort() { this.controller?.abort(); this.controller = new AbortController(); return this.controller }
  attachTask() { this.abort(); this.update(initialHandoffState()) }
  /** 先经既有保存闸门确认已保存/无冲突/资源一致，再同步 POST；失败清掉本次候选，不展示旧清单冒充本次结果。 */
  async freeze(draftFingerprint: string): Promise<boolean> {
    if (this.disposed || this.state.busy) return false
    const controller = this.abort()
    this.update({ phase: 'preparing', busy: true, error: '' })
    let target: PlatformCheckTarget
    try { target = await this.options.prepare() } catch (error) {
      if (this.disposed || controller.signal.aborted) return false
      const failure = handoffFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, failureKind: failure.kind }); return false
    }
    if (this.disposed || controller.signal.aborted) return false
    this.update({ phase: 'running', busy: true, error: '' })
    try {
      const raw = await this.runApi(target.taskId, { expectedRevision: target.revision, objectIndex: target.objectIndex }, controller.signal)
      if (this.disposed || controller.signal.aborted) return false
      const handoff = validateTaskHandoff(raw, { taskId: target.taskId, revision: target.revision, objectIndex: target.objectIndex, resourceVersion: target.resourceVersion })
      this.update({ phase: 'ready', busy: false, error: '', handoff, origin: 'live', checkedDraftFingerprint: draftFingerprint }); return true
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return false
      const failure = handoffFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, failureKind: failure.kind }); return false
    }
  }
  /** GET 仅重读不可变历史清单；旧修订仍可读，但不冒充当前版本或提交回执。 */
  async loadArchived(taskId: string, handoffId: string): Promise<boolean> {
    if (this.disposed || this.state.busy || !taskId || !handoffId) return false
    const controller = this.abort()
    this.update({ phase: 'preparing', busy: true, error: '' })
    try {
      const raw = await this.getApi(taskId, handoffId, controller.signal)
      if (this.disposed || controller.signal.aborted) return false
      const handoff = validateTaskHandoff(raw, { taskId, handoffId })
      this.update({ phase: 'ready', busy: false, error: '', handoff, origin: 'archive', checkedDraftFingerprint: undefined }); return true
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return false
      const failure = handoffFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, failureKind: failure.kind }); return false
    }
  }
  dispose() { this.disposed = true; this.controller?.abort() }
}
