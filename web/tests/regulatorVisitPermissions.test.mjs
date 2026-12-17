import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import { build } from 'vite'
import { loginDestination } from '../src/lib/loginEntry.ts'

async function sessionGuard() {
  const entry = fileURLToPath(new URL('../src/lib/session.ts', import.meta.url))
  const result = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: {
      external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } },
    } },
  })
  const bundle = Array.isArray(result) ? result[0] : result
  const { code } = bundle.output.find(chunk => chunk.type === 'chunk' && chunk.isEntry)
  return import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))
}

test('监管员按原角色权限进入新建、编辑、导入页且不越出页面范围', async () => {
  const { canVisit } = await sessionGuard()
  const actor = { roleCode: 'ROLE_REGULATOR', pages: ['/', '/filings', '/reports', '/tag-catalog', '/audit', '/knowledge'] }
  for (const path of ['/filings/new', '/filings/history-import', '/reports/123/edit', '/tag-catalog/tags', '/audit']) {
    assert.equal(canVisit(actor, path), true, path)
  }
  assert.equal(canVisit(actor, '/system/users'), false)
})

test('新标签页恢复会话后按所属市回跳，过期不清空入口，管理员不沿用上个城市', async t => {
  const { refreshSession } = await sessionGuard()
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'sessionStorage')
  const storage = new Map()
  Object.defineProperty(globalThis, 'sessionStorage', {
    configurable: true,
    value: {
      getItem: storage.get.bind(storage),
      setItem: storage.set.bind(storage),
      removeItem: storage.delete.bind(storage),
    },
  })
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, 'sessionStorage', previous)
    else delete globalThis.sessionStorage
  })
  let actor = { cityCode: '331000' }
  t.mock.method(globalThis, 'fetch', async () => actor
    ? Response.json(actor)
    : Response.json({ code: 'authentication_required' }, { status: 401 }))
  await refreshSession()
  assert.equal(loginDestination(), '/login/taizhou')
  actor = { cityCode: '330800' }
  await refreshSession()
  actor = null
  assert.equal(await refreshSession(), null)
  assert.equal(loginDestination(), '/login/quzhou')
  actor = { roleCode: 'ROLE_SYS_ADMIN' }
  await refreshSession()
  assert.equal(loginDestination(), '/login')
})
