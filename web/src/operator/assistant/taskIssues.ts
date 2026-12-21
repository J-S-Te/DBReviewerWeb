import { numberedPages, reviewPages, type Batch } from './batch.ts'
import { pendingIssues, type Guide } from './fields.ts'
import { listTaskFormalLinks, type TaskFormalLink } from './platformFormalLinks.ts'
import { currentCorrectionItems, linkedCorrectionItems } from './portalTasks.ts'
import { deepRows, distinctIssues, returnRows, ruleRows, type IssueScope, type TaskIssue } from './closure.ts'
import {
  getTaskDeepCheck, listTaskDeepChecks, validateTaskDeepCheck, validateTaskDeepCheckListPage,
  type TaskDeepCheckSummary,
} from './platformDeepChecks.ts'

export interface IssueRequest extends Omit<IssueScope, 'objectIndex'> {
  batch: Batch
  guides: Guide[]
  unit: string
  saved: boolean
  signal: AbortSignal
}
interface ArchiveIndex {
  records: TaskDeepCheckSummary[]
  limited: boolean
}

/**
 * 用途 从最新归档开始有界读取，精确匹配版本，避免把历史结果套在新稿上。
 * 参数 request 为清单打开时的任务及可取消请求。
 * 返回值 可用于该修订的深查摘要和历史读取边界。
 */
async function archiveIndex(request: IssueRequest): Promise<ArchiveIndex> {
  const records: TaskDeepCheckSummary[] = []
  let cursor: string | undefined
  for (let page = 0; page < 3; page++) {
    const query = cursor ? { limit: 100, cursor } : { limit: 100 }
    const data = validateTaskDeepCheckListPage(await listTaskDeepChecks(request.taskId, query, request.signal))
    for (const item of data.items) {
      if (item.revision === request.revision && item.resourceVersion === request.resourceVersion &&
          !records.some(record => record.objectIndex === item.objectIndex)) records.push(item)
    }
    cursor = data.nextCursor
    if (!cursor || records.length === request.batch.objects.length) break
  }
  return { records, limited: !!cursor }
}

/**
 * 用途 恢复对象保存的补正进度并核实正式轮次，未建立计划时读取关联办件。
 * 参数 request 为当前任务，objectIndex 为对象位置，links 为本人本任务的正式关联。
 * 返回值 当前公开补正清单及无法核实的范围。
 */
async function returnedRows(request: IssueRequest, objectIndex: number, links: TaskFormalLink[]) {
  const { taskId, batch, guides, signal, unit } = request
  const object = batch.objects[objectIndex]!
  const raw = object.correctionRaw ?? JSON.stringify(object.correctionState)
  const rows: TaskIssue[] = []
  const warnings: string[] = []
  if (raw) {
    try {
      // 只用原始下标选择待验证张次，绑定关系仍由补正模块完整校验。
      const sheetIndex = JSON.parse(raw).sheetIndex
      if (!Number.isInteger(sheetIndex) || !object.sheets[sheetIndex]) throw new Error('张次已变化')
      const expected = { taskId, objectIndex, sheetIndex, guides, unit }
      const values = { ...batch.shared.values, ...object.values, ...object.sheets[sheetIndex]!.values }
      const items = await currentCorrectionItems(raw, expected, values, signal)
      rows.push(...returnRows(items, objectIndex, sheetIndex))
    } catch {
      warnings.push('补正进度或公开轮次未能核实，请打开历史与补正。')
    }
  }
  for (const link of links.filter(item => item.objectIndex === objectIndex && item.status === 'returned')) {
    if (signal.aborted || link.organizationName !== unit || rows.some(row => row.focus?.filingId === link.filingId)) continue
    try {
      const items = await linkedCorrectionItems(link.filingId, unit, guides, signal)
      if (!items.length) warnings.push('原案有公开退回意见，请在历史与补正中查看原文。')
      rows.push(...returnRows(items, objectIndex))
    } catch {
      warnings.push('未能读取当前公开要求，请返回原案核对。')
    }
  }
  return { rows, warnings }
}

/**
 * 用途 各自隔离规则、正式要求和同版深度核验的失败，服务不可用时保留本地风险。
 * 参数 request 为任务快照，objectIndex 指定对象，links 为公开关联，archives 为同版深查索引。
 * 返回值 此对象的问题及本次未覆盖情况。
 */
async function inspectObject(request: IssueRequest, objectIndex: number, links: TaskFormalLink[],
  archives?: ArchiveIndex) {
  const { batch, guides, signal, taskId, revision, resourceVersion } = request
  const index = new Map(guides.map(guide => [guide.fieldId, guide]))
  const pages = numberedPages({ ...batch, selected: objectIndex }, guides)
  const { rows, warnings } = await returnedRows(request, objectIndex, links)
  try {
    const report = await reviewPages(pages, index, signal)
    rows.push(...ruleRows(report.issues, pages, index, objectIndex))
  } catch {
    const pending = pendingIssues(pages[0]!.pending, index, pages.slice(1).map(page => page.pending))
    rows.push(...ruleRows(pending, pages, index, objectIndex))
    warnings.push('规则预检未完成，仅保留已有风险和本地材料提示。')
  }
  const archive = archives?.records.find(item => item.objectIndex === objectIndex)
  if (archive) {
    try {
      const expected = { taskId, revision, resourceVersion, objectIndex, checkId: archive.checkId }
      const data = await getTaskDeepCheck(taskId, archive.checkId, signal)
      const record = validateTaskDeepCheck(data, expected)
      rows.push(...deepRows(record, expected, pages, index))
    } catch {
      warnings.push('同版深度自查读取失败，请重新核实。')
    }
  } else if (archives) {
    warnings.push(archives.limited ? '最近归档未找到同版深度自查，历史范围有限。' : '本版未查到深度自查归档。')
  }
  return { rows, warnings }
}

/**
 * 用途 用户打开清单后检查整批对象，按顺序限制请求压力，不启动新深查或模型请求。
 * 参数 request 为清单作用域，progress 在每个对象完成后更新进度。
 * 返回值 汇总记录与各自检查边界，离开页面时取消。
 */
export async function inspectTask(request: IssueRequest, progress: (count: number) => void) {
  const { batch, signal, taskId, saved } = request
  const warnings: string[] = []
  let links: TaskFormalLink[] = []
  let archives: ArchiveIndex | undefined
  if (saved) {
    try { links = (await listTaskFormalLinks(taskId, signal)).items }
    catch { warnings.push('办件关联暂不可用，请在原案核实是否有新的退回要求。') }
    try { archives = await archiveIndex(request) }
    catch { warnings.push('无法读取深度自查历史，请稍后重试。') }
  } else warnings.push('本页与平台版本尚未确认一致，未合并办件关联和深度自查归档。')
  const rows: TaskIssue[] = []
  for (const objectIndex of batch.objects.keys()) {
    signal.throwIfAborted()
    const result = await inspectObject(request, objectIndex, links, archives)
    signal.throwIfAborted()
    rows.push(...result.rows)
    warnings.push(...result.warnings.map(note => '对象 ' + (objectIndex + 1) + ' · ' + note))
    progress(objectIndex + 1)
  }
  return { rows: distinctIssues(rows), warnings }
}
