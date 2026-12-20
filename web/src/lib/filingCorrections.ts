import { computed, reactive, ref, watch } from 'vue'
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

type ReturnedFiling = { key: string; version: number; history?: Review[] }

/**
 * 用途 把本页答复绑定到办理范围、原备案及退回版本，允许换件后更新办件版本。
 * 参数 read 为当前允许重提的退回备案及审核历史，历史读取失败时省略 history。
 * 返回值 当前退回要求、内存草稿、可提交的逐项答复和阻止提交的状态。
 */
export function useFilingReplies(read: () => ReturnedFiling | undefined) {
  const filing = computed(read)
  const event = computed(() => {
    const current = filing.value
    if (!current) return
    const latest = current.history?.[0]
    if (latest?.action !== 'return_for_correction' || latest.toStatus !== 'returned') return
    if (latest.correctionItems?.length && (!latest.version || !Number.isSafeInteger(latest.version)
      || latest.version < 1 || latest.version > current.version)) return
    return latest
  })
  const items = computed(() => event.value?.correctionItems ?? [])
  const answers = ref<string[]>([])
  // 只保留同一轮的本页输入，历史失效时不沿用旧答复或降级为无要求提交。
  watch([() => filing.value?.key, () => event.value?.version], () => {
    answers.value = items.value.map(() => '')
  }, { immediate: true, flush: 'sync' })

  const response = computed<FilingCorrectionResponse | undefined>(() => {
    const returnVersion = event.value?.version
    if (!returnVersion || !items.value.length || answers.value.length !== items.value.length
      || !answers.value.every(reply => validCorrectionText(reply, correctionTextLimit))) return
    return { returnVersion, answers: answers.value.map((reply, itemIndex) => ({
      itemIndex, reply: reply.trim(),
    })) }
  })
  // 仅在确认读取到空历史时兼容无留痕的旧办件。
  const unavailable = computed(() => Boolean(filing.value && filing.value.history?.length !== 0 && !event.value))
  const blocked = computed(() => unavailable.value || Boolean(items.value.length && !response.value))
  return reactive({ items, answers, response, unavailable, blocked })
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
