import test from 'node:test'
import assert from 'node:assert/strict'
import { collectAlerts } from '../src/operator/assistant/proactive.ts'

const title = 'report_title_name'
const name = 'form_t2_01_system_name'
const sheet = 'form_t6_01_name'
const other = 'report_summary_name'
const guides = new Map([title, name, sheet, other].map(fieldId => [fieldId, {
  fieldId, section:fieldId, validatorRule:{type:'text'}, fact:fieldId===sheet ? undefined : 'object',
}]))
const first = {slot:0,values:{[name]:'甲',[title]:'乙',[other]:'甲'},pending:{}}
const second = {slot:3,values:{[sheet]:'二'},pending:{}}
const conflict = {fieldId:title, relatedFieldIds:[name], code:'conflict', message:'名称有差异'}
test('统一清单包含普通空白栏，随填提醒保持原筛选，同文不同证据及不同表六不合并', () => {
  const missing = {fieldId:sheet,code:'missing',message:'请填写名称'}
  const alerts = [missing, conflict, {...conflict}, {...conflict,relatedFieldIds:[other]},
    {...missing,sheetIndex:1}]
  assert.equal(collectAlerts([missing], [first], guides).length, 0)
  const full = collectAlerts(alerts, [first, second], guides, true)
  assert.equal(full.length, 4)
  assert.deepEqual(full.filter(row=>row.fieldId===sheet).map(row=>row.slot),[0,3])
})

test('同一个问题跨对象保留，公开要求按轮次项号分开，关联冲突的主侧变化仍可追踪', async () => {
  const { distinctIssues, ruleRows, returnRows } = await import('../src/operator/assistant/closure.ts')
  const rules = ruleRows([conflict], [first], guides, 0)
  const item = {filingId:'case',returnVersion:2,itemIndex:0,target:'系统名称',requirement:'请核实名称',fieldId:name}
  const returns = returnRows([item,{...item,itemIndex:1},{...item,returnVersion:3}], 0)
  const all = distinctIssues([...rules,...rules,...ruleRows([conflict],[first],guides,1),...returns,...returns])
  assert.equal(all.length,5)
  assert.equal(all[0].origin,'正式退回')
  assert.equal(returns[1].focus.itemIndex,1)
  assert.equal(returns[2].focus.returnVersion,3)
})

test('只有受核对字段全部有值且无残余矛盾才确认名称整改，失败、改值、空白均不得销项', async () => {
  const { verifyRepair } = await import('../src/operator/assistant/closure.ts')
  const plan = {source:name,value:'甲',changes:[{fieldId:title,before:'乙'}]}
  const consistent = {...first.values, [title]:'甲'}
  assert.equal(verifyRepair(plan, consistent, guides, []), '已复查一致')
  assert.equal(verifyRepair(plan, consistent, guides, [conflict]), '仍需整改')
  assert.equal(verifyRepair(plan, first.values, guides, []), '待重新核实')
  assert.equal(verifyRepair(plan, {...consistent, [other]:''}, guides, []), '待重新核实')
  assert.equal(verifyRepair(plan, consistent, guides, undefined), '未完成复查')
})

test('深度自查同版归并结论及证据，缺口保留，旧版本与多张表六不作精准定位',async()=>{
  const { deepRows } = await import('../src/operator/assistant/closure.ts')
  const scope = {taskId:'job',revision:8,resourceVersion:'v',objectIndex:2}
  const item = {id:'x',title:'数据内容',conclusion:'defect',reason:'核实数据名称',ruleIds:['R'],evidence:[{quote:'人口'}]}
  const record = {...scope,checkId:'deep',status:'partial',conclusions:[item],
    issues:[{issueId:'i',ruleId:'R',field:sheet,message:'核实数据名称',evidence:[]}],
    coverage:{gaps:[{reason:'图片未查'}],limitations:[]}}
  const rows = deepRows(record,scope,[first,second],guides)
  assert.equal(rows.length,2)
  assert.equal(rows[0].fieldId,undefined)
  assert.ok(rows[0].evidence.includes('人口'))
  assert.equal(rows[1].message,'图片未查')
  assert.equal(deepRows(record,{...scope,revision:9},[first],guides).length,0)
  assert.equal(deepRows(record,{...scope,objectIndex:1},[first],guides).length,0)
})

test('补正定位的复查同时核实关联字段和表六张次，检查失败、证据不足、人工材料不能标记已修复',async()=>{
  const { correctionReview } = await import('../src/operator/assistant/closure.ts')
  const check = {pages:[first,second],issues:[
    {...conflict, relatedFieldIds:[name,sheet], sheetIndex:1},
  ]}
  assert.match(correctionReview(check,name,0),/名称有差异/)
  assert.match(correctionReview(check,sheet,3),/名称有差异/)
  assert.match(correctionReview(check,sheet,0),/核实/)
  assert.match(correctionReview(check,sheet,4),/核实/)
  assert.match(correctionReview(check,'external',0),/人工/)
  assert.match(correctionReview({pages:[first],failed:true},name,0),/未完成/)
  assert.match(correctionReview({pages:[first],issues:[]},name,0),/未发现.*人工/)
})

test('补正按已核位置及公开要求在本地选择参考，不能拿其他行业案例或无关联页作依据',async()=>{
  const { issueTopics } = await import('../src/operator/assistant/closure.ts')
  const fieldId = 'report_r03_business'
  const items = [
    {key:'kw3-school',fields:[fieldId],title:'学校教务与校园门户的业务边界'},
    {key:'kw3-factory',fields:[fieldId],title:'制造现场采集与生产管理的责任边界'},
    {key:'kw3-hospital',fields:['report_service_damage'],title:'医院预约中断时的服务影响'},
    {key:'business',fields:[fieldId],title:'业务描述填写'},
  ]
  const index = new Map([[fieldId,{fieldId,validatorRule:{type:'text'}}]])
  const results = issueTopics(items,[fieldId],{},index,'制造现场采集与业务描述范围不符')
  assert.deepEqual(results.map(item=>item.key),['kw3-factory','business'])
  assert.deepEqual(issueTopics(items,[fieldId],{},index,'业务描述要说明范围').map(item=>item.key),['business'])
  assert.equal(issueTopics(items,[],{},index,'医院预约中断').length,0)
})
