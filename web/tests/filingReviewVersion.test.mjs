import test from 'node:test'
import assert from 'node:assert/strict'
import { reviewPageUpdated } from '../src/lib/filingReviewVersion.ts'

test('仅同一站点构建入口切换才提醒，登录页、开发模式、重定向及请求失败不误报', async t => {
  const entry = '/assets/index-aa12.js'
  const html = '<script type="module" crossorigin src="/assets/index-bb34.js"></script>'
  const mock = t.mock.method(globalThis, 'fetch', async (url, options) => {
    assert.equal(url, '/')
    assert.equal(options.cache, 'no-store')
    assert.equal(options.redirect, 'error')
    return new Response(html, { headers: { 'Content-Type': 'text/html' } })
  })
  assert.equal(await reviewPageUpdated(entry), true)
  assert.equal(await reviewPageUpdated('/assets/index-bb34.js'), false)
  assert.equal(await reviewPageUpdated('/src/main.ts'), false)
  assert.equal(mock.mock.callCount(), 2)
  mock.mock.mockImplementation(async () => new Response('<title>登录</title>', { headers: { 'Content-Type': 'text/html' } }))
  assert.equal(await reviewPageUpdated(entry), false)
  mock.mock.mockImplementation(async () => { throw Error('offline') })
  assert.equal(await reviewPageUpdated(entry), false)
})
