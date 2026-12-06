import assert from 'node:assert/strict'
import { test } from 'node:test'
import { reviewRows } from './filingReviewEvidence.ts'
import { buildFilingReviewDownload } from './filingReviewExport.ts'

const filing = { title: '政务/服务平台', scope: '当前附件（备案表.docx）', revision: 5, source: 'deepseek' }
const form = { id: 'form', kind: 'filing_form', fileName: '备案表.docx' }
const report = { id: 'report', kind: 'classification_report', fileName: '定级报告.docx' }
const formProof = { attachmentId: form.id, fileName: form.fileName, location: '第 12 段', quote: '文件，原文' }
const reportProof = { attachmentId: report.id, fileName: report.fileName, location: '第 14 段', quote: '仅报告结论' }

test('按当前附件输出规则、逐条问题、原件出处及已保存的人工意见', () => {
  const items = [
    { ruleId: 'system_information', title: '系统信息',
      review: { status: 'pass', reviewer: '监管员', remark: '规则已复核' },
      draft: { remark: '未保存的旧意见' } },
    { ruleId: 'assets', title: '资产拓扑' },
  ]
  const checks = new Map([
    ['system_information', { status: 'fail', message: '名称不一致', evidence: [formProof] }],
    ['assets', { status: 'pass', message: '仅报告结论', evidence: [reportProof] }],
  ])
  const issue = { ruleId: 'system_information', status: 'confirmed', source: 'deepseek', code: 'R01',
    place: '第 12 段', message: '名称有误', evidence: [formProof, { ...reportProof, quote: '成对引用' }],
    review: { decision: 'confirmed', reviewer: '复核员', remark: '已核对原件' } }
  const rows = reviewRows(items, checks, form, undefined, [issue])
  const { text, fileName } = buildFilingReviewDownload(rows, [], filing)

  assert.equal(text[0], '\ufeff')
  assert.match(fileName, /^政务-服务平台.*审核批注\.csv$/)
  assert.match(text, /当前附件（备案表\.docx）.*"5"/)
  assert.match(text, /"系统信息","规则结论","不通过","AI 规则级预审","名称不一致"/)
  assert.match(text, /"发现明确缺陷","AI","名称有误"/)
  assert.match(text, /备案表\.docx · 第 12 段 · 文件，原文/)
  assert.match(text, /定级报告\.docx · 第 14 段 · 成对引用/)
  assert.match(text, /"已确认","已核对原件","复核员"/)
  assert.match(text, /"通过","规则已复核","监管员"/)
  assert.doesNotMatch(text, /仅报告结论|未保存的旧意见/)

  const allRows = reviewRows(items, checks, undefined, undefined, [issue])
  const all = buildFilingReviewDownload(allRows, [], { ...filing, scope: '全部审核项',
    legacyReview: { status: 'fail', reviewer: '历史审核员', remark: '历史已保存意见' } })
  assert.match(all.text, /全部审核项.*仅报告结论/)
  assert.match(all.text, /历史人工审核.*历史已保存意见/)
})

test('没有批注时不生成空文件，逐条待核保留引号、换行并防止公式被执行', () => {
  assert.equal(buildFilingReviewDownload([], [], filing), undefined)
  const issue = { status: 'pending', source: 'coverage', message: '  =1+2',
    reviewLocations: [{ ...formProof, label: '核对备案表', quote: '先看"名称"\n再看编号' }] }
  const { text } = buildFilingReviewDownload([], [issue], filing)

  assert.match(text, /"未归属到具体规则的事项","逐条问题","待核实","覆盖缺口","'  =1\+2"/)
  assert.match(text, /核对备案表 · 备案表\.docx · 第 12 段 · 先看""名称""\n再看编号/)
})
