// PDF.js 资源由 vite.config.ts 按锁定版本随应用同源打包，升级依赖时同步更新此处版本号。
export const pdfAssetRoot = (import.meta.env?.BASE_URL || '/') + 'assets/review-pdf-6.5.438/'

/**
 * 用途 按需加载同源打包的 PDF.js 阅读器主模块。
 * 参数 无。
 * 返回值 PDF.js 模块命名空间；同时把工作线程指向同版本同源脚本。
 */
export async function loadPdfModule() {
  const pdf = await import(/* @vite-ignore */ pdfAssetRoot + 'pdf.mjs')
  pdf.GlobalWorkerOptions.workerSrc = pdfAssetRoot + 'pdf.worker.mjs'
  return pdf
}

/**
 * 用途 把 PDF.js 打开原件时的异常翻译成监管员能理解的提示。
 * 参数 error 为阅读器捕获的异常，读取其异常名与 HTTP 状态。
 * 返回值 接口未接入、文件无效、需要密码或通用失败对应的中文提示。
 */
export function pdfFailureText(error: unknown): string {
  const source = (error !== null && typeof error === 'object' ? error : {}) as { name?: unknown; status?: unknown }
  const name = typeof source.name === 'string' ? source.name : ''
  const status = typeof source.status === 'number' ? source.status : 0
  if (status === 403 || status === 404 || name === 'UnexpectedResponseException'
    || name === 'MissingPDFException') {
    return '原件预览接口尚未接入本环境，暂时无法查看报告原件。'
  }
  if (name === 'InvalidPDFException') return '报告原件不是有效的 PDF 文件，请在报告详情重新上传。'
  if (name === 'PasswordException') return '报告原件已加密，请先在上传前解除密码保护。'
  return '连接业务服务失败，请稍后重试。'
}

/**
 * 用途 用同一账号、分片及资源配置打开审核原件，供画布与页码读取共用。
 * 参数 pdf 为已加载的同源 PDF.js 模块，url 为授权附件或归档成员地址。
 * 返回值 PDF.js 加载任务，持有方负责销毁。
 */
export function openReviewPdf(pdf: Awaited<ReturnType<typeof loadPdfModule>>, url: string) {
  return pdf.getDocument({
    url, withCredentials: true, disableAutoFetch: true, disableStream: true,
    rangeChunkSize: 256 * 1024,
    cMapUrl: pdfAssetRoot + 'cmaps/', cMapPacked: true,
    standardFontDataUrl: pdfAssetRoot + 'standard_fonts/',
    wasmUrl: pdfAssetRoot + 'wasm/', iccUrl: pdfAssetRoot + 'iccs/',
    // useWasm: false 适配严格 CSP（不开放 wasm-unsafe-eval）；
    // 主解析与解码已在 pdf.worker.mjs 独立线程执行，disableWorkerRendering: true 仅关闭 PDF.js v6 实验性 RendererWorker，
    // 避免额外打包 pdf.renderer.mjs 及内网浏览器 OffscreenCanvas 字体渲染兼容问题。
    useWasm: false, disableWorkerRendering: true,
  })
}
