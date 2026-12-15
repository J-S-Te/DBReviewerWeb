const entryPattern = /^\/assets\/index-[a-zA-Z0-9_-]+\.js$/u

/**
 * 用途 核对用户当前标签页与同站首页的构建入口，帮助识别仍在使用旧版结论模板的标签页。
 * 参数 entry 是当前文档加载的入口路径，网络请求只读取本站公开首页。
 * 返回值 识别到不同的生产构建时为真，开发页、跳转、格式不符和网络失败不影响审核。
 */
export async function reviewPageUpdated(entry: string): Promise<boolean> {
  if (!entryPattern.test(entry)) return false
  try {
    const response = await fetch('/', {
      cache: 'no-store', redirect: 'error', mode: 'same-origin',
      signal: AbortSignal.timeout(4000),
    })
    if (!response.ok || !response.headers.get('content-type')?.includes('text/html')) return false
    const html = await response.text()
    const scripts = [...html.matchAll(/<script\b[^>]*\btype=["']module["'][^>]*\bsrc=["'](\/assets\/index-[\w-]+\.js)["']/giu)]
    return scripts.length === 1 && scripts[0]?.[1] !== entry
  } catch {
    // 版本提示为辅助功能。网络恢复后在下次进入或聚焦时再检查，不打断正在填写的复核意见。
    return false
  }
}
