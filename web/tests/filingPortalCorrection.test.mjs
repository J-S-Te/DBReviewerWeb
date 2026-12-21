import test from 'node:test'
import assert from 'node:assert/strict'
import { newBatch, newObject, saveBatch } from '../src/operator/assistant/batch.ts'
import {
  correctionPlan, correctionRows, correctionSummary, portalState,
} from '../src/operator/assistant/portalTasks.ts'

const guides = [
  ['form_t1_01_unit_name', '表一 01 单位名称'],
  ['form_t2_05_users', '表二 05 服务对象'],
  ['form_t2_04_business_description', '表二 04 业务描述'],
  ['report_information_damage', '报告 二（一）3 对客体的侵害程度'],
  ['form_t3_01_level', '表三 01 业务信息安全保护等级'],
  ['report_information_matrix', '报告 表一 业务信息保护等级矩阵标记'],
  ['report_service_damage', '报告 二（二）3 对客体的侵害程度'],
  ['form_t3_02_level', '表三 02 系统服务安全保护等级'],
  ['report_service_matrix', '报告 表二 系统服务保护等级矩阵标记'],
  ['form_t4_cloud_proof', '表四 云服务客户 03 平台备案证明附件'],
  ['form_t6_01_name', '表六 01 数据名称'],
].map(([fieldId, section]) => ({ fieldId, section, howToFill: '依据当前材料填写' }))
const opinion = '定级报告中业务信息受到破坏时的侵害程度分析不充分，请补充具体业务影响，并核对表三与定级报告的对应关系。'

test('业务影响意见拆为影响、后果、表三和矩阵四项，保留原文且不串到系统服务', () => {
  const plan = correctionPlan(opinion, guides, {})
  assert.equal(plan.original, opinion)
  assert.deepEqual(plan.tasks.map(task => task.fieldId), [
    'report_information_damage', 'report_information_damage',
    'form_t3_01_level', 'report_information_matrix',
  ])
  assert.match(plan.tasks[0].title, /影响/)
  assert.match(plan.tasks[1].title, /后果/)
  const second = correctionPlan('系统服务损害程度分析不足，请复核表三。', guides, {})
  assert.deepEqual(second.tasks.map(task => task.fieldId), [
    'report_service_damage', 'report_service_damage', 'form_t3_02_level', 'report_service_matrix',
  ])
})

test('分条拆解、原文定位和未知意见均保留，无效模板不能跳入不存在的栏位', () => {
  const plan = correctionPlan('1、表二服务对象不清；2、补充业务描述。\n3、请线下带原件。', guides, {})
  assert.deepEqual(plan.tasks.map(task => task.fieldId), [
    'form_t2_05_users', 'form_t2_04_business_description', '',
  ])
  assert.match(plan.tasks[2].quote, /线下/)
  assert.equal(correctionRows(plan, {}, guides)[2].done, false)
  plan.tasks[2].fieldId = 'form_t1_01_unit_name'
  assert.equal(correctionRows(plan, {}, guides)[2].section, '表一 01 单位名称')
  assert.deepEqual(correctionPlan('核对表三与业务信息等级', [], {}).tasks.map(t => t.fieldId), [''])
  assert.equal(correctionPlan('   ；\n ', guides, {}).tasks.length, 0)
})

test('原文与补正差异以建单时为准，确认后再次编辑须复核，导出说明不含证明图或原值', () => {
  const values = { form_t2_05_users: '旧对象', form_t4_cloud_proof: 'data:image/png;base64,AAAA' }
  const plan = correctionPlan('核对服务对象；补交云平台备案证明', guides, values)
  values.form_t2_05_users = '新对象'
  let rows = correctionRows(plan, values, guides)
  assert.equal(rows[0].before, '旧对象')
  assert.equal(rows[0].after, '新对象')
  assert.equal(rows[0].done, false)
  assert.equal(rows[1].fieldId, 'form_t4_cloud_proof')
  assert.doesNotMatch(rows[1].before, /base64/)
  plan.tasks[0].confirmed = rows[0].snapshot
  rows = correctionRows(plan, values, guides)
  assert.equal(rows[0].done, true)
  assert.match(correctionSummary(rows), /服务对象.*已核对/)
  assert.doesNotMatch(correctionSummary(rows), /旧对象|新对象|data:image/)
  values.form_t2_05_users = '再次修改'
  assert.equal(correctionRows(plan, values, guides)[0].done, false)
  values.form_t4_cloud_proof = 'data:image/png;base64,BBBB'
  assert.equal(correctionRows(plan, values, guides)[1].changed, true)
})

test('关闭重开取回本页进度，切换账号、单位、对象、删除重建均隔离，不写入草稿', () => {
  const batch = newBatch()
  const state = portalState('甲单位账号1', batch)
  state.text = '私密意见'
  assert.equal(portalState('甲单位账号1', batch).text, '私密意见')
  assert.equal(portalState('甲单位账号2', batch).text, '')
  assert.equal(portalState('乙单位账号1', batch).text, '')
  batch.objects.push(newObject())
  batch.selected = 1
  assert.equal(portalState('甲单位账号1', batch).text, '')
  batch.objects.splice(0, 1)
  batch.selected = 0
  assert.equal(portalState('甲单位账号1', batch).text, '')
  assert.doesNotMatch(saveBatch(batch), /私密意见/)
})

test('连续编号的一行多条意见能拆开，报告章节和表三客体可直接定位', () => {
  const guidesWithImpact = [
    ...guides,
    { fieldId: 'form_t3_01_impact', section: '表三 01 业务信息 · 损害客体及损害程度' },
    { fieldId: 'report_information_subject', section: '报告 二（一）2 业务信息受损所侵害的客体' },
  ]
  const plan = correctionPlan('1、补充服务对象2、报告二（一）2侵害客体需与表三01核实',
    guidesWithImpact, {})
  assert.ok(plan.tasks.some(task => task.fieldId === 'form_t3_01_impact'))
  assert.ok(plan.tasks.some(task => task.fieldId === 'report_information_subject'))
  assert.doesNotMatch(plan.tasks.find(t => t.fieldId === 'form_t2_05_users').quote, /表三/)
  assert.equal(correctionPlan('请补充报告二（一）3', guides, {}).tasks[0].fieldId,
    'report_information_damage')
})

test('已确认后更改所依据的上下文，原任务重新变成待核对', () => {
  const fields = guides.map(guide => ({ ...guide, contextFields: ['report_service_damage'] }))
  const values = { form_t2_05_users: '内部人员', report_service_damage: '原内容' }
  const plan = correctionPlan('请核对服务对象', fields, values)
  plan.tasks[0].confirmed = correctionRows(plan, values, fields)[0].snapshot
  values.report_service_damage = '变化内容'
  assert.equal(correctionRows(plan, values, fields)[0].done, false)
})

test('办理链接仅在同一批次的一个对象自动载入，用户切换对象后不自动套用', () => {
  const batch = newBatch()
  batch.objects.push(newObject())
  portalState('单位账号', batch).links.add('退回单号')
  batch.selected = 1
  assert.equal(portalState('单位账号', batch).links.has('退回单号'), true)
  assert.equal(portalState('另一账号', batch).links.has('退回单号'), false)
  assert.equal(portalState('单位账号', newBatch()).links.has('退回单号'), false)
})
