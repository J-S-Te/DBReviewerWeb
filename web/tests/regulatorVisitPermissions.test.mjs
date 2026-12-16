import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import { build } from 'vite'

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
