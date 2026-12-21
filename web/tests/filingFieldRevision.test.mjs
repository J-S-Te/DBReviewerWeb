import assert from 'node:assert/strict'
import test from 'node:test'
import { fieldProposal, proposalAllowed } from '../src/operator/assistant/fieldProposal.ts'

const fieldId = 'form_t2_04_business_description'
const guide = { fieldId, validatorRule: { type: 'text' } }
const original = '系统提供居民档案查询和维护功能。'
const sources = [
  { fieldId:'form_t2_05_users', section:'服务对象', value:'单位内部人员' },
  { fieldId:'form_t2_04_business_type', section:'业务类型', value:'内部办公' },
  { fieldId:'form_t2_05_scope', section:'服务范围', value:'地（市、区）内' },
]
const input = { fieldId, original, sources, keywords:'', pass:false, action:'check',
  suggestionText:'', missingElements:['请核实服务对象和边界'], basisNote:'本栏指引' }

test('起草和核对都能用勾选的本人事实拟写，不推断公众不能登录，也不改原文', () => {
  for (const action of ['generate','check']) {
    const advice = { ...input, action }
    const draft = fieldProposal(guide,advice)
    assert.equal(draft.kind,'facts')
    assert.match(draft.text,/单位内部人员.*内部办公.*地（市、区）内/)
    assert.ok(draft.text.includes(original))
    assert.doesNotMatch(draft.text,/仅|禁止|不对外|登录|不得|不提供/)
    assert.equal(advice.suggestionText,'')
    assert.equal(proposalAllowed(guide,advice,draft.text,false),false)
    assert.equal(proposalAllowed(guide,advice,draft.text,true),true)
    assert.equal(proposalAllowed(guide,advice,original,true),false)
  }
})

test('缺少用户、选项冲突或原文已经指明人群时不擅自覆盖，允许手工补充', () => {
  for (const advice of [
    {...input,sources:sources.slice(1)},
    {...input,original:'居民可直接登录并查阅本人的信息。'},
    {...input,original:'系统供单位内部人员使用。'},
    {...input,sources:[{...sources[0],value:'其他'}]},
    {...input,sources:[sources[0],{...sources[1],value:'公众服务'}]},
    {...input,original:'',keywords:'请推测处理范围'},
  ]) {
    assert.equal(fieldProposal(guide,advice).kind,'manual')
    assert.equal(proposalAllowed(guide,advice,'已核实的业务说明',false),false)
    assert.equal(proposalAllowed(guide,advice,'已核实的业务说明',true),true)
  }
})

test('已通过的原文不额外起草，结构化值只能按原候选采纳，纯文本改写必须复核', () => {
  const clean = {...input,pass:true,missingElements:[]}
  assert.equal(fieldProposal(guide,clean),undefined)
  const choice = {fieldId:'form_t2_05_users',validatorRule:{type:'select',options:['单位内部人员']}}
  const advice = {...input,fieldId:choice.fieldId,original:'',suggestionText:'单位内部人员'}
  assert.equal(proposalAllowed(choice,advice,'随意改写',true),false)
  assert.equal(proposalAllowed(choice,advice,advice.suggestionText,true),true)
  const other = {fieldId:'report_r03_business',validatorRule:{type:'text'}}
  const proposal = {...clean,fieldId:other.fieldId,suggestionText:'提供线上档案管理服务。'}
  assert.equal(fieldProposal(other,proposal).kind,'suggestion')
  assert.equal(proposalAllowed(other,proposal,'补充后确认的内容',false),false)
  assert.equal(proposalAllowed(other,proposal,'补充后确认的内容',true),true)
  assert.equal(proposalAllowed(other,proposal,'  ',true),false)
  assert.equal(proposalAllowed(guide,proposal,proposal.suggestionText,true),false)
  assert.equal(proposalAllowed({...other,fact:'unit'},proposal,'捏造的单位',true),false)
})

test('关联值按提交时的范围使用，公众与内部共用时不擅自限为单一用户', () => {
  const draft = fieldProposal(guide,{...input,sources:[{...sources[0],value:'两者均包括'}]})
  assert.match(draft.text,/单位内部人员和社会公众人员/)
  assert.doesNotMatch(draft.text,/内部办公|地（市、区）内/)
  assert.equal(fieldProposal(guide,{...input,original:draft.text}).kind,'manual')
})
