import assert from 'node:assert/strict'
import test from 'node:test'
import * as platform from '../public/review/review-platform.mjs'

const reportID = '12345678-1234-4234-8234-123456789abc'
const evidenceURL = new URL('../public/review/review-evidence.mjs', import.meta.url)

test('报告详情的智能对照审阅入口保留当前报告标识', () => {
  assert.equal(typeof platform.evidenceEntry, 'function', '缺少报告详情审阅入口')
  const entry = platform.evidenceEntry(reportID)
  assert.match(entry, /智能对照审阅/)
  assert.match(entry, /href="#issues\?report=12345678-1234-4234-8234-123456789abc"/)
  assert.throws(() => platform.evidenceEntry('无效报告'))
})

test('仅报告正文 PDF 可用于原件预览', async () => {
  const { reportPDFs } = await import(evidenceURL)
  const normal = { id: '1', kind: 'report_file', fileName: '测评报告.PDF' }
  const previous = { id: '2', kind: 'report_file', fileName: '旧版报告.pdf' }
  assert.deepEqual(reportPDFs([
    normal, { id: '3', kind: 'supporting', fileName: '配套材料.pdf' },
    { id: '4', kind: 'report_file', fileName: '测评报告.docx' }, previous,
  ]), [normal, previous])
})

test('示例批注只在主动进入示例时显示，原件视图保持真实空态', async () => {
  const { evidenceMarkup } = await import(evidenceURL)
  const official = evidenceMarkup({ example: false, hasPDF: true })
  assert.match(official, /报告原件/)
  assert.match(official, /暂无机器审核结果/)
  assert.match(official, /查看批注示例/)
  assert.doesNotMatch(official, /86\.5|LP-SCORE-003|复算不一致/)
  const example = evidenceMarkup({ example: true, hasPDF: true })
  assert.match(example, /示例数据/)
  assert.match(example, /复算不一致/)
  assert.match(example, /原文定位/)
  // 示例样张默认单栏，右栏与"右 X 页"指示预留为隐藏，跨页批注选中后再显示。
  assert.match(example, /data-evidence-paper="a"/)
  assert.match(example, /data-evidence-paper="b" hidden/)
  assert.match(example, /data-evidence-pair hidden/)
  assert.doesNotMatch(evidenceMarkup({ example: false, hasPDF: true }), /data-evidence-paper/)
})

test('前后不一致：跨页问题自动双列并标出原文，摘录编号与文本层包围盒按条目切分', async () => {
  const { readRun, runCard, orderedQuotes, isInconsistent, quoteBoxes } = await import(evidenceURL)
  const run = readRun(sampleRun)
  const item = run.items[0]
  assert.equal(isInconsistent(item), true)
  assert.equal(isInconsistent({ pages: [3], kind: 'CROSS_PAGE' }), true)
  assert.equal(isInconsistent(run.items[2]), false)
  // 当前页优先、主证据其次，编号从 1 起；无关页与空摘录不参与。
  assert.deepEqual(orderedQuotes(item, 3).map((quote) => [quote.index, quote.pageNo]), [[1, 3], [2, 26]])
  assert.deepEqual(orderedQuotes(item, 26).map((quote) => [quote.index, quote.pageNo]), [[1, 26], [2, 3]])
  assert.deepEqual(orderedQuotes({ pages: [3], quotes: [{ pageNo: 9, quote: 'x' }, { pageNo: 3, quote: '' }] }, 3), [])
  const open = runCard(item, { selected: 'i1', filters: { page: 3 } })
  assert.match(open, /m8-run-kind is-cross">前后不一致</)
  assert.match(open, /前后不一致：已自动切换双列对照/)
  assert.match(open, /<i\s+class="m8-run-quote-no">1<\/i>第 3 页/)
  assert.match(open, /<i\s+class="m8-run-quote-no">2<\/i>第 26 页/)
  const single = runCard(run.items[2], { selected: 'i3', filters: { page: 1 } })
  assert.doesNotMatch(single, /is-cross|前后不一致/)
  const items = [
    { str: '资产总额 ', transform: [10, 0, 0, 10, 100, 500], width: 50, height: 10 },
    { str: '1,280,000', transform: [10, 0, 0, 10, 150, 500], width: 54, height: 10 },
    { str: ' 元', transform: [10, 0, 0, 10, 205, 500], width: 15, height: 10 },
    { str: '其他', transform: [10, 0, 0, 10, 300, 500], width: 20, height: 10 },
  ]
  // 整句横跨三个文本条目：按条目各出一个包围盒，纵向按基线上 0.9、下 0.2 倍字高。
  assert.deepEqual(quoteBoxes(items, '资产总额 1,280,000 元'),
    [[100, 498, 150, 509], [150, 498, 204, 509], [205, 498, 220, 509]])
  // 从条目中间命中时按字符占比切分宽度；数字条目被完整覆盖时保持整段宽度。
  assert.deepEqual(quoteBoxes(items, '总额 1,280,000'), [[125, 498, 150, 509], [150, 498, 204, 509]])
  // 整句找不到时放宽为前 12 个字。
  assert.deepEqual(quoteBoxes(items, '资产总额 1,280,000 元 多出的尾巴'),
    [[100, 498, 150, 509], [150, 498, 198, 509]])
  assert.deepEqual(quoteBoxes(items, '完全不存在的文字'), [])
  assert.deepEqual(quoteBoxes(items, ''), [])
  assert.deepEqual(quoteBoxes(null, '资产总额'), [])
  // 扫描件 OCR 常把页码拆成"第"、" "、"4"、" "、"页"：短摘录也要能跨空白条目命中。
  const ocr = [
    { str: '第', transform: [9, 0, 0, 9, 265.01, 61.344], width: 9, height: 9 },
    { str: ' ', transform: [9, 0, 0, 9, 274.01, 61.344], width: 2.28, height: 0 },
    { str: '4', transform: [9, 0, 0, 9, 276.29, 61.344], width: 4.5, height: 9 },
    { str: ' ', transform: [9, 0, 0, 9, 280.79, 61.344], width: 2.22, height: 0 },
    { str: '页', transform: [9, 0, 0, 9, 283.01, 61.344], width: 9, height: 9 },
    { str: ' ', transform: [9, 0, 0, 9, 292.01, 61.344], width: 2.28, height: 0 },
  ]
  // 纵向按基线上 0.9、下 0.2 倍字高，用同一公式生成期望值避免浮点尾差。
  const y1 = 61.344 - 9 * 0.2, y2 = 61.344 + 9 * 0.9
  assert.deepEqual(quoteBoxes(ocr, '第 4 页'), [[265.01, y1, 274.01, y2], [276.29, y1, 280.79, y2],
    [283.01, y1, 292.01, y2]])
})

test('曲线沿双栏间隙从原文锚点连接到当前批注', async () => {
  const { evidenceCurve } = await import(evidenceURL)
  assert.equal(evidenceCurve({ startX: 150, startY: 180, pageRight: 390, endX: 460, endY: 119 }),
    'M 150 180 H 390 C 425 180 425 119 460 119')
  assert.equal(evidenceCurve({ startX: 390, startY: 180, pageRight: 390, endX: 40, endY: 420 }), '')
})

test('整页适应取宽高较小比例，缩放限制在 0.3 到 2.5 倍之间', async () => {
  const { fitPageSize } = await import(evidenceURL)
  const page = { width: 595, height: 842 }
  // 预览区 900×600：高度先触顶，整页高度应恰好贴合 600。
  const fit = fitPageSize({ box: { width: 900, height: 600 }, page })
  assert.ok(Math.abs(fit.height - 600) < 1e-6)
  assert.ok(fit.width < 900)
  // 放大 1.25 倍后超出预览区，由预览区自身滚动承接。
  const zoomed = fitPageSize({ box: { width: 900, height: 600 }, page, zoom: 1.25 })
  assert.ok(Math.abs(zoomed.height - 750) < 1e-6)
  // 极小预览区不会被缩到 0.3 以下，超大预览区不会放大到 2.5 以上。
  assert.equal(fitPageSize({ box: { width: 10, height: 10 }, page }).scale, 0.3)
  assert.equal(fitPageSize({ box: { width: 100000, height: 100000 }, page }).scale, 2.5)
  // 非法缩放值按适应页面处理。
  assert.equal(fitPageSize({ box: { width: 900, height: 600 }, page, zoom: NaN }).scale, fit.scale)
})

test('适应宽度允许长页在阅读区内纵向滚动', async () => {
  const { fitPageSize } = await import(evidenceURL)
  assert.deepEqual(fitPageSize({
    box: { width: 450, height: 400 },
    page: { width: 600, height: 800 },
    fitWidth: true,
  }), { width: 450, height: 600, scale: 0.75 })
})

const sampleRun = {
  run_id: 'run-1', attachment_id: 'a1', report_sha256: 'ABCDEF12', status: 'COMPLETED_WITH_GAPS',
  summary: { source_page_count: 40, processed_page_count: 38, finding_total: 2, gap_total: 1 },
  page_issue_counts: { 26: { finding_p0: 1 }, 3: { finding_p0: 1 }, 40: { gap: 1 }, x: { gap: 1 } },
  limitations: ['扫描页未识别', ''],
  items: [
    { item_id: 'i2', item_type: 'FINDING', title: '乙问题', priority: 'P1', primary_page: 10, pages: [10, 5],
      human_decision: { decision: 'CONFIRMED', comment: '同意' } },
    { item_id: 'i1', item_type: 'FINDING', title: '甲问题', priority: 'P0', primary_page: 3, pages: [3, 26],
      page_quotes: [{ page_no: 26, role: 'RELATED', quote: '合计 1,150,500 元', bbox: [10, 20, 110, 40] },
        { page_no: 3, role: 'PRIMARY', quote: '资产总额 1,280,000 元', bbox: [1, 2, 3] }],
      numeric_summary: { printed_total: 1280000, computed: 1150500, difference: -129500 } },
    { item_id: 'i3', item_type: 'GAP', title: '<script>缺口</script>', priority: 'WEIRD', pages: [] },
    { item_id: '', title: '无标识' },
  ],
}

test('审核批次按严重度与主跳页排序，页码、摘录、数值与判定均按契约解析', async () => {
  const { readRun, decisionTally, issuePages, pageSeverity, pageMapMarkers } = await import(evidenceURL)
  const run = readRun(sampleRun)
  assert.deepEqual(run.items.map(item => item.itemId), ['i1', 'i2', 'i3'])
  assert.deepEqual(run.summary, { sourcePageCount: 40, processedPageCount: 38, findingTotal: 2, gapTotal: 1 })
  assert.deepEqual(run.limitations, ['扫描页未识别'])
  assert.deepEqual(issuePages(run), [3, 26, 40])
  assert.equal(pageSeverity(run.pageIssueCounts.get(3)), 'P0')
  assert.equal(pageSeverity(run.pageIssueCounts.get(40)), 'GAP')
  assert.equal(pageSeverity(undefined), null)
  const first = run.items[0]
  assert.deepEqual(first.pages, [3, 26])
  assert.equal(first.primaryPage, 3)
  assert.deepEqual(first.numbers, { printed: '1280000', computed: '1150500', difference: '-129500' })
  assert.deepEqual(first.quotes.map(quote => [quote.pageNo, quote.role]), [[26, 'RELATED'], [3, 'PRIMARY']])
  // 预留的原文坐标：四个有限数字才采纳，残缺坐标按无坐标处理。
  assert.deepEqual(first.quotes[0].bbox, [10, 20, 110, 40])
  assert.equal(first.quotes[1].bbox, null)
  assert.equal(run.items[1].decision.decision, 'CONFIRMED')
  assert.equal(run.items[2].priority, 'GAP')
  assert.deepEqual(decisionTally(run.items), { confirmed: 1, dismissed: 0, pending: 2, total: 3 })
  const markers = pageMapMarkers(issuePages(run), run.pageIssueCounts, 40, [26])
  assert.equal(markers.length, 3)
  assert.deepEqual([markers[0].page, markers[0].level, markers[0].related, Math.round(markers[0].left)],
    [3, 'p0', false, 5])
  assert.equal(markers[1].related, true)
  assert.equal(markers[2].title, '第 40 页 · 缺口 1')
  assert.deepEqual(pageMapMarkers([3], run.pageIssueCounts, 1), [])
  assert.throws(() => readRun({}), /缺少标识/)
  assert.throws(() => readRun(null), /结构无效/)
})

test('筛选、问题页跳转、判定覆盖与补正草稿只基于已确认条目', async () => {
  const { readRun, filterItems, neighborPage, applyDecision, correctionDraft } = await import(evidenceURL)
  let run = readRun(sampleRun)
  const base = { tab: 'finding', priority: 'ALL', decision: 'ALL', currentPageOnly: false, page: 3 }
  assert.deepEqual(filterItems(run.items, base).map(item => item.itemId), ['i1', 'i2'])
  assert.deepEqual(filterItems(run.items, { ...base, tab: 'gap' }).map(item => item.itemId), ['i3'])
  assert.deepEqual(filterItems(run.items, { ...base, priority: 'P1' }).map(item => item.itemId), ['i2'])
  assert.deepEqual(filterItems(run.items, { ...base, decision: 'PENDING' }).map(item => item.itemId), ['i1'])
  assert.deepEqual(filterItems(run.items, { ...base, decision: 'CONFIRMED' }).map(item => item.itemId), ['i2'])
  assert.deepEqual(filterItems(run.items, { ...base, currentPageOnly: true }).map(item => item.itemId), ['i1'])
  assert.equal(neighborPage([3, 26, 40], 1, 1), 3)
  assert.equal(neighborPage([3, 26, 40], 3, 1), 26)
  assert.equal(neighborPage([3, 26, 40], 40, 1), null)
  assert.equal(neighborPage([3, 26, 40], 3, -1), null)
  assert.equal(neighborPage([3, 26, 40], 40, -1), 26)
  assert.equal(correctionDraft(run.items, '政务云报告'), '《政务云报告》智能审阅意见：\n1. 第 10 页：乙问题——乙问题')
  run.items = applyDecision(run.items, 'i1', { decision: 'CONFIRMED', comment: '', decidedBy: '', decidedAt: 't' })
  assert.equal(run.items[0].decision.decision, 'CONFIRMED')
  assert.equal(applyDecision(run.items, 'missing', run.items[0].decision), run.items)
  assert.equal(correctionDraft(run.items, ''), '智能审阅意见：\n1. 第 3 页：甲问题——甲问题\n2. 第 10 页：乙问题——乙问题')
  assert.equal(correctionDraft([], 'x'), '')
})

test('连续复核跳过已判定问题并遵守当前页签、严重度和页码筛选', async () => {
  const { readRun, nextUnreviewedItem } = await import(evidenceURL)
  const { items } = readRun({
    ...sampleRun,
    items: [...sampleRun.items,
      { item_id: 'other-page', item_type: 'FINDING', title: '同级不同页', priority: 'P0', pages: [17] },
      { item_id: 'same-page', item_type: 'FINDING', title: '同级同页', priority: 'P0', pages: [3, 20] }],
  })
  const scope = { tab: 'finding', priority: 'P0', decision: 'ALL', currentPageOnly: true, page: 3 }
  assert.equal(nextUnreviewedItem(items, 'i1', scope).itemId, 'same-page')
  assert.equal(nextUnreviewedItem(items, 'same-page', scope).itemId, 'i1')
  assert.equal(nextUnreviewedItem(items, 'i1', { ...scope, page: 26 }), undefined)
})

test('真实结果工作台转义服务端文字，仅选中卡片展开判定按钮', async () => {
  const { readRun, runMarkup, runCard, pdfFailureText, priorityCounts } = await import(evidenceURL)
  const run = readRun({ ...sampleRun, run_id: '<img src=x onerror=1>', limitations: ['<b>限制</b>'] })
  const markup = runMarkup(run, true)
  assert.match(markup, /&lt;b&gt;限制&lt;\/b&gt;/)
  assert.doesNotMatch(markup, /<b>限制/)
  assert.doesNotMatch(markup, /本批次状态/)
  assert.match(runMarkup({ ...run, status: 'REVIEWING' }, false), /本批次状态：审核中/)
  assert.match(runMarkup({ ...run, status: 'FAILED' }, false), /本批次状态：审核失败/)
  assert.deepEqual(priorityCounts(run.items), { P0: 1, P1: 1, P2: 0, GAP: 1 })
  const open = runCard(run.items[2], { selected: 'i3', filters: { page: 1 } })
  assert.match(open, /&lt;script&gt;缺口&lt;\/script&gt;/)
  assert.match(open, /data-run-decide="CONFIRMED"/)
  const closed = runCard(run.items[0], { selected: 'i3', filters: { page: 3 } })
  assert.doesNotMatch(closed, /data-run-decide/)
  assert.doesNotMatch(closed, /资产总额/)
  const first = runCard(run.items[0], { selected: 'i1', filters: { page: 3 } })
  assert.match(first, /第 3 页 · 主证据/)
  assert.match(first, /资产总额 1,280,000 元/)
  assert.match(first, /报告原值/)
  assert.equal(pdfFailureText({ name: 'InvalidPDFException' }), '报告原件不是有效的 PDF 文件，请在报告详情重新上传。')
  assert.equal(pdfFailureText({ status: 404 }), '报告原件不存在或当前账号无权读取。')
  assert.equal(pdfFailureText(null), '连接业务服务失败，请稍后重试。')
})
