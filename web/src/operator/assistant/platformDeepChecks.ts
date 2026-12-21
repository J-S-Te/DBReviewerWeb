import { ApiError, api, isAbort, params } from '../../lib/api.ts'
import { CheckBlockedError, type PlatformCheckTarget } from './platformChecks.ts'
import type { Guide } from './fields.ts'
import { quotaExceededMessage } from './platformQuotas.ts'
import { isTaskArchivedError, taskArchivedMessage } from './platformArchive.ts'

const ROOT = '/api' as const
const TASKS = '/operator/filing-assistant/tasks'
const SHA256 = /^[0-9a-f]{64}$/
const CONTROL = /[\u0000-\u001f\u007f]/
export const DEEP_CHECK_KIND = 'deep_check' as const
export const DEEP_CHECK_STATUSES = ['complete', 'partial'] as const
export const DEEP_CHECK_MAX = { gaps: 500, conclusions: 500, issues: 2000, evidence: 32 } as const
export const DEEP_CHECK_HISTORY_DEFAULT_LIMIT = 20
export const DEEP_CHECK_HISTORY_MAX_LIMIT = 100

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
/** 列表仅在明文历史归档提供计数；加密归档仅返回 status，缺失绝不当 0。 */
export type DeepCheckCoverageSummary = { status: DeepCheckStatus; reviewed?: number; unresolved?: number; gapCount?: number; limitationCount?: number }
/** 历史列表安全摘要：不含 taskId、结论/问题/证据/原因文本、摘要或任何通过状态。 */
export type TaskDeepCheckSummary = {
  checkId: string; kind: typeof DEEP_CHECK_KIND; revision: number; objectIndex: number; resourceVersion: string;
  status: DeepCheckStatus; coverage: DeepCheckCoverageSummary; createdAt: string;
}
export type TaskDeepCheckListPage = { items: TaskDeepCheckSummary[]; nextCursor?: string }
export type TaskDeepCheckListQuery = { limit?: number; cursor?: string }
export interface DeepCheckHistoryState {
  items: TaskDeepCheckSummary[]; nextCursor?: string; loading: boolean; loadingMore: boolean; loaded: boolean; error: string;
}
export type DeepCheckExpected = { taskId: string; revision?: number; objectIndex?: number; resourceVersion?: string; checkId?: string }
export type DeepCheckCompareInput = { baseCheckId: string; currentCheckId: string }
export type DeepCheckPersistedIssue = { issueId: string; base: DeepCheckIssue; current: DeepCheckIssue; messageChanged: boolean }
export type DeepCheckUncomparableReason = 'missing_issue_id' | 'duplicate_issue_id' | 'ambiguous_due_to_missing_issue_id'
export type DeepCheckUncomparableIssue = { side: 'base' | 'current'; reason: DeepCheckUncomparableReason; issueId: string; issue: DeepCheckIssue }
export type DeepCheckCompareCounts = { resolved: number; persisted: number; added: number; uncomparable: number }
export type DeepCheckCompareQualifiers = { resolvedMeaning: string; persistedMeaning: string; notPassProof: string; matchingRule: string }
/** 两份历史归档的只读集合差异；不是通过/验收证明，不写回，不由前端猜配或重算。 */
export type TaskDeepCheckCompare = {
  taskId: string; baseCheckId: string; currentCheckId: string; baseRevision: number; currentRevision: number;
  baseResourceVersion: string; currentResourceVersion: string; baseResultDigest: string; currentResultDigest: string;
  sameRevision: boolean; sameResourceVersion: boolean; sameObject: boolean; baseObjectIndex: number; currentObjectIndex: number;
  coverage: { base: DeepCheckCoverage; current: DeepCheckCoverage };
  issues: { resolved: DeepCheckIssue[]; persisted: DeepCheckPersistedIssue[]; added: DeepCheckIssue[]; uncomparable: DeepCheckUncomparableIssue[] };
  counts: DeepCheckCompareCounts; qualifiers: DeepCheckCompareQualifiers; limitations: string[];
}
export interface DeepCheckCompareState { phase: 'idle' | 'loading' | 'ready' | 'error'; busy: boolean; error: string; result?: TaskDeepCheckCompare }
export const DEEP_CHECK_COMPARE_UUID = /^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/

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
function issue(raw: unknown, allowEmptyId = false): DeepCheckIssue {
  const value = record(raw, '问题')
  noUnknown(value, ['issueId', 'ruleId', 'code', 'field', 'subject', 'place', 'kind', 'status', 'message', 'source', 'expected', 'actual', 'wrong', 'correct', 'evidence'], '问题')
  const item: DeepCheckIssue = { issueId: required(value.issueId, '问题编号', allowEmptyId), kind: required(value.kind, '问题种类'),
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
    coverage, conclusions: value.conclusions.map(conclusion), issues: value.issues.map(item => issue(item)), createdAt }
}

export async function requestTaskDeepCheck(taskId: string, input: TaskDeepCheckInput, signal?: AbortSignal) {
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/deep-checks', { method: 'POST', apiRoot: ROOT, body: input, signal })
}
export async function getTaskDeepCheck(taskId: string, checkId: string, signal?: AbortSignal) {
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/deep-checks/' + encodeURIComponent(checkId), { apiRoot: ROOT, signal })
}
/** 显式只读比较两份历史归档；严格仅规范化后的两个检查ID，无 query/幂等号/客户端问题列表。 */
export async function requestTaskDeepCheckCompare(taskId: string, input: DeepCheckCompareInput, signal?: AbortSignal) {
  const checked = normalizeDeepCheckCompareInput(input)
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/deep-checks/compare', { method: 'POST', apiRoot: ROOT, body: checked, signal })
}
/**
 * 用途 生成历史深度自查列表的合法分页查询；只支持 limit/cursor，拒绝额外筛选或畸形游标。
 * 参数 input 为可选每页 1..100 与上一页原样 nextCursor。返回值查询串，未发送请求前校验。
 */
export function deepCheckListQuery(input: TaskDeepCheckListQuery = {}) {
  if (input === null || typeof input !== 'object' || Array.isArray(input)) throw new DeepCheckContractError('历史自查分页参数无效，未发送请求。')
  if (Object.keys(input).some(key => key !== 'limit' && key !== 'cursor')) throw new DeepCheckContractError('历史自查只支持 limit 与 cursor 分页参数，未发送请求。')
  if (input.limit !== undefined && (!Number.isInteger(input.limit) || input.limit < 1 || input.limit > DEEP_CHECK_HISTORY_MAX_LIMIT)) throw new DeepCheckContractError('历史自查每页数量必须是 1 到 100 的整数，未发送请求。')
  if (input.cursor !== undefined && (typeof input.cursor !== 'string' || !input.cursor || input.cursor.length > 4096 || /[\x00-\x20\x7f]/.test(input.cursor))) throw new DeepCheckContractError('历史自查分页游标必须完整来自上一页 nextCursor，未发送请求。')
  return params({ limit: input.limit, cursor: input.cursor })
}
export async function listTaskDeepChecks(taskId: string, input: TaskDeepCheckListQuery = {}, signal?: AbortSignal) {
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/deep-checks' + deepCheckListQuery(input), { apiRoot: ROOT, signal })
}
/** 严格校验历史摘要；taskId 不返回但列表按当前任务上下文接收。缺失的覆盖计数保留 undefined，绝不补0。 */
export function validateTaskDeepCheckSummary(raw: unknown): TaskDeepCheckSummary {
  const value = record(raw, '历史摘要')
  noUnknown(value, ['checkId', 'kind', 'revision', 'objectIndex', 'resourceVersion', 'status', 'coverage', 'createdAt'], '历史摘要')
  const checkId = required(value.checkId, '历史检查编号'); if (checkId.length > 128 || CONTROL.test(checkId)) fail('历史检查编号')
  if (value.kind !== DEEP_CHECK_KIND) fail('历史摘要类型')
  const revision = count(value.revision, '历史任务修订'); if (revision <= 0) fail('历史任务修订')
  const objectIndex = count(value.objectIndex, '历史对象序号'), resourceVersion = required(value.resourceVersion, '历史资源版本')
  const createdAt = required(value.createdAt, '历史检查时间'); if (!Number.isFinite(Date.parse(createdAt))) fail('历史检查时间')
  if (value.status !== 'complete' && value.status !== 'partial') fail('历史执行状态')
  const status: DeepCheckStatus = value.status
  const cov = record(value.coverage, '历史覆盖摘要')
  noUnknown(cov, ['status', 'reviewed', 'unresolved', 'gapCount', 'limitationCount'], '历史覆盖摘要')
  if (cov.status !== status) fail('历史覆盖状态与执行状态')
  const coverage: DeepCheckCoverageSummary = { status }
  for (const key of ['reviewed', 'unresolved', 'gapCount', 'limitationCount'] as const) {
    const read = optionalInt(cov[key], '历史覆盖 ' + key); if (read !== undefined) coverage[key] = read
  }
  if (coverage.reviewed !== undefined && coverage.unresolved !== undefined && coverage.unresolved > coverage.reviewed) fail('历史未解决数量')
  if (status === 'complete' && ((coverage.gapCount ?? 0) > 0 || (coverage.limitationCount ?? 0) > 0)) fail('完整历史状态与缺口计数')
  return { checkId, kind: DEEP_CHECK_KIND, revision, objectIndex, resourceVersion, status, coverage, createdAt }
}
/** 严格校验分页顶层、稳定降序与重复；错任务/畸形游标/未知字段均整体拒绝并清空旧列表。 */
export function validateTaskDeepCheckListPage(raw: unknown): TaskDeepCheckListPage {
  const value = record(raw, '历史列表')
  noUnknown(value, ['items', 'nextCursor'], '历史列表')
  if (!Array.isArray(value.items)) fail('历史列表项')
  const items = value.items.map(validateTaskDeepCheckSummary), ids = new Set<string>()
  for (let index = 0; index < items.length; index++) {
    const item = items[index]!
    if (ids.has(item.checkId)) throw new DeepCheckContractError('历史自查列表出现重复记录，未采用该列表。')
    ids.add(item.checkId)
    const previous = items[index - 1]
    if (previous) {
      const left = Date.parse(previous.createdAt), right = Date.parse(item.createdAt)
      if (left < right || (left === right && previous.checkId <= item.checkId)) throw new DeepCheckContractError('历史自查列表顺序不符合稳定降序，未采用该列表。')
    }
  }
  if (value.nextCursor !== undefined && (typeof value.nextCursor !== 'string' || !value.nextCursor || value.nextCursor.length > 4096 || /[\x00-\x20\x7f]/.test(value.nextCursor))) throw new DeepCheckContractError('历史自查列表分页游标无效，未采用该列表。')
  return { items, ...(value.nextCursor !== undefined ? { nextCursor: value.nextCursor as string } : {}) }
}
/** 列表读取错误：失败清空列表并明确重试，不把存储/加密可用性、权限或协议错误说成通过。 */
export function deepCheckHistoryErrorMessage(error: unknown, action = '加载历史自查') {
  if (error instanceof DeepCheckContractError) return error.message
  if (error instanceof ApiError) {
    if (error.code === 'authentication_required' || error.status === 401) return '登录状态已失效，未完成' + action + '。请重新登录后再试；未取得可信列表，不显示为通过。'
    if (error.code === 'permission_denied' || error.status === 403) return '当前账号无权访问该任务的历史深度自查列表，未完成' + action + '。'
    if (error.code === 'invalid_input' || error.status === 400) return '平台拒绝了历史自查分页请求（参数或游标无效），未完成' + action + '，未采用任何不可信内容。请清空分页后重试。'
    if (error.code === 'not_found' || error.status === 404) return '任务或历史深度自查不存在、已失效或不属于当前账号单位，未完成' + action + '；不会泄露数量。'
    if (error.code === 'storage_unavailable' || error.status === 503) return '平台历史自查存储或加密归档暂不可用，未完成' + action + '。请稍后重试；未取得列表，不等于没有自查或已经通过。'
    if (error.status >= 500) return '平台暂时无法提供历史深度自查，未完成' + action + '。请稍后重试，本次不显示为通过或已修正。'
    return action + '未完成：' + (error.message || '平台拒绝了本次请求') + '。'
  }
  if (error instanceof TypeError) return '无法连接平台，未完成' + action + '。请检查网络后重试；没有采用旧任务或其他任务的历史内容。'
  return error instanceof Error && error.message ? error.message : action + '未完成，请重试。'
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

/** 输入严格仅两ID、合法UUID、规范化后不相同；绝不接受额外字段、同一条两次或客户端配对提示。 */
export function normalizeDeepCheckCompareInput(raw: DeepCheckCompareInput): DeepCheckCompareInput {
  if (!isRecord(raw) || Object.keys(raw).some(key => key !== 'baseCheckId' && key !== 'currentCheckId')) throw new DeepCheckContractError('深度自查对比请求格式无效（仅接受 baseCheckId 与 currentCheckId），未发送请求。')
  if (typeof raw.baseCheckId !== 'string' || !DEEP_CHECK_COMPARE_UUID.test(raw.baseCheckId) || typeof raw.currentCheckId !== 'string' || !DEEP_CHECK_COMPARE_UUID.test(raw.currentCheckId)) throw new DeepCheckContractError('深度自查对比必须选择两条合法UUID的历史归档，未发送请求。')
  const baseCheckId = raw.baseCheckId.toLowerCase(), currentCheckId = raw.currentCheckId.toLowerCase()
  if (baseCheckId === currentCheckId) throw new DeepCheckContractError('不能将同一条历史深度自查选为基准和当前两次；请选择两条不同归档。')
  return { baseCheckId, currentCheckId }
}
function compareCoverage(raw: unknown, label: string): DeepCheckCoverage {
  const value = record(raw, label)
  noUnknown(value, ['status', 'gaps', 'limitations', 'reviewed', 'unresolved', 'materialNotice'], label)
  if (value.status !== 'complete' && value.status !== 'partial') fail(label + '执行状态')
  const status: DeepCheckStatus = value.status
  if (!Array.isArray(value.gaps) || value.gaps.length > DEEP_CHECK_MAX.gaps) fail(label + '缺口列表')
  const gaps = value.gaps.map(gap), limitations = stringList(value.limitations, label + '质量限制')
  const reviewed = count(value.reviewed, label + '已查数量'), unresolved = count(value.unresolved, label + '未解决数量')
  if (unresolved > reviewed) fail(label + '未解决数量')
  if (status === 'complete' && (gaps.length > 0 || limitations.length > 0)) fail(label + '完整覆盖状态与缺口')
  const materialNotice = optional(value.materialNotice, label + '材料提示')
  return { status, gaps, limitations, reviewed, unresolved, ...(materialNotice !== undefined ? { materialNotice } : {}) }
}
/**
 * 用途 严格校验只读历史对比回执：exact顶层19字段、两检查身份/摘要/修订/对象/资源、same*一致性、两侧完整覆盖、四组原issue/配对标志、counts与固定限定语。
 * 参数 raw 为平台响应，expected.taskId 与规范化 base/current ID。返回值规范化对比；不重算分组、不猜配、不接受任何别名/通过结论字段。
 */
export function validateTaskDeepCheckCompare(raw: unknown, expected: { taskId: string } & DeepCheckCompareInput): TaskDeepCheckCompare {
  const expectedInput = normalizeDeepCheckCompareInput({ baseCheckId: expected.baseCheckId, currentCheckId: expected.currentCheckId })
  const value = record(raw, '历史对比回执')
  const keys = ['taskId', 'baseCheckId', 'currentCheckId', 'baseRevision', 'currentRevision', 'baseResourceVersion', 'currentResourceVersion', 'baseResultDigest', 'currentResultDigest', 'sameRevision', 'sameResourceVersion', 'sameObject', 'baseObjectIndex', 'currentObjectIndex', 'coverage', 'issues', 'counts', 'qualifiers', 'limitations']
  noUnknown(value, keys, '历史对比回执'); if (Object.keys(value).length !== keys.length) fail('历史对比回执（字段不完整）')
  if (value.taskId !== expected.taskId) throw new DeepCheckContractError('深度自查历史对比属于其他任务，未采用。')
  const baseCheckId = required(value.baseCheckId, '对比基准检查编号'), currentCheckId = required(value.currentCheckId, '对比当前检查编号')
  if (baseCheckId !== expectedInput.baseCheckId || currentCheckId !== expectedInput.currentCheckId) throw new DeepCheckContractError('深度自查历史对比回执的检查编号或顺序与请求不一致，未采用。')
  const baseRevision = count(value.baseRevision, '基准修订'), currentRevision = count(value.currentRevision, '当前修订')
  if (baseRevision <= 0 || currentRevision <= 0) fail('对比修订')
  const baseObjectIndex = count(value.baseObjectIndex, '基准对象序号'), currentObjectIndex = count(value.currentObjectIndex, '当前对象序号')
  const baseResourceVersion = required(value.baseResourceVersion, '基准资源版本'), currentResourceVersion = required(value.currentResourceVersion, '当前资源版本')
  const baseResultDigest = digest(value.baseResultDigest, '基准结果摘要'), currentResultDigest = digest(value.currentResultDigest, '当前结果摘要')
  for (const key of ['sameRevision', 'sameResourceVersion', 'sameObject'] as const) if (typeof value[key] !== 'boolean') fail('限定标记 ' + key)
  const sameRevision = value.sameRevision as boolean, sameResourceVersion = value.sameResourceVersion as boolean, sameObject = value.sameObject as boolean
  if (sameRevision !== (baseRevision === currentRevision) || sameResourceVersion !== (baseResourceVersion === currentResourceVersion) || sameObject !== (baseObjectIndex === currentObjectIndex)) fail('same* 限定与两侧元数据不一致')
  const cov = record(value.coverage, '覆盖对比'); noUnknown(cov, ['base', 'current'], '覆盖对比'); if (Object.keys(cov).length !== 2) fail('覆盖对比字段不完整')
  const coverage = { base: compareCoverage(cov.base, '基准覆盖'), current: compareCoverage(cov.current, '当前覆盖') }
  const groups = record(value.issues, '问题分组'); noUnknown(groups, ['resolved', 'persisted', 'added', 'uncomparable'], '问题分组'); if (Object.keys(groups).length !== 4) fail('问题分组字段不完整')
  for (const key of ['resolved', 'persisted', 'added', 'uncomparable'] as const) if (!Array.isArray(groups[key])) fail('问题分组 ' + key)
  const resolvedRaw = groups.resolved as unknown[], persistedRaw = groups.persisted as unknown[], addedRaw = groups.added as unknown[], uncomparableRaw = groups.uncomparable as unknown[]
  if (resolvedRaw.length > DEEP_CHECK_MAX.issues || persistedRaw.length > DEEP_CHECK_MAX.issues || addedRaw.length > DEEP_CHECK_MAX.issues || uncomparableRaw.length > DEEP_CHECK_MAX.issues * 2) fail('问题分组数量')
  const resolved = resolvedRaw.map(item => issue(item)), added = addedRaw.map(item => issue(item))
  const persisted: DeepCheckPersistedIssue[] = persistedRaw.map(item => {
    const pair = record(item, '仍存在问题配对'); noUnknown(pair, ['issueId', 'base', 'current', 'messageChanged'], '仍存在问题配对'); if (Object.keys(pair).length !== 4) fail('仍存在问题配对字段不完整')
    const issueId = required(pair.issueId, '配对问题编号'), base = issue(pair.base), current = issue(pair.current)
    if (base.issueId !== issueId || current.issueId !== issueId) fail('配对问题编号与两侧原始问题不一致')
    if (typeof pair.messageChanged !== 'boolean' || pair.messageChanged !== (base.message !== current.message)) fail('messageChanged 与两侧 message 原文不一致')
    return { issueId, base, current, messageChanged: pair.messageChanged }
  })
  const uncomparable: DeepCheckUncomparableIssue[] = uncomparableRaw.map(item => {
    const entry = record(item, '无法配对项'); noUnknown(entry, ['side', 'reason', 'issueId', 'issue'], '无法配对项'); if (Object.keys(entry).length !== 4) fail('无法配对项字段不完整')
    if (entry.side !== 'base' && entry.side !== 'current') fail('无法配对项 side')
    if (entry.reason !== 'missing_issue_id' && entry.reason !== 'duplicate_issue_id' && entry.reason !== 'ambiguous_due_to_missing_issue_id') fail('无法配对项 reason')
    if (typeof entry.issueId !== 'string') fail('无法配对项 issueId')
    const original = issue(entry.issue, true)
    if (entry.reason === 'missing_issue_id') { if (entry.issueId !== '' || original.issueId.trim() !== '') fail('缺失编号项的 issueId') }
    else if (!entry.issueId.trim() || original.issueId !== entry.issueId) fail('无法配对项 issueId 与原始问题不一致')
    return { side: entry.side as 'base' | 'current', reason: entry.reason as DeepCheckUncomparableReason, issueId: entry.issueId as string, issue: original }
  })
  const countsRaw = record(value.counts, '对比计数'); const countKeys = ['resolved', 'persisted', 'added', 'uncomparable'] as const; noUnknown(countsRaw, [...countKeys], '对比计数'); if (Object.keys(countsRaw).length !== 4) fail('对比计数字段不完整')
  const counts: DeepCheckCompareCounts = { resolved: count(countsRaw.resolved, 'resolved数量'), persisted: count(countsRaw.persisted, 'persisted数量'), added: count(countsRaw.added, 'added数量'), uncomparable: count(countsRaw.uncomparable, 'uncomparable数量') }
  if (counts.resolved !== resolved.length || counts.persisted !== persisted.length || counts.added !== added.length || counts.uncomparable !== uncomparable.length) fail('对比计数与问题分组不一致')
  const q = record(value.qualifiers, '对比限定语'); noUnknown(q, ['resolvedMeaning', 'persistedMeaning', 'notPassProof', 'matchingRule'], '对比限定语'); if (Object.keys(q).length !== 4) fail('对比限定语字段不完整')
  const qualifiers: DeepCheckCompareQualifiers = { resolvedMeaning: required(q.resolvedMeaning, 'resolved限定语'), persistedMeaning: required(q.persistedMeaning, 'persisted限定语'), notPassProof: required(q.notPassProof, '非通过证明限定语'), matchingRule: required(q.matchingRule, '配对规则限定语') }
  const limitations = stringList(value.limitations, '对比限制')
  return { taskId: expected.taskId, baseCheckId, currentCheckId, baseRevision, currentRevision, baseResourceVersion, currentResourceVersion, baseResultDigest, currentResultDigest, sameRevision, sameResourceVersion, sameObject, baseObjectIndex, currentObjectIndex, coverage, issues: { resolved, persisted, added, uncomparable }, counts, qualifiers, limitations }
}
/** 对比错误：权限/任务或任一归档不存在/存储或解密不可用/协议畸形均不返回部分对比，也不改写历史列表。 */
export function deepCheckCompareErrorMessage(error: unknown) {
  if (error instanceof DeepCheckContractError) return error.message + ' 本次未采用对比结果，也未改动历史归档或当前候选。'
  if (error instanceof ApiError) {
    if (error.code === 'invalid_input' || error.status === 400) return '平台未接受深度自查历史对比请求（检查编号缺失、非法、选到同一条或请求含额外字段），未执行对比、未取得结果。请从历史列表重新选择两条不同归档。'
    if (error.code === 'authentication_required' || error.status === 401) return '登录状态已失效，未取得深度自查历史对比结果；请重新登录后再试，已有历史归档仍保留。'
    if (error.code === 'permission_denied' || error.status === 403) return '当前账号无权对该任务执行深度自查历史对比，未取得结果；不显示为没有差异或已修正。'
    if (error.code === 'not_found' || error.status === 404) return '任务或任一深度自查归档不存在、已失效，或不属于当前任务/账号单位；平台不披露具体哪条不存在，本次未取得对比。历史列表保留，请刷新核对后重试。'
    if (error.code === 'storage_unavailable' || error.status === 503) return '平台存储或任一历史归档解密暂不可用，本次未取得完整对比、未采用部分结果；保留原历史列表并清除旧对比。请稍后手动重试，不把不可用当作没有遗留问题或已修正。'
    if (error.status === 429) return '平台服务正忙，未取得深度自查历史对比，也未采用部分结果；请稍后手动重试，不把繁忙当没有差异或已通过。'
    if (error.status >= 500) return '平台暂时无法读取或比较两份历史归档，本次未取得完整对比、未采用部分结果；请稍后手动重试，不显示为通过或已修正。'
    return '深度自查历史对比未完成：' + (error.message || '平台拒绝了本次请求') + '。未采用不完整结果，也不改写任何归档或当前候选。'
  }
  if (error instanceof TypeError || error instanceof SyntaxError) return '无法连接平台或未取得完整对比回执，本次未取得可信结果；未采用部分结果，也不把网络失败当作没有差异。请稍后手动重试。'
  return error instanceof Error && error.message ? error.message : '深度自查历史对比未完成，请稍后重试。'
}
export interface DeepCheckCompareOptions { taskId: () => string | null; compare?: typeof requestTaskDeepCheckCompare; onState?: (state: DeepCheckCompareState) => void }
function initialCompareState(): DeepCheckCompareState { return { phase: 'idle', busy: false, error: '' } }
/**
 * 用途 管理显式只读历史对比：校验输入→POST 两检查ID→严格校验回执；不加载当前候选、不调用保存/模型。
 * 参数 options 提供当前任务与可替换端点/观察器。失败清空结果与 loading，手动重试由用户再次触发。
 */
export class DeepCheckCompareController {
  private state: DeepCheckCompareState = initialCompareState()
  private readonly options: DeepCheckCompareOptions
  private readonly compareApi: typeof requestTaskDeepCheckCompare
  private controller?: AbortController
  private disposed = false
  constructor(options: DeepCheckCompareOptions) { this.options = options; this.compareApi = options.compare ?? requestTaskDeepCheckCompare; this.emit() }
  private emit() { this.options.onState?.({ ...this.state, ...(this.state.result ? { result: structuredClone(this.state.result) } : {}) }) }
  private update(next: Partial<DeepCheckCompareState>) { this.state = { ...this.state, ...next }; this.emit() }
  snapshot() { return this.state }
  attachTask() { this.controller?.abort(); this.controller = undefined; this.state = initialCompareState(); this.emit() }
  async compare(baseCheckId: string, currentCheckId: string): Promise<TaskDeepCheckCompare | null> {
    if (this.disposed || this.state.busy) return null
    let input: DeepCheckCompareInput
    try { input = normalizeDeepCheckCompareInput({ baseCheckId, currentCheckId }) } catch (error) { this.update({ phase: 'error', busy: false, error: deepCheckCompareErrorMessage(error), result: undefined }); return null }
    const taskId = this.options.taskId(); if (!taskId) { this.update({ phase: 'error', busy: false, error: '当前没有平台任务，不能对比历史深度自查。', result: undefined }); return null }
    this.controller?.abort(); const controller = new AbortController(); this.controller = controller
    this.update({ phase: 'loading', busy: true, error: '', result: undefined })
    try {
      const raw = await this.compareApi(taskId, input, controller.signal)
      if (this.disposed || controller.signal.aborted) return null
      const result = validateTaskDeepCheckCompare(raw, { taskId, ...input })
      this.update({ phase: 'ready', busy: false, error: '', result }); return result
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return null
      this.update({ phase: 'error', busy: false, error: deepCheckCompareErrorMessage(error), result: undefined }); return null
    }
  }
  dispose() { this.disposed = true; this.controller?.abort() }
}

export type DeepCheckFailureKind = 'blocked' | 'conflict' | 'archived' | 'resource_version' | 'quota' | 'invalid' | 'failed' | 'timeout' | 'unavailable'
export type DeepCheckPhase = 'idle' | 'preparing' | 'running' | 'ready' | 'error' | 'blocked' | 'canceled'
export interface PlatformDeepCheckState {
  phase: DeepCheckPhase; busy: boolean; error: string; failureKind?: DeepCheckFailureKind;
  result?: TaskDeepCheckRecord; origin?: 'live' | 'archive' | 'job'; checkedDraftFingerprint?: string;
  history: DeepCheckHistoryState;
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
    if (isTaskArchivedError(error)) return { kind: 'archived', phase: 'error', message: taskArchivedMessage('本次深度自查') + ' 旧自查归档仍只读保留，不显示为通过、已修正或风险已清除。' }
    if (error.code === 'resource_version_mismatch') return { kind: 'resource_version', phase: 'error', message: '任务资源版本已变化，本次深度自查未完成，也未取得可信结论；旧自查结果仍属于旧资源版本，不会重标为当前结果或通过。请到「平台任务」面板点击「刷新任务资源版本」，重新读取最新任务后再手动自查。' }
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
  taskId?: () => string | null
  prepare: () => Promise<PlatformCheckTarget>
  onState?: (state: PlatformDeepCheckState) => void
  runCheck?: typeof requestTaskDeepCheck
  getCheck?: typeof getTaskDeepCheck
  listChecks?: typeof listTaskDeepChecks
}
function initialDeepCheckState(): PlatformDeepCheckState { return { phase: 'idle', busy: false, error: '',
  history: { items: [], loading: false, loadingMore: false, loaded: false, error: '' } } }
/**
 * 用途 管理只读深度自查的一次 POST、取消、失败分类及已存档 GET；绝不写入草稿/正式案件，不改变任务修订或风险。
 * 参数 options 提供现有可信保存闸门与可替换 API；返回值控制器。
 */
export class PlatformDeepCheckController {
  private state: PlatformDeepCheckState = initialDeepCheckState()
  private readonly options: PlatformDeepCheckOptions
  private readonly runApi: typeof requestTaskDeepCheck
  private readonly getApi: typeof getTaskDeepCheck
  private readonly listApi: typeof listTaskDeepChecks
  private controller?: AbortController
  private historyController?: AbortController
  private disposed = false
  constructor(options: PlatformDeepCheckOptions) {
    this.options = options; this.runApi = options.runCheck ?? requestTaskDeepCheck; this.getApi = options.getCheck ?? getTaskDeepCheck;
    this.listApi = options.listChecks ?? listTaskDeepChecks; this.emit()
  }
  private emit() { this.options.onState?.({ ...this.state, ...(this.state.result ? { result: structuredClone(this.state.result) } : {}),
    history: { ...this.state.history, items: this.state.history.items.map(item => ({ ...item, coverage: { ...item.coverage } })) } }) }
  private update(next: Partial<PlatformDeepCheckState>) { this.state = { ...this.state, ...next }; this.emit() }
  private abort() { this.controller?.abort(); this.controller = new AbortController(); return this.controller }
  attachTask() { this.historyController?.abort(); this.historyController = undefined; this.abort(); this.update(initialDeepCheckState()) }
  private clearHistory(error = '') {
    this.update({ history: { items: [], loading: false, loadingMore: false, loaded: false, error } })
  }
  private rememberResult(result: TaskDeepCheckRecord) {
    if (!this.state.history.loaded) return
    const summary: TaskDeepCheckSummary = { checkId: result.checkId, kind: result.kind, revision: result.revision, objectIndex: result.objectIndex,
      resourceVersion: result.resourceVersion, status: result.status, coverage: { status: result.coverage.status, reviewed: result.coverage.reviewed,
        unresolved: result.coverage.unresolved, gapCount: result.coverage.gaps.length, limitationCount: result.coverage.limitations.length }, createdAt: result.createdAt }
    const items = [summary, ...this.state.history.items.filter(item => item.checkId !== summary.checkId)]
      .sort((left, right) => Date.parse(right.createdAt) - Date.parse(left.createdAt) || (left.checkId < right.checkId ? 1 : left.checkId > right.checkId ? -1 : 0))
    this.state = { ...this.state, history: { ...this.state.history, items } }
  }
  /**
   * 用途 从平台查询当前任务全部历史深度自查摘要，不依赖本机最近编号；失败清空列表并可显式重试。
   * 参数 refresh 为真时同时清空当前已加载候选结果（手动刷新/上下文变化）；初始挂载时 attachTask 已清候选。
   * 返回值 请求完成；摘要无计数不补0，不调用详情解密、写操作或模型。
   */
  async loadHistory(refresh = false, preserveItems = false): Promise<void> {
    if (this.disposed) return
    const taskId = this.options.taskId?.() ?? undefined
    this.historyController?.abort()
    if (!taskId) { this.historyController = undefined; this.state = { ...this.state, history: { items: [], loading: false, loadingMore: false, loaded: false, error: '' },
        ...(refresh ? { result: undefined, origin: undefined, checkedDraftFingerprint: undefined } : {}) }; this.emit(); return }
    const controller = new AbortController(); this.historyController = controller
    const keepLoadedItems = preserveItems && !refresh && this.state.history.loaded && !this.state.history.loading && !this.state.history.loadingMore
    this.state = { ...this.state, ...(refresh ? { result: undefined, origin: undefined, checkedDraftFingerprint: undefined, error: '', failureKind: undefined, phase: 'idle' as const, busy: false } : {}),
      history: keepLoadedItems ? { ...this.state.history, loading: true, loadingMore: false, error: '' } : { items: [], loading: true, loadingMore: false, loaded: false, error: '' } }
    this.emit()
    try {
      const raw = await this.listApi(taskId, {}, controller.signal)
      if (this.disposed || controller.signal.aborted || this.historyController !== controller) return
      const page = validateTaskDeepCheckListPage(raw)
      this.update({ history: { items: page.items, ...(page.nextCursor ? { nextCursor: page.nextCursor } : {}), loading: false, loadingMore: false, loaded: true, error: '' } })
    } catch (error) {
      if (this.disposed || controller.signal.aborted || this.historyController !== controller || isAbort(error)) return
      this.clearHistory(deepCheckHistoryErrorMessage(error))
    } finally { if (this.historyController === controller) this.historyController = undefined }
  }
  async refreshHistory(): Promise<void> { if (this.disposed || this.state.busy) return; await this.loadHistory(true) }
  /** 只用上一页完整 nextCursor 追加；跨页重复或乱序整体拒绝并清空列表，不混入旧任务内容。 */
  async loadMoreHistory(): Promise<void> {
    if (this.disposed) return
    const taskId = this.options.taskId?.() ?? undefined
    const existing = this.state.history
    if (!taskId || existing.loading || existing.loadingMore || !existing.loaded || !existing.nextCursor) return
    const controller = new AbortController(); this.historyController = controller
    this.update({ history: { ...existing, items: existing.items.map(item => ({ ...item, coverage: { ...item.coverage } })), loadingMore: true, error: '' } })
    try {
      const raw = await this.listApi(taskId, { cursor: existing.nextCursor }, controller.signal)
      if (this.disposed || controller.signal.aborted || this.historyController !== controller) return
      const page = validateTaskDeepCheckListPage(raw)
      if (page.items.some(item => existing.items.some(old => old.checkId === item.checkId))) throw new DeepCheckContractError('历史自查分页出现重复记录，未采用新一页。')
      if (existing.items.length && page.items.length) {
        const previous = existing.items[existing.items.length - 1]!, next = page.items[0]!
        const left = Date.parse(previous.createdAt), right = Date.parse(next.createdAt)
        if (left < right || (left === right && previous.checkId <= next.checkId)) throw new DeepCheckContractError('历史自查跨页顺序不符合稳定降序，未采用新一页。')
      }
      this.update({ history: { items: [...existing.items, ...page.items], ...(page.nextCursor ? { nextCursor: page.nextCursor } : {}), loading: false, loadingMore: false, loaded: true, error: '' } })
    } catch (error) {
      if (this.disposed || controller.signal.aborted || this.historyController !== controller || isAbort(error)) return
      this.clearHistory(deepCheckHistoryErrorMessage(error, '加载更多历史自查'))
    } finally { if (this.historyController === controller) this.historyController = undefined }
  }
  /** 提交前只经既有保存闸门；成功才 POST。运行中取消仅停止等待，不声称服务器未处理。 */
  async runCheck(draftFingerprint: string): Promise<boolean> {
    if (this.disposed || this.state.busy) return false
    const controller = this.abort()
    this.update({ phase: 'preparing', busy: true, error: '', result: undefined, origin: undefined, checkedDraftFingerprint: undefined, failureKind: undefined })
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
      this.rememberResult(result)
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
    this.update({ phase: 'preparing', busy: true, error: '', result: undefined, origin: undefined, checkedDraftFingerprint: undefined, failureKind: undefined })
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
  /**
   * 用途 异步作业成功（job.checkId）后 GET 原归档详情并作为作业结果展示；不把 queued/running/202 当结果，不写回草稿。
   * 参数 taskId/checkId 来自已校验的 succeeded job；draftFingerprint 为提交时草稿指纹（跨页恢复未知时省略，不伪造旧稿判断）。
   * 返回值详情读取/校验成功为 true；失败归现有深查错误且不保留旧结果为本次成功。
   */
  async loadCompletedJob(taskId: string, checkId: string, draftFingerprint?: string): Promise<boolean> {
    if (this.disposed || !taskId || !checkId) return false
    const controller = this.abort()
    this.update({ phase: 'preparing', busy: true, error: '', result: undefined, origin: undefined, checkedDraftFingerprint: undefined, failureKind: undefined })
    try {
      const raw = await this.getApi(taskId, checkId, controller.signal)
      if (this.disposed || controller.signal.aborted) return false
      const result = validateTaskDeepCheck(raw, { taskId, checkId })
      this.rememberResult(result)
      this.update({ phase: 'ready', busy: false, error: '', result, origin: 'job', checkedDraftFingerprint: draftFingerprint, failureKind: undefined }); return true
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return false
      const failure = deepCheckFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, failureKind: failure.kind }); return false
    }
  }
  /** 作业成功自动刷新服务器历史但保留当前已加载项（不先清列表/对比选择/结果），随后用权威页替换。 */
  refreshHistoryAfterJob(): Promise<void> { return this.loadHistory(false, true) }
  dispose() { this.disposed = true; this.controller?.abort() }
}
