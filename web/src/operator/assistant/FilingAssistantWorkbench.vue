<script setup lang="ts">
import { computed, nextTick, onMounted, onScopeDispose, ref, shallowRef, toRaw, watch } from 'vue'
import { Download, FileCheck2, FileText, Save, Trash2 } from '@lucide/vue'
import AsyncState from '../../components/AsyncState.vue'
import V2RouteDialog from '../../components/V2RouteDialog.vue'
import { isAbort, sessionChangeKey } from '../../lib/api'
import { session } from '../../lib/session'
import DraftLibrary from './DraftLibrary.vue'
import Interview from './Interview.vue'
import MaterialTools from './MaterialTools.vue'
import WordDetailValue from './WordDetailValue.vue'
import { applicableDetails, linksID, wordTitle } from './wordDetails'
import PortalCorrection from './PortalCorrection.vue'
import Readiness from './Readiness.vue'
import CompositionPanel from './CompositionPanel.vue'
import { portalPrefill } from './portal'
import { checkpoint, clearLocalDraft, readLocalDraft, writeLocalDraft } from './library'
import FieldGuidePanel from './FieldGuidePanel.vue'
import { prepareProof } from './proof'
import FilingField from './FilingField.vue'
import {
  automatic, batchPart, newBatch, newObject, newPage, numberedPages, packet, reviewPages,
  type Batch, type SkippedOption,
} from './batch'
import { addressID, addressLine, addressParts, groupCells } from './cells'
import PreflightDialog from './PreflightDialog.vue'
import {
  assistantRequest, conflictingObjects, draftKey, relatedFields, inactiveFields, reuseOptions,
  fieldIssues, retainedFields, optionValues, proofIDs, proofData,
  type DocumentType, type Guide,
  checkMessage, refreshCheckState, recordCheck, type PendingChecks,
  type Advice, type PreflightIssue, type Validation, type Values,
} from './fields'

const panels = {
  interview: '访谈与事实', import: '导入 Word', draft_set: '整套起草', grade: '定级与清单',
  ocr: '证明识别', selfcheck: '跨材料自查', portal: '历史与补正', library: '草稿与资料', preview: 'Word 预览',
}
type Tool = keyof typeof panels
const shortcuts: Tool[][] = [
  ['interview', 'import', 'draft_set'], ['grade', 'ocr', 'selfcheck'], ['portal', 'library'],
]
const tool = ref<Tool>()
const incoming = shallowRef<File>()
const panelError = ref('')
const changedElsewhere = ref(false)
let saved: string | null = null

/**
 * 用途 打开或关闭独立工具，关闭时释放历史材料引用。
 * 参数 name 是工具标识，file 是本人历史备案内明确选择的文件，均可省略。
 * 返回值 无。
 */
function openTool(name?: Tool, file?: File) {
  tool.value = name
  panelError.value = ''
  incoming.value = file
}

/**
 * 用途 从工具栏内的证据、差异和版式问题定位实际栏位。
 * 参数 id 为字段，sheetIndex 为当前对象导出页索引，省略时保留所选表六。
 * 返回值 无。
 */
function jump(id: string, sheetIndex?: number) {
  openTool()
  const currentPage = pages.value.findIndex(p => p.slot === subject.value.current)
  void locate(id, { fieldId: id, sheetIndex: sheetIndex ?? currentPage, message: '', code: 'warning' })
}

/**
 * 用途 从清单或补正面板进入原有预检和草稿导出流程。
 * 参数 无。
 * 返回值 无。
 */
function reviewAll() {
  openTool()
  preflightOpen.value = true
}

/**
 * 用途 检测跨标签页覆盖风险，保留当前页面可备份的内容。
 * 参数 无。
 * 返回值 无，其他页面已经改写草稿时抛出冲突。
 */
function guardDraft() {
  if (changedElsewhere.value || localStorage.getItem(owner.value) !== saved) {
    changedElsewhere.value = true
    throw new Error('其他页面已更新草稿。请备份本页后刷新，避免覆盖。')
  }
}

/**
 * 用途 用本机版本保护操作前的草稿，写入成功后才更新页面及对象附加项。
 * 参数 next 为已确认的批次，label 为操作说明，merge 表示保留当前对象的补正任务，
 *      destination 为保存成功后展示的材料。
 * 返回值 无，失败时保留原稿和对话框。
 */
function replaceDraft(
  next: Batch, label = '恢复版本', merge = false, destination: DocumentType = 'filing_form',
) {
  try {
    if (!owner.value || unreadable.value) throw new Error('当前草稿不可安全写入，请先备份。')
    guardDraft()
    checkpoint(owner.value, batch.value, '操作前 · ' + label)
    guardDraft()
    writeLocalDraft(owner.value, next)
    saved = localStorage.getItem(owner.value)
    cancelAll()
    if (merge) {
      // 补正任务以对象和表六实例为归属，局部带入必须保留这两个引用。
      const updated = next.objects[next.selected]!
      const current = subject.value
      batch.value.shared = next.shared
      current.values = updated.values
      current.pending = updated.pending
      current.wordDetails = updated.wordDetails
      updated.sheets.forEach((sheet, i) => {
        if (current.sheets[i]) Object.assign(current.sheets[i], sheet)
        else current.sheets.push(sheet)
      })
    } else {
      batch.value = next
    }
    checks.value = {}
    feedback.value = {}
    notice.value = label + '，已保存至本机。可从「草稿与资料」恢复更改前的版本。'
    draftStatus.value = '已保存至本机 ' + new Date().toLocaleTimeString('zh-CN')
    switchStep(destination)
  } catch (reason) {
    if (tool.value) panelError.value = message(reason)
    else notice.value = message(reason)
  }
}

/**
 * 用途 移除当前对象的一项 Word 附加内容，操作前留存可恢复版本。
 * 参数 id 为要移除的原件信息编号。
 * 返回值 无，保存失败时保留原稿并显示原因。
 */
function removeDetail(id: string) {
  if (downloading.value || !subject.value.wordDetails?.[id]) return
  const next = structuredClone(toRaw(batch.value))
  delete next.objects[next.selected]!.wordDetails![id]
  replaceDraft(next, '移除' + wordTitle(id, guides.value), true, step.value)
}

/**
 * 用途 合并经人工选择的字段，拒绝隐藏栏、自动张次、越界表六或无法识别的证明。
 * 参数 delta 是当前对象的差异，additional 是明确追加的表六，details 是已确认的整组附加项。
 * 返回值 无，不修改其他对象专属栏位。
 */
function mergeFields(delta: Values, additional: Values[] = [], details?: Values) {
  const next = structuredClone(toRaw(batch.value))
  const target = next.objects[next.selected]!
  if (target.sheets.length + additional.length > 100) {
    panelError.value = '当前对象的表六超过 100 张，请分批核实。'
    return
  }
  const combined = { ...values.value, ...delta }
  const hidden = inactiveFields(guides.value, combined)
  const invalid = Object.keys(delta).some(id => !guideIndex.value.has(id) || automatic.test(id) ||
    hidden.has(id) || (proofIDs.includes(id) && !proofData.test(delta[id]!)))
  const invalidSheet = additional.some(sheet => {
    const inactive = inactiveFields(guides.value, sheet)
    return Object.keys(sheet).some(id => !id.startsWith('form_t6_') ||
      !guideIndex.value.has(id) || automatic.test(id) || inactive.has(id))
  })
  if (invalid || invalidSheet) {
    panelError.value = '含不适用或无法识别的栏目，请检查上级选项及模板版本。'
    return
  }
  for (const [id, value] of Object.entries(delta)) {
    batchPart(next, id).values[id] = value
    refreshCheckState({ ...next.shared.pending, ...target.pending,
      ...target.sheets[target.current]!.pending }, id, combined)
  }
  for (const sheet of additional) target.sheets.push({ ...newPage(), values: { ...sheet } })
  const previous = target.wordDetails ?? {}
  const confirmed = tool.value === 'import' && details ? details : previous
  const nextDetails = applicableDetails(confirmed, guides.value, combined)
  target.wordDetails = Object.keys(nextDetails).length ? nextDetails : undefined
  const ids = Object.keys(delta)
  const extra = Object.keys(nextDetails).filter(id => nextDetails[id] !== previous[id])
  const count = ids.length + extra.length
  const reportOnly = tool.value === 'import' && !additional.length && count > 0 &&
    ids.every(id => guideIndex.value.get(id)?.docType === 'grading_report') &&
    extra.every(id => id.startsWith('report_'))
  const label = `填入 ${count} 项，追加表六 ${additional.length} 张`
  replaceDraft(next, label, true, reportOnly ? 'grading_report' : 'filing_form')
}

const documents = [
  { type: 'filing_form', label: '第一步 · 备案表', icon: FileText },
  { type: 'grading_report', label: '第二步 · 定级报告', icon: FileCheck2 },
] as const
const owner = computed(() => {
  const actor = session.value
  return actor?.roleCode === 'ROLE_OPERATOR' && actor.id && (actor.subjectId || actor.subjectName)
    ? draftKey(actor.id, actor.subjectId || actor.subjectName || '') : ''
})
const guides = shallowRef<Guide[]>([])
const batch = ref(newBatch())
const subject = computed(() => batch.value.objects[batch.value.selected]!)
const pages = computed(() => numberedPages(batch.value, guides.value))
const dataSheet = computed(() => subject.value.sheets[subject.value.current]!)
const values = computed<Values>(() => ({
  ...batch.value.shared.values, ...subject.value.values, ...dataSheet.value.values,
}))
const addressOpen = ref(false)
const addressInput = ref<string>()
const addressText = computed(() => addressInput.value ?? addressLine(values.value))
const pending = computed<PendingChecks>(() => ({
  ...batch.value.shared.pending, ...subject.value.pending, ...dataSheet.value.pending,
}))
const removing = ref<'object' | 'sheet'>()
const sheetNumber = computed(() => {
  if (filter.value || step.value !== 'filing_form') return ''
  const n = ['表二', '表三', '表四', '表五', '表六'].indexOf(group.value) + 2
  if (n < 2) return ''
  const page = n === 6 ? pages.value.find(p => p.slot === subject.value.current) : pages.value[0]
  const index = page?.values['form_t' + n + '_index']
  const total = page?.values['form_t' + n + '_total']
  if (index) return '本张序号 ' + index + ' / 总张数 ' + total + ' · 自动'
  if (n === 4) return '采用新技术的对象自动编号'
  if (n === 5) return '第三级及以上对象自动编号'
  return '填写后自动编号'
})
const omitted = ref<Record<string, string[] | null>>({})
const guideIndex = computed(() => new Map(guides.value.map(g => [g.fieldId, g])))
const objectConflict = computed(() => conflictingObjects(guideIndex.value, values.value))
const checks = ref<Record<string, Validation>>({})
const feedback = ref<Record<string, Advice>>({})
const adoption = ref<{ id: string; before: string; after: string }>()
const inactive = computed(() => inactiveFields(guides.value, values.value))
const retained = computed(() => retainedFields(guides.value, values.value, inactive.value))
const localReview = ref<{ id: string; issues: PreflightIssue[] }>()
const reviewing = ref(false)
const showAll = ref(false)
const preflightOpen = ref(false)
const located = ref<{ id: string; message: string; aiField?: string }>()
const active = ref('')
const step = ref<DocumentType>('filing_form')
const group = ref('')
const filter = ref('')
const loading = ref(true)
const unreadable = ref(false)
const failure = ref('')
const notice = ref('')
const draftStatus = ref('')
const downloading = ref(false)
const assisting = ref('')
const readingProof = ref('')
const clearOpen = ref(false)
const keywords = ref<Values>({})
const guideArea = ref<HTMLElement>()
const formArea = ref<HTMLElement>()
const jobs = new Map<string, AbortController>()
const fields = computed(() => guides.value.filter(f => f.docType === step.value && !automatic.test(f.fieldId)))
const applicable = computed(() => fields.value.filter(f => !inactive.value.has(f.fieldId)))
const filled = computed(() => applicable.value.filter(f => values.value[f.fieldId]?.trim()).length)
const groups = computed(() => [...new Set(fields.value.map(groupName))])
const visible = computed(() => fields.value.filter(f => {
  const text = filter.value.trim().toLowerCase()
  if (!text) return (!group.value || groupName(f) === group.value) &&
    (showAll.value || !inactive.value.has(f.fieldId) || located.value?.id === f.fieldId)
  return [f.section, ...(f.validatorRule?.options ?? []), ...(f.validatorRule?.codes ?? [])]
    .some(item => item.toLowerCase().includes(text))
}))
const cells = computed(() => groupCells(visible.value, guideIndex.value))
const current = computed(() => visible.value.find(f => f.fieldId === active.value) ?? visible.value[0])
const currentGuide = computed(() => {
  const field = current.value
  if (!field || field.cellId !== addressID || addressOpen.value) return field
  return {
    ...field, section: '表一 03 单位地址',
    howToFill: '请填写单位实际办公地址，写明省、市、区县和街道门牌。系统会按原表分段，可展开分项校正。',
    pitfalls: ['误填机房地址', '遗漏街道、门牌或楼栋', '未核对区划分段'],
  }
})

/**
 * 用途 根据原表标题提供快捷分组，历史指引缺少表号时也能填写。
 * 参数 guide 为单空指引。
 * 返回值 归属的表号或报告章节分组。
 */
function groupName(guide: Guide) {
  if (guide.docType === 'filing_form') return guide.section.match(/封面|表[一二三四五六]/)?.[0] ?? '基本信息'
  if (guide.fieldId.startsWith('report_information_')) return '业务信息'
  if (guide.fieldId.startsWith('report_service_')) return '系统服务'
  if (/^report_(conclusion|summary|sign)_/.test(guide.fieldId)) return '结论与落款'
  return '对象描述'
}

/**
 * 用途 切换文档，保留另一份表单的草稿。
 * 参数 type 为目标文档。
 * 返回值 无。
 */
function switchStep(type: DocumentType) {
  step.value = type
  filter.value = ''
  group.value = groups.value[0] ?? ''
  active.value = ''
}

/**
 * 用途 随填报顺序前后翻节，表六结束后转到报告。
 * 参数 delta 为前进或返回的步长。
 * 返回值 无。
 */
function move(delta: number) {
  const target = groups.value[groups.value.indexOf(group.value) + delta]
  if (target) group.value = target
  else switchStep('grading_report')
  active.value = ''
  formArea.value?.scrollIntoView({ block: 'start' })
}

/**
 * 用途 对相同任务仅保留最新请求，防止返回的旧建议覆盖编辑内容。
 * 参数 key 为操作或字段标识。
 * 返回值 该次请求的取消信号。
 */
function begin(key: string) {
  jobs.get(key)?.abort()
  const job = new AbortController()
  jobs.set(key, job)
  return job.signal
}

/**
 * 用途 离开页面、清空或切换账号时停止所有后台请求。
 * 参数 无。
 * 返回值 无。
 */
function cancelAll() {
  openTool()
  adoption.value = undefined
  jobs.forEach(job => job.abort())
  jobs.clear()
  readingProof.value = ''
  reviewing.value = false
  localReview.value = undefined
  assisting.value = ''
  downloading.value = false
  clearOpen.value = false
  preflightOpen.value = false
  located.value = undefined
  showAll.value = false
  keywords.value = {}
  omitted.value = {}
  removing.value = undefined
  addressOpen.value = false
  addressInput.value = undefined
}

/**
 * 用途 读取当前账号的指引和独立草稿，权限变化时先清除内存中的前一账号内容。
 * 参数 无。
 * 返回值 异步加载任务，错误在工作台中呈现。
 */
async function load() {
  cancelAll()
  const key = owner.value
  guides.value = []
  changedElsewhere.value = false
  saved = null
  unreadable.value = false
  batch.value = newBatch()
  checks.value = {}
  feedback.value = {}
  notice.value = ''
  failure.value = ''
  draftStatus.value = ''
  loading.value = true
  const signal = begin('load')
  try {
    if (!key) throw new Error('请使用运营者账号登录')
    const list = await assistantRequest('guides', undefined, signal)
    if (signal.aborted) return
    if (!Array.isArray(list) || !list.length) throw new Error('尚无可用的字段指引')
    guides.value = list
    switchStep('filing_form')
    try {
      saved = localStorage.getItem(key)
      batch.value = readLocalDraft(key, list)
      draftStatus.value = saved ? '已恢复本机草稿' : '草稿仅保存在本机浏览器'
      if (!saved && session.value?.subjectName) {
        const prefill = portalPrefill(session.value.subjectName, list, values.value)
        for (const [id, name] of Object.entries(prefill)) batchPart(batch.value, id).values[id] = name
        if (Object.keys(prefill).length) {
          save()
          notice.value = '已按登录单位预填名称。请按最新证照核对。'
        }
      }
      if (new URLSearchParams(window.location.search).get('correction')) openTool('portal')
    } catch {
      unreadable.value = true
      draftStatus.value = '原记录损坏，已暂停保存。请从「草稿与资料」另存原数据，确认清空后再恢复历史版本。'
    }
  } catch (error) {
    if (!signal.aborted) failure.value = message(error)
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

/**
 * 用途 统一反馈断网、格式错误及代理返回的业务信息。
 * 参数 error 为请求异常。
 * 返回值 面向填报人的提示。
 */
function message(error: unknown) {
  return error instanceof Error && !(error instanceof TypeError || error instanceof SyntaxError)
    ? error.message : '无法获取填报服务响应，请稍后重试'
}

/**
 * 用途 保存本账号草稿和待核对栏位，排除模型反馈原文及外发授权。
 * 参数 无。
 * 返回值 无，浏览器禁止存储时明确提示。
 */
function save() {
  if (!owner.value || unreadable.value) return
  try {
    guardDraft()
    writeLocalDraft(owner.value, batch.value)
    saved = localStorage.getItem(owner.value)
    draftStatus.value = '已保存至本机 ' + new Date().toLocaleTimeString('zh-CN')
  } catch {
    draftStatus.value = changedElsewhere.value ? '其他页面已更新草稿，请备份本页后刷新。' : '草稿保存失败，请在离开前备份材料'
  }
}

/**
 * 用途 确认后移除本机当前账号和单位的整个批次。
 * 参数 无。
 * 返回值 无。
 */
function clearDraft() {
  try {
    guardDraft()
    clearLocalDraft(owner.value)
    saved = null
    unreadable.value = false
    cancelAll()
    batch.value = newBatch()
    checks.value = {}
    feedback.value = {}
    notice.value = ''
    draftStatus.value = '已清空当前账号的草稿'
  } catch {
    clearOpen.value = false
    notice.value = changedElsewhere.value ? '其他页面已更新草稿，请备份后刷新。' : '本机存储不可用，未能清空草稿'
  }
}

/**
 * 用途 切换对象或数据表时取消在途任务并清除上一页的临时建议，保留各自草稿。
 * 参数 kind 为切换范围，index 为目标下标，省略时创建新对象或表六。
 * 返回值 无，切换后立即保存选择。
 */
function selectPart(kind: 'object' | 'sheet', index?: number) {
  if (downloading.value) return
  if (index === undefined && (kind === 'object' ? batch.value.objects : subject.value.sheets).length >= 100) {
    notice.value = '对象或表六已达 100 项上限，请分批填写。'
    return
  }
  cancelAll()
  checks.value = {}
  feedback.value = {}
  notice.value = ''
  if (kind === 'object') {
    if (index === undefined) batch.value.objects.push(newObject())
    batch.value.selected = index ?? batch.value.objects.length - 1
  } else {
    if (index === undefined) subject.value.sheets.push(newPage())
    subject.value.current = index ?? subject.value.sheets.length - 1
  }
  switchStep('filing_form')
  group.value = kind === 'object' ? '表二' : '表六'
  save()
}

/**
 * 用途 确认后只删除当前选中的对象或表六，并使剩余张次自动连续。
 * 参数 无。
 * 返回值 无，始终保留至少一份对象及一张可编辑的表六。
 */
function removePart() {
  const kind = removing.value
  if (!kind || downloading.value) return
  const list = kind === 'object' ? batch.value.objects : subject.value.sheets
  const index = kind === 'object' ? batch.value.selected : subject.value.current
  if (list.length < 2) return
  try {
    guardDraft()
    checkpoint(owner.value, batch.value, kind === 'object' ? '移除对象前' : '移除表六前')
  } catch (reason) {
    removing.value = undefined
    notice.value = '未能保留原稿，取消移除。' + message(reason)
    return
  }
  list.splice(index, 1)
  selectPart(kind, Math.min(index, list.length - 1))
}

/**
 * 用途 连续键入或粘贴完整地址时保持原始输入和光标位置，一次保存四个原件空。
 * 参数 text 为本次整栏输入。
 * 返回值 无，区划边界不明确时保留原文供校正。
 */
function inputAddress(text: string) {
  addressInput.value = text
  for (const [id, part] of Object.entries(addressParts(text))) edit(id, part, false)
  save()
}

/**
 * 用途 结束整栏编辑后展示原件分段，无法确定区划时展开校正。
 * 参数 无。
 * 返回值 无，四个子栏只做本地格式校验。
 */
function validateAddress() {
  if (addressInput.value === undefined) return
  addressOpen.value = !!addressInput.value.trim() && !values.value[addressID]
  addressInput.value = undefined
  for (const id of Object.keys(addressParts(''))) void validate(id)
}

/**
 * 用途 为旧草稿中现已取消 AI 的栏位提供人工复核出口，普通栏位仍须复查通过。
 * 参数 field 为日期、证明图片或单位地址子栏的指引。
 * 返回值 无，仅在填报人主动确认并且当前值校验通过后解除该条旧风险。
 */
async function confirmLegacy(field: Guide) {
  const id = field.fieldId
  const proof = proofIDs.includes(id)
  if (field.validatorRule.type !== 'date' && !id.startsWith('form_t1_03_') && !proof) return
  const target = batchPart(batch.value, id)
  if (!target.pending[id] || !values.value[id]?.trim()) return
  if (proof ? !proofData.test(values.value[id]!) : !await validate(id)) return
  if (target !== batchPart(batch.value, id)) return
  delete target.pending[id]
  if (located.value?.aiField === id) located.value.message = '已人工核实，请重新预检。'
  save()
}

/**
 * 用途 在本机读取证明，切换对象或取消适用条件时丢弃未处理完的图片。
 * 参数 id 为被选择的附件栏，file 为用户选中的本地图片。
 * 返回值 本次异步处理任务，失败保留原证明并提示。
 */
async function uploadProof(id: string, file: File) {
  if (inactive.value.has(id) || !proofIDs.includes(id) || !owner.value) return
  const signal = begin('proof')
  readingProof.value = id
  notice.value = ''
  try {
    const value = await prepareProof(file)
    if (!signal.aborted) edit(id, value)
  } catch (error) {
    if (!signal.aborted) notice.value = error instanceof DOMException ? '无法读取图片，请更换文件' : message(error)
  } finally {
    if (!signal.aborted) readingProof.value = ''
  }
}

/**
 * 用途 更新一空，移除已取消互联项的备注，并作废依赖旧内容或旧对象的反馈。
 * 参数 id 为字段标识，value 是编辑后的完整文本，persist 控制是否立即写入本机。
 * 返回值 无。
 */
function edit(id: string, value: string, persist = true) {
  if (inactive.value.has(id) || (values.value[id] ?? '') === value) return
  if (id === linksID && subject.value.wordDetails) {
    const details = subject.value.wordDetails
    const next = applicableDetails(details, guides.value, { [id]: value })
    if (Object.keys(details).length > Object.keys(next).length) {
      try {
        guardDraft()
        checkpoint(owner.value, batch.value, '取消网络互联选项前')
        subject.value.wordDetails = next
        notice.value = '已移除取消选项对应的互联备注，可从「草稿与资料」恢复操作前版本。'
      } catch (error) {
        notice.value = message(error)
        return
      }
    }
  }
  if (adoption.value?.id === id) adoption.value = undefined
  localReview.value = undefined
  if (reviewing.value) {
    jobs.get('assist')?.abort()
    reviewing.value = false
    assisting.value = ''
  }
  jobs.get(id)?.abort()
  batchPart(batch.value, id).values[id] = value
  if (readingProof.value && inactive.value.has(readingProof.value)) {
    jobs.get('proof')?.abort()
    readingProof.value = ''
  }
  refreshCheckState(pending.value, id, values.value)
  delete checks.value[id]
  const objectChanged = guideIndex.value.get(id)?.fact === 'object'
  const conditionalChange = guides.value.some(field =>
    field.showWhen?.fieldId === id || field.showWhen?.fallback?.includes(id))
  if (located.value) {
    const risk = located.value.aiField && pending.value[located.value.aiField]
    located.value.message = risk ? checkMessage(risk) : ''
  }
  for (const field of guides.value) {
    if (inactive.value.has(field.fieldId)) {
      jobs.get(field.fieldId)?.abort()
      delete checks.value[field.fieldId]
      delete keywords.value[field.fieldId]
      delete omitted.value[field.fieldId]
    }
    if (!inactive.value.has(field.fieldId) && feedback.value[field.fieldId]?.action !== 'check' &&
        field.fieldId !== id && !field.contextFields?.includes(id) &&
        !((objectChanged || conditionalChange) && field.contextFields?.length)) continue
    delete feedback.value[field.fieldId]
    if (assisting.value === field.fieldId) {
      jobs.get('assist')?.abort()
      assisting.value = ''
    }
  }
  if (persist) save()
}

/**
 * 用途 失焦或选择后只运行本空的本地校验。
 * 参数 id 为需要校验的字段标识。
 * 返回值 当前响应是否校验通过，取消、失败或过期返回假。
 */
async function validate(id: string) {
  if (inactive.value.has(id)) return false
  const signal = begin(id)
  try {
    const result = await assistantRequest('validate', { fieldId: id, value: values.value[id] ?? '' }, signal)
    if (signal.aborted || result.fieldId !== id) return false
    checks.value[id] = result
    return result.valid === true
  } catch (error) {
    if (!signal.aborted && !isAbort(error)) {
      checks.value[id] = { fieldId: id, valid: false, errors: [message(error)], warnings: [] }
    }
  }
  return false
}

/**
 * 用途 定位当前指引，窄屏布局下滚动至随身面板。
 * 参数 id 为用户指定的字段。
 * 返回值 无。
 */
function inspect(id: string) {
  active.value = id
  guideArea.value?.firstElementChild?.scrollTo({ top: 0 })
  if (window.matchMedia('(max-width: 960px)').matches) {
    guideArea.value?.scrollIntoView({ block: 'start' })
  }
}

/**
 * 用途 将范例或模型建议应用到当前空，并触发单空复检。
 * 参数 value 为选择采用的文字，candidate 为待核实的原始建议，使用范例时省略。
 * 返回值 无。
 */
function apply(value: string, candidate?: Advice) {
  const id = current.value?.fieldId
  if (!id || inactive.value.has(id) || proofIDs.includes(id)) return
  const before = values.value[id] ?? ''
  if (before === value) return
  if (candidate) {
    if (candidate !== feedback.value[id] || candidate.fieldId !== id || candidate.original !== before ||
        candidate.suggestionText !== value) {
      notice.value = '本栏或建议已变化，请重新核对。'
      return
    }
    try {
      if (!owner.value || unreadable.value) throw new Error('请先备份并恢复当前草稿。')
      guardDraft()
      checkpoint(owner.value, batch.value, '采纳前 · ' + current.value!.section)
    } catch (reason) {
      notice.value = '未能保留原稿，取消采纳。' + message(reason)
      return
    }
  }
  edit(id, value)
  if (candidate) {
    adoption.value = { id, before, after: value }
    notice.value = '已填入，可在填写指引撤销本栏采纳，或从草稿版本恢复。'
  }
  void validate(id)
  formArea.value?.querySelector('.selected')?.scrollIntoView({ block: 'nearest' })
}

/**
 * 用途 撤回最近一次单栏采纳，保留其他字段的后续修改与未解决风险。
 * 参数 无。
 * 返回值 无，若当前栏目已改变或重新核对，则不再覆写。
 */
function undoAdoption() {
  const last = adoption.value
  if (!last || current.value?.fieldId !== last.id || inactive.value.has(last.id) ||
      values.value[last.id] !== last.after || assisting.value) return
  edit(last.id, last.before)
  notice.value = '已恢复本栏原文，其他栏位保持不变。'
  void validate(last.id)
}

/**
 * 用途 使用同一份导出预检核对本栏，先定位确定的问题，缺少补充事实的选框仅做规则核对。
 * 参数 id 为当前目标，hasFacts 表示有关键词或勾选事实，signal 为本次请求的取消信号。
 * 返回值 是否继续单空模型核对，已收起、已改动或存在本栏问题时为假。
 */
async function reviewField(id: string, hasFacts: boolean, signal: AbortSignal) {
  const snapshot = pages.value
  const report = await reviewPages(snapshot, guideIndex.value, signal)
  if (signal.aborted || inactive.value.has(id)) return false
  const sheet = snapshot.findIndex(page => page.slot === subject.value.current)
  const issues = fieldIssues(id, guides.value, inactive.value, report.issues, sheet)
  const selection = guideIndex.value.get(id)?.validatorRule.options?.length
  if (issues.length || (selection && !hasFacts && !pending.value[id])) {
    localReview.value = { id, issues }
    return false
  }
  return true
}

/**
 * 用途 响应生成或检查操作，仅将本空和预览勾选的事实用于模型分析。
 * 参数 fieldId 为点击所在字段，action 为生成或检查，contextValues 为本次关联项。
 * 返回值 模型请求任务，结果只归属于原字段。
 */
async function assist(fieldId: string, action: 'generate' | 'check', contextValues?: Values) {
  if (proofIDs.includes(fieldId) || inactive.value.has(fieldId) || !owner.value || assisting.value ||
      (action === 'check' && !values.value[fieldId]?.trim())) return
  active.value = fieldId
  const prior = pending.value[fieldId]
  if (action === 'check' && prior && (prior.sourceSheet && prior.sourceSheet !== dataSheet.value.values ||
      prior.sources?.some(id => !contextValues?.[id]))) {
    const sheet = subject.value.sheets.findIndex(s => s.values === prior.sourceSheet)
    const names = prior.sources?.map(id => guideIndex.value.get(id)?.section ?? id).join('、')
    notice.value = '原问题需按原范围复查，请核对并关联' + (names || '原始资料') +
      (prior.sourceSheet ? (sheet < 0 ? '。原表六已删除，请从历史版本恢复。' : '，切换至表六第 ' + (sheet + 1) + ' 张。') : '。')
    return
  }
  const body = {
    fieldId, action, contextValues,
    currentText: values.value[fieldId] ?? '',
    userKeywords: keywords.value[fieldId] ?? '',
  }
  const signal = begin('assist')
  reviewing.value = action === 'check'
  localReview.value = undefined
  notice.value = ''
  assisting.value = fieldId
  delete feedback.value[fieldId]
  try {
    if (action === 'check') {
      const hasFacts = !!body.userKeywords.trim() || !!Object.keys(contextValues ?? {}).length
      if (!await reviewField(fieldId, hasFacts, signal) || signal.aborted) return
    }
    delete keywords.value[fieldId]
    const result = await assistantRequest('assist', body, signal, true)
    if (signal.aborted) return
    if (result.fieldId !== fieldId) throw new Error('建议与当前填写空不符，已忽略')
    const sourcesUsed = Object.keys(contextValues ?? {})
    const target = batchPart(batch.value, fieldId)
    if (action === 'check' && adoption.value?.id === fieldId) adoption.value = undefined
    if (recordCheck(target.pending, action, result, sourcesUsed, values.value, dataSheet.value.values)) {
      save()
      if (located.value?.aiField === fieldId) {
        located.value.message = pending.value[fieldId]?.message ?? '本栏复查已通过，请重新预检。'
      }
    }
    const sources = Object.entries(contextValues ?? {}).map(([id, value]) => ({
      section: guideIndex.value.get(id)?.section ?? id, value,
    }))
    feedback.value[fieldId] = {
      ...result, action, sources, original: body.currentText, keywords: body.userKeywords,
    }
    if (current.value?.fieldId === fieldId) await nextTick(() => inspect(fieldId))
  } catch (error) {
    if (!signal.aborted) notice.value = message(error)
  } finally {
    if (!signal.aborted) {
      assisting.value = ''
      reviewing.value = false
    }
  }
}

/**
 * 用途 关闭预检并跨文档、跨章节定位，即使目标条件未触发也允许查看。
 * 参数 id 为点击的填写空，issue 是本次预检发现的问题。
 * 返回值 等待表单刷新后进行键盘聚焦与滚动的任务。
 */
async function locate(id: string, issue: PreflightIssue) {
  const field = guideIndex.value.get(id)
  if (!field) return
  preflightOpen.value = false
  const slot = pages.value[issue.sheetIndex ?? 0]?.slot
  if (slot !== undefined && slot !== subject.value.current &&
      (id.startsWith('form_t6_') || issue.relatedFieldIds?.some(peer => peer.startsWith('form_t6_')))) {
    selectPart('sheet', slot)
  }
  if (field.cellId === addressID) addressOpen.value = true
  switchStep(field.docType)
  group.value = groupName(field)
  located.value = {
    id, message: id === issue.fieldId ? issue.message :
      '关联问题在「' + guideIndex.value.get(issue.fieldId)?.section + '」中。' + issue.message,
    aiField: issue.code === 'ai' ? issue.fieldId : undefined,
  }
  active.value = id
  await nextTick()
  const input = document.getElementById(id)
  if (!input || !formArea.value?.contains(input)) return
  const entry = input.closest('.entry')
  const checked = entry?.querySelector<HTMLInputElement>('.choices input:checked')
  const target = checked ?? input
  target.focus({ preventScroll: true })
  entry?.scrollIntoView({ block: 'start' })
  guideArea.value?.firstElementChild?.scrollTo({ top: 0 })
}

/**
 * 用途 根据预检决定下载两份材料，无法映射的选框仅从本次导出副本中排除。
 * 参数 skip 为已告知的异常选框，draft 表示按草稿下载。
 * 返回值 下载请求任务。
 */
async function download(skip: SkippedOption[], draft: boolean) {
  if (downloading.value || !owner.value) return
  preflightOpen.value = false
  const body = packet(pages.value, skip, true)
  const signal = begin('export')
  downloading.value = true
  notice.value = ''
  try {
    const blob = await assistantRequest('export', body, signal)
    if (signal.aborted) return
    const link = document.createElement('a')
    link.href = URL.createObjectURL(blob)
    link.download = '等保备案与定级报告标准材料包.zip'
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 30000)
    notice.value = draft ? '已发起草稿下载，请先核对预检提示再提交。'
      : '已发起下载。请核对备案表 DOC、DOCX 和定级报告 DOCX，选择一种备案表上传。'
  } catch (error) {
    if (!signal.aborted) notice.value = message(error)
  } finally {
    if (!signal.aborted) downloading.value = false
  }
}

/**
 * 用途 其他标签页切换登录身份时，清除旧页面并重新经过路由会话校验。
 * 参数 event 为同源存储变更事件。
 * 返回值 无。
 */
function changed(event: StorageEvent) {
  if ((event.key === owner.value || event.key === null) && event.newValue !== saved) {
    changedElsewhere.value = true
    draftStatus.value = '其他页面已更新草稿，暂停自动保存。请在「草稿与资料」备份本页后刷新。'
  }
  if (event.key === sessionChangeKey) {
    cancelAll()
    batch.value = newBatch()
    window.location.reload()
  }
}

watch(owner, load, { immediate: true, flush: 'sync' })
onMounted(() => window.addEventListener('storage', changed))
onScopeDispose(() => {
  cancelAll()
  window.removeEventListener('storage', changed)
})
</script>

<template>
  <section class="assistant" aria-labelledby="assistant-title">
    <header class="v2-page-head">
      <div>
        <h1 id="assistant-title">智能备案填报助手</h1>
        <p role="status">{{ draftStatus || '导出含备案表 DOC、DOCX 和定级报告 DOCX。' }}</p>
      </div>
      <div v-if="guides.length" class="actions">
        <button class="button neutral" type="button" :disabled="unreadable" @click="save"><Save :size="15" />保存草稿</button>
        <button class="button neutral" type="button" @click="clearOpen = true">
          <Trash2 :size="15" />清空草稿
        </button>
        <button class="button primary" type="button" :disabled="downloading || !!assisting || !!readingProof" @click="preflightOpen = true">
          <Download :size="16" />{{ downloading ? '正在导出…' : readingProof ? '正在处理图片…' : assisting ? '等待核对完成…' : '导出标准 Word 材料包' }}
        </button>
      </div>
    </header>

    <AsyncState :loading="loading" :error="failure" @retry="load">
      <nav class="suite" aria-label="填报工具">
        <div v-for="(links,i) in shortcuts" :key="i">
          <button v-for="name in links" :key="name" type="button" :disabled="!!assisting || downloading || !!readingProof"
            @click="openTool(name)">{{ panels[name] }}</button>
        </div>
      </nav>
      <div class="batch-row">
        <label>当前定级对象
          <select aria-label="当前定级对象" :value="batch.selected" :disabled="downloading"
            @change="selectPart('object', Number(($event.target as HTMLSelectElement).value))">
            <option v-for="(item, i) in batch.objects" :key="i" :value="i">
              {{ i + 1 }} · {{ item.values.form_t2_01_system_name || item.values.report_title_name || '未命名对象' }}
            </option>
          </select>
        </label>
        <button type="button" class="text-action" :disabled="downloading" @click="selectPart('object')">＋ 添加对象</button>
        <button v-if="batch.objects.length > 1" type="button" class="text-action" :disabled="downloading"
          @click="removing = 'object'">移除当前对象</button>
        <small>本批共享封面和表一，导出仅包含当前对象及其表六。</small>
        <small v-if="subject.wordDetails?.form_layout">
          {{ Number(pages[0]?.values.form_t2_total) > 1
            ? '本批有多个已填对象，原件版式已保留，备案表采用 2025 模板及本批张次。'
            : '原件版式匹配时沿用其印刷张次，请核对是否另有续表。' }}
        </small>
      </div>
      <details v-if="subject.wordDetails && Object.keys(subject.wordDetails).length" class="word-details">
        <summary>当前对象的 Word 附加内容 · {{ Object.keys(subject.wordDetails).length }} 项 · 查看或移除</summary>
        <p>仅随当前对象预览或导出，不送至 AI、证明识别或预检。取消网络互联选项会移除对应备注。</p>
        <section v-for="(value, id) in subject.wordDetails" :key="id">
          <div>
            <strong>{{ wordTitle(id, guides) }}</strong>
            <button type="button" class="text-action" :aria-label="'移除' + wordTitle(id, guides)"
              :disabled="downloading || !!assisting || !!readingProof" @click="removeDetail(id)">移除</button>
          </div>
          <WordDetailValue :id="id" :value="value" />
        </section>
      </details>
      <nav class="v2-tabs" aria-label="材料步骤">
        <button v-for="doc in documents" :key="doc.type" type="button"
          class="v2-tab" :class="{ active: doc.type === step }" :aria-pressed="doc.type === step"
          @click="switchStep(doc.type)">
          <component :is="doc.icon" :size="16" />{{ doc.label }}
          <small>{{ guides.filter(f => f.docType === doc.type).length }} 项</small>
        </button>
        <button type="button" class="v2-tab" :disabled="!!assisting || downloading || !!readingProof"
          @click="openTool('preview')"><FileText :size="16" />第三步 · 材料预览</button>
      </nav>
      <div class="selection">
        <nav class="groups" aria-label="填写章节">
          <button v-for="name in groups" :key="name" type="button" :aria-pressed="!filter && group === name"
            @click="filter = ''; group = name; active = ''">{{ name }}</button>
        </nav>
        <label class="toggle-all"><input v-model="showAll" type="checkbox">显示全部条件项</label>
        <input v-model="filter" type="search" aria-label="查找字段或选项" placeholder="查找字段或选项">
      </div>
      <div v-if="notice" role="status" class="notice">
        <span>{{ notice }}</span><button type="button" aria-label="关闭通知" @click="notice = ''">×</button>
      </div>
      <div v-if="current" class="columns">
        <section ref="formArea" class="panel sheet" aria-label="填写材料">
          <header>
            <strong>{{ filter.trim() ? '匹配结果' : group }} · {{ visible.length }} 项</strong>
            <small v-if="sheetNumber" class="numbering">{{ sheetNumber }}</small>
            <span>本份已填 {{ filled }} / {{ applicable.length }}</span>
            <progress :value="filled" :max="applicable.length" aria-label="已填进度" />
          </header>
          <div v-if="group === '表六' && !filter.trim()" class="batch-row sheet-bar">
            <label>数据类别
              <select aria-label="当前表六" :value="subject.current" :disabled="downloading"
                @change="selectPart('sheet', Number(($event.target as HTMLSelectElement).value))">
                <option v-for="(part, i) in subject.sheets" :key="i" :value="i">
                  {{ i + 1 }} · {{ part.values.form_t6_01_name || part.values.form_t6_03_category || '未填数据名称' }}
                </option>
              </select>
            </label>
            <button type="button" class="text-action" :disabled="downloading || subject.sheets.length >= 100"
              @click="selectPart('sheet')">＋ 添加表六</button>
            <button v-if="subject.sheets.length > 1" type="button" class="text-action"
              :disabled="downloading" @click="removing = 'sheet'">移除当前表六</button>
            <small>每类数据填写一张，每个对象最多 100 张，空白预留表不计入张数。</small>
          </div>
          <div v-for="cell in cells" :key="cell.key" :class="{ combined: cell.combined,
            address: cell.key === addressID }" :role="cell.combined ? 'group' : undefined"
            :aria-label="cell.combined ? cell.label : undefined">
            <div v-if="cell.combined" class="cell-heading">
              <strong>{{ cell.label }}</strong>
              <button v-if="cell.key === addressID" type="button" class="text-action"
                :aria-expanded="addressOpen" @click="addressOpen = !addressOpen">
                {{ addressOpen ? '收起分项' : '分项核对' }}
              </button>
            </div>
            <div v-if="cell.key === addressID && cell.combined" class="whole-address">
              <input type="text" aria-label="单位完整地址" aria-required="true" :value="addressText"
                autocomplete="off" placeholder="例如 浙江省杭州市西湖区示例路18号2幢"
                @focus="active = addressID" @input="inputAddress(($event.target as HTMLInputElement).value)"
                @blur="validateAddress">
              <small>一次填写完整地址，或用 / 分隔省、市、区县和详细地址。请核对分段。</small>
            </div>
            <FilingField v-for="field in cell.items" :key="field.fieldId + '-' + batch.selected"
              v-show="cell.key !== addressID || !cell.combined || addressOpen || !!pending[field.fieldId]"
              :compact="cell.combined" :group-label="cell.label" :guide="field"
              :selected="current.fieldId === field.fieldId" :value="values[field.fieldId] ?? ''"
              :validation="checks[field.fieldId]" :busy="!!assisting || !!readingProof || downloading"
              @proof="uploadProof(field.fieldId, $event)"
              @focus="active = field.fieldId" @inspect="inspect(field.fieldId)"
              @edit="edit(field.fieldId, $event)" @validate="validate(field.fieldId)"
              :related="relatedFields(field, guideIndex, values, objectConflict, inactive)"
              :reuse="reuseOptions(field, guideIndex, values, objectConflict)"
              :inactive="inactive.has(field.fieldId)"
              v-model:omitted="omitted[field.fieldId]" v-model:keywords="keywords[field.fieldId]"
              @assist="(action, contextValues) => assist(field.fieldId, action, contextValues)">
              <div v-if="located?.id === field.fieldId && !inactive.has(field.fieldId)" class="review-return">
                <span>{{ located.message || '填写已变动，请重新预检。' }}</span>
                <button type="button" class="text-action" :disabled="downloading || !!assisting || !!readingProof"
                  @click="preflightOpen = true">重新预检</button>
              </div>
              <div v-if="localReview?.id === field.fieldId" class="rule-review" role="status">
                <template v-if="localReview.issues.length">
                  <strong>本栏有 {{ localReview.issues.length }} 处待核对，点击定位。未调用 AI。</strong>
                  <button v-for="(issue, i) in localReview.issues" :key="i" type="button"
                    class="text-action" @click.stop="locate(issue.fieldId, issue)">
                    {{ guideIndex.get(issue.fieldId)?.section }} · {{ issue.message }} →
                  </button>
                </template>
                <span v-else>本栏规则核对通过，已检查选项和适用的关联栏。未调用 AI，请核实实际情况。</span>
              </div>
              <p v-if="!inactive.has(field.fieldId) && pending[field.fieldId] &&
                (located?.id !== field.fieldId || located.aiField !== field.fieldId)"
                class="warning-message">{{ checkMessage(pending[field.fieldId]) }}</p>
              <button v-if="pending[field.fieldId] && (field.validatorRule.type === 'date' ||
                field.fieldId.startsWith('form_t1_03_') || proofIDs.includes(field.fieldId))" type="button" class="text-action"
                :disabled="!values[field.fieldId]?.trim() ||
                  (proofIDs.includes(field.fieldId) && !proofData.test(values[field.fieldId]!))" @click="confirmLegacy(field)">
                已对照原始材料核实本栏，复核旧提示
              </button>
              <details v-if="retained.has(field.fieldId)" class="retained">
                <summary>当前{{ values[field.fieldId]?.trim() ?
                  '已选「' + optionValues(field.validatorRule, values[field.fieldId]!).join('、') + '」' : '未选择' }}，
                  {{ retained.get(field.fieldId)?.length }} 项旧内容仅保留在草稿，本次不会导出。</summary>
                <p v-for="item in retained.get(field.fieldId)" :key="item.fieldId">
                  {{ item.section }} · {{ proofIDs.includes(item.fieldId) ? '已保留附件信息' : values[item.fieldId] }}
                </p>
                <p>重新选择对应选项即可恢复填写和核对。</p>
              </details>
            </FilingField>
          </div>
          <footer v-if="!filter.trim()">
            <button v-if="groups.indexOf(group) > 0" type="button" class="text-action"
              @click="move(-1)">上一节</button>
            <button v-if="groups.indexOf(group) < groups.length - 1 || step === 'filing_form'"
              type="button" class="text-action" @click="move(1)">
              {{ groups.indexOf(group) < groups.length - 1 ? '下一节' : '填写定级报告' }} →
            </button>
          </footer>
        </section>
        <div ref="guideArea" class="guide-area">
          <FieldGuidePanel v-if="currentGuide" :key="current.fieldId" :guide="currentGuide" :busy="assisting === current.fieldId"
            :can-undo="!assisting && adoption?.id === current.fieldId" @undo="undoAdoption"
            :inactive="inactive.has(current.fieldId)" :result="feedback[current.fieldId]" @apply="apply" />
        </div>
      </div>
      <p v-else-if="!filter.trim() && group === '表五'" class="panel empty">
        表五适用于第三级及以上的定级对象。请先核对表三等级。已填内容仅保留在草稿，本次不会导出。
        <button type="button" class="text-action" @click="showAll = true">查看已收起栏位</button>
      </p>
      <p v-else class="panel empty">未找到匹配的填写空，请尝试其他字段名或选项编号。</p>
    </AsyncState>

    <V2RouteDialog v-if="tool" :key="tool" :label="panels[tool]" :width="1080"
      :class="{ 'composition-dialog': tool === 'selfcheck' || tool === 'draft_set' }" @close="openTool()">
      <div class="suite-panel">
        <p v-if="panelError" class="error" role="alert">{{ panelError }}</p>
        <DraftLibrary v-if="tool === 'library'" :unreadable="unreadable" :owner="owner" :guides="guides" :values="values"
          :batch="batch" @restore="replaceDraft" @apply="mergeFields" />
        <Interview v-else-if="tool === 'interview'" :guides="guides" :values="values" :batch="batch"
          @apply="mergeFields" @locate="jump" />
        <PortalCorrection v-else-if="tool === 'portal'" :owner="owner" :guides="guides"
          :values="values" :batch="batch" @apply="mergeFields" @locate="jump"
          @review="reviewAll" @import="openTool('import', $event)" />
        <MaterialTools v-else-if="tool === 'import' || tool === 'ocr' || tool === 'preview'"
          :guides="guides" :values="values" :pages="pages" :mode="tool"
          :incoming="incoming" @merge="mergeFields" @reset-error="panelError = ''" @locate="jump" />
        <Readiness v-else-if="tool === 'grade'" :guides="guides" :values="values" @locate="jump" @review="reviewAll" />
        <CompositionPanel v-else :guides="guides" :values="values" :pages="pages" :mode="tool"
          @apply="mergeFields" @locate="jump" />
      </div>
    </V2RouteDialog>
    <PreflightDialog v-if="preflightOpen" :guides="guideIndex" :pages="pages"
      @close="preflightOpen = false" @locate="locate" @download="download" />
    <V2RouteDialog v-if="removing" :width="460" label="移除草稿" @close="removing = undefined">
      <div class="prompt">
        <h2>{{ removing === 'object' ? '移除当前对象和所属全部表六？' : '移除当前这张表六？' }}</h2>
        <p>仅删除所选草稿，其他材料将自动重新编号。移除前会保存本机版本。</p>
        <div class="actions">
          <button type="button" class="button neutral" @click="removing = undefined">取消</button>
          <button type="button" class="button danger" @click="removePart">确认移除</button>
        </div>
      </div>
    </V2RouteDialog>
    <V2RouteDialog v-if="clearOpen" :width="490" label="清空草稿" @close="clearOpen = false">
      <div class="prompt">
        <h2>清空当前账号的草稿？</h2>
        <p>将删除本浏览器中当前单位本批次所有对象、表六和定级报告草稿，本机版本、分工备份和资料库将保留。</p>
        <div class="actions">
          <button class="button neutral" type="button" @click="clearOpen = false">取消</button>
          <button type="button" class="button danger" @click="clearDraft">确认清空</button>
        </div>
      </div>
    </V2RouteDialog>
  </section>
</template>

<style scoped>
.word-details { padding: 10px 14px; font-size: 14px; background: var(--paper); overflow-wrap: anywhere; }
.word-details summary { cursor: pointer; color: var(--primary); font-weight: 600; }
.word-details p { color: var(--muted); margin-top: 8px; }
.word-details section { display: grid; gap: 8px; margin-top: 12px; max-height: 55vh; overflow: auto; }
.word-details section div { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.word-details button { flex: none; }
.suite, .suite div { display: flex; align-items: center; flex-wrap: wrap; gap: 5px; }
.suite { background: var(--paper); padding: 7px 12px; border-radius: 10px; border: 1px solid var(--line); }
.suite div + div { border-left: 1px solid var(--line); padding-left: 5px; }
.suite button { border: 0; color: var(--primary); background: transparent; padding: 8px; font-size: 14px; font-weight: 600; cursor: pointer; }
.suite button:hover { background: var(--c-primary-50); border-radius: 6px; }
.suite-panel { max-height: 82dvh; padding: 28px; overflow: auto; }
.suite-panel .error { position: sticky; top: 0; background: #fff4ed; color: #933516; padding: 8px; z-index: 2; }
@media (max-width: 690px) {
  .suite div + div { border-left: 0; padding-left: 0; }
  .suite-panel { padding: 36px 14px 14px; }
}
.composition-dialog :deep(.v2-route-close) { position: absolute; top: 19px; right: 19px; }
.composition-dialog .suite-panel { max-height: none; overflow: visible; padding: 8px 12px; }
@media (max-width: 760px) {
  .composition-dialog .suite-panel { padding: 0; }
}
.retained, .rule-review { padding: 8px 0; font-size: 13px; line-height: 1.7; overflow-wrap: anywhere; }
.retained summary { cursor: pointer; }
.rule-review { display: grid; justify-items: start; gap: 5px; }
.rule-review button { white-space: normal; text-align: left; }
.assistant { min-width: 0; }
.batch-row, .batch-row label, .cell-heading {
  display: flex; gap: 10px; align-items: center; flex-wrap: wrap; font-size: 14px;
}
.batch-row { padding: 10px 0; }
.batch-row label { min-width: 0; max-width: 100%; font-weight: 600; }
.batch-row select { max-width: 100%; width: min(290px, 62vw); background: var(--paper); }
.batch-row small, .cell-heading small { color: var(--muted); font-size: 12px; }
.sheet-bar { padding: 10px 19px; border-bottom: 1px solid var(--line); }
.numbering { color: var(--primary); }
.sheet > div + div { border-top: 1px solid var(--line); }
.combined { padding: 15px 19px; display: grid; grid-template-columns: repeat(2,minmax(0,1fr)); gap: 12px; }
.combined:focus-within { background: var(--c-primary-50); }
.cell-heading, .combined :deep(.has-options) { grid-column: 1/-1; }
.whole-address { grid-column: 1/-1; display: grid; gap: 5px; }
.whole-address input { width: 100%; min-width: 0; background: var(--paper); }
.whole-address small { color: var(--muted); font-size: 12px; }
.address { grid-template-columns: repeat(3,minmax(0,1fr)); }
.address :deep(.entry:last-child) { grid-column: 1/-1; }
@media (max-width: 560px) { .combined { grid-template-columns: 1fr; } }
.v2-page-head, .actions, .selection, .groups, .sheet header, footer, .notice {
  display: flex; flex-wrap: wrap; align-items: center; gap: 9px;
}
.v2-tab { display: flex; align-items: center; gap: 6px; background: transparent; }
.v2-tab small { font-size: 12px; font-weight: 400; }
.selection { margin: 0 0 15px; justify-content: space-between; }
.selection > input { width: min(210px,100%); background: var(--paper); }
.groups { gap: 5px; }
.groups button {
  font-size: 13px; padding: 6px 12px; border-radius: 6px; color: var(--muted);
  background: var(--paper); border: 1px solid var(--line);
}
.groups button:hover { border-color: var(--primary); color: var(--primary); }
.groups [aria-pressed="true"] {
  background: var(--primary); border-color: var(--primary); color: white;
}
.toggle-all, .review-return { display: flex; align-items: center; gap: 7px; font-size: 13px; }
.toggle-all { white-space: nowrap; cursor: pointer; color: var(--muted); }
.toggle-all input { min-height: 0; height: 15px; width: 15px; accent-color: var(--primary); }
.review-return {
  padding: 10px 14px; margin-bottom: 12px; border-radius: 7px;
  justify-content: space-between; background: var(--paper); color: var(--primary);
}
.review-return button { flex: none; }
.columns { display: grid; grid-template-columns: minmax(0, 1.55fr) minmax(320px, 1fr); gap: 18px; }
.guide-area, .sheet { min-width: 0; scroll-margin-top: 90px; }
.sheet { padding: 0; overflow: hidden; align-self: start; }
.sheet header, footer { padding: 13px 19px; }
.sheet header { border-bottom: 1px solid var(--line); }
.sheet header span { margin-left: auto; font-size: 12px; color: var(--muted); }
progress { accent-color: var(--primary); width: 76px; height: 7px; }
footer { border-top: 1px solid var(--line); }
footer button:last-child { margin-left: auto; }
.notice {
  flex-wrap: nowrap; position: fixed; z-index: 15; bottom: 20px; left: 50%; transform: translateX(-50%);
  padding: 10px 16px; background: var(--text); color: white; border-radius: 7px;
  max-width: 90vw; width: max-content; box-shadow: var(--role-elevation);
}
.notice button { border: 0; color: white; background: transparent; font-size: 18px; padding: 4px 6px; }
.empty { padding: 36px; text-align: center; }
.prompt { display: grid; gap: 14px; padding: 24px; }
.prompt h2 { font-size: 17px; margin: 0; }
.prompt p { margin: 0; font-size: 13px; line-height: 1.7; color: var(--muted); }
.prompt .actions { justify-content: flex-end; }
@media (max-width: 960px) {
  .columns { grid-template-columns: 1fr; }
  .selection > input { width: 100%; }
}
@media (max-width: 560px) {
  .v2-tabs { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 2px; }
  .v2-tab { justify-content: center; font-size: 13px; padding: 9px 2px; }
  .v2-tab :deep(svg) { display: none; }
  .v2-tab small, progress { display: none; }
  .v2-tab { min-width: 0; white-space: normal; }
  .actions .button { padding: 7px 9px; }
  .groups button { padding: 6px 9px; }
}
</style>
