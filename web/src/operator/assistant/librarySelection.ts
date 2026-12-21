import { automatic } from './batch.ts'
import { inactiveFields, proofData, proofIDs, type Guide, type Values } from './fields.ts'

const badSelection = '仅可选择当前适用的已填文字栏位，不包含证明图和自动序号'

/**
 * 用途 对访谈、企业资料、地区模板和协作包执行相同字段白名单。
 * 参数 values 为待检查的纯文本，guides 为本版指引。
 * 返回值 无，未知、过长或空白内容均拒绝。
 */
export function checkFields(values: Values, guides: Guide[]) {
  if (!values || typeof values !== 'object' || Array.isArray(values)) throw new Error(badSelection)
  const allowed = new Set(guides.map(g => g.fieldId))
  for (const [id, value] of Object.entries(values)) {
    if (!allowed.has(id) || automatic.test(id) || proofIDs.includes(id) ||
        !/^(form|report)_/.test(id) || typeof value !== 'string' || !value.trim() ||
        value.length > 50000 || proofData.test(value)) throw new Error(badSelection)
  }
}

/**
 * 用途 按用户勾选取值，保留当前不相关内容，不允许写入已收起字段。
 * 参数 ids 为已复核编号，source 为来源资料，current 为当前对象及表六，guides 为指引。
 * 返回值 仅含明确选择且有变化的可写内容。
 */
export function selectedChanges(ids: string[], source: Values, current: Values, guides: Guide[]) {
  if (!ids.length || ids.some(id => !Object.hasOwn(source, id))) throw new Error(badSelection)
  const picked = Object.fromEntries(ids.map(id => [id, source[id]!]))
  checkFields(picked, guides)
  const inactive = inactiveFields(guides, { ...current, ...picked })
  if (ids.some(id => inactive.has(id))) throw new Error('请先勾选或填写对应的上级条件栏位')
  // 工作台逐项更新时必须先启用上级，不能按用户勾选的先后顺序写入。
  return Object.fromEntries(guides.filter(({ fieldId }) =>
    Object.hasOwn(picked, fieldId) && current[fieldId] !== picked[fieldId])
    .map(({ fieldId }) => [fieldId, picked[fieldId]!]))
}

/**
 * 用途 限定外发与本机资料保存范围，排除未勾选的内容。
 * 参数 ids 为勾选栏位，values 为本页填写值，guides 为本版指引。
 * 返回值 仅勾选的已填适用栏位。
 */
export function selectedFields(ids: string[], values: Values, guides: Guide[]) {
  const inactive = inactiveFields(guides, values)
  if (!ids.length || ids.some(id => inactive.has(id) || !Object.hasOwn(values, id))) {
    throw new Error(badSelection)
  }
  const picked = Object.fromEntries(ids.map(id => [id, values[id]!]))
  checkFields(picked, guides)
  return picked
}
