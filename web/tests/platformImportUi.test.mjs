import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h } from 'vue'
import { renderToString } from 'vue/server-renderer'

const workbench = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
const panel = readFileSync(new URL('../src/operator/assistant/PlatformImportPanel.vue', import.meta.url), 'utf8')
const legacy = readFileSync(new URL('../src/operator/assistant/MaterialTools.vue', import.meta.url), 'utf8')
async function loadPanel() {
  const entry = fileURLToPath(new URL('virtual-platform-import-panel.ts', import.meta.url))
  const output = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), { name: 'platform-import-panel',
      resolveId(id) { return id === entry ? entry : null },
      load(id) { return id === entry ? "export { default as Panel } from '/src/operator/assistant/PlatformImportPanel.vue'" : null } }],
    build: { write: false, lib: { entry, formats: ['es'] },
      rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))
}

test('审核取证作为平台工具接入；旧 Word 导入保留但明确标注本机兼容路径，不伪装平台采纳/撤销', () => {
  assert.match(workbench, /import PlatformImportPanel from '\.\/PlatformImportPanel\.vue'/)
  assert.match(workbench, /extract: '审核取证（平台）'/)
  assert.match(workbench, /import: '导入 Word（旧版）'/)
  assert.match(workbench, /\['extract', 'interview', 'import', 'draft_set'\]/)
  assert.match(workbench, /<PlatformImportPanel v-else-if="tool === 'extract'"/)
  assert.match(workbench, /:prepare="platformCheckTarget"/)
  assert.match(workbench, /:commit-task-detail="applyImportTaskDetail"/)
  assert.match(workbench, /applyPlatformTask\(detail, 'loaded', true, true\)/, '采纳/撤销后保留工具面板展示回执')
  assert.match(workbench, /@busy="platformImportBusy = \$event"/)
  assert.match(workbench, /closeToolDialog/)
  assert.match(legacy, /旧版本机识别导入（兼容路径）/)
  assert.match(legacy, /不是平台审核取证：不生成平台候选清单、采纳回执或撤销批次/)
  assert.match(legacy, /审核取证（平台）/)
  // 旧 merge 路径仍保留，不因新增平台路径被删除。
  assert.match(legacy, /@click="merge"/)
  assert.match(legacy, /function merge\(\)/)
})

test('平台取证面板初始状态清楚区分审核取证和旧版本地导入，无平台任务不提供上传，不自动写值', async () => {
  const { Panel } = await loadPanel()
  const batch = { shared: { values: {}, pending: {} }, objects: [{ values: {}, pending: {}, sheets: [{ values: {}, pending: {} }], current: 0 }], selected: 0 }
  const props = { guides: [], batch, owner: 'owner', taskId: '', currentRevision: 0, selectedObjectIndex: 0,
    prepare: async () => { throw new Error('无任务不应触发预检/保存') }, commitTaskDetail: () => { throw new Error('不能自动提交') } }
  const html = await renderToString(createSSRApp({ render: () => h(Panel, props) }))
  assert.match(html, /审核取证（平台）/)
  assert.match(html, /不调用模型，不自动写入任何字段/)
  assert.match(html, /导入 Word（旧版）/)
  assert.match(html, /本机识别后直接合并的兼容路径/)
  assert.match(html, /当前没有已保存的平台任务，不能上传审核取证/)
  assert.match(html, /单个原件 DOCX（≤20 MiB）/)
  assert.match(html, /type="file"/)
  assert.match(html, /disabled/, '没有任务时上传与类别控件禁用')
  assert.equal(html.includes('已保存到平台 · 第'), false)
  assert.equal(html.includes('确认采纳'), false)
  assert.equal(html.includes('撤销本批采纳'), false)
})

test('面板实现保留 ready 限制、显式表六选择、采纳差异确认、回执重读与撤销冲突提示', () => {
  assert.match(panel, /new PlatformImportController/)
  assert.match(panel, /proposalIsWritable\(proposal\)/)
  assert.match(panel, /目标表六（必须明确选择，不会自动取第一张）/)
  assert.match(panel, /v-model="materialKind"/)
  assert.match(panel, /buildAdoptionPreview/)
  assert.match(panel, /批量采纳前核对/)
  assert.match(panel, /采纳后/)
  assert.match(panel, /已保存到平台 · 第 \{\{ state\.applied\.revision \}\} 版/)
  assert.match(panel, /已按采纳回执重新读取平台最新任务内容/)
  assert.match(panel, /确认撤销并生成新版本/)
  assert.match(panel, /只恢复本批写入的字段到采纳前值/)
  assert.match(panel, /若这些字段在采纳后又被编辑，平台将返回冲突并保留你的新编辑/)
  assert.match(panel, /reasonList\(proposal\)/)
  assert.match(panel, /未覆盖或无法识别范围/)
  assert.match(panel, /重试读取最新任务版本（不重复写入）/)
  assert.match(panel, /result-banner applied/)
})
