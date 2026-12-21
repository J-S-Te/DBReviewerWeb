import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { ApiError } from '../src/lib/api.ts'
import {
  ARCHIVED_EXPORT_FILE_NAME, ExportArchiveDownloadError, PlatformExportDownloadController, downloadArchivedExportZip,
  exportArchiveDownloadFailure, triggerBrowserDownload,
} from '../src/operator/assistant/platformExportArchive.ts'

const taskId = 'task-1', checkId = 'bbbbbbbb-2222-4222-8222-222222222222', digest = 'a'.repeat(64)
const zipBytes = new Uint8Array([0x50, 0x4b, 0x03, 0x04, 0x14, 0x00, 0x00, 0x00, 0x08, 0x00])
function successHeaders(bytes = zipBytes, overrides = {}) { return { 'Content-Type': 'application/zip', 'Content-Disposition': 'attachment; filename="DBFiling.zip"', 'Content-Length': String(bytes.length), 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff', 'Accept-Ranges': 'none', 'X-Filing-Check-Id': checkId, 'X-Filing-Revision': '7', 'X-Filing-Object-Index': '1', 'X-Filing-Result-Digest': digest, ...overrides } }
function zipResponse(bytes = zipBytes, headers = successHeaders(bytes), status = 200) { return new Response(bytes, { status, headers }) }

test('归档导出 ZIP：同源credentials只读GET精确编码路径、无query/Range；成功严格校验200与全部关键头、长度、ZIP签名后返回原始字节', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), init }); return zipResponse() })
  const result = await downloadArchivedExportZip('task /归档', checkId)
  assert.equal(calls.length, 1); assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task%20%2F%E5%BD%92%E6%A1%A3/exports/' + checkId + '/download'); assert.equal(calls[0].url.includes('?'), false)
  assert.equal(calls[0].init.method, 'GET'); assert.equal(calls[0].init.credentials, 'same-origin'); assert.equal(calls[0].init.redirect, 'error'); assert.equal(calls[0].init.body, undefined); assert.equal(calls[0].init.headers.get('Accept'), 'application/zip'); assert.equal(calls[0].init.headers.has('Range'), false); assert.equal(calls[0].init.headers.has('Authorization'), false)
  assert.equal(result.fileName, ARCHIVED_EXPORT_FILE_NAME); assert.equal(result.fileName, 'DBFiling.zip'); assert.equal(result.taskId, 'task /归档'); assert.equal(result.checkId, checkId); assert.equal(result.revision, 7); assert.equal(result.objectIndex, 1); assert.equal(result.resultDigest, digest); assert.equal(result.size, zipBytes.length)
  assert.equal(result.blob instanceof Blob, true); assert.equal(result.blob.size, zipBytes.length); assert.deepEqual([...new Uint8Array(await result.blob.arrayBuffer())], [...zipBytes])
  // 大写 checkId 与大小写不敏感 UUID 头归属等价，规范化为小写；读取不依赖任务是否归档/active 状态。
  const upper = await downloadArchivedExportZip('archived-task', checkId.toUpperCase()); assert.equal(upper.checkId, checkId); assert.ok(upper.blob.size > 0)
  for (const [task, check] of [['', checkId], ['task-1', ''], ['task\0bad', checkId], ['task-1', 'check\nbad']]) await assert.rejects(downloadArchivedExportZip(task, check), ExportArchiveDownloadError)
  assert.equal(calls.length, 2)
})

test('成功状态非200、JSON错误冒充ZIP、缺/错安全头、摘要格式畸形、长度不符、空体、非PK正文或流中断均拒绝且不返回可保存Blob', async t => {
  let mode = 'ok'
  t.mock.method(globalThis, 'fetch', async () => {
    if (mode === 'stream-fail') return { ok: true, status: 200, headers: new Headers(successHeaders()), blob: async () => { throw new TypeError('stream interrupted') } }
    if (mode === 'partial206') return zipResponse(zipBytes, successHeaders(), 206)
    const variants = {
      'json200': () => new Response(JSON.stringify({ code: 'error', message: 'not zip' }), { status: 200, headers: { 'Content-Type': 'application/json' } }),
      'html200': () => new Response('<html>login</html>', { status: 200, headers: { 'Content-Type': 'text/html' } }),
      'disposition-inline': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'Content-Disposition': 'inline' })),
      'disposition-other': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'Content-Disposition': 'attachment; filename="evil.exe"' })),
      'cache': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'Cache-Control': 'public, max-age=60' })),
      'nosniff': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Content-Type-Options': 'sniff' })),
      'ranges': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'Accept-Ranges': 'bytes' })),
      'length-zero': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'Content-Length': '0' })),
      'length-leading-zero': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'Content-Length': '010' })),
      'length-text': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'Content-Length': 'ten' })),
      'length-short-body': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'Content-Length': '99' })),
      'length-long-header': () => zipResponse(zipBytes.slice(0, 4), successHeaders(zipBytes)),
      'revision-zero': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Revision': '0' })),
      'revision-leading-zero': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Revision': '07' })),
      'revision-text': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Revision': 'v7' })),
      'object-negative': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Object-Index': '-1' })),
      'object-leading-zero': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Object-Index': '01' })),
      'object-too-high': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Object-Index': '1000001' })),
      'check-other': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Check-Id': 'cccccccc-3333-4333-8333-333333333333' })),
      'check-malformed': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Check-Id': 'not-uuid' })),
      'digest-uppercase': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Result-Digest': digest.toUpperCase() })),
      'digest-short': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Result-Digest': 'a'.repeat(63) })),
      'digest-bad': () => zipResponse(zipBytes, successHeaders(zipBytes, { 'X-Filing-Result-Digest': 'g'.repeat(64) })),
      'not-zip-json-body': () => zipResponse(new TextEncoder().encode(JSON.stringify({ error: 'fake' }))),
      'not-zip-html-body': () => zipResponse(new TextEncoder().encode('<html>error page</html>')),
      'not-zip-only-p': () => zipResponse(new Uint8Array([0x50])),
      'not-zip-p-only-two-bytes': () => { const b = new Uint8Array([0x50, 0x00]); return zipResponse(b) },
      'empty-body': () => zipResponse(new Uint8Array([]), successHeaders(zipBytes)),
    }
    return variants[mode]()
  })
  for (const name of ['partial206','json200','html200','disposition-inline','disposition-other','cache','nosniff','ranges','length-zero','length-leading-zero','length-text','length-short-body','length-long-header','revision-zero','revision-leading-zero','revision-text','object-negative','object-leading-zero','object-too-high','check-other','check-malformed','digest-uppercase','digest-short','digest-bad','not-zip-json-body','not-zip-html-body','not-zip-only-p','not-zip-p-only-two-bytes','empty-body','stream-fail']) {
    mode = name; await assert.rejects(downloadArchivedExportZip(taskId, checkId), error => error instanceof ExportArchiveDownloadError && /未保存|未取得|不保存|不.*当|不一致|缺少|空|不合约/.test(error.message), name)
  }
})

test('API错误区分：export_archive_unavailable旧无字节不找回不重新生成；not_found/503解密摘要/401/网络均有中文说明且无成功', async t => {
  const cases = [ [404, 'export_archive_unavailable', '旧导出无ZIP'], [404, 'not_found', '不存在'], [503, 'storage_unavailable', '解密失败'], [401, 'authentication_required', '登录失效'], [403, 'permission_denied', '无权'] ]
  let next = cases[0]; const previousWindow = globalThis.window; globalThis.window = { dispatchEvent() {} }
  t.after(() => { if (previousWindow === undefined) delete globalThis.window; else globalThis.window = previousWindow })
  t.mock.method(globalThis, 'fetch', async () => Response.json({ code: next[1], message: next[2] }, { status: next[0] }))
  for (const item of cases) { next = item; await assert.rejects(downloadArchivedExportZip(taskId, checkId), error => error instanceof ApiError && error.status === item[0] && error.code === item[1]) }
  const unavailable = exportArchiveDownloadFailure(new ApiError(404, 'export_archive_unavailable', '旧导出无ZIP'))
  assert.equal(unavailable.kind, 'unavailable'); assert.match(unavailable.message, /历史导出没有保留可下载的 ZIP 原始字节.*不能找回该次导出文件.*未发起保存、不伪报成功，也不会重新生成 ZIP.*不会影响当前草稿、送审清单或历史归档.*另行重新导出/)
  const notFound = exportArchiveDownloadFailure(new ApiError(404, 'not_found', 'missing')); assert.equal(notFound.kind, 'not_found'); assert.match(notFound.message, /不存在、已失效.*不属于当前账号单位.*不是 export.*未保存文件.*不泄露/)
  const storage = exportArchiveDownloadFailure(new ApiError(503, 'storage_unavailable', 'decrypt')); assert.equal(storage.kind, 'storage'); assert.match(storage.message, /归档 ZIP 解密、长度\/SHA-256 校验暂不可用.*未取得可信原始 ZIP.*未发起保存.*不会把密文、残缺或错误内容当导出文件.*稍后手动重试/)
  assert.equal(exportArchiveDownloadFailure(new ApiError(401, 'authentication_required', 'x')).kind, 'auth'); assert.match(exportArchiveDownloadFailure(new ApiError(401, 'authentication_required', 'x')).message, /登录状态已失效.*未生成空文件或新标签/)
  assert.equal(exportArchiveDownloadFailure(new ApiError(403, 'permission_denied', 'x')).kind, 'permission')
  assert.equal(exportArchiveDownloadFailure(new ApiError(400, 'invalid_input', 'x')).kind, 'invalid')
  const network = exportArchiveDownloadFailure(new TypeError('network cut')); assert.equal(network.kind, 'network'); assert.match(network.message, /无法连接平台或下载响应中途中断.*未保存空文件、部分内容或错误 JSON.*不打开新标签.*只读下载可安全手动重试/)
  const malformed = exportArchiveDownloadFailure(new ExportArchiveDownloadError('响应体缺少 PK ZIP 签名')); assert.equal(malformed.kind, 'invalid'); assert.match(malformed.message, /缺少 PK ZIP 签名.*未生成空文件、未打开新标签.*不会自动重新导出/)
})

function setup(overrides = {}) {
  const states = [], saves = []; let calls = 0
  const controller = new PlatformExportDownloadController({ taskId: () => overrides.taskId ?? taskId, onState: state => states.push(state),
    download: async (id, check, signal) => { calls++; return await (overrides.download ? overrides.download(id, check, signal) : { blob: new Blob([zipBytes], { type: 'application/zip' }), fileName: 'DBFiling.zip', taskId: id, checkId: check, revision: 7, objectIndex: 1, resultDigest: digest, size: zipBytes.length }) },
    save: overrides.save ?? ((blob, fileName) => { saves.push({ blob, fileName }) }),
  })
  return { controller, states, saves, get calls() { return calls } }
}

test('控制器只在用户调用时下载：成功保存一次ZIP并提示不是提交回执；不自动保存/提交/重新生成；浏览器保存失败不伪成功', async () => {
  const s = setup(); assert.equal(s.calls, 0); assert.equal(s.saves.length, 0); assert.equal(s.states.at(-1).phase, 'idle')
  const secret = 'a'.repeat(64); const result = await s.controller.download(checkId); assert.ok(result); assert.equal('blob' in result, false, '状态不暴露/复制文件字节')
  assert.equal(s.calls, 1); assert.equal(s.saves.length, 1); assert.equal(s.saves[0].fileName, 'DBFiling.zip'); assert.equal(s.saves[0].blob.size, zipBytes.length); assert.equal(s.saves[0].blob.type, 'application/zip')
  assert.equal(s.states.some(state => state.phase === 'downloading' && state.busy && !state.download), true); assert.equal(s.states.at(-1).phase, 'success'); assert.equal(s.states.at(-1).busy, false); assert.equal(s.states.at(-1).download.resultDigest, digest); assert.equal(s.states.at(-1).download.size, zipBytes.length)
  assert.match(s.states.at(-1).message, /已发起下载已归档的原始导出 ZIP「DBFiling.zip」（平台第 7 版 · 对象序号 1 · 原始大小 10 字节 · SHA-256 a{64}）。这是平台归档的原始导出 ZIP，不是正式提交回执\/未自动提交，也不会修改当前草稿、清单或归档。/)
  const saveFail = setup({ save: () => { throw new Error('download permission denied') } }); assert.equal(await saveFail.controller.download(checkId), null); assert.equal(saveFail.states.at(-1).phase, 'error'); assert.equal(saveFail.states.at(-1).errorKind, 'failed'); assert.match(saveFail.states.at(-1).error, /已取得平台归档 ZIP，但浏览器未能发起保存.*未生成空文件或打开新标签.*检查下载权限/) ; assert.equal(saveFail.states.some(state => state.phase === 'success'), false)
  const missing = setup({ taskId: '' }); assert.equal(await missing.controller.download(checkId), null); assert.equal(missing.calls, 0); assert.match(missing.states.at(-1).error, /缺少当前平台任务或已归档导出编号/)
})

test('控制器错误：旧无字节/404/503/401/网络/畸形全部不调用保存、清下载元数据；归档任务仅按 taskId 只读下载无额外写请求', async () => {
  const errors = [
    [new ApiError(404, 'export_archive_unavailable', '旧导出'), 'unavailable', /旧的无 ZIP 归档导出.*不能找回该次导出文件.*不伪报成功，也不会重新生成 ZIP.*不会影响当前草稿、送审清单或历史归档/],
    [new ApiError(404, 'not_found', 'missing'), 'not_found', /不存在、已失效.*不是 export.*未保存文件/], [new ApiError(503, 'storage_unavailable', 'decrypt'), 'storage', /解密、长度\/SHA-256 校验暂不可用.*未发起保存/],
    [new ApiError(401, 'authentication_required', 'auth'), 'auth', /登录状态已失效.*未生成空文件或新标签/], [new TypeError('network'), 'network', /响应中途中断.*未保存空文件、部分内容或错误 JSON.*只读下载可安全手动重试/], [new ExportArchiveDownloadError('响应体缺少 PK ZIP 签名'), 'invalid', /缺少 PK ZIP 签名/],
  ]
  for (const [error, kind, pattern] of errors) {
    const s = setup({ download: async () => { throw error } }); assert.equal(await s.controller.download(checkId), null); assert.equal(s.saves.length, 0, '失败不触发浏览器保存'); assert.equal(s.calls, 1); const state = s.states.at(-1); assert.equal(state.phase, 'error'); assert.equal(state.busy, false); assert.equal(state.errorKind, kind); assert.equal(state.message, ''); assert.equal(state.download, undefined); assert.match(state.error, pattern); assert.equal(s.states.some(item => item.phase === 'success'), false)
  }
  const archived = setup({ taskId: 'archived-task-id' }); assert.ok(await archived.controller.download(checkId)); assert.equal(archived.calls, 1); assert.equal(archived.states.at(-1).phase, 'success'); assert.equal(archived.states.at(-1).message.includes('原始导出 ZIP'), true)
})

test('同一check不并发重复下载：同控制器二次点击忽略；不同控制器共享互斥且不双保存；完成后可再次手动下载', async () => {
  let release, fetchCount = 0; const makeDownload = () => async (id, check) => { fetchCount++; return await new Promise(resolve => { release = () => resolve({ blob: new Blob([zipBytes], { type: 'application/zip' }), fileName: 'DBFiling.zip', taskId: id, checkId: check, revision: 7, objectIndex: 1, resultDigest: digest, size: zipBytes.length }) }) }
  const a = setup({ download: makeDownload() }); const first = a.controller.download(checkId); assert.equal(a.states.at(-1).busy, true); assert.equal(await a.controller.download(checkId), null); assert.equal(fetchCount, 1); assert.equal(a.saves.length, 0, '未完成不保存')
  const b = setup({ download: makeDownload() }); assert.equal(await b.controller.download(checkId), null); assert.equal(fetchCount, 1, '跨入口同一task+check不重复GET'); assert.equal(b.states.at(-1).errorKind, 'busy'); assert.match(b.states.at(-1).error, /同一归档导出件正在下载中.*没有重复请求或再次保存文件/); assert.equal(b.saves.length, 0)
  release(); assert.ok(await first); assert.equal(a.saves.length, 1); assert.equal(b.saves.length, 0); assert.equal(a.states.at(-1).phase, 'success')
  const again = setup({ download: async () => { fetchCount++; return { blob: new Blob([zipBytes]), fileName: 'DBFiling.zip', taskId, checkId, revision: 7, objectIndex: 1, resultDigest: digest, size: zipBytes.length } } }); await again.controller.download(checkId); await again.controller.download(checkId); assert.equal(again.saves.length, 2, '完成锁已释放，每次用户点击可重新下载'); assert.equal(fetchCount, 3)
})

test('共享浏览器保存helper：非空Blob→objectURL→download锚点点击，不打开新标签，完成/失败释放URL，空Blob或不安全文件名不保存', async t => {
  const created = [], revoked = [], anchors = []; const blob = new Blob([zipBytes], { type: 'application/zip' })
  t.mock.method(URL, 'createObjectURL', value => { created.push(value); return 'blob:archive-zip' }); t.mock.method(URL, 'revokeObjectURL', url => { revoked.push(url) })
  const previousDocument = globalThis.document, previousSetTimeout = globalThis.setTimeout; let scheduled = []; globalThis.document = { createElement: tag => { const anchor = { tag, click() { anchors.push({ ...this }) } }; return anchor } }; globalThis.setTimeout = (fn, ms) => { scheduled.push(ms); fn(); return 1 }
  t.after(() => { if (previousDocument === undefined) delete globalThis.document; else globalThis.document = previousDocument; globalThis.setTimeout = previousSetTimeout })
  triggerBrowserDownload(blob, 'DBFiling.zip', 1234)
  assert.deepEqual(created, [blob]); assert.equal(anchors.length, 1); assert.equal(anchors[0].href, 'blob:archive-zip'); assert.equal(anchors[0].download, 'DBFiling.zip'); assert.equal(anchors[0].rel, 'noopener'); assert.equal(anchors[0].target, undefined); assert.deepEqual(revoked, ['blob:archive-zip']); assert.deepEqual(scheduled, [1234])
  assert.throws(() => triggerBrowserDownload(new Blob([]), 'DBFiling.zip'), ExportArchiveDownloadError); assert.throws(() => triggerBrowserDownload(blob, '../evil.zip'), ExportArchiveDownloadError); assert.equal(created.length, 1, '空文件/危险名称在创建URL前拒绝')
  globalThis.document = { createElement: () => ({ click() { throw new Error('blocked') } }) }; const before = revoked.length; assert.throws(() => triggerBrowserDownload(blob, 'DBFiling.zip'), /blocked/); assert.equal(revoked.length, before + 1, '点击抛错也立即释放URL'); assert.equal(anchors.length, 1, '失败不产生第二次点击')
})

test('入口接线：Handoff明细与Workbench最近导出均使用同一组件/客户端，仅点击下载；归档只读不阻止，Preflight复用保存helper，无写/提交/重新生成请求', () => {
  const wb = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8'), handoff = readFileSync(new URL('../src/operator/assistant/HandoffPanel.vue', import.meta.url), 'utf8'), preflight = readFileSync(new URL('../src/operator/assistant/PreflightDialog.vue', import.meta.url), 'utf8'), component = readFileSync(new URL('../src/operator/assistant/ExportArchiveDownload.vue', import.meta.url), 'utf8'), client = readFileSync(new URL('../src/operator/assistant/platformExportArchive.ts', import.meta.url), 'utf8')
  assert.match(wb, /import ExportArchiveDownload from '.\/ExportArchiveDownload.vue'/); assert.match(wb, /<ExportArchiveDownload v-if="activeTask" :task-id="activeTask.id" :check-id="lastPlatformExport.checkId" label="下载已归档导出件" \/>/)
  assert.doesNotMatch(wb.slice(wb.indexOf('<ExportArchiveDownload'), wb.indexOf('</div>', wb.indexOf('<ExportArchiveDownload'))), /taskArchived/)
  assert.match(handoff, /import ExportArchiveDownload from '.\/ExportArchiveDownload.vue'/); assert.match(handoff, /<dt>导出归档号<\/dt><dd><code>\{\{ handoff\.exportCheckId \}\}<\/code>[\s\S]*?<ExportArchiveDownload :task-id="taskId" :check-id="handoff\.exportCheckId" label="下载该清单引用的导出件" \/><\/dd>/)
  assert.match(preflight, /import \{ triggerBrowserDownload \} from '.\/platformExportArchive'/); assert.match(preflight, /triggerBrowserDownload\(result\.blob, '等保备案与定级报告标准材料包'/); assert.doesNotMatch(preflight, /URL\.createObjectURL|URL\.revokeObjectURL/, '旧导出与归档下载共用保存实现，不重复')
  assert.match(component, /new PlatformExportDownloadController\(\{ taskId: \(\) => props\.taskId \|\| null/); assert.match(component, /@click="download"/); assert.match(component, /v-if="checkId"/); assert.match(component, /state\.busy \? '正在下载已归档导出件…'/); assert.match(component, /state\.phase === 'success'[\s\S]*?state\.message/); assert.match(component, /state\.phase === 'error'[\s\S]*?state\.error/); assert.doesNotMatch(component, /onMounted|window\.open|window\.location|target="_blank"/)
  assert.match(client, /TASKS \+ '\/' \+ encodeURIComponent\(taskId\) \+ '\/exports\/' \+ encodeURIComponent\(checkId\) \+ '\/download'/); assert.match(client, /method: 'GET', apiRoot: ROOT, credentials: 'same-origin', accept: 'application\/zip', signal/); assert.match(client, /accept: 'application\/zip'/)
  assert.match(client, /这是平台归档的原始导出 ZIP，不是正式提交回执\/未自动提交/); assert.match(client, /该历史导出没有保留可下载的 ZIP 原始字节/); assert.match(client, /signature\[0\] !== 0x50/)
  assert.doesNotMatch(client, /savePlatformTask|restoreAndLoadTask|createTaskImport|requestTaskPreflight|requestTaskExport\(|requestTaskDeepCheck|handoff|unarchive|method: 'POST'|method: 'PUT'|range:/i)
})
