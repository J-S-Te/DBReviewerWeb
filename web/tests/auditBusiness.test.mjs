import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { createRenderer } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'

/**
 * 用途 以内存编译实际审计页面，保留路由、分页和 CSV 请求处理。
 * 参数 无。
 * 返回值 当前源码构建的 Vue 组件。
 */
async function auditPage() {
  const [bundle] = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue()], build: { write: false, lib: {
      entry: fileURLToPath(new URL('../src/views/BusinessAudit.vue', import.meta.url)), formats: ['es'],
    }, rollupOptions: {
      external: ['vue', 'vue-router'], output: { codeSplitting: false,
        paths: { vue: import.meta.resolve('vue'), 'vue-router': import.meta.resolve('vue-router') } },
    } },
  })
  const { code } = bundle.output.find(chunk => chunk.isEntry)
  return (await import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))).default
}

/**
 * 用途 模拟表单和表格需要的宿主节点。
 * 参数 tag 为节点名称，text 为默认文本。
 * 返回值 用于 Vue 双向绑定和事件派发的节点。
 */
function node(tag, text = '') {
  return Object.assign(new EventTarget(), {
    tag, text, props: {}, children: [], options: [], style: {}, getRootNode: () => document,
  })
}

/**
 * 用途 汇总页面中的可见节点以核实真实操作结果。
 * 参数 root 为渲染根或子树。
 * 返回值 顺序展开的节点列表。
 */
function flatten(root) {
  return [root, ...root.children.flatMap(flatten)]
}

test('审计按办件检索并翻页，未提交的输入不改变导出，重置清空条件', async t => {
  const view = await auditPage()
  const root = node('main')
  const renderer = createRenderer({
    createElement: tag => node(tag), createText: value => node('#text', value),
    createComment: () => node('#comment'), setText: (n, text) => { n.text = text },
    setElementText: (n, text) => { n.text = text },
    patchProp: (n, key, old, value) => { n.props[key] = value },
    parentNode: n => n.parent, nextSibling: n => n.parent?.children[n.parent.children.indexOf(n) + 1],
    insert: (n, parent, before) => {
      n.parent = parent
      parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, n)
    },
    remove: n => n.parent?.children.splice(n.parent.children.indexOf(n), 1),
  })
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/audit', component: view }] })
  await router.push('/audit?businessType=reports&caseNumber=R-42&q=sample')
  const calls = []
  t.mock.method(globalThis, 'fetch', async url => {
    calls.push(new URL(url, 'http://localhost'))
    if (url.includes('/export')) return new Response('', { status: 422 })
    return Response.json({ nextCursor: 'next', items: [{
      id: '1', businessType: 'reports', caseNumber: 'R-42', objectName: '测试系统',
      organizationName: '合成单位', occurredAt: '2026-01-01T01:02:03Z', outcome: 'success',
    }] })
  })
  globalThis.Document = EventTarget
  globalThis.document = new EventTarget()
  const app = renderer.createApp(view).use(router)
  t.after(() => {
    app.unmount()
    delete globalThis.document
    delete globalThis.Document
  })
  app.mount(root)
  await setImmediate()
  assert.equal(calls[0].pathname, '/api/v1/audit')
  assert.equal(calls[0].searchParams.get('caseNumber'), 'R-42')
  assert.match(flatten(root).map(n => n.text).join(''), /测试系统/)
  await flatten(root).find(n => n.tag === 'button' && flatten(n).some(child => child.text.trim() === '下一页')).props.onClick()
  await setImmediate()
  assert.equal(calls.at(-1).searchParams.get('cursor'), 'next')
  const input = flatten(root).find(n => n.props.placeholder?.includes('精确'))
  input.props['onUpdate:modelValue']('R-43')
  await flatten(root).find(n => n.props.title === '导出已应用筛选的审计日志').props.onClick()
  assert.equal(calls.at(-1).pathname, '/api/v1/audit/export')
  assert.deepEqual(Object.fromEntries(calls.at(-1).searchParams),
    { businessType: 'reports', caseNumber: 'R-42', q: 'sample' })
  await flatten(root).find(n => n.tag === 'form').props.onSubmit(new Event('submit'))
  await setImmediate()
  assert.equal(calls.at(-1).searchParams.get('caseNumber'), 'R-43')
  assert.equal(calls.at(-1).searchParams.has('cursor'), false)
  await flatten(root).find(n => n.text === '重置').props.onClick()
  await setImmediate()
  assert.deepEqual(Object.fromEntries(calls.at(-1).searchParams), { limit: '20' })
})
