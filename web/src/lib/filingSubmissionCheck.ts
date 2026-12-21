import { computed, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { api, errorText } from './api.ts'
import type { Attachment } from './domain.ts'
import type { FilingSubmissionFiles } from './filingSubmission.ts'
import type { handoffReference } from './filingHandoff.ts'

export interface SubmissionCheckInput {
  reference?: ReturnType<typeof handoffReference>
  files?: FilingSubmissionFiles
  filingId?: string
  version?: number
  attachments?: Attachment[]
}

interface Excerpt {
  label?: string
  paragraph: number
  exported: string
  actual: string
}

interface CheckedDocument {
  kind: 'filing_form' | 'classification_report'
  attachmentId?: string
  fileName: string
  status: 'identical' | 'changed' | 'manual' | 'wrong_kind'
  reason?: string
  exportDigest: string
  actualDigest: string
  fields?: Excerpt[]
  differences?: Excerpt[]
  differenceCount: number
}

interface CheckResult {
  taskId: string
  handoffId?: string
  revision: number
  objectIndex: number
  exportCheckId: string
  exportedAt: string
  filingId?: string
  version?: number
  documents: CheckedDocument[]
}

const kinds = ['filing_form', 'classification_report'] as const
const digest = /^[0-9a-f]{64}$/

/**
 * 用途 将用户当前选择绑定到一次明确的核验，不替代正式提交或自动送件。
 * 参数 input 为初次选中的文件、原办件当前附件和可选清单。
 * 返回值 核验所需表单，来源缺失或材料多义时返回人工提示。
 */
function checkBody(input: SubmissionCheckInput): FormData | string {
  const body = new FormData()
  if (input.reference === null) return '清单引用不完整，请返回工作台重新选择。'
  if (input.reference) {
    body.append('taskId', input.reference.taskId)
    body.append('handoffId', input.reference.handoffId)
  }
  if (input.filingId && input.version) {
    const [forms, reports] = kinds.map(kind => input.attachments?.filter(file => file.kind === kind))
    if (forms?.length !== 1 || reports?.length !== 1) {
      return '需要各一份有效的备案表和定级报告。合订件、材料包或同类多件请人工核对。'
    }
    body.append('filingId', input.filingId)
    body.append('expectedVersion', String(input.version))
    body.append('filingFormId', forms[0]!.id)
    body.append('classificationReportId', reports[0]!.id)
  } else {
    if (!input.reference) return '未选择导出清单，请人工核对实际原件。'
    const { filingForm, classificationReport } = input.files ?? {}
    if (!filingForm || !classificationReport) return '选齐备案表与定级报告后可核验。'
    body.append('filingForm', filingForm)
    body.append('classificationReport', classificationReport)
  }
  return body
}

/**
 * 用途 核对响应归属、双件类别和摘要，防止过期或残缺数据被显示为一致。
 * 参数 result 为核验响应，input 为当前办件及清单，body 是本次核验的文件引用。
 * 返回值 响应对应本次选择且两份材料信息完整时返回真。
 */
function belongsToSelection(result: CheckResult, input: SubmissionCheckInput, body: FormData) {
  if (!result?.taskId || !result.exportCheckId || !Number.isInteger(result.revision) || result.revision < 1 ||
    !Number.isInteger(result.objectIndex) || result.objectIndex < 0 || result.filingId !== input.filingId ||
    result.version !== input.version || result.documents?.length !== 2 ||
    result.handoffId !== input.reference?.handoffId?.toLowerCase() ||
    (input.reference && result.taskId !== input.reference.taskId.toLowerCase())) return false

  return kinds.every((kind, index) => {
    const doc = result.documents[index]
    const key = index === 0 ? 'filingForm' : 'classificationReport'
    return doc?.kind === kind && doc.attachmentId === (body.get(key + 'Id') ?? undefined) &&
      !!doc.fileName && digest.test(doc.actualDigest) && digest.test(doc.exportDigest) &&
      ['identical', 'changed', 'manual', 'wrong_kind'].includes(doc.status) &&
      (doc.status !== 'identical' || doc.actualDigest === doc.exportDigest) &&
      (doc.status !== 'changed' || !!doc.differences?.length)
  })
}

/**
 * 用途 将送审件核验限定在当前选择和版本，换件或离页立即取消并清除结果。
 * 参数 input 为办理页响应式原件、办件和清单。
 * 返回值 只读提示、核验状态、结果与主动核验及失效动作。
 */
export function useSubmissionCheck(input: SubmissionCheckInput) {
  const request = computed(() => checkBody(input))
  const hint = computed(() => typeof request.value === 'string' ? request.value : '')
  const result = shallowRef<CheckResult>()
  const failure = ref('')
  const busy = ref(false)
  let current: AbortController | undefined

  /**
   * 用途 作废原件、版本或页面变化前的请求和结果。
   * 参数 无。
   * 返回值 无。
   */
  function invalidate() {
    current?.abort()
    current = undefined
    busy.value = false
    failure.value = ''
    result.value = undefined
  }

  /**
   * 用途 只在用户点击时核验一次当前材料，迟到响应不得覆盖新选择。
   * 参数 无。
   * 返回值 核验请求任务，失败后保留人工办理入口。
   */
  async function check() {
    const body = request.value
    if (busy.value || typeof body === 'string') return
    invalidate()
    const controller = new AbortController()
    current = controller
    busy.value = true
    try {
      const response = await api<CheckResult>('/operator/filing-assistant/submission-checks', {
        method: 'POST', apiRoot: '/api', body, signal: controller.signal,
      })
      if (controller.signal.aborted) return
      if (belongsToSelection(response, input, body)) result.value = response
      else failure.value = '返回结果与当前材料不符，请刷新后重试。'
    } catch (error) {
      if (!controller.signal.aborted) failure.value = errorText(error)
    } finally {
      if (current === controller) busy.value = false
    }
  }

  watch(request, invalidate, { flush: 'sync' })
  onScopeDispose(invalidate)
  return { busy, hint, failure, result, check, invalidate }
}
