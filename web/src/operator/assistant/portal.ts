import { api, ApiError, attachmentURL, params, responseError } from '../../lib/api.ts'
import {
  levels, statuses, type Attachment, type CaseDetail, type CaseSummary, type Page, type Review,
} from '../../lib/domain.ts'
import { publicCorrectionRound, replyOwner, type PublicCorrectionRound } from '../../lib/filingCorrections.ts'
import { canPreviewFilingWord } from '../../lib/materialIssues.ts'
import type { Session } from '../../lib/session.ts'
import { draftKey, type Guide, type Values } from './fields.ts'
import { importLimit } from './materialTools.ts'

export type PortalFiling = Pick<CaseSummary,
  'id' | 'number' | 'organizationName' | 'systemName' | 'level' | 'status' | 'cancelledAt'> & { version?: number }

const collection = '/operator/filings'
const uuid = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i

/**
 * 用途 只在运营者本人当前单位的草稿中展示备案复用入口。
 * 参数 actor 为平台会话，owner 为工作台当前账号及单位的草稿键。
 * 返回值 服务端绑定的登记范围名称，身份不符时为空。
 */
export function portalScope(actor: Session | null, owner: string): string {
  if (!actor?.subjectName || !replyOwner(actor, actor.subjectName) ||
      owner !== draftKey(actor.id, actor.subjectId || actor.subjectName)) return ''
  return actor.subjectName
}

/**
 * 用途 按指引中的单位事实为新草稿填空，保留已录入的单位及更名后的差异。
 * 参数 unit 为登录单位登记名称，guides 为当前指引，values 为当前填写值。
 * 返回值 可以直接填入的空栏及对应单位名称。
 */
export function portalPrefill(unit: string, guides: Guide[], values: Values): Values {
  const name = unit.trim()
  const fields = guides.filter(item => item.fact === 'unit')
  if (!name || fields.some(({ fieldId }) => {
    const current = values[fieldId]?.trim()
    return current && current !== name
  })) return {}
  return Object.fromEntries(fields.filter(item => !values[item.fieldId]?.trim())
    .map(item => [item.fieldId, name]))
}

/**
 * 用途 将备案摘要中有明确语义的事实逐栏与草稿比较，分项等级不可由最终等级推断。
 * 参数 guides 为现行指引，values 为当前填写值，filing 为通过归属校验的备案。
 * 返回值 待人工选择的差异，跳过当前版本没有的选项。
 */
export function portalDifferences(guides: Guide[], values: Values, filing: PortalFiling) {
  const sources: Values = {
    unit: filing.organizationName, object: filing.systemName, level: levels[filing.level ?? ''] ?? '',
  }
  return guides.flatMap(({ fieldId, section, fact, validatorRule }) => {
    if (!fact || !Object.hasOwn(sources, fact)) return []
    const after = sources[fact]?.trim()
    const before = values[fieldId] ?? ''
    if (!after || after === before.trim() ||
        (validatorRule.options && !validatorRule.options.includes(after))) return []
    return [{ fieldId, section, before, after, fact }]
  })
}

/**
 * 用途 拒绝未绑定单位及路径段异常的深链接，所有读取仍由平台校验登录和记录归属。
 * 参数 unit 为会话单位，id 为备案标识，查询列表时传入 null。
 * 返回值 运营者同源备案路径，参数异常时抛出可展示错误。
 */
function filingPath(unit: string, id: string | null) {
  if (!unit.trim() || (id !== null && !uuid.test(id))) {
    throw new ApiError(400, 'invalid_scope', '无法确认单位或备案编号，请从我的备案办理重新进入。')
  }
  return id ? collection + '/' + id : collection
}

/**
 * 用途 仅保留本单位备案复用及办理所需的摘要，忽略多余业务字段。
 * 参数 row 为接口记录，unit 为会话单位。
 * 返回值 摘要或空值，单位不符或字段异常时不用于填报。
 */
function summary(row: CaseSummary, unit: string): PortalFiling | undefined {
  if (row?.organizationName !== unit || !uuid.test(row.id) || typeof row.systemName !== 'string' ||
      !row.systemName.trim() || typeof row.number !== 'string' || !Object.hasOwn(statuses, row.status)) return
  const { id, number, organizationName, systemName, status, level, cancelledAt } = row
  return {
    id, number, organizationName, systemName, status, cancelledAt,
    level: level && Object.hasOwn(levels, level) ? level : undefined,
  }
}

/**
 * 用途 分页获取登录运营者所在单位可复用的备案摘要。
 * 参数 unit 为会话单位，signal 用于中止读取，cursor 为翻页游标。
 * 参数 reuse 为历史取证筛选，仅此入口限制已批准且未注销的备案。
 * 返回值 当前页摘要及下一页游标，读取异常时抛出错误。
 */
export async function historyPage(
  unit: string, signal: AbortSignal, cursor?: string, reuse?: { keyword: string },
) {
  const query = params({
    organization: unit, limit: 20, cursor,
    ...(reuse ? { status: 'approved', lifecycle: 'active', q: reuse.keyword.trim() } : {}),
  })
  const page = await api<Page<CaseSummary>>(filingPath(unit, null) + query, { signal })
  return {
    items: page.items.map(row => summary(row, unit))
      .filter(item => item !== undefined)
      .filter(item => !reuse || (item.status === 'approved' && item.cancelledAt === undefined)),
    nextCursor: page.nextCursor,
  }
}

/**
 * 用途 打开选中的历史记录或办理页深链接时重新核实其归属及状态。
 * 参数 unit 为会话单位，id 为备案标识，signal 用于中止过期读取。
 * 返回值 通过校验的摘要，编号或归属不匹配时拒绝使用。
 */
export async function loadFiling(unit: string, id: string, signal: AbortSignal): Promise<PortalFiling> {
  const url = filingPath(unit, id) + params({ organization: unit })
  const row = await api<CaseDetail>(url, { signal })
  const item = summary(row, unit)
  if (!item || item.id !== id) {
    throw new ApiError(409, 'filing_mismatch', '备案与当前单位或所选记录不一致，请重新选择。')
  }
  return row.version === undefined ? item : { ...item, version: row.version }
}

export interface ReturnedOpinionRecord {
  comment: string
  occurredAt: string
  round?: PublicCorrectionRound
}
/**
 * 用途 仅读取本次已退回的公开意见及该公开事件时间，供补正草稿跨设备绑定同一轮退回；不携带办理人或内部审核信息。
 * 参数 filing 为本单位所选备案，signal 用于中止过期读取。
 * 返回值 最近一次退回的公开原文、时间和有版本的逐项要求，状态变化或缺失时明确提示。
 */
export async function returnedOpinionRecord(filing: PortalFiling, signal: AbortSignal): Promise<ReturnedOpinionRecord> {
  const unavailable = new ApiError(409, 'no_opinion', '当前没有可用的退回意见，请刷新记录或手动粘贴。')
  if (filing.status !== 'returned' || filing.cancelledAt) throw unavailable
  const unit = filing.organizationName
  const url = filingPath(unit, filing.id) + '/review-history' + params({ organization: unit })
  // 平台按事件倒序返回，已经再次送审时不能取更早的退回原因。
  const { items: [latest] } = await api<Page<Review>>(url, { signal })
  if (latest?.action !== 'return_for_correction' || latest.toStatus !== 'returned' ||
      !latest.comment?.trim() || typeof latest.occurredAt !== 'string' || !latest.occurredAt.trim()) throw unavailable
  if (latest.correctionItems !== undefined && !Array.isArray(latest.correctionItems)) throw unavailable
  const items = latest.correctionItems ?? []
  // 旧系统可能只有公开文本和时间，继续展示，但不能据此绑定正式答复。
  const round = publicCorrectionRound({ filingId: filing.id, returnVersion: latest.version,
    occurredAt: latest.occurredAt, items }, filing.version)
  if (items.length && !round && (latest.version !== undefined ||
      items.some(item => typeof item?.target !== 'string' || typeof item.requirement !== 'string'))) throw unavailable
  const requirements = items.map((item, index) =>
    (index + 1) + '. ' + item.target + '：' + item.requirement)
  return { comment: [latest.comment, ...requirements].join('\n'), occurredAt: latest.occurredAt, ...(round ? { round } : {}) }
}

/**
 * 用途 读取当前退回公开意见原文；内部不保存审核人、附件内容或其他审核备注。
 * 参数 filing 为本单位所选备案，signal 用于中止过期读取。
 * 返回值 最近一次退回的意见原文，状态变化或缺失时明确提示。
 */
export async function returnedOpinion(filing: PortalFiling, signal: AbortSignal): Promise<string> {
  return (await returnedOpinionRecord(filing, signal)).comment
}

/**
 * 用途 将可复用范围限制为助手支持的 Word 原件和备案包。
 * 参数 file 为运营者可见的附件摘要。
 * 返回值 附件标识、业务类型、扩展名及大小均满足导入条件时为真。
 */
function importable(file: Attachment) {
  return uuid.test(file.id) && canPreviewFilingWord(file) &&
    Number.isSafeInteger(file.size) && file.size > 0 && file.size <= importLimit
}

/**
 * 用途 按所选备案读取同一快照中的材料版本和附件目录，不下载原件。
 * 参数 filing 为已核对归属的备案，signal 用于中止过期读取。
 * 返回值 平台附件快照，兼容尚未返回材料版本的旧版目录。
 */
export async function materialSnapshot(filing: PortalFiling, signal: AbortSignal) {
  const unit = filing.organizationName
  const url = filingPath(unit, filing.id) + '/attachments' + params({ organization: unit })
  return await api<Page<Attachment> & { materialRevision?: number }>(url, { signal })
}

/**
 * 用途 在用户选择记录后读取旧版本机导入可用的附件目录，暂不下载原件。
 * 参数 filing 为本单位所选备案，signal 用于中止过期读取。
 * 返回值 当前可导入的附件摘要，失败时抛出接口错误。
 */
export async function historyFiles(filing: PortalFiling, signal: AbortSignal) {
  const { items } = await materialSnapshot(filing, signal)
  return items.filter(importable)
}

/**
 * 用途 经用户选择从运营者接口加载单个原件，交给已有的导入差异确认流程。
 * 参数 filing 为本单位备案，file 为选中附件，signal 用于中止过期读取。
 * 返回值 完整的原件文件，标识、类型、大小或响应异常时拒绝导入。
 */
export async function historyWord(filing: PortalFiling, file: Attachment, signal: AbortSignal) {
  const invalid = new ApiError(400, 'invalid_file', '附件类型或大小不符，请重新选择备案材料。')
  if (!importable(file)) throw invalid
  const unit = filing.organizationName
  const path = attachmentURL(filingPath(unit, filing.id), file.id) + params({ organization: unit })
  const response = await fetch(path, { method: 'GET', credentials: 'same-origin', redirect: 'error', signal })
  if (!response.ok) {
    const error = await responseError(response)
    if (error.code === 'authentication_required') {
      window.dispatchEvent(new Event('grade-business-session-expired'))
    }
    throw error
  }
  const size = response.headers.get('Content-Length')
  if (size && Number(size) !== file.size) throw invalid
  const data = await response.blob()
  if (data.size !== file.size) throw invalid
  return new File([data], file.fileName, { type: data.type })
}
