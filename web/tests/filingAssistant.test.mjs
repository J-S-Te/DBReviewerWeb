import * as review from '../src/operator/assistant/fields.ts'
import test from 'node:test'
import assert from 'node:assert/strict'
import {
  checkedReport, compareText, inactiveFields, reuseOptions,
  assistantRequest, decodeDraft, draftKey, optionValues, relatedFields, conflictingObjects, toggleOption,
} from '../src/operator/assistant/fields.ts'

test('草稿以账号和单位隔离，只恢复当前版本的字符串字段', () => {
  assert.notEqual(draftKey('甲', '一'), draftKey('乙', '一'))
  assert.notEqual(draftKey('甲', '一'), draftKey('甲', '二'))
  const json = JSON.stringify({ title: '名称', old: '旧空', number: 3 })
  assert.deepEqual(decodeDraft(json, [{ fieldId: 'title' }, { fieldId: 'number' }]), { title: '名称' })
  assert.throws(() => decodeDraft('broken', []))
})

test('单选兼容印刷编号，多选按纸面顺序记录并清除互斥项', () => {
  const industry = { type: 'select', options: ['国土资源', '自然资源'], codes: ['37', '60'] }
  assert.deepEqual(optionValues(industry, '37'), ['国土资源'])
  assert.equal(toggleOption(industry, '国土资源', '自然资源'), '自然资源')
  const privacy = { type: 'multi_select', options: ['敏感个人信息', '一般个人信息', '不涉及'] }
  assert.equal(toggleOption(privacy, '不涉及', '一般个人信息'), '一般个人信息')
  assert.equal(toggleOption(privacy, '一般个人信息', '敏感个人信息'), '敏感个人信息；一般个人信息')
  assert.equal(toggleOption(privacy, '一般个人信息', '不涉及'), '不涉及')
  assert.equal(toggleOption(privacy, '敏感个人信息', '敏感个人信息'), '')
})

test('仅经同源代理发起明确授权的单空请求，透传错误信息和 ZIP', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push({ url, init })
    if (url.endsWith('export')) return new Response(new Uint8Array([80, 75, 3, 4]), {
      headers: { 'Content-Type': 'application/zip' },
    })
    if (url.endsWith('guides')) return Response.json({ error: '备案填报智能体服务未启用' }, { status: 503 })
    return Response.json({ pass: true })
  })
  for (const action of ['generate', 'check']) {
    const body = { fieldId: 'test', currentText: '本空', action, userKeywords: action === 'check' ? '示例' : '' }
    const before = calls.length
    await assert.rejects(assistantRequest('assist', body), /授权/)
    assert.equal(calls.length, before)
    await assistantRequest('assist', body, undefined, true)
    assert.equal(calls.length, before + 1)
    const { url, init } = calls[before]
    assert.equal(url, '/api/operator/filing-assistant/assist')
    assert.equal(init.headers.get('X-Authorize-External-Processing'), 'true')
    assert.equal(init.headers.has('Authorization'), false)
    assert.deepEqual(JSON.parse(init.body), body)
  }
  await assistantRequest('validate', { fieldId: 'test', value: '本空' })
  await assert.rejects(assistantRequest('guides'), /未启用/)
  const blob = await assistantRequest('export', { fieldValues: {} })
  assert.equal(blob.size, 4)
  for (const { init } of calls.slice(2)) {
    assert.equal(init.headers.has('X-Authorize-External-Processing'), false)
  }
})

test('只预览本空允许的已填事实，隐去联系方式、跨对象及超限内容', () => {
  const guides = new Map([
    ['unit', { fieldId: 'unit', section: '备案单位', validatorRule: { type: 'text' } }],
    ['object', { fieldId: 'object', fact: 'object', section: '定级对象', validatorRule: { type: 'text' } }],
    ['title', { fieldId: 'title', fact: 'object', section: '标题', validatorRule: { type: 'text' } }],
    ['users', { fieldId: 'users', section: '用户', validatorRule: {
      type: 'select', options: ['内部人员', '公众'], codes: ['1', '2'],
    } }],
  ])
  const target = { fieldId: 'desc', contextFields: ['object', 'users', 'title', 'desc', 'old'] }
  const draft = { unit: '示例单位', desc: '介绍', object: ' 甲系统 ', users: '2', title: '', old: '旧数据' }
  const preview = () => relatedFields(target, guides, draft, conflictingObjects(guides, draft))
  assert.deepEqual(preview().items, [
    { id: 'object', section: '定级对象', value: '甲系统' },
    { id: 'users', section: '用户', value: '公众' },
  ])
  draft.title = '乙系统'
  assert.equal(preview().items.length, 0)
  assert.match(preview().note, /不一致/)
  draft.title = ''
  for (const text of ['测试@example.invalid', '地址 10.0.0.3', '电话 13000000000', '甲'.repeat(801)]) {
    draft.object = text
    assert.equal(preview().items.length, 1)
    assert.ok(preview().note)
  }
  draft.users = '未知项'
  assert.equal(preview().items.length, 0)
  assert.equal(relatedFields({}, guides, draft, false).items.length, 0)
})

test('条件跟随印刷编码、多个选项与上级状态，收起不丢失已填值', () => {
  const guides = [
    { fieldId: 'used', validatorRule: { type: 'select', options: ['是','否'], codes: ['1','2'] } },
    { fieldId: 'role', showWhen: { fieldId: 'used', option: '是' },
      validatorRule: { type: 'multi_select', options: ['客户','其他'] } },
    { fieldId: 'extra', showWhen: { fieldId: 'role', option: '其他' } },
  ]
  const draft = { used: '2', role: '客户；其他', extra: '说明' }
  assert.deepEqual([...inactiveFields(guides, draft)], ['role','extra'])
  draft.used = '1'
  assert.equal(inactiveFields(guides, draft).size, 0)
  draft.role = '客户'
  assert.deepEqual([...inactiveFields(guides, draft)], ['extra'])
  assert.equal(draft.extra, '说明')
})

test('复用同一事实时按原表分组并保留不同来源，不串用另一个对象的等级', () => {
  const target = { fieldId: 'a', fact: 'level', contextFields: ['b','c','unit'] }
  const index = new Map([['a',target], ['b',{ fieldId:'b', section:'结论', fact:'level' }],
    ['c',{ fieldId:'c', section:'汇总', fact:'level' }], ['unit',{ fieldId:'unit',fact:'unit' }]])
  const draft = { b:'第二级', c:'第二级', unit:'示例' }
  assert.equal(reuseOptions(target,index,draft,false).length, 1)
  draft.c = '第三级'
  assert.deepEqual(reuseOptions(target,index,draft,false).map(item=>item.value), ['第二级','第三级'])
  assert.deepEqual(reuseOptions(target,index,draft,true), [])
  target.validatorRule = { options: ['第二级','第三级'] }
  draft.b = '第一级'
  assert.deepEqual(reuseOptions(target,index,draft,false).map(item=>item.value), ['第三级'])
})

test('原文和建议按共同前后缀标出变化并保留完整中文和特殊字符', () => {
  assert.deepEqual(compareText('甲😀报修平台','甲🙂派单平台'),
    { start:'甲', removed:'😀报修', added:'🙂派单', end:'平台' })
  assert.equal(compareText('', '<b>不渲染标签</b>').added, '<b>不渲染标签</b>')
  assert.equal(compareText('相同','相同').added, '')
})

test('全量预检走同源代理且不携带外发授权，损坏结果不得当作通过', async t => {
  const draft = { fieldValues: { date: '2026-02-30' } }
  const report = { checkedCount:1, issues:[{ fieldId:'date', code:'format', message:'错误日期' }] }
  const guides = new Map([['date',{}]])
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    assert.equal(url, '/api/operator/filing-assistant/preflight')
    assert.equal(init.headers.has('X-Authorize-External-Processing'), false)
    assert.deepEqual(JSON.parse(init.body), draft)
    return Response.json(report)
  })
  const result = await assistantRequest('preflight', draft)
  assert.deepEqual(checkedReport(result,guides), report)
  assert.throws(() => checkedReport({checkedCount:2,issues:[]},guides))
  assert.throws(() => checkedReport({checkedCount:1,issues:[{fieldId:'other'}]},guides))
})

test('未解决的 AI 检查加入预检且保留定位，生成不能覆盖原文风险', () => {
  const guides = new Map([['business', { fieldId: 'business', contextFields: ['source'] }],
    ['source', { fieldId: 'source' }]])
  const report = { checkedCount: 2, issues: [] }
  const result = { fieldId: 'business', pass: false, missingElements: ['预约量不一致', '核实对象'],
    suggestionText: '', basisNote: '样例依据' }
  const pending = {}
  review.recordCheck(pending, 'check', result, ['source'], {})
  review.recordCheck(pending, 'generate', { ...result, pass: true }, [], {})
  assert.throws(() => review.recordCheck(pending, 'check', { ...result, pass: 'true' }, [], {}))
  const issues = review.checkedReport(report, guides, pending).issues
  assert.equal(issues.length, 1)
  assert.equal(issues[0].code, 'ai')
  assert.equal(issues[0].fieldId, 'business')
  assert.match(issues[0].message, /预约量不一致.*核实对象/)
  assert.deepEqual(issues[0].relatedFieldIds, ['source'])
  assert.deepEqual(report.issues, [])
  assert.throws(() => checkedReport({ checkedCount: 2, issues }, guides))
  review.recordCheck(pending, 'check', { ...result, pass: true, missingElements: [] }, ['source'], {})
  assert.equal(checkedReport(report, guides, pending).issues.length, 0)
})

test('只保存待核对字段标识，刷新、旧草稿和异常标记不影响填写值', () => {
  const fields = [{ fieldId: 'business', contextFields: ['source'] }, { fieldId: 'source' }]
  const pending = {}
  review.recordCheck(pending, 'check', {
    fieldId: 'business', pass: false, missingElements: ['仅在内存的原因'], suggestionText: '建议文本', basisNote: '样例依据',
  }, ['source'], { business: '原文', source: '仅在内存的关联值' })
  const saved = review.encodeDraft({ business: '原文' }, pending)
  assert.doesNotMatch(saved, /内存的原因|建议文本|source|仅在内存的关联值/)
  const restored = {}
  assert.deepEqual(decodeDraft(saved, fields, restored), { business: '原文' })
  assert.deepEqual(Object.keys(restored), ['business'])
  const empty = {}
  assert.deepEqual(decodeDraft('{"business":"旧版"}', fields, empty), { business: '旧版' })
  assert.deepEqual(empty, {})
  decodeDraft('{"_pendingChecks":["unknown","__proto__"]}', fields, empty)
  assert.deepEqual(empty, {})
  assert.deepEqual(decodeDraft(saved, fields), { business: '原文' })
  assert.deepEqual(JSON.parse(review.encodeDraft({ business: '原文' }, {})), { business: '原文' })
})

test('风险只在检查通过时解除，原文、关联项和无关编辑分别处理', () => {
  const pending = {}
  const result = { fieldId: 'business', pass: false, missingElements: ['业务量不一致'],
    suggestionText: '', basisNote: '样例依据' }
  const values = { business: '日均960笔', source: '日均86笔', excluded: '旧值' }
  const guides = new Map([['business', { fieldId: 'business', contextFields: ['source', 'excluded'] }],
    ['source', { fieldId: 'source' }], ['excluded', { fieldId: 'excluded' }]])
  review.recordCheck(pending, 'generate', result, [], values)
  assert.deepEqual(pending, {})
  review.recordCheck(pending, 'check', result, ['source'], values)
  for (const [field, value, edited] of [
    ['excluded', '新值', false], ['business', '日均 960笔　', false],
    ['business', '', true], ['business', '日均960笔', false],
    ['source', '日均85笔', true], ['business', '日均86笔', true],
    ['business', '日均960笔', true], ['source', '日均86笔', false],
  ]) {
    values[field] = value
    review.refreshCheckState(pending, field, values)
    const issues = checkedReport({ checkedCount: 3, issues: [] }, guides, pending).issues
    assert.equal(issues.length, 1, field + value)
    assert.match(issues[0].message, edited ? /已修改.*待复查/ : /业务量不一致/)
    assert.deepEqual(issues[0].relatedFieldIds, ['source'])
  }
  const good = { ...result, pass: true, missingElements: [] }
  review.recordCheck(pending, 'generate', good, [], values)
  assert.throws(() => review.recordCheck(pending, 'check', { ...good, basisNote: null }, [], values))
  assert.ok(pending.business)
  review.recordCheck(pending, 'check', good, ['source'], values)
  assert.deepEqual(pending, {})
})

test('编辑后刷新仍待复查，旧版风险不因删除恢复消失，只有编号随草稿持久化', () => {
  const fields = [{ fieldId: 'business', contextFields: ['source'] }, { fieldId: 'source' }]
  const guides = new Map(fields.map(f => [f.fieldId, f]))
  const pending = {}
  const values = decodeDraft('{"business":"原来内容","_pendingChecks":["business"]}', fields, pending)
  values.business = ''
  review.refreshCheckState(pending, 'business', values)
  const raw = review.encodeDraft(values, pending)
  assert.doesNotMatch(raw, /原来内容|检查未通过|source/)
  const restored = {}
  assert.deepEqual(decodeDraft(raw, fields, restored), { business: '' })
  assert.match(review.pendingIssues(restored, guides)[0].message, /待复查/)
  values.business = '原来内容'
  review.refreshCheckState(pending, 'business', values)
  assert.match(review.pendingIssues(pending, guides)[0].message, /检查未通过/)
  const old = {}
  decodeDraft(review.encodeDraft(values, pending), fields, old)
  values.source = '新来源'
  review.refreshCheckState(old, 'source', values)
  assert.match(review.pendingIssues(old, guides)[0].message, /待复查/)
})

test('本栏核对涵盖适用下级、同格和跨栏冲突，只定位当前表六', () => {
  const fields = [
    { fieldId: 'used' },
    { fieldId: 'type', showWhen: { fieldId: 'used' } },
    { fieldId: 'other', showWhen: { fieldId: 'type' } },
    { fieldId: 'archived', showWhen: { fieldId: 'used' } },
    { fieldId: 'form_t6_07_units' },
    { fieldId: 'form_t6_07_gb', showWhen: { fieldId: 'form_t6_07_units' } },
  ]
  const issues = [
    { fieldId: 'other', code: 'missing', relatedFieldIds: ['type'] },
    { fieldId: 'remote', code: 'conflict', relatedFieldIds: ['used'] },
    { fieldId: 'archived', code: 'ai' },
    { fieldId: 'form_t6_07_gb', code: 'format' },
    { fieldId: 'form_t6_07_gb', code: 'missing', sheetIndex: 1 },
  ]
  const inactive = new Set(['archived'])
  assert.deepEqual(review.fieldIssues('used', fields, inactive, issues, 0), issues.slice(0, 2))
  assert.deepEqual(review.fieldIssues('form_t6_07_units', fields, inactive, issues, 1), [issues[4]])
  assert.deepEqual(review.fieldIssues('form_t6_07_units', fields, inactive, issues, 0), [issues[3]])
})
