import assert from 'node:assert/strict'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createSSRApp } from 'vue'
import { renderToString } from 'vue/server-renderer'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { filingTopologyInventory } from '../src/lib/filingReviewEvidence.ts'

const bundle = await build({
  configFile: false, plugins: [vue()], logLevel: 'silent',
  build: {
    write: false,
    lib: { entry: fileURLToPath(new URL('../src/components/FilingReviewTopologyInventory.vue', import.meta.url)),
      formats: ['es'] },
    rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } },
  },
})
const entry = bundle[0].output.find(chunk => chunk.type === 'chunk' && chunk.isEntry)
const { default: Inventory } = await import('data:text/javascript;base64,' + Buffer.from(entry.code).toString('base64'))
const image = { attachmentId: 'a', fileName: '报告.docx', kind: 'image', location: '第 5 段' }
const text = { ...image, location: '第 6 段', kind: 'text' }

/**
 * 用途 用离线 Vue 渲染核对问题句与原始逐项引文的层级。
 * 参数 comparisons 为设备回执，items 为图示事实，scopeReason 为范围说明。
 * 返回值 审阅组件的完整 HTML 和单独的问题句列表。
 */
async function renderInventory(comparisons, items, scopeReason) {
  const rows = filingTopologyInventory(comparisons, undefined, { items })
  const html = await renderToString(createSSRApp(Inventory, {
    group: { image, rows }, scopeReason, canLocate: () => true, paragraph: () => '5',
    selected: () => false, unavailable: false,
  }))
  const issues = Array.from(html.matchAll(/<p [^>]*class="topology-problem [^"]+"[^>]*>(.*?)<\/p>/gu),
    match => match[1].replace(/<[^>]+>/gu, ''))
  return { html, issues }
}

test('逐项先看双侧差异，再核归属、端点及同框，互通不能当作归属或直连', async () => {
  const link = { key: 'topology_visual_links', domain: 'topology', subject: '甲→乙', status: 'pending',
    message: '不能仅凭同框认定直连', evidence: [{ ...image, quote: '甲→乙' }] }
  const member = { ...link, key: 'topology_visual_containment', subject: '一区 包含 丙',
    message: '请核实所属区域', evidence: [{ ...image, quote: '一区 包含 丙' }, { ...text, quote: '丙与甲互通' }] }
  const difference = { field: 'topology_asset_count', status: 'different', subject: '交换设备',
    message: '数量不同', evidence: [{ ...image, quote: '两台' }, { ...text, quote: '三台' }] }
  const { issues, html } = await renderInventory([difference], [
    link, link, member, { ...link, subject: '乙—丁（框）', evidence: [{ ...image, quote: '乙—丁（框）' }] },
    { ...member, subject: '已确认成员', status: 'checked' },
  ], '不能仅凭同框认定直连\n暂无同口径数量证据')
  assert.equal(issues.length, 4)
  assert.match(issues[0], /交换设备.*数量.*差异.*两台.*三台/u)
  assert.match(issues[1], /甲→乙.*同框.*直连/u)
  assert.match(issues[2], /一区 包含 丙.*丙与甲互通.*归属/u)
  assert.match(issues[3], /乙—丁（框）.*连接范围/u)
  assert.doesNotMatch(issues.join(''), /请核|请对照/u)
  assert.match(issues[2], /无法确认归属关系/u)
  assert.doesNotMatch(issues.slice(1).join(''), /差异|矛盾|不一致|已确认成员/u)
  assert.match(html, /数量缺证/u)
  assert.match(html, /<details[^>]*>.*其余.*1 项/su)
  assert.match(html, /<table.*请核实所属区域.*丙与甲互通.*已确认成员/su)
})

test('旧回执没有可核实的两侧证据时只提示复核，长引文仍可在明细中完整阅读', async () => {
  const quote = '完整的正文摘录'.repeat(25)
  const { issues, html } = await renderInventory([
    { status: 'different', field: 'topology_asset_location', subject: '设备甲', message: '旧版说明',
      evidence: [{ ...image, quote: '一区', verificationStatus: 'unverifiable' }, { ...text, quote }] },
  ], [])
  assert.equal(issues.length, 1)
  assert.match(issues[0], /设备甲.*部署位置.*核/u)
  assert.doesNotMatch(issues[0], /差异|矛盾|不一致|一区/u)
  assert.ok(issues[0].length < 100)
  assert.ok(html.includes(quote))
  assert.match(html, /旧版说明/u)
})

test('历史设备回执不能拿另一份材料的文字确认差异', async () => {
  const { issues } = await renderInventory([{
    field: 'topology_asset_count', subject: '节点乙', status: 'different', message: '原始说明',
    evidence: [{ ...image, quote: '一台' }, { ...text, attachmentId: 'b', quote: '八台' }],
  }], [])
  assert.match(issues[0], /节点乙.*缺少对应正文依据/u)
  assert.doesNotMatch(issues[0], /差异|八台/u)
})
