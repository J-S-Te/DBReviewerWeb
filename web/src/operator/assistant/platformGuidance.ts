import { ApiError, api, isAbort } from '../../lib/api.ts'
import { CheckBlockedError, type PlatformCheckTarget } from './platformChecks.ts'
import type { Guide } from './fields.ts'
import type { PendingQuestion } from './interview.ts'
import { quotaExceededMessage } from './platformQuotas.ts'
import { isTaskArchivedError, taskArchivedMessage } from './platformArchive.ts'

const ROOT = '/api' as const, TASKS = '/operator/filing-assistant/tasks'
export const GUIDANCE_TURN_CONTRACT = 'guidance-turn.v1' as const
export const GUIDANCE_QUESTION_REASONS = ['deferred', 'same_fact_conflict', 'required_missing', 'optional_missing', 'answer_changed', 'basis_missing', 'answered'] as const
export type GuidanceQuestionReason = typeof GUIDANCE_QUESTION_REASONS[number]
export type GuidanceQuestionState = 'pending' | 'answered' | 'deferred'
export interface GuidanceQuestion {
  questionId: string; fieldId: string; stage: number; stageLabel: string; section: string; prompt: string;
  reason: GuidanceQuestionReason; reasonMessage: string; priority: number; required: boolean;
  factKey?: string; options?: string[]; codes?: string[];
  state: GuidanceQuestionState; answered: boolean; deferred: boolean;
}
export interface GuidanceCounts { applicable: number; pending: number; answered: number; deferred: number; urgent: number; required: number; optional: number }
/** 平台只返回只读确定性计划，不含状态回写、答案正文、分页或通过结论。 */
export interface TaskGuidancePlan {
  taskId: string; revision: number; objectIndex: number; contractVersion: typeof GUIDANCE_TURN_CONTRACT;
  guideVersion: string; guidanceVersion: string; resourceVersion: string;
  questions: GuidanceQuestion[]; answered: GuidanceQuestion[]; deferred: GuidanceQuestion[]; counts: GuidanceCounts;
}
export interface GuidanceTurnInput { expectedRevision: number; objectIndex?: number }
export interface GuidanceTurnExpected { taskId: string; revision: number; objectIndex: number; resourceVersion: string }
export interface GuidancePromptRow extends PendingQuestion { questionId: string; originState: GuidanceQuestionState; reason: GuidanceQuestionReason; reasonMessage: string; priority: number; required: boolean; options?: string[]; codes?: string[] }
export type GuidancePlanFailureKind = 'blocked' | 'conflict' | 'archived' | 'resource_version' | 'quota' | 'invalid' | 'too_large' | 'not_found' | 'auth' | 'permission' | 'unavailable' | 'timeout' | 'failed' | 'unsupported'
export type GuidancePlanPhase = 'idle' | 'preparing' | 'requesting' | 'ready' | 'error' | 'blocked'
export interface PlatformGuidanceState { phase: GuidancePlanPhase; busy: boolean; error: string; errorKind?: GuidancePlanFailureKind; plan?: TaskGuidancePlan }
export class GuidancePlanContractError extends Error { constructor(message: string) { super(message); this.name = 'GuidancePlanContractError' } }

function isRecord(value: unknown): value is Record<string, unknown> { return value !== null && typeof value === 'object' && !Array.isArray(value) }
function invalid(message: string): never { throw new GuidancePlanContractError('平台引导计划格式无效：' + message + '，未采用该响应。') }
function nonEmpty(value: unknown, label: string) { if (typeof value !== 'string' || !value.trim()) invalid(label); return value as string }
function sectionText(value: unknown) { if (typeof value !== 'string' || value.includes('\x00')) invalid('section'); return value }
function nonNegativeInt(value: unknown, label: string) { if (!Number.isInteger(value) || Number(value) < 0) invalid(label); return Number(value) }
function exactKeys(value: Record<string, unknown>, allowed: readonly string[], label: string) { for (const key of Object.keys(value)) if (!allowed.includes(key)) invalid(label + '含未知字段 ' + key) }
function stringArray(value: unknown, label: string) { if (!Array.isArray(value) || value.some(item => typeof item !== 'string')) invalid(label); return [...value] as string[] }
const QUESTION_KEYS = ['questionId', 'fieldId', 'stage', 'stageLabel', 'section', 'prompt', 'reason', 'reasonMessage', 'priority', 'required', 'factKey', 'options', 'codes', 'state', 'answered', 'deferred'] as const
/** 严格校验单个分区问题：exact白名单、stage整数0..4、优先级/状态/布尔一致性与可选元数据。 */
function readQuestion(raw: unknown, group: GuidanceQuestionState, guides: Map<string, Guide>, seenIds: Set<string>, seenFields: Set<string>): GuidanceQuestion {
  if (!isRecord(raw)) invalid('问题不是对象'); exactKeys(raw, QUESTION_KEYS, '问题')
  const questionId = nonEmpty(raw.questionId, 'questionId'), fieldId = nonEmpty(raw.fieldId, 'fieldId')
  if (!guides.has(fieldId)) invalid('问题字段不在当前引导目录中 ' + fieldId)
  if (seenIds.has(questionId)) invalid('questionId 重复 ' + questionId); if (seenFields.has(fieldId)) invalid('fieldId 重复 ' + fieldId)
  seenIds.add(questionId); seenFields.add(fieldId)
  if (!Number.isInteger(raw.stage) || Number(raw.stage) < 0 || Number(raw.stage) > 4) invalid('stage 必须是 0..4 的整数')
  const stageLabel = nonEmpty(raw.stageLabel, 'stageLabel'), section = sectionText(raw.section), prompt = nonEmpty(raw.prompt, 'prompt')
  if (typeof raw.reason !== 'string' || !(GUIDANCE_QUESTION_REASONS as readonly string[]).includes(raw.reason)) invalid('reason 未知')
  const reason = raw.reason as GuidanceQuestionReason, reasonMessage = nonEmpty(raw.reasonMessage, 'reasonMessage')
  if (typeof raw.required !== 'boolean' || typeof raw.answered !== 'boolean' || typeof raw.deferred !== 'boolean') invalid('required/answered/deferred 必须为布尔值')
  if (raw.state !== group) invalid('state 与所在分区不一致')
  const priority = nonNegativeInt(raw.priority, 'priority')
  if (group === 'pending') {
    if (priority < 1 || priority > 3 || raw.answered || raw.deferred) invalid('待答问题必须未答未暂缓且 priority 为 1..3')
    const urgent = ['same_fact_conflict', 'answer_changed', 'basis_missing'], byReason = reason === 'required_missing' ? 2 : reason === 'optional_missing' ? 3 : urgent.includes(reason) ? 1 : 0
    if (priority !== byReason) invalid('待答原因与 priority 不一致')
  } else {
    if (priority !== 0) invalid('已答或暂缓问题 priority 必须为 0')
    if (group === 'answered' && (!raw.answered || raw.deferred || reason !== 'answered')) invalid('answered 分区标记或原因不一致')
    if (group === 'deferred' && (raw.answered || !raw.deferred || reason !== 'deferred')) invalid('deferred 分区标记或原因不一致')
  }
  const item: GuidanceQuestion = { questionId, fieldId, stage: Number(raw.stage), stageLabel, section, prompt, reason, reasonMessage, priority, required: raw.required,
    state: group, answered: raw.answered, deferred: raw.deferred }
  if (raw.factKey !== undefined) item.factKey = nonEmpty(raw.factKey, 'factKey')
  if (raw.options !== undefined) { item.options = stringArray(raw.options, 'options'); if (item.options.some(option => !option)) invalid('options 含空选项') }
  if (raw.codes !== undefined) item.codes = stringArray(raw.codes, 'codes')
  return item
}
/**
 * 用途 严格校验平台 guidance-turn.v1 只读计划：exact顶层/questions元数据、三组互斥唯一、优先级顺序与counts自洽。
 * 参数 raw 为平台响应，expected 为保存闸门已确认的任务/修订/对象/资源版本，guides 为当前固定引导。返回值规范化独立计划；绝不回退本地问题。
 */
export function validateGuidanceTurn(raw: unknown, expected: GuidanceTurnExpected, guides: Guide[]): TaskGuidancePlan {
  if (!isRecord(raw)) invalid('不是对象'); exactKeys(raw, ['taskId', 'revision', 'objectIndex', 'contractVersion', 'guideVersion', 'guidanceVersion', 'resourceVersion', 'questions', 'answered', 'deferred', 'counts'], '顶层')
  if (raw.taskId !== expected.taskId) invalid('任务不一致')
  if (raw.revision !== expected.revision) invalid('修订不是本次已保存版本')
  if (raw.objectIndex !== expected.objectIndex) invalid('对象序号不一致')
  if (raw.resourceVersion !== expected.resourceVersion) invalid('资源版本不一致')
  if (raw.contractVersion !== GUIDANCE_TURN_CONTRACT) invalid('contractVersion 不是 guidance-turn.v1')
  const guideVersion = nonEmpty(raw.guideVersion, 'guideVersion'), guidanceVersion = nonEmpty(raw.guidanceVersion, 'guidanceVersion'), resourceVersion = nonEmpty(raw.resourceVersion, 'resourceVersion')
  if (!Array.isArray(raw.questions) || !Array.isArray(raw.answered) || !Array.isArray(raw.deferred)) invalid('questions/answered/deferred 必须是数组')
  const index = new Map(guides.map(guide => [guide.fieldId, guide])), seenIds = new Set<string>(), seenFields = new Set<string>()
  const questions = raw.questions.map(item => readQuestion(item, 'pending', index, seenIds, seenFields))
  const answered = raw.answered.map(item => readQuestion(item, 'answered', index, seenIds, seenFields))
  const deferred = raw.deferred.map(item => readQuestion(item, 'deferred', index, seenIds, seenFields))
  for (let i = 1; i < questions.length; i++) if (questions[i]!.priority < questions[i - 1]!.priority) invalid('待答问题顺序未按 priority 升序')
  const counts = raw.counts; if (!isRecord(counts)) invalid('counts 不是对象'); exactKeys(counts, ['applicable', 'pending', 'answered', 'deferred', 'urgent', 'required', 'optional'], 'counts')
  const normalizedCounts: GuidanceCounts = { applicable: nonNegativeInt(counts.applicable, 'applicable'), pending: nonNegativeInt(counts.pending, 'pending'), answered: nonNegativeInt(counts.answered, 'answered'), deferred: nonNegativeInt(counts.deferred, 'deferred'), urgent: nonNegativeInt(counts.urgent, 'urgent'), required: nonNegativeInt(counts.required, 'required'), optional: nonNegativeInt(counts.optional, 'optional') }
  const expectedCounts = { applicable: questions.length + answered.length + deferred.length, pending: questions.length, answered: answered.length, deferred: deferred.length,
    urgent: questions.filter(item => item.priority === 1).length, required: questions.filter(item => item.priority === 2).length, optional: questions.filter(item => item.priority === 3).length }
  for (const key of Object.keys(expectedCounts) as (keyof GuidanceCounts)[]) if (normalizedCounts[key] !== expectedCounts[key]) invalid('counts.' + key + ' 与问题分区不一致')
  return { taskId: expected.taskId, revision: expected.revision, objectIndex: expected.objectIndex, contractVersion: GUIDANCE_TURN_CONTRACT, guideVersion, guidanceVersion, resourceVersion,
    questions, answered, deferred, counts: normalizedCounts }
}
export async function requestGuidanceTurn(taskId: string, input: GuidanceTurnInput, signal?: AbortSignal) {
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/guidance/turn', { method: 'POST', apiRoot: ROOT, body: input, signal })
}
/** 映射单个服务端问题到现有指引控件；prompt/stage/options 等均取服务端问题，不读取本地问题列表补齐。 */
export function mapGuidanceQuestion(question: GuidanceQuestion, guides: Guide[]): GuidancePromptRow | undefined {
  const base = guides.find(guide => guide.fieldId === question.fieldId); if (!base) return undefined
  const guide: Guide = question.options !== undefined ? { ...base, validatorRule: { ...base.validatorRule, options: question.options } } : base
  return { stage: question.stage, guide, prompt: question.prompt, stale: question.reason === 'answer_changed' || question.reason === 'basis_missing', prior: '',
    questionId: question.questionId, originState: question.state, reason: question.reason, reasonMessage: question.reasonMessage, priority: question.priority, required: question.required,
    ...(question.options !== undefined ? { options: question.options } : {}), ...(question.codes !== undefined ? { codes: question.codes } : {}) }
}
export function mapGuidancePrompts(plan: TaskGuidancePlan, guides: Guide[]): GuidancePromptRow[] {
  return plan.questions.flatMap(question => { const row = mapGuidanceQuestion(question, guides); return row ? [row] : [] })
}

export interface GuidancePlanFailure { kind: GuidancePlanFailureKind; phase: 'error' | 'blocked'; message: string }
/** 统一平台引导错误文案；任何失败不采用本机问题列表当服务端计划、不自动刷新资源版本、不重试或调用模型。 */
export function guidancePlanFailure(error: unknown): GuidancePlanFailure {
  if (error instanceof CheckBlockedError) return { kind: error.code === 'conflict' ? 'conflict' : 'blocked', phase: 'blocked', message: error.message }
  if (error instanceof GuidancePlanContractError) return { kind: 'failed', phase: 'error', message: error.message + ' 本次未取得可信的平台引导计划，不会用本机问题列表冒充或补全服务端问题。' }
  const quota = quotaExceededMessage(error)
  if (quota && error instanceof ApiError && error.code === 'quota_exceeded') return { kind: 'quota', phase: 'error', message: quota }
  if (error instanceof ApiError) {
    if (isTaskArchivedError(error)) return { kind: 'archived', phase: 'error', message: taskArchivedMessage('本次平台引导计划获取') + ' 不会用本机问题列表冒充服务端计划。' }
    if (error.code === 'revision_conflict') { const current = error.details.currentRevision; return { kind: 'conflict', phase: 'error', message: '任务版本已变化' + (typeof current === 'number' ? '（平台当前第 ' + current + ' 版）' : '') + '，本次未取得平台引导计划，也未修改任何字段或回答。请重新核对最新任务版本后再手动重试；不会沿用旧计划或自动重试。' } }
    if (error.code === 'resource_version_mismatch') return { kind: 'resource_version', phase: 'error', message: '任务资源版本已变化，当前固定引导版本无法取得平台引导计划，也未修改任何字段。旧计划仍属于旧资源版本；请到「平台任务」面板点击「刷新任务资源版本」，重新读取最新任务后再手动重试，不会自动刷新、降级或改用本机问题。' }
    if (error.code === 'assistant_unavailable' || error.status === 503 && error.code !== 'storage_unavailable') return { kind: 'unavailable', phase: 'error', message: '平台访谈引导助手暂未配置或不可用，本次未取得服务端引导计划，也未修改任何字段；不会用本机问题列表冒充服务端结果或调用模型。请稍后手动重试。' }
    if (error.code === 'assistant_failed' || error.status === 502) return { kind: 'failed', phase: 'error', message: '访谈引导助手返回无效或不合约的计划或上游异常，本次响应整体未采用，也未修改任何字段。请稍后手动重试，不把错误响应当作平台问题计划。' }
    if (error.code === 'assistant_timeout' || error.status === 504) return { kind: 'timeout', phase: 'error', message: '平台访谈引导计划响应超时，本次未取得服务端计划，也未修改任何字段或回答；不会用本机问题列表冒充，请稍后手动重试。' }
    if (error.code === 'storage_unavailable') return { kind: 'unavailable', phase: 'error', message: '平台任务存储或加密读取暂不可用，本次未取得服务端引导计划，也未修改任何字段；请稍后手动重试，不把不可用当没有待答或全部完成。' }
    if (error.code === 'invalid_input' || error.status === 400) return { kind: 'invalid', phase: 'error', message: '平台未接受本次引导计划请求（任务修订或对象序号无效），本次未取得服务端计划、未修改任何字段。请重新核对任务版本后重试。' }
    if (error.code === 'too_large' || error.status === 413) return { kind: 'too_large', phase: 'error', message: '从已保存任务派生的引导请求超过平台 1 MiB 上限，本次未取得服务端引导计划；平台未截断正式值或访谈草稿，也未写入或修改任何字段。请精简过长的已保存文本或草稿后手动重试；不会用本机问题列表冒充服务端计划。' }
    if (error.code === 'not_found' || error.status === 404) return { kind: 'not_found', phase: 'error', message: '当前任务不存在、已失效或不属于此账号单位，或平台尚未提供引导计划接口；本次未取得服务端计划，不会回退使用本机问题冒充。可重试或返回任务面板核对任务。' }
    if (error.status === 405) return { kind: 'unsupported', phase: 'error', message: '当前部署的平台不支持服务端引导计划接口，本次未取得计划，也不会用本机问题列表冒充服务端结果。请升级平台或改用专业表单人工核对。' }
    if (error.code === 'authentication_required' || error.status === 401) return { kind: 'auth', phase: 'error', message: '登录状态已失效，本次未取得平台引导计划；请重新登录后再试，不使用本机旧计划冒充服务端。' }
    if (error.code === 'permission_denied' || error.status === 403) return { kind: 'permission', phase: 'error', message: '当前账号无权获取该任务的平台引导计划，本次未取得服务端计划，也不会回退使用本机列表。' }
    if (error.status === 429) return { kind: 'unavailable', phase: 'error', message: '平台访谈引导服务正忙，本次未取得服务端计划、未修改任何字段；请稍后手动重试，不把繁忙当作没有待答或全部完成。' }
    return { kind: error.status >= 500 ? 'unavailable' : 'failed', phase: 'error', message: '获取平台引导计划未完成：' + (error.message || '平台拒绝了本次请求') + '。本次未采用本机问题列表冒充服务端计划，也未修改字段。' }
  }
  if (error instanceof TypeError || error instanceof SyntaxError) return { kind: 'unavailable', phase: 'error', message: '无法连接平台或未取得完整引导计划响应，本次未取得可信服务端计划；不会用本机问题列表冒充，也不会自动重试或修改字段。请检查网络后手动重试。' }
  return { kind: 'failed', phase: 'error', message: error instanceof Error && error.message ? error.message : '获取平台引导计划失败，本次未取得可信计划，也不会回退本机问题列表。' }
}

export interface PlatformGuidanceOptions {
  taskId: () => string;
  guides: () => Guide[];
  prepare: () => Promise<PlatformCheckTarget>;
  onState?: (state: PlatformGuidanceState) => void;
  requestTurn?: typeof requestGuidanceTurn;
}
function initialPlanState(): PlatformGuidanceState { return { phase: 'idle', busy: false, error: '' } }
/**
 * 用途 获取平台权威引导计划：保存闸门 flush 当前 drafts→POST expectedRevision/objectIndex→严格校验；失败不用本地计划回退。
 * 参数 options 提供当前任务/目录、保存闸门、状态回调和可替换只读端点。返回值控制器；不写答案、不调用模型。
 */
export class PlatformGuidanceController {
  private state: PlatformGuidanceState = initialPlanState()
  private readonly options: PlatformGuidanceOptions
  private readonly requestApi: typeof requestGuidanceTurn
  private controller?: AbortController
  private disposed = false
  constructor(options: PlatformGuidanceOptions) { this.options = options; this.requestApi = options.requestTurn ?? requestGuidanceTurn; this.emit() }
  private emit() { this.options.onState?.({ ...this.state, ...(this.state.plan ? { plan: structuredClone(this.state.plan) } : {}) }) }
  private update(next: Partial<PlatformGuidanceState>) { this.state = { ...this.state, ...next }; this.emit() }
  attachTask() { this.controller?.abort(); this.state = initialPlanState(); this.emit() }
  async load(): Promise<TaskGuidancePlan | null> {
    if (this.disposed || !this.options.taskId()) return null
    this.controller?.abort(); const controller = new AbortController(); this.controller = controller
    this.update({ phase: 'preparing', busy: true, error: '', errorKind: undefined, plan: undefined })
    try {
      const target = await this.options.prepare()
      if (this.disposed || controller.signal.aborted) return null
      if (target.taskId !== this.options.taskId()) return null
      this.update({ phase: 'requesting', busy: true, error: '', errorKind: undefined, plan: undefined })
      const raw = await this.requestApi(target.taskId, { expectedRevision: target.revision, objectIndex: target.objectIndex }, controller.signal)
      if (this.disposed || controller.signal.aborted) return null
      const plan = validateGuidanceTurn(raw, { taskId: target.taskId, revision: target.revision, objectIndex: target.objectIndex, resourceVersion: target.resourceVersion }, this.options.guides())
      this.update({ phase: 'ready', busy: false, error: '', errorKind: undefined, plan })
      return plan
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return null
      const failure = guidancePlanFailure(error)
      this.update({ phase: failure.phase === 'blocked' ? 'blocked' : 'error', busy: false, error: failure.message, errorKind: failure.kind, plan: undefined }); return null
    }
  }
  dispose() { this.disposed = true; this.controller?.abort() }
}