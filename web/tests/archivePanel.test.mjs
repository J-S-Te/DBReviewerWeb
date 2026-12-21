import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, createSSRApp, h, nextTick } from 'vue'
import { renderToString } from 'vue/server-renderer'

let panelPromise
async function loadPanel() {
  if (!panelPromise) panelPromise = (async () => {
    const entry = fileURLToPath(new URL('virtual-archive-task-panel.ts', import.meta.url))
    const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
      plugins: [vue(), { name: 'archive-task-panel', resolveId(id) { return id === entry ? entry : null },
        load(id) { return id === entry ? "export { default as Panel } from '/src/operator/assistant/PlatformTaskPanel.vue'" : null } }],
      build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } } })
    const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
    return (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).Panel
  })()
  return await panelPromise
}
const archivedAt = '2026-12-10T08:30:00Z'
const task = { id: 'task-a', title: '教务系统首报', status: 'archived', archivedAt, resourceVersion: 'rv-1', currentRevision: 3,
  createdAt: '2026-12-01T08:00:00Z', updatedAt: '2026-12-18T09:00:00Z', content: { schemaVersion: 1, shared: {}, objects: [], selected: 0 } }
const active = { ...task, id: 'task-b', title: '图书系统补报', status: 'active', currentRevision: 2 }; delete active.archivedAt
const oldVersion = { revision: 1, parentRevision: null, actor: 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa', source: 'create', changeSummary: '初始版本', createdAt: '2026-12-01T08:00:00Z', content: task.content }
function props(overrides = {}) {
  return { activeTask: task, tasks: [task, active], hasMore: false, busy: '', error: '', notice: '', versions: [{ ...oldVersion, content: undefined }], selectedVersion: oldVersion, versionChanges: [],
    migrationAvailable: false, migrationNote: '', migratedTaskId: '', saveState: { phase: 'saved', taskId: 'task-a', confirmedRevision: 3 }, protectionCount: 0, ...overrides }
}
function hostNode(tag, text = '') { return { tag, text, value: '', props: {}, children: [], parent: null, addEventListener() {}, removeEventListener() {} } }
function nodes(node) { return [node, ...node.children.flatMap(nodes)] }
function textOf(node) { return nodes(node).map(item => item.text).join('') }
function buttons(root, pattern) { return nodes(root).filter(item => item.tag === 'button' && pattern.test(textOf(item).trim())) }
function makeRenderer() { return createRenderer({ createElement: tag => hostNode(tag), createText: text => hostNode('#text', text), createComment: () => hostNode('#comment'), setText: (node, text) => { node.text = text },
  setElementText: (node, text) => { node.children = []; node.text = text }, patchProp: (node, key, old, value) => { node.props[key] = value }, parentNode: node => node.parent, nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
  insert: (node, parent, before) => { node.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node) }, remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1) }) }
function button(html, label) { const match = html.match(new RegExp('<button([^>]*)>\\s*' + label + '\\s*</button>')); assert.ok(match, 'missing button ' + label); return match[0] }

test('任务面板显示归档状态/时间与只读横幅，归档仍可查看版本历史但不可恢复版本或刷新资源版本，未归档项不显示归档标记', async () => {
  const Panel = await loadPanel(); const html = await renderToString(createSSRApp({ render: () => h(Panel, props()) }))
  assert.match(html, /平台第 3 版/)
  assert.match(html, /任务已归档 · 归档于 .* · 只读，不能把本页视为可写已保存/)
  assert.match(html, /状态 已归档 · 只读/)
  assert.match(html, /归档于 .*仅 30 天恢复窗口内可恢复/)
  assert.match(html, /任务已归档 · 当前内容与历史只读/)
  assert.match(html, /归档任务仍可查看当前内容与历史版本，但不能保存、采纳、撤销、恢复历史版本、事实确认、刷新资源版本/)
  assert.match(html, /仅拥有者可在归档后 30 天恢复窗口内恢复；恢复不新增修订、不改正文或资源版本，不删除任何历史、检查、清单或归档。窗口外恢复会被明确拒绝。/)
  assert.doesNotMatch(html, /当前页面已确认保存到平台。/)
  assert.match(button(html, '刷新任务资源版本'), /\bdisabled\b/); assert.match(html, /任务已归档只读，不可刷新资源版本或借此改写任务；请先在恢复窗口内恢复。/)
  const restoreButtons = [...html.matchAll(/<button([^>]*)>\s*恢复任务…\s*<\/button>/g)]; assert.ok(restoreButtons.length >= 2, '归档列表项与当前归档任务均提供恢复入口'); assert.equal(restoreButtons.every(match => !/\bdisabled\b/.test(match[1])), true)
  assert.match(html, /任务已归档，只读查看历史；不可恢复历史版本或派生新修订。需恢复历史请先在 30 天窗口内恢复任务。/)
  assert.doesNotMatch(html, /恢复此版本…|>确认恢复任务<|确认恢复归档任务？/)
  assert.match(html, /旧版本历史仍可读取|第 1 版详情/)
  const activeHtml = await renderToString(createSSRApp({ render: () => h(Panel, props({ activeTask: active, tasks: [active], selectedVersion: null, versions: [] })) }))
  assert.doesNotMatch(activeHtml, /任务已归档|恢复任务…|确认恢复归档任务|归档于/)
  assert.match(button(activeHtml, '刷新任务资源版本')[0] === '<' ? activeHtml : activeHtml, /刷新任务资源版本/)
})

test('恢复任务需二次确认：首次点击只展开确认说明与30天窗口/不新增修订提示，不调用 unarchive；确认后才发恢复请求', async () => {
  const Panel = await loadPanel(), renderer = makeRenderer(), root = hostNode('main'), emitted = []
  renderer.render(h(Panel, { ...props(), onUnarchive: id => emitted.push(id) }), root)
  const restore = buttons(root, /^恢复任务…$/); assert.ok(restore.length >= 2); restore[0].props.onClick(); await nextTick()
  assert.deepEqual(emitted, [], '首次只进入确认，不直接恢复')
  const text = textOf(root); assert.match(text, /确认恢复归档任务？仅拥有者在归档后 30 天内可恢复；超过窗口将明确拒绝且不删除数据。/)
  assert.match(text, /恢复只把任务改回 active、清空归档标记并更新活动时间，不新增修订、不改正文\/资源版本、不删除历史、旧检查或归档。恢复后仍需人工核对并重新保存要改的内容。/)
  const confirm = buttons(root, /^确认恢复任务$/); assert.ok(confirm.length >= 1); confirm[0].props.onClick(); await nextTick()
  assert.deepEqual(emitted, ['task-a']); assert.equal(buttons(root, /^确认恢复任务$/).length, 0, '发送确认后退出确认状态，busy 时不会重复触发')
  // 取消不会发出恢复请求。
  buttons(root, /^恢复任务…$/)[0].props.onClick(); await nextTick(); buttons(root, /^取消$/)[0].props.onClick(); await nextTick(); assert.deepEqual(emitted, ['task-a']); assert.equal(buttons(root, /^确认恢复任务$/).length, 0)
})
