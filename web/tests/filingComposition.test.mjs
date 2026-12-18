import test from 'node:test'
import assert from 'node:assert/strict'
import { assistantRequest } from '../src/operator/assistant/fields.ts'
import { materialSources, traceSuggestion } from '../src/operator/assistant/composition.ts'

test('只呈现白名单的非敏感适用来源，表六分张引用', () => {
  const guides = ['form_t6_01_name','report_r03_business','form_t1_02_credit_code'].map(
    (fieldId, i) => ({fieldId, section: fieldId, validatorRule: {}, materialRole: i < 2 ? 'source' : undefined}))
  const list = materialSources(guides, [
    {values:{form_t6_01_name:'教学', report_r03_business:'电话13800000000', form_t1_02_credit_code:'证件'}},
    {values:{form_t6_01_name:'资源'}},
  ])
  assert.deepEqual(list.map(x => [x.key, x.value]), [['form_t6_01_name','教学'],['form_t6_01_name__2','资源']])
  assert.equal(list[1].index,1)
})

test('每句分别显示能定位的原文和缺乏直接依据的改写', () => {
  const trace = traceSuggestion({original:'只向内部员工开放', keywords:'提供核验',
    sources:[{section:'表二',value:'登记工单'}], suggestionText:'登记工单，提供核验。改为对外开放。'})
  assert.deepEqual(trace.map(x=>x.sources), [['表二'],['补充关键词'],[]])
})

test('整套操作共用单次授权门禁，不能发送未授权请求', async t => {
  let url = ''
  t.mock.method(globalThis,'fetch',async (path,init) => {
    url=path
    assert.equal(init.headers.get('X-Authorize-External-Processing'),'true')
    return Response.json({items:[],discarded:0})
  })
  await assert.rejects(assistantRequest('compose',{action:'selfcheck'}), /授权/)
  assert.equal(url,'')
  await assistantRequest('compose',{action:'draft_set'},undefined,true)
  assert.equal(url,'/api/operator/filing-assistant/assist')
})
