import { ApiError, api, isAbort } from '../../lib/api.ts'
import { CheckBlockedError, type PlatformCheckTarget } from './platformChecks.ts'
import type { Guide } from './fields.ts'
import { quotaExceededMessage } from './platformQuotas.ts'

const ROOT = '/api' as const
const TASKS = '/operator/filing-assistant/tasks'
const SHA256 = /^[0-9a-f]{64}$/
const CONTROL = /[\u0000-\u001f\u007f]/
export const DEEP_CHECK_KIND = 'deep_check' as const
export const DEEP_CHECK_STATUSES = ['complete', 'partial'] as const
export const DEEP_CHECK_MAX = { gaps: 500, conclusions: 500, issues: 2000, evidence: 32 } as const

export type DeepCheckStatus = typeof DEEP_CHECK_STATUSES[number]
export type DeepCheckIssue = {
  issueId: string; ruleId?: string; code?: string; field?: string; subject?: string; place?: string;
  kind: string; status: string; message: string; source: string; expected?: string; actual?: string;
  wrong?: string; correct?: string; evidence: DeepCheckEvidence[];
}
export type DeepCheckEvidence = {
  attachmentId?: string; fileName?: string; scopeId?: string; location?: string; quote?: string; kind?: string;
  highlightSnippet?: string; anchorRole?: string; visualRegionId?: string; wordAnchor?: DeepCheckWordAnchor;
}
export type DeepCheckWordAnchor = { paragraph?: number; table?: number; row?: number; column?: number; tableIndex?: number; rawRow?: number; rawCol?: number }
export type DeepCheckGap = { kind?: string; reason: string; attachmentId?: string; fileName?: string; scopeId?: string; location?: string }
export type DeepCheckCoverage = {
  status: DeepCheckStatus; gaps: DeepCheckGap[]; limitations: string[]; reviewed: number; unresolved: number; materialNotice?: string;
}
export type DeepCheckConclusion = {
  id: string; domain?: string; domainLabel?: string; title: string; conclusion: string; reason?: string; change?: string;
  ruleIds?: string[]; sources?: string[]; evidence: DeepCheckEvidence[];
}
/** POST 与 GET 的不可变只读归档；status 仅表示执行覆盖完整度，不是通过/未通过结论。 */
export type TaskDeepCheckRecord = {
  checkId: string; kind: typeof DEEP_CHECK_KIND; taskId: string; revision: number; objectIndex: number;
  resourceVersion: string; inputDigest: string; resultDigest: string; status: DeepCheckStatus;
  coverage: DeepCheckCoverage; conclusions: DeepCheckConclusion[]; issues: DeepCheckIssue[]; createdAt: string;
}
export type TaskDeepCheckInput = { expectedRevision: number; objectIndex?: number }
export type DeepCheckExpected = { taskId: string; revision?: number; objectIndex?: number; resourceVersion?: string; checkId?: string }

export class DeepCheckContractError extends Error { constructor(message: string) { super(message); this.name = 'DeepCheckContractError' } }
function isRecord(value: unknown): value is Record<string, unknown> { return value !== null && typeof value === 'object' && !Array.isArray(value) }
function fail(label: string): never { throw new DeepCheckContractError('深度自查' + label + '格式无效或不属于本次请求，未采用该结果。') }
function record(value: unknown, label: string) { if (!isRecord(value)) fail(label); return value }
function noUnknown(value: Record<string, unknown>, keys: string[], label: string) {
  if (Object.keys(value).some(key => !keys.includes(key))) fail(label + '（含未知字段）')
}
function required(value: unknown, label: string, allowEmpty = false): string {
  if (typeof value !== 'string' || (!allowEmpty && !value.trim())) fail(label)
  return value
}
function optional(value: unknown, label: string): string | undefined {
  if (value === undefined) return undefined
  if (typeof value !== 'string') fail(label)
  return value
}
function digest(value: unknown, label: string) { if (typeof value !== 'string' || !SHA256.test(value)) fail(label); return value }
function count(value: unknown, label: string) { if (!Number.isInteger(value) || Number(value) < 0) fail(label); return Number(value) }
function optionalInt(value: unknown, label: string) {
  if (value === undefined) return undefined
  if (!Number.isInteger(value) || Number(value) < 0) fail(label)
  return Number(value)
}
function stringList(value: unknown, label: string): string[] {
  if (!Array.isArray(value) || value.some(item => typeof item !== 'string')) fail(label)
  return [...value as string[]]
}
function optionalStringList(value: unknown, label: string): string[] | undefined {
  return value === undefined ? undefined : stringList(value, label)
}
function evidence(raw: unknown): DeepCheckEvidence {
  const value = record(raw, '证据')
  noUnknown(value, ['attachmentId', 'fileName', 'scopeId', 'location', 'quote', 'kind', 'highlightSnippet', 'anchorRole', 'visualRegionId', 'wordAnchor'], '证据')
  const item: DeepCheckEvidence = {}
  for (const key of ['attachmentId', 'fileName', 'scopeId', 'location', 'quote', 'kind', 'highlightSnippet', 'anchorRole', 'visualRegionId'] as const) {
    const read = optional(value[key], '证据 ' + key); if (read !== undefined) item[key] = read
  }
  if (value.wordAnchor !== undefined) {
    const anchor = record(value.wordAnchor, 'Word 定位')
    noUnknown(anchor, ['paragraph', 'table', 'row', 'column', 'tableIndex', 'rawRow', 'rawCol'], 'Word 定位')
    const read: DeepCheckWordAnchor = {}
    for (const key of ['paragraph', 'table', 'row', 'column', 'tableIndex', 'rawRow', 'rawCol'] as const) {
      const index = optionalInt(anchor[key], 'Word 定位 ' + key); if (index !== undefined) read[key] = index
    }
    if (Object.keys(read).length) item.wordAnchor = read
  }
  return item
}
function evidenceList(raw: unknown, label: string): DeepCheckEvidence[] {
  if (!Array.isArray(raw) || raw.length > DEEP_CHECK_MAX.evidence) fail(label)
  return raw.map(evidence)
}
function gap(raw: unknown): DeepCheckGap {
  const value = record(raw, '覆盖缺口')
  noUnknown(value, ['kind', 'reason', 'attachmentId', 'fileName', 'scopeId', 'location'], '覆盖缺口')
  const item: DeepCheckGap = { reason: required(value.reason, '覆盖缺口原因', true) }
  for (const key of ['kind', 'attachmentId', 'fileName', 'scopeId', 'location'] as const) {
    const read = optional(value[key], '覆盖缺口 ' + key); if (read !== undefined) item[key] = read
  }
  return item
}
function conclusion(raw: unknown): DeepCheckConclusion {
  const value = record(raw, '结论')
  noUnknown(value, ['id', 'domain', 'domainLabel', 'title', 'conclusion', 'reason', 'change', 'ruleIds', 'sources', 'evidence'], '结论')
  const item: DeepCheckConclusion = { id: required(value.id, '结论编号'), title: required(value.title, '结论标题'),
    conclusion: required(value.conclusion, '结论正文'), evidence: evidenceList(value.evidence, '结论证据') }
  for (const key of ['domain', 'domainLabel', 'reason', 'change'] as const) {
    const read = optional(value[key], '结论 ' + key); if (read !== undefined) item[key] = read
  }
  const ruleIds = optionalStringList(value.ruleIds, '结论规则'); if (ruleIds !== undefined) item.ruleIds = ruleIds
  const sources = optionalStringList(value.sources, '结论来源'); if (sources !== undefined) item.sources = sources
  return item
}
function issue(raw: unknown): DeepCheckIssue {
  const value = record(raw, '问题')
  noUnknown(value, ['issueId', 'ruleId', 'code', 'field', 'subject', 'place', 'kind', 'status', 'message', 'source', 'expected', 'actual', 'wrong', 'correct', 'evidence'], '问题')
  const item: DeepCheckIssue = { issueId: required(value.issueId, '问题编号'), kind: required(value.kind, '问题种类'),
    status: required(value.status, '问题状态'), message: required(value.message, '问题说明'),
    source: required(value.source, '问题来源', true), evidence: evidenceList(value.evidence, '问题证据') }
  for (const key of ['ruleId', 'code', 'field', 'subject', 'place', 'expected', 'actual', 'wrong', 'correct'] as const) {
    const read = optional(value[key], '问题 ' + key); if (read !== undefined) item[key] = read
  }
  return item
}
/**
 * 用途 严格校验平台深度自查只读投影，核对任务/修订/对象/资源版本与状态/覆盖计数；不推断通过或已修正。
 * 参数 raw 为 POST/GET 响应，expected 为请求前可信目标（GET 只核对 taskId/checkId）。
 * 返回值 规范化不可变结果；任何未知字段、错归属、错状态、超界或矛盾覆盖结构都拒绝采用。
 */
export function validateTaskDeepCheck(raw: unknown, expected: DeepCheckExpected): TaskDeepCheckRecord {
  const value = record(raw, '响应')
  noUnknown(value, ['checkId', 'kind', 'taskId', 'revision', 'objectIndex', 'resourceVersion', 'inputDigest', 'resultDigest', 'status', 'coverage', 'conclusions', 'issues', 'createdAt'], '响应')
  const checkId = required(value.checkId, '检查编号')
  if (checkId.length > 128 || CONTROL.test(checkId)) fail('检查编号')
  if (value.kind !== DEEP_CHECK_KIND) fail('类型')
  const taskId = required(value.taskId, '任务编号')
  if (taskId !== expected.taskId) throw new DeepCheckContractError('深度自查结果属于其他任务，未采用。')
  if (expected.checkId !== undefined && checkId.toLowerCase() !== expected.checkId.toLowerCase()) throw new DeepCheckContractError('深度自查归档编号与所请求记录不一致，未采用。')
  const revision = count(value.revision, '任务修订'); if (revision <= 0) fail('任务修订')
  if (expected.revision !== undefined && revision !== expected.revision) throw new DeepCheckContractError('深度自查结果不是本次已保存修订，未采用该结果。')
  const objectIndex = count(value.objectIndex, '对象序号')
  if (expected.objectIndex !== undefined && objectIndex !== expected.objectIndex) throw new DeepCheckContractError('深度自查结果不是本次请求的定级对象，未采用该结果。')
  const resourceVersion = required(value.resourceVersion, '资源版本')
  if (expected.resourceVersion !== undefined && resourceVersion !== expected.resourceVersion) throw new DeepCheckContractError('深度自查结果使用的资源版本与本次任务不一致，未采用该结果。')
  const inputDigest = digest(value.inputDigest, '输入摘要'), resultDigest = digest(value.resultDigest, '结果摘要')
  const createdAt = required(value.createdAt, '检查时间'); if (!Number.isFinite(Date.parse(createdAt))) fail('检查时间')
  if (value.status !== 'complete' && value.status !== 'partial') fail('执行状态')
  const status: DeepCheckStatus = value.status
  const cov = record(value.coverage, '覆盖范围')
  noUnknown(cov, ['status', 'gaps', 'limitations', 'reviewed', 'unresolved', 'materialNotice'], '覆盖范围')
  if (cov.status !== status) fail('覆盖状态与执行状态')
  if (!Array.isArray(cov.gaps) || cov.gaps.length > DEEP_CHECK_MAX.gaps) fail('覆盖缺口列表')
  const gaps = cov.gaps.map(gap)
  const limitations = stringList(cov.limitations, '质量限制')
  const reviewed = count(cov.reviewed, '已查数量'), unresolved = count(cov.unresolved, '未解决数量')
  if (unresolved > reviewed) fail('未解决数量')
  if (status === 'complete' && (gaps.length > 0 || limitations.length > 0)) fail('完整覆盖状态与缺口')
  const materialNotice = optional(cov.materialNotice, '材料提示')
  const coverage: DeepCheckCoverage = { status, gaps, limitations, reviewed, unresolved, ...(materialNotice !== undefined ? { materialNotice } : {}) }
  if (!Array.isArray(value.conclusions) || value.conclusions.length > DEEP_CHECK_MAX.conclusions) fail('结论列表')
  if (!Array.isArray(value.issues) || value.issues.length > DEEP_CHECK_MAX.issues) fail('问题列表')
  return { checkId, kind: DEEP_CHECK_KIND, taskId, revision, objectIndex, resourceVersion, inputDigest, resultDigest, status,
    coverage, conclusions: value.conclusions.map(conclusion), issues: value.issues.map(issue), createdAt }
}

export async function requestTaskDeepCheck(taskId: string, input: TaskDeepCheckInput, signal?: AbortSignal) {
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/deep-checks', { method: 'POST', apiRoot: ROOT, body: input, signal })
}
export async function getTaskDeepCheck(taskId: string, checkId: string, signal?: AbortSignal) {
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/deep-checks/' + encodeURIComponent(checkId), { apiRoot: ROOT, signal })
}

/** 证据/材料定位文本：只使用服务端公开投影的位置与文件名，不虚构审核内部路径。 */
export function deepCheckEvidenceLocation(item: DeepCheckEvidence) {
  const anchor = item.wordAnchor
  let word = ''
  if (anchor) {
    const parts: string[] = []
    if (anchor.paragraph !== undefined) parts.push('段落 ' + anchor.paragraph)
    if (anchor.table !== undefined) parts.push('表 ' + anchor.table)
    if (anchor.row !== undefined) parts.push('行 ' + anchor.row)
    if (anchor.column !== undefined) parts.push('列 ' + anchor.column)
    if (anchor.tableIndex !== undefined) parts.push('表序号 ' + anchor.tableIndex)
    if (anchor.rawRow !== undefined) parts.push('原始行 ' + anchor.rawRow)
    if (anchor.rawCol !== undefined) parts.push('原始列 ' + anchor.rawCol)
    if (parts.length) word = 'Word ' + parts.join(' / ')
  }
  return [item.fileName, item.attachmentId ? '附件 ' + item.attachmentId : '', item.location, item.scopeId, item.kind, item.anchorRole, word,
    item.visualRegionId ? '视觉区域 ' + item.visualRegionId : ''].filter((part): part is string => !!part?.trim()).join(' · ')
}
export function deepCheckGapLocation(item: DeepCheckGap) {
  return [item.fileName, item.attachmentId ? '附件 ' + item.attachmentId : '', item.location, item.scopeId].filter((part): part is string => !!part?.trim()).join(' · ')
}
/** 仅当字段存在且结果对象就是当前对象时返回可定位字段；否则返回空，由界面展示章节/材料定位。 */
export function deepCheckIssueField(issue: DeepCheckIssue, guides: Map<string, Guide>, resultObjectIndex: number, currentObjectIndex: number) {
  if (!issue.field || resultObjectIndex !== currentObjectIndex) return undefined
  const guide = guides.get(issue.field)
  return guide ? { fieldId: issue.field, section: guide.section || issue.field } : undefined
}

export type DeepCheckFailureKind = 'blocked' | 'conflict' | 'quota' | 'invalid' | 'failed' | 'timeout' | 'unavailable'
export type DeepCheckPhase = 'idle' | 'preparing' | 'running' | 'ready' | 'error' | 'blocked' | 'canceled'
export interface PlatformDeepCheckState {
  phase: DeepCheckPhase; busy: boolean; error: string; failureKind?: DeepCheckFailureKind;
  result?: TaskDeepCheckRecord; origin?: 'live' | 'archive'; checkedDraftFingerprint?: string;
}
export interface DeepCheckFailure { kind: DeepCheckFailureKind; phase: 'error' | 'blocked'; message: string }
/** 将网络、服务、超时、配额、版本冲突和协议失败分开；任何失败都不返回通过或旧结果。 */
export function deepCheckFailure(error: unknown): DeepCheckFailure {
  if (error instanceof CheckBlockedError) {
    const conflict = error.code === 'conflict' || error.code === 'save_failed' && /版本冲突|冲突/.test(error.message)
    return { kind: conflict ? 'conflict' : 'blocked', phase: 'blocked', message: error.message }
  }
  if (error instanceof DeepCheckContractError) return { kind: 'invalid', phase: 'error', message: error.message + ' 本次没有可信检查结论，不显示为通过或已修正。' }
  const quota = quotaExceededMessage(error)
  if (quota && error instanceof ApiError && error.code === 'quota_exceeded') return { kind: 'quota', phase: 'error', message: quota }
  if (error instanceof ApiError) {
    if (error.code === 'reviewer_timeout' || error.code === 'assistant_timeout' || error.status === 504) return { kind: 'timeout', phase: 'error', message: '深度自查超时，本次未取得可信结果；不会显示为完成、通过或已修正。平台不保存失败记录，可稍后手动重新自查。' }
    if (error.code === 'reviewer_unavailable' || error.code === 'assistant_unavailable' || error.status === 503) return { kind: 'unavailable', phase: 'error', message: '深度自查服务暂不可用，本次未执行完成，也没有可信结果；不会显示为通过或已修正。平台未保存本次失败记录，请稍后手动重试。' }
    if (error.code === 'reviewer_failed' || error.code === 'assistant_failed' || error.status === 502) return { kind: 'failed', phase: 'error', message: '深度自查技术失败或返回无效结果，本次没有可信结论；不会把失败或技术缺口显示为通过、完成或已修正。平台未保存本次失败记录。' }
    if (error.code === 'revision_conflict') return { kind: 'conflict', phase: 'error', message: '任务版本已变化，本次深度自查未完成，也未取得可信结果。请重新核对当前平台版本后再手动自查；不沿用旧结论。' }
    if (error.code === 'invalid_input') return { kind: 'invalid', phase: 'error', message: '平台未接受本次深度自查请求（请求或草稿结构无效），本次未完成、未保存检查记录；不会显示为通过。' }
    if (error.code === 'not_found' || error.status === 404) return { kind: 'failed', phase: 'error', message: '平台任务或深度自查归档不存在、已失效，或不属于当前账号单位；本次未取得结果。' }
    if (error.code === 'authentication_required' || error.status === 401) return { kind: 'unavailable', phase: 'error', message: '登录状态已失效，本次深度自查未取得结果；请重新登录后再试，不显示为通过。' }
    if (error.code === 'permission_denied' || error.status === 403) return { kind: 'unavailable', phase: 'error', message: '当前账号无权访问此任务或深度自查归档，本次未取得结果。' }
    if (error.code === 'extraction_busy' || error.code === 'reviewer_busy' || error.status === 429) return { kind: 'unavailable', phase: 'error', message: '深度自查服务正忙，本次未取得结果；请稍后手动重试，不把繁忙当通过。' }
    return { kind: error.status >= 500 ? 'unavailable' : 'failed', phase: 'error', message: '深度自查未完成：' + (error.message || '平台拒绝了本次请求') + '。本次没有可信结论，不显示为通过或已修正。' }
  }
  if (error instanceof TypeError) return { kind: 'unavailable', phase: 'error', message: '无法连接平台或未取得完整响应，本次深度自查结果未确认；不显示为完成、通过或已修正。失败响应不保证未产生归档，请先在平台核对后再决定是否手动重试。' }
  return { kind: 'failed', phase: 'error', message: error instanceof Error && error.message ? error.message : '深度自查未完成，本次没有可信结论。' }
}

export interface PlatformDeepCheckOptions {
  prepare: () => Promise<PlatformCheckTarget>
  onState?: (state: PlatformDeepCheckState) => void
  runCheck?: typeof requestTaskDeepCheck
  getCheck?: typeof getTaskDeepCheck
}
function initialDeepCheckState(): PlatformDeepCheckState { return { phase: 'idle', busy: false, error: '' } }
/**
 * 用途 管理只读深度自查的一次 POST、取消、失败分类及已存档 GET；绝不写入草稿/正式案件，不改变任务修订或风险。
 * 参数 options 提供现有可信保存闸门与可替换 API；返回值控制器。
 */
export class PlatformDeepCheckController {
  private state: PlatformDeepCheckState = initialDeepCheckState()
  private readonly options: PlatformDeepCheckOptions
  private readonly runApi: typeof requestTaskDeepCheck
  private readonly getApi: typeof getTaskDeepCheck
  private controller?: AbortController
  private disposed = false
  constructor(options: PlatformDeepCheckOptions) {
    this.options = options; this.runApi = options.runCheck ?? requestTaskDeepCheck; this.getApi = options.getCheck ?? getTaskDeepCheck; this.emit()
  }
  private emit() { this.options.onState?.({ ...this.state, ...(this.state.result ? { result: structuredClone(this.state.result) } : {}) }) }
  private update(next: PlatformDeepCheckState) { this.state = next; this.emit() }
  private abort() { this.controller?.abort(); this.controller = new AbortController(); return this.controller }
  attachTask() { this.abort(); this.update(initialDeepCheckState()) }
  /** 提交前只经既有保存闸门；成功才 POST。运行中取消仅停止等待，不声称服务器未处理。 */
  async runCheck(draftFingerprint: string): Promise<boolean> {
    if (this.disposed || this.state.busy) return false
    const controller = this.abort()
    this.update({ phase: 'preparing', busy: true, error: '' })
    let target: PlatformCheckTarget
    try { target = await this.options.prepare() } catch (error) {
      if (this.disposed || controller.signal.aborted) return false
      const failure = deepCheckFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, failureKind: failure.kind }); return false
    }
    if (this.disposed || controller.signal.aborted) return false
    this.update({ phase: 'running', busy: true, error: '' })
    try {
      const raw = await this.runApi(target.taskId, { expectedRevision: target.revision, objectIndex: target.objectIndex }, controller.signal)
      if (this.disposed || controller.signal.aborted) return false
      const result = validateTaskDeepCheck(raw, { taskId: target.taskId, revision: target.revision, objectIndex: target.objectIndex, resourceVersion: target.resourceVersion })
      this.update({ phase: 'ready', busy: false, error: '', result, origin: 'live', checkedDraftFingerprint: draftFingerprint }); return true
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return false
      const failure = deepCheckFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, failureKind: failure.kind }); return false
    }
  }
  cancel() {
    if (this.disposed || !this.state.busy) return
    this.controller?.abort()
    this.update({ phase: 'canceled', busy: false, error: '已取消等待本次深度自查；平台可能仍在处理，本次未取得结果，不会显示为完成、通过或已修正。' })
  }
  /** GET只重读当时不可变归档，不冒充本次新检查，不改变当前任务/草稿。 */
  async loadArchived(taskId: string, checkId: string): Promise<boolean> {
    if (this.disposed || this.state.busy || !taskId || !checkId) return false
    const controller = this.abort()
    this.update({ phase: 'preparing', busy: true, error: '' })
    try {
      const raw = await this.getApi(taskId, checkId, controller.signal)
      if (this.disposed || controller.signal.aborted) return false
      const result = validateTaskDeepCheck(raw, { taskId, checkId })
      this.update({ phase: 'ready', busy: false, error: '', result, origin: 'archive', checkedDraftFingerprint: undefined }); return true
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return false
      const failure = deepCheckFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, failureKind: failure.kind }); return false
    }
  }
  dispose() { this.disposed = true; this.controller?.abort() }
}
