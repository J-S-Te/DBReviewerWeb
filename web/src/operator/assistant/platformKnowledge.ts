import { api, ApiError, apiResponse } from '../../lib/api.ts'

const path = '/operator/filing-assistant/knowledge/'
const uuid = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i

export const statusNames = {
  answered: '已找到依据',
  insufficient: '依据不足',
  clarify: '需要补充信息',
  conflict: '需人工核对',
  failed: '未能核验',
}

export const feedbackKinds = {
  no_answer: '无答案',
  wrong_citation: '错误引用',
  outdated: '资料过期',
  missing: '依据缺失',
  conflict: '依据冲突',
  other: '其他',
}

export interface Citation {
  id: string
  label: string
  fieldId?: string | null
  key: string
  revision: number
  clauseId: string
  sourceId: string
  sourceVersion: number
  code: string
  number: string
  quote: string
  locator: string
  digest: string
  conditions?: string
}

export interface Original extends Citation {
  title: string
  edition: string
  effective: string
  expires?: string | null
  knowledgeReleaseId: string
  catalogVersion: string
}

export interface KnowledgeAnswer {
  status: keyof typeof statusNames
  answerId: string
  knowledgeReleaseId?: string
  catalogVersion: string
  modelStatus: string
  applicability: string
  answer: string
  facts: string[]
  missing: string[]
  citations: Citation[]
}

/**
 * 用途 确认原文与定位信息是有效文本。
 * 参数 value 是待检查的接口字段。
 * 返回值 字段为非空文本时返回真。
 */
function hasText(value: unknown): value is string {
  return typeof value === 'string' && !!value.trim()
}

/**
 * 用途 限定知识库回执和引用标识，避免将其他类型转换为字符串后误认成功。
 * 参数 value 为待校验的接口标识。
 * 返回值 标识是 UUID 字符串时返回真。
 */
function validId(value: unknown): value is string {
  return typeof value === 'string' && uuid.test(value)
}

/**
 * 用途 检查回查与反馈所需的来源、条款、版本和原句。
 * 参数 item 为知识回答中的单条引文，fieldId 为主动关联的字段标识。
 * 返回值 引文可被定位并展示时返回真。
 */
function validCitation(item: Citation, fieldId?: string) {
  return item && (!fieldId || item.fieldId === fieldId) &&
    [item.id, item.sourceId, item.clauseId].every(validId) &&
    [item.key, item.label, item.number, item.quote, item.locator, item.digest].every(hasText) &&
    Number.isSafeInteger(item.revision) && item.revision > 0 &&
    Number.isSafeInteger(item.sourceVersion) && item.sourceVersion > 0
}

/**
 * 用途 只向同源平台发送主动提问和可选字段编号，拒绝无依据结论。
 * 参数 operationId 是本次操作号，question 是用户问题，fieldId 是选中的字段，
 * signal 在关闭面板时取消请求。
 * 返回值 本地知识答复，接口异常或缺少必要依据时抛错。
 */
export async function askKnowledge(
  operationId: string, question: string, fieldId: string | undefined, signal: AbortSignal,
) {
  const data = await api<KnowledgeAnswer>(path + 'answers', {
    apiRoot: '/api', method: 'POST', signal, body: { operationId, question, fieldId },
  })
  if (!data || !hasText(data.status) || !Object.hasOwn(statusNames, data.status) ||
      data.modelStatus !== 'local' || !validId(data.answerId) || !hasText(data.catalogVersion) ||
      ![data.facts, data.missing].every(list => Array.isArray(list) && list.every(hasText)) ||
      !Array.isArray(data.citations) || !data.citations.every(item => validCitation(item, fieldId)) ||
      (data.citations.length && !validId(data.knowledgeReleaseId)) ||
      (data.status === 'answered' && (!hasText(data.answer) || !data.citations.length ||
        data.applicability !== 'applicable')) ||
      (data.status !== 'answered' && (data.answer || !data.missing.length))) {
    throw new ApiError(502, 'invalid_answer', '未取得可核验的回答，请重新提问。')
  }
  return data
}

/**
 * 用途 重新请求当前有权访问的原文，防止沿用已经撤销或替换的依据。
 * 参数 answer 为本次回答，item 为选择的引用，signal 为关闭面板的取消信号。
 * 返回值 与回答、条款、版本和摘要一致的原文，回查失败或内容变化时抛错。
 */
export async function lookupCitation(answer: KnowledgeAnswer, item: Citation, signal: AbortSignal) {
  const source = await api<Original>(path + 'citations/' + encodeURIComponent(item.id), {
    apiRoot: '/api', signal,
  })
  if (!hasText(source?.title) || source.id !== item.id || source.label !== item.label ||
      (source.fieldId ?? '') !== (item.fieldId ?? '') ||
      source.key !== item.key || source.revision !== item.revision ||
      source.sourceId !== item.sourceId || source.sourceVersion !== item.sourceVersion ||
      source.clauseId !== item.clauseId || source.number !== item.number ||
      source.locator !== item.locator || source.quote !== item.quote || source.digest !== item.digest ||
      source.catalogVersion !== answer.catalogVersion ||
      source.knowledgeReleaseId !== answer.knowledgeReleaseId) {
    throw new Error('原文与本次引用不一致')
  }
  return source
}

export interface KnowledgeFeedback {
  kind: keyof typeof feedbackKinds
  detail: string
  pageKey?: string
  revision?: number
  clauseId?: string
  releaseId?: string
}

/**
 * 用途 仅提交反馈说明与选定的知识定位，核实创建回执。
 * 参数 operationId 是反馈操作号，feedback 是最小反馈内容，signal 为关闭面板的取消信号。
 * 返回值 已登记的反馈编号，服务拒绝或回执不完整时抛错。
 */
export async function submitKnowledgeFeedback(
  operationId: string, feedback: KnowledgeFeedback, signal: AbortSignal,
) {
  const response = await apiResponse(path + 'feedback', {
    apiRoot: '/api', method: 'POST', signal, body: { operationId, ...feedback },
  })
  const receipt = await response.json()
  if (response.status !== 201 || !validId(receipt?.feedbackId) ||
      receipt.state !== 'new' || receipt.version !== 1) {
    throw new ApiError(502, 'invalid_feedback', '未收到有效反馈回执，请在本窗口重试。')
  }
  return receipt.feedbackId
}
