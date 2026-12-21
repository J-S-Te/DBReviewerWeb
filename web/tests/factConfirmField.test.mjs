import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h } from 'vue'
import { renderToString } from 'vue/server-renderer'

async function loadField() {
  const entry = fileURLToPath(new URL('virtual-fact-field.ts', import.meta.url))
  const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), { name: 'fact-field', resolveId(id) { return id === entry ? entry : null },
      load(id) { return id === entry ? "export { default as Field } from '/src/operator/assistant/FilingField.vue'" : null } }],
    build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).Field
}
function guide(overrides = {}) {
  return { fieldId: 'report_sign_unit', docType: 'grading_report', section: '报告落款单位', required: true, validatorRule: { type: 'text' },
    howToFill: '填写单位名称', standardBasis: [], goodExample: '', pitfalls: [], fact: 'unit', ...overrides }
}
function props(overrides = {}) {
  return { guide: guide(), related: { items: [], note: '' }, reuse: [{ value: '另一单位名称', sections: ['表一 单位名称'] }],
    inactive: false, value: '示例单位', selected: true, busy: false, ...overrides }
}
async function render(Field, input) { return await renderToString(createSSRApp({ render: () => h(Field, input) })) }

test('字段指引为带 fact 且有值的字段新增确认当前值并同步操作，同时保留填入本空与现有操作', async () => {
  const Field = await loadField()
  const unit = await render(Field, props())
  assert.match(unit, /确认当前值并同步同事实组/)
  assert.match(unit, /单位事实：确认当前值后，平台会校验并同步全部同为单位事实的字段，包括共享封面、表一以及所有定级对象中的报告落款单位等跨对象字段。/)
  assert.match(unit, /填入本空/, '原复用填入操作必须保留')
  assert.match(unit, /已有填写不一致，请核对后选用/)
  assert.match(unit, /提交前先保存当前编辑并确认平台修订；值校验不通过时不会提前改写其他栏/)
  // 其它事实只提示当前对象内同步，明确不改单位事实、其他对象或表六。
  const object = await render(Field, props({ guide: guide({ fieldId: 'form_t2_01_system_name', fact: 'object', section: '定级对象名称' }) }))
  assert.match(object, /确认当前值并同步同事实组/); assert.match(object, /填入本空/)
  assert.match(object, /本对象内事实（object）：仅同步当前定级对象内的同事实字段，不会修改单位事实、其他定级对象或表六。/)
  assert.doesNotMatch(object, /会.*同步.*所有定级对象|所有定级对象.*同步/)
  // 无 fact、无值、未启用/不适用字段均不显示确认同步；无 fact 时原填入本空仍可用。
  const noFact = await render(Field, props({ guide: guide({ fact: undefined, fieldId: 'form_t2_01_system_name' }) }))
  assert.match(noFact, /填入本空/); assert.doesNotMatch(noFact, /确认当前值并同步同事实组|本对象内事实|单位事实：/)
  const empty = await render(Field, props({ value: '   ' }))
  assert.doesNotMatch(empty, /确认当前值并同步同事实组/); assert.match(empty, /填入本空/)
  const inactive = await render(Field, props({ inactive: true }))
  assert.doesNotMatch(inactive, /确认当前值并同步同事实组/)
  const busy = await render(Field, props({ busy: true }))
  assert.match(busy, /<button[^>]*disabled[^>]*>确认当前值并同步同事实组/, '确认进行中禁用重复确认按钮')
  assert.match(busy, /<button[^>]*disabled[^>]*>填入本空/, '既有复用按钮也遵循busy且未被替换')
})
