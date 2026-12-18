import {
  decodeDraft, encodeDraft, type Guide, type PendingChecks, type Values,
} from './fields.ts'

interface Page {
  values: Values
  pending: PendingChecks
}
interface Subject extends Page {
  sheets: Page[]
  current: number
}
interface Batch {
  shared: Page
  objects: Subject[]
  selected: number
}
export interface NumberedPage extends Page {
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
 * 用途 恢复旧版单份草稿与多对象批次，只接收本部分可编辑的字段。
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
    return {
      shared: read(source, shared),
      objects: [{ ...read(source, own), current: 0, sheets: [read(source, data)] }],
      selected: 0,
    }
  }
  if (!Array.isArray(stored.objects) || !Number.isInteger(stored.selected) ||
      !stored.objects[stored.selected]) throw new Error('批次缺少当前对象')
  const objects = stored.objects.map((item: { main: string; current: number; sheets: string[] }) => {
    if (!Array.isArray(item.sheets) || !Number.isInteger(item.current) ||
        !item.sheets[item.current]) throw new Error('对象缺少当前数据表')
    return { ...read(item.main, own), current: item.current, sheets: item.sheets.map(s => read(s, data)) }
  })
  return { shared: read(stored.shared, shared), selected: stored.selected, objects }
}

/**
 * 用途 在一次本机写入中保存批次，单对象单张仍使用旧版扁平格式，排除自动张次。
 * 参数 batch 为当前账号的所有草稿部分。
 * 返回值 不含模型回执和历史快照的 JSON。
 */
export function saveBatch(batch: Batch): string {
  const one = batch.objects[0]!
  if (batch.objects.length === 1 && one.sheets.length === 1) {
    const sheet = one.sheets[0]!
    return encodeDraft({ ...batch.shared.values, ...one.values, ...sheet.values },
      { ...batch.shared.pending, ...one.pending, ...sheet.pending })
  }
  return JSON.stringify({
    _batch: 1, selected: batch.selected, shared: encodeDraft(batch.shared.values, batch.shared.pending),
    objects: batch.objects.map(o => ({
      current: o.current, main: encodeDraft(o.values, o.pending),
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
 * 用途 按本批次中已填且适用的同类表连续计数，表六按所属对象顺序再按数据类别顺序。
 * 参数 batch 为单位批次。
 * 返回值 当前对象的填写值与各张表六对应的槽位，未填预留页不参与导出。
 */
export function numberedPages(batch: Batch): NumberedPage[] {
  const current = batch.objects[batch.selected]!
  const sheets = batch.objects.flatMap(o => o.sheets.filter(started))
  const numbered: Values = {}
  const objects = batch.objects.filter(o => started(o) || o.sheets.some(started))
  const technology = objects.filter(({ values: v }) => v.form_t2_03_technology?.trim() ||
    Object.entries(v).some(([id, value]) => /^form_t4_.*_used$/.test(id) && value === '是'))
  const submissions = objects.filter(({ values: v }) => {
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
  const pages = selected.map((page, i) => {
    const index = sheets.indexOf(page)
    const values: Values = { ...page.values }
    if (index >= 0) {
      values.form_t6_index = String(index + 1)
      values.form_t6_total = String(sheets.length)
    }
    return {
      slot: current.sheets.indexOf(page),
      values: i ? values : { ...batch.shared.values, ...current.values, ...numbered, ...values },
      pending: i ? { ...page.pending } : { ...batch.shared.pending, ...current.pending, ...page.pending },
    }
  })
  // 报告的提示始终保存在所属对象。只在预检副本中按本次实际关联的数据表定位。
  for (const [id, risk] of Object.entries(current.pending)) {
    if (!risk.sourceSheet) continue
    const index = selected.findIndex(page => page.values === risk.sourceSheet)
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
 * 用途 统一生成当前对象预检与导出的请求，按张排除已解释过的无效选框。
 * 参数 pages 为当前对象的编号结果，skip 为用户知情的无效选框位置。
 * 返回值 含首张表六与可选后续表六的请求体，无其他对象内容或草稿元数据。
 */
export function packet(pages: NumberedPage[], skip: SkippedOption[] = []) {
  const copies = pages.map(p => ({ ...p.values }))
  for (const { fieldId, sheetIndex = 0 } of skip) delete copies[sheetIndex]![fieldId]
  const additionalDataSheets = copies.slice(1)
  return { fieldValues: copies[0]!, ...(additionalDataSheets.length ? { additionalDataSheets } : {}) }
}
