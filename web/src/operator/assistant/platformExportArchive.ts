import { ApiError, apiResponse, isAbort } from '../../lib/api.ts'

const ROOT = '/api' as const, TASKS = '/operator/filing-assistant/tasks'
export const ARCHIVED_EXPORT_FILE_NAME = 'DBFiling.zip' as const
export const EXPORT_DOWNLOAD_UUID = /^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/
export const EXPORT_DOWNLOAD_SHA256 = /^[0-9a-f]{64}$/
export class ExportArchiveDownloadError extends Error { constructor(message: string) { super(message); this.name = 'ExportArchiveDownloadError' } }
export interface ArchivedExportDownload {
  blob: Blob; fileName: typeof ARCHIVED_EXPORT_FILE_NAME; taskId: string; checkId: string; revision: number; objectIndex: number; resultDigest: string; size: number;
}
export type ExportArchiveDownloadMetadata = Omit<ArchivedExportDownload, 'blob'>
export type ExportDownloadFailureKind = 'unavailable' | 'not_found' | 'auth' | 'permission' | 'invalid' | 'storage' | 'failed' | 'network' | 'busy'
export interface ExportArchiveDownloadState { phase: 'idle' | 'downloading' | 'success' | 'error'; busy: boolean; error: string; errorKind?: ExportDownloadFailureKind; message: string; download?: ExportArchiveDownloadMetadata }

function badResponse(label: string): never { throw new ExportArchiveDownloadError('平台归档导出 ZIP 响应不合约：' + label + '。未保存任何文件，不把 JSON/残缺/错误响应当作原始 ZIP。') }
function headerInteger(value: string | null, label: string, pattern: RegExp) { if (value === null || !pattern.test(value.trim())) badResponse(label + '无效'); const number = Number(value.trim()); if (!Number.isSafeInteger(number)) badResponse(label + '超出安全范围'); return number }
/**
 * 用途 触发浏览器保存已取得的 Blob：复用临时 object URL + 锚点 download，关闭或抛出时释放 URL，绝不打开新标签。
 * 参数 blob 为已校验二进制，fileName 为安全固定文件名，revokeDelayMs 为释放前延迟。返回值 无；不写平台、不发起二次请求。
 */
export function triggerBrowserDownload(blob: Blob, fileName: string, revokeDelayMs = 30000) {
  if (!(blob instanceof Blob) || blob.size <= 0) throw new ExportArchiveDownloadError('没有可保存的非空 ZIP 文件，未生成空文件或打开新标签。')
  if (!fileName || /[\/\x00-\x1f\x7f]/.test(fileName)) throw new ExportArchiveDownloadError('下载文件名不安全，未发起保存。')
  const url = URL.createObjectURL(blob)
  try {
    const link = document.createElement('a')
    link.href = url; link.download = fileName; link.rel = 'noopener'; link.click()
  } catch (error) { URL.revokeObjectURL(url); throw error }
  setTimeout(() => URL.revokeObjectURL(url), revokeDelayMs)
}
/**
 * 用途 只读下载已归档导出 ZIP：同源 credentials GET，无 query/Range/缓存；先校验200、关键安全头、检查归属、摘要格式、长度与 ZIP 签名，再返回 Blob。
 * 参数 taskId/checkId 为当前任务与被引用 export 归档编号；signal 可取消；options.revokeDelayMs 仅测试可选。返回值已校验二进制与来源元数据。任何失败均不触发保存。
 */
export async function downloadArchivedExportZip(taskId: string, checkId: string, signal?: AbortSignal): Promise<ArchivedExportDownload> {
  if (!taskId || !taskId.trim() || /[\x00-\x1f\x7f]/.test(taskId) || !checkId || !checkId.trim() || /[\x00-\x1f\x7f]/.test(checkId)) throw new ExportArchiveDownloadError('缺少当前平台任务或导出归档编号，未请求下载，也不打开新标签。')
  const normalized = checkId.toLowerCase()
  const response = await apiResponse(TASKS + '/' + encodeURIComponent(taskId) + '/exports/' + encodeURIComponent(checkId) + '/download', { method: 'GET', apiRoot: ROOT, credentials: 'same-origin', accept: 'application/zip', signal })
  if (response.status !== 200) badResponse('成功状态必须是完整 200，不支持 206/部分内容')
  const contentType = response.headers.get('Content-Type')?.split(';')[0]?.trim().toLowerCase()
  if (contentType !== 'application/zip') badResponse('Content-Type 不是 application/zip（JSON 错误或其它类型绝不当 ZIP 保存）')
  if (response.headers.get('Content-Disposition')?.trim() !== 'attachment; filename="DBFiling.zip"') badResponse('Content-Disposition 不是固定 attachment 安全文件名')
  if (!(response.headers.get('Cache-Control') || '').split(',').some(token => token.trim().toLowerCase() === 'no-store')) badResponse('缺少 Cache-Control no-store')
  if (response.headers.get('X-Content-Type-Options')?.trim().toLowerCase() !== 'nosniff') badResponse('缺少 X-Content-Type-Options nosniff')
  if (response.headers.get('Accept-Ranges')?.trim().toLowerCase() !== 'none') badResponse('Accept-Ranges 不是 none（不支持 Range/续传）')
  const size = headerInteger(response.headers.get('Content-Length'), 'Content-Length', /^[1-9][0-9]*$/)
  const revision = headerInteger(response.headers.get('X-Filing-Revision'), 'X-Filing-Revision', /^[1-9][0-9]*$/)
  const objectIndex = headerInteger(response.headers.get('X-Filing-Object-Index'), 'X-Filing-Object-Index', /^(0|[1-9][0-9]*)$/); if (objectIndex > 1_000_000) badResponse('X-Filing-Object-Index 超出范围')
  const headerCheckId = response.headers.get('X-Filing-Check-Id')?.trim() || '', resultDigest = response.headers.get('X-Filing-Result-Digest')?.trim() || ''
  if (!EXPORT_DOWNLOAD_UUID.test(headerCheckId) || headerCheckId.toLowerCase() !== normalized) badResponse('X-Filing-Check-Id 格式无效或不是所请求的导出归档')
  if (!EXPORT_DOWNLOAD_SHA256.test(resultDigest)) badResponse('X-Filing-Result-Digest 必须为64位小写SHA-256十六进制')
  let blob: Blob
  try { blob = await response.blob() } catch { throw new ExportArchiveDownloadError('读取平台归档导出响应体失败或连接中断，未取得完整 ZIP。未保存空文件、部分内容或错误 JSON，请手动重试。') }
  if (!(blob instanceof Blob) || blob.size <= 0) throw new ExportArchiveDownloadError('平台返回了空响应体，未保存空 ZIP 或打开新标签。')
  if (blob.size !== size) throw new ExportArchiveDownloadError('ZIP 响应体字节数（' + blob.size + '）与 Content-Length（' + size + '）不一致，响应可能被截断；未保存不完整文件。')
  let signature: Uint8Array
  try { signature = new Uint8Array(await blob.slice(0, 4).arrayBuffer()) } catch { throw new ExportArchiveDownloadError('无法读取响应体校验 ZIP 签名，未保存文件。') }
  if (signature.length < 2 || signature[0] !== 0x50 || signature[1] !== 0x4b) throw new ExportArchiveDownloadError('响应体缺少 PK ZIP 签名，可能被错误页面或 JSON 冒充；未保存为 .zip，也不打开新标签。')
  return { blob, fileName: ARCHIVED_EXPORT_FILE_NAME, taskId, checkId: headerCheckId.toLowerCase(), revision, objectIndex, resultDigest, size }
}
/** 错误映射：旧无字节与不存在分开；失败均不声称已保存或已提交，不自动重新导出/重试。 */
export function exportArchiveDownloadFailure(error: unknown): { kind: ExportDownloadFailureKind; message: string } {
  if (error instanceof ExportArchiveDownloadError) return { kind: 'invalid', message: error.message + ' 本页未生成空文件、未打开新标签，也不会自动重新导出或修改归档/清单。' }
  if (error instanceof ApiError) {
    if (error.code === 'export_archive_unavailable') return { kind: 'unavailable', message: '该历史导出没有保留可下载的 ZIP 原始字节（属于旧的无 ZIP 归档导出）。本次不能找回该次导出文件，未发起保存、不伪报成功，也不会重新生成 ZIP；不会影响当前草稿、送审清单或历史归档。如需新材料，请由你在工作台另行重新导出。' }
    if (error.code === 'not_found' || error.status === 404) return { kind: 'not_found', message: '任务或已归档导出件不存在、已失效，或不属于当前账号单位，或该检查不是 export 归档；未取得 ZIP，未保存文件，也不泄露记录类型或存在性。' }
    if (error.code === 'storage_unavailable' || error.status === 503) return { kind: 'storage', message: '平台存储或归档 ZIP 解密、长度/SHA-256 校验暂不可用，本次未取得可信原始 ZIP；未发起保存，不会把密文、残缺或错误内容当导出文件，请稍后手动重试。' }
    if (error.code === 'authentication_required' || error.status === 401) return { kind: 'auth', message: '登录状态已失效，未取得归档导出 ZIP；请重新登录后再手动下载，未生成空文件或新标签。' }
    if (error.code === 'permission_denied' || error.status === 403) return { kind: 'permission', message: '当前账号无权下载此归档导出件；未取得 ZIP，未修改任务、归档或草稿。' }
    if (error.code === 'invalid_input' || error.status === 400) return { kind: 'invalid', message: '平台未接受归档导出下载请求（参数无效或不支持部分/Range 请求）；未取得 ZIP，请手动重试完整只读 GET。' }
    if (error.status === 429) return { kind: 'failed', message: '平台服务正忙，未取得归档导出 ZIP，也未保存任何文件；请稍后手动重试。' }
    if (error.status >= 500) return { kind: 'failed', message: '平台暂时无法提供归档导出 ZIP，未取得完整文件，未生成空文件；请稍后手动重试，不把服务失败当作归档不存在。' }
    return { kind: 'failed', message: '下载归档导出 ZIP 未完成：' + (error.message || '平台拒绝了本次请求') + '。未取得可信文件，未发起保存。' }
  }
  if (error instanceof TypeError || error instanceof SyntaxError) return { kind: 'network', message: '无法连接平台或下载响应中途中断，未取得完整归档导出 ZIP；未保存空文件、部分内容或错误 JSON，也不打开新标签。只读下载可安全手动重试。' }
  return { kind: 'failed', message: '已取得平台归档 ZIP，但浏览器未能发起保存：' + (error instanceof Error && error.message ? error.message : '未知错误') + '。未生成空文件或打开新标签；请检查下载权限后手动重试。' }
}
export interface ExportArchiveDownloadOptions {
  taskId: () => string | null; download?: typeof downloadArchivedExportZip; save?: (blob: Blob, fileName: string) => void; onState?: (state: ExportArchiveDownloadState) => void;
}
function initialDownloadState(): ExportArchiveDownloadState { return { phase: 'idle', busy: false, error: '', message: '' } }
/** 模块级同 check 互斥锁：不同入口/控制器同时点击同一 task+export 也只发一次 GET、只触发一次保存。 */
const activeArchiveDownloads = new Set<string>()
/**
 * 用途 按用户点击只读下载归档导出件并触发浏览器保存；跟踪下载/成功/失败状态，不保存草稿、不提交、不重新导出。
 * 参数 options 提供当前任务、可替换下载/保存实现与状态回调。返回值控制器；同一任务+检查并发重复点击被拒绝。
 */
export class PlatformExportDownloadController {
  private state: ExportArchiveDownloadState = initialDownloadState()
  private readonly options: ExportArchiveDownloadOptions
  private readonly downloadApi: typeof downloadArchivedExportZip
  private readonly save: (blob: Blob, fileName: string) => void
  private controller?: AbortController
  private disposed = false
  constructor(options: ExportArchiveDownloadOptions) {
    this.options = options; this.downloadApi = options.download ?? downloadArchivedExportZip; this.save = options.save ?? triggerBrowserDownload; this.emit()
  }
  private emit() { this.options.onState?.({ ...this.state, ...(this.state.download ? { download: { ...this.state.download } } : {}) }) }
  private update(next: Partial<ExportArchiveDownloadState>) { this.state = { ...this.state, ...next }; this.emit() }
  snapshot() { return this.state }
  reset() { this.controller?.abort(); this.controller = undefined; this.state = initialDownloadState(); this.emit() }
  async download(checkId: string): Promise<ExportArchiveDownloadMetadata | null> {
    if (this.disposed || this.state.busy) return null
    const taskId = this.options.taskId()?.trim() || ''
    if (!taskId || !checkId || !checkId.trim()) { this.update({ phase: 'error', busy: false, errorKind: 'invalid', message: '', error: '缺少当前平台任务或已归档导出编号，未请求下载，也不生成文件或新标签。', download: undefined }); return null }
    const key = taskId + ':' + checkId.toLowerCase()
    if (activeArchiveDownloads.has(key)) { this.update({ phase: 'error', busy: false, errorKind: 'busy', message: '', error: '该任务的同一归档导出件正在下载中，本次没有重复请求或再次保存文件；请等待已有下载完成。', download: undefined }); return null }
    activeArchiveDownloads.add(key); this.controller?.abort(); const controller = new AbortController(); this.controller = controller
    this.update({ phase: 'downloading', busy: true, error: '', errorKind: undefined, message: '', download: undefined })
    try {
      const result = await this.downloadApi(taskId, checkId, controller.signal)
      if (this.disposed || controller.signal.aborted) return null
      try { this.save(result.blob, result.fileName) } catch (error) { const failure = exportArchiveDownloadFailure(error); this.update({ phase: 'error', busy: false, errorKind: failure.kind, error: failure.message, message: '', download: undefined }); return null }
      const { blob: _blob, ...metadata } = result
      this.update({ phase: 'success', busy: false, error: '', errorKind: undefined, download: metadata,
        message: '已发起下载已归档的原始导出 ZIP「DBFiling.zip」（平台第 ' + result.revision + ' 版 · 对象序号 ' + result.objectIndex + ' · 原始大小 ' + result.size + ' 字节 · SHA-256 ' + result.resultDigest + '）。这是平台归档的原始导出 ZIP，不是正式提交回执/未自动提交，也不会修改当前草稿、清单或归档。' })
      return metadata
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return null
      const failure = exportArchiveDownloadFailure(error)
      this.update({ phase: 'error', busy: false, errorKind: failure.kind, error: failure.message, message: '', download: undefined }); return null
    } finally { activeArchiveDownloads.delete(key); if (this.controller === controller) this.controller = undefined }
  }
  dispose() { this.disposed = true; this.controller?.abort() }
}
