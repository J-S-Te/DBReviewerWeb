import assert from 'node:assert/strict'
import test from 'node:test'
import { newBatch, numberedPages } from '../src/operator/assistant/batch.ts'
import { collectAlerts, matchTopics, parseTopics, repairOptions } from '../src/operator/assistant/proactive.ts'

const release = '10000000-0000-4000-8000-000000000007'
const topic = { key: 'kw2-object', revision: 2, title: '名称核对', question: '对象名称怎么核对',
  fields: ['form_t2_01_system_name'] }
const raw = { knowledgeReleaseId: release, catalogVersion: 'v1', items: [topic] }
const guides = [
  { fieldId: 'form_t2_01_system_name', fact: 'object' },
  { fieldId: 'report_title_name', fact: 'object' },
  { fieldId: 'report_summary_name', fact: 'object' },
  { fieldId: 'form_t1_01_unit_name', fact: 'unit' },
  { fieldId: 'report_sign_unit', fact: 'unit' },
  { fieldId: 'form_t3_03_level', fact: 'level', validatorRule: { options: ['第二级','第三级'] } },
  { fieldId: 'report_conclusion_level', fact: 'level' },
  { fieldId: 'form_t5_01_provided', validatorRule: { options: ['有','无'] },
    showWhen: { fieldId: 'form_t3_03_level', option: '第三级' } },
  { fieldId: 'form_t5_01_filename', showWhen: { fieldId: 'form_t5_01_provided', option: '有', required: true } },
  { fieldId: 'form_t6_07_records' },
].map(item => ({ validatorRule: { type: 'text' }, section: item.fieldId, ...item }))
const index = new Map(guides.map(item => [item.fieldId,item]))
const values = { form_t2_01_system_name: '系统甲', report_title_name: '系统乙',
  form_t3_03_level: '第三级', form_t5_01_provided: '有' }
const alert = { fieldId: 'form_t2_01_system_name', relatedFieldIds: ['report_title_name'],
  code: 'conflict', message: '名称不一致' }

test('目录按发布号与资源版本校验，不接受混入原文、重复主题或异版', () => {
  assert.equal(parseTopics(raw, 'v1').items[0].key, 'kw2-object')
  for (const input of [{ ...raw, knowledgeReleaseId: null }, { ...raw, catalogVersion: 'v2' },
    { ...raw, items: [topic,topic] }, { ...raw, items: [{ ...topic, quote: '超出索引范围' }] }]) {
    assert.throws(() => parseTopics(input, 'v1'))
  }
})

test('只使用当前可见目录，填报选项决定推荐次序，空目录不回退旧依据', () => {
  const cloud = { ...topic, key: 'kw2-cloud', fields: ['form_t2_03_technology'] }
  const mobile = { ...topic, key: 'kw2-mobile', fields: ['form_t2_03_technology'] }
  const fields = ['form_t2_03_technology']
  assert.equal(matchTopics([cloud, mobile], fields, { form_t2_03_technology: '移动互联技术' })[0].key, 'kw2-mobile')
  assert.equal(matchTopics([topic], ['report_summary_name'], values)[0].key, 'kw2-object')
  assert.deepEqual(matchTopics([], fields, values), [])
})

test('同一矛盾保留一次，只有适用材料提示缺失，确认有附件不等同已上传', () => {
  const batch = newBatch()
  Object.assign(batch.objects[0].values, values)
  const missing = { fieldId: 'form_t5_01_filename', code: 'missing', message: '补充文件名' }
  /**
   * 用途 从当前草稿重新派生自查结果。
   * 参数 无。
   * 返回值 排除不适用字段并去重的提示列表。
   */
  const get = () => collectAlerts([alert, alert, missing], numberedPages(batch,guides),index)
  assert.equal(get().filter(item => item.code === 'conflict').length, 1)
  assert.equal(get().filter(item => item.fieldId === missing.fieldId).length, 1)
  batch.objects[0].values.form_t3_03_level = '第二级'
  assert.ok(!get().some(item => item.fieldId === missing.fieldId))
})

test('同一张表六标识按实际槽位定位，不跨空表或其他对象复用', () => {
  const batch = newBatch()
  batch.objects[0].sheets.push({ values: { form_t6_07_records: '1' }, pending: {} })
  const pages = numberedPages(batch, guides)
  const issues = collectAlerts([{ fieldId: 'form_t6_07_records', code: 'format', message: '单位错误' }], pages,index)
  assert.equal(issues[0].slot, 1)
})

test('候选来自同一对象且完整预览所有变动栏，禁止代定级和跨对象改单位', () => {
  const [first,second] = repairOptions(alert, values, index, 1)
  assert.equal(first.value,'系统甲')
  assert.equal(second.value,'系统乙')
  assert.deepEqual(first.changes.map(x=>[x.fieldId,x.before]),[['report_title_name','系统乙'],['report_summary_name','']])
  assert.equal(values.report_title_name,'系统乙')
  const grade = { ...alert, fieldId:'form_t3_03_level', relatedFieldIds:['report_conclusion_level'] }
  assert.deepEqual(repairOptions(grade,values,index,1),[])
  const unit = { ...alert, fieldId:'form_t1_01_unit_name', relatedFieldIds:['report_sign_unit'] }
  assert.deepEqual(repairOptions(unit,{ form_t1_01_unit_name:'甲', report_sign_unit:'乙' },index,2),[])
})

test('技术选框代码和展示名优先级相同，纯容量统计不推荐条数换算', () => {
  const technical = new Map([
    ['form_t2_03_technology', { validatorRule: { options: ['云计算技术', '移动互联技术'], codes: ['1','2'] } }],
    ['form_t6_07_units', { validatorRule: { options: ['容量','个人信息条数'], codes: ['1','2'] } }],
  ])
  const cloud = { ...topic, key: 'kw2-cloud', fields: ['form_t2_03_technology'] }
  const mobile = { ...topic, key: 'kw2-mobile', fields: ['form_t2_03_technology'] }
  const records = { ...topic, key: 'records-unit', fields: ['form_t6_07_records'] }
  assert.equal(matchTopics([cloud,mobile], ['form_t2_03_technology'],
    { form_t2_03_technology: '2' }, technical)[0].key, 'kw2-mobile')
  assert.deepEqual(matchTopics([records], ['form_t6_07_units'], { form_t6_07_units:'1' },technical),[])
})

test('冻结位置、非适用材料和错误来源不提供自动采纳方案', () => {
  assert.deepEqual(matchTopics([{...topic,fields:['form_t3_09_status']}],['form_t3_09_status'],{}),[])
  const status = { ...values, form_t2_01_system_name: '甲' }
  const resource = new Map(index)
  resource.set('form_t2_01_system_name', { ...index.get('form_t2_01_system_name'), validatorRule:{ type:'text',min_length:2 } })
  assert.ok(!repairOptions(alert,status,resource,1).some(item => item.value==='甲'))
})

test('不设输入框的原件说明从封面及相邻对象栏查阅，不引导填写受理方栏目', () => {
  const cover = ['cover-number', 'form-basis', 'form-copies', 'form-integrity', 'receiver']
  const items = [...cover, 'object-number'].map(key => ({ ...topic, fields: [], key }))
  const matched = matchTopics(items, ['form_cover_unit_name','form_cover_date'], {})
  assert.deepEqual(new Set(matched.map(t => t.key)), new Set(cover))
  assert.deepEqual(matchTopics(items, ['form_t2_01_system_name'], {}).map(t => t.key), ['object-number'])
})

test('旧草稿云角色代码与名称同义，未采用云技术或仅为服务商时不提示客户证明', () => {
  const id = 'form_t4_cloud_role'
  const usage = 'form_t4_cloud_used'
  const technical = new Map([
    [id, { validatorRule: { options: ['云服务商', '云服务客户'], codes: ['1', '2'] } }],
    [usage, { validatorRule: { options: ['是','否'], codes: ['1', '2'] } }],
  ])
  const items = ['kw2-cloud', 'kw2-tenant'].map(key => ({ ...topic, key, fields: [id,usage] }))
  for (const value of ['云服务客户','2']) {
    assert.equal(matchTopics(items, [id], { [id]: value }, technical)[0].key, 'kw2-tenant')
  }
  for (const values of [{ [id]: '1' }, { [id]: '2', [usage]: '2' }]) {
    assert.deepEqual(matchTopics(items, [usage], values, technical).map(t => t.key), ['kw2-cloud'])
  }
})

test('表四总张数由系统生成，从可操作的对象类型栏查阅分表说明', () => {
  const scope = { ...topic, key: 'form-scope', fields: ['form_t4_total'] }
  assert.deepEqual(matchTopics([scope], ['form_t2_03_type'], {}), [scope])
})
