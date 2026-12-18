import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { build } from 'vite'
import { h } from 'vue'
import { renderToString } from 'vue/server-renderer'

/**
 * 用途 以内存方式编译生产面板，避免写入构建产物。
 * 参数 无。
 * 返回值 供 Vue 渲染验证的面板组件。
 */
async function loadPanel() {
  const entry = fileURLToPath(new URL('../src/operator/assistant/FieldGuidePanel.vue', import.meta.url))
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
  const panel = await loadPanel()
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
