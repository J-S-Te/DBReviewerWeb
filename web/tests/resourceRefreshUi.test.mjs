import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h } from 'vue'
import { renderToString } from 'vue/server-renderer'

async function loadPanel() {
  const entry = fileURLToPath(new URL('virtual-resource-task-panel.ts', import.meta.url))
  const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), { name: 'resource-task-panel', resolveId(id) { return id === entry ? entry : null },
      load(id) { return id === entry ? "export { default as Panel } from '/src/operator/assistant/PlatformTaskPanel.vue'" : null } }],
    build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).Panel
}
const task = { id: 'task-a', title: '教务系统首报', status: 'active', resourceVersion: 'rv-old', currentRevision: 5,
  createdAt: '2026-12-18T08:00:00Z', updatedAt: '2026-12-18T09:00:00Z', content: { schemaVersion: 1, shared: {}, objects: [], selected: 0 } }
function props(overrides = {}) {
  return { activeTask: task, tasks: [task], hasMore: false, busy: '', error: '', notice: '', versions: [], selectedVersion: null, versionChanges: [],
    migrationAvailable: false, migrationNote: '', migratedTaskId: '', saveState: { phase: 'saved', taskId: 'task-a', confirmedRevision: 5 },
    protectionCount: 0, ...overrides }
}
function button(html, label) {
  const match = html.match(new RegExp('<button([^>]*)>\\s*' + label + '\\s*</button>'))
  assert.ok(match, 'missing button ' + label); return match[0]
}

test('任务面板仅在已保存且无冲突/错误/忙碌/阻塞时可点刷新资源版本；脏、保存中、冲突、失败、阻塞均禁用并说明', async () => {
  const Panel = await loadPanel()
  const render = async overrides => await renderToString(createSSRApp({ render: () => h(Panel, props(overrides)) }))
  const saved = await render()
  const enabled = button(saved, '刷新任务资源版本'); assert.doesNotMatch(enabled, /\bdisabled\b/)
  assert.match(saved, /仅当当前页面已保存到平台、没有未保存修改、保存失败或版本冲突时可点/)
  assert.match(saved, /不会替换、清空或自动修改任何字段内容/)
  assert.match(saved, /相同资源版本只提示已是最新，不新增修订；若版本确有更新，旧检查\/旧自查结果仍属于旧版本/)
  for (const phase of ['dirty', 'saving', 'conflict', 'error', 'disabled']) {
    const html = await render({ saveState: { phase, taskId: 'task-a', confirmedRevision: 5 } })
    assert.match(button(html, '刷新任务资源版本'), /\bdisabled\b/, 'phase ' + phase + ' 不可刷新')
    assert.match(html, /当前编辑尚未确认为平台已保存版本，暂不能刷新资源版本；请先完成保存或处理冲突。/)
  }
  assert.match(button(await render({ busy: 'list' }), '刷新任务资源版本'), /\bdisabled\b/)
  assert.match(button(await render({ saveState: { phase: 'saved', taskId: 'task-a', confirmedRevision: 5 }, resourceRefreshBlocked: true }), '刷新任务资源版本'), /\bdisabled\b/, '事实确认等待或其它页面动作时也禁用')
  const running = await render({ busy: 'resource-refresh' })
  assert.match(button(running, '正在刷新资源版本…'), /\bdisabled\b/); assert.doesNotMatch(running, />\s*刷新任务资源版本\s*</)
  assert.doesNotMatch(await render({ activeTask: null }), /刷新任务资源版本|刷新资源版本…/)
})

test('任务面板显示未确认操作的手动同号/仅详情重试入口；不自动重试或改字段', async () => {
  const Panel = await loadPanel()
  const render = async overrides => await renderToString(createSSRApp({ render: () => h(Panel, props(overrides)) }))
  const pending = await render({ error: '平台或助手正忙（HTTP 429），本次未取得刷新回执、不改版本或字段。请稍后手动重试，将沿用原操作号；不会自动重试。', resourceRefreshPendingKind: 'refresh', resourceRefreshBlocked: true })
  assert.match(button(pending, '刷新任务资源版本'), /\bdisabled\b/, '待核对时主按钮禁用，仅显式重试')
  const retry = button(pending, '重试刷新资源版本（沿用原操作号）'); assert.doesNotMatch(retry, /\bdisabled\b/)
  assert.match(pending, /上次刷新结果尚未核对完成，请沿用原操作号\/相同修订手动重试；当前自动保存暂停以保留原基准，不会自动重试或修改字段。/)
  assert.match(pending, /HTTP 429.*不会自动重试/)
  const reload = await render({ error: '平台已返回资源版本刷新回执（第 6 版），但重新读取最新任务详情失败', resourceRefreshPendingKind: 'reload', resourceRefreshBlocked: true })
  assert.doesNotMatch(button(reload, '重试读取最新任务（不重复提交）'), /\bdisabled\b/, '待核对时仅显式 GET 重试可用，不重复 POST')
  assert.doesNotMatch(reload, /重试刷新资源版本（沿用原操作号）/)
})
