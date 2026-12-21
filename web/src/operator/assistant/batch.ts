import {
  assistantRequest, checkedReport, decodeDraft, encodeDraft, inactiveFields, proofData, proofIDs,
  type Guide, type PendingChecks, type Values,
} from './fields.ts'
import { applicableDetails, checkedWordDetails, linksID, note } from './wordDetails.ts'
import type { GuidanceStateV1 } from './guidanceState.ts'
import type { CorrectionStateV1 } from './correctionState.ts'

interface Page {
  values: Values
  pending: PendingChecks
}
interface Subject extends Page {
  wordDetails?: Values
  /** 仅平台任务保存的未确认访谈草稿；旧本机草稿不持久化此元数据。 */
  guidanceState?: GuidanceStateV1
  /** 尚不能识别/校验的原始平台草稿，原样保留到重新作答替换，绝不套用。 */
  guidanceRaw?: string
  /** 平台任务当前对象的版本 1 补正草稿；只保存前端进度与公开信息摘要，不写正式字段。 */
  correctionState?: CorrectionStateV1
  /** 尚未校验/恢复的原始补正草稿，原样保留至用户重新操作替换，绝不直接套用。 */
  correctionRaw?: string
  sheets: Page[]
  current: number
}
export interface Batch {
  shared: Page
  objects: Subject[]
  selected: number
}
export interface NumberedPage extends Page {
  wordDetails?: Values
  slot: number
}
export type SkippedOption = { fieldId: string; sheetIndex?: number }

export const automatic = /^form_t[2-6]_(?:index|total)$/
const sharedField = /^form_(?:cover|t1)_/
const dataField = /^form_t6_/

/**
 * 用途 为每张表分配独立的填写值与检查记录。
 * 参数 无。
 * 返回值 空白页。
 */
export function newPage(): Page {
  return { values: {}, pending: {} }
}

/**
 * 用途 新增单个定级对象，预留一张空白数据表。
 * 参数 无。
 * 返回值 未填写、未占用张次的对象。
 */
export function newObject(): Subject {
  return { ...newPage(), sheets: [newPage()], current: 0 }
}

/**
 * 用途 创建本账号和单位的一批材料。
 * 参数 无。
 * 返回值 共享封面和表一的空白批次。
 */
export function newBatch(): Batch {
  return { shared: newPage(), objects: [newObject()], selected: 0 }
}

/**
 * 用途 将编辑和 AI 检查限定在字段所属的单位、定级对象或数据类别。
 * 参数 batch 为当前批次，id 为指引中的字段编号。
 * 返回值 对应的可写草稿部分。
 */
export function batchPart(batch: Batch, id: string): Page {
  if (sharedField.test(id)) return batch.shared
  const obj = batch.objects[batch.selected]!
  return dataField.test(id) ? obj.sheets[obj.current]! : obj
}

/**
 * 用途 恢复旧版单份草稿与多对象批次，按对象校验 Word 附加项并隔离可编辑栏位。
 * 参数 raw 为浏览器缓存，guides 为已加载的字段目录。
 * 返回值 可编辑批次，结构损坏时拒绝静默覆盖。
 */
export function readBatch(raw: string | null, guides: Guide[]): Batch {
  const stored = JSON.parse(raw ?? '{}')
  const fields = guides.filter(g => !automatic.test(g.fieldId))
  const shared = fields.filter(g => sharedField.test(g.fieldId))
  const data = fields.filter(g => dataField.test(g.fieldId))
  const own = fields.filter(g => !sharedField.test(g.fieldId) && !dataField.test(g.fieldId))
  /**
   * 用途 恢复指定范围的字段及风险标记。
   * 参数 source 为已序列化的局部草稿，allowed 为该部分的指引。
   * 返回值 当前范围的草稿。
   */
  function read(source: string, allowed: Guide[]): Page {
    if (typeof source !== 'string') throw new Error('批次草稿格式错误')
    const pending: PendingChecks = {}
    return { values: decodeDraft(source, allowed, pending), pending }
  }
  if (stored?._batch !== 1) {
    const source = raw ?? '{}'
    const entry = read(source, own)
    const sheet = read(source, data)
    for (const risk of Object.values(entry.pending)) {
      if (risk.sources?.some(key => dataField.test(key))) {
        risk.sourceSheet = risk.slot === -1 ? {} : sheet.values
      }
    }
    return {
      shared: read(source, shared),
      objects: [{ ...entry, current: 0, sheets: [sheet] }],
      selected: 0,
    }
  }
  if (!Array.isArray(stored.objects) || !Number.isInteger(stored.selected) ||
      !stored.objects[stored.selected]) throw new Error('批次缺少当前对象')
  const objects = stored.objects.map((item: {
    main: string; current: number; sheets: string[]; wordDetails?: Values
  }) => {
    if (!Array.isArray(item.sheets) || !Number.isInteger(item.current) ||
        !item.sheets[item.current]) throw new Error('对象缺少当前数据表')
    const entry = read(item.main, own)
    const sheets = item.sheets.map(s => read(s, data))
    for (const risk of Object.values(entry.pending)) {
      if (risk.slot === undefined) continue
      risk.sourceSheet = sheets[risk.slot]?.values ?? {}
      if (!sheets[risk.slot]) risk.edited = true
    }
    const details = checkedWordDetails(item.wordDetails)
    return { ...entry, current: item.current, sheets,
      ...(Object.keys(details).length ? { wordDetails: details } : {}) }
  })
  return { shared: read(stored.shared, shared), selected: stored.selected, objects }
}

/**
 * 用途 在一次本机写入中保存批次，无附加项的单对象单张仍使用旧版扁平格式，排除自动张次。
 * 参数 batch 为当前账号的所有草稿部分。
 * 返回值 不含模型回执和历史快照的 JSON。
 */
export function saveBatch(batch: Batch): string {
  const one = batch.objects[0]!
  if (batch.objects.length === 1 && one.sheets.length === 1 && !Object.keys(one.wordDetails ?? {}).length) {
    const sheet = one.sheets[0]!
    return encodeDraft({ ...batch.shared.values, ...one.values, ...sheet.values },
      { ...batch.shared.pending, ...one.pending, ...sheet.pending }, [sheet.values])
  }
  return JSON.stringify({
    _batch: 1, selected: batch.selected, shared: encodeDraft(batch.shared.values, batch.shared.pending),
    objects: batch.objects.map(o => ({
      ...(Object.keys(o.wordDetails ?? {}).length ? { wordDetails: o.wordDetails } : {}),
      current: o.current, main: encodeDraft(o.values, o.pending, o.sheets.map(s => s.values)),
      sheets: o.sheets.map(s => encodeDraft(s.values, s.pending)),
    })),
  })
}

/**
 * 用途 忽略只含空白的预留页，保留有未解决风险的清空页供复核。
 * 参数 page 为一个对象的专属部分或一张表六。
 * 返回值 该部分是否需要随材料保留。
 */
function started(page: Page) {
  return Object.keys(page.pending).length > 0 || Object.values(page.values).some(v => v.trim())
}

/**
 * 用途 为编号、预检与下载派生适用内容，保留原稿值和风险以便改选后恢复。
 * 参数 page 为未过滤的一页，guides 为该页适用的指引。
 * 返回值 当前适用的字段与检查，原始对象引用仅用于跟踪跨表风险。
 */
function applicablePage(page: Page, guides: Guide[]) {
  const inactive = inactiveFields(guides, page.values)
  const values = { ...page.values }
  const pending = { ...page.pending }
  for (const id of inactive) {
    delete values[id]
    delete pending[id]
  }
  return { values, pending, source: page.values, inactive }
}

/**
 * 用途 按对象和适用内容连续编号，首张携带当前对象的 Word 附加项供排版。
 * 参数 batch 为单位批次，guides 为本版完整指引。
 * 返回值 当前对象的填写值与各张表六对应的槽位，未填预留页不参与导出。
 */
export function numberedPages(batch: Batch, guides: Guide[]): NumberedPage[] {
  const sheetGuides = guides.filter(g => dataField.test(g.fieldId))
  const shared = applicablePage(batch.shared, guides)
  const all = batch.objects.map(o => ({
    ...applicablePage(o, guides), current: o.current,
    sheets: o.sheets.map(sheet => applicablePage(sheet, sheetGuides)),
  }))
  const current = all[batch.selected]!
  const sheets = all.flatMap(o => o.sheets.filter(started))
  const numbered: Values = {}
  const objects = all.filter(o => started(o) || o.sheets.some(started))
  const technology = objects.filter(({ values: v }) => v.form_t2_03_technology?.trim() ||
    Object.entries(v).some(([id, value]) => /^form_t4_.*_used$/.test(id) && value === '是'))
  const submissions = objects.filter(({ values: v, inactive }) => {
    if (guides.some(g => g.fieldId === 'form_t5_index' && g.showWhen)) return !inactive.has('form_t5_index')
    const level = v.form_t3_03_level || v.report_conclusion_level || v.report_summary_level
    return level ? ['第三级', '第四级', '第五级'].includes(level) :
      Object.entries(v).some(([id, value]) => /^form_t5_.*_provided$/.test(id) && value === '有')
  })
  for (const [n, list] of [[2, objects], [3, objects], [4, technology], [5, submissions]] as const) {
    if (!list.includes(current)) continue
    numbered[`form_t${n}_index`] = String(list.indexOf(current) + 1)
    numbered[`form_t${n}_total`] = String(list.length)
  }
  const filled = current.sheets.filter(started)
  const selected = filled.length ? filled : [current.sheets[current.current]!]
  const details = applicableDetails(batch.objects[batch.selected]!.wordDetails ?? {}, guides, current.values)
  const pages = selected.map((page, i) => {
    const index = sheets.indexOf(page)
    const values: Values = { ...page.values }
    if (index >= 0) {
      values.form_t6_index = String(index + 1)
      values.form_t6_total = String(sheets.length)
    }
    return {
      slot: current.sheets.indexOf(page),
      ...(!i && Object.keys(details).length ? { wordDetails: details } : {}),
      values: i ? values : { ...shared.values, ...current.values, ...numbered, ...values },
      pending: i ? { ...page.pending } : { ...shared.pending, ...current.pending, ...page.pending },
    }
  })
  // 报告的提示始终保存在所属对象。只在预检副本中按本次实际关联的数据表定位。
  for (const [id, risk] of Object.entries(current.pending)) {
    if (!risk.sourceSheet) continue
    const index = selected.findIndex(page => page.source === risk.sourceSheet)
    if (index > 0) {
      delete pages[0]!.pending[id]
      pages[index]!.pending[id] = risk
    } else if (index < 0) {
      pages[0]!.pending[id] = {
        ...risk, edited: true, sources: risk.sources?.filter(key => !dataField.test(key)),
      }
    }
  }
  return pages
}

/**
 * 用途 统一生成当前对象预检与导出的请求，按张排除已解释过的无效选框及对应互联备注。
 * 参数 pages 为当前对象的编号结果，skip 为已提示的无效选框，
 *      download 表示预览或下载时附带证明图及 Word 附加项。
 * 返回值 含首张表六与可选后续表六的请求体，无其他对象内容或草稿元数据。
 */
export function packet(pages: NumberedPage[], skip: SkippedOption[] = [], download = false) {
  const copies = pages.map(p => ({ ...p.values }))
  for (const { fieldId, sheetIndex = 0 } of skip) delete copies[sheetIndex]![fieldId]
  const [first, ...additionalDataSheets] = copies
  const fieldValues = first!
  const proofImages: Values = {}
  for (const id of proofIDs) {
    const raw = fieldValues[id]
    if (download && raw && proofData.test(raw)) proofImages[id] = raw
    delete fieldValues[id]
  }
  const wordDetails = download ? { ...pages[0]!.wordDetails } : {}
  // 多个已填对象共用连续张次，避免单份原件的印刷张次与本批次冲突。
  if (Number(fieldValues.form_t2_total) > 1) delete wordDetails.form_layout
  if (!fieldValues[linksID]) {
    for (const id of Object.keys(wordDetails)) if (note.test(id)) delete wordDetails[id]
  }
  return {
    ...(Object.keys(wordDetails).length ? { wordDetails } : {}),
    fieldValues, ...(additionalDataSheets.length ? { additionalDataSheets } : {}),
    ...(download ? { formFormat: 'doc+docx', proofImages } : {}),
  }
}

/**
 * 用途 为本栏核对与导出预检提供相同的规则报告，只访问内网平台。
 * 参数 pages 为已过滤并编号的当前对象，guides 为指引索引，signal 用于取消过期请求。
 * 返回值 经范围校验并合并当前适用风险的报告，请求或契约异常时抛错。
 */
export async function reviewPages(pages: NumberedPage[], guides: Map<string, Guide>, signal: AbortSignal) {
  const report = await assistantRequest('preflight', packet(pages), signal)
  const result = checkedReport(report, guides, pages[0]!.pending, pages.slice(1).map(page => page.pending))
  for (const fieldId of proofIDs) {
    const value = pages[0]!.values[fieldId]
    if (value?.trim() && !proofData.test(value)) result.issues.push({
      fieldId, code: 'warning', message: '草稿中只有旧文件名或无效图片，请重新上传证明。导出草稿时本栏将留空。',
    })
  }
  return result
}
