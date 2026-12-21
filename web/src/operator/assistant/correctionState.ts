import { levels, statuses } from '../../lib/domain.ts'
import {
  publicCorrectionRound, sameCorrectionRound, type PublicCorrectionRound,
} from '../../lib/filingCorrections.ts'
import { automatic } from './batch.ts'
import type { Guide, Values } from './fields.ts'
import { guideSignature } from './guidanceState.ts'
import { loadFiling, returnedOpinionRecord, type PortalFiling } from './portal.ts'

export const CORRECTION_STATE_KEY = '_correctionState'
export const CORRECTION_STATE_VERSION = 1 as const
const UUID = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i
const MAX_TEXT = 200000
const MAX_TASKS = 500
const MAX_LINKS = 100

/** 仅保存运营者接口可见的正式备案摘要；不含审核人、内部意见或其他未公开信息。 */
export interface CorrectionFiling {
  id: string; number: string; organizationName: string; systemName: string; status: string;
  level?: string; cancelledAt?: string;
}
export interface CorrectionTaskSnapshot {
  itemIndex?: number
  fieldId: string; quote: string; title: string; advice: string; confirmed: Values | null;
}
export interface CorrectionPlanSnapshot {
  round?: PublicCorrectionRound
  original: string; source: CorrectionFiling | null; opinionEventAt: string; before: Values; tasks: CorrectionTaskSnapshot[];
}
export interface AppliedCorrectionDifference { fieldId: string; before: string; after: string }
/** 平台任务对象保留键中的版本 1 补正草稿；正式状态、公开意见文本和时间均须恢复时重新核实。 */
export interface CorrectionStateV1 {
  opinionRound?: PublicCorrectionRound
  version: 1; taskId: string; objectIndex: number; sheetIndex: number; guideSignature: string;
  text: string; selected: CorrectionFiling | null; opinionSource: CorrectionFiling | null;
  opinionEventAt: string; plan: CorrectionPlanSnapshot | null;
  applied: AppliedCorrectionDifference[]; links: string[];
}
export interface CorrectionExpected {
  taskId: string; objectIndex: number; sheetIndex: number; guides: Guide[]; unit?: string;
}
export interface CorrectionDecoded {
  state?: CorrectionStateV1; issue?: string; issueCode?: 'corrupt' | 'version' | 'task' | 'object' | 'sheet' | 'guide' | 'scope';
}
export type CorrectionVerification =
  | { status: 'valid'; state: CorrectionStateV1 }
  | { status: 'stale' | 'unavailable'; state: CorrectionStateV1; code: 'formal_unavailable' | 'opinion_changed' | 'opinion_unavailable' | 'unavailable'; message: string }

function isRecord(value: unknown): value is Record<string, unknown> { return value !== null && typeof value === 'object' && !Array.isArray(value) }
function goodText(value: unknown, limit = MAX_TEXT): value is string { return typeof value === 'string' && value.length <= limit && !value.includes('\x00') }
function textMap(raw: unknown, allowed?: Set<string>): Values | null {
  if (!isRecord(raw)) return null
  const result: Values = {}
  for (const [id, value] of Object.entries(raw)) {
    if ((allowed && !allowed.has(id)) || !goodText(value)) return null
    result[id] = value
  }
  return result
}
function filingSummary(filing: PortalFiling): CorrectionFiling {
  return { id: filing.id, number: filing.number, organizationName: filing.organizationName, systemName: filing.systemName,
    status: filing.status, ...(filing.level ? { level: filing.level } : {}), ...(filing.cancelledAt ? { cancelledAt: filing.cancelledAt } : {}) }
}
export function correctionFilingSummary(filing: PortalFiling): CorrectionFiling { return filingSummary(filing) }
function readFiling(raw: unknown, unit?: string): { valid: boolean; value: CorrectionFiling | null } {
  if (raw === null) return { valid: true, value: null }
  if (!isRecord(raw) || typeof raw.id !== 'string' || !UUID.test(raw.id) || typeof raw.number !== 'string' || raw.number.length > 200 ||
      typeof raw.organizationName !== 'string' || !raw.organizationName.trim() || raw.organizationName.length > 500 ||
      typeof raw.systemName !== 'string' || !raw.systemName.trim() || raw.systemName.length > 500 ||
      typeof raw.status !== 'string' || !Object.hasOwn(statuses, raw.status)) return { valid: false, value: null }
  if (unit !== undefined && raw.organizationName !== unit) return { valid: false, value: null }
  if (raw.level !== undefined && (typeof raw.level !== 'string' || !Object.hasOwn(levels, raw.level))) return { valid: false, value: null }
  if (raw.cancelledAt !== undefined && !goodText(raw.cancelledAt, 200)) return { valid: false, value: null }
  return { valid: true, value: { id: raw.id, number: raw.number, organizationName: raw.organizationName, systemName: raw.systemName,
    status: raw.status, ...(raw.level ? { level: raw.level as string } : {}), ...(raw.cancelledAt ? { cancelledAt: raw.cancelledAt as string } : {}) } }
}

export function emptyCorrectionState(expected: CorrectionExpected): CorrectionStateV1 {
  return { version: CORRECTION_STATE_VERSION, taskId: expected.taskId, objectIndex: expected.objectIndex, sheetIndex: expected.sheetIndex,
    guideSignature: guideSignature(expected.guides), text: '', selected: null, opinionSource: null, opinionEventAt: '', plan: null, applied: [], links: [] }
}
export function isEmptyCorrectionState(state: CorrectionStateV1) {
  return !state.text.trim() && !state.selected && !state.opinionSource && !state.plan && !state.applied.length && !state.links.length
}

/**
 * 用途 校验版本 1 补正草稿的结构、任务/对象/表六/引导/单位归属；只复制白名单字段，绝不信任草稿中的正式状态或执行文本。
 * 参数 value 为已解析值，expected 为当前工作台上下文。
 * 返回值 规范化副本或安全忽略原因；不调用任何接口、不清除任何正式决定。
 */
export function validateCorrectionState(value: unknown, expected: CorrectionExpected): CorrectionDecoded {
  const corrupt = (): CorrectionDecoded => ({ issueCode: 'corrupt', issue: '补正草稿已损坏或含无法识别的字段，已忽略；不会套用到本页，也不会修改或清除正式案件。' })
  if (!isRecord(value)) return corrupt()
  if (value.version !== CORRECTION_STATE_VERSION) return { issueCode: 'version', issue: '补正草稿版本不受支持，已忽略；不会套用旧补正进度或位置。' }
  if (typeof value.taskId !== 'string' || !expected.taskId || value.taskId !== expected.taskId) {
    return { issueCode: 'task', issue: '补正草稿属于其他平台任务或缺少归属，已忽略；不会串用到当前任务。' }
  }
  if (!Number.isInteger(value.objectIndex) || value.objectIndex !== expected.objectIndex) {
    return { issueCode: 'object', issue: '补正草稿属于其他定级对象或对象顺序已变化，已忽略；不会串用到当前对象。' }
  }
  if (!Number.isInteger(value.sheetIndex) || value.sheetIndex !== expected.sheetIndex) {
    return { issueCode: 'sheet', issue: '补正草稿绑定同一对象的另一张表六，当前表未套用；切回原表六可重新核实，不会串用数据项任务。' }
  }
  if (typeof value.guideSignature !== 'string' || value.guideSignature !== guideSignature(expected.guides)) {
    return { issueCode: 'guide', issue: '当前引导、字段位置或选项规则已变化，旧补正草稿已忽略；不会自动映射到新的字段或正式决定。' }
  }
  if (!goodText(value.text) || typeof value.opinionEventAt !== 'string' || value.opinionEventAt.length > 200) return corrupt()
  const selected = readFiling(value.selected, expected.unit)
  const opinionSource = readFiling(value.opinionSource, expected.unit)
  if (!selected.valid || !opinionSource.valid) return { issueCode: 'scope', issue: '补正草稿关联的正式备案不属于当前账号单位，已忽略；请重新选择本单位公开退回记录。' }
  const opinionRound = publicCorrectionRound(value.opinionRound)
  if (value.opinionRound !== undefined && (!opinionRound || opinionRound.filingId !== opinionSource.value?.id ||
      opinionRound.occurredAt !== value.opinionEventAt)) return corrupt()
  const allowed = new Set(expected.guides.map(guide => guide.fieldId))
  let plan: CorrectionPlanSnapshot | null = null
  if (value.plan !== null) {
    if (!isRecord(value.plan) || !goodText(value.plan.original) || typeof value.plan.opinionEventAt !== 'string' ||
        value.plan.opinionEventAt.length > 200 || !Array.isArray(value.plan.tasks) ||
        value.plan.tasks.length > MAX_TASKS) return corrupt()
    const before = textMap(value.plan.before, allowed)
    const source = readFiling(value.plan.source, expected.unit)
    if (!before || !source.valid) return source.valid ? corrupt() : { issueCode: 'scope', issue: '补正草稿关联的正式备案不属于当前账号单位，已忽略。' }
    const round = publicCorrectionRound(value.plan.round)
    if (value.plan.round !== undefined && (!round || round.filingId !== source.value?.id ||
        round.occurredAt !== value.plan.opinionEventAt || value.plan.tasks.length !== round.items.length)) {
      return corrupt()
    }
    const tasks: CorrectionTaskSnapshot[] = []
    for (const task of value.plan.tasks) {
      if (!isRecord(task) || typeof task.fieldId !== 'string' || (task.fieldId !== '' && task.fieldId !== 'external' && !allowed.has(task.fieldId)) ||
          !goodText(task.quote) || !goodText(task.title, 2000) || !goodText(task.advice, 10000)) return corrupt()
      const itemIndex = round ? tasks.length : undefined
      const item = round?.items[tasks.length]
      if (task.itemIndex !== itemIndex || automatic.test(task.fieldId) ||
          (item && (task.quote !== item.requirement || task.title !== item.target || task.advice))) return corrupt()
      let confirmed: Values | null = null
      if (task.confirmed !== null) { confirmed = textMap(task.confirmed, allowed); if (!confirmed) return corrupt() }
      tasks.push({ fieldId: task.fieldId, quote: task.quote, title: task.title, advice: task.advice,
        ...(round ? { itemIndex } : {}), confirmed })
    }
    if (source.value && !value.plan.opinionEventAt.trim()) return corrupt()
    plan = { original: value.plan.original, source: source.value, opinionEventAt: value.plan.opinionEventAt,
      ...(round ? { round } : {}), before, tasks }
  }
  if (!Array.isArray(value.applied) || value.applied.length > MAX_TASKS || !Array.isArray(value.links) || value.links.length > MAX_LINKS) return corrupt()
  const applied: AppliedCorrectionDifference[] = []
  for (const item of value.applied) {
    if (!isRecord(item) || typeof item.fieldId !== 'string' || !allowed.has(item.fieldId) || !goodText(item.before) || !goodText(item.after)) return corrupt()
    applied.push({ fieldId: item.fieldId, before: item.before, after: item.after })
  }
  const links: string[] = []
  for (const id of value.links) {
    if (typeof id !== 'string' || !UUID.test(id) || links.includes(id)) return corrupt()
    links.push(id)
  }
  if (opinionSource.value && !value.opinionEventAt.trim()) return corrupt()
  return { state: { version: CORRECTION_STATE_VERSION, taskId: value.taskId, objectIndex: expected.objectIndex, sheetIndex: expected.sheetIndex,
    guideSignature: value.guideSignature, text: value.text, selected: selected.value, opinionSource: opinionSource.value,
    opinionEventAt: value.opinionEventAt, ...(opinionRound ? { opinionRound } : {}), plan, applied, links } }
}

export function decodeCorrectionState(raw: string | undefined, expected: CorrectionExpected): CorrectionDecoded {
  if (raw === undefined || raw === '') return {}
  if (typeof raw !== 'string') return { issueCode: 'corrupt', issue: '补正草稿存储格式无效，已忽略；不会套用旧进度。' }
  let parsed: unknown
  try { parsed = JSON.parse(raw) } catch { return { issueCode: 'corrupt', issue: '补正草稿已损坏，无法解析，已忽略；不会采用其中任何内容或修改正式案件。' } }
  return validateCorrectionState(parsed, expected)
}

/**
 * 用途 恢复时仅以草稿保存的正式 id 向当前账号单位重新读取备案和公开退回事件，核验仍可补正且是同一轮公开意见。
 * 参数 saved 为已通过结构/归属校验的草稿，expected 提供当前单位上下文，signal 可取消过期恢复。
 * 返回值 已验证的最新摘要与草稿；无法核实或状态/意见已变时返回只读降级原因，不修改任何正式决定。
 */
export async function revalidateCorrectionState(saved: CorrectionStateV1, expected: CorrectionExpected, signal: AbortSignal): Promise<CorrectionVerification> {
  const unit = expected.unit ?? ''
  if (!unit) return { status: 'stale', state: saved, code: 'unavailable', message: '当前会话不能确认运营者单位，补正草稿已降级为只读；不会自动采用或修改正式案件。' }
  const ids = Array.from(new Set([saved.selected?.id, saved.plan?.source?.id, saved.opinionSource?.id].filter((id): id is string => !!id)))
  if (!ids.length) return { status: 'valid', state: saved }
  const loaded = new Map<string, PortalFiling>()
  try {
    for (const id of ids) loaded.set(id, await loadFiling(unit, id, signal))
  } catch (error) {
    if (signal.aborted) throw error
    return { status: 'unavailable', state: saved, code: 'unavailable', message: '无法从当前账号单位重新核实关联备案及公开退回记录，旧补正草稿已降级为只读；不会自动采用、写入或清除平台正式决定。请检查权限或网络后重试，或重新选择退回记录。' }
  }
  const checks: { id: string; text: string; occurredAt: string; round?: PublicCorrectionRound }[] = []
  if (saved.plan?.source) checks.push({ id: saved.plan.source.id, text: saved.plan.original,
    occurredAt: saved.plan.opinionEventAt, round: saved.plan.round })
  if (saved.opinionSource) checks.push({ id: saved.opinionSource.id, text: saved.text,
    occurredAt: saved.opinionEventAt, round: saved.opinionRound })
  const refreshed = (): CorrectionStateV1 => ({ ...saved,
    selected: saved.selected ? filingSummary(loaded.get(saved.selected.id)!) : null,
    opinionSource: saved.opinionSource ? filingSummary(loaded.get(saved.opinionSource.id)!) : null,
    plan: saved.plan ? { ...saved.plan, source: saved.plan.source ? filingSummary(loaded.get(saved.plan.source.id)!) : null } : null })
  const records = new Map<string, Awaited<ReturnType<typeof returnedOpinionRecord>>>()
  for (const check of checks) {
    const latest = loaded.get(check.id)!
    if (latest.status !== 'returned' || latest.cancelledAt) {
      const status = latest.cancelledAt ? '已注销' : (statuses[latest.status as keyof typeof statuses] ?? latest.status)
      return { status: 'stale', state: refreshed(), code: 'formal_unavailable', message: '关联备案当前状态为“' + status + '”，不再是可继续补正的退回案件。旧补正草稿已冻结为只读，不会自动采用、写入或清除平台正式决定；请核对办理页或重新选择。' }
    }
    let current = records.get(check.id)
    if (!current) {
      try { current = await returnedOpinionRecord(latest, signal); records.set(check.id, current) } catch (error) {
        if (signal.aborted) throw error
        return { status: 'stale', state: refreshed(), code: 'opinion_unavailable', message: '关联备案已不是当前可读取的公开退回轮次，旧补正草稿已降级为只读；不会自动清除正式决定或继续套用旧意见。请重新选择公开退回记录。' }
      }
    }
    if (current.comment !== check.text || !check.occurredAt || current.occurredAt !== check.occurredAt ||
        (check.round && !sameCorrectionRound(check.round, current.round))) {
      return { status: 'stale', state: refreshed(), code: 'opinion_changed', message: '公开退回意见或退回轮次已更新，旧补正计划不能确认仍对应当前意见，已降级为只读；不会自动采用、覆盖或清除正式决定。请重新载入最新公开退回意见后人工核对。' }
    }
  }
  return { status: 'valid', state: refreshed() }
}