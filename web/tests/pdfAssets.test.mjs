import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { test } from 'node:test'
import { openReviewPdf, pdfAssetRoot, pdfFailureText } from '../src/lib/pdfAssets.ts'

test('pdfFailureText 区分接口未接入、文件无效与通用失败', () => {
  assert.match(pdfFailureText({ name: 'UnexpectedResponseException', status: 403 }), /尚未接入/)
  assert.match(pdfFailureText({ name: 'MissingPDFException', status: 404 }), /尚未接入/)
  assert.match(pdfFailureText({ name: 'InvalidPDFException' }), /有效的 PDF/)
  assert.match(pdfFailureText({ name: 'PasswordException' }), /加密/)
  assert.match(pdfFailureText({ name: 'Error' }), /连接业务服务失败/)
  assert.match(pdfFailureText(undefined), /连接业务服务失败/)
})

test('openReviewPdf 复用锁定版本 PDF.js 资源并保持按需分片与 CSP 兼容参数', async () => {
  const manifest = JSON.parse(await readFile(new URL('../package.json', import.meta.url), 'utf8'))
  assert.equal(pdfAssetRoot, `/assets/review-pdf-${manifest.dependencies['pdfjs-dist']}/`)
  let received = null
  const task = { promise: Promise.resolve(null) }
  const out = openReviewPdf({ getDocument: options => { received = options; return task } }, '/api/v1/ai-review/uploads/1/pdf')
  assert.equal(out, task)
  assert.equal(received.url, '/api/v1/ai-review/uploads/1/pdf')
  assert.equal(received.withCredentials, true)
  assert.equal(received.disableAutoFetch, true)
  assert.equal(received.disableStream, true)
  assert.equal(received.rangeChunkSize, 256 * 1024)
  assert.equal(received.useWasm, false)
  assert.equal(received.disableWorkerRendering, true)
  assert.equal(received.cMapUrl, pdfAssetRoot + 'cmaps/')
})
