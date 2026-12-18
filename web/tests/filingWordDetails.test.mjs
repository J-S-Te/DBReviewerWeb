import assert from 'node:assert/strict'
import test from 'node:test'
import { newBatch, newObject, numberedPages, packet, readBatch, saveBatch } from '../src/operator/assistant/batch.ts'
import { materialSources } from '../src/operator/assistant/composition.ts'
import { assistantRequest, draftKey } from '../src/operator/assistant/fields.ts'
import * as library from '../src/operator/assistant/library.ts'
import { importMaterials, materialSelection, previewMaterials, proofChecks } from '../src/operator/assistant/materialTools.ts'

const guides = [
  { fieldId: 'form_t2_07_links', section: '网络互联情况', validatorRule: {
    type: 'multi_select', codes: ['1', '2', '3', '9'],
    options: ['其他行业系统', '本行业其他单位系统', '本单位其他系统', '其他'],
  } },
  { fieldId: 'report_title_name', section: '定级报告名称', fact: 'object' },
  { fieldId: 'form_t2_index', section: '自动张次' },
  { fieldId: 'form_t4_cloud_proof', section: '证明图片' },
].map(g => ({ docType: g.fieldId.startsWith('report_') ? 'grading_report' : 'filing_form',
  validatorRule: { type: 'text' }, materialRole: 'source', ...g }))
const signal = new AbortController().signal
const file = new File(['DOCX'], '样本.docx')
const image = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII='
const row = { name: '子系统三', function: '流转登记' }
const wordDetails = {
  report_topology: image, report_subsystems: JSON.stringify([row]),
  form_t2_07_note_1: '（行业专网）', form_t2_07_note_3: '(本单位内网)',
}
const fieldValues = { form_t2_07_links: '1；本单位其他系统', report_title_name: '系统甲' }

test('Word 附加项单独勾选，互联备注取决于原件和勾选后实际选项，不占用正文栏或张次', async t => {
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    fieldValues: { ...fieldValues, form_t2_index: '5' }, warnings: [], wordDetails,
  }))
  const result = await importMaterials(file, guides, {}, signal)
  const ids = result.changes.map(item => item.fieldId)
  assert.equal(ids.length, 6)
  assert.match(result.changes.find(c => c.fieldId === 'report_subsystems').section, /子系统/)
  assert.ok(result.changes.find(c => c.fieldId === 'report_topology').image)
  const partial = materialSelection(result, ['form_t2_07_note_3', 'report_topology'], [], guides, {})
  assert.deepEqual(partial.delta, {})
  assert.deepEqual(partial.wordDetails, { report_topology: image })
  assert.match(partial.excluded.get('form_t2_07_note_3'), /本单位其他系统/)
  const all = materialSelection(result, ids, [], guides, {})
  assert.deepEqual(all.delta, fieldValues)
  assert.deepEqual(all.wordDetails, wordDetails)
})

test('换文件时未替换的同类旧附加项须明确取舍，另一份文档的附加项仍属于当前对象', async t => {
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    fieldValues: { report_title_name: '系统乙' }, warnings: [],
  }))
  const result = await importMaterials(file, guides, fieldValues, signal, wordDetails)
  const pending = materialSelection(result, ['report_title_name'], [], guides, fieldValues)
  assert.deepEqual(pending.reconsider?.sort(), ['report_subsystems', 'report_topology'])
  const keep = materialSelection(result, ['report_title_name'], [], guides, fieldValues, 'keep')
  assert.deepEqual(keep.wordDetails, wordDetails)
  const remove = materialSelection(result, ['report_title_name'], [], guides, fieldValues, 'remove')
  assert.deepEqual(remove.wordDetails, {
    form_t2_07_note_1: '（行业专网）', form_t2_07_note_3: '(本单位内网)',
  })
})

test('拒绝未知附加键、非法图片、超长备注、占位选框及异常子系统行', async t => {
  const items = [
    { receipt: '受理编号' }, { report_topology: 'https://example.invalid' },
    { report_topology: 'data:image/png;base64,' + 'AAAA'.repeat(350000) },
    { form_t2_07_note_1: '（' + '字'.repeat(201) + '）' }, { form_t2_07_note_3: '（□）' },
    { form_t2_07_note_3: '（嵌（套））' },
    ...[[{ name: '', function: '' }], [{ ...row, name: '甲'.repeat(5334) }],
      [{ ...row, extra: '编号' }], Array(99).fill(row),
      Array(10).fill({ name: '甲'.repeat(5000), function: '' })]
      .map(rows => ({ report_subsystems: JSON.stringify(rows) })),
  ]
  let index = 0
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    fieldValues, warnings: [], wordDetails: items[index++],
  }))
  for (const _ of items) await assert.rejects(importMaterials(file, guides, {}, signal))
})

test('额外材料按对象和版本恢复，图片复用，预检、模型、证明识别及分工均不带入', async t => {
  const files = new Map()
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: key => files.get(key) ?? null,
    setItem: (key, value) => files.set(key, value),
    removeItem: key => files.delete(key),
  } })
  const owner = draftKey('admin-a', 'company-a')
  const batch = newBatch()
  Object.assign(batch.objects[0], { values: { ...fieldValues }, wordDetails: { ...wordDetails } })
  assert.deepEqual(readBatch(saveBatch(batch), guides).objects[0].wordDetails, wordDetails)
  batch.objects.push(newObject())
  library.writeLocalDraft(owner, batch)
  library.checkpoint(owner, batch, '操作前')
  assert.equal([...files.values()].filter(value => value.includes(image)).length, 1)
  assert.deepEqual(library.readLocalDraft(owner, guides).objects[0].wordDetails, wordDetails)
  const restored = library.restoreBackup(owner, library.backup(owner, batch), guides)
  assert.deepEqual(restored.objects[0].wordDetails, wordDetails)
  assert.equal(restored.objects[1].wordDetails, undefined)
  library.clearLocalDraft(owner)
  const recovered = library.openVersion(owner, library.versions(owner)[0], guides)
  const pages = numberedPages(recovered, guides)
  const body = packet(pages, [], true)
  assert.deepEqual(body.wordDetails, wordDetails)
  assert.deepEqual(body.proofImages, {})
  assert.equal(packet(pages, [{ fieldId: 'form_t2_07_links' }], true).wordDetails.form_t2_07_note_1, undefined)
  const share = library.prepareShare(owner, 'admin-b', ['report_title_name'], pages[0].values, guides)
  const sent = [packet(pages), materialSources(guides, pages), proofChecks(guides, pages[0].values), share]
  assert.doesNotMatch(JSON.stringify(sent), /流转登记|行业专网|image\/png|report_topology/)
  recovered.selected = 1
  assert.equal(packet(numberedPages(recovered, guides), [], true).wordDetails, undefined)
  recovered.selected = 0
  recovered.objects[0].values.form_t2_07_links = '3'
  const changed = packet(numberedPages(recovered, guides), [], true).wordDetails
  assert.equal(changed.form_t2_07_note_1, undefined)
  assert.equal(changed.form_t2_07_note_3, '(本单位内网)')
  t.mock.method(globalThis, 'fetch', async (_, init) => {
    assert.deepEqual(JSON.parse(init.body).wordDetails, wordDetails)
    return new Response('pdf', { headers: { 'Content-Type': 'application/pdf' } })
  })
  await previewMaterials('report', pages, guides, signal)
})

test('预览和下载按完整 UTF-8 JSON 请求体限制 4 MiB，不发出过大请求', async t => {
  const mock = t.mock.method(globalThis, 'fetch', async () => Response.json({}))
  for (const action of ['export', 'preview']) {
    await assert.rejects(assistantRequest(action, { fieldValues: { value: '甲'.repeat(1400000) } }), /4 MiB/)
  }
  assert.equal(mock.mock.callCount(), 0)
})

test('原件编号保留前导零，版式仅在对应文档适用差异全部采用后可选，分文档独立判断', async t => {
  const details = {
    form_record_number: '001234567890', form_object_number: '00123',
    form_layout: 'YWJjZA==', report_layout: 'cmVwb3J0',
  }
  const fields = [...guides, { fieldId: 'form_t6_01_name', section: '数据名称', validatorRule: { type: 'text' } }]
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    fieldValues, warnings: [], wordDetails: details, additionalDataSheets: [{ form_t6_01_name: '记录乙' }],
  }))
  const result = await importMaterials(file, fields, {}, signal)
  const ids = result.changes.map(item => item.fieldId)
  const partial = materialSelection(result, Object.keys(details), [], fields, {})
  assert.equal(partial.wordDetails?.report_layout, undefined)
  assert.equal(partial.wordDetails?.form_layout, undefined)
  assert.ok(partial.excluded.has('report_layout'))
  const withoutSheet = materialSelection(result, ids, [], fields, {})
  assert.equal(withoutSheet.wordDetails.report_layout, details.report_layout)
  assert.equal(withoutSheet.wordDetails.form_layout, undefined)
  const noNumber = materialSelection(result, ids.filter(id => id !== 'form_object_number'), [0], fields, {})
  assert.equal(noNumber.wordDetails.form_layout, undefined)
  const all = materialSelection(result, ids, [0], fields, {})
  assert.deepEqual(all.wordDetails, details)
  const batch = newBatch()
  batch.objects[0].wordDetails = all.wordDetails
  batch.objects.push(newObject())
  const restored = readBatch(saveBatch(batch), fields)
  assert.deepEqual(packet(numberedPages(restored, fields), [], true).wordDetails, details)
  restored.selected = 1
  assert.equal(packet(numberedPages(restored, fields), [], true).wordDetails, undefined)
  assert.equal(packet(numberedPages(newBatch(), fields), [], true).wordDetails, undefined)
})

test('版式不接受图片地址、超限和非法编码，已有编号只收指定位数的数字字符串', async t => {
  const cases = [
    { report_layout: image }, { form_layout: 'a'.repeat(512 * 1024 + 4) },
    { report_layout: '<raw>' }, { form_record_number: '1234' }, { form_object_number: '12345a' },
    { form_object_number: 12345 },
  ]
  let index = 0
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    fieldValues, warnings: [], wordDetails: cases[index++],
  }))
  for (const _ of cases) await assert.rejects(importMaterials(file, guides, {}, signal))
})

test('表二第十栏不适用时仍可全选版式，重新启用对应下级时必须一并采用', async t => {
  const fields = [...guides,
    { fieldId: 'form_t2_09_is_subsystem', section: '是否为子系统',
      validatorRule: { type: 'select', options: ['是', '否'] } },
    { fieldId: 'form_t2_10_parent_name', section: '上级名称', validatorRule: { type: 'text' },
      showWhen: { fieldId: 'form_t2_09_is_subsystem', option: '是' } },
  ]
  const original = { form_t2_09_is_subsystem: '是' }
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    fieldValues: { form_t2_09_is_subsystem: '否', form_t2_10_parent_name: '无' },
    warnings: [], wordDetails: { form_layout: 'YXNkZg==' },
  }))
  const result = await importMaterials(file, fields, original, signal)
  const ids = result.changes.map(change => change.fieldId)
  const all = materialSelection(result, ids, [], fields, original)
  assert.deepEqual(all.delta, { form_t2_09_is_subsystem: '否' })
  assert.deepEqual(all.wordDetails, { form_layout: 'YXNkZg==' })
  assert.ok(all.excluded.has('form_t2_10_parent_name'))
  const single = materialSelection(result, ['form_layout'], [], fields, original)
  assert.ok(single.excluded.has('form_layout'))
})

test('更换对象名称时要求核实另一文档的旧图、编号和版式，避免交叉混用', async t => {
  const fields = [...guides, { fieldId: 'form_t2_01_system_name', section: '系统名称', fact: 'object',
    validatorRule: { type: 'text' } }]
  const previous = { report_topology: image, form_record_number: '001234567890', report_layout: 'YWJjZA==' }
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    fieldValues: { form_t2_01_system_name: '系统乙' }, warnings: [],
  }))
  const original = { ...fieldValues, form_t2_01_system_name: '系统甲' }
  const result = await importMaterials(file, fields, original, signal, previous)
  const pending = materialSelection(result, ['form_t2_01_system_name'], [], fields, original)
  assert.deepEqual(pending.reconsider.sort(), Object.keys(previous).sort())
})

test('版式快照在版本间共用，完整恢复后仍隔离本机账号，版式缺失拒绝静默降级', () => {
  const files = new Map()
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: key => files.get(key) ?? null,
    setItem: (key, value) => files.set(key, value),
    removeItem: key => files.delete(key),
  } })
  const details = { report_layout: 'YWJjZA==', form_layout: 'dGVzdA==', form_record_number: '123456789012' }
  const batch = newBatch()
  batch.objects[0].wordDetails = details
  const owner = draftKey('admin-x', 'org-1')
  library.writeLocalDraft(owner, batch)
  library.checkpoint(owner, batch, '版本')
  assert.equal([...files.values()].filter(value => value.includes(details.form_layout)).length, 1)
  assert.deepEqual(library.readLocalDraft(owner, guides).objects[0].wordDetails, details)
  assert.deepEqual(library.restoreBackup(owner, library.backup(owner, batch), guides).objects[0].wordDetails, details)
  const version = library.versions(owner)[0]
  assert.throws(() => library.openVersion(draftKey('admin-y', 'org-1'), version, guides))
  library.clearLocalDraft(owner)
  assert.deepEqual(library.openVersion(owner, version, guides).objects[0].wordDetails, details)
  for (const [key, value] of files) if (value === details.form_layout) files.delete(key)
  assert.throws(() => library.openVersion(owner, version, guides), /版式/)
})

test('未勾选原件和版式不进入备份，已保留的原件版式及编号也不进离线分工包', async t => {
  const owner = draftKey('admin-x', 'org-1')
  const fields = [...guides, { fieldId: 'report_r03_business', section: '业务',
    validatorRule: { type: 'text' }, materialRole: 'source' }]
  const snapshot = 'UHJpdmF0ZU9yaWdpbmFs'
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    fieldValues: { report_title_name: '原名', report_r03_business: '未授权原件正文' },
    warnings: [], wordDetails: { report_layout: snapshot, report_topology: image },
  }))
  const result = await importMaterials(file, fields, {}, signal)
  const partial = materialSelection(result, ['report_title_name', 'report_layout'], [], fields, {})
  const batch = newBatch()
  Object.assign(batch.objects[0], { values: partial.delta, wordDetails: partial.wordDetails })
  const backup = library.backup(owner, batch)
  assert.doesNotMatch(backup, /未授权原件正文|UHJpdmF0ZU9yaWdpbmFs|report_topology|report_layout/u)
  const whole = materialSelection(result, result.changes.map(c => c.fieldId), [], fields, {})
  Object.assign(batch.objects[0], { values: whole.delta, wordDetails: whole.wordDetails })
  const pages = numberedPages(batch, fields)
  const share = library.prepareShare(owner, 'admin-y', ['report_title_name'], pages[0].values, fields)
  assert.deepEqual(JSON.parse(share).values, { report_title_name: '原名' })
  assert.doesNotMatch(share, /未授权原件正文|UHJpdmF0ZU9yaWdpbmFs|report_topology|report_layout/u)
  assert.doesNotMatch(JSON.stringify([packet(pages), materialSources(fields, pages)]), /UHJpdmF0ZU9yaWdpbmFs/)
})

test('空白预留对象不改印刷张次，多对象批次恢复自动张次，原件编号和报告版式保留', () => {
  const batch = newBatch()
  const details = { form_record_number: '012345678901', form_layout: 'YWJjZA==', report_layout: 'YWJj' }
  batch.objects[0].values = { ...fieldValues }
  batch.objects[0].wordDetails = details
  batch.objects.push(newObject())
  assert.deepEqual(packet(numberedPages(batch, guides), [], true).wordDetails, details)
  batch.objects[1].values.report_title_name = '独立对象'
  const body = packet(numberedPages(batch, guides), [], true)
  assert.equal(body.fieldValues.form_t2_total, '2')
  assert.deepEqual(body.wordDetails, { form_record_number: '012345678901', report_layout: 'YWJj' })
  assert.equal(batch.objects[0].wordDetails.form_layout, 'YWJjZA==')
})
