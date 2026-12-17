const width = 248
const height = 154
const modalStyleId = 'screen-watermark-style'
const imageProperty = '--screen-watermark-image'
const dialogProperty = '--screen-watermark-dialog'
const defaultTitle = '仅供内部使用'
const titleChangedEvent = 'grade-business-watermark-changed'

/**
 * 用途 把当前账号绘制成可重复平铺的小 PNG，沿用现有 CSP 的 data: 图片规则。
 * 参数 doc 为当前页面文档，title 为第一行文案，account 为已验证账号的显示标识。
 * 返回值 PNG data URL，Canvas 不可用时返回空字符串。
 */
function drawTile(doc, title, account) {
  const scale = Math.min(doc.defaultView?.devicePixelRatio || 1, 2)
  const tile = doc.createElement('canvas')
  tile.width = Math.round(width * scale)
  tile.height = Math.round(height * scale)
  const ctx = tile.getContext('2d')
  if (!ctx) return ''

  ctx.scale(scale, scale)
  ctx.translate(width / 2, height / 2)
  ctx.rotate(-Math.PI / 7)
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  ctx.fillStyle = 'rgba(35, 67, 102, 0.12)'
  const font = '-apple-system, "PingFang SC", "Microsoft YaHei", system-ui, sans-serif'
  ctx.font = '600 16px ' + font
  ctx.fillText(title, 0, -11, width - 40)
  ctx.font = '500 13px ' + font
  ctx.fillText('账号 ' + account, 0, 11, width - 40)
  return tile.toDataURL('image/png')
}

/**
 * 用途 在登录后的页面维护一个只用于绘制的水印覆盖层。
 * 参数 doc 为覆盖层所在文档，settingsPath 为当前服务的水印只读接口。
 * 返回值 支持更新账号、清除水印和释放监听的控制器。
 */
export function createScreenWatermark(doc = document, settingsPath = '/api/v1/screen-watermark') {
  const view = doc.defaultView
  let layer
  let account = ''
  let title = defaultTitle
  let settingsRequest
  let backgroundImage = ''
  let repairFrame

  /**
   * 用途 恢复覆盖层样式，并在原生全屏时移入全屏元素。
   * 参数 无。
   * 返回值 无。
   */
  function placeLayer() {
    if (!layer) return
    observer?.disconnect()
    const parent = doc.fullscreenElement || doc.body
    layer.hidden = false
    Object.assign(layer.style, {
      position: 'fixed', inset: '0', display: 'block', visibility: 'visible', opacity: '1',
      zIndex: '2147483647', pointerEvents: 'none', backgroundImage,
      backgroundRepeat: 'space', backgroundPosition: 'center',
      backgroundSize: `min(${width}px, 100%) min(${height}px, 100%)`,
    })
    if (layer.parentNode !== parent) parent.append(layer)
    observer?.observe(parent, { childList: true })
    observer?.observe(layer, { attributes: true, attributeFilter: ['style', 'hidden'] })
  }

  const observer = view?.MutationObserver && new view.MutationObserver(records => {
    if (repairFrame !== undefined || !records.some(record => record.target === layer ||
      Array.from(record.removedNodes).includes(layer))) return
    repairFrame = view.requestAnimationFrame(() => {
      repairFrame = undefined
      placeLayer()
    })
  })

  /**
   * 用途 清除当前账号的瓦片、覆盖层和监听，供退出或卸载调用。
   * 参数 无。
   * 返回值 无。
   */
  function destroy() {
    observer?.disconnect()
    if (repairFrame !== undefined) view.cancelAnimationFrame(repairFrame)
    repairFrame = undefined
    doc.removeEventListener('fullscreenchange', placeLayer)
    view?.removeEventListener?.(titleChangedEvent, applySavedTitle)
    settingsRequest?.abort()
    settingsRequest = undefined
    doc.documentElement.style.removeProperty(imageProperty)
    doc.documentElement.style.removeProperty(dialogProperty)
    layer?.remove()
    layer = undefined
    account = ''
    title = defaultTitle
    backgroundImage = ''
  }

  /**
   * 用途 把当前文案和会话账号绘制成一块水印并挂载。
   * 参数 无，读取覆盖层持有的文案与账号。
   * 返回值 无。
   */
  function render() {
    const tile = drawTile(doc, title, account)
    if (!tile) {
      destroy()
      return
    }
    backgroundImage = 'url("' + tile + '")'
    doc.documentElement.style.setProperty(imageProperty, backgroundImage)
    doc.documentElement.style.setProperty(dialogProperty, '""')
    if (!layer) {
      layer = doc.createElement('div')
      layer.setAttribute('aria-hidden', 'true')
      layer.setAttribute('data-screen-watermark', '')
      doc.addEventListener('fullscreenchange', placeLayer)
      if (!doc.getElementById(modalStyleId)) {
        const stylesheet = doc.createElement('link')
        stylesheet.id = modalStyleId
        stylesheet.rel = 'stylesheet'
        stylesheet.href = new URL('./screen-watermark-v2.css', import.meta.url).href
        doc.head.append(stylesheet)
      }
    }
    placeLayer()
  }

  /**
   * 用途 修改第一行后重绘水印，保持账号从当前认证会话取得。
   * 参数 text 为后台提供的水印文案。
   * 返回值 无。
   */
  function applyTitle(text) {
    if (!account || typeof text !== 'string' || !text || text === title) return
    title = text
    render()
  }

  /**
   * 用途 应用本页刚保存的文案，并防止较早的读取覆盖它。
   * 参数 event 为设置页保存成功后发送的文案变更事件。
   * 返回值 无。
   */
  function applySavedTitle(event) {
    settingsRequest?.abort()
    applyTitle(event.detail)
  }

  /**
   * 用途 首次登录时后台读取文案，加载期间保留默认水印。
   * 参数 无。
   * 返回值 文案加载任务，失败时保留默认文案并记录错误。
   */
  async function loadTitle() {
    const request = new AbortController()
    settingsRequest = request
    try {
      const response = await view.fetch(settingsPath, { signal: request.signal })
      if (!response.ok) throw new Error('HTTP ' + response.status)
      const settings = await response.json()
      if (!request.signal.aborted) applyTitle(settings.text)
    } catch (error) {
      if (!request.signal.aborted) console.warn('读取屏幕水印文案失败', error)
    }
  }

  /**
   * 用途 登录后显示账号，退出时清除瓦片、请求与事件监听。
   * 参数 actor 为当前已验证的账号，空值表示当前没有账号。
   * 返回值 无。
   */
  function update(actor) {
    const name = typeof actor?.name === 'string' ? actor.name.trim().replace(/\s+/gu, ' ') : ''
    const suffix = typeof actor?.id === 'string' ? actor.id.slice(-8).toUpperCase() : ''
    const next = name || suffix
    if (next === account) return
    if (!next) {
      destroy()
      return
    }
    account = next
    render()
    if (account && view?.fetch && !settingsRequest) {
      view.addEventListener(titleChangedEvent, applySavedTitle)
      void loadTitle()
    }
  }

  return { update, destroy }
}
