import assert from 'node:assert/strict'
import test from 'node:test'
import { createScreenWatermark } from '../public/assets/screen-watermark-v1.mjs'

/**
 * 用途 提供可检查的 Canvas 与 DOM 替身，记录实际水印文字和挂载状态。
 * 参数 无。
 * 返回值 文档替身、绘图记录及模拟全屏事件的入口。
 */
function fixture() {
  const tiles = []
  const listeners = new Map()
  const body = { children: [] }
  const fullscreen = { children: [] }
  const css = new Map()
  for (const parent of [body, fullscreen]) {
    parent.append = element => {
      element.remove()
      parent.children.push(element)
      element.parentNode = parent
    }
  }
  const doc = {
    body, fullscreenElement: null,
    defaultView: { devicePixelRatio: 3 },
    documentElement: {
      style: {
        setProperty: (name, value) => css.set(name, value),
        removeProperty: name => css.delete(name),
      },
    },
    head: { append: () => {} },
    getElementById: () => null,
    addEventListener: (event, callback) => listeners.set(event, callback),
    removeEventListener: event => listeners.delete(event),
    /**
     * 用途 构造用于测试的绘图画布或轻量节点。
     * 参数 tag 为 DOM 标签。
     * 返回值 记录依赖行为的元素替身。
     */
    createElement(tag) {
      if (tag !== 'canvas') {
        return {
          style: {},
          setAttribute: () => {},
          /**
           * 用途 模拟节点脱离当前挂载容器。
           * 参数 无。
           * 返回值 无。
           */
          remove() {
            if (this.parentNode) {
              this.parentNode.children = this.parentNode.children.filter(item => item !== this)
              this.parentNode = null
            }
          },
        }
      }
      const text = []
      const tile = {
        text,
        getContext: () => ({
          scale: () => {}, translate: () => {}, rotate: () => {}, fillText: label => text.push(label),
        }),
        toDataURL: () => 'data:image/png;base64,AAAA',
      }
      tiles.push(tile)
      return tile
    },
  }
  return { doc, tiles, listeners, fullscreen, css }
}

test('登录账号从 Canvas 纯文本绘制，重复更新不重画，退出后清除身份', () => {
  const { doc, tiles, css } = fixture()
  const watermark = createScreenWatermark(doc)
  watermark.update(null)
  assert.equal(doc.body.children.length, 0)

  watermark.update({ name: ' A021 ' })
  watermark.update({ name: 'A021' })
  assert.equal(tiles.length, 1)
  assert.deepEqual(tiles[0].text, ['仅供内部使用', '账号 A021'])
  assert.equal(tiles[0].width, 496)
  assert.equal(doc.body.children[0].style.pointerEvents, 'none')
  assert.match(css.get('--screen-watermark-image'), /data:image\/png/)

  watermark.update({ name: '', id: 'sample-account-a022' })
  assert.equal(tiles.length, 2)
  assert.equal(tiles[1].text[1], '账号 UNT-A022')
  assert.equal(doc.body.children.length, 1)
  watermark.destroy()
  assert.equal(doc.body.children.length, 0)
  assert.equal(css.size, 0)
})

test('全屏进入和退出保持同一块水印，清理时撤销监听', () => {
  const { doc, tiles, fullscreen, listeners } = fixture()
  const watermark = createScreenWatermark(doc)
  watermark.update({ name: 'A021' })
  const layer = doc.body.children[0]
  doc.fullscreenElement = fullscreen
  listeners.get('fullscreenchange')()
  assert.equal(fullscreen.children[0], layer)
  doc.fullscreenElement = null
  listeners.get('fullscreenchange')()
  assert.equal(doc.body.children[0], layer)
  assert.equal(tiles.length, 1)
  watermark.destroy()
  assert.equal(listeners.size, 0)
})
