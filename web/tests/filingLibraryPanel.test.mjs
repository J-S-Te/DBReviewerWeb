import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { build } from 'vite'
import { h } from 'vue'
import { renderToString } from 'vue/server-renderer'
import { newBatch } from '../src/operator/assistant/batch.ts'
import { draftKey } from '../src/operator/assistant/fields.ts'
import { activate, addReference, checkpoint } from '../src/operator/assistant/library.ts'

/**
 * 用途 以内存方式编译生产面板，避免写入构建产物。
 * 参数 无。
 * 返回值 供 Vue 渲染验证的面板组件。
 */
async function loadPanel() {
  const entry = fileURLToPath(new URL('../src/operator/assistant/DraftLibrary.vue', import.meta.url))
  const output = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false,
    plugins: [vue()], logLevel: 'silent',
    build: {
      write: false, lib: { entry, formats: ['es'] },
      rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } },
    },
  })
  const chunk = output[0].output.find(file => file.type === 'chunk')
  const module = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))
  return module.default
}

test('打开面板即提示到期和地区参考，切换账号不泄漏上一个账号的本机资料', async () => {
  const files = new Map()
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: key => files.get(key) ?? null,
    setItem: (key, value) => files.set(key, value),
  } })
  const Panel = await loadPanel()
  const owner = draftKey('A', '甲')
  const props = { owner, batch: newBatch(), values: {}, guides: [] }
  checkpoint(owner, props.batch, '采纳前的材料')
  const details = { label: '杭州', version: '2026', notes: '检查盖章', values: {}, expires: '' }
  const record = addReference(owner, { ...details, kind: 'region' }, [])
  activate(owner, record.id, [])
  addReference(owner, { ...details, kind: 'company', expires: '2000-02-02' }, [])
  const first = await renderToString(h(Panel, props))
  assert.match(first, /采纳前的材料/)
  assert.match(first, /杭州/)
  assert.match(first, /检查盖章/)
  assert.match(first, /已过期/)
  const next = await renderToString(h(Panel, { ...props, owner: draftKey('B', '甲') }))
  assert.doesNotMatch(next, /杭州|检查盖章|采纳前的材料/)
  files.set(owner, '{"_local":1,"raw":')
  const damaged = await renderToString(h(Panel, { ...props, unreadable: true }))
  assert.match(damaged, /下载损坏草稿原始记录/)
  assert.doesNotMatch(damaged, /下载整批备份|保存版本|确认整批恢复/)
})
