import { TASK_VALUE_LIMIT_RUNES } from './platformTasks.ts'
import { proofIDs, type Advice, type Guide } from './fields.ts'

export interface FieldProposal {
  kind: 'suggestion' | 'facts' | 'manual'
  text: string
  editable: boolean
  confirm: boolean
}

const businessFields = new Set([
  'form_t2_04_business_description', 'report_r03_business', 'report_service_description',
])

/**
 * 用途 取本次实际勾选的关联值，不从问题描述、范例、草稿其他栏或关键词推测事实。
 * 参数 advice 为本次结果，id 为需要的关联字段。
 * 返回值 只有唯一且明确的关联值才用于整理描述。
 */
function fact(advice: Advice, id: string) {
  const rows = advice.sources.filter(item => item.fieldId === id)
  const value = rows.length === 1 ? rows[0]!.value.trim() : ''
  return value === '其他' ? '' : value
}

/**
 * 用途 用已核实的选项补足业务描述的使用人群，保留业务原句与未明确的访问边界。
 * 参数 advice 为本次用户提供的原文和已选关联项。
 * 返回值 待用户核实的描述，既有边界不明确或相互矛盾时留给人工编辑。
 */
function businessDraft(advice: Advice) {
  const users = fact(advice, 'form_t2_05_users')
  const type = fact(advice, 'form_t2_04_business_type')
  const scope = fact(advice, 'form_t2_05_scope')
  const body = advice.original.trim() || fact(advice, 'form_t2_04_business_description')
  if (!body || !['单位内部人员', '社会公众人员', '两者均包括'].includes(users)) return ''
  if (/面向|服务对象|使用者|供.{0,24}使用|内部人员|社会公众|用户|登录|登陆|对外|公众服务|直接访问|自行办理|可自行|自助|向.{0,12}开放|为.{0,18}提供/.test(body)) return ''
  if (users === '单位内部人员' && type === '公众服务' ||
      users !== '单位内部人员' && type === '内部办公') return ''
  const audience = users === '两者均包括' ? '单位内部人员和社会公众人员' : users
  const parts = ['本系统供' + audience + '使用']
  if (type && !body.includes(type)) parts.push('主要用于' + type)
  if (scope && !body.includes(scope) && !/服务范围|覆盖范围/.test(body)) parts.push('服务范围为' + scope)
  return parts.join('，') + '。' + body
}

/**
 * 用途 为单栏起草、核对提供同一份候选，保留原检查结论，结构化值和统一事实禁止任意改写。
 * 参数 guide 为本栏填写指引，advice 为本次请求绑定的检查或起草回执。
 * 返回值 有实际建议或需补充事实时返回可预览的草稿，其他情况无操作。
 */
export function fieldProposal(guide: Guide, advice: Advice): FieldProposal | undefined {
  if (advice.fieldId !== guide.fieldId || proofIDs.includes(guide.fieldId) ||
      typeof advice.suggestionText !== 'string' || !Array.isArray(advice.missingElements)) return
  const editable = guide.materialRole !== 'source' && guide.validatorRule.type === 'text' && !guide.validatorRule.options?.length &&
    !guide.fact && !guide.fieldId.startsWith('form_t1_03_')
  const confirm = !advice.pass || advice.missingElements.length > 0
  if (advice.suggestionText.trim() && advice.suggestionText !== advice.original) {
    return { kind: 'suggestion', text: advice.suggestionText, editable, confirm }
  }
  if (!editable || !confirm) return
  const text = businessFields.has(guide.fieldId) ? businessDraft(advice) : ''
  return { kind: text ? 'facts' : 'manual', text: text || advice.original, editable, confirm: true }
}

/**
 * 用途 在预览与实际写入两处校验用户的本栏采纳决定，阻止空值、越界改写和未确认的事实。
 * 参数 guide 为目标指引，advice 为原始回执，value 为拟采纳内容，confirmed 为本次明确核对。
 * 返回值 仅允许仍与本栏对应、有效并满足确认条件的修改。
 */
export function proposalAllowed(guide: Guide, advice: Advice, value: string, confirmed: boolean) {
  const plan = fieldProposal(guide, advice)
  if (!plan || !value.trim() || value.trim() === advice.original.trim() ||
      value.includes('\u0000') || Array.from(value).length > TASK_VALUE_LIMIT_RUNES) return false
  if (value !== plan.text && !plan.editable) return false
  return confirmed || (!plan.confirm && value === plan.text)
}
