import { ApiError, apiResponse, isAbort, params } from '../../lib/api.ts'
import type { Guide } from './fields.ts'
import {
  IMPORT_MATERIAL_KINDS, IMPORT_UUID as UUID, buildImportUploadForm, historySourceFields,
  importErrorMessage, validateImportFile, type CreateImportInput, type HistoryReference,
  type HistorySource, type ImportMaterialKind,
} from './platformImports.ts'

const ROOT = '/api' as const, TASKS = '/operator/filing-assistant/tasks'
export const IMPORT_JOB_STATUSES = ['queued', 'running', 'succeeded', 'failed', 'cancelled'] as const
export type ImportJobStatus = typeof IMPORT_JOB_STATUSES[number]
export const IMPORT_JOB_ERROR_CODES = ['reviewer_not_configured', 'extraction_busy', 'extraction_unavailable', 'extraction_timeout', 'extraction_failed', 'assistant_unavailable', 'assistant_timeout', 'assistant_failed', 'quota_exceeded', 'task_archived', 'task_unavailable', 'storage_unavailable', 'invalid_document', 'worker_interrupted', 'internal_error'] as const
export type ImportJobErrorCode = typeof IMPORT_JOB_ERROR_CODES[number]
export const IMPORT_JOB_POLL_INTERVAL_MS = 1500, IMPORT_JOB_RETRY_BASE_MS = 1000, IMPORT_JOB_RETRY_MAX_MS = 8000, IMPORT_JOB_MAX_TRANSIENT_RETRIES = 4
export const IMPORT_JOB_TERMINAL = new Set<ImportJobStatus>(['succeeded', 'failed', 'cancelled'])
const CONTROL = /\p{Cc}/u, SHA256 = /^[0-9a-f]{64}$/
export function isImportJobUUID(value: string) { return UUID.test(value) }
const REQUIRED = ['jobId', 'taskId', 'revision', 'objectIndex', 'resourceVersion', 'materialKind', 'fileName', 'fileDigest', 'status', 'cancelRequested', 'attempts', 'createdAt', 'updatedAt'] as const
const OPTIONAL = ['startedAt', 'finishedAt', 'importId', 'errorCode', 'historySource'] as const
/** 导入作业公开安全元数据；不含原件、提取、候选、上游原文、提示词或模型过程。 */
export type TaskImportJob = {
  historySource?: HistorySource
  jobId: string; taskId: string; revision: number; objectIndex: number; resourceVersion: string; materialKind: ImportMaterialKind; fileName: string; fileDigest: string; status: ImportJobStatus; cancelRequested: boolean; attempts: number; createdAt: string; updatedAt: string; startedAt?: string; finishedAt?: string; importId?: string; errorCode?: ImportJobErrorCode;
}
export interface ImportJobCreateResult { job: TaskImportJob; created: boolean }
export interface ImportJobPage { items: TaskImportJob[]; nextCursor?: string }
export interface ImportJobListQuery { limit?: number; cursor?: string }
export interface ImportJobExpected {
  taskId: string; jobId?: string; revision?: number; objectIndex?: number; resourceVersion?: string
  materialKind?: string; fileName?: string; fileDigest?: string
  historySource?: (HistoryReference & { selectedAt?: string }) | null
}
export interface HistorySelection extends HistoryReference {
  fileName: string
  objectIndex: number
}
export class ImportJobContractError extends Error { constructor(message: string) { super(message); this.name = 'ImportJobContractError' } }
function bad(label: string): never { throw new ImportJobContractError('导入取证作业响应不合约：' + label + '；未采用该响应。') }
function isRecord(value: unknown): value is Record<string, unknown> { return value !== null && typeof value === 'object' && !Array.isArray(value) }
function iso(value: unknown, label: string) { if (typeof value !== 'string' || !value.trim() || !Number.isFinite(Date.parse(value))) bad(label + '不是有效时间'); return value }
function integer(value: unknown, label: string, min: number, max: number) { if (typeof value !== 'number' || !Number.isInteger(value) || value < min || value > max) bad(label + '超出范围'); return value }
function validFileName(value: unknown) { if (typeof value !== 'string' || !value || value === '.' || value === '..' || new TextEncoder().encode(value).length > 255 || CONTROL.test(value) || /[\\/]/.test(value) || !/\.docx$/i.test(value)) bad('fileName 不是平台安全规范化的单个 DOCX 文件名') }
async function responseObject(response: Response, status: number): Promise<Record<string, unknown>> { if (response.status !== status) throw new ImportJobContractError('导入取证作业响应 HTTP 状态不是 ' + status + '；未采用该响应。'); let raw: unknown; try { raw = await response.json() } catch { bad('响应体不是有效 JSON') }; if (!isRecord(raw)) bad('响应体不是对象'); return raw }
/**
 * 用途 严格解码导入作业：exact白名单、UUID、固定修订/对象/资源/材料/文件名/SHA-256、安全状态/错误码与终态字段组合。
 * 参数 raw 为平台响应，expected 为创建或轮询时固定的目标和原件来源。
 * 返回值 独立安全投影，未知字段、状态或来源冲突时拒绝。
 */
export function validateTaskImportJob(raw: unknown, expected: ImportJobExpected): TaskImportJob {
  if (!isRecord(raw)) bad('作业不是对象'); const allowed = new Set<string>([...REQUIRED, ...OPTIONAL]); for (const key of Object.keys(raw)) if (!allowed.has(key)) bad('未知字段 ' + key); for (const key of REQUIRED) if (!(key in raw)) bad('缺少字段 ' + key)
  if (typeof raw.jobId !== 'string' || !UUID.test(raw.jobId)) bad('jobId 必须为合法 UUID'); if (typeof raw.taskId !== 'string' || !UUID.test(raw.taskId)) bad('taskId 必须为合法 UUID')
  const jobId = raw.jobId.toLowerCase(), taskId = raw.taskId.toLowerCase(); if (taskId !== expected.taskId.toLowerCase()) throw new ImportJobContractError('导入取证作业属于其他任务，未采用。'); if (expected.jobId !== undefined && jobId !== expected.jobId.toLowerCase()) throw new ImportJobContractError('轮询/取消响应不是所请求的 jobId，未采用。')
  const revision = integer(raw.revision, 'revision', 1, Number.MAX_SAFE_INTEGER), objectIndex = integer(raw.objectIndex, 'objectIndex', 0, 1_000_000)
  if (expected.revision !== undefined && revision !== expected.revision) throw new ImportJobContractError('导入取证作业修订与创建时不一致，未采用。'); if (expected.objectIndex !== undefined && objectIndex !== expected.objectIndex) throw new ImportJobContractError('导入取证作业对象序号与创建时不一致，未采用。')
  if (typeof raw.resourceVersion !== 'string' || !raw.resourceVersion.trim() || raw.resourceVersion.length > 128 || CONTROL.test(raw.resourceVersion)) bad('resourceVersion 格式无效'); if (expected.resourceVersion !== undefined && raw.resourceVersion !== expected.resourceVersion) throw new ImportJobContractError('导入取证作业资源版本与创建时不一致，未采用。')
  if (typeof raw.materialKind !== 'string' || !(IMPORT_MATERIAL_KINDS as readonly string[]).includes(raw.materialKind)) bad('未知 materialKind'); if (expected.materialKind !== undefined && raw.materialKind !== expected.materialKind) throw new ImportJobContractError('导入取证作业材料类别与创建时不一致，未采用。'); const materialKind = raw.materialKind as ImportMaterialKind
  validFileName(raw.fileName); if (typeof raw.fileDigest !== 'string' || !SHA256.test(raw.fileDigest)) bad('fileDigest 必须为64位小写SHA-256十六进制'); if (expected.fileName !== undefined && raw.fileName !== expected.fileName) throw new ImportJobContractError('导入取证作业文件名与上传原件不一致，未采用。'); if (expected.fileDigest !== undefined && raw.fileDigest !== expected.fileDigest) throw new ImportJobContractError('导入取证作业文件摘要与创建时不一致，未采用。')
  if (typeof raw.status !== 'string' || !(IMPORT_JOB_STATUSES as readonly string[]).includes(raw.status)) bad('未知作业状态'); const status = raw.status as ImportJobStatus; if (typeof raw.cancelRequested !== 'boolean') bad('cancelRequested 必须为布尔值'); if (typeof raw.attempts !== 'number' || !Number.isInteger(raw.attempts) || raw.attempts < 0 || raw.attempts > 16) bad('attempts 必须为0..16整数')
  const createdAt = iso(raw.createdAt, 'createdAt'), updatedAt = iso(raw.updatedAt, 'updatedAt'), startedAt = raw.startedAt === undefined ? undefined : iso(raw.startedAt, 'startedAt'), finishedAt = raw.finishedAt === undefined ? undefined : iso(raw.finishedAt, 'finishedAt')
  let importId: string | undefined, errorCode: ImportJobErrorCode | undefined
  if (raw.importId !== undefined) { if (typeof raw.importId !== 'string' || !UUID.test(raw.importId)) bad('importId 必须为合法 UUID'); importId = raw.importId.toLowerCase() }
  if (raw.errorCode !== undefined) { if (typeof raw.errorCode !== 'string' || !(IMPORT_JOB_ERROR_CODES as readonly string[]).includes(raw.errorCode)) bad('未知安全错误码'); errorCode = raw.errorCode as ImportJobErrorCode }
  if (status === 'queued') { if (importId !== undefined || errorCode !== undefined || finishedAt !== undefined || startedAt !== undefined) bad('queued 作业不得带 importId/errorCode/finishedAt/startedAt') }
  else if (status === 'running') { if (importId !== undefined || errorCode !== undefined || finishedAt !== undefined || startedAt === undefined || raw.attempts < 1) bad('running 作业必须已开始(attempts>=1/startedAt)且不得带终态字段') }
  else if (status === 'succeeded') { if (importId === undefined || errorCode !== undefined || finishedAt === undefined || startedAt === undefined || raw.attempts < 1 || raw.cancelRequested !== false) bad('succeeded 作业必须带importId/finishedAt/startedAt、attempts>=1、无errorCode且未请求取消') }
  else if (status === 'failed') { if (errorCode === undefined || importId !== undefined || finishedAt === undefined || startedAt === undefined || raw.attempts < 1) bad('failed 作业必须带安全 errorCode/finishedAt/startedAt、attempts>=1且无importId') }
  else { if (importId !== undefined || errorCode !== undefined || finishedAt === undefined) bad('cancelled 作业必须带finishedAt且无importId/errorCode') }
  let sourceFields
  try {
    sourceFields = historySourceFields(raw.historySource, expected.historySource)
  } catch {
    bad('历史备案来源无效或与所选材料不一致')
  }
  return { ...sourceFields, jobId, taskId, revision, objectIndex, resourceVersion: raw.resourceVersion, materialKind, fileName: raw.fileName as string, fileDigest: raw.fileDigest as string, status, cancelRequested: raw.cancelRequested, attempts: raw.attempts as number, createdAt, updatedAt, ...(startedAt !== undefined ? { startedAt } : {}), ...(finishedAt !== undefined ? { finishedAt } : {}), ...(importId !== undefined ? { importId } : {}), ...(errorCode !== undefined ? { errorCode } : {}) }
}
/**
 * 用途 上传本机 DOCX 创建取证作业，保留原有 multipart 字段和媒体类型。
 * 参数 taskId 为平台任务，file 为原件，input 为修订和目标，signal 用于取消请求。
 * 返回值 通过来源和固定目标校验的受理回执，非候选结果。
 */
export async function createImportJob(taskId: string, file: File, input: CreateImportInput, signal?: AbortSignal): Promise<ImportJobCreateResult> {
  if (!UUID.test(taskId)) throw new ImportJobContractError('当前平台任务编号无效，未上传导入作业；本机旧模式不会自动改用同步平台导入。')
  if (!isRecord(input) || Object.keys(input).some(key => !['expectedRevision', 'materialKind', 'objectIndex'].includes(key))) throw new ImportJobContractError('导入作业 request 仅允许 expectedRevision、materialKind、objectIndex?，未发送上传。')
  const expectedRevision = integer(input.expectedRevision, 'expectedRevision', 1, Number.MAX_SAFE_INTEGER); if (!(IMPORT_MATERIAL_KINDS as readonly string[]).includes(input.materialKind)) throw new ImportJobContractError('导入作业 materialKind 无效，未发送上传。'); if (input.objectIndex !== undefined) integer(input.objectIndex, 'objectIndex', 0, 1_000_000)
  const normalized: CreateImportInput = { expectedRevision, materialKind: input.materialKind, ...(input.objectIndex !== undefined ? { objectIndex: input.objectIndex } : {}) }, form = buildImportUploadForm(file, normalized)
  return await postImportJob({
    taskId, revision: expectedRevision, objectIndex: input.objectIndex,
    materialKind: normalized.materialKind, fileName: file.name, historySource: null,
  }, form, signal)
}

/**
 * 用途 通过同一个作业端点提交本机原件或指向历史原件的标识。
 * 参数 expected 为固定任务、材料与来源，form 为上传表单或引用请求，signal 用于取消。
 * 返回值 新建或复用作业的受理回执，身份不符或缺少受理标记时抛出错误。
 */
async function postImportJob(
  expected: ImportJobExpected, form: FormData | (HistoryReference & {
    expectedRevision: number; objectIndex: number
  }), signal?: AbortSignal,
): Promise<ImportJobCreateResult> {
  const path = TASKS + '/' + encodeURIComponent(expected.taskId) + '/import-jobs'
  const response = await apiResponse(path, { method: 'POST', apiRoot: ROOT, body: form, signal })
  const raw = await responseObject(response, 202)
  const flag = response.headers.get('X-Filing-Job-Created')
  if (flag !== 'true' && flag !== 'false') throw new ImportJobContractError('创建导入作业响应缺少合法 X-Filing-Job-Created true/false，本次未确认；不会自动重传。')
  return { job: validateTaskImportJob(raw, expected), created: flag === 'true' }
}

/**
 * 用途 只发送所选备案、材料版和附件标识，由平台重新鉴权并读取原件。
 * 参数 target 为保存确认的目标，source 为用户选择，materialKind 为预期类别，signal 用于取消。
 * 返回值 匹配该来源的作业回执，来源失效或版本不一致时抛出错误。
 */
async function createHistoryImportJob(
  target: Awaited<ReturnType<PlatformImportJobOptions['prepare']>>,
  source: HistorySelection, materialKind: ImportMaterialKind, signal: AbortSignal,
) {
  const { filingId, materialRevision, attachmentId, fileName } = source
  const { revision, objectIndex, taskId } = target
  integer(revision, 'expectedRevision', 1, Number.MAX_SAFE_INTEGER)
  integer(objectIndex, 'objectIndex', 0, 1_000_000)
  const historySource = { filingId, materialRevision, attachmentId }
  return await postImportJob(
    { taskId, revision, objectIndex, fileName, materialKind, historySource },
    { expectedRevision: revision, objectIndex, ...historySource }, signal,
  )
}

export async function getImportJob(taskId: string, jobId: string, expected: Omit<ImportJobExpected, 'taskId' | 'jobId'> = {}, signal?: AbortSignal): Promise<TaskImportJob> { if (!UUID.test(taskId) || !UUID.test(jobId)) throw new ImportJobContractError('任务或作业编号无效，未查询导入作业。'); const response = await apiResponse(TASKS + '/' + encodeURIComponent(taskId) + '/import-jobs/' + encodeURIComponent(jobId), { method: 'GET', apiRoot: ROOT, signal }); return validateTaskImportJob(await responseObject(response, 200), { taskId, jobId, ...expected }) }
export async function cancelImportJob(taskId: string, jobId: string, expected: Omit<ImportJobExpected, 'taskId' | 'jobId'> = {}, signal?: AbortSignal): Promise<TaskImportJob> { if (!UUID.test(taskId) || !UUID.test(jobId)) throw new ImportJobContractError('任务或作业编号无效，未请求取消导入作业。'); const response = await apiResponse(TASKS + '/' + encodeURIComponent(taskId) + '/import-jobs/' + encodeURIComponent(jobId) + '/cancel', { method: 'POST', apiRoot: ROOT, signal }); return validateTaskImportJob(await responseObject(response, 200), { taskId, jobId, ...expected }) }
export function importJobListQuery(input: ImportJobListQuery = {}) { if (!isRecord(input) || Object.keys(input).some(key => key !== 'limit' && key !== 'cursor')) throw new ImportJobContractError('导入作业列表仅支持 limit 与 cursor，未发送请求。'); if (input.limit !== undefined && (typeof input.limit !== 'number' || !Number.isInteger(input.limit) || input.limit < 1 || input.limit > 100)) throw new ImportJobContractError('导入作业列表 limit 必须为1..100整数，未发送请求。'); if (input.cursor !== undefined && (typeof input.cursor !== 'string' || !input.cursor || input.cursor.length > 4096 || CONTROL.test(input.cursor))) throw new ImportJobContractError('导入作业列表 cursor 无效，未发送请求。'); return params({ limit: input.limit, cursor: input.cursor }) }
export async function listImportJobs(taskId: string, input: ImportJobListQuery = {}, signal?: AbortSignal): Promise<ImportJobPage> {
  if (!UUID.test(taskId)) throw new ImportJobContractError('当前平台任务编号无效，未查询导入作业列表。'); const response = await apiResponse(TASKS + '/' + encodeURIComponent(taskId) + '/import-jobs' + importJobListQuery(input), { method: 'GET', apiRoot: ROOT, signal }), raw = await responseObject(response, 200)
  if (Object.keys(raw).some(key => key !== 'items' && key !== 'nextCursor') || !Array.isArray(raw.items)) bad('导入作业列表必须仅含 items 与可选 nextCursor'); const items = raw.items.map(item => validateTaskImportJob(item, { taskId })), ids = new Set<string>()
  for (let i = 0; i < items.length; i++) { const current = items[i]!, previous = items[i - 1]; if (ids.has(current.jobId)) bad('导入作业列表含重复 jobId'); ids.add(current.jobId); if (previous) { const left = Date.parse(previous.createdAt), right = Date.parse(current.createdAt); if (left < right || left === right && previous.jobId <= current.jobId) bad('导入作业列表未按 created_at DESC,id DESC 稳定降序') } }
  if (raw.nextCursor !== undefined && (typeof raw.nextCursor !== 'string' || !raw.nextCursor || raw.nextCursor.length > 4096 || CONTROL.test(raw.nextCursor))) bad('导入作业列表 nextCursor 无效'); return { items, ...(raw.nextCursor !== undefined ? { nextCursor: raw.nextCursor as string } : {}) }
}
export const IMPORT_JOB_ERROR_MESSAGES: Record<ImportJobErrorCode, string> = {
  reviewer_not_configured: '平台审核取证服务未配置，异步导入作业失败且未生成取件或候选。不会显示成功或通过；联系管理员配置后可重新上传。',
  extraction_busy: '审核取证服务正忙，异步导入作业失败且未归档取件或候选。不会自动重试上传，可稍后手动重新上传同一原件。',
  extraction_unavailable: '审核取证服务暂不可用，异步作业失败且未生成取件或候选。不会把失败当完成，可稍后重新上传。',
  extraction_timeout: '审核取证超时，异步作业失败且未归档可信取件或候选。不会显示为完成，可稍后重新上传。',
  extraction_failed: '审核取证失败或返回无法采用的结果，异步作业失败且未生成取件或候选。不显示部分通过或已修正。',
  assistant_unavailable: '候选映射助手不可用，异步作业失败且未归档可信取件或候选。请稍后重新上传或人工填写。',
  assistant_timeout: '候选映射超时，异步作业失败且未归档可信取件或候选。不会自动重试，可稍后重新上传。',
  assistant_failed: '候选映射失败或返回不合约内容，异步作业失败且未生成取件或候选。不把错误内容当候选。',
  quota_exceeded: '成功归档时达到每任务取件数量或累计原件字节上限，异步作业失败且本次未生成新取件或候选。既有取件仍保留，不显示为成功。',
  task_archived: '作业执行期间任务已归档，后台不得写入取件或候选，本作业失败且未生成取件或候选。历史取件只读保留；如需继续请恢复任务后手动重新上传新作业。',
  task_unavailable: '异步作业失败：作业绑定的固定任务修订或上传资料已不可用，未生成取件或候选；不会改用最新草稿或资源版本替代，请核对任务历史后重新上传。',
  storage_unavailable: '平台存储或加密处理暂不可用，异步作业失败且未归档可信取件或候选。不会把密文、残缺或错误内容当取件，可稍后重新上传。',
  invalid_document: '上传原件无法作为有效 DOCX 读取，异步作业失败且未生成取件或候选。请重新选择有效的单个 DOCX。',
  worker_interrupted: '后台工作进程多次中断或租约耗尽，异步作业失败且未归档取件或候选。不显示为完成，请手动重新上传新作业。',
  internal_error: '平台内部错误，异步导入作业失败且未生成可信取件或候选。不显示为成功或通过，可稍后重新上传。',
}
export function importJobFailureMessage(code: ImportJobErrorCode) { return IMPORT_JOB_ERROR_MESSAGES[code] }
export type ImportJobUiPhase = 'idle' | 'preparing' | 'uploading' | 'recovering' | 'queued' | 'running' | 'cancel_requested' | 'fetching_result' | 'succeeded' | 'failed' | 'cancelled' | 'error' | 'blocked'
export interface PlatformImportJobState { phase: ImportJobUiPhase; busy: boolean; error: string; failureKind?: string; job?: TaskImportJob; created?: boolean; transientFailures: number; nextRetryMs?: number; cancelling: boolean; cancelError: string; retryable?: 'poll' | 'result' | 'recovery'; message: string; resultLoaded?: boolean }
export function initialImportJobState(): PlatformImportJobState { return { phase: 'idle', busy: false, error: '', transientFailures: 0, cancelling: false, cancelError: '', message: '' } }
function statePhase(job: TaskImportJob): ImportJobUiPhase { if (job.status === 'running' && job.cancelRequested) return 'cancel_requested'; return job.status }
function statusMessage(job: TaskImportJob) { if (job.status === 'queued') return '作业已排队，等待平台后台取证与映射；尚未生成取件或候选，不代表完成或成功。'; if (job.status === 'running') return job.cancelRequested ? '取消请求已登记，等待平台终止并确认最终状态；确认前不把作业当已取消，也不显示候选。' : '平台后台正在只读取证并映射候选；尚未生成取件或候选，不代表完成或成功。'; if (job.status === 'succeeded') return '平台导入作业已成功归档为取件，正在重新读取完整候选。'; if (job.status === 'cancelled') return '作业已取消，平台未生成取件或候选；取消不等于成功取证。'; return '作业已失败，未归档可信取件或候选；不会显示为成功、完成或已修正。' }
export function importJobCreationFailure(error: unknown, guides: Guide[] = []): { kind: string; phase: 'error' | 'blocked'; retryable?: 'recovery'; message: string } {
  if (error instanceof ImportJobContractError || error instanceof TypeError || error instanceof SyntaxError) return { kind: 'uncertain', phase: 'error', retryable: 'recovery', message: error.message + ' 上传作业的受理结果未确认：平台可能已创建或占用活跃作业，本页不会自动重传上传或新建第二个作业。请先点击“重新发现最近导入作业”只读查询，确认无活跃作业后再决定是否手动上传同一原件。' }
  if (error instanceof ApiError) { const archived = error.code === 'task_archived' || error.status === 409 && error.code === 'task_archived'; const message = importErrorMessage(error, '上传取证', guides); return { kind: error.code || 'upload_failed', phase: archived || error.code === 'revision_conflict' || error.code === 'resource_version_mismatch' ? 'blocked' : 'error', ...(error.status >= 500 ? { retryable: 'recovery' as const } : {}), message: message + ' 未自动重传上传或新建第二个作业，不会改用同步导入。' } }
  return { kind: 'failed', phase: 'error', message: (error instanceof Error && error.message ? error.message : '上传取证失败') + '。未确认创建可信导入作业，不会自动重传或改用同步导入。' }
}
export function importJobPollingFailure(error: unknown): { kind: string; message: string } {
  if (error instanceof ImportJobContractError) return { kind: 'invalid', message: error.message + ' 已停止轮询且未把排队/执行中当作成功或失败，不会自动重传上传或改用同步导入。请手动重新查询或重新打开本页。' }
  if (error instanceof ApiError) { if (error.code === 'not_found' || error.status === 404) return { kind: 'failed', message: '导入取证作业不存在、已失效或不属于当前任务/账号单位；已停止轮询，本次不显示为完成或成功。不会自动重传或新建作业。' }; if (error.code === 'authentication_required' || error.status === 401) return { kind: 'unavailable', message: '登录状态已失效，无法继续查询异步导入作业最终状态；已停止轮询，不把最后看到的状态当成功。请重新登录后手动重新查询。' }; if (error.code === 'permission_denied' || error.status === 403) return { kind: 'unavailable', message: '当前账号无权查询该导入作业；已停止轮询，不显示为成功或候选。' }; if (error.code === 'invalid_input' || error.status === 400) return { kind: 'invalid', message: '平台拒绝了导入作业状态查询参数；已停止轮询，本次未取得最终状态，不伪造候选。' } }
  return { kind: 'failed', message: '查询异步导入作业失败：' + (error instanceof Error && error.message ? error.message : '平台拒绝了请求') + '。已停止轮询，不把未知状态当作成功、失败或取消；未自动重传上传，可手动重新查询。' }
}
export function isTransientImportJobPollError(error: unknown) { if (error instanceof ImportJobContractError || error instanceof ApiError && [400, 401, 403, 404].includes(error.status)) return false; return error instanceof TypeError || error instanceof SyntaxError || error instanceof ApiError && (error.status === 429 || error.status >= 500 || ['storage_unavailable', 'extraction_busy'].includes(error.code)) }
export function importJobCancelFailure(error: unknown) { if (error instanceof ImportJobContractError) return error.message + ' 取消结果未确认；不会自动重复取消，继续查询最终状态为准。'; if (error instanceof ApiError) { if (error.code === 'authentication_required' || error.status === 401) return '登录状态已失效，取消请求未确认；不会自动重复取消，将继续只读查询作业最终状态。'; if (error.code === 'permission_denied' || error.status === 403) return '当前账号无权取消该导入作业；取消未登记，继续查询平台最终状态。'; if (error.code === 'not_found' || error.status === 404) return '作业不存在或已失效，取消未执行；继续只读查询将确认最终状态。'; if (error.code === 'storage_unavailable' || error.status >= 500 || error.status === 429) return '平台暂时不可用或正忙，取消请求结果未确认；不会自动重复取消，作业可能仍在运行，将继续查询最终状态。'; } if (error instanceof TypeError || error instanceof SyntaxError) return '无法连接平台或未取得完整取消响应，取消结果未确认；不会自动重复取消，作业可能仍在运行，将继续只读查询最终状态。'; return (error instanceof Error && error.message ? error.message : '取消请求未完成') + '；不会自动重复取消，继续以平台最终状态为准。' }
export interface PlatformImportJobOptions {
  historyScope?: () => string
  taskId: () => string | null; taskArchived?: () => boolean; prepare: () => Promise<{ taskId: string; revision: number; objectIndex: number; resourceVersion: string }>; guides?: () => Guide[];
  loadResult: (job: TaskImportJob) => Promise<boolean>; refreshHistory?: () => Promise<void> | void; onState?: (state: PlatformImportJobState) => void;
  createJob?: typeof createImportJob; getJob?: typeof getImportJob; cancelJob?: typeof cancelImportJob; listJobs?: typeof listImportJobs;
  getRecentJobId?: () => string; rememberJobId?: (jobId: string) => void; forgetRecentJobId?: () => void;
  pollIntervalMs?: number; retryBaseMs?: number; retryMaxMs?: number; maxTransientRetries?: number; sleep?: (ms: number, signal?: AbortSignal) => Promise<void>;
}
/** 管理平台异步取证的保存、提交、轮询、取消、跨设备恢复和成功后的候选读取。 */
export class PlatformImportJobsController {
  private state: PlatformImportJobState = initialImportJobState(); private readonly options: PlatformImportJobOptions; private readonly createApi: typeof createImportJob; private readonly getApi: typeof getImportJob; private readonly cancelApi: typeof cancelImportJob; private readonly listApi: typeof listImportJobs
  private controller?: AbortController; private disposed = false; private generation = 0; private tracking = false; private wakePoll?: () => void; private skipDelay = false
  constructor(options: PlatformImportJobOptions) { this.options = options; this.createApi = options.createJob ?? createImportJob; this.getApi = options.getJob ?? getImportJob; this.cancelApi = options.cancelJob ?? cancelImportJob; this.listApi = options.listJobs ?? listImportJobs; this.emit() }
  private emit() { this.options.onState?.({ ...this.state, ...(this.state.job ? { job: { ...this.state.job } } : {}) }) } private update(next: Partial<PlatformImportJobState>) { this.state = { ...this.state, ...next }; this.emit() } snapshot() { return this.state }
  /**
   * 用途 固定作业身份、材料和历史来源，供后续轮询、取消及恢复时核对。
   * 参数 job 为已通过校验的作业。
   * 返回值 后续响应必须保持不变的字段。
   */
  private expected(job: TaskImportJob): ImportJobExpected {
    const { taskId, jobId, revision, objectIndex, resourceVersion, materialKind, fileName, fileDigest } = job
    return {
      taskId, jobId, revision, objectIndex, resourceVersion, materialKind, fileName, fileDigest,
      ...(job.historySource ? { historySource: job.historySource } : {}),
    }
  }
  private stopPolling() { this.generation++; this.controller?.abort(); this.controller = undefined; this.wakePoll?.(); this.wakePoll = undefined; this.tracking = false; this.skipDelay = false }
  attachTask() { this.stopPolling(); this.state = initialImportJobState(); this.emit() }
  private wait(ms: number, signal: AbortSignal): Promise<void> { return new Promise(resolve => { let done = false, timer: ReturnType<typeof setTimeout> | undefined; const finish = () => { if (done) return; done = true; if (timer !== undefined) clearTimeout(timer); signal.removeEventListener('abort', finish); if (this.wakePoll === finish) this.wakePoll = undefined; resolve() }; if (signal.aborted) { resolve(); return } this.wakePoll = finish; signal.addEventListener('abort', finish, { once: true }); if (this.options.sleep) void this.options.sleep(ms, signal).then(finish, finish); else timer = setTimeout(finish, ms) }) }
  private remember(job: TaskImportJob) { try { this.options.rememberJobId?.(job.jobId) } catch { /* 本机最近jobId仅作列表无果/失败时兜底，不存作业/候选内容。 */ } }
  /**
   * 用途 在保存前核对任务可写性和单个原件的来源，避免无效请求触发保存。
   * 参数 taskId 为任务标识，source 为本机原件或历史引用，materialKind 为所选类别。
   * 返回值 无，前置条件不满足时抛出错误。
   */
  private validateSubmission(
    taskId: string, source: File | HistorySelection, materialKind: ImportMaterialKind,
  ) {
    if (!UUID.test(taskId)) {
      throw new Error('当前没有有效的已保存平台任务，不能创建异步导入取证作业；旧版本机导入请继续使用「导入 Word（旧版）」，本页不会自动改用同步平台导入。')
    }
    if (this.options.taskArchived?.()) {
      throw new Error('任务已归档只读，不能上传新取证或创建导入作业；历史取件与已归档作业结果仍只读保留。')
    }
    if (!IMPORT_MATERIAL_KINDS.includes(materialKind)) throw new Error('原件材料类别无效，未提交。')
    if ('filingId' in source) {
      if (!this.options.historyScope?.()) throw new Error('无法确认历史材料访问权限，请重新登录。')
      if (!UUID.test(source.filingId) || !UUID.test(source.attachmentId) ||
          !Number.isSafeInteger(source.materialRevision) || source.materialRevision < 0) {
        throw new Error('历史材料来源无效，请重新选择。')
      }
      validFileName(source.fileName)
    } else {
      validateImportFile(source)
    }
  }

  /**
   * 用途 经保存闸门创建作业，本机上传和历史原件共用轮询及结果读取逻辑。
   * 参数 source 为用户选中的文件或历史来源，materialKind 为需核对的材料类别。
   * 返回值 作业取得可信候选时为真，失败或取消时为假。
   */
  async submitJob(source: File | HistorySelection, materialKind: ImportMaterialKind): Promise<boolean> {
    if (this.disposed || this.state.busy) return false
    const taskId = this.options.taskId()?.trim() || ''
    const history = 'filingId' in source
    const scope = history ? this.options.historyScope?.() : undefined
    try {
      this.validateSubmission(taskId, source, materialKind)
    } catch (error) {
      this.update({ ...initialImportJobState(), phase: 'blocked',
        error: error instanceof Error ? error.message : '文件无效。' })
      return false
    }

    this.stopPolling()
    const generation = ++this.generation
    this.controller = new AbortController()
    const signal = this.controller.signal
    this.update({ ...initialImportJobState(), job: undefined, phase: 'preparing', busy: true,
      message: '正在确认当前草稿已保存且没有版本冲突…' })
    let target
    try {
      target = await this.options.prepare()
    } catch (error) {
      if (this.disposed || signal.aborted || generation !== this.generation) return false
      this.update({ phase: 'error', busy: false, failureKind: 'blocked', message: '',
        error: importErrorMessage(error, history ? '历史材料取证' : '上传取证', this.options.guides?.()) })
      return false
    }
    if (this.disposed || signal.aborted || generation !== this.generation) return false
    if (target.taskId !== taskId || this.options.taskId() !== taskId || this.options.taskArchived?.() ||
        (history && (source.objectIndex !== target.objectIndex || scope !== this.options.historyScope?.()))) {
      this.update({ phase: 'blocked', busy: false, failureKind: 'blocked', message: '',
        error: '账号权限、任务或定级对象已变化，请重新选择原件。未创建导入作业。' })
      return false
    }

    this.update({ phase: 'uploading', busy: true, message: history
      ? '正在核对历史材料的权限及版本，尚未生成候选。'
      : '正在上传原件创建异步导入取证作业，受理后仍需等待平台生成候选。' })
    let created
    try {
      created = history
        ? await createHistoryImportJob(target, source, materialKind, signal)
        : await this.createApi(target.taskId, source, {
          expectedRevision: target.revision, materialKind, objectIndex: target.objectIndex,
        }, signal)
    } catch (error) {
      if (this.disposed || signal.aborted || generation !== this.generation || isAbort(error)) return false
      const failure = importJobCreationFailure(error, this.options.guides?.())
      const unavailable = history && error instanceof ApiError && error.status === 404
      this.update({ phase: failure.phase, busy: false, failureKind: failure.kind,
        retryable: failure.retryable, message: '', error: unavailable
          ? '历史材料或任务已失效、版本已变化或无访问权限。请刷新并重新选择。'
          : failure.message })
      return false
    }
    if (this.disposed || signal.aborted || generation !== this.generation) return false
    const job = created.job
    if (job.resourceVersion !== target.resourceVersion) {
      this.update({ phase: 'error', busy: false, failureKind: 'invalid', message: '',
        error: '导入作业响应固定资源版本与保存闸门确认版本不一致，未采用；不开始轮询或显示候选。' })
      return false
    }
    this.remember(job)
    const accepted = created.created ? '平台已创建新的异步导入取证作业。'
      : '平台复用已有相同修订/对象/材料/文件摘要的活跃作业，未重复上传或重复占用配额。'
    this.update({ job: { ...job }, created: created.created, phase: statePhase(job), busy: true,
      error: '', failureKind: undefined, retryable: undefined, message: accepted + statusMessage(job) })
    return await this.track(job, generation, signal)
  }
  private async track(job: TaskImportJob, generation: number, signal: AbortSignal): Promise<boolean> {
    this.tracking = true; let current = job
    try { while (!this.disposed && !signal.aborted && generation === this.generation) { current = this.state.job ?? current; if (IMPORT_JOB_TERMINAL.has(current.status)) return await this.finalize(current, generation); if (this.skipDelay) this.skipDelay = false; else await this.wait(this.options.pollIntervalMs ?? IMPORT_JOB_POLL_INTERVAL_MS, signal); if (this.disposed || signal.aborted || generation !== this.generation) return false; current = this.state.job ?? current; if (IMPORT_JOB_TERMINAL.has(current.status)) return await this.finalize(current, generation)
      try { const raw = await this.getApi(current.taskId, current.jobId, this.expected(current), signal); if (this.disposed || signal.aborted || generation !== this.generation) return false; const next = validateTaskImportJob(raw, this.expected(current)); current = next; if (IMPORT_JOB_TERMINAL.has(next.status)) return await this.finalize(next, generation); this.update({ job: { ...next }, phase: statePhase(next), busy: true, error: '', failureKind: undefined, transientFailures: 0, nextRetryMs: undefined, message: statusMessage(next) }) }
      catch (error) { if (this.disposed || signal.aborted || generation !== this.generation || isAbort(error)) return false; if (!isTransientImportJobPollError(error)) { const failure = importJobPollingFailure(error); this.update({ phase: 'error', busy: false, error: failure.message, failureKind: failure.kind, nextRetryMs: undefined, retryable: undefined, message: '' }); return false } const failures = this.state.transientFailures + 1, max = this.options.maxTransientRetries ?? IMPORT_JOB_MAX_TRANSIENT_RETRIES; if (failures > max) { this.update({ phase: 'error', busy: false, failureKind: 'poll_exhausted', retryable: 'poll', transientFailures: failures, nextRetryMs: undefined, message: '', error: '连续 ' + failures + ' 次查询异步导入作业最终状态失败（网络中断/服务暂不可用），已停止自动轮询。最后已知状态为 ' + current.status + '，不等于成功、失败或取消，未显示任何候选；原作业编号与固定目标仍保留，不会自动重传上传、重新提交或新建作业。请稍后点击“重新查询导入作业状态”手动重试同一 job。' }); return false } const base = this.options.retryBaseMs ?? IMPORT_JOB_RETRY_BASE_MS, cap = this.options.retryMaxMs ?? IMPORT_JOB_RETRY_MAX_MS, delay = Math.min(cap, base * 2 ** (failures - 1)); this.update({ job: { ...current }, phase: statePhase(current), busy: true, transientFailures: failures, nextRetryMs: delay, message: '查询导入作业状态临时失败（网络中断或平台503等，第 ' + failures + '/' + max + ' 次）；' + delay + 'ms 后自动重试同一 job，仍不重传上传，不把排队/执行中当作成功。' }); await this.wait(delay, signal); this.skipDelay = true; continue }
    } return false } finally { if (generation === this.generation) { this.tracking = false; this.wakePoll = undefined } }
  }
  /**
   * 用途 确认异步作业终态，只有成功且取件身份匹配时才加载候选并刷新历史。
   * 参数 job 是已核验的作业，generation 是本次任务请求序号。
   * 返回值 成功载入匹配候选时为真，失败、取消或任务切换时为假。
   */
  private async finalize(job: TaskImportJob, generation: number): Promise<boolean> {
    if (this.disposed || generation !== this.generation) return false
    if (job.status === 'failed') {
      const error = job.historySource && job.errorCode === 'task_unavailable'
        ? '任务修订或历史材料已失效，未生成候选。请刷新并重新选择可用材料。'
        : importJobFailureMessage(job.errorCode!)
      this.update({ phase: 'failed', job: { ...job }, busy: false, error, failureKind: 'job_failed',
        retryable: undefined, message: '', transientFailures: 0, nextRetryMs: undefined,
        cancelError: '', cancelling: false })
      return false
    }
    if (job.status === 'cancelled') { this.update({ phase: 'cancelled', job: { ...job }, busy: false, error: '', failureKind: undefined, retryable: undefined, message: '异步导入取证作业已取消，平台未生成取件、候选或采纳入口；取消不等于取证成功，也不会自动重新上传。', transientFailures: 0, nextRetryMs: undefined, cancelError: '', cancelling: false }); return false }
    if (job.status !== 'succeeded' || !job.importId) { this.update({ phase: 'error', job: { ...job }, busy: false, error: '导入作业终态与importId不一致，未读取取件或候选。', failureKind: 'invalid', message: '' }); return false }
    this.update({ phase: 'fetching_result', job: { ...job }, busy: true, error: '', failureKind: undefined, retryable: undefined, message: '导入作业已成功并归档为取件 ' + job.importId + '；正在 GET 原 /imports/' + job.importId + ' 获取完整提案与候选，状态202/queued/running/succeeded均不直接充当候选结果。' })
    try { const loaded = await this.options.loadResult(job); if (this.disposed || generation !== this.generation) return false; if (!loaded) throw new Error('读取完整取件或候选失败'); try { await this.options.refreshHistory?.() } catch { /* 结果已读取；历史刷新失败保留当前候选，可手动按筛选刷新。 */ } if (this.disposed || generation !== this.generation) return false; this.update({ phase: 'succeeded', job: { ...job }, busy: false, error: '', failureKind: undefined, retryable: undefined, resultLoaded: true, transientFailures: 0, nextRetryMs: undefined, cancelError: '', cancelling: false, message: '异步导入取证作业已完成，已重新读取平台取件 ' + job.importId + ' 的完整候选并刷新历史列表。候选仍只是建议，不自动采纳或写入任何字段；请核对原文、范围并明确勾选 ready 候选后由你决定是否采纳。' }); return true }
    catch { if (this.disposed || generation !== this.generation) return false; this.update({ phase: 'error', job: { ...job }, busy: false, failureKind: 'result_load_failed', retryable: 'result', resultLoaded: false, error: '平台异步导入作业已成功归档为取件 ' + job.importId + '，但读取完整取件/候选详情失败，本次未展示为新的候选结果，也未自动采纳或写入。请点击“重试读取导入作业结果”（只重新 GET 同一 importId 详情，不会重传原件、新建作业或改用同步导入）；也可在历史列表手动读取。', message: '' }); return false }
  }
  async retryPoll(): Promise<boolean> { if (this.disposed || this.state.busy || this.state.retryable !== 'poll' || !this.state.job) return false; const job = { ...this.state.job }; this.stopPolling(); const generation = ++this.generation; this.controller = new AbortController(); this.skipDelay = true; this.update({ ...this.state, phase: statePhase(job), busy: true, error: '', failureKind: undefined, retryable: undefined, message: '正在手动重新查询原导入作业状态；不会重新上传原件、创建新 job 或改用同步导入。' }); return await this.track(job, generation, this.controller.signal) }
  async retryResultLoad(): Promise<boolean> { if (this.disposed || this.state.busy || this.state.retryable !== 'result' || !this.state.job || this.state.job.status !== 'succeeded') return false; const generation = ++this.generation, job = { ...this.state.job }; this.tracking = true; try { return await this.finalize(job, generation) } finally { if (generation === this.generation) this.tracking = false } }
  async cancel(): Promise<boolean> { if (this.disposed || this.state.cancelling) return false; const job = this.state.job; if (!job || (job.status !== 'queued' && job.status !== 'running') || job.cancelRequested) return false; const generation = this.generation, taskId = job.taskId; this.update({ cancelling: true, cancelError: '', message: '正在向平台登记取消导入作业请求…未确认前不把作业当已取消。' }); let next: TaskImportJob
    try { next = validateTaskImportJob(await this.cancelApi(taskId, job.jobId, this.expected(job)), this.expected(job)) } catch (error) { if (this.disposed || generation !== this.generation) return false; if (error instanceof ApiError && error.code === 'job_not_cancellable') { this.update({ cancelling: false, cancelError: '', message: '平台显示作业已结束，不能再取消；正在重新查询最终状态，请以平台终态为准。' }); if (this.tracking) { this.skipDelay = true; this.wakePoll?.() } else if (this.state.job) await this.restartPolling(this.state.job); return false } this.update({ cancelling: false, cancelError: importJobCancelFailure(error) }); return false }
    if (this.disposed || generation !== this.generation) return false; const terminal = IMPORT_JOB_TERMINAL.has(next.status); this.update({ job: { ...next }, cancelling: false, cancelError: '', phase: terminal ? statePhase(job) : statePhase(next), message: terminal ? '平台已登记取消并返回终态 ' + next.status + '，正在确认最终状态…' : statusMessage(next) }); if (this.tracking) this.wakePoll?.(); else await this.restartPolling(next, terminal); return true }
  private async restartPolling(job: TaskImportJob, immediate = true) { this.stopPolling(); const generation = ++this.generation; this.controller = new AbortController(); this.skipDelay = immediate; this.update({ ...this.state, job: { ...job }, busy: true, error: '', failureKind: undefined, retryable: undefined, message: '正在只读确认导入作业最终状态…' }); return await this.track(job, generation, this.controller.signal) }
  async restore(): Promise<boolean> { if (this.disposed || this.state.busy) return false; const taskId = this.options.taskId()?.trim() || ''; if (!UUID.test(taskId)) return false; this.stopPolling(); const generation = ++this.generation; this.controller = new AbortController(); const signal = this.controller.signal; this.update({ ...initialImportJobState(), phase: 'recovering', busy: true, message: '正在从平台导入作业列表发现本任务最近作业（不依赖本机编号）…' }); let candidate: TaskImportJob | undefined, listError: unknown = null
    try { try { const page = await this.listApi(taskId, { limit: 10 }, signal); if (this.disposed || signal.aborted || generation !== this.generation) return false; candidate = page.items.find(item => !IMPORT_JOB_TERMINAL.has(item.status)) ?? page.items[0] } catch (error) { if (this.disposed || signal.aborted || generation !== this.generation || isAbort(error)) return false; listError = error }
      if (!candidate) { const recent = (this.options.getRecentJobId?.() || '').trim(); if (UUID.test(recent)) { try { candidate = validateTaskImportJob(await this.getApi(taskId, recent, {}, signal), { taskId, jobId: recent }) } catch (error) { if (this.disposed || signal.aborted || generation !== this.generation || isAbort(error)) return false; if (error instanceof ApiError && (error.status === 404 || error.code === 'not_found')) { this.options.forgetRecentJobId?.(); this.update({ ...initialImportJobState(), message: '' }); return false } if (!listError) listError = error } } }
      if (!candidate) { if (listError) { const message = listError instanceof ImportJobContractError ? listError.message : importJobPollingFailure(listError).message; this.update({ phase: 'error', busy: false, failureKind: 'recovery', retryable: 'recovery', error: '恢复最近导入作业失败：' + message + ' 尚未取得作业状态，不显示为完成、成功或没有作业；可点击“重新发现最近导入作业”手动重试，不会自动重传原件。', message: '' }); return false } this.update({ ...initialImportJobState(), message: '' }); return false }
      if (candidate.status === 'queued' || candidate.status === 'running') { const fresh = validateTaskImportJob(await this.getApi(taskId, candidate.jobId, this.expected(candidate), signal), this.expected(candidate)); if (this.disposed || signal.aborted || generation !== this.generation) return false; candidate = fresh } if (this.disposed || signal.aborted || generation !== this.generation) return false } catch (error) { if (this.disposed || signal.aborted || generation !== this.generation || isAbort(error)) return false; const message = error instanceof ImportJobContractError ? error.message : importJobPollingFailure(error).message; this.update({ phase: 'error', busy: false, failureKind: 'recovery', retryable: 'recovery', error: '核对最近导入作业失败：' + message + ' 未把旧状态当最终状态；可点击“重新发现最近导入作业”手动重试，不会重新上传原件。', message: '' }); return false }
    this.remember(candidate); if (candidate.status === 'succeeded') { this.update({ job: { ...candidate }, phase: 'recovering', busy: true, message: '发现已成功的导入作业，正在读取其归档取件与候选…' }); return await this.finalize(candidate, generation) } if (IMPORT_JOB_TERMINAL.has(candidate.status)) { this.tracking = true; try { return await this.finalize(candidate, generation) } finally { this.tracking = false } } this.update({ job: { ...candidate }, phase: statePhase(candidate), busy: true, error: '', failureKind: undefined, retryable: undefined, message: '已从平台发现并恢复本任务' + (candidate.status === 'running' ? '执行中' : '排队中') + '导入作业；继续只读轮询，不重传原件或新建作业。' + statusMessage(candidate) }); return await this.track(candidate, generation, signal) }
  dispose() { this.disposed = true; this.stopPolling() }
}
