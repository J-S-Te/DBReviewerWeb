const width = 248
const height = 154
const modalStyleId = 'screen-watermark-style'
const imageProperty = '--screen-watermark-image'
const dialogProperty = '--screen-watermark-dialog'

/**
 * 用途 把当前账号绘制成可重复平铺的小 PNG，沿用现有 CSP 的 data: 图片规则。
 * 参数 doc 为当前页面文档，account 为已验证账号的显示标识。
 * 返回值 PNG data URL，Canvas 不可用时返回空字符串。
 */
function drawTile(doc, account) {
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
  ctx.fillStyle = 'rgba(35, 67, 102, 0.22)'
  const font = '-apple-system, "PingFang SC", "Microsoft YaHei", system-ui, sans-serif'
  ctx.font = '600 16px ' + font
  ctx.fillText('仅供内部使用', 0, -11)
  ctx.font = '500 13px ' + font
  ctx.fillText('账号 ' + account, 0, 11, width - 40)
  return tile.toDataURL('image/png')
}

/**
 * 用途 在登录后的页面维护一个只用于绘制的水印覆盖层。
 * 参数 doc 为覆盖层所在文档，省略时使用当前页面。
 * 返回值 支持更新账号、清除水印和释放监听的控制器。
 */
export function createScreenWatermark(doc = document) {
  const view = doc.defaultView
  let layer
  let account = ''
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
      backgroundRepeat: 'repeat', backgroundSize: width + 'px ' + height + 'px',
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
    doc.documentElement.style.removeProperty(imageProperty)
    doc.documentElement.style.removeProperty(dialogProperty)
    layer?.remove()
    layer = undefined
    account = ''
    backgroundImage = ''
  }

  /**
   * 用途 仅在账号变化时重画瓦片，账号为空时彻底清除水印。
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

    const tile = drawTile(doc, next)
    if (!tile) {
      destroy()
      return
    }
    account = next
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
        stylesheet.href = new URL('./screen-watermark-v1.css', import.meta.url).href
        doc.head.append(stylesheet)
      }
    }
    placeLayer()
  }

  return { update, destroy }
}
