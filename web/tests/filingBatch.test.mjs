import test from 'node:test'
import assert from 'node:assert/strict'
import {
  newBatch, newObject, newPage, readBatch, saveBatch, numberedPages, packet, batchPart,
} from '../src/operator/assistant/batch.ts'
import { checkedReport, recordCheck, refreshCheckState } from '../src/operator/assistant/fields.ts'

import { addressID, addressLine, groupCells, splitAddress } from '../src/operator/assistant/cells.ts'

const ids = ['form_cover_date', 'form_t1_14_total', 'form_t2_index', 'form_t2_total',
  'form_t2_01_system_name', 'form_t2_03_technology', 'form_t3_03_level', 'form_t4_cloud_used',
  'form_t5_01_provided', 'form_t6_01_name', 'form_t6_02_grade', 'report_r03_business']
const guides = ids.map(fieldId => ({ fieldId, validatorRule: { type: 'text' } }))

test('旧草稿忽略手填张次，空白对象不占编号，台账与单张表六保留', () => {
  const draft = readBatch(JSON.stringify({
    form_t1_14_total: '9', form_t2_index: '8', form_t2_total: '12',
    form_t2_01_system_name: '甲', form_t6_01_name: '预约', _pendingChecks: ['report_r03_business'],
  }), guides)
  draft.objects.push(newObject())
  const [page] = numberedPages(draft, guides)
  assert.equal(page.values.form_t1_14_total, '9')
  assert.equal(page.values.form_t2_index, '1')
  assert.equal(page.values.form_t2_total, '1')
  assert.equal(page.values.form_t3_total, '1')
  assert.equal(page.values.form_t6_index, '1')
  assert.ok(page.pending.report_r03_business)
  assert.equal(page.values.form_t5_total, undefined)
  draft.selected = 1
  assert.equal(numberedPages(draft, guides)[0].values.form_t2_index, undefined)
  assert.deepEqual(batchPart(draft, 'form_cover_date'), draft.shared)
})

test('表四、五按适用对象连续编号，删除对象后重新计算，不混入其他对象材料', () => {
  const draft = newBatch()
  draft.shared.values.form_cover_date = '2026-10-20'
  draft.objects.push(newObject(), newObject())
  draft.objects[0].values = { form_t2_01_system_name: '甲', form_t3_03_level: '第二级', form_t4_cloud_used: '否' }
  draft.objects[1].values = { form_t2_01_system_name: '乙', form_t3_03_level: '第三级', form_t2_03_technology: '云计算技术' }
  draft.objects[2].values = { form_t2_01_system_name: '丙', form_t3_03_level: '第四级', form_t4_cloud_used: '是' }
  draft.selected = 1
  let { fieldValues: v } = packet(numberedPages(draft, guides))
  assert.equal(v.form_cover_date, '2026-10-20')
  assert.equal(v.form_t2_index, '2')
  assert.equal(v.form_t2_total, '3')
  assert.equal(v.form_t3_index, '2')
  assert.equal(v.form_t4_index, '1')
  assert.equal(v.form_t4_total, '2')
  assert.equal(v.form_t5_index, '1')
  assert.equal(v.form_t5_total, '2')
  assert.doesNotMatch(JSON.stringify(v), /甲|丙/)
  draft.objects.splice(1, 1)
  v = packet(numberedPages(draft, guides)).fieldValues
  assert.equal(v.form_t2_index, '2')
  assert.equal(v.form_t2_total, '2')
  assert.equal(v.form_t4_total, '1')
  assert.equal(v.form_t5_total, '1')
})

test('表六分对象保存，空白不计数，当前对象所有数据类别一并预检与导出', () => {
  const draft = newBatch()
  draft.objects[0].sheets[0].values.form_t6_01_name = '甲记录'
  draft.objects.push(newObject())
  draft.selected = 1
  const obj = draft.objects[1]
  obj.values.form_t2_01_system_name = '乙'
  obj.sheets.push(newPage(), newPage())
  obj.sheets[0].values.form_t6_01_name = '乙签到'
  obj.sheets[2].values.form_t6_01_name = '乙预约'
  obj.sheets[2].values.form_t6_02_grade = '非法'
  obj.sheets[2].pending.form_t6_01_name = { edited: true, message: '反馈原文' }
  obj.current = 2
  const saved = saveBatch(draft)
  assert.doesNotMatch(saved, /反馈原文|form_t6_index/)
  const restored = readBatch(saved, guides)
  assert.equal(restored.selected, 1)
  assert.equal(restored.objects[1].current, 2)
  const pages = numberedPages(restored, guides)
  assert.equal(pages.length, 2)
  assert.equal(pages[1].slot, 2)
  assert.ok(pages[1].pending.form_t6_01_name.edited)
  const body = packet(pages, [{ fieldId: 'form_t6_02_grade', sheetIndex: 1 }])
  assert.equal(body.fieldValues.form_t6_index, '2')
  assert.equal(body.fieldValues.form_t6_total, '3')
  assert.deepEqual(body.additionalDataSheets, [{ form_t6_01_name: '乙预约', form_t6_index: '3', form_t6_total: '3' }])
  assert.doesNotMatch(JSON.stringify(body), /甲记录|_pendingChecks|_recheckFields|非法/)
  assert.equal(pages[1].values.form_t6_02_grade, '非法')
  const index = new Map(guides.map(g => [g.fieldId, g]))
  const report = { checkedCount: guides.length + 2, issues: [
    { sheetIndex: 1, fieldId: 'form_t6_02_grade', code: 'format', message: '校验失败' },
  ] }
  const result = checkedReport(report, index, {}, pages.slice(1).map(p => p.pending))
  assert.equal(result.issues[0].sheetIndex, 1)
  assert.equal(result.issues[0].code, 'ai')
  assert.throws(() => checkedReport(report, index))
  assert.throws(() => checkedReport({ ...report, issues: [{ ...report.issues[0], sheetIndex: 2 }] }, index, {}, [{}]))
})

test('模板同格只显示一栏，独立选项与旧指引不误合并', () => {
  const grouped = [addressID, 'form_t1_03_city', 'form_t1_03_county', 'form_t1_03_address']
    .map(fieldId => ({ fieldId, section: '表一 03 单位地址 · 省级', cellId: addressID }))
  const all = [...grouped, { fieldId: 'form_t1_04_postcode', section: '表一 04 邮编' }]
  const index = new Map(all.map(g => [g.fieldId, g]))
  const cells = groupCells(all, index)
  assert.equal(cells.length, 2)
  assert.equal(cells[0].label, '表一 03 单位地址')
  assert.equal(cells[0].items.length, 4)
  assert.equal(cells[1].combined, false)
  assert.equal(groupCells(all.map(({cellId, ...g}) => g), index).length, 5)
})

test('整栏地址按四空回填，直辖市留空地市，斜杠可表示明确边界', () => {
  const address = { [addressID]: '浙江', form_t1_03_city: '杭州',
    form_t1_03_county: '西湖', form_t1_03_address: '示例路18号2幢' }
  assert.deepEqual(splitAddress('浙江省杭州市西湖区示例路18号2幢'), address)
  assert.deepEqual(splitAddress(addressLine(address)), address)
  assert.deepEqual(splitAddress('浙江 / 杭州 / 西湖 / 示例路18号2幢'), address)
  assert.deepEqual(splitAddress('北京市海淀区示例路3号'), {
    [addressID]: '北京', form_t1_03_city: '', form_t1_03_county: '海淀', form_t1_03_address: '示例路3号',
  })
  assert.equal(addressLine({}), '')
  assert.equal(splitAddress('浙江省杭州市西湖区'), undefined)
  assert.equal(splitAddress('未知路1号'), undefined)
  assert.equal(splitAddress('浙江省杭州市西湖区示例路18/1号').form_t1_03_address, '示例路18/1号')
})

test('报告关联第二张表六时按实际张定位，其他张的编辑不修改该报告提示', () => {
  const batch = newBatch()
  const subject = batch.objects[0]
  const first = subject.sheets[0]
  const second = newPage()
  subject.sheets.push(second)
  const source = 'form_t6_01_name'
  const target = 'report_r04_data'
  first.values[source] = '甲'
  second.values[source] = '乙'
  subject.values[target] = '数据说明'
  recordCheck(subject.pending, 'check', {
    fieldId: target, pass: false, missingElements: ['核实来源'], suggestionText: '', basisNote: '校验依据',
  }, [source], { ...subject.values, ...second.values }, second.values)
  const index = new Map([source, target].map(id => [id, {fieldId: id}]))
  const pages = numberedPages(batch, guides)
  const result = checkedReport({ checkedCount: 3, issues: [] }, index, pages[0].pending, [pages[1].pending])
  assert.equal(result.issues.length, 1)
  assert.equal(result.issues[0].sheetIndex, 1)
  assert.deepEqual(result.issues[0].relatedFieldIds, [source])
  first.values[source] = '无关修改'
  refreshCheckState(subject.pending, source, { ...subject.values, ...first.values })
  assert.equal(subject.pending[target].edited, false)
  second.values[source] = '已修改'
  refreshCheckState(subject.pending, source, { ...subject.values, ...second.values })
  assert.equal(subject.pending[target].edited, true)
  subject.sheets.pop()
  const retained = numberedPages(batch, guides)[0].pending[target]
  assert.equal(retained.edited, true)
  assert.deepEqual(retained.sources, [])
  assert.doesNotMatch(saveBatch(batch), /核实来源|已修改|sourceSheet/)
})

test('改选后仅过滤本次提交，跨对象、表六、旧风险与原草稿可恢复', () => {
  const set = [
    { fieldId: 'form_t3_03_level', validatorRule: { type: 'select', options: ['第二级', '第三级', '第四级', '第五级'] } },
    { fieldId: 'report_conclusion_level', validatorRule: { type: 'enum', options: ['第二级', '第三级', '第四级', '第五级'] } },
    { fieldId: 'form_t5_01_provided', validatorRule: { type: 'select', options: ['有','无'] },
      showWhen: { fieldId: 'form_t3_03_level', option: '第三级', alternatives: ['第四级', '第五级'], fallback: ['report_conclusion_level'] } },
    { fieldId: 'form_t5_01_filename', showWhen: { fieldId: 'form_t5_01_provided', option: '有' } },
    { fieldId: 'form_t6_07_units', validatorRule: { type: 'multi_select', options: ['容量','条数'] } },
    { fieldId: 'form_t6_07_gb', showWhen: { fieldId: 'form_t6_07_units', option: '容量' } },
    { fieldId: 'form_t2_03_type', validatorRule: { type: 'multi_select', options: ['信息系统', '数据资源'] } },
    { fieldId: 'form_t2_03_technology', showWhen: { fieldId: 'form_t2_03_type', option: '信息系统' } },
  ]
  const draft = newBatch()
  draft.objects.push(newObject())
  const original = draft.objects[0]
  original.values = {
    form_t3_03_level: '第二级', report_conclusion_level: '第四级', form_t5_01_provided: '有',
    form_t5_01_filename: '保留在草稿.pdf', form_t2_03_type: '数据资源', form_t2_03_technology: '移动互联技术',
  }
  original.pending.form_t5_01_filename = { message: '待复查', edited: true }
  original.sheets[0].values = { form_t6_07_gb: '旧值' }
  original.sheets.push(newPage(), newPage())
  original.sheets[1].values = { form_t6_07_units: '容量', form_t6_07_gb: '6' }
  original.sheets[2].values = { form_t6_07_units: '条数', form_t6_07_gb: '旧容量' }
  const restored = readBatch(saveBatch(draft), set)
  const pages = numberedPages(restored, set)
  assert.equal(pages[0].slot, 1)
  assert.deepEqual(pages[0].pending, {})
  assert.doesNotMatch(JSON.stringify(packet(pages)), /旧|草稿|form_t5_|form_t4_|移动互联技术/)
  assert.equal(pages[0].values.form_t6_total, '2')
  assert.equal(pages[0].values.form_t6_07_gb, '6')
  const v = restored.objects[0].values
  for (const level of ['', '第三级', '第四级', '第五级']) {
    v.form_t3_03_level = level
    const [active] = numberedPages(restored, set)
    assert.equal(active.values.form_t5_01_filename, '保留在草稿.pdf')
    assert.equal(active.values.form_t5_index, '1')
    assert.equal(active.pending.form_t5_01_filename.edited, true)
  }
  v.form_t3_03_level = '第二级；第三级'
  assert.equal(numberedPages(restored, set)[0].values.form_t5_01_provided, undefined)
  assert.equal(restored.objects[0].sheets[2].values.form_t6_07_gb, '旧容量')
})

test('证明图片仅在导出时按栏提交，旧文件名不作为附件，预检不含图片', () => {
  const batch = newBatch()
  const cloud = 'form_t4_cloud_proof'
  const big = 'form_t4_bigdata_proof'
  batch.objects[0].values = {
    [cloud]: 'data:image/png;base64,aW1n', [big]: '旧版平台证明.pdf', form_t4_cloud_used: '是',
  }
  const list = [
    { fieldId: 'form_t4_cloud_used', validatorRule: { type: 'select', options: ['是','否'] } },
    { fieldId: cloud, showWhen: { fieldId: 'form_t4_cloud_used', option: '是' } },
    { fieldId: big },
  ]
  const restored = readBatch(saveBatch(batch), list)
  const pages = numberedPages(restored, list)
  assert.doesNotMatch(JSON.stringify(packet(pages)), /base64|pdf/)
  const download = packet(pages, [], true)
  assert.equal(download.formFormat, 'doc+docx')
  assert.deepEqual(download.proofImages, { [cloud]: 'data:image/png;base64,aW1n' })
  assert.doesNotMatch(JSON.stringify(download.fieldValues), /base64|pdf/)
  restored.objects[0].values.form_t4_cloud_used = '否'
  assert.doesNotMatch(JSON.stringify(packet(numberedPages(restored, list), [], true)), /base64/)
})
