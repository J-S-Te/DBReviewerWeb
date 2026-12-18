import { ApiError, api, apiResponse, isAbort } from '../../lib/api.ts'
import type { Guide, Values, PendingChecks } from './fields.ts'
import type { Batch, SkippedOption } from './batch.ts'
import { getPlatformTask, taskOperationId, type TaskDetail, type TaskReceipt } from './platformTasks.ts'
import type { PlatformCheckTarget } from './platformChecks.ts'
import { quotaExceededMessage } from './platformQuotas.ts'

const ROOT = '/api' as const
const TASKS = '/operator/filing-assistant/tasks'
export const IMPORT_FILE_LIMIT = 20 * 1024 * 1024
export const IMPORT_MATERIAL_KINDS = ['filing_form', 'classification_report'] as const
export type ImportMaterialKind = typeof IMPORT_MATERIAL_KINDS[number]
export type CandidateStatus = 'ready' | 'needs_review' | 'unsupported'
export type TargetScope = 'unit' | 'object' | 'data_item'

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
export interface TaskImportRecord {
  importId: string; taskId: string; revision: number; objectIndex: number; materialKind: string;
  fileName: string; fileDigest: string; extractionStatus: string; reviewerRevision?: string;
  resourceVersion: string; guideVersion?: string; mappingVersion?: string; proposal: ExtractionProposalDocument;
  createdAt: string;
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
 * 用途 解析并校验平台取证件响应，仅接受与当前任务、修订、对象和材料类别一致的原始候选文档。
 * 参数 raw 为平台响应；expected 为发起取证或重读时的归属预期。
 * 返回值 独立规范化取件记录；候选只是建议，不修改任务。
 */
export function validateImportRecord(raw: unknown, expected: { taskId: string; revision?: number; objectIndex?: number; materialKind?: string }): TaskImportRecord {
  const value = record(raw, '审核取证响应')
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
  return { importId, taskId: expected.taskId, revision, objectIndex, materialKind, fileName: str(value.fileName),
    fileDigest: str(value.fileDigest), extractionStatus: str(value.extractionStatus),
    ...(typeof value.reviewerRevision === 'string' ? { reviewerRevision: value.reviewerRevision } : {}),
    resourceVersion: value.resourceVersion, guideVersion: str(value.guideVersion), mappingVersion: str(value.mappingVersion),
    proposal, createdAt: value.createdAt }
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

/** 上传单个 DOCX 与 request 表单字段；不向任何模型发送原件或候选。 */
export async function createTaskImport(taskId: string, file: File, input: CreateImportInput, signal?: AbortSignal) {
  validateImportFile(file)
  const form = new FormData()
  form.append('request', JSON.stringify(input))
  form.append('original', file, file.name)
  return await api<TaskImportRecord>(importTaskPath(taskId), { method: 'POST', apiRoot: ROOT, body: form, signal })
}
export async function getTaskImport(taskId: string, importId: string, signal?: AbortSignal) {
  return await api<TaskImportRecord>(importRecordPath(taskId, importId), { apiRoot: ROOT, signal })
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

/** 将取件、采纳、撤销和归档读取错误映射为可操作的中文说明，失败时不改写任务。 */
export function importErrorMessage(error: unknown, action = '审核取证', guides: Guide[] = []) {
  const quota = quotaExceededMessage(error)
  if (quota) return quota
  if (error instanceof ImportContractError) return error.message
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
  fetchTask?: (taskId: string) => Promise<TaskDetail>
  makeId?: typeof taskOperationId
}

function initialImportState(): PlatformImportState {
  return { phase: 'idle', busy: false, error: '', selections: {} }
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
  private readonly fetchTaskApi: (taskId: string) => Promise<TaskDetail>
  private readonly makeId: typeof taskOperationId
  private pendingApply: PendingApply | null = null
  private pendingUndo: PendingUndo | null = null
  private pendingReload: PendingReload | null = null
  private controller?: AbortController
  private disposed = false
  constructor(options: PlatformImportOptions) {
    this.options = options
    this.createApi = options.createImport ?? createTaskImport
    this.getImportApi = options.getImport ?? getTaskImport
    this.applyApi = options.applyImport ?? applyTaskImport
    this.undoApi = options.undoImport ?? undoTaskImport
    this.fetchTaskApi = options.fetchTask ?? (taskId => getPlatformTask(taskId))
    this.makeId = options.makeId ?? taskOperationId
    this.emit()
  }
  private emit() {
    const selections = Object.fromEntries(Object.entries(this.state.selections).map(([id, value]) => [id, { ...value }]))
    this.options.onState?.({ ...this.state, selections,
      ...(this.state.applied ? { applied: { ...this.state.applied, proposalIds: [...this.state.applied.proposalIds] } } : {}),
      ...(this.state.undone ? { undone: { ...this.state.undone } } : {}) })
  }
  private update(next: Partial<PlatformImportState>) { this.state = { ...this.state, ...next }; this.emit() }
  private abortCurrent() { this.controller?.abort(); this.controller = new AbortController(); return this.controller }
  private canChoose() {
    return !!this.state.record && !this.state.busy && !this.state.pendingKind
  }
  attachTask() {
    this.pendingApply = null; this.pendingUndo = null; this.pendingReload = null
    this.abortCurrent(); this.state = initialImportState(); this.emit()
  }
  /** 页面重载后仅恢复最近一次本地记录的平台采纳回执；撤销仍由平台检查最新字段是否允许。 */
  restoreApplied(applied: AppliedImportBatch) {
    if (this.state.busy || this.state.applied) return
    this.update({ applied: { ...applied, proposalIds: [...applied.proposalIds] } })
  }

  /** 上传单个 DOCX 给平台审核取证；先经保存闸门确认任务修订并复用当前对象。 */
  async importEvidence(file: File, materialKind: ImportMaterialKind) {
    if (this.disposed || this.state.busy) return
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

  /** 按平台保存的取件记录重新读取候选，不自动应用或触发模型。 */
  async loadImport(importId: string) {
    if (this.disposed || this.state.busy) return
    const taskId = this.options.taskId()
    if (!taskId) { this.update({ phase: 'error', busy: false, error: '当前没有已保存的平台任务，无法读取取件记录。' }); return }
    const controller = this.abortCurrent()
    this.update({ phase: 'importing', busy: true, error: '' })
    try {
      const raw = await this.getImportApi(taskId, importId, controller.signal)
      if (this.disposed || controller.signal.aborted) return
      const record = validateImportRecord(raw, { taskId })
      if (record.importId !== importId) throw new ImportContractError('平台返回的取件编号与所选记录不一致，未采用。')
      this.pendingApply = null; this.pendingUndo = null; this.pendingReload = null
      this.update({ phase: 'ready', busy: false, error: '', record, selections: {}, undone: undefined })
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
    this.pendingReload = { kind: 'undo', taskId: pending.taskId, receiptRevision: receipt.revision, undone }
    this.update({ phase: 'undoing', busy: true, applied: undefined, undone, pendingKind: undefined, error: '' })
    return await this.loadConfirmedDetail()
  }
  dispose() { this.disposed = true; this.controller?.abort() }
}
