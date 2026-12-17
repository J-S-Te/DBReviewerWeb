export type DocumentType = 'filing_form' | 'grading_report'
export type Values = Record<string, string>
export interface Rule {
  type: string
  min_length?: number
  options?: string[]
  codes?: string[]
}
export interface Guide {
  fieldId: string
  docType: DocumentType
  section: string
  required: boolean
  validatorRule: Rule
  howToFill: string
  standardBasis: { code: string; clause: string; summary: string }[]
  goodExample: string
  pitfalls: string[]
}
export interface Validation {
  fieldId: string
  valid: boolean
  errors: string[]
  warnings: string[]
}
export interface Suggestion {
  fieldId: string
  pass: boolean
  missingElements: string[]
  suggestionText: string
  basisNote: string
}

interface Results {
  guides: Guide[]
  validate: Validation
  assist: Suggestion
  export: Blob
}

/**
 * 用途 将浏览器草稿限定在平台认证账号和当前单位。
 * 参数 id 为账号标识，subject 为所属单位标识。
 * 返回值 本次会话使用的独立存储键。
 */
export function draftKey(id: string, subject: string) {
  return 'grade-business.filing-assistant.v1.' + JSON.stringify([id, subject])
}

/**
 * 用途 仅恢复仍在知识库中的字符串值。
 * 参数 raw 为浏览器缓存，guides 为本版字段目录。
 * 返回值 可安全编辑的草稿对象，存储内容损坏时抛错。
 */
export function decodeDraft(raw: string | null, guides: Pick<Guide, 'fieldId'>[]): Values {
  const draft = JSON.parse(raw ?? '{}')
  if (!draft || typeof draft !== 'object' || Array.isArray(draft)) throw new Error('草稿格式无效')
  return Object.fromEntries(guides.filter(g => typeof draft[g.fieldId] === 'string')
    .map(g => [g.fieldId, draft[g.fieldId]]))
}

/**
 * 用途 接受模型、草稿或范例给出的名称及印刷编号。
 * 参数 rule 为单组选项，value 是分号分隔的字段内容。
 * 返回值 选项名称数组，编号不按连续整数推断。
 */
export function optionValues(rule: Rule, value: string) {
  return value.split('；').map(v => v.trim()).filter(Boolean)
    .map(v => rule.options?.[rule.codes?.indexOf(v) ?? -1] ?? v)
}

/**
 * 用途 在本组单选、多选和排他选项之间切换。
 * 参数 rule 为选择规则，value 是当前文本，label 为点击的选项。
 * 返回值 按母版顺序拼接的单空文本。
 */
export function toggleOption(rule: Rule, value: string, label: string) {
  if (rule.type !== 'multi_select') return label
  const selected = new Set(optionValues(rule, value))
  const exclusive = ['无交互', '不涉及']
  if (selected.has(label)) selected.delete(label)
  else if (exclusive.includes(label)) return label
  else {
    exclusive.forEach(item => selected.delete(item))
    selected.add(label)
  }
  return rule.options?.filter(item => selected.has(item)).join('；') ?? ''
}

/**
 * 用途 按固定路径调用平台同源代理，兼容平台及下游的错误响应。
 * 参数 action 为操作名，body 为业务参数，signal 支持取消，authorized 只表示本次外发授权。
 * 返回值 本操作的 JSON 结果或 ZIP，失败时抛出可读错误。
 */
export async function assistantRequest<A extends keyof Results>(
  action: A, body?: object, signal?: AbortSignal, authorized = false,
): Promise<Results[A]> {
  const headers = new Headers()
  if (body) headers.set('Content-Type', 'application/json')
  if (action === 'assist') {
    if (!authorized) throw new Error('请先确认本次外发授权')
    headers.set('X-Authorize-External-Processing', 'true')
  }
  const res = await fetch('/api/operator/filing-assistant/' + action, {
    method: action === 'guides' ? 'GET' : 'POST',
    credentials: 'same-origin', redirect: 'error', headers, signal, body: JSON.stringify(body),
  })
  if (!res.ok) {
    const problem = await res.json().catch(() => null)
    if (problem?.code === 'authentication_required') {
      window.dispatchEvent(new Event('grade-business-session-expired'))
    }
    const message = typeof problem?.error === 'string' ? problem.error
      : problem?.error?.message ?? problem?.message
    throw new Error(message || '填报服务暂时不可用，请稍后重试')
  }
  if (action !== 'export') return await res.json()
  if (res.headers.get('Content-Type')?.split(';')[0] !== 'application/zip') {
    throw new Error('未收到标准 Word 材料包，请重试')
  }
  const blob = await res.blob()
  if (!blob.size) throw new Error('材料包为空，请重试')
  return blob as Results[A]
}
