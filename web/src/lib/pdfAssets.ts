// PDF.js 资源由 vite.config.ts 按锁定版本随应用同源打包，升级依赖时同步更新此处版本号。
export const pdfAssetRoot = '/assets/review-pdf-6.5.438/'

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
