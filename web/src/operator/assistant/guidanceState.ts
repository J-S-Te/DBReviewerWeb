import type { Guide, Values } from './fields.ts'

export const GUIDANCE_STATE_KEY = '_guidanceState'
export const GUIDANCE_STATE_VERSION = 1 as const
export const GUIDANCE_MAX_STEP = 5
export type DeferReason = 'later' | 'unclear'
export interface GuidanceDeferred { reason: DeferReason; basis: string }
/** 仅保存尚未采纳的访谈草稿及恢复位置，不代表正式字段值。 */
export interface GuidanceStateV1 {
  version: 1; taskId: string; objectIndex: number; sheetIndex: number; guideSignature: string;
  answers: Values; sources: Values; basis: Record<string, string>;
  /** 已人工采纳并清除草稿的字段仅保留“正式值”标记，不保存未确认答案。 */
  adopted: Record<string, string>;
  deferred: Record<string, GuidanceDeferred>; step: number;
}
export interface GuidanceExpected { taskId: string; objectIndex: number; sheetIndex: number; guides: Guide[] }
export interface GuidanceDecoded { state?: GuidanceStateV1; issue?: string; issueCode?: 'corrupt' | 'version' | 'task' | 'object' | 'sheet' | 'guide' }

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}
/**
 * 用途 将访谈和补正草稿绑定至当前指引，防止规则更新后误用旧答案。
 * 参数 guides 为当前平台下发的指引。
 * 返回值 能检测指引内容变化的签名。
 */
export function guideSignature(guides: Guide[]) {
  const relevant = guides.map(guide => ({
    fieldId: guide.fieldId, docType: guide.docType ?? '', section: guide.section ?? '',
    validatorRule: guide.validatorRule ?? null, showWhen: guide.showWhen ?? null, fact: guide.fact ?? '',
    contextFields: guide.contextFields ?? [], howToFill: guide.howToFill ?? '',
  }))
  return draftFingerprint(JSON.stringify(relevant))
}

/**
 * 用途 为草稿内的指引和图片生成轻量变更标记，仅用于提示复核。
 * 参数 text 为需要比较的完整文本。
 * 返回值 固定长度的变更标记，不用于完整性认证或正式附件核验。
 */
export function draftFingerprint(text: string) {
  let a = 0x811c9dc5, b = 0x9e3779b9
  for (let index = 0; index < text.length; index++) {
    const code = text.charCodeAt(index)
    a = Math.imul(a ^ code, 0x01000193) >>> 0
    b = Math.imul(b ^ code, 0x85ebca6b) >>> 0
    b = ((b << 13) | (b >>> 19)) >>> 0
  }
  return a.toString(16).padStart(8, '0') + b.toString(16).padStart(8, '0')
}

export function emptyGuidanceState(expected: GuidanceExpected, step = 0): GuidanceStateV1 {
  return { version: GUIDANCE_STATE_VERSION, taskId: expected.taskId, objectIndex: expected.objectIndex,
    sheetIndex: expected.sheetIndex, guideSignature: guideSignature(expected.guides),
    answers: {}, sources: {}, basis: {}, adopted: {}, deferred: {}, step }
}

/**
 * 用途 校验版本 1 访谈草稿是否仍属于当前任务、对象、表六和引导；严格白名单复制，不执行反序列化内容。
 * 参数 value 为已解析值，expected 为当前上下文。
 * 返回值 规范化副本或安全忽略原因；损坏、未知版本、错任务/对象/表六/引导均不返回可套用状态。
 */
export function validateGuidanceState(value: unknown, expected: GuidanceExpected): GuidanceDecoded {
  if (!isRecord(value)) return { issueCode: 'corrupt', issue: '访谈草稿已损坏或格式无效，已忽略；不会采用其中任何答案，重新作答可替换它。' }
  if (value.version !== GUIDANCE_STATE_VERSION) return { issueCode: 'version', issue: '访谈草稿版本不受支持，已忽略；不会套用其中任何答案或位置。' }
  if (typeof value.taskId !== 'string' || !expected.taskId || value.taskId !== expected.taskId) {
    return { issueCode: 'task', issue: '访谈草稿属于其他任务或缺少任务归属，已忽略；不会套用到当前任务。' }
  }
  if (!Number.isInteger(value.objectIndex) || value.objectIndex !== expected.objectIndex) {
    return { issueCode: 'object', issue: '访谈草稿属于其他定级对象或对象顺序已变化，已忽略；不会套用到当前对象。' }
  }
  if (!Number.isInteger(value.sheetIndex) || value.sheetIndex !== expected.sheetIndex) {
    return { issueCode: 'sheet', issue: '该访谈草稿属于同一对象的另一张表六，当前表六未套用；不会把数据项答案串到这张表六。切回原表六可重新查看。' }
  }
  if (typeof value.guideSignature !== 'string' || value.guideSignature !== guideSignature(expected.guides)) {
    return { issueCode: 'guide', issue: '当前访谈引导或选项规则已变化，旧访谈草稿已忽略；请按当前问题重新回答，不会自动采用旧答案。' }
  }
  if (!Number.isInteger(value.step) || Number(value.step) < 0 || Number(value.step) > GUIDANCE_MAX_STEP ||
      !isRecord(value.answers) || !isRecord(value.sources) || !isRecord(value.basis) || !isRecord(value.adopted) || !isRecord(value.deferred)) {
    return { issueCode: 'corrupt', issue: '访谈草稿结构不完整或步骤无效，已忽略；不会采用其中任何答案，重新作答可替换它。' }
  }
  const allowed = new Set(expected.guides.map(guide => guide.fieldId))
  const answers: Values = {}, sources: Values = {}, basis: Record<string, string> = {}, adopted: Record<string, string> = {}, deferred: Record<string, GuidanceDeferred> = {}
  const corrupt = (): GuidanceDecoded => ({ issueCode: 'corrupt', issue: '访谈草稿内容已损坏或含无法识别的字段，已整体忽略；不会采用其中任何答案，重新作答可替换它。' })
  const rawAnswers = value.answers, rawSources = value.sources, rawBasis = value.basis, rawAdopted = value.adopted, rawDeferred = value.deferred
  for (const [id, answer] of Object.entries(rawAnswers)) {
    if (!allowed.has(id) || typeof answer !== 'string' || !answer.trim() ||
        typeof rawSources[id] !== 'string' || typeof rawBasis[id] !== 'string') return corrupt()
    answers[id] = answer
    sources[id] = rawSources[id] as string
    basis[id] = rawBasis[id] as string
  }
  if (Object.keys(rawSources).some(id => !Object.hasOwn(answers, id) || typeof rawSources[id] !== 'string') ||
      Object.keys(rawBasis).some(id => !Object.hasOwn(answers, id) || typeof rawBasis[id] !== 'string')) return corrupt()
  for (const [id, answer] of Object.entries(rawAdopted)) {
    if (!allowed.has(id) || typeof answer !== 'string' || !answer.trim() || Object.hasOwn(answers, id)) return corrupt()
    adopted[id] = answer
  }
  for (const [id, entry] of Object.entries(rawDeferred)) {
    if (!allowed.has(id) || Object.hasOwn(answers, id) || Object.hasOwn(adopted, id) || !isRecord(entry) ||
        (entry.reason !== 'later' && entry.reason !== 'unclear') || typeof entry.basis !== 'string') return corrupt()
    deferred[id] = { reason: entry.reason, basis: entry.basis }
  }
  return { state: { version: GUIDANCE_STATE_VERSION, taskId: value.taskId, objectIndex: Number(value.objectIndex),
    sheetIndex: Number(value.sheetIndex), guideSignature: value.guideSignature, answers, sources, basis, adopted, deferred, step: Number(value.step) } }
}

/** 从平台字符串解析草稿；任何解析异常都转为可展示的忽略原因，绝不抛出到渲染链。 */
export function decodeGuidanceState(raw: string | undefined, expected: GuidanceExpected): GuidanceDecoded {
  if (raw === undefined || raw === '') return {}
  if (typeof raw !== 'string') return { issueCode: 'corrupt', issue: '访谈草稿存储格式无效，已忽略；不会采用其中任何答案。' }
  let parsed: unknown
  try { parsed = JSON.parse(raw) } catch {
    return { issueCode: 'corrupt', issue: '访谈草稿已损坏，无法解析，已忽略；不会采用其中任何答案，重新作答可替换它。' }
  }
  return validateGuidanceState(parsed, expected)
}
