import type { NumberedPage } from './batch.ts'
import { optionValues, sensitive, type Advice, type Guide } from './fields.ts'

/**
 * 用途 只在本次适用的已填材料中提取允许外发的非敏感事实，保留表六张次。
 * 参数 guides 为助手公布的字段规则，pages 为当前对象过滤了条件栏的导出副本。
 * 返回值 用户可逐项核对和排除的来源，不含证明图片及其他对象。
 */
export function materialSources(guides: Guide[], pages: NumberedPage[]) {
  return pages.flatMap(({ values }, index) => guides.flatMap(guide => {
    const { fieldId, section, validatorRule: rule } = guide
    if (!guide.materialRole || !values[fieldId]?.trim()) return []
    const raw = values[fieldId]!.trim()
    const value = rule.options ? optionValues(rule, raw).join('；') : raw
    const count = Array.from(value).length
    if (count > 1600 || count < (rule.min_length ?? 1) || sensitive.test(value)) return []
    const sheet = fieldId.startsWith('form_t6_')
    return [{
      key: index ? fieldId + '__' + (index + 1) : fieldId, index, fieldId, value,
      label: sheet ? section + '（当前对象第' + (index + 1) + '张）' : section,
    }]
  }))
}

/**
 * 用途 按原文片段逐句显示直接出处，不将相似词或模型猜测标记为已有事实。
 * 参数 result 是单栏操作当时的建议和实际发送内容。
 * 返回值 每句建议与逐字对应的来源，无直接出处时保留空列表。
 */
export function traceSuggestion(result: Advice) {
  const input = [
    { section: '本空原文', value: result.original },
    { section: '补充关键词', value: result.keywords }, ...result.sources,
  ]
  return result.suggestionText.split(/[。！？，；、\n]/u).map(text => text.trim()).filter(Boolean)
    .map(text => ({ text, sources: input.filter(s => s.value.includes(text)).map(s => s.section) }))
}
