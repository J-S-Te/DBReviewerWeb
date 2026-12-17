import test from 'node:test'
import assert from 'node:assert/strict'
import {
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
