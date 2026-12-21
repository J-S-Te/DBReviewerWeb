import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h } from 'vue'
import { renderToString } from 'vue/server-renderer'

const workbenchPath = new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url)
const dialogPath = new URL('../src/operator/assistant/PreflightDialog.vue', import.meta.url)

test('正式预检/导出界面只接平台任务端点，单栏规则预检也走平台，不再调用旧实时页面导出', () => {
  const workbench = readFileSync(workbenchPath, 'utf8')
  const dialog = readFileSync(dialogPath, 'utf8')
  for (const source of [workbench, dialog]) {
    assert.doesNotMatch(source, /assistantRequest\s*\(\s*['"](?:preflight|export)['"]/)
    assert.doesNotMatch(source, /\breviewPages\s*\(/)
    assert.doesNotMatch(source, /@download=|function download\s*\(/)
  }
  assert.doesNotMatch(workbench, /\bpacket\s*\(/)
  assert.match(workbench, /requestTaskPreflight\s*\(/)
  assert.match(workbench, /requireSavedCheckTarget\s*\(\{/)
  assert.match(workbench, /:prepare="platformCheckTarget"/)
  assert.match(workbench, /@archived="handlePlatformArchived"/)
  assert.match(workbench, /lastPlatformExport\.checkId/)
  assert.match(workbench, /不能视为完整归档回执|不能显示为归档成功/)
  assert.match(dialog, /new PlatformCheckController/)
  assert.match(dialog, /skipItemsFromReport\(state\.value\.report\.report\)/)
  assert.match(dialog, /checkActionAvailability/)
  assert.match(dialog, /下载已发起，但平台未返回归档编号/)
  assert.match(dialog, /不是本次平台规则预检结论/)
})

async function loadDialog() {
  const entry = fileURLToPath(new URL('virtual-platform-preflight-dialog.ts', import.meta.url))
  const output = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), { name: 'platform-preflight-dialog',
      resolveId(id) { return id === entry ? entry : null },
      load(id) { return id === entry ? "export { default as Dialog } from '/src/operator/assistant/PreflightDialog.vue'" : null } }],
    build: { write: false, lib: { entry, formats: ['es'] },
      rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))
}

test('预检面板未完成前不显示通过、未保存不提供导出按钮，本机已有 AI 待核明确标为不是平台结论', async () => {
  const { Dialog } = await loadDialog()
  const guides = new Map([
    ['form_t2_02_business', { fieldId: 'form_t2_02_business', section: '业务描述', validatorRule: { type: 'text' } }],
  ])
  const pages = [{ slot: 0, values: { form_t2_02_business: '现有描述' },
    pending: { form_t2_02_business: { message: '本机 AI 提示需核对来源', edited: false } } }]
  const html = await renderToString(createSSRApp({ render: () => h(Dialog, { guides, pages, prepare: async () => { throw new Error('SSR 不应调用') } }) }))
  assert.match(html, /导出前预检/)
  assert.match(html, /尚未取得平台规则预检结果/)
  assert.match(html, /本机 AI 提示需核对来源/)
  assert.match(html, /以上仅为本页已有的核对提示，不是本次平台规则预检结论/)
  assert.equal(html.includes('未发现规则问题'), false)
  assert.equal(html.includes('未发现已执行规则的问题'), false)
  assert.equal(html.includes('下载标准 Word'), false)
  assert.equal(html.includes('仍然导出草稿'), false)
  assert.equal(html.includes('平台已归档本次导出'), false)
})
