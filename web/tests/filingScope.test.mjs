import { ref, toRaw } from 'vue'
import test from 'node:test'
import assert from 'node:assert/strict'
import {recordCheck, encodeDraft,decodeDraft} from '../src/operator/assistant/fields.ts'
import {newBatch,newPage,readBatch,saveBatch} from '../src/operator/assistant/batch.ts'
const id='report_service_description'
const source='form_t2_05_users'
const ok={fieldId:id,pass:true,missingElements:[],suggestionText:'业务说明',basisNote:'依据'}
const fail={...ok,pass:false,missingElements:['服务人群需要核对']}
const values={[id]:'业务说明',[source]:'单位内部人员'}
const guides=[{fieldId:id,contextFields:[source]},{fieldId:source}]
test('跨栏风险不能被取消关联后的较窄核对解除，包括重载及多次失败',()=>{
 const pending={}
 recordCheck(pending,'check',fail,[source],values)
 recordCheck(pending,'check',fail,[],values)
 recordCheck(pending,'check',ok,[],values)
 assert.ok(pending[id])
 const restored={}
 decodeDraft(encodeDraft(values,pending),guides,restored)
 recordCheck(restored,'check',ok,[],values)
 assert.ok(restored[id])
 recordCheck(restored,'check',ok,[source],values)
 assert.equal(restored[id],undefined)
})
test('报告引用第二张表六，重载后改用第一张复查不能过关',()=>{
 const batch=newBatch(), obj=batch.objects[0]
 obj.sheets.push(newPage())
 const key='form_t6_01_name',fieldId='report_r04_data'
 obj.sheets[1].values[key]='数据二'
 obj.sheets[0].values[key]='数据一'
 recordCheck(obj.pending,'check',{...fail,fieldId},[key],{},obj.sheets[1].values)
 const item=readBatch(saveBatch(batch),[{fieldId,contextFields:[key]},{fieldId:key}]).objects[0]
 recordCheck(item.pending,'check',{...ok,fieldId},[key],{},item.sheets[0].values)
 assert.ok(item.pending[fieldId])
 recordCheck(item.pending,'check',{...ok,fieldId},[key],{},item.sheets[1].values)
 assert.equal(item.pending[fieldId],undefined)
})

test('当前会话已有表六关联风险时仍能批量带入，副本保持绑定', () => {
  const batch = ref(newBatch())
  const obj = batch.value.objects[0]
  const source = obj.sheets[0].values
  const key = 'form_t6_01_name'
  source[key] = '虚构数据'
  recordCheck(obj.pending, 'check', fail, [key], source, source)
  const copy = structuredClone(toRaw(batch.value)).objects[0]
  assert.equal(copy.pending[id].sourceSheet, copy.sheets[0].values)
  recordCheck(obj.pending, 'check', ok, [key], source, source)
  assert.ok(!obj.pending[id])
})
