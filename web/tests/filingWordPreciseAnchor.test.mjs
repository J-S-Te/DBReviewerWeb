import assert from 'node:assert/strict'
import test from 'node:test'
import { markWordLayoutAnchors, revealWordLayoutCitation } from '../src/lib/filingWordLayout.ts'
import { wordEvidenceTarget } from '../src/lib/filingReviewEvidence.ts'

test('优先定位真实 Word 格位，跨样式 Run 只标黄日期', () => {
  const first = { data: '投运日期：２０２６年' }
  const second = { data: ' 10月13日，现已运行' }
  const spans = []
  const scrolled = []
  const cell = {
    dataset: {}, style: {}, textContent: first.data + second.data,
    querySelector() { return null },
    getClientRects() { return [{}] },
    scrollIntoView(options) { scrolled.push(options) },
  }
  const marker = { id: 'filing_review_0123456789abcdef_cell_1_3_2', closest: () => cell }
  const dom = {
    querySelectorAll(selector) {
      return selector.startsWith('[id^=') ? [marker] : []
    },
    querySelector(selector) {
      if (selector === '[data-raw-table="1"][data-raw-row="3"][data-raw-column="2"]') return cell
    },
    createTreeWalker() {
      const nodes = [first, second]
      return { nextNode: () => nodes.shift() }
    },
    createElement() { return { dataset: {} } },
    createRange() {
      let start, end, text
      return {
        setStart(node, offset) { text = node.data; start = offset },
        setEnd(_node, offset) { end = offset },
        surroundContents() { spans.push(text.slice(start, end)) },
      }
    },
  }

  markWordLayoutAnchors(dom, 'filing_review_0123456789abcdef_')
  assert.deepEqual(cell.dataset, { rawTable: '1', rawRow: '3', rawColumn: '2' })
  const evidence = wordEvidenceTarget({
    attachmentId: 'doc1', fileName: '备案表.docx', location: '第 13 段', quote: '投运日期：2026年10月13日',
    highlightSnippet: '2026年10月13日',
    wordAnchor: { paragraph: 13, table: 1, row: 3, column: 3, tableIndex: 1, rawRow: 3, rawCol: 2 },
  }, [{ id: 'doc1', fileName: '备案表.docx' }])
  assert.equal(revealWordLayoutCitation(dom, evidence), cell)
  assert.deepEqual(spans, ['２０２６年', '10月13日'])
  assert.deepEqual(scrolled, [{ behavior: 'smooth', block: 'center', inline: 'nearest' }])
})

test('正文定位未命中完整引文时用唯一短句定位并高亮当前版式', () => {
  const scrolled = []
  const marked = []
  const paragraph = {
    dataset: { paragraphIndex: '446' }, textContent: '投运时间为2026年10月13日',
    closest() { return null },
    querySelector() { return null },
    getClientRects() { return [{}] },
    scrollIntoView() { scrolled.push(this) },
  }
  const dom = {
    querySelector() { return null },
    querySelectorAll(selector) { return selector === 'section.docx > article p' ? [paragraph] : [] },
    createTreeWalker() {
      const nodes = [{ data: paragraph.textContent }]
      return { nextNode: () => nodes.shift() }
    },
    createElement() { return { dataset: {} } },
    createRange() {
      let from, start, end
      return {
        setStart(node, offset) { from = node.data; start = offset },
        setEnd(_node, offset) { end = offset },
        surroundContents() { marked.push(from.slice(start, end)) },
      }
    },
  }
  const evidence = wordEvidenceTarget({
    attachmentId: 'form', fileName: '备案表.docx', location: '第 13 段 · 表二',
    quote: '运行日期：2026年10月13日（备案表）', highlightSnippet: '2026年10月13日',
  }, [{ id: 'form', fileName: '备案表.docx' }])
  assert.equal(revealWordLayoutCitation(dom, evidence), paragraph)
  assert.deepEqual(scrolled, [paragraph])
  assert.deepEqual(marked, ['2026年10月13日'])
})
