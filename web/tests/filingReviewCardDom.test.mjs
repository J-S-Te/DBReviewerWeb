import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { setImmediate } from 'node:timers/promises'
import test from 'node:test'
import { createRenderer, h, reactive } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'

const catalog = [{ ruleId: 'responsible_person', title: '主管人员', method: '人工复核' }]
const cases = [
  ['assets', '被测对象资产', '拓扑设备和连线待核'],
  ['unit_information', '单位信息', '表一 01 单位名录待核'],
  ['carried_data', '承载数据准确性', '表六张数待核'],
  ['business_description', '业务描述准确性', '模型返回格式无效，待人工复核'],
]

/**
 * 用途 组成 Vue 渲染后的实际节点树，供 Node 测试查询组件输出。
 * 参数 tag、text 为节点标签和值。
 * 返回值 可被 Vue 插入、移除、更新且能查询的模拟 DOM 节点。
 */
function hostNode(tag, text = '') {
  return {
    tag, text, props: {}, children: [], parent: null, style: {},
    get options() { return this.children },
    get textContent() { return this.text + this.children.map(node => node.textContent).join('') },
    querySelector() { return null },
    querySelectorAll() { return [] },
    getBoundingClientRect() { return { top: 0, bottom: 500 } },
    listeners: {},
    /**
     * 用途 捕获 Vue 表单指令绑定的输入事件。
     * 参数 name、callback 为事件名称和处理函数。
     * 返回值 无。
     */
    addEventListener(name, callback) { this.listeners[name] = callback },
    removeEventListener() {},
    /**
     * 用途 让表单指令在焦点切换后更新已清空的搜索条件。
     * 参数 无。
     * 返回值 模拟文档。
     */
    getRootNode() { return document },
    /**
     * 用途 记录工作台以模态方式打开对话框。
     * 参数 无。
     * 返回值 无。
     */
    showModal() { this.open = true },
    /**
     * 用途 读取组件写入的结论标识。
     * 参数 name 为属性名称。
     * 返回值 挂载结果对应的属性值。
     */
    getAttribute(name) { return this.props[name] },
    /**
     * 用途 记录重点定位后获得键盘焦点的卡片。
     * 参数 无。
     * 返回值 无。
     */
    focus() { this.focused = true },
    /**
     * 用途 记录请求滚动到视口的结论。
     * 参数 无。
     * 返回值 无。
     */
    scrollIntoView() { this.scrolled = true },
  }
}

/**
 * 用途 从 Vue 挂载结果查找符合条件的节点。
 * 参数 node、matches 为根节点及匹配规则。
 * 返回值 满足条件的渲染节点，按树内顺序排列。
 */
function hostFind(node, matches) {
  return [...(matches(node) ? [node] : []), ...node.children.flatMap(child => hostFind(child, matches))]
}

/**
 * 用途 加载项目 Vue 组件及模板，直接使用发布时的 SFC 编译。
 * 参数 internals 指定是否恢复内部导出，source 为待挂载的工作台或管理页源文件。
 * 返回值 可挂载的 Vue 组件。
 */
async function workbench(internals, source = '../src/components/FilingMaterialReview.vue') {
  const entry = fileURLToPath(new URL(source, import.meta.url))
  const web = fileURLToPath(new URL('../', import.meta.url))
  const buildResult = await build({
    root: web, configFile: false, plugins: [vue()], logLevel: 'silent',
    resolve: internals ? { alias: {
      '../lib/filingReviewVisibility': fileURLToPath(new URL('./fixtures/filingReviewVisibility.mjs', import.meta.url)),
    } } : {},
    build: {
      write: false, lib: { entry, formats: ['es'] },
      rollupOptions: {
        external: ['vue', 'vue-router'],
        output: { paths: { vue: import.meta.resolve('vue'), 'vue-router': import.meta.resolve('vue-router') } },
      },
    },
  })
  const [bundle] = Array.isArray(buildResult) ? buildResult : [buildResult]
  const { code } = bundle.output.find(chunk => chunk.type === 'chunk' && chunk.isEntry)
  return (await import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))).default
}

/**
 * 用途 复用工作台与纠偏样本列表的组件测试渲染器。
 * 参数 无。
 * 返回值 挂载至测试节点的 Vue 渲染器。
 */
function reviewRenderer() {
  return createRenderer({
    createElement: tag => hostNode(tag), createText: text => hostNode('#text', text),
    createComment: () => hostNode('#comment'),
    setText(node, text) { node.text = text },
    setElementText(node, text) { node.children = []; node.text = text },
    patchProp(node, key, _old, value) {
      node.props[key] = value
      if (key === 'value') node._value = node.value = value
    },
    parentNode: node => node.parent,
    nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1],
    insert(node, parent, before) {
      node.parent = parent
      parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node)
    },
    remove(node) { node.parent?.children.splice(node.parent.children.indexOf(node), 1) },
  })
}

test('默认只允许下载结论清单，并导出当前范围的审核结果', context => verifyWorkbench(context, false))
test('恢复导出时保留历史批次、图文核对与人审操作', context => verifyWorkbench(context, true))

/**
 * 用途 用同一组审阅材料验证发布界面和恢复内部导出后的交互。
 * 参数 context 为测试上下文，internals 指定是否恢复内部导出。
 * 返回值 工作台交互断言完成的异步任务。
 */
async function verifyWorkbench(context, internals) {
  const Review = await workbench(internals)
  const form = { id: 'form', fileName: '辅助原件.txt', kind: 'filing_document' }
  const receipt = { ruleId: 'responsible_person', key: 'core_person', status: 'checked', title: '已核对负责人' }
  const coverage = {
    ruleExecutions: cases.map(([ruleId, title]) => ({ ruleId, title })),
    subchecks: [receipt, {
      ruleId: 'assets', key: 'topology_ocr_labels', status: 'insufficient_evidence', message: cases[0][2],
    }, { ruleId: 'object_number', key: 'filing_table_6_count', status: 'issue_found', message: cases[2][2] }],
    gaps: [{ subcheckRuleId: 'business_description', reason: cases[3][2] }],
  }
  const issues = [{ issueId: 'unit', ruleId: 'unit_information', status: 'confirmed',
    source: 'local_rules', message: cases[1][2] }]
  const reportText = Promise.withResolvers()
  const writes = []
  const opinions = new Map()
  const batchWrites = []
  const issueWrites = []
  let batchConflict = false
  let pageRevision = 1
  context.mock.method(globalThis, 'fetch', async (url, options) => {
    const path = new URL(url, 'http://fixture.test').pathname
    if (path.endsWith('/prechecks/review')) return Response.json({ items: catalog, materialRevision: 1 })
    if (path.endsWith('/issues') && options.method === 'POST') {
      const body = JSON.parse(options.body)
      issueWrites.push(body)
      const item = { issueId: 'manual', ruleId: body.ruleId, status: 'confirmed', kind: 'defect',
        source: 'human', message: body.message, review: { decision: 'confirmed', version: 1 } }
      issues.push(item)
      return Response.json(item, { status: 201 })
    }
    if (path.endsWith('/issues/unit/review') && options.method === 'PUT') {
      const body = JSON.parse(options.body)
      issueWrites.push(body)
      issues[0].review = { ...body, version: body.expectedVersion + 1 }
      return Response.json(issues[0])
    }
    if (path.endsWith('/issues')) return Response.json({ items: issues, available: true, materialRevision: 1 })
    if (path.endsWith('/material-comparison')) return Response.json({ open: [], fixed: [], introduced: [] })
    if (path.endsWith('/text')) {
      if (path.includes('/attachments/report/') && !new URL(url, 'http://fixture.test').searchParams.has('layout')) return reportText.promise
      if (path.includes('/attachments/cover/')) return Response.json({ items: [{
        fileName: '合成备案表.doc', category: 'filing_form',
        sections: [{ title: '材料正文', paragraphs: ['其他段落', '独立证据 1'], paragraphNumbers: [1, 446] }],
      }] })
      return Response.json({ items: [] })
    }
    if (path.endsWith('/conclusions')) {
      return Response.json({ items: (coverage.conclusions ?? []).map(item => ({
        ...item, ...opinions.get(item.id),
      })), available: Boolean(coverage.conclusions), materialRevision: pageRevision })
    }
    if (path.endsWith('/reviews/batch-confirm')) {
      const body = JSON.parse(options.body)
      batchWrites.push({ path, method: options.method, ...body })
      if (batchConflict) return Response.json({ message: '批次已更新' }, { status: 409 })
      const items = body.conclusionIds.map(id => {
        const record = { effectiveConclusion: 'checked', review: { conclusionId: id, decision: 'checked',
          remark: body.comment, version: 1, reviewer: '合成审核员', reviewedAt: '2026-01-01T12:00:00Z' } }
        opinions.set(id, record)
        return { id, ...record }
      })
      return Response.json({ items })
    }
    if (path.endsWith('/review') && path.includes('/conclusions/')) {
      const id = decodeURIComponent(path.split('/').at(-2))
      const body = JSON.parse(options.body)
      writes.push({ id, ...body })
      if (body.remark === '模拟保存失败') return Response.json({ message: '写入失败' }, { status: 409 })
      if (body.expectedVersion !== (opinions.get(id)?.review.version ?? 0)) {
        return Response.json({ code: 'filing_conclusion_review_conflict', message: '复核版本已更新' }, { status: 409 })
      }
      const record = { review: { conclusionId: id, reviewer: '合成审核员', reviewedAt: '2026-01-01T12:00:00Z',
        decision: body.decision, remark: body.remark, version: body.expectedVersion + 1 },
      effectiveConclusion: body.decision === 'confirmed' ? 'defect' : body.decision }
      opinions.set(id, record)
      return Response.json(record)
    }
    throw Error('Unexpected fetch ' + url)
  })
  const downloads = []
  const globals = {
    Document: class {}, ShadowRoot: class {},
    window: { confirm: () => true, setTimeout() {}, addEventListener() {}, removeEventListener() {} },
    document: { createElement: () => ({ click() { downloads.push(this.download) } }) },
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    requestAnimationFrame: () => 1, cancelAnimationFrame() {},
  }
  for (const [key, value] of Object.entries(globals)) globalThis[key] = value
  let csv
  context.mock.method(URL, 'createObjectURL', blob => { csv = blob.text(); return 'blob:audit-csv' })

  const renderer = reviewRenderer()
  const topologyComparisons = [
    { subject: '访问网关', field: 'topology_asset_identity', status: 'matched', message: '名称一致', evidence: [
      { attachmentId: form.id, fileName: form.fileName, kind: 'image',
        location: '第 11 段 · 内嵌图像 image1.png', quote: '原图 访问网关' },
      { attachmentId: form.id, fileName: form.fileName, location: '第 10 段', quote: 'R02 安全区部署访问网关' },
    ] },
    { subject: '协议转换器', field: 'topology_asset_identity', status: 'pending', message: '正文待核', evidence: [
      { attachmentId: form.id, fileName: form.fileName, kind: 'image',
        location: '第 11 段 · 内嵌图像 image1.png', quote: '原图 协议转换器' },
    ] },
  ]
  const props = reactive({ path: '/filings/synthetic', revision: '1', filingTitle: '合成备案', attachments: [form],
    coverage, checks: [
      { ruleId: 'responsible_person', status: 'manual', message: '' },
      { ruleId: 'assets', status: 'manual', message: '', topologyComparisons },
    ], jobId: 'job', canReviewIssues: true })
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/', component: { render: () => h(Review, props) } },
  ] })
  const root = hostNode('root')
  const app = renderer.createApp({ render: () => h(RouterView) }).use(router)
  context.after(() => {
    app.unmount()
    for (const key of Object.keys(globals)) delete globalThis[key]
  })
  await router.push('/')
  await router.isReady()
  app.mount(root)
  await setImmediate()
  const [all] = hostFind(root, node => node.tag === 'button' && node.textContent.startsWith('全部审核项'))
  assert.ok(all)
  await all.props.onClick()
  await setImmediate()

  const cards = hostFind(root, node => node.props['data-audit-rule'])
  for (const [ruleId, title, message] of cases) {
    assert.ok(cards.some(node => node.props['data-audit-rule'] === ruleId && node.textContent.includes(title) &&
      node.textContent.includes(message)), ruleId)
  }
  assert.match(root.textContent, /显示 \d+ 项结论/u)
  assert.match(root.textContent, /已通过 \d+ 项/u)
  const pendingButton = hostFind(root, node => node.props['data-conclusion'] === 'pending')[0]
  assert.ok(pendingButton)
  await pendingButton.props.onClick()
  await setImmediate()
  assert.ok(hostFind(root, node => node.props.class === 'review-filter-subrow').length, '选择待核实后显示待核原因细分')
  await pendingButton.props.onClick()
  await setImmediate()
  assert.equal(hostFind(root, node => node.props.class === 'review-filter-subrow').length, 0)
  const [inventory] = hostFind(root, node => node.tag === 'table' && node.props['aria-label'] === '拓扑资产与报告 R02 对照')
  assert.ok(inventory, '统一结论面板应展示后端已发布的拓扑资产明细')
  const [gateway] = hostFind(inventory, node => node.tag === 'tr' && node.textContent.includes('名称一致'))
  const [adapter] = hostFind(inventory, node => node.tag === 'tr' && node.textContent.includes('协议转换器'))
  assert.match(gateway.textContent, /原图 访问网关.*R02 安全区部署访问网关/u)
  assert.match(adapter.textContent, /原图 协议转换器.*暂无对应引文/u)
  if (!internals) {
    const actions = hostFind(root, node => node.tag === 'button' && node.textContent.includes('下载'))
    assert.deepEqual(actions.map(item => item.textContent.trim()), ['下载结论清单'])
    assert.ok(!actions[0].props.disabled)
    actions[0].props.onClick()
    assert.equal(downloads.length, 1)
    assert.match(downloads[0], /全部审核项-审核结论[.]csv$/u)
    const result = await csv
    assert.match(result, /审核项.*结论.*原因.*原件出处/u)
    assert.match(result, /合成备案.*全部审核项.*已通过项/u)
    assert.match(result, /表一 01 单位名录待核/u)
    return
  }

  const [download] = hostFind(root, node => node.tag === 'button' && node.props.title === '下载当前范围的批注和已保存的意见')
  assert.ok(download)
  download.props.onClick()
  const text = await csv
  assert.ok(text)
  for (const [, title, message] of cases) {
    assert.ok(text.split('\r\n').some(line => line.includes(title) && line.includes(message)), title)
  }

  const report = { id: 'report', fileName: '合成定级报告.doc', kind: 'classification_report' }
  const cover = { id: 'cover', fileName: '合成备案表.doc', kind: 'filing_form' }
  const supplement = { id: 'supplement', fileName: '合成补充材料.doc', kind: 'filing_form' }
  const diagramA = { ...topologyComparisons[0].evidence[0], visualRegionId: 'chart-a' }
  const diagramB = { ...diagramA, quote: '原图 协议转换器', visualRegionId: 'chart-b', location: '第 11 段 · 内嵌图像 image10.png' }
  const diagramC = { ...diagramA, visualRegionId: 'chart-c', location: '第 25 段 · 内嵌图像 image2.png' }
  const otherDiagram = { ...diagramC, location: '第 26 段 · 内嵌图像 image3.png', visualRegionId: 'chart-d' }
  const proof = Array.from({ length: 6 }, (_, index) => {
    const file = index === 0 ? cover : index === 5 ? supplement : report
    return { attachmentId: file.id, fileName: file.fileName, scopeId: file.kind,
      location: '第 ' + (index + 1) + ' 段', quote: '独立证据 ' + (index + 1) }
  })
  const published = { domain: 'system', domainLabel: '系统与资产', ruleIds: ['assets'], sources: ['覆盖回执'],
    conclusion: 'pending', checkKey: 'topology_asset_count', title: '拓扑资产数量的核验范围' }
  coverage.conclusions = [
    { ...published, id: 'chart-a', evidence: [diagramA], reason: [
      '暂无可复核的同设备、同范围图文数量证据',
      '拓扑图与报告 R02 的图文表述需核对：设备名称。请对照同图与报告正文确认。',
      '同图设备名称待核待人工核验',
    ].join('\n') },
    { ...published, id: 'chart-b', reason: '图乙数量待核', evidence: [diagramB] },
    { ...published, id: 'mixed', reason: '两处图源同时待核', evidence: [diagramC, otherDiagram] },
    { ...published, id: 'object', blocker: 'object', title: '对象待人工核对', checkKey: 'topology_ocr_labels',
      evidence: [], reason: '对象归属待确认' },
    { ...published, id: 'normal', title: '常规待核测试项', checkKey: 'topology_ocr_labels', reason: '需核对长证据',
      evidence: [...proof, { ...proof[0], quote: '同址对照摘录' }], citationPreview: { evidence: [{ ...proof[0], quote: '', previewText: proof[0].quote }, proof[1], proof[4], proof[2]] } },
    { ...published, id: 'seal', reviewCategory: 'routine_manual', title: '报告用章', ruleIds: ['seals'], checkKey: 'report_seal',
      reason: '报告盖章页需人工查验', evidence: [] },
    { ...published, id: 'total', reviewCategory: 'routine_manual', title: '历史累计待核', ruleIds: ['object_number'], checkKey: 'total_count',
      reason: '累计总数待人工核实', evidence: [] },
    { ...published, id: 'defect', title: '合成明确缺陷', conclusion: 'defect', checkKey: 'topology_ocr_labels',
      reason: '原件设备明确不一致', evidence: [] },
  ]
  coverage.conclusions.push({ id: 'comprehensive:review', domain: 'system', domainLabel: '系统信息与定级',
    ruleIds: ['protection_level'], sources: ['全面审核'], conclusion: 'pending', checkKey: 'business_grade',
    title: '业务信息等级与最终结论', reason: '两处表述可能相互矛盾，请对照原句复核。', evidence: [proof[1], proof[2]] })
  props.coverage = { ...coverage, comprehensive: { status: 'partial', reviewed: 5, unresolved: 1,
    limitations: ['服务中断后果缺少双边引文。'] } }
  props.attachments = [form, cover, report, supplement]
  props.checks = [{ ruleId: 'assets', status: 'manual', message: '', topologyComparisons: [
    { ...topologyComparisons[0], evidence: [diagramA, topologyComparisons[0].evidence[1]] },
    { ...topologyComparisons[1], subject: '待匹配终端', evidence: [{ ...diagramA, quote: '待匹配终端' }] },
    { ...topologyComparisons[1], evidence: [diagramB] },
    { ...topologyComparisons[0], subject: '暂无范围卡的交换机', evidence: [diagramC] },
  ] }]
  opinions.set('object', { effectiveConclusion: 'defect', review: { conclusionId: 'object',
    reviewer: '合成审核员', reviewedAt: '2026-01-01T12:00:00Z', decision: 'confirmed', version: 1, remark: '' } })
  props.jobId = 'job-compact'
  props.currentJob = true
  await setImmediate()
  const card = id => hostFind(root, node => node.props['data-audit-conclusion'] === id)[0]
  const button = (scope, label) => hostFind(scope, node => node.tag === 'button' &&
    node.textContent.trim() === label)[0]
  assert.match(card('chart-a').textContent, /访问网关/u)
  const [topologyHeader] = hostFind(card('chart-a'), node => node.tag === 'header')
  assert.match(topologyHeader.textContent, /部分待核.*拓扑资产图文核验/u)
  const [summary] = hostFind(card('chart-a'), node => node.tag === 'dl')
  assert.deepEqual(hostFind(summary, node => node.tag === 'dt').map(node => node.textContent),
    ['已核对设备', '设备名称待核', '数量缺证'])
  assert.deepEqual(hostFind(summary, node => node.tag === 'dd').map(node => node.textContent),
    ['访问网关', '待匹配终端', '暂无可复核的同设备、同范围图文数量证据'])
  assert.doesNotMatch(card('chart-a').textContent, /同图设备名称待核待人工核验/u)
  const [topologyDetails] = hostFind(card('chart-a'), node => node.tag === 'details')
  assert.equal(topologyDetails.props.open, undefined, '逐条引文仍折叠，概要默认可见')

  assert.doesNotMatch(card('chart-a').textContent, /协议转换器/u)
  assert.match(card('chart-b').textContent, /协议转换器/u)
  assert.doesNotMatch(card('chart-b').textContent, /访问网关/u)
  assert.match(root.textContent, /暂无范围卡的交换机/u)
  assert.doesNotMatch(card('mixed').textContent, /暂无范围卡的交换机/u)
  const chartText = topologyComparisons[0].evidence[1]
  const wordSource = { attachmentId: cover.id, fileName: cover.fileName }
  props.coverage.comprehensive.items = [
    { domain: 'topology', key: 'topology_visual_links', subject: '接入网关与业务服务器',
      status: 'pending', message: '连线端点待复核', evidence: [diagramA] },
    { domain: 'topology', key: 'topology_visual_containment', subject: '业务区包含存储区',
      status: 'checked', message: '归属一致', evidence: [diagramA, chartText, { ...chartText, quote: '区内包含存储区' }] },
    { domain: 'topology', key: 'topology_visual_nodes', subject: '全文检索服务',
      status: 'checked', message: '应用名称一致', evidence: [diagramB, chartText] },
    { domain: 'topology', key: 'topology_visual_boundary', subject: '两区边界',
      status: 'checked', message: '边界两侧均可定位', evidence: [
        { ...diagramA, ...wordSource }, { ...chartText, ...wordSource },
        { ...chartText, ...wordSource, quote: '该区与管理区之间有边界' },
      ] },
  ]
  await setImmediate()
  assert.match(card('chart-a').textContent, /连线.*待核实.*连线端点待复核/u)
  assert.match(card('chart-a').textContent, /包含关系.*已核对一致.*区内包含存储区/u)
  assert.doesNotMatch(card('chart-a').textContent, /全文检索服务|已核对设备/u)
  assert.match(card('chart-b').textContent, /全文检索服务.*应用名称一致/u)
  assert.doesNotMatch(card('chart-b').textContent, /连线端点待复核/u)
  const [firstFact] = hostFind(card('chart-a'), node => node.tag === 'tr' && node.props.class === 'topology-row')
  assert.match(firstFact.textContent, /待核实/u)
  const [ownerRow] = hostFind(root, node => node.tag === 'tr' && node.textContent.includes('边界两侧均可定位'))
  const factCitations = hostFind(ownerRow, node => node.tag === 'button')
  assert.equal(factCitations.length, 3, '同一段落的两段不同原文须分别可定位')
  assert.match(factCitations[2].props.title, /该区与管理区之间有边界/u)
  await factCitations[2].props.onClick()
  await setImmediate()
  assert.equal(factCitations[2].props['aria-pressed'], true)
  assert.equal(factCitations[1].props['aria-pressed'], false)

  await context.test('图文统计按原图隔离，保留差异与缺证提示，长说明可展开', async () => {
    props.coverage.comprehensive.items.push({
      domain: 'topology', key: 'topology_visual_zones', status: 'defect', subject: '边缘区',
      message: '所属区域不符', evidence: [diagramA, chartText],
    })
    const chart = props.coverage.conclusions[0]
    const original = chart.reason
    chart.reason = [original, '连线端点待复核', '需确认图示范围', '需确认图示范围',
      ...Array.from({ length: 12 }, (_, index) => '补充核对说明第' + index + '条')].join('\n')
    await setImmediate()
    const [stats] = hostFind(card('chart-a'), node => node.props['aria-label'] === '图文对照统计')
    assert.ok(stats)
    assert.match(stats.textContent, /已核 2 项.*待核 2 项.*差异 1 项/u)
    assert.match(stats.textContent, /设备名称 1.*连线 1/u)
    assert.match(stats.textContent, /安全域分区 1/u)
    assert.match(card('chart-a').textContent, /数量缺证/u)
    const [extra] = hostFind(card('chart-a'), node => node.tag === 'details' && node.textContent.includes('补充核对说明第11条'))
    assert.ok(extra)
    assert.equal(extra.props.open, undefined)
    assert.doesNotMatch(extra.textContent, /连线端点待复核/u)
    assert.equal(card('chart-a').textContent.match(/需确认图示范围/gu)?.length, 1)
    const [different] = hostFind(card('chart-a'), node => node.tag === 'tr' && node.props.class === 'topology-row')
    assert.match(different.textContent, /所属区域不符/u)
    const [other] = hostFind(card('chart-b'), node => node.props['aria-label'] === '图文对照统计')
    assert.match(other.textContent, /已核 1 项.*待核 1 项.*差异 0 项/u)
    assert.doesNotMatch(other.textContent, /连线|安全域分区/u)
    chart.reason = original
    props.coverage.comprehensive.items.pop()
    await setImmediate()
  })
  await context.test('旧范围卡的中文展示标题变化不影响原图归属，跨图长说明单独收折', async () => {
    const [chart, , mixed] = props.coverage.conclusions
    const previousChart = chart.reason
    const previousMixed = mixed.reason
    chart.reason = '拓扑图与报告 R02 的图文表述需核对：设备名称。请对照同图与报告正文确认。'
    mixed.reason = ['多处原图无法唯一归属', '请核验第一处图示', '请核验第二处图示'].join('\n')
    await setImmediate()
    assert.match(card('chart-a').textContent, /拓扑资产图文核验.*待匹配终端/u)
    const [extra] = hostFind(card('mixed'), node => node.tag === 'details' && node.textContent.includes('请核验第二处图示'))
    assert.ok(extra)
    assert.equal(extra.props.open, undefined)
    assert.equal(hostFind(card('mixed'), node => node.tag === 'table').length, 0)
    chart.reason = previousChart
    mixed.reason = previousMixed
    await setImmediate()
  })
  await context.test('同一批次刷新覆盖回执后仍选中同段的准确图文引文', async () => {
    props.coverage = { ...props.coverage }
    await setImmediate()
    assert.equal(factCitations[2].props['aria-pressed'], true)
    assert.equal(factCitations[1].props['aria-pressed'], false)
  })

  assert.match(card('object').textContent, /明确缺陷/u)
  const [defectFilter] = hostFind(root, node => node.props['data-conclusion'] === 'defect')
  assert.equal(defectFilter.textContent.trim(), '明确缺陷 2')
  await defectFilter.props.onClick()
  await setImmediate()
  assert.ok(card('object'))
  assert.equal(card('normal'), undefined)
  await defectFilter.props.onClick()
  await setImmediate()
  const [search] = hostFind(root, node => node.props['aria-label'] === '搜索审核结论')
  search.value = '暂无范围卡的交换机'
  search.listeners.input({ target: search })
  await setImmediate()
  assert.match(root.textContent, /暂无范围卡的交换机/u)
  search.value = ''
  search.listeners.input({ target: search })
  await setImmediate()

  const header = hostFind(card('normal'), node => node.tag === 'header')[0]
  assert.match(header.textContent.trim(), /^待核实\s*常规待核测试项$/u)
  const chips = hostFind(card('normal'), node => node.tag === 'button' && node.props.title?.includes('独立证据'))
  assert.equal(chips.length, 4)
  assert.match(chips[0].props.title, /同址对照摘录/u)
  assert.match(chips[0].textContent, /同址对照摘录/u)
  assert.ok(chips.every(chip => chip.props['aria-pressed'] === false))
  assert.ok(chips.every(chip => chip.props.disabled === false), '紧凑胶囊在真实浏览器中必须可点击')
  assert.ok(chips[2].props.title.includes('独立证据 5'), '发布的引文预览优先于完整证据顺序')
  const [attachmentPicker] = hostFind(root, node => node.props['aria-label'] === '附件')
  await chips[0].props.onClick()
  await setImmediate()
  assert.equal(attachmentPicker.props.value, 'cover')
  assert.equal(chips[0].props['aria-pressed'], true)
  const [textMode] = hostFind(root, node => node.tag === 'button' && node.textContent.trim() === '文字定位')
  await textMode.props.onClick()
  await setImmediate()
  const [highlighted] = hostFind(root, node => node.props['data-review-anchor'] === '')
  assert.equal(highlighted?.props['data-paragraph-index'], 446, '展示预览不得替代完整原文引文本身')
  await chips[1].props.onClick()
  await setImmediate()
  assert.equal(attachmentPicker.props.value, 'report')
  assert.equal(chips[0].props['aria-pressed'], false)
  assert.equal(chips[1].props['aria-pressed'], true)
  assert.equal(hostFind(root, node => node.props['data-review-anchor'] === '').length, 0,
    '新附件未就绪时不高亮上一份材料')
  reportText.resolve(Response.json({ items: [{
    fileName: '合成定级报告.doc', category: 'classification_report',
    sections: [{ title: 'R02', paragraphs: ['独立证据 2'], paragraphNumbers: [258] }],
  }] }))
  await setImmediate()
  const [delayedHighlight] = hostFind(root, node => node.props['data-review-anchor'] === '')
  assert.equal(delayedHighlight?.props['data-paragraph-index'], 258, '首击须在新附件异步渲染后定位')
  const [supplementScope] = hostFind(root, node => node.props['data-attachment-scope'] === 'supplement')
  await supplementScope.props.onClick()
  await setImmediate()
  const supplementChips = hostFind(card('normal'), node => node.tag === 'button' && node.props.title?.includes('独立证据'))
  assert.equal(supplementChips.length, 4)
  assert.ok(supplementChips.some(chip => chip.props.title.includes('独立证据 6')),
    '附件范围可定位不在整案预览中的本附件原文')
  await all.props.onClick()
  await setImmediate()
  assert.equal(card('seal'), undefined)
  assert.equal(card('total'), undefined)
  search.value = '盖章页'
  search.listeners.input({ target: search })
  await setImmediate()
  assert.ok(card('seal'), '搜索时应直接呈现命中的折叠常规项')
  assert.equal(hostFind(root, node => node.tag === 'button' && node.textContent.includes('批量标记已核对')).length, 0)
  search.value = ''
  search.listeners.input({ target: search })
  await setImmediate()

  assert.match(root.textContent, /服务中断后果缺少双边引文/u)
  const pending = card('comprehensive:review')
  assert.match(pending.textContent, /业务信息等级与最终结论/u)
  assert.equal(hostFind(pending, node => node.tag === 'button' && node.props.title?.includes('独立证据')).length, 2)
  await button(pending, '标记已核对').props.onClick()
  assert.deepEqual(writes.at(-1), { id: 'comprehensive:review', materialRevision: 1, expectedVersion: 0,
    decision: 'checked', remark: '' })
  await setImmediate()

  await button(card('normal'), '备注').props.onClick()
  const [remark] = hostFind(card('normal'), node => node.props['aria-label'] === '统一结论复核备注')
  await remark.props.onInput({ target: { value: '模拟保存失败' } })
  await button(card('normal'), '标记已核对').props.onClick()
  assert.match(card('normal').textContent, /写入失败/u)
  assert.equal(remark.props.value, '模拟保存失败')
  /**
   * 用途 获取当前可见的常规线下查验批量入口。
   * 参数 无。
   * 返回值 入口节点，条件不满足时为空。
   */
  const batchButton = () => hostFind(root, node => node.tag === 'button' &&
    node.textContent.includes('批量确认已核'))[0]
  assert.equal(hostFind(root, node => node.textContent.includes('批量标记已核对')).length, 0,
    '普通待核不能通过旧按钮批量核对')
  assert.equal(batchButton().props.disabled, true, '存在未保存草稿时不能批量提交')
  await remark.props.onInput({ target: { value: '原件已核对' } })
  await button(card('normal'), '标记已核对').props.onClick()
  assert.deepEqual(writes.at(-1), { id: 'normal', materialRevision: 1, expectedVersion: 0,
    decision: 'checked', remark: '原件已核对' })
  assert.match(card('normal').textContent, /已核对/u)
  assert.equal(remark.props.value, '原件已核对')
  await button(card('defect'), '不采纳').props.onClick()
  assert.equal(writes.at(-1).decision, 'dismissed')
  assert.match(card('defect').textContent, /不采纳/u)
  await button(card('normal'), '确认缺陷').props.onClick()
  assert.deepEqual(writes.at(-1), { id: 'normal', materialRevision: 1, expectedVersion: 1,
    decision: 'confirmed', remark: '' })
  assert.match(hostFind(card('normal'), node => node.tag === 'header')[0].textContent.trim(), /^明确缺陷\s*常规待核测试项$/u)
  const currentCard = card('normal')
  const [currentRemark] = hostFind(currentCard, node => node.props['aria-label'] === '统一结论复核备注')
  await currentRemark.props.onInput({ target: { value: '再次核对原件' } })
  const reload = hostFind(root, node => node.tag === 'button' && node.textContent.includes('重新读取'))[0]
  await reload.props.onClick()
  await setImmediate()
  assert.equal(currentRemark.props.value, '再次核对原件')
  opinions.set('normal', { effectiveConclusion: 'defect', review: { ...opinions.get('normal').review,
    reviewer: '另一审核员', version: 3, remark: '另一份已保存的备注' } })
  await button(currentCard, '保存备注').props.onClick()
  assert.deepEqual(writes.at(-1), { id: 'normal', materialRevision: 1, expectedVersion: 2,
    decision: 'confirmed', remark: '再次核对原件' })
  assert.match(currentCard.textContent, /复核版本已更新/u)
  await reload.props.onClick()
  await setImmediate()
  assert.equal(currentRemark.props.value, '再次核对原件')
  assert.match(currentCard.textContent, /另一份已保存的备注/u)
  const beforeRebase = writes.length
  assert.equal(button(currentCard, '保存备注').props.disabled, true)
  await button(currentCard, '保存备注').props.onClick()
  assert.equal(writes.length, beforeRebase)
  await button(currentCard, '使用新版本').props.onClick()
  await setImmediate()
  assert.equal(writes.length, beforeRebase)
  await button(currentCard, '保存备注').props.onClick()
  assert.deepEqual(writes.at(-1), { id: 'normal', materialRevision: 1, expectedVersion: 3,
    decision: 'confirmed', remark: '再次核对原件' })
  await button(currentCard, '不采纳').props.onClick()
  assert.deepEqual(writes.at(-1), { id: 'normal', materialRevision: 1, expectedVersion: 4,
    decision: 'dismissed', remark: '' })
  const defect = card('defect')
  await button(defect, '备注').props.onClick()
  await button(defect, '标记已核对').props.onClick()
  assert.equal(writes.at(-1).decision, 'checked')

  await context.test('简报保留全局口径，点击焦点可穿透附件、搜索与风险筛选', async () => {
    props.coverage.executiveSummary = { riskLevel: 'high_risk', headline: '请先核对设备和盖章页',
      routineManualCount: 2, topFocus: [
        { title: '核对设备', description: '查看材料原文', conclusionId: 'normal', evidenceRef: proof[0] },
        { title: '核对盖章', description: '查看折叠卡片', conclusionId: 'seal' },
        { title: '核对对象', description: '查看对象', conclusionId: 'object' },
        { title: '多余焦点', description: '', conclusionId: 'chart-a' },
      ] }
    await supplementScope.props.onClick()
    search.value = '不匹配搜索'
    search.listeners.input({ target: search })
    await defectFilter.props.onClick()
    await setImmediate()
    const [summary] = hostFind(root, node => node.props['aria-label'] === '全局预审简报')
    assert.match(summary.textContent, /高风险.*请先核对设备和盖章页/u)
    assert.equal(hostFind(summary, node => node.tag === 'button').length, 3)
    await button(summary, '核对设备').props.onClick()
    await setImmediate()
    assert.equal(all.props['aria-selected'], true)
    const [activeFile] = hostFind(root, node => node.props['aria-label'] === '附件')
    assert.equal(activeFile.props.value, 'cover')
    assert.ok(card('normal').focused && card('normal').scrolled)
    await button(summary, '核对盖章').props.onClick()
    await setImmediate()
    assert.ok(card('seal').focused && card('seal').scrolled)
  })

  await context.test('解析异常默认收起，业务列表、焦点和人审操作剔除技术卡', async () => {
    const c = props.coverage
    const reason = 'OCR 文字识别任务未执行'
    c.pdfParses = [{ attachmentId: 'cover', status: 'parsed', coverage: 'OPEN',
      initialJob: 'job-101', job: 'job-102', incomplete: true }]
    c.gaps ??= []
    c.gaps.push({ attachmentId: 'cover', fileName: '表.pdf', reviewKind: 'technical', reason })
    c.conclusions.push({ id: 'ocr', reviewKind: 'technical', conclusion: 'pending',
      title: '模型未完成', domain: 'system', domainLabel: '系统信息', reason })
    const previous = c.conclusionDiff
    c.conclusionDiff = { new: 1, changed: 0, fixed: 0, previousTotal: 2, currentTotal: 3, matched: 2,
      unverified: [c.conclusions.at(-1)] }
    c.executiveSummary.topFocus.unshift({ title: '模型未完成', description: reason, conclusionId: 'ocr' })
    await setImmediate()
    const [scope] = hostFind(root, n => n.tag === 'details' && n.textContent.includes('技术异常'))
    assert.ok(scope && !scope.props.open)
    assert.match(scope.textContent, /PDF 解析不完整/u)
    assert.match(scope.textContent, /job-101.*job-102/u)
    assert.equal(scope.textContent.split(reason).length, 2)
    assert.equal(hostFind(root, n => n.tag === 'button' && n.textContent.includes('模型未完成')).length, 0)
    assert.equal(card('ocr'), undefined)
    assert.equal(hostFind(root, n => n.tag === 'summary' && n.textContent.includes('同版上批事项')).length, 0)
    assert.ok(hostFind(root, n => n.tag === 'summary' && n.textContent.includes('含技术项')).length)
    c.conclusionDiff = previous
    c.conclusions.pop()
    c.gaps.pop()
    delete c.pdfParses
    c.executiveSummary.topFocus.shift()
    await setImmediate()
  })

  await context.test('仅当前批次有权审核的未处理常规线下项可批量确认', async () => {
    const seal = props.coverage.conclusions.find(item => item.id === 'seal')
    delete seal.reviewCategory
    seal.reviewKind = 'external'
    props.canReviewIssues = false
    await setImmediate()
    assert.ok(card('seal'), '旧标签和标题不可替代服务端常规分类')
    assert.equal(batchButton(), undefined)
    props.canReviewIssues = true
    props.currentJob = false
    await setImmediate()
    assert.equal(batchButton(), undefined)
    props.currentJob = true
    pageRevision = 2
    await reload.props.onClick()
    await setImmediate()
    assert.ok(!batchButton() || batchButton().props.disabled)
    pageRevision = 1
    await reload.props.onClick()
    await setImmediate()
    assert.match(batchButton().textContent, /1/u)
    seal.reviewCategory = 'routine_manual'
    search.value = '盖章页'
    search.listeners.input({ target: search })
    await setImmediate()
    assert.equal(card('total'), undefined)
    await batchButton().props.onClick({ stopPropagation() {} })
    await setImmediate()
    const [dialog] = hostFind(root, node => node.tag === 'dialog' && node.open)
    assert.match(dialog.textContent, /2 项/u, '弹窗确认全局范围，排除非例行待核')
    const [comment] = hostFind(dialog, node => node.tag === 'textarea')
    comment.value = '核对原件无误'
    comment.listeners.input({ target: comment })
    await setImmediate()
    const [submit] = hostFind(dialog, node => node.tag === 'button' && node.props.type === 'submit')
    const [form] = hostFind(dialog, node => node.tag === 'form')
    assert.ok(!submit.props.disabled)
    delete seal.reviewCategory
    await setImmediate()
    assert.equal(submit.props.disabled, true, '确认范围变化时不能继续提交')
    await form.props.onSubmit({ preventDefault() {} })
    assert.equal(batchWrites.length, 0)
    seal.reviewCategory = 'routine_manual'
    await setImmediate()
    batchConflict = true
    const previousWrites = writes.length
    await form.props.onSubmit({ preventDefault() {} })
    await setImmediate()
    assert.match(dialog.textContent, /批次已更新/u)
    assert.ok(card('seal').textContent.includes('未复核'))
    batchConflict = false
    await Promise.all([form.props.onSubmit({ preventDefault() {} }), form.props.onSubmit({ preventDefault() {} })])
    await setImmediate()
    assert.equal(batchWrites.length, 2)
    assert.deepEqual(batchWrites[1], { method: 'POST', path: '/api/v1/filings/synthetic/reviews/batch-confirm',
      materialRevision: 1, jobId: 'job-compact', conclusionIds: ['seal', 'total'], comment: '核对原件无误' })
    assert.equal(writes.length, previousWrites, '批量确认不能逐条绕过批量校验')
    assert.match(root.textContent, /预审列出常规线下查验 2 项.*尚未处理 0 项/u)
    assert.equal(batchButton(), undefined)
    search.value = ''
    search.listeners.input({ target: search })
    await setImmediate()
    assert.match(card('total').textContent, /已核对.*核对原件无误/u)
  })

  await context.test('人工改判只有明确勾选时提交相应评测样本类型', async () => {
    for (const [id, label, category] of [
      ['defect', '不采纳', 'ai_false_positive'], ['chart-a', '确认缺陷', 'ai_false_negative'],
    ]) {
      const [sample] = hostFind(card(id), node => node.props.type === 'checkbox')
      sample.props.onChange({ target: { checked: true } })
      await setImmediate()
      const incompatible = id === 'defect' ? '确认缺陷' : '标记已核对'
      assert.equal(button(card(id), incompatible).props.disabled, true)
      await button(card(id), label).props.onClick()
      await setImmediate()
      assert.equal(writes.at(-1).id, id)
      assert.equal(writes.at(-1).markAsBenchmarkSample, true)
      assert.equal(writes.at(-1).correctionCategory, category)
    }
  })

  await context.test('工作台补录漏报和逐条误报使用各自接口并立即同步保存结果', async () => {
    await button(root, '补录缺陷').props.onClick()
    await setImmediate()
    const [dialog] = hostFind(root, node => node.tag === 'dialog' && node.open)
    const [form] = hostFind(dialog, node => node.tag === 'form')
    const selects = hostFind(form, node => node.tag === 'select')
    for (const [index, value] of ['responsible_person', 'cover'].entries()) {
      for (const option of selects[index].options) option.selected = option.value === value
      selects[index].listeners.change()
    }
    const [location] = hostFind(form, node => node.tag === 'input' && node.props.maxlength === '300')
    const [message] = hostFind(form, node => node.tag === 'textarea')
    location.value = '第 2 段'
    location.listeners.input({ target: location })
    message.value = '合成漏报'
    message.listeners.input({ target: message })
    const [sample] = hostFind(form, node => node.props.type === 'checkbox')
    sample.checked = true
    sample.listeners.change()
    await setImmediate()
    await form.props.onSubmit({ preventDefault() {} })
    await setImmediate()
    assert.deepEqual(issueWrites[0], { ruleId: 'responsible_person', attachmentId: 'cover', materialRevision: 1,
      location: '第 2 段', message: '合成漏报', field: '', subject: '',
      markAsBenchmarkSample: true, correctionCategory: 'ai_false_negative' })
    assert.match(dialog.textContent, /人工补录记录.*合成漏报/u)
    const [machine] = hostFind(dialog, node => node.tag === 'details' && node.textContent.includes('逐条问题复核'))
    assert.equal(machine.props.open, false)
    const [mark] = hostFind(machine, node => node.props.type === 'checkbox')
    mark.checked = true
    mark.listeners.change()
    await setImmediate()
    await button(machine, '不采纳本条').props.onClick()
    await setImmediate()
    assert.deepEqual(issueWrites[1], { materialRevision: 1, expectedVersion: 0, decision: 'dismissed',
      remark: '', markAsBenchmarkSample: true, correctionCategory: 'ai_false_positive' })
    assert.match(machine.textContent, /未采纳/u)
    await button(machine, '确认缺陷').props.onClick()
    await setImmediate()
    assert.deepEqual(issueWrites[2], { materialRevision: 1, expectedVersion: 1, decision: 'confirmed', remark: '' })
    await button(dialog, '×').props.onClick()
    await setImmediate()
    assert.equal(hostFind(root, node => node.tag === 'dialog').length, 0)
  })

  await context.test('审阅标题可核对完整预审批次', () => {
    const [batch] = hostFind(root, node => node.tag === 'summary' && node.props.title === 'job-compact')
    assert.ok(batch)
    assert.match(batch.textContent, /审核批次 job-comp/u)
    assert.match(batch.parent.textContent, /job-compact/u)
  })

}

test('管理员只能导出已就绪样本，翻页不携带前页记录，授权错误不会生成文件', async context => {
  const Samples = await workbench(false, '../src/views/BenchmarkSamples.vue')
  const downloads = []
  const queries = []
  const item = { ruleId: 'unit_information', ruleTitle: '单位信息', status: 'ready',
    correctionCategory: 'ai_false_positive', createdAt: '2026-01-01T10:00:00Z' }
  context.mock.method(globalThis, 'fetch', async url => {
    const { pathname, searchParams } = new URL(url, 'http://fixture.test')
    if (pathname.endsWith('/export')) {
      const ids = searchParams.get('ids')
      queries.push(ids)
      if (ids === 'other') return Response.json({ message: '没有权限' }, { status: 403 })
      return new Response(new Blob(['测试压缩包']), { headers: { 'Content-Type': 'application/zip' } })
    }
    assert.equal(pathname, '/api/v1/admin/benchmark-samples')
    return searchParams.get('before') === 'second'
      ? Response.json({ items: [{ ...item, id: 'other' }], hasMore: false })
      : Response.json({ items: [{ ...item, id: 'first' }, { ...item, id: 'second', status: 'failed' }], hasMore: true })
  })
  const prior = { window: globalThis.window, document: globalThis.document }
  globalThis.window = { clearTimeout, setTimeout: callback => callback() }
  globalThis.document = { createElement: () => ({ click() { downloads.push(this.download) } }) }
  const root = hostNode('main')
  const app = reviewRenderer().createApp(Samples)
  context.after(() => {
    app.unmount()
    Object.assign(globalThis, prior)
  })
  app.mount(root)
  await setImmediate()
  const find = text => hostFind(root, node => node.tag === 'button' && node.textContent.includes(text))
  assert.equal(find('导出 ZIP').length, 1)
  assert.match(root.textContent, /脱敏未完成/)
  await find('导出本页')[0].props.onClick()
  await find('下一页')[0].props.onClick()
  await setImmediate()
  await find('导出 ZIP')[0].props.onClick()
  await setImmediate()
  assert.deepEqual(queries, ['first', 'other'])
  assert.deepEqual(downloads, ['benchmark-samples.zip'])
  assert.equal(hostFind(root, node => node.props.role === 'alert').length, 1)
})
