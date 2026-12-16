import assert from 'node:assert/strict'
import { mkdtemp, readFile, readdir, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { build } from 'vite'

const readBase = '/api/v1/ai-review/read'
const report = '00000000-0000-0000-0000-000000000001'
const file = '00000000-0000-0000-0000-000000000002'

test('独立工作台不跨到备案，资料和下载走只读接口，会话和任务走审核接口', async t => {
  const prior = globalThis.fetch
  t.after(() => {
    delete globalThis.document
    globalThis.fetch = prior
  })
  globalThis.document = { body: { dataset: { reviewReadApi: readBase } } }
  const entry = await import('../public/review/review-platform.mjs?standalone')
  const actor = { pages: ['/filings', '/review'], permissions: ['admin.grade.filing.audit'] }
  assert.equal(entry.filingWorkbenchPath(actor), undefined)
  const detail = '/reports/' + report
  assert.equal(entry.attachmentDownload(report, file), readBase + detail + '/attachments/' + file)
  assert.throws(() => entry.attachmentDownload(report, '../invalid'))
  const requests = []
  globalThis.fetch = async path => {
    requests.push(path)
    return Response.json({ items: [] })
  }
  const latest = detail + '/ai-review/runs/latest'
  for (const path of ['/ai-review/context', '/reports', detail, '/knowledge', latest]) {
    await entry.request(path)
  }
  assert.deepEqual(requests, ['/api/v1/ai-review/context', readBase + '/reports',
    readBase + detail, readBase + '/knowledge', '/api/v1' + latest])
})

test('审核包仅含审核页面、工作台、水印和 PDF 阅读器，不打包平台外壳', async t => {
  const outDir = await mkdtemp(join(tmpdir(), 'review-build-'))
  t.after(() => rm(outDir, { recursive: true, force: true }))
  const result = await build({ mode: 'report-review', logLevel: 'error', build: { outDir } })
  const modules = result.output.flatMap(item => item.type === 'chunk' ? Object.keys(item.modules) : [])
  const pages = modules.filter(id => id.includes('/src/views/') && id.endsWith('.vue'))
  assert.deepEqual(pages.map(id => id.split('/').at(-1)).sort(), ['ReportAiReview.vue', 'ReviewUpload.vue'])
  assert.ok(!modules.some(id => id.endsWith('/src/App.vue') || id.endsWith('/src/router.ts')))
  const html = await readFile(join(outDir, 'index.html'), 'utf8')
  assert.match(html, /src="\/review-app\/assets\//)
  assert.doesNotMatch(html, /(?:src|href)="\/assets\//)
  assert.deepEqual((await readdir(join(outDir, 'review'))).sort(),
    ['integrated.html', 'review-platform.mjs', 'styles.css'])
  const assets = await readdir(join(outDir, 'assets'), { recursive: true })
  assert.ok(assets.includes('screen-watermark-v3.mjs'))
  assert.ok(assets.includes('screen-watermark-v2.css'))
  assert.ok(assets.some(file => file.endsWith('/pdf.worker.mjs')))
})
