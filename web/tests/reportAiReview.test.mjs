import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import {
  adjacentIssuePage, canCancelJob, correctionText, decisionLabels, displayedDecision, isActiveJobStatus,
  formatDomain, issuePages, issueTargetPage, matchesRun, readReviewRun, reviewStages, reviewState,
  reportObservation, reviewFailure, reviewSummary, reviewVerdict, runLabels, verdictLabels,
} from '../src/lib/reportAiReview.ts'

const digest = 'a'.repeat(64)
const data = {
  run_id: 'test-run', attachment_id: 'test-original', report_sha256: digest, status: 'COMPLETED_WITH_GAPS',
  items: [
    { item_id: 'f', item_type: 'FINDING', title: '合成跨页测试', primary_page: 88, pages: [88, 12, 88, 0, '99'],
      page_quotes: [{ page_no: 12, quote: '支持引文' }, { page_no: 99, quote: '无关引文' }],
      human_decision: { decision: 'CONFIRMED', comment: '合成测试备注' } },
    { item_id: 'whole', item_type: 'FINDING', title: '整报级问题', primary_page: null, pages: [] },
    { item_id: 'g', item_type: 'GAP', title: '审核证据待核验', primary_page: 19, pages: [19] },
  ],
}

test('失败提示绑定当前批次，展开设置标明上一次失败，受理新批次后移除', () => {
  const run = readReviewRun({ ...data, status: 'FAILED', failure_code: 'ENGINE_FAILED' })
  const job = { id: run.run_id, status: 'FAILED', finishedAt: '2026-12-01T23:01:02Z' }
  const expected = { label: '审核失败', time: '2026/12/2 07:01:02', batch: run.run_id, code: 'ENGINE_FAILED' }
  assert.deepEqual(reviewFailure(run, job, false), expected)
  assert.deepEqual(reviewFailure(run, job, true), { ...expected, label: '上一次审核失败' })
  for (const status of ['QUEUED', 'PARSING', 'COMPLETED', 'COMPLETED_WITH_GAPS']) {
    assert.equal(reviewFailure(readReviewRun({ ...data, run_id: 'new', status }), job, false), null)
  }
  assert.equal(reviewFailure(null, job, false), null)
})

test('缺少同批次结束时间只回退到失败事件，不借用其他批次、提交时间或查询时间', () => {
  const failed = { ...data, status: 'FAILED' }
  const job = { id: 'other', status: 'FAILED', finishedAt: '2026-12-01T06:30:00Z' }
  const progress = { observedAt: '2026-12-01T07:00:00Z', events: [
    { stage: 'PARSING', occurredAt: '2026-12-01T06:00:00Z' },
    { stage: 'FAILED', occurredAt: '2026-12-01T06:01:15Z' },
  ] }
  const run = readReviewRun({ ...failed, progress })
  assert.equal(reviewFailure(run, job, true).time, '2026/12/1 14:01:15')
  assert.equal(reviewFailure(run, { ...job, id: run.run_id, finishedAt: 'invalid' }, false).time, '2026/12/1 14:01:15')
  assert.equal(reviewFailure(readReviewRun(failed), job, false).time, '未记录')
  assert.equal(reviewFailure(readReviewRun(failed), { id: run.run_id, status: 'FAILED', createdAt: job.finishedAt }, true).time, '未记录')
})

test('按实际阶段和回执时间分别展示解析、审核及校验进度', () => {
  const start = '2026-12-01T06:00:15Z'
  const observedAt = '2026-12-01T06:03:45Z'
  const parsing = { stage: 'PARSING', occurredAt: start }
  const reviewing = { stage: 'REVIEWING', occurredAt: '2026-12-01T06:00:45Z' }
  const banner = (status, events, parserBatch) => readReviewRun({
    ...data, status, progress: { observedAt, events, parserBatch },
  })
  const pending = banner('PARSING', [parsing], { done: 4, total: 10 })
  assert.deepEqual(pending.progress.parserBatch, { done: 4, total: 10 })
  assert.deepEqual(reviewStages(pending).map(item => [item.state, item.seconds]),
    [['running', 210], ['waiting', undefined], ['waiting', undefined]])
  const running = banner('REVIEWING', [parsing, reviewing], { done: 11, total: 10 })
  assert.equal(running.progress.parserBatch, undefined)
  assert.deepEqual(reviewStages(running).map(item => [item.state, item.seconds]),
    [['done', 30], ['running', 180], ['waiting', undefined]])
  const failed = banner('FAILED', [parsing, reviewing, { stage: 'FAILED', occurredAt: '2026-12-01T06:01:15Z' }])
  assert.deepEqual(reviewStages(failed).map(item => [item.state, item.seconds]),
    [['done', 30], ['stopped', 30], ['waiting', undefined]])
  assert(reviewStages(readReviewRun({ ...data, status: 'FAILED' })).every(item => item.state === 'unknown'))
  const missingBoundary = banner('COMPLETED_WITH_GAPS', [parsing, { stage: 'COMPLETED_WITH_GAPS', occurredAt: observedAt }])
  assert.equal(reviewStages(missingBoundary)[0].seconds, undefined)
  assert(reviewStages(readReviewRun(data)).every(item => item.state === 'done' && item.seconds === undefined))
})

test('附录 D 固定格式分开展示报载判定与摘录，其他记录按原样展示', () => {
  const observed = '符合情况=符合；结果记录=根据策略核查；结果记录=补充原文'
  assert.deepEqual(reportObservation({ domain: 'D', observed }), {
    reportedStatus: '符合', text: '根据策略核查；结果记录=补充原文',
  })
  assert.deepEqual(reportObservation({ domain: 'CH6', observed }), { reportedStatus: '', text: observed })
  for (const text of ['记录显示不符合', '符合情况=符合；结果记录=']) {
    assert.deepEqual(reportObservation({ domain: 'D', observed: text }), { reportedStatus: '', text })
  }
})

test('历史带缺口批次显示审核完成，缺口不进入问题和原件导航', () => {
  const run = readReviewRun(data)
  assert.equal(runLabels[run.status], '审核完成')
  assert.deepEqual(run.items.map(item => item.item_id), ['f', 'whole'])
  assert.deepEqual(issuePages(run.items, 100), [12, 88])
})

test('人工复核区分待判定、不通过与通过三态，并保留原件定位', () => {
  const item = { ...readReviewRun(data).items[0], human_decision: null }
  assert.equal(reviewVerdict(item), 'PENDING')
  assert.equal(verdictLabels[reviewVerdict(item)], '待判定')
  const passed = readReviewRun({ ...data, items: [{ ...item,
    human_decision: { decision: 'DISMISSED', comment: '', decided_by: 'reviewer', decided_at: '2026-12-02T02:00:00Z' },
  }] }).items[0]
  assert.equal(reviewVerdict(passed), 'DISMISSED')
  assert.equal(decisionLabels[passed.human_decision.decision], '通过')
  assert.deepEqual(passed.pages, item.pages)
  const confirmed = { ...passed, human_decision: { ...passed.human_decision, decision: 'CONFIRMED' } }
  assert.equal(reviewVerdict(confirmed), 'CONFIRMED')
  assert.equal(verdictLabels[reviewVerdict(confirmed)], '不通过')
  assert.deepEqual(reviewSummary([item, passed, confirmed]), {
    total: 3, pending: 1, confirmed: 1, dismissed: 1, reviewed: 2,
  })
})

test('重新审核与进度轮询使用相同的活动状态，终态解除限制', () => {
  for (const status of ['QUEUED', 'PARSING', 'REVIEWING', 'VALIDATING']) {
    assert.equal(isActiveJobStatus(status), true, status)
  }
  for (const status of ['COMPLETED', 'COMPLETED_WITH_GAPS', 'FAILED', 'CANCELLED', 'INTERRUPTED', undefined]) {
    assert.equal(isActiveJobStatus(status), false, status)
  }
})

test('取消任务仅对发起人或系统管理员的活动批次开放', () => {
  const active = { status: 'REVIEWING', requestedBy: 'u1', cancelRequested: false }
  assert.equal(canCancelJob(active, { id: 'u1', roleCode: 'ROLE_REGULATOR' }), true)
  assert.equal(canCancelJob(active, { id: 'u2', roleCode: 'ROLE_REGULATOR' }), false)
  assert.equal(canCancelJob(active, { id: 'u2', roleCode: 'ROLE_SYS_ADMIN' }), true)
  assert.equal(canCancelJob({ ...active, cancelRequested: true }, { id: 'u1', roleCode: 'ROLE_SYS_ADMIN' }), false)
  assert.equal(canCancelJob({ ...active, status: 'COMPLETED' }, { id: 'u1', roleCode: 'ROLE_SYS_ADMIN' }), false)
})

test('主跳页只能取已验物理页，跨页去重，整报级条目保留空页', () => {
  const run = readReviewRun(data)
  assert.deepEqual(run.items[0].pages, [12, 88])
  assert.equal(run.items[0].primary_page, 88)
  assert.deepEqual(run.items[0].page_quotes, [{ page_no: 12, quote: '支持引文' }])
  assert.equal(run.items[1].primary_page, null)
  assert.deepEqual(run.items[1].pages, [])
  assert.deepEqual(issuePages(run.items, 70), [12])
  assert.throws(() => readReviewRun({ ...data, items: undefined }), /缺少问题清单/)
  assert.throws(() => readReviewRun({ ...data, items: [data.items[0], data.items[0]] }), /有效身份/)
})

test('同附件 ID 换字节、同字节不同附件或摘要缺失均不能跳页', () => {
  const run = readReviewRun(data)
  assert.equal(matchesRun(run, 'test-original', digest.toUpperCase()), true)
  assert.equal(matchesRun(run, 'test-original', 'b'.repeat(64)), false)
  assert.equal(matchesRun(run, 'another-original', digest), false)
  assert.equal(matchesRun(run, 'test-original', ''), false)
})

test('问题标题优先跳主证据页，仅有关联页时跳到有源关联页', () => {
  const [finding, whole] = readReviewRun(data).items
  assert.equal(issueTargetPage(finding, 100), 88)
  assert.equal(issueTargetPage({ ...finding, primary_page: null }, 99), 12)
  assert.equal(issueTargetPage(finding, 50), 12)
  assert.equal(issueTargetPage(finding, 11), undefined)
  assert.equal(issueTargetPage(whole, 100), undefined)
})

test('问题页跳转可以跨越无问题区间，并且草稿只收录勾选且确认的问题', () => {
  assert.equal(adjacentIssuePage([12, 88, 1024], 12, 1), 88)
  assert.equal(adjacentIssuePage([12, 88, 1024], 88, -1), 12)
  assert.equal(adjacentIssuePage([12, 88, 1024], 1000, 1), 1024)
  assert.equal(adjacentIssuePage([12, 88, 1024], 12, -1), undefined)
  const draft = correctionText(readReviewRun(data).items, new Set(['f', 'g']))
  assert.match(draft, /第 12、88 页.*合成跨页测试/)
  assert.match(draft, /合成测试备注/)
  assert.doesNotMatch(draft, /审核证据待核验/)
  assert.equal(correctionText(readReviewRun(data).items, new Set()), '')
})

test('开始审核固定所选附件、版本、执行配置和幂等键', async () => {
  const { reviewModeLabels, reviewStartInput } = await import('../src/lib/reportAiReview.ts')
  const profile = { enabled: true, profile: 'release-31', modes: ['DETERMINISTIC', 'SEMANTIC', 'AI'] }
  assert.deepEqual(Object.values(reviewModeLabels), ['确定性审核', '语义审核', '全阶段审核'])
  assert.deepEqual(reviewStartInput('attachment-1', 0, profile, '', 'AI', 'same-request'), {
    attachmentId: 'attachment-1', expectedRevision: 0, expectedProfile: 'release-31',
    pages: 'all', mode: 'AI', idempotencyKey: 'same-request', authorizeExternalProcessing: true,
  })
  assert.equal(reviewStartInput('attachment-1', 1, profile, ' 1-3,9 ', 'AI', 'new-request').pages, '1-3,9')
  assert.equal(reviewStartInput('attachment-1', 1, profile, ' 1-3,9 ', 'SEMANTIC', 'semantic-request').mode, 'SEMANTIC')
  assert.throws(() => reviewStartInput('attachment-1', 0, { ...profile, modes: ['DETERMINISTIC'] }, '', 'AI', 'same-request'),
    /核对当前原件和审核配置/)
})

test('v2 页面分开保留正式问题和待人工核实项，仅过滤审核缺口', () => {
  const v2Run = readReviewRun({
    run_id: 'v2-run', attachment_id: 'att-1', report_sha256: digest, status: 'COMPLETED',
    review_queue: [
      { item_id: 'review:RQ-1', item_type: 'FINDING', category: 'REVIEW_QUEUE',
        title: '待人工核实项', primary_page: 90, pages: [90, 90, 0], verification_note: '核对原件',
        page_quotes: [{ page_no: 90, quote: '依据' }, { page_no: 91, quote: '越界' }] },
    ],
    markdown_available: true,
    progress: { observedAt: '2026-12-10T04:00:00Z', events: [{ stage: 'PARSING', occurredAt: '2026-12-10T03:59:00Z' }], detail: '本地去水印完成，正在远端 GPU 执行 PaddleOCR-VL 整报识别' },
    items: [
      {
        item_id: 'issue:ISS-1', item_type: 'FINDING', category: 'ISSUE', source: 'DETERMINISTIC', domain: 'CH6',
        title: '表6-1合计偏差', priority: 'P0', primary_page: 42, pages: [42, 88],
        numeric_summary: { printed_total: '100', computed: '98', formula: 'sum(categories)' },
        page_quotes: [{ page_no: 42, quote: '合计 100 项' }],
      },
      {
        item_id: 'issue:ISS-2', item_type: 'FINDING', category: 'ISSUE', domain: 'APPENDIX_D',
        title: '已判定的正式问题', priority: 'P1', primary_page: 88, pages: [88], page_quotes: [],
        human_decision: { decision: 'DISMISSED', comment: '已确认无误', decided_by: 'u1', decided_at: '2026-12-10T04:01:00Z' },
      },
      {
        item_id: 'review:RQ-1', item_type: 'FINDING', category: 'REVIEW_QUEUE',
        title: '待人工核实项', primary_page: 90, pages: [90], page_quotes: [],
      },
      {
        item_id: 'gap:GAP-1', item_type: 'GAP',
        title: '审核缺口', primary_page: 91, pages: [91], page_quotes: [],
      },
    ],
  })
  assert.equal(v2Run.markdown_available, true)
  assert.equal(v2Run.progress?.detail, '本地去水印完成，正在远端 GPU 执行 PaddleOCR-VL 整报识别')
  assert.equal(v2Run.items[0].category, 'ISSUE')
  assert.equal(v2Run.items[0].numeric_summary?.computed, '98')
  assert.equal(formatDomain(v2Run.items[0].domain), '第6章')
  assert.equal(formatDomain(v2Run.items[1].domain), '附录D')
  assert.equal(reviewState(v2Run.items[0]), 'UNREVIEWED')
  assert.equal(reviewState(v2Run.items[1]), 'DISMISSED')
  assert.deepEqual(v2Run.items.map(item => item.item_id), ['issue:ISS-1', 'issue:ISS-2'])
  assert.deepEqual(issuePages(v2Run.items, 100), [42, 88])
  assert.deepEqual(issuePages(v2Run.review_queue, 100), [90])
  assert.equal(v2Run.review_queue.length, 1)
  const [pending] = v2Run.review_queue
  assert.equal(pending.category, 'REVIEW_QUEUE')
  assert.equal(pending.verification_note, '核对原件')
  assert.equal(issueTargetPage(pending, 100), 90)
  assert.deepEqual(pending.page_quotes, [{ page_no: 90, quote: '依据' }])
  assert.deepEqual(readReviewRun(data).review_queue, [])
})

test('待核实清单保留自己的人工判定，不显示正式级别', () => {
  const pending = { ...data.items[0], category: 'REVIEW_QUEUE', item_id: 'review:1', priority: 'P0' }
  const run = readReviewRun({ ...data, items: [], review_queue: [pending, data.items[2]] })
  assert.equal(run.items.length, 0)
  assert.equal(run.review_queue.length, 1)
  assert.deepEqual(run.review_queue[0].human_decision, pending.human_decision)
  assert.match(correctionText(run.review_queue, new Set(['review:1'])), /合成测试备注/)
  assert.equal(run.review_queue[0].priority, undefined)
  assert.throws(() => readReviewRun({ ...data, review_queue: {} }), /待人工核实清单/)
  assert.throws(() => readReviewRun({ ...data, review_queue: [pending, pending] }), /有效身份/)
})

test('两组独立复核，待核实项仅在明确判为不通过后可勾选入稿', async t => {
  const { createServer } = await import('vite')
  const { default: vue } = await import('@vitejs/plugin-vue')
  const { h } = await import('vue')
  const { renderToString } = await import('vue/server-renderer')
  const server = await createServer({
    root: fileURLToPath(new URL('../', import.meta.url)),
    configFile: false, plugins: [vue()], server: { middlewareMode: true, hmr: false },
    optimizeDeps: { noDiscovery: true },
  })
  t.after(() => server.close())
  const { default: panel } = await server.ssrLoadModule('/src/components/aireview/ReviewIssuePanel.vue')
  const run = readReviewRun({
    ...data, markdown_available: true, review_queue: [{
      item_type: 'FINDING', category: 'REVIEW_QUEUE', item_id: 'review:1',
      title: '签章需核实', pages: [5], page_quotes: [{ page_no: 5, quote: '签章原文' }],
    }],
  })
  const props = {
    run, page: 5, linked: true, active: 'review:1', busy: '', writable: true, markdownUrl: '/markdown',
  }
  const formal = await renderToString(h(panel, { ...props, group: 'items' }))
  assert.match(formal, /合成跨页测试/)
  assert.match(formal, /退回补正草稿/)
  assert.match(formal, /导出正式问题/)
  assert.doesNotMatch(formal, /签章需核实/)
  const queue = await renderToString(h(panel, { ...props, group: 'review_queue' }))
  assert.match(queue, /正式问题\s*<strong[^>]*>2</)
  assert.match(queue, /待人工核实\s*<strong[^>]*>1</)
  assert.match(queue, /签章需核实/)
  assert.match(queue, /签章原文/)
  assert.doesNotMatch(queue, /合成跨页测试|导出正式问题/)
  assert.match(queue, /已复核 0 \/ 1/)
  assert.match(queue, /复核备注/)
  assert.match(queue, /不通过/)
  assert.doesNotMatch(queue, /type="checkbox"/)
  const [item] = run.review_queue
  item.human_decision = { decision: 'CONFIRMED', comment: '印章不符' }
  const confirmed = await renderToString(h(panel, { ...props, group: 'review_queue' }))
  assert.match(confirmed, /已复核 1 \/ 1/)
  assert.match(confirmed, /type="checkbox"/)
  assert.match(confirmed, /印章不符/)
  assert.match(confirmed, /已选 0 \/ 2/)
  const selected = new Set(['f', 'review:1'])
  const both = [...run.items, ...run.review_queue]
  const draft = correctionText(both, selected)
  assert.match(draft, /合成跨页测试/)
  assert.match(draft, /第 5 页.*签章需核实/)
  item.human_decision = { decision: 'DISMISSED', comment: '复核无误' }
  const dismissed = await renderToString(h(panel, { ...props, group: 'review_queue' }))
  assert.doesNotMatch(dismissed, /type="checkbox"/)
  assert.doesNotMatch(correctionText(both, selected), /签章需核实/)
})

test('整报审核与证据页筛选独立，历史失败与新诊断均可读', async () => {
  const { reviewStartInput, reviewFailureText } = await import('../src/lib/reportAiReview.ts')
  const caps = { enabled: true, profile: 'test', modes: ['AI'], fullDocument: true }
  const submit = (range, config = caps) => reviewStartInput('original', 1, config, range, 'AI', 'key')
  assert.equal(submit('2-4,7').pages, 'all')
  assert.equal(submit(' 2-4,7 ').focusPages, '2-4,7')
  assert.equal(submit('').focusPages, undefined)
  assert.equal(submit('2', { ...caps, fullDocument: false }).pages, '2')
  assert.deepEqual(readReviewRun({ ...data, focus_pages: [2, 7] }).focus_pages, [2, 7])
  assert.match(reviewFailureText('OCR_UNAVAILABLE'), /OCR/)
  assert.match(reviewFailureText('RESULT_VERIFY_FAILED'), /独立校验/)
  assert.match(reviewFailureText('ENGINE_FAILED'), /未记录/)
})

test('补正草稿支持按物理页和级别排序，跨页对照与分栏范围保持合法', async () => {
  const {
    formatDecisionTime, isModelBlockedNotice, normalizeSplit, secondaryComparePage,
  } = await import('../src/lib/reportAiReview.ts')
  const items = readReviewRun({
    ...data,
    items: [
      { item_id: 'i1', item_type: 'FINDING', title: '后页建议', priority: 'P2', primary_page: 50, pages: [50],
        human_decision: { decision: 'CONFIRMED', comment: '', decided_by: 'u1', decided_by_name: '张监管', decided_at: '2026-12-31T06:30:00Z' } },
      { item_id: 'i2', item_type: 'FINDING', title: '前页缺陷', priority: 'P1', primary_page: 10, pages: [10, 30],
        human_decision: { decision: 'CONFIRMED', comment: '需修订', decided_by: 'u1', decided_at: '2026-12-31T06:30:00Z' } },
      { item_id: 'i3', item_type: 'FINDING', title: '中页硬错', priority: 'P0', primary_page: 25, pages: [25],
        human_decision: { decision: 'CONFIRMED', comment: '', decided_by: 'u1', decided_at: '2026-12-31T06:30:00Z' } },
    ],
  }).items
  const all = new Set(['i1', 'i2', 'i3'])
  assert.equal(items[0].human_decision?.decided_by_name, '张监管')
  const byPage = correctionText(items, all, 'page').split('\n').filter(line => /^\d+\./.test(line))
  assert.deepEqual(byPage.map(line => line.split('｜')[1]), ['前页缺陷', '中页硬错', '后页建议'])
  const byPriority = correctionText(items, all, 'priority').split('\n').filter(line => /^\d+\./.test(line))
  assert.deepEqual(byPriority.map(line => line.split('｜')[1]), ['中页硬错', '前页缺陷', '后页建议'])
  assert.equal(secondaryComparePage(items[1], 10, 100), 30)
  assert.equal(secondaryComparePage(items[1], 10, 20), undefined)
  assert.equal(secondaryComparePage(items[0], 50, 100), undefined)
  assert.equal(normalizeSplit('20'), 33)
  assert.equal(normalizeSplit('90'), 72)
  assert.equal(normalizeSplit('invalid'), 59)
  assert.equal(normalizeSplit('48'), 48)
  assert.equal(formatDecisionTime('2026-12-31T06:30:00Z'), '12/31 14:30')
  assert.equal(formatDecisionTime('invalid'), '')
  assert.equal(isModelBlockedNotice('当前模型配置已被服务拒绝，已停止后续 AI 调用'), true)
  assert.equal(isModelBlockedNotice('普通处理说明'), false)
})

test('卡片渲染规则码、核证微标、操作数、复核人及超 8 页展开入口', async t => {
  const { createServer } = await import('vite')
  const { default: vue } = await import('@vitejs/plugin-vue')
  const { h } = await import('vue')
  const { renderToString } = await import('vue/server-renderer')
  const server = await createServer({
    root: fileURLToPath(new URL('../', import.meta.url)),
    configFile: false, plugins: [vue()], server: { middlewareMode: true, hmr: false },
    optimizeDeps: { noDiscovery: true },
  })
  t.after(() => server.close())
  const { default: panel } = await server.ssrLoadModule('/src/components/aireview/ReviewIssuePanel.vue')
  const run = readReviewRun({
    ...data,
    items: [{
      item_id: 'issue:1', item_type: 'FINDING', category: 'ISSUE', source: 'DETERMINISTIC',
      domain: 'CH6', code: 'CH6_SCORE', priority: 'P0', title: '综合得分偏差',
      verification_status: 'SOURCE_TEXT_VERIFIED',
      numeric_summary: { printed_total: '90', computed: '88', difference: '+2', formula: '100 - loss', operands: { 扣分: '12' } },
      primary_page: 2, pages: [2, 3, 4, 5, 6, 7, 8, 9, 10, 11],
      human_decision: { decision: 'CONFIRMED', comment: '核实有误', decided_by: 'u1', decided_by_name: '王审核', decided_at: '2026-12-31T06:30:00Z' },
    }],
  })
  const html = await renderToString(h(panel, {
    run, group: 'items', page: 2, linked: true, active: 'issue:1', busy: '', writable: true,
  }))
  assert.match(html, /CH6_SCORE/)
  assert.match(html, /原文已核证/)
  assert.match(html, /\+2/)
  assert.match(html, /复算操作数/)
  assert.match(html, /王审核/)
  assert.match(html, /12\/31 14:30/)
  assert.match(html, /\+2 页/)
  assert.match(html, /role="switch"/)
})
