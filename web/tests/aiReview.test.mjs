import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  applyDecision, correctionDraft, correctionLines, decisionTally, filterItems, issuePages,
  neighborPage, pageSeverity, pdfFailureText, readItem, readPageIssueCounts, readRun, runIsStale,
} from '../src/lib/aiReview.ts'

/** 构造一条最小可用的问题项，字段名与接口响应一致。 */
const finding = (overrides = {}) => ({
  item_id: 'finding:LP-1:inst_1', item_type: 'FINDING', rule_id: 'LP-1', kind: 'NUMERIC',
  priority: 'P0', title: '综合得分与复算不一致', primary_page: 35, pages: [12, 35],
  page_quotes: [{ page_no: 35, role: 'PRIMARY', quote: '综合得分 86.5 分' }],
  ...overrides,
})

/** 构造完整的审核批次响应，用于解析与统计。 */
const runPayload = () => ({
  run_id: 'run_1', case_id: 'rep_1', attachment_id: 'att_1', report_sha256: 'abc',
  status: 'COMPLETED_WITH_GAPS',
  summary: { source_page_count: 40, processed_page_count: 40, finding_total: 3,
    p0_count: 1, p1_count: 1, p2_count: 1, gap_total: 1, unreviewed_decision_count: 3 },
  page_issue_counts: { 35: { finding_p0: 1, finding_p1: 0, finding_p2: 0, gap: 0 },
    12: { finding_p0: 1, finding_p1: 1, finding_p2: 0, gap: 0 }, x: { finding_p0: 1 } },
  items: [finding(), finding({ item_id: 'finding:LP-2:inst_2', priority: 'P1', primary_page: 12,
    pages: [12], title: '结论段落错别字', kind: 'TEXT' }),
  finding({ item_id: 'gap:LP-3:inst_3', item_type: 'GAP', priority: 'GAP', primary_page: null,
    pages: [], title: '整改建议章节缺失' })],
})

test('readRun 过滤非法页号并按严重度排序', () => {
  const run = readRun(runPayload())
  assert.equal(run.items.length, 3)
  assert.deepEqual(run.items.map(item => item.priority), ['P0', 'P1', 'GAP'])
  assert.equal(run.pageIssueCounts.size, 2)
  assert.equal(run.pageIssueCounts.get(12)?.p1, 1)
  assert.deepEqual(run.items[0].pages, [12, 35])
  assert.equal(run.items[0].quotes[0].pageNo, 35)
  assert.equal(run.items[2].primaryPage, null)
})

test('readRun 在缺少批次标识时抛错', () => {
  assert.throws(() => readRun({ items: [] }), /审核批次缺少标识/)
  assert.throws(() => readRun(null), /结构无效/)
})

test('readItem 丢弃缺少标识或标题的条目并归一化数字摘要', () => {
  assert.equal(readItem({ title: '只有标题' }), undefined)
  const item = readItem(finding({ numeric_summary: { printed_total: '86.5', computed: '84.2', difference: '+2.3' } }))
  assert.deepEqual(item?.numbers, { printed: '86.5', computed: '84.2', difference: '+2.3' })
})

test('filterItems 依次应用页签、级别、处置状态与当前页', () => {
  const run = readRun(runPayload())
  const base = { tab: 'finding', priority: 'ALL', decision: 'ALL', currentPageOnly: false, page: 1 }
  assert.equal(filterItems(run.items, base).length, 2)
  assert.equal(filterItems(run.items, { ...base, tab: 'gap' }).length, 1)
  assert.equal(filterItems(run.items, { ...base, priority: 'P0' }).length, 1)
  assert.equal(filterItems(run.items, { ...base, decision: 'PENDING' }).length, 2)
  assert.equal(filterItems(run.items, { ...base, currentPageOnly: true, page: 35 }).length, 1)
  assert.equal(filterItems(run.items, { ...base, currentPageOnly: true, page: 12 }).length, 2)
})

test('decisionTally 与 applyDecision 保持列表顺序且不修改原数组', () => {
  const run = readRun(runPayload())
  const stamped = applyDecision(run.items, 'finding:LP-2:inst_2',
    { decision: 'CONFIRMED', comment: '', decidedBy: '', decidedAt: 'now' })
  assert.equal(run.items[1].decision, undefined)
  assert.equal(stamped[1].decision?.decision, 'CONFIRMED')
  assert.deepEqual(stamped.map(item => item.itemId), run.items.map(item => item.itemId))
  const tally = decisionTally(stamped)
  assert.deepEqual(tally, { confirmed: 1, dismissed: 0, pending: 2, total: 3 })
})

test('issuePages 与 neighborPage 覆盖端点与跨页跳转', () => {
  const run = readRun(runPayload())
  assert.deepEqual(issuePages(run), [12, 35])
  assert.equal(neighborPage([1, 12, 35], 1, 1), 12)
  assert.equal(neighborPage([1, 12, 35], 12, -1), 1)
  assert.equal(neighborPage([1, 12, 35], 35, 1), null)
  assert.equal(neighborPage([1, 12, 35], 1, -1), null)
})

test('pageSeverity 取该页最高严重度', () => {
  assert.equal(pageSeverity({ p0: 0, p1: 1, p2: 2, gap: 0 }), 'P1')
  assert.equal(pageSeverity({ p0: 0, p1: 0, p2: 0, gap: 1 }), 'GAP')
  assert.equal(pageSeverity({ p0: 0, p1: 0, p2: 0, gap: 0 }), null)
  assert.equal(pageSeverity(undefined), null)
})

test('correctionDraft 只汇总已确认条目并按页码排序', () => {
  const run = readRun(runPayload())
  const confirmed = applyDecision(applyDecision(run.items, 'finding:LP-1:inst_1',
    { decision: 'CONFIRMED', comment: '', decidedBy: '', decidedAt: '' }), 'finding:LP-2:inst_2',
  { decision: 'CONFIRMED', comment: '', decidedBy: '', decidedAt: '' })
  const lines = correctionLines(confirmed)
  assert.equal(lines.length, 2)
  assert.match(lines[0], /第 12 页/)
  assert.match(lines[1], /第 35 页/)
  const draft = correctionDraft(confirmed, '衢州市政务云平台')
  assert.match(draft.split('\n')[0], /《衢州市政务云平台》智能审阅意见/)
  assert.equal(correctionDraft(run.items, '空'), '')
})

test('runIsStale 只比较双方都有值的摘要', () => {
  const run = readRun(runPayload())
  assert.equal(runIsStale(run, 'ABC'), false)
  assert.equal(runIsStale(run, 'def'), true)
  assert.equal(runIsStale({ ...run, reportSha256: '' }, 'def'), false)
  assert.equal(runIsStale(run, ''), false)
})

test('readPageIssueCounts 忽略非法键值', () => {
  const counts = readPageIssueCounts({ 3: { finding_p0: 'x', gap: 2 }, '-1': {}, 4: null })
  assert.deepEqual([...counts.keys()], [3])
  assert.deepEqual(counts.get(3), { p0: 0, p1: 0, p2: 0, gap: 2 })
})

test('pdfFailureText 区分接口未接入、文件无效与通用失败', () => {
  assert.match(pdfFailureText({ name: 'UnexpectedResponseException', status: 403 }), /尚未接入/)
  assert.match(pdfFailureText({ name: 'MissingPDFException', status: 404 }), /尚未接入/)
  assert.match(pdfFailureText({ name: 'InvalidPDFException' }), /有效的 PDF/)
  assert.match(pdfFailureText({ name: 'PasswordException' }), /加密/)
  assert.match(pdfFailureText({ name: 'Error' }), /连接业务服务失败/)
  assert.match(pdfFailureText(undefined), /连接业务服务失败/)
})
