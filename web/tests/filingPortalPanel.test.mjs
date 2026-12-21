import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h } from 'vue'
import { renderToString } from 'vue/server-renderer'
import { createMemoryHistory, createRouter } from 'vue-router'
import { newBatch } from '../src/operator/assistant/batch.ts'
import { draftKey } from '../src/operator/assistant/fields.ts'

/**
 * 用途 在内存编译实际运营者面板和对应会话模块，避免启动业务服务或写入产物。
 * 参数 无。
 * 返回值 面板及其真实会话、补正状态接口。
 */
async function loadPanels() {
  const entry = fileURLToPath(new URL('virtual-operator-panels.ts', import.meta.url))
  const source = [
    "export { default as Portal } from '/src/operator/assistant/PortalCorrection.vue'",
    "export { default as Tools } from '/src/operator/assistant/MaterialTools.vue'",
    "export { portalState, correctionPlan } from '/src/operator/assistant/portalTasks.ts'",
    "export { session } from '/src/lib/session.ts'",
  ].join('\n')
  const output = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), {
      name: 'operator-panels',
      /**
       * 用途 只接管测试入口，保留实际业务模块解析。
       * 参数 id 为待解析标识。
       * 返回值 测试入口标识或空值。
       */
      resolveId(id) {
        return id === entry ? entry : null
      },
      /**
       * 用途 为测试入口提供生产面板和会话的组合导出。
       * 参数 id 为待载入标识。
       * 返回值 入口代码或空值。
       */
      load(id) {
        return id === entry ? source : null
      },
    }],
    build: {
      write: false, lib: { entry, formats: ['es'] },
      rollupOptions: {
        external: ['vue', 'vue-router'],
        output: { paths: { vue: import.meta.resolve('vue'), 'vue-router': import.meta.resolve('vue-router') } },
      },
    },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))
}

test('面板按运营者身份显示补正差异，对意见原文转义；历史原件和 OCR 等候用户操作', async t => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => { throw new Error('不应在未确认时读取材料') })
  const { Portal, Tools, session, portalState, correctionPlan } = await loadPanels()
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: Portal }] })
  await router.push('/')
  const batch = newBatch()
  const owner = draftKey('A', '甲')
  const guides = [
    { fieldId: 'form_t2_05_users', section: '表二 05 服务对象', validatorRule: { type: 'text' } },
    { fieldId: 'form_t4_cloud_proof', section: '云平台备案证明', validatorRule: { type: 'text' } },
  ]
  const values = batch.objects[0].values
  values.form_t2_05_users = '原有对象'
  values.form_t4_cloud_name = '测试云'
  values.form_t4_cloud_proof = 'data:image/png;base64,AAAA'
  const state = portalState(owner, batch)
  state.plan = correctionPlan('请核对服务对象<script>无效</script>', guides, values)
  state.sheet = batch.objects[0].sheets[0]
  values.form_t2_05_users = '当前对象'
  session.value = {
    roleCode: 'ROLE_OPERATOR', portal: 'operator', dataScope: 'UNIT', id: 'A', subjectId: '甲',
    subjectName: '甲单位', pages: ['/operator/filings'],
  }
  const props = { batch, owner, guides, values }
  const app = createSSRApp(Portal, props)
  app.use(router)
  const panel = await renderToString(app)
  assert.match(panel, /原有对象/)
  assert.match(panel, /当前对象/)
  assert.match(panel, /&lt;script&gt;/)
  assert.doesNotMatch(panel, /<script>/)
  session.value = { ...session.value, id: 'B' }
  const next = createSSRApp(Portal, props)
  next.use(router)
  assert.doesNotMatch(await renderToString(next), /原有对象|当前对象/)
  const incoming = new File(['test'], '本单位历史材料.docx')
  const fields = { guides, values, pages: [] }
  const history = await renderToString(h(Tools, { ...fields, incoming, mode: 'import' }))
  assert.match(history, /本单位历史材料.docx/)
  const ocr = await renderToString(h(Tools, { ...fields, mode: 'ocr' }))
  assert.match(ocr, /测试云/)
  assert.match(ocr, /data:image\/png;base64,AAAA/)
  assert.equal(fetch.mock.callCount(), 0)
})
