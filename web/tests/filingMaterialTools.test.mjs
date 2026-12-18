import assert from 'node:assert/strict'
import test from 'node:test'
import {
  importMaterials, materialSelection, previewMaterials, proofChecks, readProof,
} from '../src/operator/assistant/materialTools.ts'

const guides = [
  ['form_t2_01_system_name', '表二 01 定级对象'], ['form_t2_index', '表二 本张序号'],
  ['form_t6_total', '表六 总张数'], ['form_t6_01_name', '表六 01 数据名称'],
  ['report_information_level', '报告等级'], ['form_t4_cloud_proof', '表四 云平台证明'],
  ['form_t4_bigdata_proof', '表四 大数据平台证明'],
].map(([fieldId, section]) => ({ fieldId, section, validatorRule: { type: 'text' } }))
const signal = new AbortController().signal
const file = new File([new Uint8Array([80, 75, 3, 4])], '表.docx')
const photo = 'data:image/png;base64,AAAA'
const values = {
  form_t2_01_system_name: '新系统', report_information_level: '第二级',
  form_t6_01_name: '本地类别', form_t4_cloud_proof: photo,
  form_t4_cloud_name: '云甲', form_t4_cloud_filing_number: '01234', form_t4_cloud_level: '第三级',
  form_t4_bigdata_name: '云乙', form_t1_08_name: '测试联系人',
}
const imported = {
  fieldValues: {
    form_t2_01_system_name: '旧系统', report_information_level: '第二级',
    form_t6_01_name: '类别一', form_t2_index: '1',
  },
  additionalDataSheets: [
    { form_t6_total: '3', form_t6_01_name: '类别二' },
    { form_t6_01_name: '类别三' },
  ],
  proofImages: { form_t4_cloud_proof: 'data:image/png;base64,BBBB' },
  warnings: ['请对照原件'],
}

test('原件按二进制导入，剔除自动张次与未变项，仅合并用户勾选字段和追加张', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push([url, init.body, init.headers.get('Content-Type'), init.signal])
    return Response.json(imported)
  })
  const result = await importMaterials(file, guides, values, signal)
  assert.deepEqual(calls, [['/api/operator/filing-assistant/import', file, 'application/octet-stream', signal]])
  assert.deepEqual(result.changes.map(change => change.fieldId),
    ['form_t2_01_system_name', 'form_t6_01_name', 'form_t4_cloud_proof'])
  assert.equal(result.changes[0].before, '新系统')
  assert.equal(result.changes[0].after, '旧系统')
  assert.deepEqual(result.warnings, ['请对照原件'])
  assert.deepEqual(materialSelection(result, [], [], guides, values),
    { delta: {}, additional: [], excluded: new Map() })
  assert.deepEqual(materialSelection(result, ['form_t2_01_system_name', 'form_t4_cloud_proof'], [1], guides, values), {
    excluded: new Map(),
    delta: { form_t2_01_system_name: '旧系统', form_t4_cloud_proof: 'data:image/png;base64,BBBB' },
    additional: [{ form_t6_01_name: '类别三' }],
  })
  assert.deepEqual(materialSelection(result, [], [1, 0], guides, values).additional, [
    { form_t6_01_name: '类别二' }, { form_t6_01_name: '类别三' },
  ])
  assert.equal(values.form_t2_01_system_name, '新系统')
})

test('空文件、格式和容量不符在请求前拦截，串表、异常图片和残缺结果不得合并', async t => {
  const responses = [
    { ...imported, additionalDataSheets: [{ form_t2_01_system_name: '跨表' }] },
    { ...imported, proofImages: { form_t4_cloud_proof: 'file:bad' } },
    { ...imported, warnings: null },
    { ...imported, fieldValues: { form_t4_cloud_proof: '冒充附件' } },
    { ...imported, fieldValues: { unknown: '未知字段' } },
  ]
  const mock = t.mock.method(globalThis, 'fetch', async () => Response.json(responses.shift()))
  for (const invalid of [new File([], '空.doc'), new File(['x'], '不支持.pdf'),
    new File([new Uint8Array(12 * 1024 * 1024 + 1)], '太大.zip')]) {
    await assert.rejects(importMaterials(invalid, guides, values, signal))
  }
  assert.equal(mock.mock.callCount(), 0)
  for (let i = 0; i < 5; i++) await assert.rejects(importMaterials(file, guides, values, signal))
  assert.equal(mock.mock.callCount(), 5)
})

test('证明识别仅提交本张图片及对应平台三项，对隐藏证明、旧文件名和缺项给出定位', async t => {
  const cloud = proofChecks(guides, values)[0]
  const missing = proofChecks(guides, values)[1]
  assert.equal(cloud.fieldId, 'form_t4_cloud_proof')
  assert.equal(missing.fieldId, 'form_t4_bigdata_proof')
  assert.equal(missing.image, '')
  assert.equal(proofChecks(guides, { ...values, form_t4_cloud_proof: '旧证明.png' })[0].image, '')
  const conditional = guides.map(item => item.fieldId === 'form_t4_cloud_proof'
    ? { ...item, showWhen: { fieldId: 'form_t4_cloud_used', option: '是' } } : item)
  assert.deepEqual(proofChecks(conditional, values).map(item => item.fieldId), ['form_t4_bigdata_proof'])
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push([url, JSON.parse(init.body), init.headers.has('X-Authorize-External-Processing')])
    return Response.json({ text: '云甲', warnings: ['未在识别文字中找到所填平台备案编号，请核实原件'] })
  })
  await assert.rejects(readProof(missing, signal))
  const result = await readProof(cloud, signal)
  assert.equal(result.text, '云甲')
  assert.equal(result.warnings[0].fieldId, 'form_t4_cloud_filing_number')
  assert.deepEqual(calls, [['/api/operator/filing-assistant/ocr', {
    fieldId: 'form_t4_cloud_proof', image: photo, platform: '云甲', number: '01234', level: '第三级',
  }, false]])
})

test('实际预览沿用当前对象导出包，保留追加表和证明，版式风险可回到具体栏位', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push([url, JSON.parse(init.body)])
    const messages = ['表二 01 定级对象 可能保留示例内容', '第 2 张表六 01 数据名称 文字较长', '请核实图片']
    return new Response('%PDF-1.7', { headers: {
      'Content-Type': 'application/pdf', 'X-Layout-Warnings': encodeURIComponent(JSON.stringify(messages)),
    } })
  })
  const pages = [
    { values, slot: 0, pending: {} }, { values: { form_t6_01_name: '类别二' }, slot: 2, pending: {} },
  ]
  const result = await previewMaterials('doc', pages, guides, signal)
  assert.equal(calls[0][0], '/api/operator/filing-assistant/preview?kind=doc')
  assert.equal(calls[0][1].proofImages.form_t4_cloud_proof, photo)
  assert.equal(calls[0][1].fieldValues.form_t4_cloud_proof, undefined)
  assert.deepEqual(calls[0][1].additionalDataSheets, [{ form_t6_01_name: '类别二' }])
  assert.equal(result.blob.type, 'application/pdf')
  assert.equal(result.warnings[0].fieldId, 'form_t2_01_system_name')
  assert.equal(result.warnings[1].fieldId, 'form_t6_01_name')
  assert.equal(result.warnings[1].sheetIndex, 1)
  assert.equal(result.warnings[2].fieldId, undefined)
})

test('版式提示同名父子栏取完整位置，异常张次不跳回错误栏位', async t => {
  const messages = ['表二 05 服务对象 · 其他说明 文字较长', '第 12 张表六 01 数据名称 文字较长']
  t.mock.method(globalThis, 'fetch', async () => new Response('%PDF-1.7', { headers: {
    'Content-Type': 'application/pdf', 'X-Layout-Warnings': encodeURIComponent(JSON.stringify(messages)),
  } }))
  const fields = [
    ...guides, { fieldId: 'form_t2_05_users', section: '表二 05 服务对象' },
    { fieldId: 'form_t2_05_users_other', section: '表二 05 服务对象 · 其他说明' },
  ]
  const result = await previewMaterials('docx', [{ slot: 0, values, pending: {} }], fields, signal)
  assert.equal(result.warnings[0].fieldId, 'form_t2_05_users_other')
  assert.equal(result.warnings[1].fieldId, undefined)
})

test('确认带入根据勾选后的条件排除不适用栏，其他项仍可保存，旧值不被清除', async t => {
  const choice = { type: 'select', options: ['是', '否'] }
  const fields = [
    ...guides,
    { fieldId: 'form_t2_09_is_subsystem', section: '是否为子系统', validatorRule: choice },
    { fieldId: 'form_t2_10_parent_name', section: '上级系统名称', validatorRule: { type: 'text' },
      showWhen: { fieldId: 'form_t2_09_is_subsystem', option: '是' } },
  ]
  const before = { form_t2_09_is_subsystem: '是', form_t2_10_parent_name: '保留原稿' }
  const fieldValues = {
    form_t2_09_is_subsystem: '否', form_t2_10_parent_name: '无', report_information_level: '第二级',
  }
  t.mock.method(globalThis, 'fetch', async () => Response.json({ fieldValues, warnings: [] }))
  const result = await importMaterials(file, fields, before, signal)
  const plan = materialSelection(result, Object.keys(fieldValues), [], fields, before)
  assert.deepEqual(plan.delta, { form_t2_09_is_subsystem: '否', report_information_level: '第二级' })
  assert.match(plan.excluded.get('form_t2_10_parent_name'), /是否为子系统.*是/)
  assert.equal(before.form_t2_10_parent_name, '保留原稿')
  const single = materialSelection(result, ['form_t2_10_parent_name'], [], fields, before)
  assert.deepEqual(single.delta, { form_t2_10_parent_name: '无' })
  assert.equal(single.excluded.size, 0)
})

test('逐项勾选不擅自带入上级，按多层条件启用证明，追加表六使用各自选项', async t => {
  const text = { type: 'text' }
  const fields = [
    { fieldId: 'form_t2_03_technology', section: '技术',
      validatorRule: { type: 'multi_select', options: ['移动互联', '云计算'] } },
    { fieldId: 'form_t4_cloud_used', section: '服务类型',
      validatorRule: { type: 'select', options: ['租户', '平台'] },
      showWhen: { fieldId: 'form_t2_03_technology', option: '云计算' } },
    { fieldId: 'form_t4_cloud_proof', section: '证明图片', validatorRule: text,
      showWhen: { fieldId: 'form_t4_cloud_used', option: '租户' } },
    { fieldId: 'form_t6_01_name', section: '数据名称', validatorRule: text },
    { fieldId: 'form_t6_09_source', section: '来源',
      validatorRule: { type: 'select', options: ['其他', '自采'] } },
    { fieldId: 'form_t6_09_source_other', section: '其他来源', validatorRule: text,
      showWhen: { fieldId: 'form_t6_09_source', option: '其他' } },
  ]
  const fieldValues = { form_t2_03_technology: '移动互联；云计算', form_t4_cloud_used: '租户' }
  const before = { form_t6_09_source: '其他' }
  const additionalDataSheets = [
    { form_t6_01_name: '甲', form_t6_09_source: '自采', form_t6_09_source_other: '不带入' },
    { form_t6_09_source_other: '无上级' },
    { form_t6_01_name: '乙', form_t6_09_source: '其他', form_t6_09_source_other: '保留' },
  ]
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    fieldValues, proofImages: { form_t4_cloud_proof: photo }, additionalDataSheets, warnings: [],
  }))
  const result = await importMaterials(file, fields, before, signal)
  const partial = materialSelection(result, ['form_t4_cloud_proof', 'form_t4_cloud_used'], [], fields, before)
  assert.deepEqual(partial.delta, {})
  assert.equal(partial.excluded.size, 2)
  const all = materialSelection(result, result.changes.map(c => c.fieldId), [2, 1, 0], fields, before)
  assert.deepEqual(all.delta, { ...fieldValues, form_t4_cloud_proof: photo })
  assert.deepEqual(all.additional, [
    { form_t6_01_name: '甲', form_t6_09_source: '自采' }, additionalDataSheets[2],
  ])
  assert.deepEqual(result.additional.map(item => item.index), [0, 2])
  assert.match(result.warnings.join('\n'), /第 2 张表六.*其他来源/)
  assert.match(result.warnings.join('\n'), /第 3 张表六.*其他来源/)
})
