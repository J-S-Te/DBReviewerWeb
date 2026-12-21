import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, h, nextTick, reactive } from 'vue'

async function loadDownload() {
  const entry = fileURLToPath(new URL('../src/operator/assistant/ExportArchiveDownload.vue', import.meta.url))
  const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, plugins: [vue()], logLevel: 'silent', build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } } })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry); return (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).default
}
function node(tag, text = '') { return { tag, text, props: {}, children: [], parent: null } }
function all(item) { return [item, ...item.children.flatMap(all)] }
function textOf(item) { return all(item).map(part => part.text).join('') }
async function settle(count = 8) { for (let i = 0; i < count; i++) { await Promise.resolve(); await nextTick() } }
function makeRenderer() { return createRenderer({ createElement: tag => node(tag), createText: value => node('#text', value), createComment: () => node('#comment'), setText: (item, value) => { item.text = value }, setElementText: (item, value) => { item.children = []; item.text = value }, patchProp: (item, key, old, value) => { item.props[key] = value }, parentNode: item => item.parent, nextSibling: item => item.parent?.children[item.parent.children.indexOf(item) + 1], insert: (item, parent, before) => { item.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, item) }, remove: item => item.parent?.children.splice(item.parent.children.indexOf(item), 1) }) }

const taskId = 'archived-task-id', checkId = 'bbbbbbbb-2222-4222-8222-222222222222', digest = 'a'.repeat(64)
const bytes = new Uint8Array([0x50, 0x4b, 0x03, 0x04, 0x00, 0x01, 0x02, 0x03])
function successHeaders(overrides = {}) { return { 'Content-Type': 'application/zip', 'Content-Disposition': 'attachment; filename="DBFiling.zip"', 'Content-Length': String(bytes.length), 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff', 'Accept-Ranges': 'none', 'X-Filing-Check-Id': checkId, 'X-Filing-Revision': '7', 'X-Filing-Object-Index': '1', 'X-Filing-Result-Digest': digest, ...overrides } }
function zipResponse() { return new Response(bytes, { status: 200, headers: successHeaders() }) }

test('归档任务下载按钮只在有checkId时出现且仅用户点击才GET；下载中禁用防重复，成功后保存原始ZIP、提示不是回执；旧无字节/错误JSON/网络失败不保存', async t => {
  const Download = await loadDownload(), renderer = makeRenderer(), root = node('main'), config = reactive({ checkId: '' })
  let mode = 'deferred', release, calls = 0; const created = [], revoked = [], anchors = []
  t.mock.method(URL, 'createObjectURL', blob => { created.push(blob); return 'blob:archived-export' }); t.mock.method(URL, 'revokeObjectURL', url => { revoked.push(url) })
  const previousDocument = globalThis.document, realSetTimeout = globalThis.setTimeout
  globalThis.document = { createElement: tag => { const anchor = { tag, click() { anchors.push({ ...this, blob: created.at(-1) }) } }; return anchor } }
  globalThis.setTimeout = (fn, ms, ...args) => { if (ms === 30000) { fn(...args); return 0 } return realSetTimeout(fn, ms, ...args) }
  t.after(() => { if (previousDocument === undefined) delete globalThis.document; else globalThis.document = previousDocument; globalThis.setTimeout = realSetTimeout })
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls++; const target = String(url); assert.equal(target, '/api/operator/filing-assistant/tasks/' + taskId + '/exports/' + checkId + '/download'); assert.equal(init.method, 'GET'); assert.equal(init.credentials, 'same-origin'); assert.equal(init.headers.get('Accept'), 'application/zip'); assert.equal(init.headers.has('Range'), false)
    if (mode === 'deferred') return await new Promise(resolve => { release = () => resolve(zipResponse()) }); if (mode === 'unavailable') return Response.json({ code: 'export_archive_unavailable', message: '旧导出无字节' }, { status: 404 }); if (mode === 'json200') return Response.json({ code: 'error', message: 'not a zip' }); if (mode === 'network') throw new TypeError('offline'); if (mode === 'storage') return Response.json({ code: 'storage_unavailable', message: '密钥不可用/摘要校验失败' }, { status: 503 }); return zipResponse() })
  renderer.render(h({ render: () => h(Download, { taskId, checkId: config.checkId || undefined, label: '下载该清单引用的导出件' }) }), root); await settle()
  assert.equal(calls, 0); assert.equal(all(root).some(item => item.tag === 'button'), false); assert.equal(created.length, 0)
  config.checkId = checkId; await nextTick(); await settle(); assert.equal(calls, 0, '仅出现按钮不自动下载'); let buttons = all(root).filter(item => item.tag === 'button'); assert.equal(buttons.length, 1); assert.equal(textOf(buttons[0]), '下载该清单引用的导出件'); assert.equal(buttons[0].props.disabled, false); assert.doesNotMatch(textOf(root), /正在下载|已发起下载/)
  buttons[0].props.onClick(); await settle(3); assert.equal(calls, 1); assert.match(textOf(root), /正在只读获取平台归档的原始导出 ZIP 并校验完整响应/); buttons = all(root).filter(item => item.tag === 'button'); assert.equal(buttons[0].props.disabled, true); assert.equal(textOf(buttons[0]), '正在下载已归档导出件…'); buttons[0].props.onClick(); await nextTick(); assert.equal(calls, 1, '下载中再次触发不重复GET'); assert.equal(anchors.length, 0)
  release(); await settle(); assert.equal(calls, 1); assert.equal(created.length, 1); assert.equal(anchors.length, 1); assert.equal(anchors[0].download, 'DBFiling.zip'); assert.equal(anchors[0].href, 'blob:archived-export'); assert.equal(anchors[0].rel, 'noopener'); assert.equal(anchors[0].target, undefined); assert.equal(anchors[0].blob.size, bytes.length); assert.deepEqual(revoked, ['blob:archived-export'])
  let text = textOf(root); assert.match(text, /已发起下载已归档的原始导出 ZIP「DBFiling.zip」（平台第 7 版 · 对象序号 1 · 原始大小 8 字节 · SHA-256 a{64}）。这是平台归档的原始导出 ZIP，不是正式提交回执\/未自动提交，也不会修改当前草稿、清单或归档。/) ; assert.doesNotMatch(text, /正在只读获取/) ; buttons = all(root).filter(item => item.tag === 'button'); assert.equal(buttons[0].props.disabled, false); assert.equal(textOf(buttons[0]), '下载该清单引用的导出件')
  // 旧无ZIP导出：明确不能找回、不重新生成；不触发第二次保存或新标签。
  mode = 'unavailable'; buttons[0].props.onClick(); await settle(); assert.equal(calls, 2); assert.equal(anchors.length, 1); assert.equal(created.length, 1); text = textOf(root); assert.match(text, /该历史导出没有保留可下载的 ZIP 原始字节.*不能找回该次导出文件.*未发起保存、不伪报成功，也不会重新生成 ZIP.*不会影响当前草稿、送审清单或历史归档/); assert.doesNotMatch(text, /已发起下载已归档/)
  // HTTP200 JSON错误不是ZIP：不保存JSON；网络失败不保存空文件；503清楚说明。
  for (const [nextMode, pattern] of [['json200', /Content-Type 不是 application\/zip.*未保存任何文件/], ['network', /无法连接平台或下载响应中途中断.*未保存空文件、部分内容或错误 JSON.*只读下载可安全手动重试/], ['storage', /解密、长度\/SHA-256 校验暂不可用.*未发起保存.*不会把密文、残缺或错误内容当导出文件/]]) {
    mode = nextMode; const before = calls; all(root).find(item => item.tag === 'button').props.onClick(); await settle(); assert.equal(calls, before + 1); assert.equal(anchors.length, 1, '失败不触发保存/新标签'); assert.equal(created.length, 1); text = textOf(root); assert.match(text, pattern); assert.doesNotMatch(text, /已发起下载已归档/)
  }
  // 下载成功后再次点击可重新只读GET（仅用户动作）；切换checkId清空状态并隐藏/更新入口。
  mode = 'ok'; all(root).find(item => item.tag === 'button').props.onClick(); await settle(); assert.equal(calls, 6); assert.equal(anchors.length, 2); assert.equal(created.length, 2); assert.equal(revoked.length, 2); assert.match(textOf(root), /已发起下载已归档的原始导出 ZIP/)
  config.checkId = ''; await nextTick(); await settle(); assert.equal(all(root).some(item => item.tag === 'button'), false); assert.equal(textOf(root).includes('已发起下载'), false); const before = calls; config.checkId = 'cccccccc-3333-4333-8333-333333333333'; await nextTick(); await settle(); assert.equal(calls, before, '切换后仅展示新按钮不自动下载'); assert.equal(all(root).filter(item => item.tag === 'button').length, 1)
})
