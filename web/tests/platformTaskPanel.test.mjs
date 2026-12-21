import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h } from 'vue'
import { renderToString } from 'vue/server-renderer'

async function loadPanel() {
  const entry = fileURLToPath(new URL('virtual-platform-task-panel.ts', import.meta.url))
  const output = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), {
      name: 'platform-task-panel',
      resolveId(id) { return id === entry ? entry : null },
      load(id) { return id === entry ? "export { default as Panel } from '/src/operator/assistant/PlatformTaskPanel.vue'" : null },
    }],
    build: {
      write: false, lib: { entry, formats: ['es'] },
      rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } },
    },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))
}

test('平台任务面板展示真实版本、只读历史、迁入来源和未同步状态，恢复前需核对派生说明', async () => {
  const { Panel } = await loadPanel()
  const saved = { phase: 'error', taskId: 'task-a', confirmedRevision: 3, error: '网络失败，结果未确认', errorUnknown: true }
  const task = {
    id: 'task-a', title: '教务系统首报', status: 'active', resourceVersion: 'catalog-42', currentRevision: 3,
    createdAt: '2026-12-18T08:00:00Z', updatedAt: '2026-12-18T09:00:00Z', content: { schemaVersion: 1, shared: {}, objects: [], selected: 0 },
  }
  const props = {
    activeTask: task,
    tasks: [
      { ...task, changeSummary: '网页编辑' },
      { id: 'task-b', title: '图书系统补报', status: 'active', resourceVersion: 'catalog-42', currentRevision: 2, createdAt: '2026-12-17T08:00:00Z', updatedAt: '2026-12-17T09:00:00Z' },
    ],
    hasMore: true, busy: '', error: '', notice: '',
    versions: [
      { revision: 3, parentRevision: 2, actor: '12345678-aaaa-bbbb-cccc-123456789012', source: 'web-edit', changeSummary: '更新服务对象', createdAt: '2026-12-18T09:00:00Z' },
      { revision: 1, parentRevision: null, actor: '12345678-aaaa-bbbb-cccc-123456789012', source: 'create', changeSummary: '', createdAt: '2026-12-18T08:00:00Z' },
    ],
    selectedVersion: { revision: 1, parentRevision: null, actor: '12345678-aaaa-bbbb-cccc-123456789012', source: 'create', createdAt: '2026-12-18T08:00:00Z', content: task.content },
    versionChanges: [{ label: '对象 1 · 系统名称', before: '旧系统', after: '教务系统' }],
    migrationAvailable: false, migrationNote: '来源：本账号同单位旧版本机草稿。', migratedTaskId: 'task-a', saveState: saved,
    protectionCount: 2, protectionMessage: '已清除当前账号在此浏览器的 2 份平台明文离页保护副本。未保存到平台的修改现在只在内存中，清除不等于已保存。',
  }
  const html = await renderToString(createSSRApp({ render: () => h(Panel, props) }))
  assert.match(html, /平台填报任务/)
  assert.match(html, /教务系统首报/)
  assert.match(html, /图书系统补报/)
  assert.match(html, /第 3 版/)
  assert.match(html, /查看全部版本/)
  assert.match(html, /当前页面有修改尚未保存到平台/)
  assert.match(html, /这份旧稿已迁入平台任务，后续以平台版本为准，不再重复导入/)
  assert.match(html, /恢复此版本…/)
  assert.match(html, /对象 1 · 系统名称/)
  assert.match(html, /旧系统/)
  assert.match(html, /教务系统/)
  assert.match(html, /本机离页保护副本为浏览器明文存储，可能包含证明图等敏感原文；共用设备使用后请立即清除/)
  assert.match(html, /当前账号在此浏览器留有 2 份平台任务离页保护副本/)
  assert.match(html, /清除本机保护副本…/)
  assert.match(html, /已清除当前账号在此浏览器的 2 份平台明文离页保护副本/)
  assert.match(html, /清除不等于已保存/)
  assert.match(html, /并非加密/)
  assert.doesNotMatch(html, /已保存到平台 · 第3版/, '面板不能替保存状态机宣告成功')
  // 服务端渲染不执行点击确认；确认文案只由真实用户点击后在客户端出现，源码必须包含两项不可逆边界。
  const { readFileSync } = await import('node:fs')
  const source = readFileSync(new URL('../src/operator/assistant/PlatformTaskPanel.vue', import.meta.url), 'utf8')
  assert.match(source, /把该历史内容保存为新的下一版/)
  assert.match(source, /不会撤销已提交内容、既有回执或正式审核意见/)
})
