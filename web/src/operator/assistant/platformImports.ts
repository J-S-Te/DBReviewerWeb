import { ApiError, api, apiResponse, isAbort, params } from '../../lib/api.ts'
import type { Guide, Values, PendingChecks } from './fields.ts'
import type { Batch, SkippedOption } from './batch.ts'
import { getPlatformTask, taskOperationId, type TaskDetail, type TaskReceipt } from './platformTasks.ts'
import type { PlatformCheckTarget } from './platformChecks.ts'
import { quotaExceededMessage } from './platformQuotas.ts'
import { isTaskArchivedError, taskArchivedMessage } from './platformArchive.ts'

const ROOT = '/api' as const
const TASKS = '/operator/filing-assistant/tasks'
export const IMPORT_FILE_LIMIT = 20 * 1024 * 1024
export const IMPORT_MATERIAL_KINDS = ['filing_form', 'classification_report'] as const
export type ImportMaterialKind = typeof IMPORT_MATERIAL_KINDS[number]
export type CandidateStatus = 'ready' | 'needs_review' | 'unsupported'
export type TargetScope = 'unit' | 'object' | 'data_item'
export type ImportAdoptionStatus = 'never_applied' | 'applied' | 'undone'
export const IMPORT_EXTRACTION_STATUSES = ['extracted', 'partial', 'ambiguous', 'unsupported', 'failed'] as const
export type ImportExtractionStatus = typeof IMPORT_EXTRACTION_STATUSES[number]
export const IMPORT_ADOPTION_STATUSES = ['never_applied', 'applied', 'undone'] as const
export const IMPORT_HISTORY_OBJECT_INDEX_MAX = 1_000_000
export const IMPORT_HISTORY_DEFAULT_LIMIT = 20
export const IMPORT_HISTORY_MAX_LIMIT = 100
export interface ImportCounts { total: number; ready: number; needsReview: number; unsupported: number }
export interface ImportAdoptionFields {
  adoptionStatus?: ImportAdoptionStatus; appliedRevision?: number; appliedAt?: string; undoneRevision?: number; undoneAt?: string;
}

export const IMPORT_UUID = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i
export interface HistoryReference {
  filingId: string
  materialRevision: number
  attachmentId: string
}
export interface HistorySource extends HistoryReference {
  selectedAt: string
}
export interface ImportSource { semantic: string; label: string }
export interface ImportEvidence {
  precision: string; paragraph?: number; table?: number; row?: number; column?: number; section?: string; quote?: string;
}
export interface ImportMappedField {
  fieldId: string; docType?: string; section: string; factKey?: string; relation?: string; value: string;
}
export interface ImportReason { code: string; message: string }
export interface ExtractionProposal {
  itemId: string; source: ImportSource; sourceStatus?: string; rawValue: string; normalizedCandidate?: string;
  candidateValue?: string; status: CandidateStatus; targetScope: TargetScope; targetRef?: string; fieldId?: string;
  factKey?: string; mappedFields: ImportMappedField[]; affectedFieldIds: string[]; evidence: ImportEvidence[];
  ownership?: { scope?: string; objectHintRef?: string }; sourceReasons?: string[]; reasons: ImportReason[];
}
export interface ExtractionProposalDocument {
  contractVersion?: string; extractionContractVersion?: string; extractionStatus?: string;
  extractionUnsupportedReasons?: string[]; guideVersion?: string; mappingVersion?: string; resourceVersion?: string;
  counts?: { total?: number; ready?: number; needsReview?: number; unsupported?: number };
  proposals: ExtractionProposal[];
}
export interface TaskImportRecord extends ImportAdoptionFields {
  historySource?: HistorySource
  importId: string; taskId: string; revision: number; objectIndex: number; materialKind: string;
  fileName: string; fileDigest: string; extractionStatus: string; reviewerRevision?: string;
  resourceVersion: string; guideVersion?: string; mappingVersion?: string; proposal: ExtractionProposalDocument;
  createdAt: string;
}
/** 平台历史取件摘要：只含归属、提取计数和公开采纳状态，不含候选原文/证据/原件。 */
export interface TaskImportSummary extends ImportAdoptionFields {
  historySource?: HistorySource
  importId: string; taskId: string; revision: number; objectIndex: number; materialKind: ImportMaterialKind;
  fileName: string; fileDigest: string; extractionStatus: string; reviewerRevision: string; resourceVersion: string;
  guideVersion: string; mappingVersion: string; counts: ImportCounts; createdAt: string; adoptionStatus: ImportAdoptionStatus;
}
export interface TaskImportListPage { items: TaskImportSummary[]; nextCursor?: string }
/** 服务端权威筛选；四筛选任意组合 AND，未设置的键完全不发送。 */
export interface ImportHistoryFilters {
  materialKind?: ImportMaterialKind; extractionStatus?: ImportExtractionStatus; adoptionStatus?: ImportAdoptionStatus; objectIndex?: number;
}
export interface TaskImportListQuery extends ImportHistoryFilters { limit?: number; cursor?: string }
export interface ImportHistoryState {
  items: TaskImportSummary[]; nextCursor?: string; loading: boolean; loadingMore: boolean; loaded: boolean; error: string;
}
export interface CreateImportInput { expectedRevision: number; materialKind: ImportMaterialKind; objectIndex?: number }
export interface ApplySelection { proposalId: string; sheetIndex?: number }
export interface ApplyImportInput { expectedRevision: number; operationId: string; selections: ApplySelection[] }
export interface UndoImportInput { expectedRevision: number; operationId: string }
export interface UndoConflict { scope: 'shared' | 'object' | 'sheet'; objectIndex?: number; sheetIndex?: number; fieldId: string }
export interface ImportSelection { selected: boolean; sheetIndex?: number }
export type ImportPhase = 'idle' | 'importing' | 'ready' | 'applying' | 'applied' | 'undoing' | 'undone' | 'error'
export interface AppliedImportBatch { importId: string; revision: number; proposalIds: string[]; operationId: string }
export interface UndoneImportBatch { importId: string; revision: number; restoredFrom: number }
export interface PlatformImportState {
  phase: ImportPhase; busy: boolean; error: string; record?: TaskImportRecord;
  selections: Record<string, ImportSelection>; applied?: AppliedImportBatch; undone?: UndoneImportBatch;
  pendingKind?: 'apply' | 'undo' | 'reload';
  history: ImportHistoryState;
}

export class ImportContractError extends Error {
  constructor(message: string) { super(message); this.name = 'ImportContractError' }
}
function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}
function record(value: unknown, label: string) {
  if (!isRecord(value)) throw new ImportContractError(label + '格式无效，未采用该响应，也未写入任何内容。')
  return value
}
function str(value: unknown, fallback = '') { return typeof value === 'string' ? value : fallback }
function integer(value: unknown) { return typeof value === 'number' && Number.isInteger(value) ? value : undefined }
function strings(value: unknown) { return Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string') : [] }
function mappedFields(value: unknown): ImportMappedField[] {
  if (value === undefined) return []
  if (!Array.isArray(value)) throw new ImportContractError('候选映射字段格式无效，未采用该响应，也未写入任何内容。')
  return value.map(item => {
    if (!isRecord(item) || typeof item.fieldId !== 'string' || typeof item.value !== 'string') {
      throw new ImportContractError('候选映射字段缺少明确字段或值，未采用该响应，也未写入任何内容。')
    }
    return { fieldId: item.fieldId, section: str(item.section, item.fieldId), value: item.value,
      ...(typeof item.docType === 'string' ? { docType: item.docType } : {}),
      ...(typeof item.factKey === 'string' ? { factKey: item.factKey } : {}),
      ...(typeof item.relation === 'string' ? { relation: item.relation } : {}) }
  })
}
function evidenceList(value: unknown): ImportEvidence[] {
  if (!Array.isArray(value)) return []
  return value.flatMap(item => {
    if (!isRecord(item)) return []
    return [{ precision: str(item.precision), ...(integer(item.paragraph) !== undefined ? { paragraph: integer(item.paragraph)! } : {}),
      ...(integer(item.table) !== undefined ? { table: integer(item.table)! } : {}),
      ...(integer(item.row) !== undefined ? { row: integer(item.row)! } : {}),
      ...(integer(item.column) !== undefined ? { column: integer(item.column)! } : {}),
      ...(typeof item.section === 'string' ? { section: item.section } : {}),
      ...(typeof item.quote === 'string' ? { quote: item.quote } : {}) }]
  })
}
function reasons(value: unknown): ImportReason[] {
  if (!Array.isArray(value)) return []
  return value.flatMap(item => isRecord(item) && typeof item.message === 'string'
    ? [{ code: str(item.code), message: item.message }] : [])
}
/**
 * 用途 核对历史原件的来源和选择时间，防止作业轮询或归档回读时更换原件。
 * 参数 raw 为服务端来源，expected 为已选来源，null 限定本机上传，省略则仅校验格式。
 * 返回值 可展示的来源字段，来源缺失、格式错误或与选择不符时拒绝本次响应。
 */
export function historySourceFields(
  raw: unknown, expected?: (HistoryReference & { selectedAt?: string }) | null,
): { historySource?: HistorySource } {
  if (raw === undefined && !expected) return {}
  const source = record(raw, '历史备案来源')
  const { filingId, materialRevision, attachmentId, selectedAt } = source
  if (Object.keys(source).length !== 4 ||
      typeof filingId !== 'string' || !IMPORT_UUID.test(filingId) ||
      typeof attachmentId !== 'string' || !IMPORT_UUID.test(attachmentId) ||
      typeof materialRevision !== 'number' || !Number.isSafeInteger(materialRevision) ||
      materialRevision < 0 || !isoTime(selectedAt) || !/^\d{4}-\d{2}-\d{2}T/.test(selectedAt)) {
    throw new ImportContractError('历史备案来源或时间无效，未采用本次响应。')
  }
  if (expected === null || (expected && (
    filingId !== expected.filingId || materialRevision !== expected.materialRevision ||
    attachmentId !== expected.attachmentId ||
    (expected.selectedAt && Date.parse(selectedAt) !== Date.parse(expected.selectedAt))
  ))) {
    throw new ImportContractError('历史备案来源与所选材料不一致，请重新核对。')
  }
  return { historySource: { filingId, materialRevision, attachmentId, selectedAt } }
}

/**
 * 用途 解析并校验平台取证件响应，仅接受与当前任务、修订、对象和材料类别一致的原始候选文档。
 * 参数 raw 为平台响应；expected 为发起取证或重读时的归属预期。
 * 返回值 独立规范化取件记录；候选只是建议，不修改任务。
 */
export function validateImportRecord(raw: unknown, expected: {
  taskId: string; revision?: number; objectIndex?: number; materialKind?: string
  historySource?: HistorySource | null
}): TaskImportRecord {
  const value = record(raw, '审核取证响应')
  const sourceFields = historySourceFields(value.historySource, expected.historySource)
  const importId = typeof value.importId === 'string' ? value.importId.trim() : ''
  if (!importId || importId.length > 128) throw new ImportContractError('取件编号缺失或格式无效，未写入任何内容。')
  if (value.taskId !== expected.taskId) throw new ImportContractError('取件记录不属于当前任务，未采用。')
  const revision = integer(value.revision)
  if (revision === undefined || revision <= 0 || (expected.revision !== undefined && revision !== expected.revision)) {
    throw new ImportContractError('取件记录不是当前已保存修订，未采用；请重新取证。')
  }
  const objectIndex = integer(value.objectIndex)
  if (objectIndex === undefined || objectIndex < 0 || (expected.objectIndex !== undefined && objectIndex !== expected.objectIndex)) {
    throw new ImportContractError('取件记录的对象与当前对象不一致，未采用。')
  }
  const materialKind = str(value.materialKind)
  if (expected.materialKind !== undefined && materialKind !== expected.materialKind) {
    throw new ImportContractError('取件记录的来源材料类别与本次上传不一致，未采用。')
  }
  if (typeof value.resourceVersion !== 'string' || !value.resourceVersion.trim()) throw new ImportContractError('取件响应缺少真实资源版本，未采用。')
  if (typeof value.createdAt !== 'string' || !Number.isFinite(Date.parse(value.createdAt))) throw new ImportContractError('取件时间格式无效，未采用。')
  const proposalRaw = record(value.proposal, '候选方案')
  if (!Array.isArray(proposalRaw.proposals)) throw new ImportContractError('候选方案缺少 proposals 列表，未采用。')
  const seen = new Set<string>()
  const proposals: ExtractionProposal[] = proposalRaw.proposals.map(item => {
    const p = record(item, '候选项')
    if (typeof p.itemId !== 'string' || !p.itemId || seen.has(p.itemId)) throw new ImportContractError('候选项编号缺失或重复，未采用。')
    seen.add(p.itemId)
    const status = p.status
    if (status !== 'ready' && status !== 'needs_review' && status !== 'unsupported') throw new ImportContractError('候选项状态未知，未采用。')
    const source = isRecord(p.source) ? p.source : {}
    let targetScope: TargetScope = 'object'
    if (status === 'ready' || p.targetScope === 'unit' || p.targetScope === 'object' || p.targetScope === 'data_item') {
      if (p.targetScope !== 'unit' && p.targetScope !== 'object' && p.targetScope !== 'data_item') throw new ImportContractError('就绪候选缺少可识别目标范围，未采用。')
      targetScope = p.targetScope
    }
    return { itemId: p.itemId, source: { semantic: str(source.semantic), label: str(source.label, str(source.semantic)) },
      sourceStatus: str(p.sourceStatus), rawValue: str(p.rawValue), normalizedCandidate: str(p.normalizedCandidate),
      ...(typeof p.candidateValue === 'string' ? { candidateValue: p.candidateValue } : {}), status, targetScope,
      ...(typeof p.targetRef === 'string' ? { targetRef: p.targetRef } : {}),
      ...(typeof p.fieldId === 'string' ? { fieldId: p.fieldId } : {}),
      ...(typeof p.factKey === 'string' ? { factKey: p.factKey } : {}),
      mappedFields: mappedFields(p.mappedFields), affectedFieldIds: strings(p.affectedFieldIds),
      evidence: evidenceList(p.evidence),
      ...(isRecord(p.ownership) ? { ownership: { scope: str(p.ownership.scope), objectHintRef: str(p.ownership.objectHintRef) } } : {}),
      sourceReasons: strings(p.sourceReasons), reasons: reasons(p.reasons) }
  })
  const proposal: ExtractionProposalDocument = { proposals,
    ...(typeof proposalRaw.contractVersion === 'string' ? { contractVersion: proposalRaw.contractVersion } : {}),
    ...(typeof proposalRaw.extractionContractVersion === 'string' ? { extractionContractVersion: proposalRaw.extractionContractVersion } : {}),
    ...(typeof proposalRaw.extractionStatus === 'string' ? { extractionStatus: proposalRaw.extractionStatus } : {}),
    ...(Array.isArray(proposalRaw.extractionUnsupportedReasons) ? { extractionUnsupportedReasons: strings(proposalRaw.extractionUnsupportedReasons) } : {}),
    ...(typeof proposalRaw.guideVersion === 'string' ? { guideVersion: proposalRaw.guideVersion } : {}),
    ...(typeof proposalRaw.mappingVersion === 'string' ? { mappingVersion: proposalRaw.mappingVersion } : {}),
    ...(typeof proposalRaw.resourceVersion === 'string' ? { resourceVersion: proposalRaw.resourceVersion } : {}),
    counts: isRecord(proposalRaw.counts) ? { total: integer(proposalRaw.counts.total) ?? 0, ready: integer(proposalRaw.counts.ready) ?? 0,
      needsReview: integer(proposalRaw.counts.needsReview) ?? 0, unsupported: integer(proposalRaw.counts.unsupported) ?? 0 } : undefined }
  const adoption = adoptionFields(value)
  if (!adoption) throw new ImportContractError('取件记录的采纳状态字段无效，未采用该响应。')
  return { importId, taskId: expected.taskId, revision, objectIndex, materialKind, fileName: str(value.fileName),
    fileDigest: str(value.fileDigest), extractionStatus: str(value.extractionStatus),
    ...(typeof value.reviewerRevision === 'string' ? { reviewerRevision: value.reviewerRevision } : {}),
    resourceVersion: value.resourceVersion, guideVersion: str(value.guideVersion), mappingVersion: str(value.mappingVersion),
    proposal, createdAt: value.createdAt, ...adoption, ...sourceFields }
}

export function validateImportFile(file: File) {
  if (!file || !file.name || !/\.docx$/i.test(file.name)) throw new Error('审核取证首批只接受单个 DOCX 原件。')
  if (file.size <= 0) throw new Error('所选 DOCX 文件为空，请重新选择。')
  if (file.size > IMPORT_FILE_LIMIT) throw new Error('所选 DOCX 超过 20 MiB 上限，请压缩或拆分原件后再取证。')
}
export function importTaskPath(taskId: string) { return TASKS + '/' + encodeURIComponent(taskId) + '/imports' }
export function importRecordPath(taskId: string, importId: string) {
  return importTaskPath(taskId) + '/' + encodeURIComponent(importId)
}

/**
 * 用途 构造同步导入与异步导入作业共用的 multipart：唯一 request JSON 字段与唯一 original DOCX。
 * 参数 file 已选原件，input 为 expectedRevision/materialKind/objectIndex?；不接受额外字段或客户端归属。返回值新的 FormData，由平台生成 boundary。
 */
export function buildImportUploadForm(file: File, input: CreateImportInput) {
  validateImportFile(file)
  const form = new FormData()
  form.append('request', JSON.stringify(input))
  form.append('original', file, file.name)
  return form
}
/** 上传单个 DOCX 与 request 表单字段；不向任何模型发送原件或候选。 */
export async function createTaskImport(taskId: string, file: File, input: CreateImportInput, signal?: AbortSignal) {
  const form = buildImportUploadForm(file, input)
  return await api<TaskImportRecord>(importTaskPath(taskId), { method: 'POST', apiRoot: ROOT, body: form, signal })
}
export async function getTaskImport(taskId: string, importId: string, signal?: AbortSignal) {
  return await api<TaskImportRecord>(importRecordPath(taskId, importId), { apiRoot: ROOT, signal })
}
/**
 * 用途 严格规范化服务端历史筛选四参数：只接受精确枚举/非负规范整数0..1000000，未设置键不发送，绝不传客户端本地分类。
 * 参数 raw 为 materialKind/extractionStatus/adoptionStatus/objectIndex 可选组合。
 * 返回值 独立新对象（固定键顺序）；未知键、字符串数字、大小写/别名/空值均在发请求前拒绝。
 */
export function normalizeImportHistoryFilters(raw: unknown): ImportHistoryFilters {
  if (raw === null || typeof raw !== 'object' || Array.isArray(raw)) throw new ImportContractError('历史取件筛选参数格式无效，未发送请求；请重置筛选后重试。')
  const input = raw as Record<string, unknown>
  if (Object.keys(input).some(key => !['materialKind', 'extractionStatus', 'adoptionStatus', 'objectIndex'].includes(key))) throw new ImportContractError('历史取件不支持该筛选参数或客户端本地分类，未发送请求；请重置筛选使用平台支持的选项。')
  const result: ImportHistoryFilters = {}
  if (input.materialKind !== undefined) {
    if (typeof input.materialKind !== 'string' || !(IMPORT_MATERIAL_KINDS as readonly string[]).includes(input.materialKind)) throw new ImportContractError('历史取件材料类别筛选不受支持（仅 filing_form 或 classification_report），未发送请求，也未用本地过滤冒充服务端筛选。')
    result.materialKind = input.materialKind as ImportMaterialKind
  }
  if (input.extractionStatus !== undefined) {
    if (typeof input.extractionStatus !== 'string' || !(IMPORT_EXTRACTION_STATUSES as readonly string[]).includes(input.extractionStatus)) throw new ImportContractError('历史取件提取状态筛选不受支持（仅 extracted/partial/ambiguous/unsupported/failed），未发送请求，也未用本地过滤冒充服务端筛选。')
    result.extractionStatus = input.extractionStatus as ImportExtractionStatus
  }
  if (input.adoptionStatus !== undefined) {
    if (typeof input.adoptionStatus !== 'string' || !(IMPORT_ADOPTION_STATUSES as readonly string[]).includes(input.adoptionStatus)) throw new ImportContractError('历史取件采纳状态筛选不受支持（仅 never_applied/applied/undone；applicable/stale 是本地展示分类，不是服务端参数），未发送请求。')
    result.adoptionStatus = input.adoptionStatus as ImportAdoptionStatus
  }
  if (input.objectIndex !== undefined) {
    if (typeof input.objectIndex !== 'number' || !Number.isInteger(input.objectIndex) || input.objectIndex < 0 || input.objectIndex > IMPORT_HISTORY_OBJECT_INDEX_MAX) throw new ImportContractError('历史取件对象序号筛选必须为 0 到 1000000 的规范非负整数，未发送请求。')
    result.objectIndex = input.objectIndex
  }
  return result
}
/**
 * 用途 生成历史取件 GET 的合法查询：limit/cursor 分页及四个可选服务端筛选，不发送本地 applicable/stale 或客户端过滤结果。
 * 参数 input 为分页与筛选精确契约。返回值编码查询串；非法输入在发请求前拒绝。
 */
export function importListQuery(input: TaskImportListQuery = {}) {
  if (input === null || typeof input !== 'object' || Array.isArray(input)) throw new ImportContractError('历史取件分页参数无效，未发送请求。')
  const allowed = ['limit', 'cursor', 'materialKind', 'extractionStatus', 'adoptionStatus', 'objectIndex']
  if (Object.keys(input).some(key => !allowed.includes(key))) throw new ImportContractError('历史取件查询含不支持的参数，未发送请求。')
  if (input.limit !== undefined && (typeof input.limit !== 'number' || !Number.isInteger(input.limit) || input.limit < 1 || input.limit > IMPORT_HISTORY_MAX_LIMIT)) {
    throw new ImportContractError('历史取件每页数量必须是 1 到 100 的整数，未发送请求。')
  }
  if (input.cursor !== undefined && (typeof input.cursor !== 'string' || !input.cursor || input.cursor.length > 4096 || /[\x00-\x20\x7f]/.test(input.cursor))) {
    throw new ImportContractError('历史取件分页游标必须完整来自上一页 nextCursor，未发送请求。')
  }
  const filters = normalizeImportHistoryFilters({ materialKind: input.materialKind, extractionStatus: input.extractionStatus, adoptionStatus: input.adoptionStatus, objectIndex: input.objectIndex })
  return params({ limit: input.limit, cursor: input.cursor, materialKind: filters.materialKind, extractionStatus: filters.extractionStatus, adoptionStatus: filters.adoptionStatus, objectIndex: filters.objectIndex })
}
export async function listTaskImports(taskId: string, input: TaskImportListQuery = {}, signal?: AbortSignal) {
  return await api<unknown>(importTaskPath(taskId) + importListQuery(input), { apiRoot: ROOT, signal })
}
export async function applyTaskImport(taskId: string, importId: string, input: ApplyImportInput, signal?: AbortSignal) {
  return await api<TaskReceipt>(importRecordPath(taskId, importId) + '/apply', { method: 'POST', apiRoot: ROOT, body: input, signal })
}
export async function undoTaskImport(taskId: string, importId: string, input: UndoImportInput, signal?: AbortSignal) {
  return await api<TaskReceipt>(importRecordPath(taskId, importId) + '/undo', { method: 'POST', apiRoot: ROOT, body: input, signal })
}
/** 鉴权下载平台留存的本次取证原件；非 DOCX 响应不冒充成功。 */
export async function downloadTaskImportOriginal(taskId: string, importId: string, signal?: AbortSignal) {
  const response = await apiResponse(importRecordPath(taskId, importId) + '/original', { apiRoot: ROOT, signal })
  const type = response.headers.get('Content-Type')?.split(';')[0]?.trim().toLowerCase()
  if (type !== 'application/vnd.openxmlformats-officedocument.wordprocessingml.document') {
    throw new ImportContractError('平台未返回原始 DOCX 文件，未发起下载。')
  }
  const blob = await response.blob()
  if (!blob.size) throw new ImportContractError('平台返回的原始 DOCX 为空，未发起下载。')
  return blob
}

/** 候选项是否具备服务端明确映射与完整候选值；这只是允许勾选的必要条件，不代表事实已经确认。 */
export function proposalIsWritable(proposal: ExtractionProposal) {
  return proposal.status === 'ready' && proposal.mappedFields.length > 0 &&
    proposal.mappedFields.every(field => typeof field.value === 'string' && field.value.trim() !== '') &&
    (proposal.targetScope === 'unit' || proposal.targetScope === 'object' || proposal.targetScope === 'data_item')
}
export function proposalStatusLabel(status: CandidateStatus) {
  return status === 'ready' ? '可确认' : status === 'needs_review' ? '需人工核对' : '不支持或无法识别'
}
export function proposalReasonText(proposal: ExtractionProposal) {
  const list = proposal.reasons.map(reason => reason.message).filter(Boolean)
  for (const reason of proposal.sourceReasons ?? []) if (reason && !list.includes(reason)) list.push(reason)
  return list
}
export function proposalCandidateText(proposal: ExtractionProposal) {
  if (proposal.candidateValue?.trim()) return proposal.candidateValue
  const nonempty = proposal.mappedFields.map(field => field.value).filter(value => value.trim())
  return nonempty.length ? nonempty.join('；') : '无可用候选值'
}
export function evidenceLocation(evidence: ImportEvidence) {
  const parts: string[] = []
  if (evidence.precision === 'cell' && evidence.table && evidence.row && evidence.column) {
    parts.push('表格 ' + evidence.table + ' · 第 ' + evidence.row + ' 行 · 第 ' + evidence.column + ' 列')
  } else if (evidence.precision === 'paragraph' && evidence.paragraph) parts.push('第 ' + evidence.paragraph + ' 段')
  else if (evidence.section) parts.push(evidence.section)
  else if (evidence.precision === 'section') parts.push('仅有章节级线索，未定位到具体章节名')
  else if (evidence.precision) parts.push(evidence.precision)
  if (evidence.section && !parts.includes(evidence.section) && evidence.precision !== 'section') parts.push(evidence.section)
  return parts.join(' · ') || '仅有章节级线索'
}
export function extractionStatusLabel(status?: string) {
  const labels: Record<string, string> = { extracted: '已完成只读取证', partial: '部分完成，有未识别范围',
    ambiguous: '原件存在歧义，仅作为待核线索', unsupported: '原件不在首批支持范围', failed: '取证失败，未生成可采纳候选' }
  return labels[status ?? ''] ?? (status ? '取证状态：' + status : '取证状态未记录')
}

export type ImportHistoryFilter = 'all' | 'applicable' | 'stale' | 'applied' | 'undone'
/** 历史列表的本地只读分类；过期表示提取绑定修订已非当前修订，必须重新取证。 */
export function importHistoryBucket(item: Pick<TaskImportSummary, 'adoptionStatus' | 'revision'>, currentRevision: number): Exclude<ImportHistoryFilter, 'all'> {
  if (item.adoptionStatus === 'applied') return 'applied'
  if (item.adoptionStatus === 'undone') return 'undone'
  return item.revision === currentRevision ? 'applicable' : 'stale'
}
export function filterImportHistory(items: TaskImportSummary[], filter: ImportHistoryFilter, currentRevision: number) {
  // 仅保留为旧测试/本机展示工具；平台历史筛选必须走 GET imports 的服务端参数，绝不用此函数冒充服务端结果。
  return filter === 'all' ? items : items.filter(item => importHistoryBucket(item, currentRevision) === filter)
}
export function importHistoryStatusLabel(item: TaskImportSummary, currentRevision: number) {
  if (item.adoptionStatus === 'applied') return '已采纳 · 平台第 ' + (item.appliedRevision ?? '?') + ' 版' + (item.appliedAt ? ' · ' + item.appliedAt : '')
  if (item.adoptionStatus === 'undone') return '已撤销 · 原采纳第 ' + (item.appliedRevision ?? '?') + ' 版，撤销生成第 ' + (item.undoneRevision ?? '?') + ' 版' + (item.undoneAt ? ' · ' + item.undoneAt : '')
  return item.revision === currentRevision ? '未采纳 · 可核对' : '未采纳但已过期 · 需重新取证（提取基于第 ' + item.revision + ' 版，当前第 ' + currentRevision + ' 版）'
}

export type FieldLocation = {
  scope: 'shared' | 'object' | 'sheet'; objectIndex?: number; sheetIndex?: number; fieldId: string; section: string;
}
export interface AdoptionContext {
  objectCount: number;
  sheetCount: number;
  objectLabel?: (objectIndex: number) => string;
  sheetLabel?: (objectIndex: number, sheetIndex: number) => string;
  currentValue: (location: FieldLocation) => string;
}
export interface AdoptionRow extends FieldLocation { proposalId: string; before: string; after: string; changed: boolean; targetLabel: string }
export interface SelectionPlan { selections: ApplySelection[]; issues: string[] }

function sharedField(fieldId: string) { return /^form_(?:cover|t1)_/.test(fieldId) }
function dataField(fieldId: string) { return /^form_t6_/.test(fieldId) }

export function locationLabel(location: Pick<FieldLocation, 'scope' | 'objectIndex' | 'sheetIndex' | 'fieldId' | 'section'>,
  context: Pick<AdoptionContext, 'objectLabel' | 'sheetLabel'> = {}) {
  const section = location.section || location.fieldId
  if (location.scope === 'shared') return '共享封面、表一 · ' + section
  const objectIndex = location.objectIndex ?? 0
  const object = '对象 ' + (objectIndex + 1) + (context.objectLabel?.(objectIndex) ? '（' + context.objectLabel!(objectIndex) + '）' : '')
  if (location.scope === 'sheet') {
    const sheetIndex = location.sheetIndex ?? 0
    return object + ' · 表六 ' + (sheetIndex + 1) + (context.sheetLabel?.(objectIndex, sheetIndex) ? '（' + context.sheetLabel!(objectIndex, sheetIndex) + '）' : '') + ' · ' + section
  }
  return object + ' · ' + section
}

/**
 * 用途 把服务端已校验候选的 mappedFields 展开为实际写入位置；data_item 只进入用户明确选定的当前对象表六，unit 伴随字段展开到全部对象。
 * 参数 record 为取件记录，proposal 为候选项，sheetIndex 为 data_item 的明确选择，objectCount 为当前任务对象数。
 * 返回值 目标位置列表；映射不合法或尚未选定表六时返回说明。
 */
export function proposalLocations(record: TaskImportRecord, proposal: ExtractionProposal, sheetIndex: number | undefined, objectCount: number, sheetCount: number) {
  const rows: FieldLocation[] = []
  const issues: string[] = []
  if (!proposalIsWritable(proposal)) return { rows, issues: ['候选未就绪或没有明确候选值，不能写入。'] }
  if (proposal.targetScope === 'data_item' && (!Number.isInteger(sheetIndex) || sheetIndex! < 0 || sheetIndex! >= sheetCount || sheetCount <= 0)) {
    return { rows, issues: ['数据项候选必须明确选择当前对象的有效目标表六。'] }
  }
  for (const field of proposal.mappedFields) {
    const base = { fieldId: field.fieldId, section: field.section }
    if (sharedField(field.fieldId)) { rows.push({ scope: 'shared', ...base }); continue }
    if (dataField(field.fieldId)) {
      if (proposal.targetScope !== 'data_item') { issues.push('表六字段只能来自已明确选择目标表六的数据项候选。'); continue }
      rows.push({ scope: 'sheet', objectIndex: record.objectIndex, sheetIndex: sheetIndex!, ...base }); continue
    }
    if (proposal.targetScope === 'data_item') { issues.push('数据项候选映射到非表六字段，目标不明确，请勿采纳。'); continue }
    if (proposal.targetScope === 'unit') {
      if (objectCount <= 0) { issues.push('当前任务没有可写入的定级对象。'); continue }
      for (let objectIndex = 0; objectIndex < objectCount; objectIndex++) rows.push({ scope: 'object', objectIndex, ...base })
    } else rows.push({ scope: 'object', objectIndex: record.objectIndex, ...base })
  }
  if (!rows.length && !issues.length) issues.push('候选没有可写入的明确目标字段。')
  return { rows, issues }
}

/**
 * 用途 校验当前勾选并生成仅含 proposalId 与 data_item 必填 sheetIndex 的 apply selections；其他范围绝不携带 sheetIndex。
 * 参数 record、 selections、sheetCount 为当前 import、用户勾选及当前对象表六数量。
 * 返回值 可发送 selections 与阻止提交的问题；任何问题都不应调用 apply。
 */
export function validateImportSelections(record: TaskImportRecord, selections: Record<string, ImportSelection>, sheetCount: number, objectCount = sheetCount): SelectionPlan {
  const payload: ApplySelection[] = []
  const issues: string[] = []
  const written = new Map<string, string>()
  const byId = new Map(record.proposal.proposals.map(item => [item.itemId, item]))
  for (const [id, choice] of Object.entries(selections)) {
    if (!choice?.selected) continue
    const proposal = byId.get(id)
    if (!proposal) { issues.push('存在不属于本次取证的勾选项，未生成写入。'); continue }
    const name = proposal.source.label || proposal.itemId
    if (proposal.status !== 'ready') { issues.push('「' + name + '」不是 ready 候选，不能采纳。'); continue }
    if (!proposalIsWritable(proposal)) { issues.push('「' + name + '」没有完整明确的候选值，不能采纳。'); continue }
    if (proposal.targetScope === 'data_item' && (!Number.isInteger(choice.sheetIndex) || choice.sheetIndex! < 0 || choice.sheetIndex! >= sheetCount)) {
      issues.push('「' + name + '」是数据项候选，必须明确选择目标表六。'); continue
    }
    const located = proposalLocations(record, proposal, choice.sheetIndex, objectCount, sheetCount)
    if (located.issues.length) { for (const issue of located.issues) issues.push('「' + name + '」：' + issue); continue }
    for (const target of located.rows) {
      const key = [target.scope, target.objectIndex ?? '', target.sheetIndex ?? '', target.fieldId].join('|')
      if (written.has(key)) issues.push('多个所选候选指向同一目标（' + target.section + '），请只保留一项，避免重复写入。')
      else written.set(key, id)
    }
    payload.push({ proposalId: id, ...(proposal.targetScope === 'data_item' ? { sheetIndex: choice.sheetIndex } : {}) })
  }
  if (!payload.length && !issues.length) issues.push('请先勾选至少一个 ready 且有明确候选值的候选。')
  return { selections: payload, issues }
}

/**
 * 用途 在任何写入之前列出所选候选将要改变的具体字段、共享/对象/表六目标、当前值与候选值。
 * 参数 record、selections、context 为取件、勾选和当前任务值读取器。
 * 返回值 字段差异行与阻止写入的问题；此函数不修改任务。
 */
export function buildAdoptionPreview(record: TaskImportRecord, selections: Record<string, ImportSelection>, context: AdoptionContext) {
  const byId = new Map(record.proposal.proposals.map(item => [item.itemId, item]))
  const rows: AdoptionRow[] = []
  const issues: string[] = []
  const seen = new Set<string>()
  for (const [id, choice] of Object.entries(selections)) {
    if (!choice?.selected) continue
    const proposal = byId.get(id)
    if (!proposal) { issues.push('存在不属于本次取证的勾选项。'); continue }
    const located = proposalLocations(record, proposal, choice.sheetIndex, context.objectCount, context.sheetCount)
    if (located.issues.length) { for (const issue of located.issues) issues.push('「' + (proposal.source.label || proposal.itemId) + '」：' + issue); continue }
    for (const location of located.rows) {
      const key = [id, location.scope, location.objectIndex ?? '', location.sheetIndex ?? '', location.fieldId].join('|')
      if (seen.has(key)) continue
      seen.add(key)
      const field = proposal.mappedFields.find(item => item.fieldId === location.fieldId)
      const after = field?.value ?? ''
      const before = context.currentValue(location)
      rows.push({ ...location, proposalId: id, before, after, changed: before !== after,
        targetLabel: locationLabel(location, context) })
    }
  }
  return { rows, issues }
}

function conflictText(conflicts: unknown, guides: Guide[]) {
  if (!Array.isArray(conflicts)) return ''
  const names = new Map(guides.map(guide => [guide.fieldId, guide.section]))
  const parts: string[] = []
  for (const item of conflicts) {
    if (!isRecord(item) || typeof item.fieldId !== 'string') continue
    const scope = item.scope
    const section = names.get(item.fieldId) ?? item.fieldId
    let label = section
    if (scope === 'shared') label = '共享栏目「' + section + '」'
    else if (scope === 'object') label = '对象 ' + ((integer(item.objectIndex) ?? 0) + 1) + ' 的「' + section + '」'
    else if (scope === 'sheet') label = '对象 ' + ((integer(item.objectIndex) ?? 0) + 1) + ' 的表六 ' + ((integer(item.sheetIndex) ?? 0) + 1) + '「' + section + '」'
    if (!parts.includes(label)) parts.push(label)
  }
  return parts.join('、')
}

function isoTime(value: unknown): value is string { return typeof value === 'string' && value.length <= 64 && Number.isFinite(Date.parse(value)) }
/** 解析列表/详情共用的采纳状态组；不适用字段必须省略，禁止混合或半组状态。 */
function adoptionFields(raw: Record<string, unknown>): ImportAdoptionFields | null {
  const status = raw.adoptionStatus
  if (status === undefined) {
    return raw.appliedRevision === undefined && raw.appliedAt === undefined && raw.undoneRevision === undefined && raw.undoneAt === undefined ? {} : null
  }
  if (status === 'never_applied') {
    return raw.appliedRevision === undefined && raw.appliedAt === undefined && raw.undoneRevision === undefined && raw.undoneAt === undefined
      ? { adoptionStatus: status } : null
  }
  if (status === 'applied') {
    const appliedRevision = integer(raw.appliedRevision)
    if (appliedRevision === undefined || appliedRevision <= 0 || !isoTime(raw.appliedAt) ||
        raw.undoneRevision !== undefined || raw.undoneAt !== undefined) return null
    return { adoptionStatus: status, appliedRevision, appliedAt: raw.appliedAt }
  }
  if (status === 'undone') {
    const appliedRevision = integer(raw.appliedRevision), undoneRevision = integer(raw.undoneRevision)
    if (appliedRevision === undefined || appliedRevision <= 0 || !isoTime(raw.appliedAt) ||
        undoneRevision === undefined || undoneRevision <= 0 || !isoTime(raw.undoneAt)) return null
    return { adoptionStatus: status, appliedRevision, appliedAt: raw.appliedAt, undoneRevision, undoneAt: raw.undoneAt }
  }
  return null
}
function summaryCounts(raw: unknown): ImportCounts | null {
  if (!isRecord(raw) || Object.keys(raw).some(key => !['total', 'ready', 'needsReview', 'unsupported'].includes(key))) return null
  const total = integer(raw.total), ready = integer(raw.ready), needsReview = integer(raw.needsReview), unsupported = integer(raw.unsupported)
  if ([total, ready, needsReview, unsupported].some(value => value === undefined || value < 0)) return null
  if (ready! + needsReview! + unsupported! !== total!) return null
  return { total: total!, ready: ready!, needsReview: needsReview!, unsupported: unsupported! }
}
/**
 * 用途 严格校验平台历史取件摘要；摘要绝不包含候选原文或证据，只接受最终公开契约字段与状态。
 * 参数 raw 为列表单项，expected 为当前任务标识。
 * 返回值 独立摘要；任务不匹配、状态字段不完整、计数或摘要格式异常时拒绝整个响应。
 */
export function validateImportSummary(raw: unknown, expected: { taskId: string }): TaskImportSummary {
  const value = record(raw, '历史取件摘要')
  const allowed = ['importId', 'taskId', 'revision', 'objectIndex', 'materialKind', 'fileName', 'fileDigest', 'extractionStatus',
    'reviewerRevision', 'resourceVersion', 'guideVersion', 'mappingVersion', 'counts', 'createdAt', 'adoptionStatus',
    'appliedRevision', 'appliedAt', 'undoneRevision', 'undoneAt', 'historySource']
  if (Object.keys(value).some(key => !allowed.includes(key))) throw new ImportContractError('历史取件摘要包含契约外字段，未采用该列表。')
  const importId = typeof value.importId === 'string' ? value.importId.trim() : ''
  if (!importId || importId.length > 128) throw new ImportContractError('历史取件摘要缺少有效编号，未采用该列表。')
  if (value.taskId !== expected.taskId) throw new ImportContractError('历史取件摘要不属于当前任务，已拒绝该列表，未串用其他任务记录。')
  const revision = integer(value.revision), objectIndex = integer(value.objectIndex)
  if (revision === undefined || revision <= 0 || objectIndex === undefined || objectIndex < 0) throw new ImportContractError('历史取件摘要的修订或对象序号无效，未采用该列表。')
  if (typeof value.materialKind !== 'string' || !(IMPORT_MATERIAL_KINDS as readonly string[]).includes(value.materialKind)) throw new ImportContractError('历史取件摘要的材料类别未知，未采用该列表。')
  if (typeof value.extractionStatus !== 'string' || !(IMPORT_EXTRACTION_STATUSES as readonly string[]).includes(value.extractionStatus)) throw new ImportContractError('历史取件摘要的提取状态未知，未采用该列表。')
  if (typeof value.fileName !== 'string' || typeof value.fileDigest !== 'string' || !/^[a-f0-9]{64}$/.test(value.fileDigest) ||
      typeof value.reviewerRevision !== 'string' || typeof value.resourceVersion !== 'string' || !value.resourceVersion.trim() ||
      typeof value.guideVersion !== 'string' || typeof value.mappingVersion !== 'string' || !isoTime(value.createdAt)) {
    throw new ImportContractError('历史取件摘要的文件、版本或时间字段无效，未采用该列表。')
  }
  const counts = summaryCounts(value.counts)
  if (!counts) throw new ImportContractError('历史取件摘要的候选计数无效，未采用该列表。')
  const adoption = adoptionFields(value)
  if (!adoption?.adoptionStatus) throw new ImportContractError('历史取件摘要的采纳状态缺失或不完整，未采用该列表。')
  return { importId, taskId: expected.taskId, revision, objectIndex, materialKind: value.materialKind as ImportMaterialKind,
    fileName: value.fileName, fileDigest: value.fileDigest, extractionStatus: value.extractionStatus,
    reviewerRevision: value.reviewerRevision, resourceVersion: value.resourceVersion, guideVersion: value.guideVersion,
    mappingVersion: value.mappingVersion, counts, createdAt: value.createdAt, ...adoption,
    adoptionStatus: adoption.adoptionStatus, ...historySourceFields(value.historySource) }
}
/** 严格校验分页响应与稳定降序；错误/旧任务/乱序或重复页均整体拒绝，避免混合可信与不可信摘要。 */
export function validateImportListPage(raw: unknown, expected: { taskId: string }): TaskImportListPage {
  const value = record(raw, '历史取件列表')
  if (Object.keys(value).some(key => key !== 'items' && key !== 'nextCursor') || !Array.isArray(value.items)) throw new ImportContractError('历史取件分页响应格式无效，未采用该列表。')
  const items = value.items.map(item => validateImportSummary(item, expected))
  const ids = new Set<string>()
  for (let index = 0; index < items.length; index++) {
    const item = items[index]!
    if (ids.has(item.importId)) throw new ImportContractError('历史取件列表出现重复记录，未采用该列表。')
    ids.add(item.importId)
    const previous = items[index - 1]
    if (previous) {
      const left = Date.parse(previous.createdAt), right = Date.parse(item.createdAt)
      if (left < right || (left === right && previous.importId <= item.importId)) throw new ImportContractError('历史取件列表顺序不符合稳定降序，未采用该列表。')
    }
  }
  if (value.nextCursor !== undefined && (typeof value.nextCursor !== 'string' || !value.nextCursor.trim() || value.nextCursor.length > 4096 || /[\x00-\x20\x7f]/.test(value.nextCursor))) {
    throw new ImportContractError('历史取件分页游标格式无效，未采用该列表。')
  }
  return { items, ...(value.nextCursor !== undefined ? { nextCursor: value.nextCursor as string } : {}) }
}

/** 将取件、采纳、撤销和归档读取错误映射为可操作的中文说明，失败时不改写任务。 */
export function importErrorMessage(error: unknown, action = '审核取证', guides: Guide[] = []) {
  const quota = quotaExceededMessage(error)
  if (quota) return quota
  if (error instanceof ImportContractError) return error.message
  if (isTaskArchivedError(error)) return taskArchivedMessage(action) + ' 未采纳、未撤销、未写入或修改任何字段，旧候选取件记录只读保留。'
  if (error instanceof ApiError) {
    if (error.code === 'revision_conflict') {
      const current = error.details.currentRevision
      return '任务版本已变化' + (typeof current === 'number' ? '（平台当前第 ' + current + ' 版）' : '') + '，未完成' + action + '。当前页面内容保留，请重新读取任务后再试。'
    }
    if (error.code === 'resource_version_mismatch') return '填报资源版本已变化，本次取证候选不能继续' + action + '。请重新载入并重新取证，未写入任何字段。'
    if (error.code === 'import_stale') return '该取证记录基于旧任务修订或旧资源，不能用于当前任务，未写入任何字段。请重新取证后再采纳。'
    if (error.code === 'selection_not_ready') return '所选候选中存在未就绪项，平台未写入任何字段。请只勾选 ready 且有明确候选值的候选。'
    if (error.code === 'selection_conflict') return '所选候选存在重复目标、跨对象或目标冲突，平台未写入任何字段。请调整勾选或目标表六后再试。'
    if (error.code === 'sheet_required') return '数据项候选必须明确选择当前对象的有效目标表六，未写入任何字段。请选择表六后再采纳。'
    if (error.code === 'undo_conflict') {
      const conflicts = conflictText(error.details.conflicts, guides)
      return '撤销未执行：以下字段在采纳后又发生了变化或与本次恢复冲突：' + (conflicts || '目标字段') + '。平台未恢复任何字段，你后来的编辑保持不变。'
    }
    if (error.code === 'nothing_to_undo') return '该取证记录没有可撤销的采纳批次，或最近一批已经撤销，任务未改变。'
    if (error.code === 'reviewer_unavailable') return '审核取证服务暂不可用，未完成' + action + '；当前任务和本页内容未改变。'
    if (error.code === 'extraction_busy' || error.status === 429) return '审核取证服务正忙，未取得候选。请稍后重试；没有写入任何字段。'
    if (error.code === 'extraction_timeout' || error.code === 'assistant_timeout') return '取证或候选映射超时，未写入任何字段。请稍后重新取证。'
    if (error.code === 'extraction_failed' || error.code === 'extraction_unavailable' || error.code === 'assistant_failed' || error.code === 'assistant_unavailable') return '内网取证或候选映射暂时失败，未写入任何字段。请稍后重试或继续人工填写。'
    if (error.code === 'invalid_document' || error.code === 'too_large' || error.status === 413) return '原件无法读取或超过大小限制，未取证、未写入任何字段。请确认是 20 MiB 以内的有效 DOCX。'
    if (error.code === 'not_found' || error.status === 404) return '平台任务、取证记录或候选归档不存在或已失效，未完成' + action + '。请刷新任务记录后重试。'
    if (error.code === 'authentication_required' || error.status === 401) return '登录状态已失效，未完成' + action + '。请重新登录后再试，本页内容未改变。'
    if (error.code === 'permission_denied' || error.status === 403) return '当前账号无权访问此任务、原件或取件记录，未完成' + action + '。'
    if (error.code === 'invalid_input' || error.status === 400) return '平台未接受本次' + action + '请求：' + (error.message || '字段或候选选择无效') + '。未写入任何字段。'
    if (error.status >= 500) return '平台任务服务暂时不可用，未确认' + action + '完成；本页内容仍保留，请稍后重试。'
    return action + '未完成：' + (error.message || '平台拒绝了本次请求')
  }
  if (error instanceof TypeError) return '无法连接平台任务服务，' + action + '未完成；本页内容仍保留，请检查网络后重试。'
  if (error instanceof Error) return error.message || action + '未完成，请重试。'
  return action + '未完成，请重试。'
}

/**
 * 用途 历史列表/筛选专用错误映射：400 可能是非法枚举、旧实例不识别筛选或 cursor 与当前筛选不匹配；不得静默从头重试或客户端补滤。
 * 参数 error 请求异常，action 加载/加载更多，filtered 表示本次是否带服务端筛选。返回值清晰中文；列表已由控制器清空，保留当前候选与勾选。
 */
export function importHistoryErrorMessage(error: unknown, action = '加载历史取件', filtered = false) {
  if (error instanceof ImportContractError) return error.message + ' 已清空旧历史列表，不用未筛选或客户端过滤结果冒充服务端筛选；可重置筛选后手动重试。'
  if (error instanceof ApiError) {
    if (error.code === 'invalid_input' || error.status === 400) return '平台拒绝了历史取件的筛选或分页参数：可能是筛选值不受当前版本支持、旧平台实例不识别所选筛选，或 cursor 与当前筛选集合不匹配/已失效。已清空旧列表，不会自动改用未筛选结果或从头继续翻页。请重置筛选或保持相同筛选后手动重试。'
    if (filtered && (error.code === 'permission_denied' || error.status === 403)) return '当前账号无权使用该历史筛选，或当前平台版本尚未支持所选筛选参数（旧实例可能以权限策略拒绝未知查询参数）。已清空旧列表，不用客户端过滤冒充服务端筛选；请重置筛选、确认权限或联系管理员升级平台后手动重试。'
    if (error.code === 'authentication_required' || error.status === 401) return '登录状态已失效，未完成' + action + '。请重新登录后再试；当前已加载候选与勾选仍保留，列表未显示为通过。'
    if (error.code === 'not_found' || error.status === 404) return '平台任务或历史取件不存在、已失效或不属于当前账号单位，未完成' + action + '；不泄露记录数量。请刷新任务列表核对后重试。'
    if (error.code === 'storage_unavailable' || error.status === 503) return '平台历史取件存储或加密记录读取暂不可用，未完成' + action + '；旧列表已清空且未采用不可信内容，不当作没有历史记录。请稍后手动重试。'
    if (error.status === 429) return '平台历史取件服务正忙，未取得可信列表，不把繁忙当作空历史；请稍后手动重试。'
  }
  return importErrorMessage(error, action)
}
function validReceipt(raw: unknown, taskId: string): TaskReceipt {
  if (!isRecord(raw) || raw.taskId !== taskId || !Number.isInteger(raw.revision) || Number(raw.revision) <= 0) {
    throw new TypeError('平台返回的写入回执不完整，结果尚未确认。')
  }
  return { taskId, revision: Number(raw.revision) }
}
function validTaskDetail(raw: TaskDetail, taskId: string, minimumRevision: number) {
  if (!raw || raw.id !== taskId || !Number.isInteger(raw.currentRevision) || raw.currentRevision < minimumRevision) {
    throw new TypeError('尚未读取到达到回执修订的任务详情，写入结果已确认但新内容尚未载入本页。')
  }
  return raw
}
function uncertainWrite(error: unknown) {
  return error instanceof TypeError || error instanceof SyntaxError ||
    (error instanceof ApiError && error.status >= 500)
}

interface PendingApply { taskId: string; importId: string; expectedRevision: number; operationId: string; selections: ApplySelection[]; fingerprint: string }
interface PendingUndo { taskId: string; importId: string; expectedRevision: number; operationId: string; applied: AppliedImportBatch }
interface PendingReload { kind: 'apply' | 'undo'; taskId: string; receiptRevision: number; applied?: AppliedImportBatch; undone?: UndoneImportBatch }
export interface ImportTaskChange { kind: 'apply' | 'undo'; importId: string; revision: number }
export interface PlatformImportOptions {
  taskId: () => string | null
  prepare: () => Promise<PlatformCheckTarget>
  guides: () => Guide[]
  sheetCount: (objectIndex: number) => number
  objectCount: () => number
  onState?: (state: PlatformImportState) => void
  onTaskDetail?: (detail: TaskDetail, change: ImportTaskChange) => void
  createImport?: typeof createTaskImport
  getImport?: typeof getTaskImport
  applyImport?: typeof applyTaskImport
  undoImport?: typeof undoTaskImport
  listImports?: typeof listTaskImports
  fetchTask?: (taskId: string) => Promise<TaskDetail>
  makeId?: typeof taskOperationId
  currentRevision?: () => number
  objectIndex?: () => number
  now?: () => string
}

function initialImportState(): PlatformImportState {
  return { phase: 'idle', busy: false, error: '', selections: {},
    history: { items: [], loading: false, loadingMore: false, loaded: false, error: '' } }
}

/**
 * 用途 管理平台取证的候选勾选、原子采纳和最近批次撤销；候选只作建议，只有用户明确确认才提交 apply。
 * 参数 options 提供当前任务、保存闸门、表六范围、实时状态与任务重载回调，API 与幂等号函数可替换。
 * 返回值 控制器；不直接修改任务对象，所有写入只经平台端点与回执后的任务重读。
 */
export class PlatformImportController {
  private state: PlatformImportState = initialImportState()
  private readonly options: PlatformImportOptions
  private readonly createApi: typeof createTaskImport
  private readonly getImportApi: typeof getTaskImport
  private readonly applyApi: typeof applyTaskImport
  private readonly undoApi: typeof undoTaskImport
  private readonly listApi: typeof listTaskImports
  private readonly fetchTaskApi: (taskId: string) => Promise<TaskDetail>
  private readonly makeId: typeof taskOperationId
  private readonly now: () => string
  private pendingApply: PendingApply | null = null
  private pendingUndo: PendingUndo | null = null
  private pendingReload: PendingReload | null = null
  private historyFilters: ImportHistoryFilters = {}
  private controller?: AbortController
  private historyController?: AbortController
  private disposed = false
  constructor(options: PlatformImportOptions) {
    this.options = options
    this.createApi = options.createImport ?? createTaskImport
    this.getImportApi = options.getImport ?? getTaskImport
    this.applyApi = options.applyImport ?? applyTaskImport
    this.undoApi = options.undoImport ?? undoTaskImport
    this.listApi = options.listImports ?? listTaskImports
    this.fetchTaskApi = options.fetchTask ?? (taskId => getPlatformTask(taskId))
    this.makeId = options.makeId ?? taskOperationId
    this.now = options.now ?? (() => new Date().toISOString())
    this.emit()
  }
  private emit() {
    const selections = Object.fromEntries(Object.entries(this.state.selections).map(([id, value]) => [id, { ...value }]))
    this.options.onState?.({ ...this.state, selections,
      ...(this.state.applied ? { applied: { ...this.state.applied, proposalIds: [...this.state.applied.proposalIds] } } : {}),
      ...(this.state.undone ? { undone: { ...this.state.undone } } : {}),
      history: { ...this.state.history, items: this.state.history.items.map(item => ({ ...item, counts: { ...item.counts } })) } })
  }
  private update(next: Partial<PlatformImportState>) { this.state = { ...this.state, ...next }; this.emit() }
  private abortCurrent() { this.controller?.abort(); this.controller = new AbortController(); return this.controller }
  private canChoose() {
    const record = this.state.record
    if (!record || this.state.busy || this.state.pendingKind) return false
    const status = this.effectiveAdoption(record)
    if (status === 'applied' || status === 'undone') return false
    const current = this.options.currentRevision?.()
    if (current !== undefined && current > 0 && record.revision !== current) return false
    const objectIndex = this.options.objectIndex?.()
    return objectIndex === undefined || record.objectIndex === objectIndex
  }
  private effectiveAdoption(record = this.state.record): ImportAdoptionStatus | undefined {
    if (!record) return undefined
    if (this.state.undone?.importId === record.importId) return 'undone'
    if (this.state.applied?.importId === record.importId) return 'applied'
    return record.adoptionStatus ?? 'never_applied'
  }
  private adoptionPatch(record: TaskImportRecord): Partial<PlatformImportState> {
    const status = record.adoptionStatus
    let applied = this.state.applied, undone = this.state.undone
    if (status === 'applied' && record.appliedRevision) {
      const previous = applied?.importId === record.importId ? applied : undefined
      applied = { importId: record.importId, revision: record.appliedRevision, proposalIds: previous ? [...previous.proposalIds] : [], operationId: previous?.operationId ?? '' }
      if (undone?.importId === record.importId) undone = undefined
    } else if (status === 'undone' && record.appliedRevision && record.undoneRevision) {
      if (applied?.importId === record.importId) applied = undefined
      undone = { importId: record.importId, revision: record.undoneRevision, restoredFrom: record.appliedRevision }
    } else if (status === 'never_applied') {
      if (applied?.importId === record.importId) applied = undefined
      if (undone?.importId === record.importId) undone = undefined
    }
    return { applied: applied ? { ...applied, proposalIds: [...applied.proposalIds] } : undefined, undone: undone ? { ...undone } : undefined }
  }
  private updateHistoryAdoption(importId: string, patch: Partial<TaskImportSummary>) {
    if (!this.state.history.items.some(item => item.importId === importId)) return
    const activeAdoption = this.historyFilters.adoptionStatus
    if (activeAdoption && patch.adoptionStatus && patch.adoptionStatus !== activeAdoption) {
      // 当前列表是服务端按采纳状态筛选的结果：采纳/撤销后不再匹配的记录立即移出，再从服务器重取该筛选首屏，绝不能把本地状态补丁冒充筛选结果。
      this.state = { ...this.state, history: { ...this.state.history, items: this.state.history.items.filter(item => item.importId !== importId).map(item => ({ ...item, counts: { ...item.counts } })) } }
      void this.loadHistory(this.historyFilters); return
    }
    const items = this.state.history.items.map(item => item.importId === importId
      ? { ...item, ...patch, counts: { ...item.counts } } : { ...item, counts: { ...item.counts } })
    this.state = { ...this.state, history: { ...this.state.history, items } }
  }
  attachTask() {
    this.pendingApply = null; this.pendingUndo = null; this.pendingReload = null
    this.historyFilters = {}
    this.historyController?.abort(); this.historyController = undefined
    this.abortCurrent(); this.state = initialImportState(); this.emit()
  }
  private clearHistory(error = '') {
    this.update({ history: { items: [], loading: false, loadingMore: false, loaded: false, error } })
  }
  /** 当前对象等只读上下文切换时清掉历史列表、已加载候选和勾选并重新发现；不打断任何保存/采纳/撤销在途保护。 */
  contextChanged() {
    if (this.disposed || this.state.busy || this.state.pendingKind) return
    this.historyController?.abort(); this.historyController = undefined
    this.pendingApply = null; this.pendingUndo = null; this.pendingReload = null
    this.state = { ...this.state, phase: this.state.applied ? 'applied' : this.state.undone ? 'undone' : 'idle',
      error: '', record: undefined, selections: {}, history: { items: [], loading: false, loadingMore: false, loaded: false, error: '' } }
    this.emit()
    void this.loadHistory(this.historyFilters)
  }
  /** 非法筛选枚举/数值时立即清空旧列表并提示，不发送请求也不保留旧未筛选结果冒充。 */
  rejectHistoryFilters(error: unknown) {
    this.historyController?.abort(); this.historyController = undefined; this.historyFilters = {}
    this.clearHistory(importHistoryErrorMessage(error, '加载历史取件', true))
  }
  /**
   * 用途 按当前平台任务从服务器查询历史取件，独立发现跨设备上传；首屏按服务端筛选清空旧列表/cursor，失败清空并可手动重试。
   * 参数 filters 为四筛选 AND；默认空对象不带筛选。控制器记住本次应用筛选，loadMoreHistory 必须携带同一集合与上一页 cursor。
   * 返回值 请求完成；只 GET，不读取 localStorage、不自动采纳、不客户端补滤、不自动重试。
   */
  async loadHistory(filters: ImportHistoryFilters = {}): Promise<void> {
    if (this.disposed) return
    let applied: ImportHistoryFilters
    try { applied = normalizeImportHistoryFilters(filters) } catch (error) { this.rejectHistoryFilters(error); return }
    const taskId = this.options.taskId()
    this.historyController?.abort(); this.historyController = undefined
    if (!taskId) { this.historyFilters = {}; this.clearHistory(); return }
    this.historyFilters = applied
    const controller = new AbortController()
    this.historyController = controller
    this.update({ history: { items: [], loading: true, loadingMore: false, loaded: false, error: '' } })
    try {
      const raw = await this.listApi(taskId, { ...applied }, controller.signal)
      if (this.disposed || controller.signal.aborted || this.historyController !== controller) return
      const page = validateImportListPage(raw, { taskId })
      // 服务器历史已撤销或不再是当前活动批次时，不继续把本机旧回执显示成可撤销。
      const staleApplied = !!this.state.applied && page.items.some(item => item.importId === this.state.applied!.importId && item.adoptionStatus !== 'applied')
      this.update({ ...(staleApplied ? { applied: undefined } : {}),
        history: { items: page.items, ...(page.nextCursor ? { nextCursor: page.nextCursor } : {}),
          loading: false, loadingMore: false, loaded: true, error: '' } })
    } catch (error) {
      if (this.disposed || controller.signal.aborted || this.historyController !== controller || isAbort(error)) return
      this.clearHistory(importHistoryErrorMessage(error, '加载历史取件', Object.keys(applied).length > 0))
    } finally { if (this.historyController === controller) this.historyController = undefined }
  }
  /** 只按上一页完整 nextCursor 追加下一页；无游标或正在加载时不重复请求，重复/跨任务/乱序响应整体拒绝并清空。 */
  async loadMoreHistory(): Promise<void> {
    if (this.disposed) return
    const taskId = this.options.taskId()
    const existing = this.state.history
    if (!taskId || existing.loading || existing.loadingMore || !existing.loaded || !existing.nextCursor) return
    const controller = new AbortController()
    this.historyController = controller
    this.update({ history: { ...existing, items: existing.items.map(item => ({ ...item, counts: { ...item.counts } })), loadingMore: true, error: '' } })
    try {
      const raw = await this.listApi(taskId, { ...this.historyFilters, cursor: existing.nextCursor }, controller.signal)
      if (this.disposed || controller.signal.aborted || this.historyController !== controller) return
      const page = validateImportListPage(raw, { taskId })
      if (page.items.some(item => existing.items.some(old => old.importId === item.importId))) throw new ImportContractError('历史取件分页出现重复记录，未采用新一页。')
      if (existing.items.length && page.items.length) {
        const previous = existing.items[existing.items.length - 1]!, next = page.items[0]!
        const left = Date.parse(previous.createdAt), right = Date.parse(next.createdAt)
        if (left < right || (left === right && previous.importId <= next.importId)) throw new ImportContractError('历史取件跨页顺序不符合稳定降序，未采用新一页。')
      }
      const items = [...existing.items, ...page.items]
      this.update({ history: { items, ...(page.nextCursor ? { nextCursor: page.nextCursor } : {}), loading: false, loadingMore: false, loaded: true, error: '' } })
    } catch (error) {
      if (this.disposed || controller.signal.aborted || this.historyController !== controller || isAbort(error)) return
      this.clearHistory(importHistoryErrorMessage(error, '加载更多历史取件', Object.keys(this.historyFilters).length > 0))
    } finally { if (this.historyController === controller) this.historyController = undefined }
  }
  /** 页面重载后仅恢复最近一次本地记录的平台采纳回执；撤销仍由平台检查最新字段是否允许。 */
  restoreApplied(applied: AppliedImportBatch) {
    if (this.state.busy || this.state.applied) return
    this.update({ applied: { ...applied, proposalIds: [...applied.proposalIds] } })
  }

  /** 上传单个 DOCX 给平台审核取证；先经保存闸门确认任务修订并复用当前对象。 */
  async importEvidence(file: File, materialKind: ImportMaterialKind) {
    if (this.disposed || this.state.busy || this.state.pendingKind) return
    try { validateImportFile(file) } catch (error) {
      this.update({ phase: 'error', busy: false, error: error instanceof Error ? error.message : '文件无效。' }); return
    }
    const controller = this.abortCurrent()
    this.update({ phase: 'importing', busy: true, error: '', undone: undefined })
    let target: PlatformCheckTarget
    try { target = await this.options.prepare() } catch (error) {
      if (this.disposed) return
      this.update({ phase: 'error', busy: false, error: importErrorMessage(error, '上传取证', this.options.guides()) }); return
    }
    if (this.disposed || controller.signal.aborted) return
    try {
      const raw = await this.createApi(target.taskId, file, { expectedRevision: target.revision, materialKind, objectIndex: target.objectIndex }, controller.signal)
      if (this.disposed || controller.signal.aborted) return
      const record = validateImportRecord(raw, { taskId: target.taskId, revision: target.revision, objectIndex: target.objectIndex, materialKind })
      if (record.resourceVersion !== target.resourceVersion) throw new ImportContractError('取证记录的固定资源版本与当前已保存任务不一致，未采用；请重新取证。')
      this.pendingApply = null; this.pendingUndo = null; this.pendingReload = null
      this.update({ phase: 'ready', busy: false, error: '', record, selections: {}, undone: undefined })
    } catch (error) {
      if (this.disposed || controller.signal.aborted) return
      this.update({ phase: 'error', busy: false, error: error instanceof ImportContractError ? error.message : importErrorMessage(error, '上传取证', this.options.guides()) })
    }
  }

  /**
   * 用途 异步导入作业 succeeded 后按 job.importId 重新 GET 完整取件并呈现既有候选/采纳界面；固定绑定作业修订/对象/资源/材料，不把状态当结果。
   * 参数 expected 为已严格解码的终态作业目标及可选历史材料来源。
   * 返回值 取得可信完整取件为真，失败时不替换候选，也不自动采纳。
   */
  async loadCompletedImportJob(expected: {
    taskId: string; importId: string; revision: number; objectIndex: number
    resourceVersion: string; materialKind: string; historySource?: HistorySource
  }): Promise<boolean> {
    if (this.disposed || !expected.taskId || !expected.importId) return false
    const controller = this.abortCurrent()
    this.update({ phase: 'importing', busy: true, error: '', pendingKind: undefined })
    try {
      const raw = await this.getImportApi(expected.taskId, expected.importId, controller.signal)
      if (this.disposed || controller.signal.aborted) return false
      const record = validateImportRecord(raw, {
        ...expected, historySource: expected.historySource ?? null,
      })
      if (record.importId !== expected.importId) throw new ImportContractError('成功作业返回的取件编号与所请求 importId 不一致，未采用；不显示为本次候选。')
      if (record.resourceVersion !== expected.resourceVersion) throw new ImportContractError('成功作业归档的取件资源版本与作业固定目标不一致，未采用；不把其他版本结果当本次候选。')
      this.pendingApply = null; this.pendingUndo = null; this.pendingReload = null
      this.update({ phase: 'ready', busy: false, error: '', record, selections: {}, ...this.adoptionPatch(record) })
      return true
    } catch (error) {
      if (this.disposed || controller.signal.aborted) return false
      this.update({ phase: 'error', busy: false, error: importErrorMessage(error, '读取导入作业归档取件', this.options.guides()) })
      return false
    }
  }
  /** 新导入作业成功后按当前服务端筛选刷新历史；不改用户筛选草稿、不调用同步上传。 */
  refreshHistoryAfterJob(): Promise<void> { return this.loadHistory({ ...this.historyFilters }) }
  /**
   * 用途 按平台保存的取件记录读取候选，已有服务端摘要时核对历史来源。
   * 参数 importId 为用户选择或本机恢复的取件编号。
   * 返回值 无，读取失败时清空原候选并展示原因。
   */
  async loadImport(importId: string) {
    if (this.disposed || this.state.busy || this.state.pendingKind) return
    const taskId = this.options.taskId()
    if (!taskId) { this.update({ phase: 'error', busy: false, error: '当前没有已保存的平台任务，无法读取取件记录。' }); return }
    const controller = this.abortCurrent()
    const summary = this.state.history.items.find(item => item.importId === importId)
    // 读取另一个历史项前清掉旧候选/勾选；失败时不保留上一取件供误操作。
    this.update({ phase: 'importing', busy: true, error: '', record: undefined, selections: {}, pendingKind: undefined })
    try {
      const raw = await this.getImportApi(taskId, importId, controller.signal)
      if (this.disposed || controller.signal.aborted) return
      const record = validateImportRecord(raw, {
        taskId, historySource: summary ? summary.historySource ?? null : undefined,
      })
      if (record.importId !== importId) throw new ImportContractError('平台返回的取件编号与所选记录不一致，未采用。')
      this.pendingApply = null; this.pendingUndo = null; this.pendingReload = null
      this.update({ phase: 'ready', busy: false, error: '', record, selections: {}, ...this.adoptionPatch(record) })
    } catch (error) {
      if (this.disposed || controller.signal.aborted) return
      this.update({ phase: 'error', busy: false, error: importErrorMessage(error, '读取取证记录', this.options.guides()) })
    }
  }

  setSelected(itemId: string, selected: boolean) {
    if (!this.canChoose()) return false
    const record = this.state.record!
    const proposal = record.proposal.proposals.find(item => item.itemId === itemId)
    if (!proposal || !proposalIsWritable(proposal)) return false
    const previous = this.state.selections[itemId] ?? { selected: false }
    if (selected && proposal.targetScope === 'data_item' && !this.validSheet(record, previous.sheetIndex)) return false
    const next = { ...previous, selected }
    this.update({ phase: 'ready', selections: { ...this.state.selections, [itemId]: next }, error: '' })
    return true
  }
  private validSheet(record: TaskImportRecord, sheetIndex: number | undefined) {
    return Number.isInteger(sheetIndex) && sheetIndex! >= 0 && sheetIndex! < this.options.sheetCount(record.objectIndex)
  }
  setSheet(itemId: string, sheetIndex: number | undefined) {
    if (!this.canChoose()) return false
    const record = this.state.record!
    const proposal = record.proposal.proposals.find(item => item.itemId === itemId)
    if (!proposal || proposal.targetScope !== 'data_item' || !proposalIsWritable(proposal)) return false
    const valid = this.validSheet(record, sheetIndex)
    const previous = this.state.selections[itemId] ?? { selected: false }
    this.update({ phase: 'ready', selections: { ...this.state.selections, [itemId]: { selected: valid && previous.selected, sheetIndex: valid ? sheetIndex : undefined } }, error: '' })
    return true
  }
  /** 只代选不需要选择表六的 ready 候选；data_item 永远由用户逐项明确选择目标表六。 */
  selectAllEligible() {
    if (!this.canChoose()) return
    const record = this.state.record!
    const next = { ...this.state.selections }
    for (const proposal of record.proposal.proposals) {
      if (!proposalIsWritable(proposal) || proposal.targetScope === 'data_item') continue
      next[proposal.itemId] = { ...(next[proposal.itemId] ?? {}), selected: true }
    }
    this.update({ phase: 'ready', selections: next, error: '' })
  }
  clearSelections() {
    if (!this.canChoose()) return
    this.update({ phase: 'ready', selections: {}, error: '' })
  }
  selectionPlan() {
    const record = this.state.record
    if (!record) return { selections: [], issues: ['尚未读取任何取件记录。'] }
    return validateImportSelections(record, this.state.selections, this.options.sheetCount(record.objectIndex), this.options.objectCount())
  }

  /** 一次提交所有已明确勾选的 ready 候选；收到回执后重新读取任务，不先改本页值。 */
  async applySelected(): Promise<boolean> {
    if (this.disposed || this.state.busy) return false
    if (this.pendingReload) return false
    const record = this.state.record
    if (!record) { this.update({ phase: 'error', error: '尚未读取任何取件记录，无法采纳。' }); return false }
    let pending = this.pendingApply
    if (!pending) {
      const status = this.effectiveAdoption(record)
      if (status === 'applied') {
        this.update({ phase: 'error', error: '该取证最近批次已采纳到平台第 ' + (this.state.applied?.revision ?? record.appliedRevision ?? '?') + ' 版；同一取件不能再次采纳，仅可按平台冲突校验尝试撤销该批，未发送采纳请求。' })
        return false
      }
      if (status === 'undone') {
        this.update({ phase: 'error', error: '该取证最近采纳批次已撤销（撤销生成第 ' + (this.state.undone?.revision ?? record.undoneRevision ?? '?') + ' 版）；不能再次采纳或撤销，未发送采纳请求。如需使用请重新取证。' })
        return false
      }
      const currentRevision = this.options.currentRevision?.()
      if (currentRevision !== undefined && currentRevision > 0 && currentRevision !== record.revision) {
        this.update({ phase: 'error', error: '该取证基于平台第 ' + record.revision + ' 版，当前已保存为第 ' + currentRevision + ' 版；旧候选已过期，未发送采纳请求，也未写入任何字段。请重新取证后再采纳。' })
        return false
      }
      const objectIndex = this.options.objectIndex?.()
      if (objectIndex !== undefined && objectIndex !== record.objectIndex) {
        this.update({ phase: 'error', error: '当前工作台已切换到其他定级对象；取件对应对象序号 ' + record.objectIndex + '，未发送采纳请求。请切回原对象或重新取证。' })
        return false
      }
      const plan = this.selectionPlan()
      if (plan.issues.length || !plan.selections.length) {
        this.update({ phase: 'error', busy: false, error: plan.issues.join('；') + ' 未发送采纳请求，也没有写入任何字段。' }); return false
      }
      const controller = this.abortCurrent()
      this.update({ phase: 'applying', busy: true, error: '' })
      let target: PlatformCheckTarget
      try { target = await this.options.prepare() } catch (error) {
        if (this.disposed) return false
        this.update({ phase: 'error', busy: false, error: importErrorMessage(error, '采纳候选', this.options.guides()) }); return false
      }
      if (this.disposed || controller.signal.aborted) return false
      if (target.revision !== record.revision) {
        this.update({ phase: 'error', busy: false, error: '该取证基于平台第 ' + record.revision + ' 版，当前已保存为第 ' + target.revision + ' 版，未发起采纳，也未写入任何字段。请重新取证后再采纳。' }); return false
      }
      if (target.objectIndex !== record.objectIndex) {
        this.update({ phase: 'error', busy: false, error: '当前工作台已切换到其他定级对象；取件对应对象序号 ' + record.objectIndex + '，未发起采纳。请切回原对象或重新取证。' }); return false
      }
      if (target.resourceVersion !== record.resourceVersion) {
        this.update({ phase: 'error', busy: false, error: '任务资源版本已变化，该取证候选已失效，未发起采纳。请重新取证。' }); return false
      }
      pending = { taskId: target.taskId, importId: record.importId, expectedRevision: target.revision,
        operationId: this.makeId('extract-apply'), selections: plan.selections,
        fingerprint: JSON.stringify(plan.selections) }
      this.pendingApply = pending
    } else {
      this.abortCurrent()
      this.update({ phase: 'applying', busy: true, error: '', pendingKind: undefined })
    }
    const controller = this.controller!
    let receipt: TaskReceipt
    try {
      const raw = await this.applyApi(pending.taskId, pending.importId, { expectedRevision: pending.expectedRevision,
        operationId: pending.operationId, selections: pending.selections }, controller.signal)
      if (this.disposed || controller.signal.aborted) return false
      receipt = validReceipt(raw, pending.taskId)
    } catch (error) {
      if (this.disposed || controller.signal.aborted) return false
      if (uncertainWrite(error)) {
        this.update({ phase: 'error', busy: false, pendingKind: 'apply',
          error: '采纳结果尚未确认，平台可能已写入也可能未写入。本页未改值；请点击重试核对，将沿用同一操作号，不自动重复写入。' + importErrorMessage(error, '采纳候选', this.options.guides()) })
      } else {
        this.pendingApply = null
        this.update({ phase: 'error', busy: false, pendingKind: undefined, error: importErrorMessage(error, '采纳候选', this.options.guides()) })
      }
      return false
    }
    this.pendingApply = null
    const applied: AppliedImportBatch = { importId: pending.importId, revision: receipt.revision,
      proposalIds: pending.selections.map(item => item.proposalId), operationId: pending.operationId }
    this.updateHistoryAdoption(pending.importId, { adoptionStatus: 'applied', appliedRevision: receipt.revision, appliedAt: this.now(),
      undoneRevision: undefined, undoneAt: undefined } as Partial<TaskImportSummary>)
    this.pendingReload = { kind: 'apply', taskId: pending.taskId, receiptRevision: receipt.revision, applied }
    this.update({ phase: 'applying', busy: true, applied, pendingKind: undefined, error: '', selections: {} })
    return await this.loadConfirmedDetail()
  }

  private async loadConfirmedDetail(): Promise<boolean> {
    const pending = this.pendingReload
    if (!pending) return false
    const controller = this.abortCurrent()
    try {
      const detail = validTaskDetail(await this.fetchTaskApi(pending.taskId), pending.taskId, pending.receiptRevision)
      if (this.disposed) return false
      if (pending.kind === 'apply' && pending.applied) {
        this.options.onTaskDetail?.(detail, { kind: 'apply', importId: pending.applied.importId, revision: pending.receiptRevision })
        this.pendingReload = null
        this.update({ phase: 'applied', busy: false, applied: pending.applied, pendingKind: undefined, error: '' })
      } else if (pending.kind === 'undo' && pending.undone) {
        this.options.onTaskDetail?.(detail, { kind: 'undo', importId: pending.undone.importId, revision: pending.receiptRevision })
        this.pendingReload = null
        this.update({ phase: 'undone', busy: false, applied: undefined, undone: pending.undone, pendingKind: undefined, error: '' })
      }
      this.pendingReload = null
      return true
    } catch (error) {
      if (this.disposed || isAbort(error)) return false
      this.update({ phase: 'error', busy: false, pendingKind: 'reload', error: pending.kind === 'apply'
        ? '平台已确认采纳并生成第 ' + pending.receiptRevision + ' 版，但尚未成功重新读取任务详情。当前页面暂未更新；请点击重试读取，不会重复采纳。'
        : '平台已确认撤销并生成第 ' + pending.receiptRevision + ' 版，但尚未成功重新读取任务详情。当前页面暂未更新；请点击重试读取，不会重复撤销。' })
      return false
    }
  }
  /** 对已确认的采纳/撤销回执只重试 GET 任务，不重复写请求。 */
  async retryDetailLoad() {
    if (this.disposed || this.state.busy || !this.pendingReload) return
    const pending = this.pendingReload
    this.update({ phase: pending.kind === 'apply' ? 'applying' : 'undoing', busy: true, error: '', pendingKind: undefined })
    await this.loadConfirmedDetail()
  }

  /** 撤销该取件最近一次已采纳批次；先保存当前编辑，若目标后来被改动则保留编辑并显示 409 冲突。 */
  async undoLast(): Promise<boolean> {
    if (this.disposed || this.state.busy) return false
    if (this.pendingReload) return false
    let pending = this.pendingUndo
    if (!pending) {
      if (!this.state.applied) { this.update({ phase: 'error', error: '当前没有已采纳且可撤销的取证批次。' }); return false }
      const controller = this.abortCurrent()
      this.update({ phase: 'undoing', busy: true, error: '' })
      let target: PlatformCheckTarget
      try { target = await this.options.prepare() } catch (error) {
        if (this.disposed) return false
        this.update({ phase: 'error', busy: false, error: importErrorMessage(error, '撤销采纳', this.options.guides()) }); return false
      }
      if (this.disposed || controller.signal.aborted) return false
      pending = { taskId: target.taskId, importId: this.state.applied.importId, expectedRevision: target.revision,
        operationId: this.makeId('extract-undo'), applied: this.state.applied }
      this.pendingUndo = pending
    } else {
      this.abortCurrent()
      this.update({ phase: 'undoing', busy: true, error: '', pendingKind: undefined })
    }
    const controller = this.controller!
    let receipt: TaskReceipt
    try {
      const raw = await this.undoApi(pending.taskId, pending.importId, { expectedRevision: pending.expectedRevision,
        operationId: pending.operationId }, controller.signal)
      if (this.disposed || controller.signal.aborted) return false
      receipt = validReceipt(raw, pending.taskId)
    } catch (error) {
      if (this.disposed || controller.signal.aborted) return false
      if (uncertainWrite(error)) {
        this.update({ phase: 'error', busy: false, pendingKind: 'undo',
          error: '撤销结果尚未确认，平台可能已恢复也可能未恢复。本页未改值；请点击重试核对，将沿用同一操作号，不自动重复撤销。' + importErrorMessage(error, '撤销采纳', this.options.guides()) })
      } else {
        this.pendingUndo = null
        this.update({ phase: 'error', busy: false, pendingKind: undefined, error: importErrorMessage(error, '撤销采纳', this.options.guides()),
          ...(error instanceof ApiError && error.code === 'nothing_to_undo' ? { applied: undefined } : {}) })
      }
      return false
    }
    this.pendingUndo = null
    const undone: UndoneImportBatch = { importId: pending.importId, revision: receipt.revision, restoredFrom: pending.applied.revision }
    this.updateHistoryAdoption(pending.importId, { adoptionStatus: 'undone', appliedRevision: pending.applied.revision,
      appliedAt: this.state.history.items.find(item => item.importId === pending.importId)?.appliedAt ?? this.now(),
      undoneRevision: receipt.revision, undoneAt: this.now() } as Partial<TaskImportSummary>)
    this.pendingReload = { kind: 'undo', taskId: pending.taskId, receiptRevision: receipt.revision, undone }
    this.update({ phase: 'undoing', busy: true, applied: undefined, undone, pendingKind: undefined, error: '' })
    return await this.loadConfirmedDetail()
  }
  dispose() { this.disposed = true; this.controller?.abort(); this.historyController?.abort() }
}
