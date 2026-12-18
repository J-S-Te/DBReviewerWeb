import { optionValues, proofData, type Guide, type Values } from './fields.ts'

export const linksID = 'form_t2_07_links'
export const topologyID = 'report_topology'
export const layoutIDs = ['form_layout', 'report_layout']
const subsystemsID = 'report_subsystems'
const titles: Values = {
  [topologyID]: '定级报告 · 网络拓扑图',
  [subsystemsID]: '定级报告 · 子系统续表（第 3 行起）',
  form_object_number: '表二 · 原有定级对象编号',
  form_record_number: '封面 · 原有备案表编号',
  form_layout: '备案表 · 原件版式',
  report_layout: '定级报告 · 原件版式',
}
export const note = /^form_t2_07_note_([123])$/
const invalid = 'Word 附加内容不符合要求，请核对拓扑图、子系统和互联备注。'
const bytes = new TextEncoder()
interface Subsystem { name: string; function: string }

/**
 * 用途 按报告原有顺序读取第三行起的子系统，排除额外列、空行与超长正文。
 * 参数 text 为服务端约定的子系统行数组字符串。
 * 返回值 供对比及查看的名称和功能，异常数据抛出不含原文的错误。
 */
export function subsystemRows(text: string): Subsystem[] {
  if (bytes.encode(text).length > 128 * 1024) throw new Error(invalid)
  let rows: Subsystem[]
  try {
    rows = JSON.parse(text)
  } catch {
    throw new Error(invalid)
  }
  if (!Array.isArray(rows) || !rows.length || rows.length > 98) throw new Error(invalid)
  for (const row of rows) {
    if (!row || Object.keys(row).length !== 2 || typeof row.name !== 'string' ||
      typeof row.function !== 'string' || !(row.name.trim() || row.function.trim()) ||
      bytes.encode(row.name).length > 16000 || bytes.encode(row.function).length > 16000) {
      throw new Error(invalid)
    }
  }
  return rows
}

/**
 * 用途 统一核对导入回执、本机记录和完整备份的附加项白名单及大小。
 * 参数 details 为独立于指引栏位的 Word 数据，旧版本可省略。
 * 返回值 已验证的独立副本，异常键值拒绝带入。
 */
export function checkedWordDetails(details: Values = {}): Values {
  if (!details || typeof details !== 'object' || Array.isArray(details)) throw new Error(invalid)
  for (const [id, value] of Object.entries(details)) {
    if (typeof value !== 'string') throw new Error(invalid)
    if (layoutIDs.includes(id)) {
      if (value.length > 512 * 1024 || value.length % 4 === 1 ||
        !/^[A-Za-z0-9+/]+={0,2}$/.test(value) || (value.endsWith('=') && value.length % 4)) {
        throw new Error('原件版式编码不完整或超过 512 KiB，请核对原件。')
      }
    } else if (id === 'form_record_number' || id === 'form_object_number') {
      const length = id === 'form_record_number' ? 12 : 5
      if (value.length !== length || !/^[0-9]+$/.test(value)) throw new Error('请核对原件中的编号。')
    } else if (id === topologyID) {
      const base64 = value.slice(value.indexOf(',') + 1)
      const padding = base64.endsWith('==') ? 2 : base64.endsWith('=') ? 1 : 0
      const size = base64.length / 4 * 3 - padding
      if (!proofData.test(value) || base64.length % 4 || size > 1024 * 1024) {
        throw new Error('拓扑图须为 1 MiB 以内的 PNG 或 JPEG。')
      }
    } else if (id === subsystemsID) {
      subsystemRows(value)
    } else if (!note.test(id) || !/^(?:（[^（）()\r\n]{1,200}）|\([^（）()\r\n]{1,200}\))$/u.test(value) ||
      !value.slice(1, -1).trim() || /[□☑☐☒■√✓✔]/u.test(value)) {
      throw new Error(invalid)
    }
  }
  return { ...details }
}

/**
 * 用途 按表二选项的印刷编号确定相应备注的条件和中文名。
 * 参数 id 为备注编号，guides 为当前版本的填写指引。
 * 返回值 当前指引中对应的互联选项名，未匹配时无值。
 */
function linkOption(id: string, guides: Guide[]) {
  const code = note.exec(id)?.[1]
  const rule = guides.find(item => item.fieldId === linksID)?.validatorRule
  if (!code || !rule) return
  return rule.options?.[rule.codes?.indexOf(code) ?? Number(code) - 1]
}

/**
 * 用途 为差异、旧项确认和对象草稿提供一致的可读标题。
 * 参数 id 为附加项编号，guides 为当前版本的填写指引。
 * 返回值 对应的文档、栏目及选项。
 */
export function wordTitle(id: string, guides: Guide[]) {
  if (titles[id]) return titles[id]
  return '表二 07 网络互联备注 · ' + (linkOption(id, guides) ?? '选项 ' + id.slice(-1))
}

/**
 * 用途 仅保留当前对象仍选中的互联备注，编号和报告附加项不受表二勾选影响。
 * 参数 details 为附加数据，guides 为当前指引，values 为合并后的对象填写值。
 * 返回值 不修改原稿的适用附加项副本。
 */
export function applicableDetails(details: Values, guides: Guide[], values: Values): Values {
  const rule = guides.find(item => item.fieldId === linksID)?.validatorRule
  const checked = new Set(rule ? optionValues(rule, values[linksID] ?? '') : [])
  return Object.fromEntries(Object.entries(details).filter(([id]) =>
    !note.test(id) || checked.has(linkOption(id, guides) ?? '')))
}
