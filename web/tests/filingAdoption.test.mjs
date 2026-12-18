import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { build } from 'vite'
import { h } from 'vue'
import { renderToString } from 'vue/server-renderer'

/**
 * 用途 以内存方式编译生产面板，避免写入构建产物。
 * 参数 name 为填报助手的面板组件名称。
 * 返回值 供 Vue 渲染验证的面板组件。
 */
async function loadPanel(name) {
  const entry = fileURLToPath(new URL(`../src/operator/assistant/${name}.vue`, import.meta.url))
  const output = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false,
    plugins: [vue()], logLevel: 'silent',
    build: {
      write: false, lib: { entry, formats: ['es'] },
      rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } },
    },
  })
  const chunk = output[0].output.find(file => file.type === 'chunk')
  const module = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))
  return module.default
}

test('本栏提示与审核结论分离，撤销入口跟随本栏可操作状态', async () => {
  const panel = await loadPanel('FieldGuidePanel')
  const guide = {
    fieldId: 'report_r03_business', docType: 'grading_report', section: '承载业务',
    validatorRule: { type: 'text' }, standardBasis: [], pitfalls: [],
  }
  const result = {
    fieldId: guide.fieldId, action: 'check', pass: true, original: '办理工单',
    suggestionText: '登记及办理工单', sources: [], missingElements: [], keywords: '', basisNote: '填表说明',
  }
  const html = await renderToString(h(panel, { guide, result, busy: false, inactive: false }))
  assert.match(html, /本栏未发现问题/u)
  assert.match(html, /不代表监管审核结论/u)
  assert.doesNotMatch(html, /审核通过|撤销本栏采纳/u)
  for (const [busy, inactive, canUndo, show] of [
    [false, false, true, true], [false, false, false, false],
    [false, true, true, false], [true, false, true, false],
  ]) {
    const content = await renderToString(h(panel, { guide, busy, inactive, canUndo }))
    assert.equal(content.includes('撤销本栏采纳'), show)
  }
})

test('自查与起草按文档分组，表六逐张列出原文，初次打开未授权外发', async () => {
  const panel = await loadPanel('CompositionPanel')
  const guides = [
    { fieldId: 'form_t6_01_name', docType: 'filing_form', section: '表六 01 名称' },
    { fieldId: 'report_r03_business', docType: 'grading_report', section: '报告业务' },
    { fieldId: 'unknown', section: '无法确定归属' },
  ].map(g => ({ ...g, validatorRule: { type: 'text' }, materialRole: 'source' }))
  const values = { form_t6_01_name: '课程', report_r03_business: '网上选课', unknown: '不可见的旧内容' }
  const pages = [{ values }, { values: { form_t6_01_name: '教材' } }]
  for (const mode of ['selfcheck', 'draft_set']) {
    const html = await renderToString(h(panel, { guides, values, pages, mode }))
    assert.doesNotMatch(html, /不可见的旧内容/u)
    assert.match(html, /已选 3 项[， ·]+共 8 字/u)
    const [form, report] = [...html.matchAll(/<fieldset\b[^>]*>(.*?)<\/fieldset>/gsu)]
    assert.ok(form && report, '分别标出备案表和报告的勾选范围')
    assert.match(form[1], /<legend[^>]*>备案表.*第1张.*课程.*第2张.*教材/su)
    assert.match(report[1], /<legend[^>]*>定级报告.*报告业务.*网上选课/su)
    assert.equal((html.match(/<input[^>]+checked/gu) ?? []).length, 3)
    assert.match(html, /<button[^>]*disabled[^>]*>\s*(查找表述差异|生成材料初稿)/u)
  }
})

test('附加内容展示原图及从第三行起的子系统名称、功能，括号备注保留原文', async () => {
  const panel = await loadPanel('WordDetailValue')
  const rows = JSON.stringify([{ name: '调度', function: '办理' }, { name: '回访', function: '跟踪' }])
  const html = await renderToString(h(panel, { id: 'report_subsystems', value: rows }))
  assert.match(html, /3.*调度.*办理.*4.*回访.*跟踪/su)
  assert.doesNotMatch(html, /function|name/u)
  const image = 'data:image/png;base64,AAAA'
  const graph = await renderToString(h(panel, { id: 'report_topology', value: image }))
  assert.match(graph, /<img[^>]*alt="[^"]*拓扑图/u)
  assert.ok(graph.includes(image))
  const note = await renderToString(h(panel, { id: 'form_t2_07_note_2', value: '（原有专网）' }))
  assert.ok(note.includes('（原有专网）'))
})

test('版式只提示原件文字、适用条件及回退模板，不显示编码', async () => {
  const panel = await loadPanel('WordDetailValue')
  const html = await renderToString(h(panel, { id: 'form_layout', value: 'YWJjZA==' }))
  assert.match(html, /保留原件版式.*原件文字.*匹配.*2025/u)
  assert.doesNotMatch(html, /YWJjZA==/u)
})
