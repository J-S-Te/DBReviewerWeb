import { ApiError, apiResponse, isAbort, params } from '../../lib/api.ts'
import type { PlatformCheckTarget } from './platformChecks.ts'
import { deepCheckFailure, type DeepCheckFailureKind } from './platformDeepChecks.ts'

const ROOT = '/api' as const, TASKS = '/operator/filing-assistant/tasks'
export const DEEP_CHECK_JOB_STATUSES = ['queued', 'running', 'succeeded', 'failed', 'cancelled'] as const
export type DeepCheckJobStatus = typeof DEEP_CHECK_JOB_STATUSES[number]
export const DEEP_CHECK_JOB_ERROR_CODES = ['assistant_unavailable', 'assistant_timeout', 'assistant_failed', 'reviewer_unavailable', 'reviewer_timeout', 'reviewer_failed', 'task_archived', 'task_unavailable', 'quota_exceeded', 'storage_unavailable', 'invalid_draft', 'worker_interrupted', 'internal_error'] as const
export type DeepCheckJobErrorCode = typeof DEEP_CHECK_JOB_ERROR_CODES[number]
export const DEEP_CHECK_JOB_POLL_INTERVAL_MS = 1500
export const DEEP_CHECK_JOB_RETRY_BASE_MS = 1000
export const DEEP_CHECK_JOB_RETRY_MAX_MS = 8000
export const DEEP_CHECK_JOB_MAX_TRANSIENT_RETRIES = 4
export const DEEP_CHECK_JOB_TERMINAL = new Set<DeepCheckJobStatus>(['succeeded', 'failed', 'cancelled'])
const UUID = /^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/
export function isDeepCheckJobUUID(value: string) { return UUID.test(value) }
const CONTROL = /[\x00-\x1f\x7f]/
const REQUIRED_JOB_KEYS = ['jobId', 'taskId', 'revision', 'objectIndex', 'resourceVersion', 'status', 'cancelRequested', 'attempts', 'createdAt', 'updatedAt'] as const
const OPTIONAL_JOB_KEYS = ['startedAt', 'finishedAt', 'checkId', 'errorCode'] as const
/** 后台深度自查作业的公开元数据；不含进度百分比、正文、证据、提示词或上游原文。 */
export type TaskDeepCheckJob = {
  jobId: string; taskId: string; revision: number; objectIndex: number; resourceVersion: string; status: DeepCheckJobStatus;
  cancelRequested: boolean; attempts: number; createdAt: string; updatedAt: string; startedAt?: string; finishedAt?: string; checkId?: string; errorCode?: DeepCheckJobErrorCode;
}
export interface DeepCheckJobInput { expectedRevision: number; objectIndex?: number }
export interface DeepCheckJobCreateResult { job: TaskDeepCheckJob; created: boolean }
export interface DeepCheckJobPage { items: TaskDeepCheckJob[]; nextCursor?: string }
export interface DeepCheckJobListQuery { limit?: number; cursor?: string }
export interface DeepCheckJobExpected { taskId: string; jobId?: string; revision?: number; objectIndex?: number; resourceVersion?: string }
export class DeepCheckJobContractError extends Error { constructor(message: string) { super(message); this.name = 'DeepCheckJobContractError' } }
function bad(label: string): never { throw new DeepCheckJobContractError('深度自查作业响应不合约：' + label + '；未采用该响应。') }
function isRecord(value: unknown): value is Record<string, unknown> { return value !== null && typeof value === 'object' && !Array.isArray(value) }
function iso(value: unknown, label: string) { if (typeof value !== 'string' || !value.trim() || !Number.isFinite(Date.parse(value))) bad(label + '不是有效时间'); return value }
function integer(value: unknown, label: string, min: number, max: number) { if (!Number.isInteger(value) || Number(value) < min || Number(value) > max) bad(label + '超出范围'); return Number(value) }
async function responseObject(response: Response, status: number): Promise<Record<string, unknown>> {
  if (response.status !== status) throw new DeepCheckJobContractError('深度自查作业响应 HTTP 状态不是 ' + status + '；未采用该响应。')
  let raw: unknown; try { raw = await response.json() } catch { bad('响应体不是有效 JSON') }
  if (!isRecord(raw)) bad('响应体不是对象'); return raw
}
/**
 * 用途 严格校验 deep-check-jobs 单个作业：exact白名单、UUID、固定修订对象资源版本、状态/取消布尔、尝试次数、安全错误码与终态字段组合。
 * 参数 raw 为平台响应，expected 可绑定当前任务/作业/目标；任何未知状态/字段、越界或自相矛盾均整体拒绝。返回值独立作业投影。
 */
export function validateTaskDeepCheckJob(raw: unknown, expected: DeepCheckJobExpected): TaskDeepCheckJob {
  if (!isRecord(raw)) bad('作业不是对象'); const allowed = new Set<string>([...REQUIRED_JOB_KEYS, ...OPTIONAL_JOB_KEYS]); for (const key of Object.keys(raw)) if (!allowed.has(key)) bad('未知字段 ' + key); for (const key of REQUIRED_JOB_KEYS) if (!(key in raw)) bad('缺少字段 ' + key)
  if (typeof raw.jobId !== 'string' || !UUID.test(raw.jobId)) bad('jobId 必须为合法 UUID'); if (typeof raw.taskId !== 'string' || !UUID.test(raw.taskId)) bad('taskId 必须为合法 UUID')
  const jobId = raw.jobId.toLowerCase(), taskId = raw.taskId.toLowerCase()
  if (taskId !== expected.taskId.toLowerCase()) throw new DeepCheckJobContractError('深度自查作业属于其他任务，未采用。')
  if (expected.jobId !== undefined && jobId !== expected.jobId.toLowerCase()) throw new DeepCheckJobContractError('轮询/取消响应不是所请求的 jobId，未采用。')
  const revision = integer(raw.revision, 'revision', 1, Number.MAX_SAFE_INTEGER), objectIndex = integer(raw.objectIndex, 'objectIndex', 0, 1_000_000)
  if (expected.revision !== undefined && revision !== expected.revision) throw new DeepCheckJobContractError('深度自查作业修订与创建时不一致，未采用。')
  if (expected.objectIndex !== undefined && objectIndex !== expected.objectIndex) throw new DeepCheckJobContractError('深度自查作业对象序号与创建时不一致，未采用。')
  if (typeof raw.resourceVersion !== 'string' || !raw.resourceVersion.trim() || raw.resourceVersion.length > 128 || CONTROL.test(raw.resourceVersion)) bad('resourceVersion 格式无效')
  if (expected.resourceVersion !== undefined && raw.resourceVersion !== expected.resourceVersion) throw new DeepCheckJobContractError('深度自查作业资源版本与创建时不一致，未采用。')
  if (typeof raw.status !== 'string' || !(DEEP_CHECK_JOB_STATUSES as readonly string[]).includes(raw.status)) bad('未知作业状态'); const status = raw.status as DeepCheckJobStatus
  if (typeof raw.cancelRequested !== 'boolean') bad('cancelRequested 必须为布尔值'); if (!Number.isInteger(raw.attempts) || Number(raw.attempts) < 0 || Number(raw.attempts) > 16) bad('attempts 必须为0..16整数')
  const createdAt = iso(raw.createdAt, 'createdAt'), updatedAt = iso(raw.updatedAt, 'updatedAt'), startedAt = raw.startedAt === undefined ? undefined : iso(raw.startedAt, 'startedAt'), finishedAt = raw.finishedAt === undefined ? undefined : iso(raw.finishedAt, 'finishedAt')
  let checkId: string | undefined, errorCode: DeepCheckJobErrorCode | undefined
  if (raw.checkId !== undefined) { if (typeof raw.checkId !== 'string' || !UUID.test(raw.checkId)) bad('checkId 必须为合法 UUID'); checkId = raw.checkId.toLowerCase() }
  if (raw.errorCode !== undefined) { if (typeof raw.errorCode !== 'string' || !(DEEP_CHECK_JOB_ERROR_CODES as readonly string[]).includes(raw.errorCode)) bad('未知安全错误码'); errorCode = raw.errorCode as DeepCheckJobErrorCode }
  if (status === 'queued') { if (checkId !== undefined || errorCode !== undefined || finishedAt !== undefined || startedAt !== undefined) bad('queued 作业不得带 checkId/errorCode/finishedAt/startedAt') }
  else if (status === 'running') { if (checkId !== undefined || errorCode !== undefined || finishedAt !== undefined || startedAt === undefined || Number(raw.attempts) < 1) bad('running 作业必须已开始(attempts>=1/startedAt)且不得带终态 checkId/errorCode/finishedAt') }
  else if (status === 'succeeded') { if (checkId === undefined || errorCode !== undefined || finishedAt === undefined || raw.cancelRequested !== false || startedAt === undefined || Number(raw.attempts) < 1) bad('succeeded 作业必须带checkId/finishedAt/startedAt、attempts>=1、无errorCode且未请求取消') }
  else if (status === 'failed') { if (errorCode === undefined || checkId !== undefined || finishedAt === undefined || startedAt === undefined || Number(raw.attempts) < 1) bad('failed 作业必须带安全errorCode/finishedAt/startedAt、attempts>=1且无checkId') }
  else { if (checkId !== undefined || errorCode !== undefined || finishedAt === undefined) bad('cancelled 作业必须带finishedAt且无checkId/errorCode') }
  return { jobId, taskId, revision, objectIndex, resourceVersion: raw.resourceVersion, status, cancelRequested: raw.cancelRequested, attempts: Number(raw.attempts), createdAt, updatedAt,
    ...(startedAt !== undefined ? { startedAt } : {}), ...(finishedAt !== undefined ? { finishedAt } : {}), ...(checkId !== undefined ? { checkId } : {}), ...(errorCode !== undefined ? { errorCode } : {}) }
}
/** 创建异步作业：JSON仅 expectedRevision/objectIndex?，POST /deep-check-jobs；202 + X-Filing-Job-Created true/false，返回job作为唯一作业身份，不当作检查结果。 */
export async function createDeepCheckJob(taskId: string, input: DeepCheckJobInput, signal?: AbortSignal): Promise<DeepCheckJobCreateResult> {
  if (!UUID.test(taskId)) throw new DeepCheckJobContractError('当前平台任务编号无效，未创建深度自查作业。')
  const response = await apiResponse(TASKS + '/' + encodeURIComponent(taskId) + '/deep-check-jobs', { method: 'POST', apiRoot: ROOT, body: input, signal })
  const raw = await responseObject(response, 202), createdHeader = response.headers.get('X-Filing-Job-Created')
  if (createdHeader !== 'true' && createdHeader !== 'false') throw new DeepCheckJobContractError('创建作业响应缺少合法的 X-Filing-Job-Created true/false，未采用。')
  const job = validateTaskDeepCheckJob(raw, { taskId, revision: input.expectedRevision, ...(input.objectIndex !== undefined ? { objectIndex: input.objectIndex } : {}) })
  return { job, created: createdHeader === 'true' }
}
export async function getDeepCheckJob(taskId: string, jobId: string, expected: Omit<DeepCheckJobExpected, 'taskId' | 'jobId'> = {}, signal?: AbortSignal): Promise<TaskDeepCheckJob> {
  if (!UUID.test(taskId) || !UUID.test(jobId)) throw new DeepCheckJobContractError('任务或作业编号无效，未查询作业。')
  const response = await apiResponse(TASKS + '/' + encodeURIComponent(taskId) + '/deep-check-jobs/' + encodeURIComponent(jobId), { method: 'GET', apiRoot: ROOT, signal })
  return validateTaskDeepCheckJob(await responseObject(response, 200), { taskId, jobId, ...expected })
}
export async function cancelDeepCheckJob(taskId: string, jobId: string, expected: Omit<DeepCheckJobExpected, 'taskId' | 'jobId'> = {}, signal?: AbortSignal): Promise<TaskDeepCheckJob> {
  if (!UUID.test(taskId) || !UUID.test(jobId)) throw new DeepCheckJobContractError('任务或作业编号无效，未请求取消。')
  const response = await apiResponse(TASKS + '/' + encodeURIComponent(taskId) + '/deep-check-jobs/' + encodeURIComponent(jobId) + '/cancel', { method: 'POST', apiRoot: ROOT, signal })
  return validateTaskDeepCheckJob(await responseObject(response, 200), { taskId, jobId, ...expected })
}
export function deepCheckJobListQuery(input: DeepCheckJobListQuery = {}) {
  if (!isRecord(input) || Object.keys(input).some(key => key !== 'limit' && key !== 'cursor')) throw new DeepCheckJobContractError('作业列表仅支持 limit 与 cursor，未发送请求。')
  if (input.limit !== undefined && (typeof input.limit !== 'number' || !Number.isInteger(input.limit) || input.limit < 1 || input.limit > 100)) throw new DeepCheckJobContractError('作业列表 limit 必须为1..100整数，未发送请求。')
  if (input.cursor !== undefined && (typeof input.cursor !== 'string' || !input.cursor || input.cursor.length > 4096 || CONTROL.test(input.cursor))) throw new DeepCheckJobContractError('作业列表 cursor 无效，未发送请求。')
  return params({ limit: input.limit, cursor: input.cursor })
}
/** 列表按 createdAt DESC、jobId DESC稳定；严格拒重复/乱序/错任务/未知字段；只用于跨设备恢复发现，不含结果正文。 */
export async function listDeepCheckJobs(taskId: string, input: DeepCheckJobListQuery = {}, signal?: AbortSignal): Promise<DeepCheckJobPage> {
  if (!UUID.test(taskId)) throw new DeepCheckJobContractError('当前平台任务编号无效，未查询作业列表。')
  const response = await apiResponse(TASKS + '/' + encodeURIComponent(taskId) + '/deep-check-jobs' + deepCheckJobListQuery(input), { method: 'GET', apiRoot: ROOT, signal }), raw = await responseObject(response, 200)
  if (Object.keys(raw).some(key => key !== 'items' && key !== 'nextCursor') || !Array.isArray(raw.items)) bad('作业列表必须仅含 items 与可选 nextCursor')
  const items = raw.items.map(item => validateTaskDeepCheckJob(item, { taskId })), ids = new Set<string>()
  for (let i = 0; i < items.length; i++) { const current = items[i]!; if (ids.has(current.jobId)) bad('作业列表含重复 jobId'); ids.add(current.jobId); const previous = items[i - 1]; if (previous) { const left = Date.parse(previous.createdAt), right = Date.parse(current.createdAt); if (left < right || left === right && previous.jobId <= current.jobId) bad('作业列表未按 created_at DESC,id DESC 稳定降序') } }
  if (raw.nextCursor !== undefined && (typeof raw.nextCursor !== 'string' || !raw.nextCursor || raw.nextCursor.length > 4096 || CONTROL.test(raw.nextCursor))) bad('作业列表 nextCursor 无效')
  return { items, ...(raw.nextCursor !== undefined ? { nextCursor: raw.nextCursor as string } : {}) }
}

/** 作业安全错误码固定中文映射；不把 failed/cancelled 或未知错误当通过/结果。 */
export const DEEP_CHECK_JOB_ERROR_MESSAGES: Record<DeepCheckJobErrorCode, string> = {
  assistant_unavailable: '平台解析助手未配置或暂不可用，异步作业失败且未归档检查结果。请稍后重新提交新作业，不显示为通过。',
  assistant_timeout: '平台解析助手超时，异步作业失败且未归档可信结果。可稍后重新提交新作业，不沿用旧结果。',
  assistant_failed: '平台解析助手异常或返回无效数据，异步作业失败且未归档可信结果；不显示为完成或通过。',
  reviewer_unavailable: '深度审核服务未配置或暂不可用，异步作业失败且未归档检查结果。请稍后重新提交新作业。',
  reviewer_timeout: '深度审核服务超时，异步作业失败且未归档可信结果。请稍后重新提交新作业，不把超时当通过。',
  reviewer_failed: '深度审核服务异常或返回不合约结果，异步作业失败且未归档可信结果；不会显示部分结果为通过。',
  task_archived: '作业执行期间任务已归档，后台不得写入检查或归档结果，本作业失败。历史作业/归档仍只读保留；如需继续请先在30天窗口内恢复任务后重新提交。',
  task_unavailable: '作业绑定的固定任务修订或资料已不可用；未取得结果，也不会改用最新版本替代。请核对任务历史后重新提交。',
  quota_exceeded: '成功归档时达到该任务深度自查归档上限（100条），作业失败且本次结果未保存为可信归档。既有归档不受影响，不显示为通过。',
  storage_unavailable: '平台存储或加密处理暂不可用，作业失败且未归档可信结果。请稍后重新提交新作业，不把存储失败当通过。',
  invalid_draft: '作业绑定的固定修订草稿或引导无法重建自查材料，作业失败且未产生检查结果。请核对草稿/资源版本后重新提交。',
  worker_interrupted: '后台工作进程多次中断或租约耗尽，作业未能完成且未归档可信结果。请手动重新提交新作业，不沿用旧失败为完成。',
  internal_error: '平台内部错误，异步作业失败且未归档可信结果。不显示为通过或已修正，请稍后重新提交。',
}
export function jobFailureMessage(code: DeepCheckJobErrorCode) { return DEEP_CHECK_JOB_ERROR_MESSAGES[code] }
export type DeepCheckJobUiPhase = 'idle' | 'preparing' | 'creating' | 'recovering' | 'queued' | 'running' | 'cancel_requested' | 'fetching_result' | 'succeeded' | 'failed' | 'cancelled' | 'error' | 'blocked'
export type DeepCheckJobFailureKind = DeepCheckFailureKind | 'job_failed' | 'poll_exhausted' | 'result_load_failed' | 'recovery'
export interface PlatformDeepCheckJobState {
  phase: DeepCheckJobUiPhase; busy: boolean; error: string; failureKind?: DeepCheckJobFailureKind; job?: TaskDeepCheckJob; created?: boolean;
  transientFailures: number; nextRetryMs?: number; cancelling: boolean; cancelError: string; retryable?: 'poll' | 'result' | 'recovery'; message: string; resultLoaded?: boolean; draftFingerprint?: string;
}
export function initialDeepCheckJobState(): PlatformDeepCheckJobState { return { phase: 'idle', busy: false, error: '', transientFailures: 0, cancelling: false, cancelError: '', message: '' } }
function statePhase(job: TaskDeepCheckJob): DeepCheckJobUiPhase { if (job.status === 'running' && job.cancelRequested) return 'cancel_requested'; return job.status }
function statusMessage(job: TaskDeepCheckJob) {
  if (job.status === 'queued') return '作业已排队，等待平台后台执行；尚未取得检查结果，不代表完成或通过。'
  if (job.status === 'running') return job.cancelRequested ? '取消请求已登记，等待平台终止并确认最终状态；确认前不把作业当已取消，也不显示为结果。' : '平台后台正在执行异步深度自查；尚未取得结果，不代表通过、完成或已修正。'
  if (job.status === 'succeeded') return '平台作业已成功归档，正在读取归档结果。'
  if (job.status === 'cancelled') return '作业已取消，平台未归档检查结果；取消不等于通过或已修正。'
  return '作业已失败，未归档可信结果；不会显示为通过、完成或已修正。'
}
/** 创建/恢复前置错误沿用现有深查语义；控制契约错误整体拒绝。 */
export function deepCheckJobCreateFailure(error: unknown): { kind: DeepCheckFailureKind; phase: 'error' | 'blocked'; message: string } {
  if (error instanceof DeepCheckJobContractError) return { kind: 'invalid', phase: 'error', message: error.message + ' 本次未确认创建或复用有效作业，不当作检查结果，不自动改用同步POST。' }
  const failure = deepCheckFailure(error); if (failure.kind === 'failed' && error instanceof Error) return { ...failure, message: failure.message + ' 若平台可能已接受请求，再次点击会由平台复用同一活跃作业；本次不显示为完成。' }; return failure
}
export function jobPollingFailure(error: unknown): { kind: DeepCheckJobFailureKind; message: string } {
  if (error instanceof DeepCheckJobContractError) return { kind: 'invalid', message: error.message + ' 已停止轮询且未把排队/执行中当作成功或失败；不会自动改用同步POST。请手动重新查询或重新打开本页。' }
  if (error instanceof ApiError) {
    if (error.code === 'not_found' || error.status === 404) return { kind: 'failed', message: '深度自查作业不存在、已失效或不属于当前任务/账号单位；已停止轮询，本次不显示为完成或通过。不会自动重新提交。' }
    if (error.code === 'authentication_required' || error.status === 401) return { kind: 'unavailable', message: '登录状态已失效，无法继续查询异步作业最终状态；已停止轮询，不把最后看到的状态当作成功。请重新登录后手动重新查询。' }
    if (error.code === 'permission_denied' || error.status === 403) return { kind: 'unavailable', message: '当前账号无权查询该异步作业；已停止轮询，不显示为通过或已修正。' }
    if (error.code === 'invalid_input' || error.status === 400) return { kind: 'invalid', message: '平台拒绝了作业状态查询参数；已停止轮询，本次未取得最终状态，不伪造结果。' }
  }
  return { kind: 'failed', message: '查询异步深度自查作业失败：' + (error instanceof Error && error.message ? error.message : '平台拒绝了请求') + '。已停止轮询，不把未知状态当作成功、失败或取消；未自动重新提交，可手动重新查询。' }
}
export function isTransientDeepCheckJobPollError(error: unknown) {
  if (error instanceof DeepCheckJobContractError || error instanceof ApiError && [400, 401, 403, 404].includes(error.status)) return false
  return error instanceof TypeError || error instanceof SyntaxError || error instanceof ApiError && (error.status === 429 || error.status >= 500 || ['storage_unavailable', 'assistant_unavailable', 'reviewer_unavailable'].includes(error.code))
}
export function jobCancelFailure(error: unknown) {
  if (error instanceof DeepCheckJobContractError) return error.message + ' 取消结果未确认；不会自动重复取消，继续查询最终状态为准。'
  if (error instanceof ApiError) {
    if (error.code === 'authentication_required' || error.status === 401) return '登录状态已失效，取消请求未确认；不会自动重复取消，将继续只读查询作业最终状态。'
    if (error.code === 'permission_denied' || error.status === 403) return '当前账号无权取消该作业；取消未登记，继续查询平台最终状态。'
    if (error.code === 'not_found' || error.status === 404) return '作业不存在或已失效，取消未执行；继续只读查询将确认最终状态。'
    if (error.code === 'storage_unavailable' || error.status >= 500 || error.status === 429) return '平台暂时不可用或正忙，取消请求结果未确认；不会自动重复取消，作业可能仍在运行，将继续查询最终状态。'
  }
  if (error instanceof TypeError || error instanceof SyntaxError) return '无法连接平台或未取得完整取消响应，取消结果未确认；不会自动重复取消，作业可能仍在运行，将继续只读查询最终状态。'
  return (error instanceof Error && error.message ? error.message : '取消请求未完成') + '；不会自动重复取消，继续以平台最终状态为准。'
}
export interface DeepCheckJobOptions {
  taskId: () => string | null; prepare: () => Promise<PlatformCheckTarget>;
  loadResult: (taskId: string, checkId: string, draftFingerprint?: string) => Promise<boolean>;
  refreshHistory?: () => Promise<void> | void; onState?: (state: PlatformDeepCheckJobState) => void;
  createJob?: typeof createDeepCheckJob; getJob?: typeof getDeepCheckJob; cancelJob?: typeof cancelDeepCheckJob; listJobs?: typeof listDeepCheckJobs;
  getRecentJobId?: () => string; rememberJobId?: (jobId: string) => void; forgetRecentJobId?: () => void;
  pollIntervalMs?: number; retryBaseMs?: number; retryMaxMs?: number; maxTransientRetries?: number; sleep?: (ms: number, signal?: AbortSignal) => Promise<void>;
}
/**
 * 用途 管理异步深度自查作业：保存闸门→POST作业(仅202 jobId)→定时GET轮询→成功GET原检查详情并刷新历史；支持取消/有界退避/列表恢复/任务切换隔离。
 * 参数 options 提供保存闸门、结果读取/历史刷新及可替换端点/定时。返回值控制器；不调用同步深查POST、不写草稿/风险/审核/正式案件。
 */
export class PlatformDeepCheckJobsController {
  private state: PlatformDeepCheckJobState = initialDeepCheckJobState()
  private readonly options: DeepCheckJobOptions
  private readonly createApi: typeof createDeepCheckJob
  private readonly getApi: typeof getDeepCheckJob
  private readonly cancelApi: typeof cancelDeepCheckJob
  private readonly listApi: typeof listDeepCheckJobs
  private controller?: AbortController
  private disposed = false
  private generation = 0
  private tracking = false
  private wakePoll?: () => void
  private skipDelay = false
  constructor(options: DeepCheckJobOptions) {
    this.options = options; this.createApi = options.createJob ?? createDeepCheckJob; this.getApi = options.getJob ?? getDeepCheckJob; this.cancelApi = options.cancelJob ?? cancelDeepCheckJob; this.listApi = options.listJobs ?? listDeepCheckJobs; this.emit()
  }
  private emit() { this.options.onState?.({ ...this.state, ...(this.state.job ? { job: { ...this.state.job } } : {}) }) }
  private update(next: Partial<PlatformDeepCheckJobState>) { this.state = { ...this.state, ...next }; this.emit() }
  snapshot() { return this.state }
  private expected(job: TaskDeepCheckJob) { return { taskId: job.taskId, jobId: job.jobId, revision: job.revision, objectIndex: job.objectIndex, resourceVersion: job.resourceVersion } }
  private stopPolling() { this.generation++; this.controller?.abort(); this.controller = undefined; this.wakePoll?.(); this.wakePoll = undefined; this.tracking = false; this.skipDelay = false }
  attachTask() { this.stopPolling(); this.state = initialDeepCheckJobState(); this.emit() }
  private wait(ms: number, signal: AbortSignal): Promise<void> {
    return new Promise(resolve => {
      let done = false, timer: ReturnType<typeof setTimeout> | undefined
      const finish = () => { if (done) return; done = true; if (timer !== undefined) clearTimeout(timer); signal.removeEventListener('abort', finish); if (this.wakePoll === finish) this.wakePoll = undefined; resolve() }
      if (signal.aborted) { resolve(); return }
      this.wakePoll = finish; signal.addEventListener('abort', finish, { once: true })
      if (this.options.sleep) void this.options.sleep(ms, signal).then(finish, finish)
      else timer = setTimeout(finish, ms)
    })
  }
  private remember(job: TaskDeepCheckJob) { try { this.options.rememberJobId?.(job.jobId) } catch { /* 本机编号只作快捷恢复，平台列表仍是权威发现入口。 */ } }
  private async submit(draftFingerprint: string): Promise<boolean> {
    if (this.disposed || this.state.busy) return false
    const taskId = this.options.taskId()?.trim() || ''
    if (!UUID.test(taskId)) { this.update({ phase: 'blocked', busy: false, error: '当前没有有效平台任务，不能创建异步深度自查作业；本机草稿不会回退成模型自查或同步平台请求。', failureKind: 'blocked', message: '' }); return false }
    this.stopPolling(); const generation = ++this.generation; this.controller = new AbortController(); const signal = this.controller.signal
    this.update({ ...initialDeepCheckJobState(), phase: 'preparing', busy: true, draftFingerprint, message: '正在经保存闸门保存当前草稿并确认平台修订…' })
    let target: PlatformCheckTarget
    try { target = await this.options.prepare() } catch (error) { if (this.disposed || signal.aborted || generation !== this.generation) return false; const failure = deepCheckFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, failureKind: failure.kind, message: '' }); return false }
    if (this.disposed || signal.aborted || generation !== this.generation) return false
    if (target.taskId !== taskId) { this.update({ phase: 'blocked', busy: false, error: '保存闸门返回的任务与当前任务不一致，未创建异步作业。', failureKind: 'conflict', message: '' }); return false }
    this.update({ phase: 'creating', busy: true, message: '正在向平台提交异步深度自查作业；202仅确认作业已受理/复用，不是检查结果。' })
    let createdResult: DeepCheckJobCreateResult
    try { createdResult = await this.createApi(target.taskId, { expectedRevision: target.revision, objectIndex: target.objectIndex }, signal) } catch (error) { if (this.disposed || signal.aborted || generation !== this.generation || isAbort(error)) return false; const failure = deepCheckJobCreateFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, failureKind: failure.kind, message: '' }); return false }
    if (this.disposed || signal.aborted || generation !== this.generation) return false
    const job = createdResult.job; this.remember(job)
    this.update({ job: { ...job }, created: createdResult.created, phase: statePhase(job), busy: true, error: '', failureKind: undefined, message: (createdResult.created ? '平台已创建新的异步作业。' : '平台复用已有活跃作业，未重复创建。') + statusMessage(job) })
    return await this.track(job, draftFingerprint, generation, signal)
  }
  submitJob(draftFingerprint: string) { return this.submit(draftFingerprint) }
  private async track(job: TaskDeepCheckJob, draftFingerprint: string | undefined, generation: number, signal: AbortSignal): Promise<boolean> {
    this.tracking = true; let current = job
    try {
      while (!this.disposed && !signal.aborted && generation === this.generation) {
        current = this.state.job ?? current
        if (DEEP_CHECK_JOB_TERMINAL.has(current.status)) return await this.finalize(current, generation, draftFingerprint)
        if (this.skipDelay) this.skipDelay = false; else await this.wait(this.options.pollIntervalMs ?? DEEP_CHECK_JOB_POLL_INTERVAL_MS, signal)
        if (this.disposed || signal.aborted || generation !== this.generation) return false
        try {
          const raw = await this.getApi(current.taskId, current.jobId, this.expected(current), signal)
          if (this.disposed || signal.aborted || generation !== this.generation) return false
          const next = validateTaskDeepCheckJob(raw, this.expected(current)); current = next
          if (DEEP_CHECK_JOB_TERMINAL.has(next.status)) return await this.finalize(next, generation, draftFingerprint)
          this.update({ job: { ...next }, phase: statePhase(next), busy: true, error: '', failureKind: undefined, transientFailures: 0, nextRetryMs: undefined, message: statusMessage(next) })
        } catch (error) {
          if (this.disposed || signal.aborted || generation !== this.generation || isAbort(error)) return false
          if (!isTransientDeepCheckJobPollError(error)) { const failure = jobPollingFailure(error); this.update({ phase: 'error', busy: false, error: failure.message, failureKind: failure.kind, nextRetryMs: undefined, retryable: undefined, message: '' }); return false }
          const failures = this.state.transientFailures + 1, max = this.options.maxTransientRetries ?? DEEP_CHECK_JOB_MAX_TRANSIENT_RETRIES
          if (failures > max) { this.update({ phase: 'error', busy: false, failureKind: 'poll_exhausted', retryable: 'poll', transientFailures: failures, nextRetryMs: undefined, message: '', error: '连续 ' + failures + ' 次查询异步作业最终状态失败（网络中断/服务暂不可用），已停止自动轮询。最后已知状态为 ' + current.status + '，不等于成功或失败，未显示为通过；原作业编号与目标仍保留，不会自动重新提交作业或改用同步POST。请稍后点击“重新查询作业状态”手动重试。' }); return false }
          const base = this.options.retryBaseMs ?? DEEP_CHECK_JOB_RETRY_BASE_MS, cap = this.options.retryMaxMs ?? DEEP_CHECK_JOB_RETRY_MAX_MS, delay = Math.min(cap, base * 2 ** (failures - 1))
          this.update({ job: { ...current }, phase: statePhase(current), busy: true, transientFailures: failures, nextRetryMs: delay, message: '查询作业状态临时失败（网络中断或平台 503 等，第 ' + failures + '/' + max + ' 次）；' + delay + 'ms 后自动重试，仍以原 jobId 只读查询，不把排队/执行中当作结果。' })
          await this.wait(delay, signal)
          this.skipDelay = true; continue
        }
      }
      return false
    } finally { if (generation === this.generation) { this.tracking = false; this.wakePoll = undefined } }
  }
  private async finalize(job: TaskDeepCheckJob, generation: number, draftFingerprint: string | undefined): Promise<boolean> {
    if (this.disposed || generation !== this.generation) return false
    if (job.status === 'failed') { this.update({ phase: 'failed', job: { ...job }, busy: false, error: jobFailureMessage(job.errorCode!), failureKind: 'job_failed', retryable: undefined, message: '', transientFailures: 0, nextRetryMs: undefined }); return false }
    if (job.status === 'cancelled') { this.update({ phase: 'cancelled', job: { ...job }, busy: false, error: '', failureKind: undefined, retryable: undefined, message: '异步深度自查作业已取消，平台未归档检查结果；取消不等于通过、已修正或风险已清除。', transientFailures: 0, nextRetryMs: undefined }); return false }
    if (job.status !== 'succeeded' || !job.checkId) { this.update({ phase: 'error', job: { ...job }, busy: false, error: '作业终态与checkId不一致，未读取结果。', failureKind: 'invalid', message: '' }); return false }
    this.update({ phase: 'fetching_result', job: { ...job }, busy: true, error: '', failureKind: undefined, retryable: undefined, message: '异步作业已成功并归档为检查 ' + job.checkId + '；正在 GET 原归档详情，尚未把202/状态当检查结果。' })
    try {
      const loaded = await this.options.loadResult(job.taskId, job.checkId, draftFingerprint)
      if (this.disposed || generation !== this.generation) return false
      if (!loaded) throw new Error('读取归档详情未成功')
      try { await this.options.refreshHistory?.() } catch { /* 结果已读取；历史列表刷新失败可手动刷新，不清空当前结果。 */ }
      if (this.disposed || generation !== this.generation) return false
      this.update({ phase: 'succeeded', job: { ...job }, busy: false, error: '', failureKind: undefined, retryable: undefined, resultLoaded: true, transientFailures: 0, nextRetryMs: undefined, message: '异步深度自查作业已完成，已重新读取平台归档结果并刷新历史列表。结果只代表该固定修订/对象的只读归档，不自动改值，也不是监管审核通过；请核对下方结论、问题、证据与旧稿/旧版提示。' }); return true
    } catch {
      if (this.disposed || generation !== this.generation) return false
      this.update({ phase: 'error', job: { ...job }, busy: false, failureKind: 'result_load_failed', retryable: 'result', resultLoaded: false, error: '平台异步作业已成功归档为检查 ' + job.checkId + '，但读取该归档详情失败，本次未展示为检查结果，也未当作通过。请点击“重试读取作业结果”（只重试 GET 详情，不会重新提交或创建作业）；也可从历史列表核对。', message: '' }); return false
    }
  }
  async retryPoll(): Promise<boolean> {
    if (this.disposed || this.state.busy || this.state.retryable !== 'poll' || !this.state.job) return false
    const job = { ...this.state.job }, draft = this.state.draftFingerprint; this.stopPolling(); const generation = ++this.generation; this.controller = new AbortController(); const signal = this.controller.signal
    this.skipDelay = true; this.update({ ...this.state, phase: statePhase(job), busy: true, error: '', failureKind: undefined, retryable: undefined, message: '正在手动重新查询原作业状态；不会重新创建或改用同步POST。' })
    return await this.track(job, draft, generation, signal)
  }
  async retryResultLoad(): Promise<boolean> {
    if (this.disposed || this.state.busy || this.state.retryable !== 'result' || !this.state.job || this.state.job.status !== 'succeeded') return false
    const generation = ++this.generation; const job = { ...this.state.job }; this.tracking = true; try { return await this.finalize(job, generation, this.state.draftFingerprint) } finally { if (generation === this.generation) this.tracking = false }
  }
  async cancel(): Promise<boolean> {
    if (this.disposed || this.state.cancelling) return false
    const job = this.state.job; if (!job || (job.status !== 'queued' && job.status !== 'running') || job.cancelRequested) return false
    const generation = this.generation, taskId = job.taskId; this.update({ cancelling: true, cancelError: '', message: '正在向平台登记取消请求…未确认前不把作业当已取消。' })
    let next: TaskDeepCheckJob
    try { next = validateTaskDeepCheckJob(await this.cancelApi(taskId, job.jobId, this.expected(job)), this.expected(job)) } catch (error) {
      if (this.disposed || generation !== this.generation) return false
      if (error instanceof ApiError && error.code === 'job_not_cancellable') { this.update({ cancelling: false, cancelError: '', message: '平台显示作业已结束，不能再取消；正在重新查询最终状态，请以平台终态为准。' }); if (this.tracking) { this.skipDelay = true; this.wakePoll?.() } else if (this.state.job) await this.restartPolling(this.state.job, this.state.draftFingerprint); return false }
      this.update({ cancelling: false, cancelError: jobCancelFailure(error) }); return false
    }
    if (this.disposed || generation !== this.generation) return false
    const terminal = DEEP_CHECK_JOB_TERMINAL.has(next.status)
    this.update({ job: { ...next }, cancelling: false, cancelError: '', phase: terminal ? statePhase(job) : statePhase(next), message: terminal ? '平台已登记取消并返回终态 ' + next.status + '，正在确认最终状态…' : statusMessage(next) })
    if (this.tracking) { this.wakePoll?.() } else { await this.restartPolling(next, this.state.draftFingerprint, terminal) }
    return true
  }
  private async restartPolling(job: TaskDeepCheckJob, draft: string | undefined, immediate = true) {
    this.stopPolling(); const generation = ++this.generation; this.controller = new AbortController(); this.skipDelay = immediate; this.update({ ...this.state, job: { ...job }, busy: true, error: '', failureKind: undefined, retryable: undefined, message: '正在只读确认作业最终状态…' }); return await this.track(job, draft, this.generation, this.controller.signal)
  }
  /** 页面打开/切换任务时先查服务器最近作业列表；列表无果或失败时才用本机最近jobId兜底GET；找到后恢复轮询或加载已成功结果。 */
  async restore(): Promise<boolean> {
    if (this.disposed || this.state.busy) return false
    const taskId = this.options.taskId()?.trim() || ''; if (!UUID.test(taskId)) return false
    this.stopPolling(); const generation = ++this.generation; this.controller = new AbortController(); const signal = this.controller.signal
    this.update({ ...initialDeepCheckJobState(), phase: 'recovering', busy: true, message: '正在从平台作业列表发现本任务最近作业（不依赖本机编号）…' })
    let candidate: TaskDeepCheckJob | undefined, listError: unknown = null
    try {
      try { const page = await this.listApi(taskId, { limit: 10 }, signal); if (this.disposed || signal.aborted || generation !== this.generation) return false; candidate = page.items.find(item => !DEEP_CHECK_JOB_TERMINAL.has(item.status)) ?? page.items[0] } catch (error) { if (this.disposed || signal.aborted || generation !== this.generation || isAbort(error)) return false; listError = error }
      if (!candidate) { const recent = (this.options.getRecentJobId?.() || '').trim(); if (UUID.test(recent)) { try { candidate = validateTaskDeepCheckJob(await this.getApi(taskId, recent, {}, signal), { taskId, jobId: recent }) } catch (error) { if (this.disposed || signal.aborted || generation !== this.generation || isAbort(error)) return false; if (error instanceof ApiError && (error.status === 404 || error.code === 'not_found')) { this.options.forgetRecentJobId?.(); this.update({ ...initialDeepCheckJobState(), message: '' }); return false } if (!listError) listError = error } } }
      if (!candidate) { if (listError) { const message = listError instanceof DeepCheckJobContractError ? listError.message : jobPollingFailure(listError).message; this.update({ phase: 'error', busy: false, failureKind: 'recovery', retryable: 'recovery', error: '恢复最近异步作业失败：' + message + ' 尚未取得作业状态，不显示为完成、通过或没有作业；可点击“重新发现最近作业”手动重试。', message: '' }); return false } this.update({ ...initialDeepCheckJobState(), message: '' }); return false }
      if (candidate.status === 'queued' || candidate.status === 'running') { const fresh = validateTaskDeepCheckJob(await this.getApi(taskId, candidate.jobId, this.expected(candidate), signal), this.expected(candidate)); if (this.disposed || signal.aborted || generation !== this.generation) return false; candidate = fresh }
      if (this.disposed || signal.aborted || generation !== this.generation) return false
    } catch (error) { if (this.disposed || signal.aborted || generation !== this.generation || isAbort(error)) return false; const message = error instanceof DeepCheckJobContractError ? error.message : jobPollingFailure(error).message; this.update({ phase: 'error', busy: false, failureKind: 'recovery', retryable: 'recovery', error: '核对最近异步作业失败：' + message + ' 未把旧状态当最终状态；可点击“重新发现最近作业”手动重试。', message: '' }); return false }
    this.remember(candidate); const draft = undefined
    if (candidate.status === 'succeeded') { this.update({ job: { ...candidate }, phase: 'recovering', busy: true, message: '发现已成功的异步作业，正在读取其归档结果…' }); return await this.finalize(candidate, generation, draft) }
    if (DEEP_CHECK_JOB_TERMINAL.has(candidate.status)) { this.tracking = true; try { return await this.finalize(candidate, generation, draft) } finally { this.tracking = false } }
    this.update({ job: { ...candidate }, draftFingerprint: draft, phase: statePhase(candidate), busy: true, error: '', failureKind: undefined, retryable: undefined, message: '已从平台发现并恢复本任务' + (candidate.status === 'running' ? '执行中' : '排队中') + '作业；继续只读轮询，不重新创建。' + statusMessage(candidate) })
    return await this.track(candidate, draft, generation, signal)
  }
  dispose() { this.disposed = true; this.stopPolling() }
}
