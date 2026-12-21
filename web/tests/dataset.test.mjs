import assert from 'node:assert/strict'
import { test } from 'node:test'
import { annotationPath, opposite, reviewPath, usable } from '../src/features/dataset/model.ts'

test('专家可回到对应业务入口，备案保留冻结审核批次', () => {
  assert.equal(reviewPath({ kind:'report', uploaded:true, resource:'u' }), '/reports/review-upload/u/ai-review')
  assert.equal(reviewPath({ kind:'report', resource:'r' }), '/reports/r/ai-review')
  assert.equal(reviewPath({ kind:'filing', resource:'f', job:'j' }), '/filings/f/material-review?batch=j')
})

test('原文证据校验不允许未核实、定位缺失、空白及无效物理页', () => {
  const e = { quote:'材料中的原文', location:'表一' }
  assert.equal(usable(e),false)
  assert.equal(usable({...e,attachment:'a',status:'verified'}),true)
  assert.equal(usable({...e,pages:[1]}),true)
  assert.equal(usable({...e,pages:[1,0]}),false)
  assert.equal(usable({...e,quote:' ',pages:[1]}),false)
  assert.equal(usable({...e,status:'CONFLICT',pages:[1]}),false)
  assert.equal(usable({...e,attachment:'a',status:'unverifiable'}),false)
})

test('偏好对仅接受明确相反的判断方向', () => {
  assert.equal(opposite('conclusion','pass','issue'),true)
  assert.equal(opposite('issue','ISSUE','clear'),true)
  assert.equal(opposite('manual','defect','clear'),false)
  assert.equal(opposite('conclusion','defect','issue'),false)
  assert.equal(opposite('review','REVIEW_QUEUE','clear'),false)
})

test('标注深链在 AI 智能审核内保留任务、批次和队列，清空状态仍表示全部', () => {
  assert.equal(annotationPath(), '/review/#annotation')
  assert.equal(annotationPath('batch', '', '', 'task'), '/review/#annotation?batch=batch&stage=&task=task')
  assert.equal(annotationPath('b', 'open', 'expert'), '/review/#annotation?batch=b&stage=open&lane=expert')
})

test('主平台与独立审核均只向具备数据中心权限的系统管理员展示标注工作台', async () => {
  const platform = await import('../public/review/review-platform.mjs')
  const actor = { roleCode: 'ROLE_SYS_ADMIN', pages: ['/review', '/system/dataset'] }
  assert.equal(platform.canAnnotate(actor), true)
  assert.equal(platform.canAnnotate(null), false)
  assert.equal(platform.canAnnotate({ ...actor, roleCode: 'ROLE_REGULATOR' }), false)
  assert.equal(platform.canAnnotate({ ...actor, pages: ['/review'] }), false)
  assert.deepEqual(platform.parseRoute('#annotation?batch=b&stage=open'), { name: 'annotation', reportID: '' })
  assert.equal(platform.routeHref('annotation'), '#annotation')
  const old = globalThis.document
  try {
    globalThis.document = { body: { dataset: { reviewReadApi: '/api/v1/ai-review/read' } } }
    const separate = await import('../public/review/review-platform.mjs?test-independent-annotation')
    assert.equal(separate.canAnnotate(actor), true)
    assert.equal(separate.canAnnotate({ ...actor, roleCode: 'ROLE_REGULATOR' }), false)
    assert.equal(separate.canAnnotate({ ...actor, pages: ['/review'] }), false)
    assert.deepEqual(separate.parseRoute('#annotation'), { name: 'annotation', reportID: '' })
  } finally {
    if (old === undefined) delete globalThis.document
    else globalThis.document = old
  }
})
