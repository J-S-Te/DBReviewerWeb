import type { Options } from 'docx-preview'

const symbolAttribute = 'data-word-layout-symbol'

/**
 * 用途 将 Word 的已知勾选符号交给预览绘制，并保留定位使用的状态。
 * 参数 value 是渲染器发送的节点描述，render 是渲染器的默认节点构造方法。
 * 返回值 已知勾选符号为可访问的复选框图形，其他符号保留原渲染。
 */
export function wordLayoutRenderElement(value: Parameters<Options['h']>[0], render: Options['h']) {
  const node = render(value)
  // docx-preview 的普通 Word 文本使用有命名空间的 run，w:sym 另生成字体 span。
  if (typeof value === 'object' && 'tagName' in value && value.tagName === 'span' &&
    value.ns === undefined && typeof value.style === 'object' && value.style.fontFamily) {
    const symbol = node as HTMLSpanElement
    const code = symbol.textContent?.codePointAt(0) ?? 0
    const family = value.style.fontFamily.trim().replace(/^['"]|['"]$/gu, '').toLowerCase()
    const wingdings = family === 'wingdings 2'
    const checked = code === 0x0052 || code === 0xf052
    const unchecked = [0x0030, 0xf030, 0x00a3, 0xf0a3].includes(code)
    const checkbox = wingdings && checked ? '☑' : wingdings && unchecked ? '□' : ''
    symbol.setAttribute(symbolAttribute, checkbox)
    if (checkbox) {
      symbol.textContent = ''
      symbol.style.removeProperty('font-family')
      symbol.setAttribute('role', 'img')
      symbol.setAttribute('aria-label', checked ? '已勾选' : '未勾选')
    }
  }
  return node
}

/**
 * 用途 取与后端正文提取口径一致的版式文字，保留正文文字自身包含的符号。
 * 参数 paragraph 为 iframe 内渲染的正文或表格段落。
 * 返回值 用于定位的文字，按后端口径识别复选框并忽略其他 w:sym 字形。
 */
export function wordLayoutParagraphText(paragraph: HTMLElement) {
  const selector = `[${symbolAttribute}]`
  if (!paragraph.querySelector(selector)) return paragraph.textContent ?? ''
  const copy = paragraph.cloneNode(true) as HTMLElement
  copy.querySelectorAll(selector).forEach(symbol => symbol.replaceWith(symbol.getAttribute(symbolAttribute) ?? ''))
  return copy.textContent ?? ''
}
