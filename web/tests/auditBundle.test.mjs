import assert from 'node:assert/strict'
import test from 'node:test'
import { createAuditBundleZip } from '../src/lib/auditBundle.ts'

test('审计溯源包生成标准 ZIP 并保留全部文件', async () => {
  const blob = createAuditBundleZip([
    { name: 'manifest.json', content: '{"job":"fixture"}' },
    { name: 'precheck-trace.json', content: '[1,2,3]' },
    { name: 'real-conclusions.json', content: '{"defect":1}' },
  ])
  assert.equal(blob.type, 'application/zip')
  const bytes = new Uint8Array(await blob.arrayBuffer())
  const signature = new DataView(bytes.buffer).getUint32(0, true)
  assert.equal(signature, 0x04034b50)
  const text = new TextDecoder().decode(bytes)
  for (const name of ['manifest.json', 'precheck-trace.json', 'real-conclusions.json']) {
    assert.ok(text.includes(name), name)
  }
})
