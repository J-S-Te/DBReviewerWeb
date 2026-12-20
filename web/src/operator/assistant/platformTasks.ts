import { toRaw } from 'vue'
import { ApiError, api, params } from '../../lib/api.ts'
import { encodeDraft, type Guide, type PendingChecks, type Values } from './fields.ts'
import { readBatch, type Batch } from './batch.ts'
import { quotaExceededMessage } from './platformQuotas.ts'
import { GUIDANCE_STATE_KEY, type GuidanceStateV1 } from './guidanceState.ts'
import { CORRECTION_STATE_KEY, type CorrectionStateV1 } from './correctionState.ts'
import { TaskArchiveContractError, decodeTaskArchiveMeta, isTaskArchivedError, taskArchivedMessage, type TaskStatus } from './platformArchive.ts'

/** 原生任务资源位于 /api；其余历史接口仍由 lib/api 默认转发到 /api/v1。 */
const TASK_API_ROOT = '/api' as const
const TASK_PATH = '/operator/filing-assistant/tasks'
export const TASK_CONTENT_LIMIT_BYTES = 2 * 1024 * 1024
export const TASK_VALUE_LIMIT_RUNES = 10000
const CHUNK_RUNES = 8000
export const SAVE_DEBOUNCE_MS = 700
export const SAVE_MAX_WAIT_MS = 2800

export interface TaskSummary {
  id: string; title: string; currentRevision: number; status: TaskStatus; archivedAt?: string; updatedAt: string;
  createdAt: string; resourceVersion: string; changeSummary?: string;
}
export interface TaskPage { items: TaskSummary[]; nextCursor?: string }
/** 平台只接收规范字符串映射；保留键及超长字符串分片由前端在此映射内编码。 */
export interface TaskContent {
  schemaVersion: 1
  shared: Record<string, string>
  objects: { values: Record<string, string>; sheets: Record<string, string>[] }[]
  selected: number
}
export interface TaskReceipt { taskId: string; revision: number }
export interface TaskDetail {
  id: string; title: string; status: TaskStatus; archivedAt?: string; resourceVersion: string; currentRevision: number;
  createdAt: string; updatedAt: string; content: TaskContent; contentDigest?: string;
  parentRevision?: number | null; actor?: string; source?: string; changeSummary?: string;
  revisionCreatedAt?: string; receiptRevision?: number;
}
export interface TaskVersion {
  revision: number; parentRevision?: number | null; actor?: string; createdAt: string;
  source?: string; changeSummary?: string; contentDigest?: string;
}
export interface TaskVersionPage { items: TaskVersion[]; nextCursor?: string }
export interface TaskVersionDetail extends TaskVersion { content: TaskContent }
export interface AssistantResources { resourceVersion: string }
export interface CreateTaskInput {
  operationId: string; title: string; content: TaskContent; resourceVersion: string;
}
export interface SaveTaskInput {
  expectedRevision: number; operationId: string; content: TaskContent; source: string;
  changeSummary?: string; resourceVersion: string;
}
export interface RestoreTaskInput { expectedRevision: number; operationId: string; fromRevision: number }
export interface UnarchiveReceipt { taskId: string; status: 'active'; archivedAt: null; revision: number }

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}
function record(value: unknown, label: string): Record<string, unknown> {
  if (!isRecord(value)) throw new Error(label + '格式无效')
  return value
}
function receipt(value: unknown, label: string): TaskReceipt {
  const raw = record(value, label)
  if (typeof raw.taskId !== 'string' || !Number.isInteger(raw.revision)) {
    throw new TypeError(label + '回执不完整，尚未确认保存。')
  }
  return { taskId: raw.taskId, revision: Number(raw.revision) }
}

/** 生成单次业务操作幂等号；重试沿用同一个号码。 */
export function taskOperationId(prefix = 'assistant') {
  if (typeof globalThis.crypto?.randomUUID === 'function') return prefix + '-' + globalThis.crypto.randomUUID()
  return prefix + '-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2) + Math.random().toString(36).slice(2)
}

export async function listPlatformTasks(options: { limit?: number; cursor?: string; signal?: AbortSignal } = {}) {
  const raw = record(await api<unknown>(TASK_PATH + params({ limit: options.limit, cursor: options.cursor }), { signal: options.signal, apiRoot: TASK_API_ROOT }), '平台任务列表')
  if (!Array.isArray(raw.items) || Object.keys(raw).some(key => key !== 'items' && key !== 'nextCursor')) throw new TaskArchiveContractError('平台任务列表格式无效，未采用该响应。')
  if (raw.nextCursor !== undefined && (typeof raw.nextCursor !== 'string' || !raw.nextCursor.trim() || raw.nextCursor.length > 4096)) throw new TaskArchiveContractError('平台任务列表分页游标无效，未采用该响应。')
  return { items: raw.items.map(decodeTaskSummary), ...(raw.nextCursor !== undefined ? { nextCursor: raw.nextCursor as string } : {}) }
}
/** 严格解码任务摘要（含可选 archivedAt）；未知状态/非法时间或 active 带归档时间整体拒绝。 */
export function decodeTaskSummary(raw: unknown): TaskSummary {
  const value = record(raw, '平台任务摘要')
  const id = requiredTaskString(value.id, '任务编号'), title = requiredTaskString(value.title, '任务标题'), resourceVersion = requiredTaskString(value.resourceVersion, '任务资源版本')
  if (!Number.isInteger(value.currentRevision) || Number(value.currentRevision) <= 0) throw new TaskArchiveContractError('平台任务修订无效，未采用该响应。')
  const createdAt = requiredTaskString(value.createdAt, '任务创建时间'), updatedAt = requiredTaskString(value.updatedAt, '任务更新时间')
  if (!Number.isFinite(Date.parse(createdAt)) || !Number.isFinite(Date.parse(updatedAt))) throw new TaskArchiveContractError('平台任务时间格式无效，未采用该响应。')
  if (value.changeSummary !== undefined && typeof value.changeSummary !== 'string') throw new TaskArchiveContractError('平台任务变更摘要格式无效，未采用该响应。')
  const meta = decodeTaskArchiveMeta(value, '平台任务摘要')
  return { id, title, currentRevision: Number(value.currentRevision), resourceVersion, createdAt, updatedAt, ...(value.changeSummary !== undefined ? { changeSummary: value.changeSummary } : {}), ...meta }
}
function requiredTaskString(value: unknown, label: string) { if (typeof value !== 'string' || !value.trim()) throw new TaskArchiveContractError(label + '无效，未采用该响应。'); return value }
/** 读取当前填报资源版本；新建任务必须带真实版本，不能由前端硬编码目录版本。 */
export async function getAssistantResources(signal?: AbortSignal) {
  const raw = record(await api<AssistantResources>('/operator/filing-assistant/resources', {
    apiRoot: TASK_API_ROOT, signal,
  }), '填报资源版本')
  if (typeof raw.resourceVersion !== 'string' || !raw.resourceVersion.trim()) throw new Error('平台未返回有效的填报资源版本。')
  return { resourceVersion: raw.resourceVersion.trim() }
}
export async function createPlatformTask(input: CreateTaskInput, signal?: AbortSignal) {
  return receipt(await api<TaskReceipt>(TASK_PATH, { method: 'POST', apiRoot: TASK_API_ROOT, body: input, signal }), '新建任务')
}
export async function getPlatformTask(id: string, signal?: AbortSignal): Promise<TaskDetail> {
  const raw = record(await api<unknown>(TASK_PATH + '/' + encodeURIComponent(id), { apiRoot: TASK_API_ROOT, signal }), '平台任务详情')
  if (raw.id !== id) throw new TaskArchiveContractError('平台任务详情与所请求任务不一致，未采用该响应。')
  requiredTaskString(raw.title, '任务标题'); requiredTaskString(raw.resourceVersion, '任务资源版本'); requiredTaskString(raw.createdAt, '任务创建时间'); requiredTaskString(raw.updatedAt, '任务更新时间')
  if (!Number.isInteger(raw.currentRevision) || Number(raw.currentRevision) <= 0 || !isRecord(raw.content)) throw new TaskArchiveContractError('平台任务详情缺少有效修订或内容，未采用该响应。')
  const meta = decodeTaskArchiveMeta(raw, '平台任务详情'), { archivedAt: _dropArchive, ...rest } = raw
  return { ...rest, ...meta } as unknown as TaskDetail
}
/** 恢复归档任务：严格空 JSON 对象，无 query/修订/时间声明；仅回执确认成功，最新详情需另行 GET。 */
export async function unarchivePlatformTask(id: string, signal?: AbortSignal): Promise<UnarchiveReceipt> {
  const raw = record(await api<unknown>(TASK_PATH + '/' + encodeURIComponent(id) + '/unarchive', { method: 'POST', apiRoot: TASK_API_ROOT, body: {}, signal }), '恢复任务回执')
  if (Object.keys(raw).some(key => !['taskId', 'status', 'archivedAt', 'revision'].includes(key)) || raw.taskId !== id || raw.status !== 'active' || raw.archivedAt !== null || !Number.isInteger(raw.revision) || Number(raw.revision) <= 0) throw new TaskArchiveContractError('恢复任务回执不合约（必须为当前任务、active、archivedAt:null及有效修订），未确认恢复成功。')
  return { taskId: id, status: 'active', archivedAt: null, revision: Number(raw.revision) }
}
export async function savePlatformTask(id: string, input: SaveTaskInput, signal?: AbortSignal) {
  return receipt(await api<TaskReceipt>(TASK_PATH + '/' + encodeURIComponent(id) + '/save', {
    method: 'POST', apiRoot: TASK_API_ROOT, body: input, signal,
  }), '保存任务')
}
export async function listPlatformVersions(id: string, signal?: AbortSignal) {
  // 当前后端不接收历史列表分页参数；一次性返回该任务的有序修订摘要。
  return await api<TaskVersionPage>(TASK_PATH + '/' + encodeURIComponent(id) + '/versions', { signal, apiRoot: TASK_API_ROOT })
}
export async function getPlatformVersion(id: string, revision: number, signal?: AbortSignal) {
  return await api<TaskVersionDetail>(TASK_PATH + '/' + encodeURIComponent(id) + '/versions/' + revision, {
    apiRoot: TASK_API_ROOT, signal,
  })
}
export async function restorePlatformVersion(id: string, input: RestoreTaskInput, signal?: AbortSignal) {
  return receipt(await api<TaskReceipt>(TASK_PATH + '/' + encodeURIComponent(id) + '/restore', {
    method: 'POST', apiRoot: TASK_API_ROOT, body: input, signal,
  }), '恢复任务')
}
/** 恢复只返回回执；确认回执属于当前任务且最新详情达到该修订后，才可作为已载入的新版本。 */
export async function restoreAndLoadTask(id: string, input: RestoreTaskInput): Promise<TaskDetail> {
  const result = await restorePlatformVersion(id, input)
  if (result.taskId !== id) throw new TypeError('恢复回执与当前任务不一致，尚未确认恢复。')
  const detail = await getPlatformTask(id)
  if (!detail || detail.id !== id || !Number.isInteger(detail.currentRevision) || detail.currentRevision < result.revision) {
    throw new TypeError('平台任务详情不完整或未达到恢复回执版本，尚未确认恢复。')
  }
  return detail
}

const RESERVED_PENDING = '_pendingChecks'
const RESERVED_DETAILS = '_wordDetails'
const RESERVED_CURRENT = '_current'
const RESERVED_GUIDANCE = GUIDANCE_STATE_KEY
const RESERVED_CORRECTION = CORRECTION_STATE_KEY
const CHUNK_PREFIX = '_chunk_'

function setLogical(map: Record<string, string>, key: string, value: string) {
  if (value.includes('\x00')) throw new Error('字段「' + key + '」包含无法保存的控制字符，尚未保存到平台。')
  const runes = Array.from(value)
  if (runes.length <= TASK_VALUE_LIMIT_RUNES) { map[key] = value; return }
  const prefix = CHUNK_PREFIX + key + '_'
  if (prefix.length + 3 > 100) throw new Error('字段「' + key + '」内容过长且字段名无法分片保存，尚未保存到平台。')
  for (let index = 0, offset = 0; offset < runes.length; index++, offset += CHUNK_RUNES) {
    map[prefix + index] = runes.slice(offset, offset + CHUNK_RUNES).join('')
  }
}
function decodeLogicalMap(raw: Record<string, unknown>): Record<string, string> {
  const map: Record<string, string> = {}
  const chunks = new Map<string, Map<number, string>>()
  for (const [key, value] of Object.entries(raw)) {
    if (typeof value !== 'string') throw new Error('平台任务字段值不是字符串，内容可能损坏。')
    const match = /^_chunk_(.+)_([0-9]+)$/.exec(key)
    if (!match) { map[key] = value; continue }
    const logical = match[1]!, index = Number(match[2])
    const parts = chunks.get(logical) ?? new Map<number, string>()
    if (parts.has(index)) throw new Error('平台任务分片编号重复，内容可能损坏。')
    parts.set(index, value); chunks.set(logical, parts)
  }
  for (const [key, parts] of chunks) {
    const ordered: string[] = []
    for (let index = 0; index < parts.size; index++) {
      const part = parts.get(index)
      if (part === undefined) throw new Error('平台任务字段「' + key + '」的分片不完整，内容可能损坏。')
      ordered.push(part)
    }
    map[key] = ordered.join('')
  }
  return map
}

/** 估算与 Go encoding/json 相同的转义后 UTF-8 字节数，作为 2 MiB 上限判断。 */
export function taskContentBytes(content: TaskContent) {
  const json = JSON.stringify(content).replace(/[<>&\u2028\u2029]/g, character =>
    '\\u' + character.charCodeAt(0).toString(16).padStart(4, '0'))
  return new TextEncoder().encode(json).length
}
export function assertTaskContentWithinLimit(content: TaskContent) {
  const bytes = taskContentBytes(content)
  if (bytes > TASK_CONTENT_LIMIT_BYTES) {
    throw new Error('任务内容约 ' + Math.ceil(bytes / 1024) + ' KiB，超过平台单任务 2 MiB 上限，尚未保存到平台。请精简证明图片或附件；本页内容仍保留。')
  }
}

function serializePending(pending: PendingChecks, sheets: Values[] = []) {
  const result: Record<string, Record<string, unknown>> = {}
  for (const [id, risk] of Object.entries(pending)) {
    const item: Record<string, unknown> = { message: risk.message, edited: risk.edited === true }
    if (risk.sources) item.sources = [...risk.sources]
    if (risk.original) item.original = { ...risk.original }
    let slot = risk.slot
    if (risk.sourceSheet) {
      const target = toRaw(risk.sourceSheet)
      const identity = sheets.findIndex(sheet => toRaw(sheet) === target)
      const value = identity >= 0 ? identity : sheets.findIndex(sheet => {
        try { return JSON.stringify(toRaw(sheet)) === JSON.stringify(target) } catch { return false }
      })
      if (value >= 0) slot = value
      item.sourceSheet = { ...risk.sourceSheet }
    }
    if (Number.isInteger(slot) && Number(slot) >= 0 && Number(slot) < Math.max(sheets.length, 1)) item.slot = Number(slot)
    result[id] = item
  }
  return JSON.stringify(result)
}

function restorePending(marker: string | undefined, sheets: Values[]): PendingChecks {
  if (!marker) return {}
  let raw: unknown
  try { raw = JSON.parse(marker) } catch { throw new Error('平台任务核对标记格式损坏，尚未载入，以免丢失风险。') }
  if (!isRecord(raw)) throw new Error('平台任务核对标记格式无效，尚未载入，以免丢失风险。')
  const result: PendingChecks = {}
  for (const [id, item] of Object.entries(raw)) {
    if (!isRecord(item)) throw new Error('平台任务核对标记「' + id + '」格式无效，尚未载入。')
    const risk: PendingChecks[string] = {
      message: typeof item.message === 'string' ? item.message : '上次核对未通过或待复查，请核实本栏。',
      edited: item.edited === true,
    }
    if (Array.isArray(item.sources)) risk.sources = item.sources.filter((key): key is string => typeof key === 'string')
    if (isRecord(item.original)) {
      risk.original = Object.fromEntries(Object.entries(item.original).filter((entry): entry is [string, string] => typeof entry[1] === 'string'))
    }
    let slot: number | undefined = Number.isInteger(item.slot) ? Number(item.slot) : undefined
    if (slot === undefined && isRecord(item.sourceSheet)) {
      const stored = JSON.stringify(item.sourceSheet)
      slot = sheets.findIndex(sheet => { try { return JSON.stringify(sheet) === stored } catch { return false } })
      if (slot < 0) slot = undefined
    }
    if (slot !== undefined && slot >= 0 && slot < sheets.length) {
      risk.slot = slot; risk.sourceSheet = sheets[slot]!
    } else if (isRecord(item.sourceSheet)) {
      risk.sourceSheet = Object.fromEntries(Object.entries(item.sourceSheet).filter((entry): entry is [string, string] => typeof entry[1] === 'string'))
    }
    result[id] = risk
  }
  return result
}

/** 把一页填写值、完整风险与对象级保留元数据写入纯字符串映射；超长字符串按 Unicode 码点分片。 */
function pageMap(page: Batch['shared'], extra: { sheets?: Values[]; current?: number; wordDetails?: Values;
  guidanceState?: GuidanceStateV1; guidanceRaw?: string; correctionState?: CorrectionStateV1; correctionRaw?: string } = {}) {
  const result: Record<string, string> = {}
  for (const [id, value] of Object.entries(page.values)) if (typeof value === 'string') setLogical(result, id, value)
  setLogical(result, RESERVED_PENDING, serializePending(page.pending, extra.sheets ?? []))
  if (extra.current !== undefined) setLogical(result, RESERVED_CURRENT, String(extra.current))
  if (extra.wordDetails !== undefined) setLogical(result, RESERVED_DETAILS, JSON.stringify(extra.wordDetails))
  if (extra.guidanceState !== undefined) setLogical(result, RESERVED_GUIDANCE, JSON.stringify(extra.guidanceState))
  else if (extra.guidanceRaw !== undefined) setLogical(result, RESERVED_GUIDANCE, extra.guidanceRaw)
  if (extra.correctionState !== undefined) setLogical(result, RESERVED_CORRECTION, JSON.stringify(extra.correctionState))
  else if (extra.correctionRaw !== undefined) setLogical(result, RESERVED_CORRECTION, extra.correctionRaw)
  return result
}
function ordinaryValues(map: Record<string, string>) {
  return Object.fromEntries(Object.entries(map).filter(([id]) =>
    id !== RESERVED_PENDING && id !== RESERVED_DETAILS && id !== RESERVED_CURRENT && id !== RESERVED_GUIDANCE && id !== RESERVED_CORRECTION))
}

/**
 * 用途 将编辑器内存批次变成平台规范内容；完整保留 pending、当前表六和 Word 附加内容，超长字符串不裁剪而分片。
 * 参数 batch 为当前完整批次。
 * 返回值 仅含 schemaVersion、shared、objects、selected 且不超过 2 MiB 的独立内容。
 */
export function batchSnapshot(batch: Batch): TaskContent {
  const objects = batch.objects.map(object => {
    const sheets = object.sheets.map(sheet => sheet.values)
    return {
      values: pageMap(object, { sheets, current: object.current, wordDetails: object.wordDetails ?? {},
        ...(object.guidanceState !== undefined ? { guidanceState: object.guidanceState } : {}),
        ...(object.guidanceState === undefined && object.guidanceRaw !== undefined ? { guidanceRaw: object.guidanceRaw } : {}),
        ...(object.correctionState !== undefined ? { correctionState: object.correctionState } : {}),
        ...(object.correctionState === undefined && object.correctionRaw !== undefined ? { correctionRaw: object.correctionRaw } : {}) }),
      sheets: object.sheets.map((sheet, index) => pageMap(sheet, { sheets: [sheets[index]!] })),
    }
  })
  const content: TaskContent = { schemaVersion: 1, shared: pageMap(batch.shared), objects, selected: batch.selected }
  return content
}

/** 生成可写入平台或本机离页保护的规范内容；平台发送前另执行 2 MiB 上限校验。 */
export function batchContent(batch: Batch): TaskContent {
  const content = batchSnapshot(batch)
  assertTaskContentWithinLimit(content)
  return content
}

/**
 * 用途 从平台规范内容恢复完整可编辑批次，完整还原待核风险、当前表六和 Word 附加项，超长分片重新拼接。
 * 参数 content 为服务端任务详情内的内容，guides 为当前字段目录。
 * 返回值 可编辑、预检和再次保存的独立批次；版本、分片、当前下标或风险结构异常时拒绝覆盖。
 */
export function readTaskContent(content: unknown, guides: Guide[]): Batch {
  const source = record(content, '平台任务内容')
  if (source.schemaVersion !== 1) throw new Error('平台任务内容版本不兼容，请刷新助手后再试。')
  const selected = source.selected
  if (typeof selected !== 'number' || !Number.isInteger(selected) || !Array.isArray(source.objects) || !source.objects.length ||
      selected < 0 || selected >= source.objects.length) throw new Error('平台任务缺少有效的对象或表六。')
  const sharedMap = decodeLogicalMap(record(source.shared, '共享栏目'))
  const decodeObject = (value: unknown, index: number) => {
    const object = record(value, '第 ' + (index + 1) + ' 个对象')
    if (!Array.isArray(object.sheets) || !object.sheets.length) throw new Error('平台任务第 ' + (index + 1) + ' 个对象缺少表六。')
    const values = decodeLogicalMap(record(object.values, '对象填写值'))
    const sheets = object.sheets.map((sheet, sheetIndex) => decodeLogicalMap(record(sheet, '第 ' + (sheetIndex + 1) + ' 张表六')))
    const rawCurrent = values[RESERVED_CURRENT]
    const guidanceRaw = values[RESERVED_GUIDANCE]
    const correctionRaw = values[RESERVED_CORRECTION]
    const current = rawCurrent === undefined ? 0 : Number(rawCurrent)
    if (!Number.isInteger(current) || current < 0 || current >= sheets.length) {
      throw new Error('平台任务第 ' + (index + 1) + ' 个对象的当前表六下标无效，尚未载入。')
    }
    let wordDetails: Values | undefined
    if (values[RESERVED_DETAILS] !== undefined) {
      let parsed: unknown
      try { parsed = JSON.parse(values[RESERVED_DETAILS]!) } catch { throw new Error('平台任务第 ' + (index + 1) + ' 个对象的 Word 附加内容损坏，尚未载入。') }
      const rawDetails = record(parsed, 'Word 附加内容')
      wordDetails = {}
      for (const [id, item] of Object.entries(rawDetails)) {
        if (typeof item !== 'string') throw new Error('Word 附加内容含非字符串值，尚未载入。')
        wordDetails[id] = item
      }
    }
    return { values, sheets, current, wordDetails, ...(guidanceRaw !== undefined ? { guidanceRaw } : {}),
      ...(correctionRaw !== undefined ? { correctionRaw } : {}) }
  }
  const decodedObjects = source.objects.map(decodeObject)
  const encoded = {
    _batch: 1, selected,
    shared: encodeDraft(ordinaryValues(sharedMap), {}),
    objects: decodedObjects.map(object => ({
      ...(object.wordDetails && Object.keys(object.wordDetails).length ? { wordDetails: object.wordDetails } : {}),
      current: object.current,
      main: encodeDraft(ordinaryValues(object.values), {}),
      sheets: object.sheets.map(sheet => encodeDraft(ordinaryValues(sheet), {})),
    })),
  }
  const batch = readBatch(JSON.stringify(encoded), guides)
  batch.shared.pending = restorePending(sharedMap[RESERVED_PENDING], [])
  decodedObjects.forEach((object, index) => {
    const target = batch.objects[index]!
    target.current = object.current
    if (object.guidanceRaw !== undefined) target.guidanceRaw = object.guidanceRaw
    if (object.correctionRaw !== undefined) target.correctionRaw = object.correctionRaw
    const sheetValues = target.sheets.map(sheet => sheet.values)
    target.pending = restorePending(object.values[RESERVED_PENDING], sheetValues)
    object.sheets.forEach((sheet, sheetIndex) => {
      target.sheets[sheetIndex]!.pending = restorePending(sheet[RESERVED_PENDING], [sheetValues[sheetIndex]!])
    })
  })
  return batch
}

/** 判断本机旧稿是否有可迁移内容，默认空页不迁入平台。 */
export function batchHasContent(batch: Batch) {
  const started = (page: { values: Values; pending: PendingChecks }) => Object.keys(page.pending).length > 0 ||
    Object.values(page.values).some(value => value.trim() !== '')
  return started(batch.shared) || batch.objects.length > 1 || batch.objects.some(object =>
    started(object) || Object.keys(object.wordDetails ?? {}).length > 0 || object.sheets.length > 1 ||
    object.sheets.some(started))
}

export function contentFingerprint(content: TaskContent) { return JSON.stringify(content) }

export interface ChangeSummary {
  fieldChanges: number; riskChanges: number; draftMetadataChanges: number;
  objectCountBefore: number; objectCountAfter: number;
  sheetCountBefore: number; sheetCountAfter: number;
  total: number; text: string;
}
function flattenContent(content: TaskContent) {
  const values = new Map<string, string>()
  const risks = new Map<string, string>()
  const metadata = new Map<string, string>()
  const walk = (prefix: string, raw: Record<string, string>) => {
    const page = decodeLogicalMap(raw)
    for (const [id, value] of Object.entries(page)) {
      if (id === RESERVED_PENDING) risks.set(prefix + '/pending', value)
      else if (id === RESERVED_GUIDANCE) metadata.set(prefix + '/guidance', value)
      else if (id === RESERVED_CORRECTION) metadata.set(prefix + '/correction', value)
      else if (id === RESERVED_CURRENT) continue
      else values.set(prefix + '/' + id, value)
    }
  }
  walk('shared', content.shared)
  content.objects.forEach((object, objectIndex) => {
    walk('object/' + objectIndex, object.values)
    object.sheets.forEach((sheet, sheetIndex) => walk('object/' + objectIndex + '/sheet/' + sheetIndex, sheet))
  })
  return { values, risks, metadata }
}

/** 说明本页相对平台确认版修改了哪些内容，供保存前核对和冲突处理。 */
export function describeContentChanges(before: TaskContent, after: TaskContent): ChangeSummary {
  const left = flattenContent(before), right = flattenContent(after)
  let fieldChanges = 0, riskChanges = 0, draftMetadataChanges = 0
  for (const key of new Set([...left.values.keys(), ...right.values.keys()])) {
    if (left.values.get(key) !== right.values.get(key)) fieldChanges++
  }
  for (const key of new Set([...left.risks.keys(), ...right.risks.keys()])) {
    if (left.risks.get(key) !== right.risks.get(key)) riskChanges++
  }
  for (const key of new Set([...left.metadata.keys(), ...right.metadata.keys()])) {
    if (left.metadata.get(key) !== right.metadata.get(key)) draftMetadataChanges++
  }
  const countSheets = (content: TaskContent) => content.objects.reduce((sum, item) => sum + item.sheets.length, 0)
  const objectCountBefore = before.objects.length, objectCountAfter = after.objects.length
  const sheetCountBefore = countSheets(before), sheetCountAfter = countSheets(after)
  const parts: string[] = []
  if (fieldChanges) parts.push('修改 ' + fieldChanges + ' 项字段')
  if (riskChanges) parts.push('更新 ' + riskChanges + ' 项核对标记')
  if (draftMetadataChanges) parts.push('更新 ' + draftMetadataChanges + ' 项草稿元数据')
  if (objectCountBefore !== objectCountAfter) parts.push('对象 ' + objectCountBefore + '→' + objectCountAfter + ' 个')
  if (sheetCountBefore !== sheetCountAfter) parts.push('表六 ' + sheetCountBefore + '→' + sheetCountAfter + ' 张')
  return { fieldChanges, riskChanges, draftMetadataChanges, objectCountBefore, objectCountAfter, sheetCountBefore, sheetCountAfter,
    total: fieldChanges + riskChanges + draftMetadataChanges + Math.abs(objectCountAfter - objectCountBefore) + Math.abs(sheetCountAfter - sheetCountBefore),
    text: parts.join('，') || '内容与平台确认版一致' }
}

export interface FieldChange { label: string; before: string; after: string }
function shortValue(value: string | undefined, id: string) {
  if (value === undefined) return '未填写'
  if (id === RESERVED_CURRENT) return '第 ' + (Number(value) + 1) + ' 张表六'
  if (id === RESERVED_DETAILS) return value === '{}' ? '无附加内容' : 'Word 附加内容'
  if (value.startsWith('data:image/')) return '已上传的图片'
  return value.length > 96 ? value.slice(0, 96) + '…' : value || '未填写'
}
/** 为版本查看列出字段级差异；before 为当前确认内容，after 为所选历史版本，guides 为字段目录。 */
export function contentFieldChanges(before: TaskContent, after: TaskContent, guides: Guide[]): FieldChange[] {
  const index = new Map(guides.map(guide => [guide.fieldId, guide.section]))
  const left = flattenContent(before), right = flattenContent(after)
  const changes: FieldChange[] = []
  for (const [key, value] of right.values) {
    const old = left.values.get(key)
    if (old === value) continue
    const parts = key.split('/')
    const id = parts[parts.length - 1]!
    let label = index.get(id) ?? (id === RESERVED_DETAILS ? 'Word 附加内容' : id)
    if (parts[0] === 'shared') label = '共享 · ' + label
    else if (parts[2] === 'sheet') label = '对象 ' + (Number(parts[1]) + 1) + ' · 表六 ' + (Number(parts[3]) + 1) + ' · ' + label
    else label = '对象 ' + (Number(parts[1]) + 1) + ' · ' + label
    changes.push({ label, before: shortValue(old, id), after: shortValue(value, id) })
    if (changes.length >= 10) break
  }
  return changes
}

export type SaveOutcome = 'saved' | 'failed' | 'conflict' | 'disabled' | 'stale'
export type SavePhase = 'disabled' | 'saved' | 'dirty' | 'saving' | 'error' | 'conflict'
export type SavedAction = 'loaded' | 'created' | 'saved' | 'restored'
export interface SaveConflict {
  expectedRevision: number; serverRevision: number; serverUpdatedAt?: string; localSummary: ChangeSummary,
}
export interface SaveState {
  phase: SavePhase; taskId: string | null; confirmedRevision: number | null;
  confirmedUpdatedAt?: string; savedAction?: SavedAction; error: string; errorUnknown: boolean; conflict?: SaveConflict,
}
interface PendingOperation {
  operationId: string; expectedRevision: number; content: TaskContent; fingerprint: string;
  source: string; changeSummary: string; unknown: boolean,
}
export interface TaskSaverOptions {
  getContent: () => TaskContent
  /** 默认实现先读取保存回执，再 GET 最新详情核实；测试可注入同形异步函数。 */
  save?: (id: string, input: SaveTaskInput) => Promise<TaskDetail>
  onState?: (state: SaveState) => void
  onSaved?: (detail: TaskDetail) => void
  onArchived?: () => void
  makeId?: (prefix: string) => string
  now?: () => number
  setTimeout?: typeof setTimeout
  clearTimeout?: typeof clearTimeout
  debounceMs?: number
  maxWaitMs?: number
  summarize?: (before: TaskContent, after: TaskContent) => string
}
function initialState(): SaveState {
  return { phase: 'disabled', taskId: null, confirmedRevision: null, error: '', errorUnknown: false }
}
async function saveAndReload(id: string, input: SaveTaskInput): Promise<TaskDetail> {
  assertTaskContentWithinLimit(input.content)
  const result = await savePlatformTask(id, input)
  if (result.taskId !== id) throw new TypeError('保存回执与当前任务不符，尚未确认保存。')
  let detail: TaskDetail
  try { detail = await getPlatformTask(id) } catch {
    // 保存回执已经返回，后续读取失败不能当成“未保存”，否则会用新操作号再次提交。
    throw new TypeError('已收到保存回执，但读取任务详情失败，尚未核对到最新版本。')
  }
  if (!detail || detail.id !== id || !Number.isInteger(detail.currentRevision)) {
    throw new TypeError('平台任务详情不完整，尚未确认保存。')
  }
  return { ...detail, receiptRevision: result.revision }
}
function conflictFrom(error: unknown): Omit<SaveConflict, 'expectedRevision' | 'localSummary'> | null {
  if (!(error instanceof ApiError) || error.status !== 409 || error.code !== 'revision_conflict') return null
  const revision = error.details.currentRevision
  if (typeof revision !== 'number' || !Number.isInteger(revision)) return null
  const updatedAt = typeof error.details.updatedAt === 'string' ? error.details.updatedAt : undefined
  return { serverRevision: revision, ...(updatedAt ? { serverUpdatedAt: updatedAt } : {}) }
}
function errorMessage(error: unknown) {
  if (isTaskArchivedError(error)) return taskArchivedMessage('本次保存') + (error instanceof ApiError && error.message ? ' 平台说明：' + error.message : '')
  const quota = quotaExceededMessage(error)
  if (quota) return quota
  if (error instanceof ApiError) return error.message || '平台拒绝了本次保存，请稍后重试。'
  if (error instanceof TypeError) return '无法连接平台任务服务或回执不完整，保存结果尚未确认，请重试核对。'
  if (error instanceof SyntaxError) return '平台返回了无法识别的保存结果，请重试核对。'
  return error instanceof Error && error.message ? error.message : '保存结果未能确认，请重试。'
}

/**
 * 管理平台任务的防抖保存、幂等重试和版本冲突。只有服务器确认且本页不再变化才显示已保存。
 * 内容超限、缺少真实资源版本或结构编码失败时直接报未保存，不裁剪风险或附件，也不发送不完整请求。
 */
export class TaskSaver {
  private readonly options: TaskSaverOptions
  private state: SaveState = initialState()
  private task: TaskDetail | null = null
  private confirmedFingerprint = ''
  private confirmedContent: TaskContent | null = null
  private pending: PendingOperation | null = null
  private timer: ReturnType<typeof setTimeout> | undefined
  private dirtySince: number | null = null
  private inFlight: Promise<SaveOutcome> | null = null
  private generation = 0
  private intent: { source?: string; changeSummary?: string } = {}
  private readonly save: (id: string, input: SaveTaskInput) => Promise<TaskDetail>
  private readonly now: () => number
  private readonly schedule: typeof setTimeout
  private readonly unschedule: typeof clearTimeout
  private readonly debounceMs: number
  private readonly maxWaitMs: number
  private readonly makeId: (prefix: string) => string
  private readonly summarize: (before: TaskContent, after: TaskContent) => string

  /**
   * 用途 初始化任务自动保存，确保浏览器原生定时器以全局对象为接收者。
   * 参数 options 提供草稿读取、保存回调及可选的定时策略。
   * 返回值 新的任务保存控制器，等待绑定平台任务。
   */
  constructor(options: TaskSaverOptions) {
    this.options = options
    this.save = options.save ?? saveAndReload
    this.now = options.now ?? (() => Date.now())
    this.schedule = options.setTimeout ?? setTimeout.bind(globalThis)
    this.unschedule = options.clearTimeout ?? clearTimeout.bind(globalThis)
    this.debounceMs = options.debounceMs ?? SAVE_DEBOUNCE_MS
    this.maxWaitMs = options.maxWaitMs ?? SAVE_MAX_WAIT_MS
    this.makeId = options.makeId ?? taskOperationId
    this.summarize = options.summarize ?? ((before, after) => describeContentChanges(before, after).text)
    this.emit()
  }
  snapshot() { return this.state }
  hasUnsavedChanges() {
    if (!this.task) return false
    if (this.pending || this.state.phase === 'conflict' || this.state.phase === 'error') return true
    try { return contentFingerprint(this.options.getContent()) !== this.confirmedFingerprint } catch { return true }
  }
  private emit() {
    const snapshot: SaveState = { ...this.state, ...(this.state.conflict ? { conflict: { ...this.state.conflict, localSummary: { ...this.state.conflict.localSummary } } } : {}) }
    this.options.onState?.(snapshot)
  }
  private clearTimer() {
    if (this.timer !== undefined) { this.unschedule(this.timer as never); this.timer = undefined }
  }
  private reset() {
    this.generation++; this.clearTimer(); this.pending = null; this.dirtySince = null; this.inFlight = null; this.intent = {}
  }
  detach() {
    this.reset(); this.task = null; this.confirmedContent = null; this.confirmedFingerprint = '';
    this.state = initialState(); this.emit()
  }
  attach(task: TaskDetail, currentContent: TaskContent, action: SavedAction = 'loaded') {
    if (!task || typeof task.id !== 'string' || !Number.isInteger(task.currentRevision)) {
      throw new Error('平台返回的任务回执不完整，尚未确认保存。')
    }
    this.reset()
    this.task = { ...task }; this.confirmedContent = currentContent
    this.confirmedFingerprint = contentFingerprint(currentContent)
    this.state = { phase: 'saved', taskId: task.id, confirmedRevision: task.currentRevision,
      ...(task.updatedAt ? { confirmedUpdatedAt: task.updatedAt } : {}),
      savedAction: action, error: '', errorUnknown: false }
    this.emit()
  }
  /** 只用于恢复本机未同步的离页保护副本；基线仍是平台确认版，不自动覆盖服务器。 */
  attachRecovered(task: TaskDetail, confirmed: TaskContent, recovered: TaskContent) {
    this.attach(task, confirmed, 'loaded')
    this.state = { ...this.state, phase: 'error', error: '已恢复本机未同步的离页保护副本，内容尚未保存到平台。', errorUnknown: false }
    this.intent = { source: 'web-protection-recovery', changeSummary: this.summarize(confirmed, recovered) }
    this.emit()
  }
  private armTimer() {
    this.clearTimer()
    if (this.dirtySince === null) return
    const wait = Math.max(0, Math.min(this.debounceMs, this.maxWaitMs - (this.now() - this.dirtySince)))
    this.timer = this.schedule(() => { this.timer = undefined; void this.flush() }, wait) as ReturnType<typeof setTimeout>
  }
  private localFailure(error: unknown) {
    this.clearTimer(); this.dirtySince = null
    this.state = { ...this.state, phase: 'error', error: error instanceof Error && error.message ? error.message : '任务内容无法规范化，尚未保存到平台。', errorUnknown: false, conflict: undefined }
    this.emit()
  }
  /** 记录一次本地修改并合并防抖保存；错误或冲突期间不自动重试。 */
  notifyChange(intent: { source?: string; changeSummary?: string } = {}) {
    if (!this.task) return
    this.intent = intent
    let current: TaskContent
    try { current = this.options.getContent() } catch (error) {
      if (!this.pending?.unknown) this.pending = null
      this.localFailure(error); return
    }
    const fingerprint = contentFingerprint(current)
    if (this.state.phase === 'conflict') {
      if (this.state.conflict && this.confirmedContent) {
        this.state = { ...this.state, conflict: { ...this.state.conflict, localSummary: describeContentChanges(this.confirmedContent, current) } }
      }
      this.emit(); return
    }
    if (this.state.phase === 'saving') return
    if (this.state.phase === 'error') {
      if (this.pending?.unknown) { this.emit(); return }
      this.pending = null
    }
    if (this.pending) { this.emit(); return }
    if (fingerprint === this.confirmedFingerprint) {
      this.clearTimer(); this.dirtySince = null
      if (this.state.phase !== 'saved') {
        this.state = { ...this.state, phase: 'saved', error: '', errorUnknown: false, savedAction: 'saved' }; this.emit()
      }
      return
    }
    if (this.dirtySince === null) this.dirtySince = this.now()
    this.state = { ...this.state, phase: 'dirty', error: '', errorUnknown: false }
    this.emit(); this.armTimer()
  }
  private pendingFrom(expectedRevision: number, content: TaskContent, source: string, summary?: string): PendingOperation {
    return { operationId: this.makeId('save'), expectedRevision, content, fingerprint: contentFingerprint(content),
      source, changeSummary: summary || this.summarize(this.confirmedContent ?? content, content), unknown: false }
  }
  /** 立即合并保存或人工重试；同一时刻仅一个请求，保存期间的新编辑随后继续保存。 */
  async flush(): Promise<SaveOutcome> {
    this.clearTimer()
    if (!this.task) return 'disabled'
    if (this.inFlight) return await this.inFlight
    const generation = this.generation
    const work = this.run(generation)
    this.inFlight = work
    try { return await work } finally { if (this.inFlight === work) this.inFlight = null }
  }
  private async run(generation: number): Promise<SaveOutcome> {
    while (this.task && generation === this.generation) {
      if (this.state.phase === 'conflict') return 'conflict'
      let current: TaskContent
      try { current = this.options.getContent() } catch (error) { this.localFailure(error); return 'failed' }
      const finger = contentFingerprint(current)
      if (!this.pending) {
        if (finger === this.confirmedFingerprint) {
          this.dirtySince = null
          if (this.state.phase !== 'saved') {
            this.state = { ...this.state, phase: 'saved', error: '', errorUnknown: false, savedAction: 'saved' }; this.emit()
          }
          return 'saved'
        }
        if (this.state.confirmedRevision === null) return 'failed'
        try { this.pending = this.pendingFrom(this.state.confirmedRevision, current, this.intent.source ?? 'web-edit', this.intent.changeSummary) }
        catch (error) { this.localFailure(error); return 'failed' }
      } else if (finger === this.confirmedFingerprint && this.pending.expectedRevision === this.state.confirmedRevision &&
          !this.pending.unknown && this.state.phase !== 'error') {
        this.pending = null; continue
      }
      const operation = this.pending
      if (!this.task.resourceVersion || !this.task.resourceVersion.trim()) {
        this.localFailure(new Error('平台任务缺少真实资源版本，无法确认保存，请重新打开任务。'))
        return 'failed'
      }
      this.state = { ...this.state, phase: 'saving', error: '', errorUnknown: false, conflict: undefined }
      this.emit()
      let detail: TaskDetail
      try {
        detail = await this.save(this.task.id, {
          expectedRevision: operation.expectedRevision, operationId: operation.operationId, content: operation.content,
          source: operation.source, changeSummary: operation.changeSummary, resourceVersion: this.task.resourceVersion,
        })
        if (generation !== this.generation) return 'stale'
        if (!detail || typeof detail.id !== 'string' || !Number.isInteger(detail.currentRevision)) {
          throw new TypeError('任务保存回执缺少版本号')
        }
      } catch (error) {
        if (generation !== this.generation) return 'stale'
        operation.unknown = !(error instanceof ApiError) || error.status >= 500 || error instanceof TypeError
        if (isTaskArchivedError(error)) { this.task = { ...this.task, status: 'archived' }; this.options.onArchived?.() }
        const conflict = conflictFrom(error)
        if (!conflict) {
          this.state = { ...this.state, phase: 'error', error: errorMessage(error), errorUnknown: operation.unknown }
          this.emit(); return 'failed'
        }
        this.pending = null
        this.state = { ...this.state, phase: 'conflict', error: '', errorUnknown: false,
          conflict: { ...conflict, expectedRevision: operation.expectedRevision,
            localSummary: describeContentChanges(this.confirmedContent ?? operation.content, current) } }
        this.emit(); return 'conflict'
      }
      const receiptRevision = Number.isInteger(detail.receiptRevision) ? detail.receiptRevision! : detail.currentRevision
      this.task = { ...this.task, ...detail, currentRevision: receiptRevision, receiptRevision: undefined }
      this.confirmedContent = operation.content
      this.confirmedFingerprint = operation.fingerprint
      this.dirtySince = null; this.pending = null
      this.state = { ...this.state, phase: 'saved', confirmedRevision: receiptRevision,
        ...(detail.updatedAt ? { confirmedUpdatedAt: detail.updatedAt } : {}),
        savedAction: 'saved', error: '', errorUnknown: false, conflict: undefined }
      this.options.onSaved?.({ ...detail, currentRevision: receiptRevision })
      if (detail.currentRevision > receiptRevision) {
        this.state = { ...this.state, phase: 'conflict', conflict: { expectedRevision: receiptRevision, serverRevision: detail.currentRevision,
          ...(detail.updatedAt ? { serverUpdatedAt: detail.updatedAt } : {}), localSummary: describeContentChanges(operation.content, operation.content) } }
        this.emit(); return 'conflict'
      }
      let latestFingerprint: string
      try { latestFingerprint = contentFingerprint(this.options.getContent()) }
      catch (error) { this.localFailure(error); return 'failed' }
      if (latestFingerprint === this.confirmedFingerprint) { this.emit(); return 'saved' }
      this.state = { ...this.state, phase: 'dirty' }; this.emit(); this.intent = {}
    }
    return 'stale'
  }
  /** 用户明确选择保留本页时，基于冲突回执中的服务器最新修订另存新版本；服务器再次前移仍返回冲突。 */
  async saveOverConflict(): Promise<SaveOutcome> {
    if (!this.task || this.state.phase !== 'conflict' || !this.state.conflict) return 'failed'
    if (this.inFlight) await this.inFlight
    const afterWait = this.snapshot()
    if (afterWait.phase !== 'conflict' || !afterWait.conflict) return afterWait.phase === 'saved' ? 'saved' : 'failed'
    const generation = this.generation
    let latest: TaskContent
    try { latest = this.options.getContent() } catch (error) { this.localFailure(error); return 'failed' }
    const serverRevision = this.state.conflict.serverRevision
    try {
      this.pending = this.pendingFrom(serverRevision, latest, 'web-conflict-keep-local',
        '基于平台第' + serverRevision + '版保留本页修改：' + describeContentChanges(this.confirmedContent ?? latest, latest).text)
    } catch (error) { this.localFailure(error); return 'failed' }
    this.state = { ...this.state, phase: 'dirty', error: '', errorUnknown: false, conflict: undefined }
    this.emit()
    const work = this.run(generation)
    this.inFlight = work
    try { return await work } finally { if (this.inFlight === work) this.inFlight = null }
  }
  dispose() { this.reset(); this.task = null }
}
