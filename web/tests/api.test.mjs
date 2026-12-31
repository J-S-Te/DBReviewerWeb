import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ApiError, api, isAbort, params } from '../src/lib/api.ts'

test('只发送当前动作申明的字段，业务请求同源', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ id: 'f-1', status: 'pending_initial', version: 2 }),
  )
  assert.equal((await api('/filings/f-1/submit', {
    method: 'POST',
    body: { expectedVersion: 1 },
  })).version, 2)
  const [url, request] = fetch.mock.calls[0].arguments
  assert.equal(url, '/api/v1/filings/f-1/submit')
  assert.equal(request.body, '{"expectedVersion":1}')
  assert.equal(request.headers.get('Content-Type'), 'application/json')
})

test('状态冲突保留后端业务码与提示', async (t) => {
  t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ code: 'stale', message: '备案已更新' }, { status: 409 }),
  )
  await assert.rejects(api('/filings/f-1'), (error) =>
    error instanceof ApiError && error.status === 409 && error.code === 'stale'
      && error.message === '备案已更新',
  )
})

test('省略空筛选字段并区分已取消请求', () => {
  assert.equal(params({ q: '', status: undefined, limit: 20 }), '?limit=20')
  assert.equal(isAbort(new DOMException('aborted', 'AbortError')), true)
  assert.equal(isAbort(new Error('failed')), false)
})

test('退出和改密时的会话过期也要导航，匿名会话探测不能触发重复跳转', async (t) => {
  const previous = globalThis.window
  globalThis.window = new EventTarget()
  t.after(() => {
    if (previous === undefined) delete globalThis.window
    else globalThis.window = previous
  })
  let expired = 0
  window.addEventListener('grade-business-session-expired', () => expired++)
  t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ code: 'authentication_required' }, { status: 401 }))
  await assert.rejects(api('/auth/session'), ApiError)
  await assert.rejects(api('/ai-review/context'), ApiError)
  await assert.rejects(api('/auth/login', { method: 'POST' }), ApiError)
  assert.equal(expired, 0)
  await assert.rejects(api('/filings'), ApiError)
  await assert.rejects(api('/auth/password', { method: 'POST' }), ApiError)
  await assert.rejects(api('/auth/logout', { method: 'POST' }), ApiError)
  assert.equal(expired, 3)
})

test('表单上传支持实时进度回调与取消信号', async (t) => {
  const prevXHR = globalThis.XMLHttpRequest
  t.after(() => {
    if (prevXHR === undefined) delete globalThis.XMLHttpRequest
    else globalThis.XMLHttpRequest = prevXHR
  })
  const progress = []
  class FakeXHR {
    upload = {}
    status = 201
    responseText = JSON.stringify({ id: 'u-1', kind: 'report_file' })
    responseURL = ''
    open() {}
    setRequestHeader() {}
    abort() { this.onabort?.() }
    send() {
      this.upload.onprogress?.({ lengthComputable: true, loaded: 50, total: 100 })
      this.upload.onprogress?.({ lengthComputable: true, loaded: 100, total: 100 })
      this.onload?.()
    }
  }
  globalThis.XMLHttpRequest = FakeXHR
  const body = new FormData()
  const result = await api('/ai-review/uploads?requestId=1', {
    method: 'POST',
    body,
    onUploadProgress: (loaded, total) => progress.push([loaded, total]),
  })
  assert.deepEqual(result, { id: 'u-1', kind: 'report_file' })
  assert.deepEqual(progress, [[50, 100], [100, 100]])

  const aborted = new AbortController()
  aborted.abort()
  await assert.rejects(
    api('/ai-review/uploads?requestId=2', { method: 'POST', body, signal: aborted.signal, onUploadProgress: () => {} }),
    error => isAbort(error),
  )
})
