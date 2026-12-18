import { applicableDetails, checkedWordDetails, layoutIDs, topologyID, wordTitle } from './wordDetails.ts'
import { automatic, packet, type NumberedPage } from './batch.ts'
import {
  assistantRequest, conflictingObjects, inactiveFields, proofData, proofIDs, type Guide, type Values,
} from './fields.ts'

export const importLimit = 12 * 1024 * 1024
export const previewLabels = { docx: '备案表 DOCX', doc: '备案表 DOC', report: '定级报告 DOCX' }
export type MaterialKind = keyof typeof previewLabels
export interface MaterialWarning {
  message: string
  fieldId?: string
  sheetIndex?: number
}

const invalid = '材料识别结果与当前指引不匹配，请核实原件并重试。'

/**
 * 用途 防止异常响应丢失需要用户核对的提示。
 * 参数 messages 为本次识别结果的警告。
 * 返回值 无，缺失或类型错误时拒绝展示为已完成。
 */
function checkWarnings(messages: string[]) {
  if (!Array.isArray(messages) || messages.some(message => typeof message !== 'string')) {
    throw new Error('未收到完整的核对提示，请重试。')
  }
}

/**
 * 用途 限定当前版本的可导入字段，图片、文字和追加表六各用自己的范围。
 * 参数 entries 为识别值，allowed 为可用编号，type 为结果中的数据来源。
 * 返回值 不含空白及自动张次的字段，跨范围或格式不符时拒绝本次导入。
 */
function candidates(entries: Values, allowed: Set<string>, type: 'main' | 'proof' | 'sheet'): Values {
  if (!entries || typeof entries !== 'object' || Array.isArray(entries)) throw new Error(invalid)
  const valid = Object.entries(entries).filter(([id, value]) => {
    if (!allowed.has(id) || typeof value !== 'string' ||
        (type === 'sheet' && !id.startsWith('form_t6_')) ||
        (type === 'proof') !== proofIDs.includes(id) ||
        (type === 'proof') !== proofData.test(value)) throw new Error(invalid)
    return !automatic.test(id) && value.trim()
  })
  return Object.fromEntries(valid)
}

/**
 * 用途 在内网识别本地或授权历史原件，展示差异前不修改草稿。
 * 参数 file 为原始材料，guides 为当前指引，values 为当前草稿，signal 为中止信号，
 *      previous 为当前对象已有的附加内容。
 * 返回值 逐栏差异、可追加的表六和识别提示，异常材料或响应抛出错误。
 */
export async function importMaterials(
  file: File, guides: Guide[], values: Values, signal: AbortSignal, previous: Values = {},
) {
  if (!/\.(docx?|zip)$/i.test(file.name) || !file.size || file.size > importLimit) {
    throw new Error('请选择不超过 12 MiB 的非空 DOC、DOCX 或 ZIP 材料包。')
  }
  const result = await assistantRequest('import', file, signal)
  checkWarnings(result.warnings)
  const allowed = new Set(guides.map(item => item.fieldId))
  const source = {
    ...candidates(result.fieldValues, allowed, 'main'),
    ...candidates(result.proofImages ?? {}, allowed, 'proof'),
  }
  const details = checkedWordDetails(result.wordDetails)
  const active = applicableDetails(details, guides, source)
  const sheets = result.additionalDataSheets ?? []
  if (!Array.isArray(sheets) || sheets.length > 99) throw new Error(invalid)
  // 每张追加表六都是新草稿，不得借用当前张或相邻张的上级选项。
  const warnings = [...result.warnings]
  const sheetGuides = guides.filter(g => g.fieldId.startsWith('form_t6_'))
  const additional = sheets.flatMap((sheet, index) => {
    const data = candidates(sheet, allowed, 'sheet')
    const hidden = inactiveFields(sheetGuides, data)
    const skipped = sheetGuides.filter(g => hidden.has(g.fieldId) && data[g.fieldId])
    if (skipped.length) {
      const names = skipped.map(g => g.section).join('、')
      warnings.push(`原件第 ${index + 2} 张表六未满足上级条件，不带入${names}。`)
      for (const g of skipped) delete data[g.fieldId]
    }
    return Object.keys(data).length ? [{ index, values: data }] : []
  })
  const changes = guides.flatMap(({ fieldId, section, fact }) => {
    const before = values[fieldId] ?? ''
    const after = source[fieldId]
    if (!after || before === after) return []
    return [{ fieldId, section, before, after, image: proofIDs.includes(fieldId),
      verify: Boolean(fact?.toLowerCase().endsWith('level')) }]
  })
  const extra = Object.entries(details).flatMap(([fieldId, after]) => {
    const section = wordTitle(fieldId, guides)
    if (!active[fieldId]) {
      warnings.push(section + '在原件中未选中对应选项，不带入。')
      return []
    }
    const before = previous[fieldId] ?? ''
    return before === after ? [] : [{
      fieldId, section, before, after, image: fieldId === topologyID, verify: false,
    }]
  })
  return { changes: [...extra, ...changes], additional, warnings, details: active, previous }
}

/**
 * 用途 按本次勾选后形成的草稿判断条件，确认计数和实际写入共用同一结果。
 * 参数 result 为识别差异，ids 和 sheets 为所选字段及追加张索引，guides 为有序指引，
 *      current 为当前对象及本张表六的原稿，carry 为对旧附加项的明确选择。
 * 返回值 可写差异、原序追加张及本次不适用的差异和原因，保留原稿中的旧值。
 */
export function materialSelection(
  result: Awaited<ReturnType<typeof importMaterials>>, ids: string[], sheets: number[],
  guides: Guide[], current: Values, carry?: 'keep' | 'remove',
): {
  delta: Values; excluded: Map<string, string>; additional: Values[]
  reconsider?: string[]; removed?: string[]; wordDetails?: Values
} {
  const chosen = new Set(ids)
  const delta: Values = {}
  const picked: Values = {}
  for (const item of result.changes) {
    if (!chosen.has(item.fieldId)) continue
    if (Object.hasOwn(result.details, item.fieldId)) picked[item.fieldId] = item.after
    else delta[item.fieldId] = item.after
  }
  const combined = { ...current, ...delta }
  const active = applicableDetails(result.details, guides, combined)
  const hidden = inactiveFields(guides, combined)
  const index = new Map(guides.map(g => [g.fieldId, g]))
  const excluded = new Map<string, string>()
  for (const { fieldId, section } of result.changes) {
    if (result.details[fieldId] && !active[fieldId]) {
      delete picked[fieldId]
      excluded.set(fieldId, '请先选中「' + section.replace('互联备注', '互联情况') + '」')
    }
    if (!hidden.has(fieldId)) continue
    delete delta[fieldId]
    const when = index.get(fieldId)!.showWhen!
    const parent = index.get(when.fieldId)?.section ?? '上级栏目'
    const options = [when.option, ...(when.alternatives ?? [])].join('、')
    excluded.set(fieldId, `仅「${parent}」选中「${options}」时适用`)
  }
  const additional = result.additional.filter(item => sheets.includes(item.index)).map(item => item.values)
  const base = { delta, excluded, additional }
  if (!Object.keys(result.previous).length && !Object.keys(result.details).length) return base

  // 先按本次勾选计算条件项，避免因不适用的下级为空而禁用整份原件版式。
  for (const layout of layoutIDs) {
    if (!result.details[layout]) continue
    const form = layout === 'form_layout'
    const partial = result.changes.some(({ fieldId }) =>
      fieldId.startsWith(form ? 'form_' : 'report_') && !layoutIDs.includes(fieldId) &&
      !excluded.has(fieldId) && !chosen.has(fieldId))
    if (!partial && (!form || additional.length === result.additional.length)) continue
    delete picked[layout]
    excluded.set(layout, form
      ? '请先勾选备案表全部适用差异和追加表六'
      : '请先勾选定级报告全部适用差异')
  }
  const retained = applicableDetails(result.previous, guides, combined)
  const removed = Object.keys(result.previous).filter(id => !retained[id])
  const selected = [...Object.keys(delta), ...Object.keys(picked)]
  const report = selected.some(id => id.startsWith('report_'))
  const form = additional.length || selected.some(id => id.startsWith('form_'))
  const conflict = selected.some(id => index.get(id)?.fact === 'object') && conflictingObjects(index, combined)
  const reconsider = Object.keys(retained).filter(id => !picked[id] && retained[id] !== active[id] &&
    (conflict || (id.startsWith('report_') ? report : form)))
  if (carry === 'remove') {
    for (const id of reconsider) delete retained[id]
  }
  return { ...base, reconsider, removed, wordDetails: { ...retained, ...picked } }
}

/**
 * 用途 按当前适用条件分开准备云平台及大数据平台证明，不传递未选图片或联系人等信息。
 * 参数 guides 为现行指引，values 为当前对象草稿。
 * 返回值 每张适用证明的核对材料与关联栏位，缺图或原有文件名用空图片表示。
 */
export function proofChecks(guides: Guide[], values: Values) {
  const inactive = inactiveFields(guides, values)
  return guides.filter(item => proofIDs.includes(item.fieldId) && !inactive.has(item.fieldId))
    .map(({ fieldId, section }) => {
      const prefix = fieldId.slice(0, -'proof'.length)
      const image = values[fieldId] ?? ''
      const references = [
        { key: 'platform', label: '平台名称', id: prefix + 'name' },
        { key: 'number', label: '平台备案编号', id: prefix + 'filing_number' },
        { key: 'level', label: '平台安全等级', id: prefix + 'level' },
      ].map(item => ({ ...item, value: values[item.id]?.trim() ?? '' }))
      return { fieldId, section, references, image: proofData.test(image) ? image : '' }
    })
}

/**
 * 用途 只提交选中的单张证明与三项平台信息，并把识别风险关联到对应填写栏。
 * 参数 check 为当前选中的证明及比对值，signal 为关闭面板时的中止信号。
 * 返回值 识别文字和核对提示，缺图或响应异常时抛出错误。
 */
export async function readProof(check: ReturnType<typeof proofChecks>[number], signal: AbortSignal) {
  const { fieldId, image, references } = check
  if (!proofIDs.includes(fieldId) || !proofData.test(image)) throw new Error('请先上传对应的证明图片。')
  const body = { fieldId, image, ...Object.fromEntries(references.map(item => [item.key, item.value])) }
  const { text, warnings } = await assistantRequest('ocr', body, signal)
  if (typeof text !== 'string') throw new Error('识别结果不完整，请重新核对。')
  checkWarnings(warnings)
  return {
    text, warnings: warnings.map(message => ({
      message, fieldId: references.find(item => message.includes(item.label))?.id ?? fieldId,
    })),
  }
}

/**
 * 用途 按正式导出数据请求所选文档的 PDF 预览，按完整栏名关联版式提示。
 * 参数 kind 为目标文档格式，pages 为当前对象适用页面，guides 为指引，signal 为中止信号。
 * 返回值 本次 PDF 及含字段、页序的版式提示，无法明确定位的只展示原文。
 */
export async function previewMaterials(
  kind: MaterialKind, pages: NumberedPage[], guides: Guide[], signal: AbortSignal,
) {
  const body = packet(pages, [], true)
  const result = await assistantRequest('preview', body, signal, false, kind)
  const fields = [...guides].sort((a, b) => b.section.length - a.section.length)
  const warnings: MaterialWarning[] = result.warnings.map(message => {
    const prefix = message.match(/^第 (\d+) 张/)
    const text = message.slice(prefix?.[0].length ?? 0)
    const guide = fields.find(item => text.startsWith(item.section + ' '))
    if (!guide || automatic.test(guide.fieldId)) return { message }
    if (!guide.fieldId.startsWith('form_t6_')) return { message, fieldId: guide.fieldId }
    const sheetIndex = prefix ? Number(prefix[1]) - 1 : 0
    return pages[sheetIndex] ? { message, fieldId: guide.fieldId, sheetIndex } : { message }
  })
  return { blob: result.blob, warnings }
}
