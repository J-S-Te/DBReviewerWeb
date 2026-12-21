import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { createRenderer, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'

/**
 * 用途 在内存中编译实际备案详情入口，保留审批、历史和提交流程。
 * 参数 无。
 * 返回值 两类详情组件和共享测试会话。
 */
async function compileDetails() {
  const entry = fileURLToPath(new URL('review-test.ts', import.meta.url))
  const source = [
    "export { default as Scoped } from '/src/views/ScopedBusinessDetail.vue'",
    "export { default as Admin } from '/src/views/CaseDetail.vue'",
    "export { session } from '/src/lib/session.ts'",
    "export { stageOperatorReplies, replyOwner } from '/src/lib/filingCorrections.ts'",
  ].join('\n')
  const [bundle] = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), { name: 'review-test', resolveId: id => id === entry ? id : null,
      load: id => id === entry ? source : null }],
    build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: {
      external: ['vue', 'vue-router'],
      output: { codeSplitting: false, paths: { vue: import.meta.resolve('vue'), 'vue-router': import.meta.resolve('vue-router') } },
    } },
  })
  const { code } = bundle.output.find(chunk => chunk.type === 'chunk' && chunk.isEntry)
  return import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))
}

/**
 * 用途 模拟 Vue 渲染、输入和对话框使用的宿主节点。
 * 参数 tag 为标签，text 为初始文字。
 * 返回值 可挂载的内存节点。
 */
function element(tag, text = '') {
  const node = Object.assign(new EventTarget(), {
    tag, text, children: [], props: {}, style: {},
    getRootNode: () => document,
    showModal: () => { node.open = true },
    close: () => { node.open = false },
  })
  Object.defineProperty(node, 'options', { get: () => node.children })
  return node
}

const renderer = createRenderer({
  createElement: tag => element(tag), createText: text => element('#text', text),
  createComment: () => element('#comment'),
  setText: (node, value) => { node.text = value },
  setElementText: (node, value) => {
    node.children = []
    node.text = value
  },
  patchProp: (node, key, old, value) => { node.props[key] = value },
  parentNode: node => node.parent,
  nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
  insert: (node, parent, before) => {
    node.parent = parent
    parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node)
  },
  remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1),
})

/**
 * 用途 读取实际组件的渲染结果。
 * 参数 node 为目标组件根节点。
 * 返回值 按界面顺序展开的节点。
 */
function nodes(node) {
  return [node, ...node.children.flatMap(nodes)]
}

/**
 * 用途 汇总界面文字以核实审批意见和材料变化。
 * 参数 node 为目标节点。
 * 返回值 节点及其后代的全部文字。
 */
function text(node) {
  return nodes(node).map(item => item.text).join('')
}

const views = await compileDetails()
const correctionItems = [
  { target: '备案表第 2 页', requirement: '核对地址' },
  { target: '定级报告第 3 页', requirement: '补全依据' },
]
const returned = { version: 4, action: 'return_for_correction', toStatus: 'returned',
  fromStatus: 'pending_initial', comment: '请修订两份材料', operator: '合成审核员',
  occurredAt: '2026-12-18T01:00:00Z', correctionItems }

/**
 * 用途 挂载指定端详情并记录真实页面发至同源接口的请求，用合成响应隔离服务。
 * 参数 t 为测试上下文，audience 为访问端，reviewing 表示待审核，kind 为业务类型。
 * 参数 carry 表示模拟从同一运营者的补正面板带回不含填写值的答复建议。
 * 返回值 页面访问器、可更新的接口响应及写请求记录。
 */
async function mount(t, audience, reviewing = false, kind = 'filings', carry = false) {
  const admin = audience === 'admin'
  const scope = admin ? '' : audience === 'operator' ? '?organization=unit' : '?institution=org'
  const path = (admin ? '' : '/' + audience) + '/' + kind + '/case-a'
  const detail = { id: 'case-a', version: 5, systemName: '合成系统', number: '', organizationName: 'unit',
    assessmentOrg: 'org', status: reviewing ? 'pending_initial' : 'returned',
    allowedActions: reviewing ? ['approve', 'return_for_correction'] : ['edit', 'submit'] }
  const state = { detail, events: reviewing ? [] : [returned], writes: [] }
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    if (options.method === 'POST') {
      state.writes.push([url, options.body instanceof FormData ? 'upload' : JSON.parse(options.body)])
      if (url.includes('/attachments')) detail.version++
      return Response.json({ id: detail.id, version: detail.version })
    }
    if (url.includes('/review-history') && state.events === 'malformed') return Response.json({})
    if (url.includes('/review-history')) return state.events
      ? Response.json({ items: state.events }) : Response.json({ message: '历史读取失败' }, { status: 503 })
    if (url.includes('/attachments')) return Response.json({ items: [] })
    if (url.includes('/deadlines/')) return Response.json({})
    if (url.includes('/prechecks')) return Response.json({}, { status: 404 })
    return Response.json(detail)
  })
  globalThis.Document = EventTarget
  globalThis.document = Object.assign(new EventTarget(), { visibilityState: 'visible' })
  globalThis.window = new EventTarget()
  views.session.value = { pages: [], permissions: [
    'org.filing.audit', 'admin.grade.filing.audit', 'admin.grade.case.edit', 'admin.grade.report.audit',
  ] }
  if (carry) {
    Object.assign(views.session.value, { id: 'test-operator', roleCode: 'ROLE_OPERATOR', dataScope: 'UNIT',
      subjectName: 'unit', portal: 'operator', pages: ['/operator/filings'] })
    views.stageOperatorReplies(views.replyOwner(views.session.value, 'unit'), {
      filingId: detail.id, returnVersion: 4, occurredAt: returned.occurredAt, items: correctionItems,
    }, [{ itemIndex: 0, reply: '草稿地址已修改' }, { itemIndex: 1, reply: '草稿报告已修改' }])
  }
  const view = admin ? views.Admin : views.Scoped
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/:audience?/:resource/:id', component: view },
    { path: '/:pathMatch(.*)*', component: view },
  ] })
  await router.push(path + scope)
  const root = element('main')
  const app = renderer.createApp(view, admin ? { kind } : { audience }).use(router)
  t.after(() => {
    app.unmount()
    delete globalThis.document
    delete globalThis.Document
    delete globalThis.window
  })
  app.mount(root)
  await setImmediate()
  /**
   * 用途 查询当前页面同类元素。
   * 参数 tag 为标签名。
   * 返回值 符合条件的渲染节点。
   */
  const all = tag => nodes(root).filter(node => node.tag === tag)
  /**
   * 用途 按用户可见名称定位操作按钮。
   * 参数 label 为按钮名称。
   * 返回值 对应按钮节点，未找到时为空。
   */
  const button = label => all('button').find(node => text(node).trim() === label)
  /**
   * 用途 触发当前确认框的真实提交逻辑。
   * 参数 无。
   * 返回值 提交处理任务。
   */
  const submit = () => nodes(all('dialog').find(node => node.open)).find(node => node.tag === 'form')
    .props.onSubmit({ preventDefault: () => {} })
  /**
   * 用途 模拟用户回到可见页面时的后台刷新。
   * 参数 无。
   * 返回值 页面完成当前一轮读取的任务。
   */
  const refresh = async () => {
    document.dispatchEvent(new Event('visibilitychange'))
    await setImmediate()
  }
  return { root, all, button, submit, state, router, refresh }
}

test('仅监管员可在退回时单独授权下一次脱敏文字复审，默认不勾选', async t => {
  const { all, button, submit, state } = await mount(t, 'admin', true)
  button('退回补正').props.onClick()
  await nextTick()
  const toggle = all('input').find(node => node.props.name === 'authorizeRecheckText')
  assert.ok(toggle)
  toggle.props['onUpdate:modelValue'](true)
  all('textarea')[0].props['onUpdate:modelValue']('完善说明')
  await nextTick()
  await submit()
  assert.equal(state.writes.length, 1)
  assert.equal(state.writes[0][1].authorizeRecheckText, true)
})

for (const audience of ['admin', 'institution']) {
  test(audience + ' 退回仅明确公开手填要求，空目标不可提交', async t => {
    const { all, button, submit, state } = await mount(t, audience, true)
    button('退回补正').props.onClick()
    await nextTick()
    assert.ok(button('添加补正项'))
    if (audience === 'institution') assert.ok(!all('input').some(n => n.props.name === 'authorizeRecheckText'))
    button('添加补正项').props.onClick()
    await nextTick()
    const [comment, requirement] = all('textarea')
    comment.props['onUpdate:modelValue'](' 请补齐信息 ')
    requirement.props['onUpdate:modelValue'](' 核对地址 ')
    await submit()
    assert.equal(state.writes.length, 0)
    all('input').find(node => node.props.placeholder?.includes('备案表'))
      .props['onUpdate:modelValue'](' 备案表第 2 页 ')
    await nextTick()
    assert.ok(button('确认公开并退回'))
    await submit()
    const endpoint = audience === 'admin' ? '/api/v1/filings/case-a/review-actions'
      : '/api/v1/institution/filings/case-a/review-actions?institution=org'
    assert.deepEqual(state.writes, [[endpoint, { decision: 'return_for_correction', expectedVersion: 5,
      comment: '请补齐信息', correctionItems: [{ target: '备案表第 2 页', requirement: '核对地址' }] }]])
  })
}

for (const audience of ['operator', 'institution', 'admin']) {
  test(audience + ' 答复逐项非空且绑定退回事件，更新材料后沿用同轮草稿和最新办件版本', async t => {
    const { all, button, submit, state } = await mount(t, audience)
    assert.ok(button('重新提交')?.props.disabled)
    const replies = all('textarea').filter(node => node.props['aria-label']?.includes('补正答复'))
    assert.equal(replies.length, 2)
    replies[0].props['onUpdate:modelValue'](' 已核对 ')
    replies[1].props['onUpdate:modelValue']('   ')
    await nextTick()
    assert.ok(button('重新提交').props.disabled)
    replies[1].props['onUpdate:modelValue']('已'.repeat(501))
    await nextTick()
    assert.ok(button('重新提交').props.disabled)
    replies[1].props['onUpdate:modelValue']('已补齐')
    await nextTick()
    if (audience !== 'admin') {
      all('input').find(node => node.props.type === 'file').files = [new File(['x'], '备案表.pdf')]
      await all('form').find(node => !node.parent.open && node.props.class === 'scoped-upload')
        .props.onSubmit({ preventDefault: () => {} })
      await setImmediate()
    }
    assert.equal(button('重新提交').props.disabled, false)
    button('重新提交').props.onClick()
    await nextTick()
    await submit()
    const endpoints = { operator: '/api/v1/operator/filings/case-a/submit?organization=unit',
      institution: '/api/v1/institution/filings/case-a/submit?institution=org', admin: '/api/v1/filings/case-a/submit' }
    assert.deepEqual(state.writes.at(-1), [endpoints[audience], { expectedVersion: audience === 'admin' ? 5 : 6,
      correctionResponse: { returnVersion: 4, answers: [
        { itemIndex: 0, reply: '已核对' }, { itemIndex: 1, reply: '已补齐' },
      ] } }])
  })
}

test('历史加载失败清空旧答复，切换范围和退回新轮次均不得借用先前答复', async t => {
  const { all, button, state, router, refresh } = await mount(t, 'operator')
  /**
   * 用途 补齐当前轮次，验证刷新前满足重提条件。
   * 参数 无。
   * 返回值 等待界面更新的任务。
   */
  const fill = async () => {
    for (const input of all('textarea')) input.props['onUpdate:modelValue']('原答复')
    await nextTick()
    assert.equal(button('重新提交')?.props.disabled, false)
  }
  await fill()
  state.events = undefined
  await refresh()
  assert.equal(button('重新提交').props.disabled, true)
  state.events = [returned]
  await refresh()
  assert.equal(button('重新提交').props.disabled, true)
  await fill()
  state.detail.version = 8
  state.events = [{ ...returned, version: 8 }]
  await refresh()
  assert.equal(button('重新提交').props.disabled, true)
  await fill()
  await router.push('/operator/filings/case-b?organization=second')
  await setImmediate()
  assert.equal(button('重新提交').props.disabled, true)
  assert.equal(state.writes.length, 0)
})

test('旧退回没有逐项要求时继续使用原提交协议', async t => {
  const { button, submit, state, refresh } = await mount(t, 'operator')
  state.events = [{ ...returned, correctionItems: undefined, version: undefined }]
  await refresh()
  assert.equal(button('重新提交')?.props.disabled, false)
  button('重新提交').props.onClick()
  await nextTick()
  await submit()
  assert.deepEqual(state.writes, [['/api/v1/operator/filings/case-a/submit?organization=unit', { expectedVersion: 5 }]])
})

test('逐条显示重提答复，按材料标识和类别对比相邻轮次，旧轮次缺快照不推定变更', async t => {
  const { root, state, refresh } = await mount(t, 'operator')
  const before = { ...returned, action: 'submit', version: 2, correctionItems: undefined,
    submission: { materialRevision: 1, attachments: [
      { id: '1', kind: 'filing_form' }, { id: '2', kind: 'classification_report' },
    ] } }
  state.detail.status = 'pending_initial'
  state.detail.allowedActions = []
  state.detail.version = 6
  state.events = [{ ...before, version: 6, correctionResponse: { returnVersion: 4, answers: [
    { itemIndex: 1, reply: '已补依据' }, { itemIndex: 0, reply: '已核地址' },
  ] }, submission: { materialRevision: 3, attachments: [
    { id: '3', kind: 'filing_form' }, { id: '2', kind: 'classification_report' }, { id: '4', kind: 'supporting' },
  ] } }, returned, before, { ...before, version: 1, submission: undefined }]
  await refresh()
  assert.match(text(root), /备案表第 2 页.*已核地址.*定级报告第 3 页.*已补依据/su)
  const summaries = nodes(root).filter(node => node.tag === 'p').map(text)
    .filter(value => value.startsWith('送审材料'))
  assert.equal(summaries.length, 2)
  assert.match(summaries[0], /替换备案表、沿用定级报告、新增其他材料/u)
  assert.match(summaries[1], /备案表、定级报告/u)
  assert.doesNotMatch(summaries[1], /新增|沿用|替换|移除/u)
})

test('重复和超长的公开要求不送出，按字符接受边界长度，移除后只发布有效项', async t => {
  const { all, button, state, submit, root } = await mount(t, 'institution', true)
  button('退回补正').props.onClick()
  await nextTick()
  button('添加补正项').props.onClick()
  button('添加补正项').props.onClick()
  await nextTick()
  const [note, first, second] = all('textarea')
  const [target, other] = all('input').filter(node => node.props.placeholder?.includes('备案表'))
  note.props['onUpdate:modelValue']('请补正')
  target.props['onUpdate:modelValue']('表一')
  other.props['onUpdate:modelValue'](' 表一 ')
  first.props['onUpdate:modelValue']('核对全称')
  second.props['onUpdate:modelValue'](' 核对全称 ')
  await nextTick()
  assert.match(text(root), /重复/)
  await submit()
  assert.equal(state.writes.length, 0)
  button('移除此项').props.onClick()
  await nextTick()
  target.props['onUpdate:modelValue']('表'.repeat(81))
  await submit()
  assert.equal(state.writes.length, 0)
  target.props['onUpdate:modelValue']('𠮷'.repeat(80))
  first.props['onUpdate:modelValue']('核'.repeat(501))
  await submit()
  assert.equal(state.writes.length, 0)
  first.props['onUpdate:modelValue']('核'.repeat(500))
  await submit()
  assert.deepEqual(state.writes[0][1].correctionItems, [{ target: '𠮷'.repeat(80), requirement: '核'.repeat(500) }])
})

test('报告退回沿用单条意见协议，不出现备案补正项或携带备案字段', async t => {
  const { all, button, submit, state } = await mount(t, 'admin', true, 'reports')
  button('退回补正').props.onClick()
  await nextTick()
  assert.equal(button('添加补正项'), undefined)
  all('textarea')[0].props['onUpdate:modelValue']('补齐报告')
  await submit()
  assert.deepEqual(state.writes, [['/api/v1/reports/case-a/review-actions',
    { expectedVersion: 5, decision: 'return_for_correction', comment: '补齐报告' }]])
})

test('有逐项要求但轮次缺失、超前或最新记录已提交时，不能回退为免答复重提', async t => {
  const { all, button, refresh, state } = await mount(t, 'operator')
  for (const latest of [{ ...returned, version: undefined }, { ...returned, version: 6 },
    { ...returned, action: 'submit', toStatus: 'pending_initial', correctionItems: undefined }]) {
    state.events = [latest, returned]
    await refresh()
    assert.equal(all('textarea').length, 0)
    assert.equal(button('重新提交').props.disabled, true)
    button('重新提交').props.onClick()
    assert.equal(all('dialog').some(node => node.open), false)
  }
})

test('已成功读取空历史的旧办件允许重提，读取失败依然暂停', async t => {
  const { state, refresh, button, submit } = await mount(t, 'operator')
  state.events = undefined
  await refresh()
  assert.ok(button('重新提交').props.disabled)
  state.events = 'malformed'
  await refresh()
  assert.ok(button('重新提交').props.disabled)
  state.events = []
  await refresh()
  assert.equal(button('重新提交').props.disabled, false)
  button('重新提交').props.onClick()
  await nextTick()
  await submit()
  assert.deepEqual(state.writes, [['/api/v1/operator/filings/case-a/submit?organization=unit', { expectedVersion: 5 }]])
})

const taskId = '31313131-aaaa-4111-8111-000000000001'
const handoffId = '31313131-bbbb-4111-8111-000000000002'

test('运营者已退回原办件即使直链残留旧清单也只提交逐项答复，不再发送 handoffId/taskId 并明确说明忽略', async t => {
  const { router, all, button, submit, state, root } = await mount(t, 'operator')
  await router.push({ path: '/operator/filings/case-a', query: { organization: 'unit', handoffId, taskId, extra: 'x' } })
  await setImmediate()
  assert.match(text(root), /当前原办件不是尚未提交的首次草稿，已忽略 URL 中残留的旧送审清单引用.*退回补正时仅提交逐项答复/)
  assert.doesNotMatch(text(root), /提交后将关联所选送审清单/)
  for (const input of all('textarea')) input.props['onUpdate:modelValue']('已按要求换件')
  await nextTick()
  button('重新提交').props.onClick()
  await nextTick()
  const dialog = text(all('dialog').find(node => node.open))
  assert.match(dialog, /将一并送审 2 项补正答复/)
  assert.doesNotMatch(dialog, /关联.*清单/u)
  assert.equal(state.writes.length, 0)
  await submit()
  assert.deepEqual(state.writes, [['/api/v1/operator/filings/case-a/submit?organization=unit',
    { expectedVersion: 5, correctionResponse: { returnVersion: 4, answers: [
      { itemIndex: 0, reply: '已按要求换件' }, { itemIndex: 1, reply: '已按要求换件' },
    ] } }]])
  assert.equal('taskId' in state.writes[0][1] || 'handoffId' in state.writes[0][1], false)
})

test('已提交原办件忽略损坏旧清单引用仍可重提；机构端忽略清单参数', async t => {
  for (const audience of ['operator', 'institution']) {
    await t.test(audience, async child => {
      const { router, button, state, refresh, submit, root } = await mount(child, audience)
      state.events = [{ ...returned, correctionItems: undefined }]
      await refresh()
      const query = audience === 'operator' ? { organization: 'unit', taskId } : { institution: 'org', taskId, handoffId }
      await router.push({ path: '/' + audience + '/filings/case-a', query })
      await setImmediate()
      if (audience === 'operator') {
        assert.match(text(root), /已忽略 URL 中残留的旧送审清单引用/)
        assert.equal(button('重新提交').props.disabled, false)
        button('重新提交').props.onClick()
        await nextTick()
        await submit()
        assert.deepEqual(state.writes, [['/api/v1/operator/filings/case-a/submit?organization=unit', { expectedVersion: 5 }]])
      } else {
        assert.equal(button('重新提交').props.disabled, false)
        button('重新提交').props.onClick()
        await nextTick()
        await submit()
        assert.deepEqual(state.writes, [['/api/v1/institution/filings/case-a/submit?institution=org',
          { expectedVersion: 5 }]])
      }
    })
  }
})

test('同类附件有多份时按整组对照，不因顺序变化误报或漏掉第一份替换', async () => {
  const { filingReviewRounds } = await import('../src/lib/filingCorrections.ts')
  const events = [['c', 'b'], ['a', 'b'], ['b', 'a']].map(ids => ({
    action: 'submit', submission: { attachments: ids.map(id => ({ id, kind: 'supporting' })) },
  }))
  assert.deepEqual(filingReviewRounds(events).map(r => r.materialSummary),
    ['替换其他材料', '沿用其他材料', '其他材料'])
})

test('公开事项内容或发生时间改变即使版本相同也不沿用旧答复', async t => {
  const { all, button, refresh, state } = await mount(t, 'operator')
  for (const event of [
    { ...returned, correctionItems: [...correctionItems].reverse() },
    { ...returned, occurredAt: '2026-12-21T00:00:00Z' },
  ]) {
    for (const answer of all('textarea')) answer.props['onUpdate:modelValue']('原答复')
    await nextTick()
    assert.equal(button('重新提交').props.disabled, false)
    state.events = [event]
    await refresh()
    assert.equal(button('重新提交').props.disabled, true)
  }
})

test('原办件只在用户逐项确认后带入空白答复，拒绝覆盖手填，也不自动提交', async t => {
  const { button, all, state, submit } = await mount(t, 'operator', false, 'filings', true)
  const [first, second] = all('textarea')
  assert.ok(button('确认带入第 1 项'))
  assert.ok(button('重新提交').props.disabled)
  first.props['onUpdate:modelValue']('手填的地址说明')
  await nextTick()
  assert.ok(button('确认带入第 1 项').props.disabled)
  button('确认带入第 1 项').props.onClick()
  button('确认带入第 2 项').props.onClick()
  await nextTick()
  assert.equal(button('重新提交').props.disabled, false)
  second.props['onUpdate:modelValue']('确认后调整的说明')
  await nextTick()
  assert.equal(state.writes.length, 0)
  button('重新提交').props.onClick()
  await nextTick()
  await submit()
  assert.deepEqual(state.writes[0][1].correctionResponse, {
    returnVersion: 4, answers: [
      { itemIndex: 0, reply: '手填的地址说明' },
      { itemIndex: 1, reply: '确认后调整的说明' },
    ],
  })
})

test('运营者原案换件后保留手动送审件核验入口，机构与监管详情不显示', async t => {
  for (const audience of ['operator', 'institution', 'admin']) {
    await t.test(audience, async child => {
      const { root, state, all } = await mount(child, audience)
      if (audience === 'operator') {
        all('input').find(node => node.props.type === 'file').files = [new File(['x'], '换件.pdf')]
        await all('form').find(node => node.props.class === 'scoped-upload')
          .props.onSubmit({ preventDefault: () => {} })
        await setImmediate()
      }
      const checks = nodes(root).filter(node => node.props['aria-label'] === '送审件核验')
      assert.equal(checks.length, audience === 'operator' ? 1 : 0)
      assert.deepEqual(state.writes.map(write => write[1]), audience === 'operator' ? ['upload'] : [])
    })
  }
})
