import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { build } from 'vite'
import { createRenderer, h, ref } from 'vue'

const output = await build({
  configFile: false,
  logLevel: 'silent',
  plugins: [vue()],
  build: {
    write: false, minify: false,
    lib: {
      entry: fileURLToPath(new URL('../src/components/PrecheckPanel.vue', import.meta.url)),
      formats: ['es'],
    },
    rollupOptions: { external: ['vue'] },
  },
})
const code = output[0].output.find(entry => entry.type === 'chunk').code
  .replace(/from ["']vue["']/g, `from '${import.meta.resolve('vue')}'`)
const { default: PrecheckPanel } = await import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))

/**
 * 用途 为实际 Vue 组件保留可查询元素、属性和文本的轻量渲染树。
 * 参数 type 为节点类型，text 为文本节点内容。
 * 返回值 带可更新父节点和子节点记录的渲染节点。
 */
function element(type, text = '') {
  const node = { type, text, props: {}, children: [], parent: null, scrollWidth: 800, clientWidth: 800 }
  node.querySelector = selector => selector === '[aria-current="step"]'
    ? find(node, child => child.props['aria-current'] === 'step') : null
  node.focus = () => { node.focused = true }
  return node
}

/**
 * 用途 模拟渲染器移除或移动子项时与原父节点断开关系。
 * 参数 node 为需解绑的渲染节点。
 * 返回值 无。
 */
function detach(node) {
  if (node.parent) node.parent.children.splice(node.parent.children.indexOf(node), 1)
  node.parent = null
}

const renderer = createRenderer({
  createElement: element,
  createText: text => element('#text', text),
  createComment: () => element('#comment'),
  patchProp: (node, key, previous, value) => {
    node.props[key] = value
    if (key === 'id') node.id = value
  },
  setText: (node, text) => { node.text = text },
  setElementText: (node, text) => { node.children = []; node.text = text },
  parentNode: node => node.parent,
  nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1] ?? null,
  insert: (node, parent, anchor) => {
    detach(node)
    parent.children.splice(anchor ? parent.children.indexOf(anchor) : parent.children.length, 0, node)
    node.parent = parent
  },
  remove: detach,
})

/**
 * 用途 在实际渲染树中查找满足用户界面条件的元素。
 * 参数 node 为查询根节点，matches 为元素条件。
 * 返回值 第一个符合条件的元素，没有时为空。
 */
function find(node, matches) {
  if (matches(node)) return node
  return node.children.map(child => find(child, matches)).find(Boolean)
}

/**
 * 用途 展平渲染文本，供断言用户可看到的结果。
 * 参数 node 为要展开的渲染节点。
 * 返回值 当前节点及其所有子元素的文本。
 */
function readableText(node) {
  return node.text + node.children.map(readableText).join('')
}

const path = '/filings/filing-test'
const job = {
  id: 'batch/test', status: 'succeeded', stale: false,
  stageDurationsMs: { queued: 500, materials: 1200, deepseek: 4500, deepseek_compare: 2000, deepseek_summary: 900 },
}
const deepseek = {
  stage: 'deepseek', requestCount: 3,
  items: [
    { id: 'code', title: '文档识别', executor: 'code', status: 'checked', requestCount: 0 },
    { id: 'reused', title: '材料对照', action: 'reused_cross_material', executor: 'code', requestCount: 0 },
    { id: 'ai', title: '系统名称', action: 'field', executor: 'ai', status: 'sent', requestCount: 2,
      callIds: ['call-first', 'call-retry'] },
    { id: 'old', title: '旧批次字段', executor: 'unknown', status: 'checked' },
  ],
  publishedResults: [
    { id: 'published', title: '系统名称发布结论', executor: 'unknown', status: 'checked' },
  ],
  requests: [
    { id: 'call-first', stage: 'deepseek', ruleIds: ['system_information'], outcome: 'timeout', durationMs: 800,
      attempt: 1, validation: 'absent' },
    { id: 'call-retry', stage: 'deepseek', ruleIds: ['system_information'], outcome: 'success', durationMs: 1250,
      attempt: 2, retryReason: 'timeout', validation: 'evidence_needs_review', contentAvailable: true,
      returned: [{ ruleId: 'system_information', field: 'system_name', status: 'manual', kind: 'pending',
        findingCount: 1 }] },
    { id: 'call-other', stage: 'deepseek', ruleIds: ['system_information'], outcome: 'success', durationMs: null,
      validation: 'valid', returned: [{ ruleId: 'system_information', status: 'pass', findingCount: 0 }] },
  ],
}

/**
 * 用途 在隔离的渲染树装载实际预审面板。
 * 参数 t 为当前测试上下文，component 为面板或需更新属性的父组件。
 * 返回值 用来查找控件的渲染根节点。
 */
function mountPanel(t, component = PrecheckPanel) {
  const root = element('root')
  const app = renderer.createApp(component, { path, revision: '1' })
  app.component('RouterLink', { render: () => null })
  app.mount(root)
  t.after(() => app.unmount())
  return root
}

/**
 * 用途 查找指定阶段的原生展开按钮。
 * 参数 root 为渲染根节点，stage 为时间线阶段标识。
 * 返回值 阶段按钮，无匹配元素时为空。
 */
function stageButton(root, stage) {
  const row = find(root, node => node.props['data-stage'] === stage)
  return row && find(row, node => node.type === 'button')
}

test('各时间线节点可展开，逐项只显示服务端归属的请求次数与实际回执', async t => {
  t.mock.method(globalThis, 'fetch', async url => {
    if (url === '/api/v1' + path + '/prechecks/latest') return Response.json(job)
    if (url === `/api/v1${path}/prechecks/batch%2Ftest/stage-detail/call-retry?stage=deepseek`) {
      return Response.json({
        validation: 'evidence_needs_review',
        content: { request: [{ role: 'user', text: '实际送审材料' }], response: '<script>实际回复</script>' },
      })
    }
    const stage = new URL(url, 'https://fixture.invalid').searchParams.get('stage')
    assert.equal(url, `/api/v1${path}/prechecks/batch%2Ftest/stage-detail?stage=${stage}`)
    return Response.json(stage === 'deepseek' ? deepseek : { stage, requestCount: 0, items: [], requests: [] })
  })
  const root = mountPanel(t)
  await setImmediate()

  for (const [stage, label] of [['queued', '首次排队'], ['materials', '读取材料'], ['deepseek', '独立审核'],
    ['deepseek_compare', '跨材料核对'], ['deepseek_summary', '汇总终审']]) {
    const button = stageButton(root, stage)
    assert.ok(button, `${label}应通过原生按钮打开明细`)
    assert.equal(button.props['aria-expanded'], false)
    button.props.onClick()
    await setImmediate()
    assert.equal(button.props['aria-expanded'], true)
    const panel = find(root, node => node.props.id === button.props['aria-controls'])
    assert.match(readableText(panel), new RegExp(label))
    if (stage !== 'deepseek') continue

    const aiRow = find(panel, node => node.type === 'li' && readableText(node).includes('系统名称'))
    assert.match(readableText(aiRow), /系统名称.*逐字段审核.*AI.*已发送.*2 次.*call-first.*call-retry/s)
    assert.ok(find(aiRow, node => node.type === 'button' && readableText(node) === '下载该条记录'), '逐项记录应提供合并下载按钮')
    assert.doesNotMatch(readableText(aiRow), /call-other/)
    assert.ok(find(panel, node => node.type === 'button' && readableText(node) === '下载节点明细'), '阶段明细应提供下载按钮')
    const jump = find(aiRow, node => node.type === 'button' && readableText(node) === 'call-retry')
    assert.ok(jump, '可以通过请求编号直接定位对应回执')
    jump.props.onClick()
    const focusedRequest = find(panel, node => node.props.id === jump.props['aria-controls'])
    assert.equal(focusedRequest.focused, true)
    await setImmediate()
    assert.match(readableText(focusedRequest), /实际送审材料.*<script>实际回复<\/script>/s)
    assert.equal(find(focusedRequest, node => node.type === 'script'), undefined)
    assert.ok(find(focusedRequest, node => node.type === 'button' && readableText(node) === '下载调用正文'), '调用正文应提供下载按钮')
    assert.match(readableText(focusedRequest), /call-retry.*第 2 次/s)
    assert.match(readableText(panel), /材料对照.*复用代码预核结果/s)
    assert.match(readableText(panel), /文档识别.*代码.*0 次.*AI 请求记录 · 3 次/s)
    assert.match(readableText(panel), /第 2 次.*1\.25 秒.*超时.*证据待复核/s)
    assert.match(readableText(panel), /system_name.*待人工核验.*待核验.*结构化发现 1 条/s)
    assert.match(readableText(panel), /call-other.*耗时未记录.*结构化发现 0 条/s)
    assert.match(readableText(panel), /旧批次字段.*来源未记录.*次数未记录/s)
    assert.match(readableText(panel), /已发布结论.*系统名称发布结论.*已检查/s)
  }
})



test('建议补正用一句话概括主要缺件，保留其他缺陷和待核明细', async t => {
  const confirmedIssues = [
    { issueId: 'a', status: 'confirmed', message: '表二缺少1张' },
    { issueId: 'b', status: 'confirmed', message: '表三缺少1张' },
    { issueId: 'c', status: 'confirmed', ruleId: 'object_number',
      message: '本批表一声明3个定级对象，实际定位表二2张、表三2张、定级报告1份，实际数量和本次声明不符' },
    { issueId: 'd', status: 'confirmed', message: '定级日期前后不一致' },
  ]
  const recommendation = {
    action: 'correct', summary: '已确认表二缺少1张、表三缺少1张，需人工核实名录，材料审核覆盖情况待核实。',
    confirmedIssues, confirmedIssueCount: 4, pendingIssueCount: 1,
    pendingIssues: [{ issueId: 'e', status: 'pending', message: '单位名录待核实' }],
  }
  t.mock.method(globalThis, 'fetch', async () => Response.json({ ...job, recommendation }))
  const root = mountPanel(t)
  await setImmediate()
  const panel = find(root, node => node.props['aria-labelledby'] === 'precheck-advice-title')
  assert.equal(readableText(find(panel, node => node.type === 'p')),
    '本次申报 3 个定级对象，请补齐表二 1 张、表三 1 张、定级报告 2 份。')
  assert.match(readableText(panel), /定级日期前后不一致/)
  assert.match(readableText(panel), /单位名录待核实/)
  assert.match(readableText(panel), /已确认 4 个问题.*待核实 1 个事项/)
})

test('补正首句不重复列举，不把数量超额、未确认事项写成缺件', async t => {
  const cases = [
    {
      problems: ['本批表一声明2个定级对象，实际定位表二1张、表三1张、定级报告1份，实际数量和本次声明不符'],
      expected: '本次申报 2 个定级对象，请补齐表二 1 张、表三 1 张、定级报告 1 份。',
    },
    {
      problems: ['本批表一声明2个定级对象，实际定位表二3张、表三2张、定级报告2份，实际数量和本次声明不符'],
      expected: '表二、表三或定级报告的数量与申报对象数不符，请核对申报数量和材料归属。',
    },
    {
      problems: ['表六月增长量未填写。请核对附件。', '表六月增长量未填写', '定级日期不一致'],
      expected: '表六月增长量未填写，定级日期不一致，请核对并更正。',
    },
    {
      problems: [], missingMaterials: ['定级报告', '定级报告'],
      expected: '备案材料不齐，请补交定级报告。',
    },
  ]
  let recommendation
  t.mock.method(globalThis, 'fetch', async () => Response.json({ ...job, recommendation }))
  for (const { problems, missingMaterials, expected } of cases) {
    recommendation = {
      action: 'correct', missingMaterials,
      confirmedIssues: problems.map((message, i) => ({ status: 'confirmed', issueId: String(i), message })),
      pendingIssues: [{ status: 'pending', issueId: 'p', message: '拓扑设备名称待核实' }],
    }
    const root = mountPanel(t)
    await setImmediate()
    const panel = find(root, node => node.props['aria-labelledby'] === 'precheck-advice-title')
    assert.equal(readableText(find(panel, node => node.type === 'p')), expected)
  }
})

for (const status of ['running', 'succeeded']) {
  test(`预审 ${status} 保留数量和明细入口，首次渲染全部折叠`, async t => {
    const coverage = { status: 'partial', gaps: [{ reason: '缺少原文' }],
      comprehensive: { status: 'partial', reviewed: 3, unresolved: 1, published: true } }
    const data = { ...job, status, progressStage: 'deepseek', coverage,
      initialReview: { coverage, confirmedIssues: [{ issueId: '1', message: '日期不符' }] },
      materialReviews: [{ attachmentId: 'a', fileName: '报告.docx', status: 'reviewed' }],
      materialReviewTotal: 1, recommendation: { action: 'manual_review', incomplete: true } }
    t.mock.method(globalThis, 'fetch', async () => Response.json(data))
    const root = mountPanel(t)
    await setImmediate()
    const titles = status === 'running'
      ? ['已核回执', '已确认缺陷', '待核范围', '逐份审核记录']
      : ['逐份审核记录', '本批审核范围不完整', '待核验范围', '查看涉及的规则和必传材料']
    for (const title of titles) {
      const summary = find(root, n => n.type === 'summary' && readableText(n).includes(title))
      assert.ok(summary, title)
      assert.equal(summary.parent.type, 'details')
      assert.ok(summary.parent.props.open == null || summary.parent.props.open === false, title)
    }
    assert.match(readableText(root), status === 'running' ? /待核范围 · 1 处/ : /待核验范围 · 1 处/)
  })
}

test('分别标明基础规则、终审卡片、字段处理和跨章复核的统计口径', async t => {
  const coverage = {
    status: 'partial', conclusions: [{ conclusion: 'pending', reviewKind: 'material' }],
    ruleExecutions: [{ ruleId: 'assets', title: '资产', status: 'checked' }],
    subchecks: [{ ruleId: 'assets', key: 'cloud', status: 'not_applicable', title: '上云' }],
    comprehensive: { status: 'partial', reviewed: 2, unresolved: 1,
      relationTotal: 2, relationChecked: 1, relationPending: 0, published: true },
  }
  t.mock.method(globalThis, 'fetch', async () => Response.json({ ...job, coverage }))
  const root = mountPanel(t)
  await setImmediate()
  const text = readableText(root)
  assert.match(text, /基础规则/)
  assert.match(text, /终审卡片/)
  assert.match(text, /字段已处理\s*1\s*\/\s*1/)
  assert.match(text, /跨章复核.*未完成 1/)
})

test('阶段计时与并行模型调用跨度分开，视觉返回成功的待核证据仍可见', async t => {
  const stage = 'deepseek_vision'
  const current = { ...job, reviewStages: [
    { stage, label: '图像核验', status: 'completed', durationMs: 15593, imageCount: 3 },
  ] }
  t.mock.method(globalThis, 'fetch', async url => {
    if (url.endsWith('/latest')) return Response.json(current)
    return Response.json({ stage, items: [], requestCount: 1, kindSpanMs: { vision: 6622 },
      requests: [{ id: 'call-image', stage, outcome: 'success', kind: 'vision',
        durationMs: 5419, validation: 'evidence_needs_review' }] })
  })
  const root = mountPanel(t)
  await setImmediate()
  assert.match(readableText(root), /阶段用时.*并行/u)
  assert.match(readableText(root), /图像.*证据/u)
  const button = stageButton(root, stage)
  button.props.onClick()
  await setImmediate()
  const detail = find(root, node => node.props.id === button.props['aria-controls'])
  assert.match(readableText(detail), /调用跨度.*图像核验.*6\.622 秒/u)
  assert.match(readableText(detail), /已获得响应.*证据待复核/u)
})

test('节点回执分清模型提取和本地验收，格式修复不显示为问题条数', async t => {
  t.mock.method(globalThis, 'fetch', async url => {
    if (url.endsWith('/latest')) return Response.json(job)
    return Response.json({ ...deepseek, requests: [{
      id: 'trace', stage: 'deepseek', outcome: 'success', durationMs: 100,
      returned: [
        { receiptType: 'json_root_recovery', status: 'recovered', ruleId: '' },
        { receiptType: 'vision_extraction', status: 'observed', ruleId: 'assets',
          field: 'topology_visual_links', findingCount: 9 },
        { receiptType: 'vision_dimension', status: 'returned', reportedStatus: 'match', ruleId: 'assets',
          field: 'topology_visual_deployment', findingCount: 1 },
        { receiptType: 'vision_validation', status: 'insufficient_evidence', ruleId: 'assets',
          field: 'topology_visual_links', findingCount: 5 },
      ],
    }] })
  })
  const root = mountPanel(t)
  await setImmediate()
  stageButton(root, 'deepseek').props.onClick()
  await setImmediate()
  const rows = find(root, node => node.props['aria-label'] === '实际返回的核验结果')
  assert.match(readableText(rows), /JSON.*补齐/u)
  assert.match(readableText(rows), /模型提取.*连线.*9 条/u)
  assert.match(readableText(rows), /模型判断.*部署.*一致/u)
  assert.match(readableText(rows), /本地验收.*连线.*证据不足.*5 条/u)
  assert.doesNotMatch(readableText(rows), /结构化发现|topology_visual_/u)
})
