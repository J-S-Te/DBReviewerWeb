import type { PDFDocumentProxy } from 'pdfjs-dist'
import { onScopeDispose, provide, ref, shallowReactive, watch, type InjectionKey } from 'vue'
import { attachmentURL, params } from './api.ts'
import { loadPdfModule, openReviewPdf } from './pdfAssets.ts'
import { wordEvidenceTarget, type FilingPdfPages } from './filingReviewEvidence.ts'
import type { Attachment, FilingRuleEvidence } from './domain'

type Scope = { path: string; revision: string; attachments?: Attachment[] }
export const filingPdfPagesKey: InjectionKey<ReturnType<typeof provideFilingPdfPages>> = Symbol('filingPdfPages')

/**
 * 用途 让页签读取和预览始终指向同一份原件，保留包内完整路径。
 * 参数 path、attachment、member 分别为办件路径、已授权附件和可选成员名。
 * 返回值 站内 PDF 读取地址。
 */
export function filingPdfURL(path: string, attachment: Attachment, member?: string) {
  const url = attachmentURL(path, attachment.id)
  return member ? url + '/text' + params({ layout: 'pdf', member }) : url
}

/**
 * 用途 在本次材料审阅范围内复用原件页签，串行读取尚未打开的 PDF。
 * 参数 scope 为当前办件、材料版本和有权预览的附件清单。
 * 返回值 子组件共享的页签索引及当前画布绑定，切换材料版本时作废旧请求。
 */
export function provideFilingPdfPages(scope: Scope) {
  const active = ref('')
  const pages = shallowReactive(new Map<string, FilingPdfPages>())
  const pending = new Set<string>()
  let generation = 0
  let current: ReturnType<typeof openReviewPdf> | undefined

  /**
   * 用途 校验引用归属，禁止把未识别的 ZIP 成员当成整包或取用其他附件。
   * 参数 evidence 为本次结果中的 PDF 引用。
   * 返回值 附件清单内的 PDF 地址，无法核对时为空串。
   */
  function resolve(evidence: FilingRuleEvidence) {
    const target = wordEvidenceTarget(evidence, scope.attachments ?? [])
    if (!target || !/\.pdf$/i.test(target.member ?? target.attachment.fileName)) return ''
    return filingPdfURL(scope.path, target.attachment, target.member)
  }

  /**
   * 用途 按物理顺序保存逻辑页标签，标签读取失败仍可按物理页查看。
   * 参数 url 是同源材料地址，document 是当前画布或临时读取的 PDF。
   * 返回值 异步更新页码表，已过期的材料不会回填。
   */
  async function record(url: string, document: PDFDocumentProxy) {
    const own = generation
    const labels = await document.getPageLabels().catch(() => null)
    if (generation === own && (labels || !pages.get(url)?.labels)) {
      pages.set(url, { total: document.numPages, labels })
    }
  }

  /**
   * 用途 只为已展示且尚未预览的引用按需读页签，用后立即释放 PDF 工作线程。
   * 参数 url 为已校验的原件地址。
   * 返回值 队列处理任务，未能打开的附件可由预览器重试。
   */
  async function request(url: string) {
    if (!url || pending.has(url) || pages.has(url) || active.value === url) return
    pending.add(url)
    if (pending.size > 1) return
    const own = generation
    for (const next of pending) {
      let task: ReturnType<typeof openReviewPdf> | undefined
      try {
        const pdf = await loadPdfModule()
        if (own !== generation) return
        if (active.value === next || pages.has(next)) continue
        task = openReviewPdf(pdf, next)
        current = task
        const document = await task.promise
        if (own === generation && active.value !== next) await record(next, document)
      } catch {
        if (own === generation && !pages.has(next)) pages.set(next, { total: 0, labels: null })
      } finally {
        if (own === generation) {
          current = undefined
          await task?.destroy().catch(() => {})
          if (own === generation) pending.delete(next)
        }
      }
      if (own !== generation) return
    }
  }

  /**
   * 用途 结束当前版本的页码读取，不跨办件复用原件信息。
   * 参数 无。
   * 返回值 无。
   */
  function reset() {
    generation++
    pages.clear()
    pending.clear()
    void current?.destroy().catch(() => {})
    current = undefined
  }

  watch([() => scope.path, () => scope.revision], reset, { flush: 'sync' })
  onScopeDispose(reset)
  const index = { active, pages, resolve, record, request }
  provide(filingPdfPagesKey, index)
  return index
}
