import assert from 'node:assert/strict'
import test from 'node:test'
import { wordEvidenceTarget } from '../src/lib/filingReviewEvidence.ts'

const pdf = { id: 'report', fileName: '定级报告.pdf', kind: 'classification_report' }
const word = { id: 'form', fileName: '备案表.docx', kind: 'filing_form' }

test('PDF 点击已核验引文时打开真实物理页并携带矩形', () => {
  const evidence = {
    attachmentId: 'report', fileName: pdf.fileName, location: '第 2 页', quote: '定级对象名称',
    pdfAnchor: { page: 2, bbox: [10, 20, 110, 40] },
  }
  assert.equal(wordEvidenceTarget(evidence, [pdf])?.page, 2)
  assert.deepEqual(wordEvidenceTarget(evidence, [pdf])?.pdfBBox, [10, 20, 110, 40])
  const invalid = { ...evidence, pdfAnchor: { page: 2, bbox: [10, 40, 110, 20] } }
  assert.equal(wordEvidenceTarget(invalid, [pdf])?.page, 2)
  assert.equal(wordEvidenceTarget(invalid, [pdf])?.pdfBBox, undefined)
  assert.equal(wordEvidenceTarget(evidence, [word]), undefined)
})

test('Word 引文继续使用实际段落和原句', () => {
  const evidence = {
    attachmentId: 'form', fileName: word.fileName, location: '表二', quote: '定级对象名称',
    wordAnchor: { paragraph: 12, table: 2, row: 1, column: 1 },
  }
  const target = wordEvidenceTarget(evidence, [word])
  assert.equal(target?.paragraph, 12)
  assert.equal(target?.quote, '定级对象名称')
  assert.equal(target?.pdfBBox, undefined)
})

test('归档 PDF 使用完整成员路径及物理页坐标', () => {
  const attachment = { id: 'package', fileName: '备案包.zip', kind: 'filing_package' }
  const target = wordEvidenceTarget({
    attachmentId: 'package', fileName: '备案包.zip / 甲/报告.pdf', location: '第 3 页',
    quote: '最终等级', pdfAnchor: { page: 3, bbox: [12, 24, 120, 48] },
  }, [attachment])
  assert.equal(target?.member, '甲/报告.pdf')
  assert.equal(target?.page, 3)
  assert.deepEqual(target?.pdfBBox, [12, 24, 120, 48])
})
