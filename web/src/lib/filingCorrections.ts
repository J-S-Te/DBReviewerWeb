import { computed, reactive, ref, watch } from 'vue'
import type { Session } from './session.ts'
import { materials, type FilingCorrectionItem, type FilingCorrectionResponse,
  type FilingSubmissionSnapshot, type Review } from './domain.ts'
import { filingDocumentKind, filingDocumentLabel } from './materialIssues.ts'

export const correctionItemLimit = 20
export const correctionTargetLimit = 80
export const correctionTextLimit = 500

/**
 * 用途 用服务端的字符计数规则校验补正文字。
 * 参数 value 为用户录入的文字，limit 为去除两端空白后的字符上限。
 * 返回值 非空且未超过字符上限时为真。
 */
export function validCorrectionText(value: string, limit: number) {
  const size = [...value.trim()].length
  return size > 0 && size <= limit && !value.includes('\0')
}

/**
 * 用途 仅取审核人手填的公开事项，未添加事项时沿用原退回协议。
 * 参数 items 为本次确认窗口内按发布顺序排列的要求。
 * 返回值 允许提交的公开字段或阻止发布的具体原因。
 */
export function filingPublication(items: FilingCorrectionItem[]) {
  if (items.length > correctionItemLimit) return { error: '补正项超过允许数量。' }
  const correctionItems: FilingCorrectionItem[] = []
  for (const item of items) {
    const target = item.target.trim()
    const requirement = item.requirement.trim()
    const label = '第 ' + (correctionItems.length + 1) + ' 项'
    if (!validCorrectionText(target, correctionTargetLimit)) {
      return { error: label + '请填写 1 至 ' + correctionTargetLimit + ' 字的材料或字段位置。' }
    }
    if (!validCorrectionText(requirement, correctionTextLimit)) {
      return { error: label + '请填写 1 至 ' + correctionTextLimit + ' 字的补正要求。' }
    }
    if (correctionItems.some(entry => entry.target === target && entry.requirement === requirement)) {
      return { error: label + '与前面的要求重复，请修改或移除。' }
    }
    correctionItems.push({ target, requirement })
  }
  return { fields: items.length ? { correctionItems } : {} }
}

export interface PublicCorrectionRound {
  filingId: string
  returnVersion: number
  occurredAt: string
  items: FilingCorrectionItem[]
}

/**
 * 用途 从公开事件或任务元数据中只提取有效版本、原备案、时间和逐项公开要求。
 * 参数 value 为待验证的轮次对象，version 为最新正式办件版本（如已知）。
 * 返回值 按审核发布顺序规范化的轮次，缺项、超前或内容异常时为空。
 */
export function publicCorrectionRound(value: unknown, version?: number): PublicCorrectionRound | undefined {
  if (!value || typeof value !== 'object') return
  const { filingId, returnVersion, occurredAt, items } = value as PublicCorrectionRound
  if (typeof filingId !== 'string' || !filingId || !Number.isSafeInteger(returnVersion) ||
      returnVersion < 1 || (version !== undefined && (!Number.isSafeInteger(version) || returnVersion > version)) ||
      typeof occurredAt !== 'string' || !occurredAt.trim() || !Array.isArray(items) ||
      !items.length || items.length > correctionItemLimit ||
      items.some(item => typeof item?.target !== 'string' || typeof item.requirement !== 'string')) return
  const published = filingPublication(items).fields?.correctionItems
  if (published) return { filingId, returnVersion, occurredAt, items: published }
}

/**
 * 用途 复核退回事件及公开事项的顺序，防止同文新轮次或同版本换项时复用确认。
 * 参数 saved 为建单时的公开轮次，latest 为重新获取的正式轮次。
 * 返回值 版本、备案、发生时间和全部公开事项均一致时为真。
 */
export function sameCorrectionRound(saved: PublicCorrectionRound, latest?: PublicCorrectionRound) {
  return latest?.filingId === saved.filingId && latest.returnVersion === saved.returnVersion &&
    latest.occurredAt === saved.occurredAt && latest.items.length === saved.items.length &&
    saved.items.every((item, index) => item.target === latest.items[index]?.target &&
      item.requirement === latest.items[index]?.requirement)
}

type ReturnedFiling = { key: string; version: number; history?: Review[]; filingId?: string; owner?: string }
type ReplyProposal = { itemIndex: number; reply: string }
type ReplyTransfer = { owner: string; round: PublicCorrectionRound; proposals: ReplyProposal[] }
let transfer: ReplyTransfer | undefined

/**
 * 用途 限定助手答复草稿的发起方和接收方均是同一个单位、同一个运营者。
 * 参数 actor 为当前平台会话，unit 为已核对的办件登记单位。
 * 返回值 仅供内存比对的账号单位键，权限或范围不符时为空。
 */
export function replyOwner(actor: Session | null, unit: string) {
  if (!actor?.id || !unit.trim() || actor.mustChangePassword || actor.roleCode !== 'ROLE_OPERATOR' ||
      actor.portal !== 'operator' || actor.dataScope !== 'UNIT' || actor.subjectName !== unit ||
      !actor.pages?.includes('/operator/filings')) return ''
  return JSON.stringify([actor.id, actor.subjectId, unit])
}

/**
 * 用途 在同一标签页的原办件导航期间暂存不含填写值的答复建议，不写浏览器存储或地址。
 * 参数 owner 为运营者单位键，round 为已核验的退回轮次，proposals 为人工核对后可供带入的说明。
 * 返回值 导航失败或跳转目标改变时清除此批建议的函数。
 */
export function stageOperatorReplies(owner: string, round: PublicCorrectionRound, proposals: ReplyProposal[]) {
  const pending = { owner, round, proposals }
  transfer = pending
  return () => { if (transfer === pending) transfer = undefined }
}

/**
 * 用途 仅把待核的答复建议交给下一次打开的运营者详情页，正式轮次另行核实。
 * 参数 无。
 * 返回值 一次性提取的建议，普通导航时为空。
 */
export function takeOperatorReplies() {
  const pending = transfer
  transfer = undefined
  return pending
}

/**
 * 用途 仅接受当前送达的退回事件，保留无逐项要求的旧办件，拒绝损坏的逐项协议。
 * 参数 current 为当前办理范围、办件版本和倒序历史记录。
 * 返回值 本轮可用事项，旧办件没有事项，无效记录返回空值并阻止提交。
 */
function currentReplyEvent(current?: ReturnedFiling) {
  const latest = current?.history?.[0]
  if (!current || latest?.action !== 'return_for_correction' || latest.toStatus !== 'returned') return
  const items = latest.correctionItems
  if (items === undefined || (Array.isArray(items) && !items.length)) return { round: undefined }
  const round = publicCorrectionRound({
    filingId: current.filingId ?? current.key, returnVersion: latest.version,
    occurredAt: latest.occurredAt, items,
  }, current.version)
  if (round) return { round }
}

/**
 * 用途 把本页答复绑定到办理范围、原备案及退回版本，允许换件后更新办件版本。
 * 参数 read 为当前允许重提的退回备案及审核历史，历史读取失败时省略 history。
 * 参数 pending 为本次运营者导航携带的备选草稿，其他角色或普通访问时为空。
 * 返回值 当前退回要求、内存草稿、可提交的逐项答复和阻止提交的状态。
 */
export function useFilingReplies(read: () => ReturnedFiling | undefined, pending?: ReplyTransfer) {
  const filing = computed(read)
  const event = computed(() => currentReplyEvent(filing.value))
  const items = computed(() => event.value?.round?.items ?? [])
  const answers = ref<string[]>([])
  const suggestions = ref<string[]>([])
  const transferIssue = ref('')
  // 每次读回相同轮次保留输入，换件导致办件版本增加并不改变退回事件。
  watch(() => JSON.stringify([filing.value?.key, filing.value?.owner, event.value?.round]), () => {
    answers.value = items.value.map(() => '')
    suggestions.value = []
    transferIssue.value = ''
    const current = filing.value
    if (!current || !pending) return
    const incoming = pending
    pending = undefined
    if (!current.owner || current.owner !== incoming.owner ||
        !sameCorrectionRound(incoming.round, event.value?.round)) {
      transferIssue.value = '当前账号、办件或退回要求与助手草稿不一致，未带入任何答复。请核实最新公开要求。'
      return
    }
    for (const { itemIndex, reply } of incoming.proposals) {
      if (Number.isInteger(itemIndex) && items.value[itemIndex] && validCorrectionText(reply, correctionTextLimit)) {
        suggestions.value[itemIndex] = reply
      }
    }
  }, { immediate: true, flush: 'sync' })

  /**
   * 用途 按用户选择将本轮的一条建议填入空白答复，保留已填文字。
   * 参数 itemIndex 为审核发布顺序中的零起始序号。
   * 返回值 无，不触发正式提交。
   */
  function accept(itemIndex: number) {
    const draft = suggestions.value[itemIndex]
    if (!draft || answers.value[itemIndex] !== '') return
    answers.value[itemIndex] = draft
    suggestions.value[itemIndex] = ''
  }

  const response = computed<FilingCorrectionResponse | undefined>(() => {
    const returnVersion = event.value?.round?.returnVersion
    if (!returnVersion || !items.value.length || answers.value.length !== items.value.length
      || !answers.value.every(reply => validCorrectionText(reply, correctionTextLimit))) return
    return { returnVersion, answers: answers.value.map((reply, itemIndex) => ({
      itemIndex, reply: reply.trim(),
    })) }
  })
  // 仅在确认读取到空历史时兼容无留痕的旧办件。
  const unavailable = computed(() => Boolean(filing.value && filing.value.history?.length !== 0 && !event.value))
  const blocked = computed(() => unavailable.value || Boolean(items.value.length && !response.value))
  return reactive({ items, answers, response, unavailable, blocked, suggestions, accept, transferIssue })
}

/**
 * 用途 按类别归集全部正式附件，忽略接口返回顺序。
 * 参数 snapshot 为一次送审的不可变快照，旧版记录可能没有快照。
 * 返回值 每类附件到该类全部原件标识的映射。
 */
function filingMaterialIds(snapshot?: FilingSubmissionSnapshot) {
  const result = new Map<string, Set<string>>()
  for (const file of snapshot?.attachments ?? []) {
    const ids = result.get(file.kind) ?? new Set<string>()
    ids.add(file.id)
    result.set(file.kind, ids)
  }
  return result
}

/**
 * 用途 按正式送审清单中的同类附件标识，区分新增、替换、移除和未变更。
 * 参数 current 为本次材料快照，previous 为上一次提交快照，历史缺失时为空。
 * 返回值 可公开展示的材料清单及变更摘要，缺少上次快照时不推断差异。
 */
function filingMaterials(current: FilingSubmissionSnapshot, previous?: FilingSubmissionSnapshot) {
  const files = filingMaterialIds(current)
  const before = filingMaterialIds(previous)
  const lines = []
  for (const kind of new Set([...files.keys(), ...before.keys()])) {
    const label = kind === filingDocumentKind ? filingDocumentLabel : materials.filings[kind] ?? kind
    const oldIds = before.get(kind)
    const ids = files.get(kind)
    const change = !previous ? '' : !oldIds ? '新增' : !ids ? '移除'
      : ids.size === oldIds.size && [...ids].every(id => oldIds.has(id)) ? '沿用' : '替换'
    lines.push(change + label)
  }
  return lines.join('、') || '无附件'
}

/**
 * 用途 为倒序审核记录配对公开要求、相应答复及相邻送审材料。
 * 参数 history 为当前备案由新到旧的正式审核记录。
 * 返回值 按原记录位置对应的公开补正及送审摘要。
 */
export function filingReviewRounds(history: Review[]) {
  const returns = new Map<number, FilingCorrectionItem[]>()
  let previous: FilingSubmissionSnapshot | undefined
  return [...history].reverse().map(event => {
    if (event.action === 'return_for_correction' && event.version && event.correctionItems) {
      returns.set(event.version, event.correctionItems)
    }
    const response = event.correctionResponse
    const items = response ? returns.get(response.returnVersion) : event.correctionItems
    const replies = new Map(response?.answers.map(answer => [answer.itemIndex, answer.reply]))
    const materialSummary = event.submission && filingMaterials(event.submission, previous)
    if (event.action === 'submit') previous = event.submission
    return { items, replies, response, materialSummary, revision: event.submission?.materialRevision }
  }).reverse()
}
