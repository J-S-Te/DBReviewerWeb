import type { Guide, Values } from './fields'

export const addressID = 'form_t1_03_province'

/**
 * 用途 用原件单元格标识归并可见输入，保留表内顺序和每个输入的独立定位。
 * 参数 fields 为筛选和条件联动后的填写空，guides 为全量指引。
 * 返回值 单元格列表，旧版服务未提供标识时仍逐项显示。
 */
export function groupCells(fields: Guide[], guides: Map<string, Guide>) {
  const cells = new Map<string, Guide[]>()
  for (const field of fields) {
    const key = field.cellId ?? field.fieldId
    const list = cells.get(key) ?? []
    list.push(field)
    cells.set(key, list)
  }
  return Array.from(cells, ([key, items]) => ({
    key, items, combined: items.length > 1,
    label: (guides.get(key)?.section ?? items[0]!.section).split(' · ')[0]!.replace(/单位1$/, '单位'),
  }))
}

/**
 * 用途 在浏览器内一次拆分完整的单位地址，保留详细地址，不将地址发给模型解析。
 * 参数 value 为含行政区后缀或四段分隔符的完整地址。
 * 返回值 对应原件四个空的值，无法确定边界时返回空值供人工填写。
 */
export function splitAddress(value: string): Values | undefined {
  const input = value.trim()
  const separated = input.match(/^([^|／/]*)[|／/]([^|／/]*)[|／/]([^|／/]*)[|／/](.*)$/u)
  let parts: string[] | undefined
  if (separated) {
    parts = separated.slice(1).map(part => part.trim())
  } else {
    const direct = input.match(/^(北京|天津|上海|重庆)市\s*(.{1,12}?)(?:区|县)\s*(.+)$/u)
    const region = input.match(/^(.{2,12}?)(?:省|自治区)\s*(.{1,14}?)(?:市|地区|自治州|盟)\s*(.{1,16}?)(?:区|县|市|旗)\s*(.+)$/u)
    if (direct) parts = [direct[1]!, '', direct[2]!, direct[3]!]
    else if (region) parts = region.slice(1)
  }
  if (!parts || !parts[0] || !parts[2] || !parts[3]) return
  return {
    [addressID]: parts[0], form_t1_03_city: parts[1] ?? '',
    form_t1_03_county: parts[2], form_t1_03_address: parts[3],
  }
}

/**
 * 用途 按模板原有顺序显示旧草稿或手工校正过的地址，不擅自补写行政区后缀。
 * 参数 values 为当前单位的字段映射。
 * 返回值 完整地址文本，尚未识别的输入保留原文。
 */
export function addressLine(values: Values) {
  const parts = [values[addressID], values.form_t1_03_city, values.form_t1_03_county]
  const detail = values.form_t1_03_address ?? ''
  return parts.some(Boolean) ? [...parts, detail].join(' / ') : detail
}

/**
 * 用途 在本机分配整栏地址，输入还不完整时保留整段文字并让预检提示缺失地区。
 * 参数 text 为当前整栏内容。
 * 返回值 四个原始填写空的当前值，不调用外部识别服务。
 */
export function addressParts(text: string): Values {
  return splitAddress(text) ?? {
    [addressID]: '', form_t1_03_city: '', form_t1_03_county: '', form_t1_03_address: text,
  }
}
