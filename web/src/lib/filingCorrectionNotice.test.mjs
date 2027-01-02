import assert from 'node:assert/strict'
import { test } from 'node:test'
import { buildFilingCorrectionNotice, filingCorrectionNoticeEntries } from './filingCorrectionNotice.ts'
import { filingAuditConclusions, buildAuditConclusionDownload } from './filingReviewExport.ts'

const evidence = { attachmentId: 'form', fileName: '备案表.doc', location: '第 68 段', quote: '姓名' }
const coverage = { status: 'partial', conclusions: [
  { id: 'c-date', domain: 'system', domainLabel: '系统信息与定级', title: '定级时间', conclusion: 'defect',
    reason: '定级报告未载明定级日期与落款日期', evidence: [], sources: ['本地规则'], ruleIds: ['classification_date'] },
  { id: 'c-r05', domain: 'responsibility', domainLabel: '责任与签章', title: '主管人员', conclusion: 'defect',
    reason: '报告主管人员与备案表表一三栏姓名均不一致', evidence: [evidence, { ...evidence, location: '第 50 段' }],
    sources: ['本地规则'], ruleIds: ['responsible_person'] },
  { id: 'c-pending', domain: 'system', domainLabel: '系统信息与定级', title: '表与报告的定级时间', conclusion: 'pending',
    reason: '缺少可确认属于同一对象、同一口径的双边实填日期', evidence: [], sources: ['子项回执'], ruleIds: ['classification_date'] },
  { id: 'c-attention', domain: 'other', domainLabel: '其他事项', title: '文字质量', conclusion: 'attention',
    reason: '“自上而下发为”疑为“分为”之误', evidence: [], sources: ['语义质量'], ruleIds: [], quality: true },
] }

test('补正告知单只消费统一终审结论：两条缺陷、无重复、无旧待核噪点', () => {
  const conclusions = filingAuditConclusions([], [], coverage)
  const entries = filingCorrectionNoticeEntries(conclusions)
  assert.equal(entries.defects.length, 2)
  assert.deepEqual(entries.defects.map(item => item.title), ['定级时间', '主管人员'])
  assert.equal(entries.pending.length, 1)
  assert.equal(entries.defects.filter(item => item.title === '主管人员').length, 1)
  assert.deepEqual(entries.defects[1].references, ['备案表.doc · 第 68 段', '备案表.doc · 第 50 段'])

  const notice = buildFilingCorrectionNotice({ title: '示例系统', revision: 2 }, entries, new Set())
  assert.equal((notice.text.match(/^- /gm) || []).length, 2)
  assert.equal((notice.text.match(/^- 主管人员/gm) || []).length, 1)
  assert.doesNotMatch(notice.text, /模型提示|R05-02 报告直接负责的主管人员/)
})

test('补正告知单的待核勾选项同样来自统一结论', () => {
  const entries = filingCorrectionNoticeEntries(filingAuditConclusions([], [], coverage))
  const notice = buildFilingCorrectionNotice({ title: '示例系统', revision: 2 }, entries, new Set([entries.pending[0].id]))
  assert.match(notice.text, /## 待补充核实/)
  assert.match(notice.text, /缺少可确认属于同一对象/)
})

test('人工复核后的有效结论进入补正告知单：确认升为缺陷，不采纳和已核对退出', () => {
  const [date, r05, pending, attention] = coverage.conclusions
  const reviewed = { status: 'partial', conclusions: [
    { ...date, effectiveConclusion: 'dismissed' },
    { ...r05, effectiveConclusion: 'checked' },
    { ...pending, effectiveConclusion: 'defect' },
    { ...attention, effectiveConclusion: 'defect' },
    { ...pending, id: 'c-other', title: '其他待核', reason: '仍需核实' },
    { ...attention, id: 'c-other-attention', title: '仍建议关注', reason: '仍为文字建议' },
  ] }
  const entries = filingCorrectionNoticeEntries(filingAuditConclusions([], [], reviewed))
  assert.deepEqual(entries.defects.map(item => item.title), ['表与报告的定级时间', '文字质量'])
  assert.deepEqual(entries.pending.map(item => item.title), ['其他待核'])
})

test('技术未完成只出现在审核范围，人工旧意见不能将其升级为补正缺陷', () => {
  const pending = coverage.conclusions[2]
  const result = filingAuditConclusions([], [], { status: 'partial', conclusions: [
    { ...pending, id: 'failure', reviewKind: 'technical', reason: '未返回回执', effectiveConclusion: 'defect' },
    { ...pending, id: 'ocr', reviewKind: 'technical', reason: 'OCR 未执行' },
    { ...pending, id: 'material', reviewKind: 'material' },
    { ...pending, id: 'external', reviewKind: 'external', reason: '待核名录' },
    coverage.conclusions[0], coverage.conclusions[3],
  ] })
  assert.deepEqual(result.conclusionCounts, { pending: 2, defect: 1, conflict: 0, attention: 1 })
  const entries = filingCorrectionNoticeEntries(result)
  assert.deepEqual(entries.pending.map(item => item.id), ['conclusion:material', 'conclusion:external'])
  assert.deepEqual(entries.defects.map(item => item.id), ['conclusion:c-date'])
})

test('单独导出解析不完整范围，每项技术异常只保留一处且不写入人工结论', () => {
  const reason = 'OCR 文字识别任务未执行'
  const c = { status: 'partial',
    pdfParses: [{ attachmentId: 'pdf', status: 'parsed', coverage: 'OPEN', job: 'job-101' }],
    gaps: [{ reviewKind: 'technical', attachmentId: 'pdf', reason, fileName: '表.pdf' }],
    conclusions: [{ ...coverage.conclusions[2], id: 'ocr', reviewKind: 'technical', reason }],
  }
  const result = filingAuditConclusions([], [], c)
  const download = buildAuditConclusionDownload(result, { title: '测试', scope: '整案', revision: 1, coverage: c },
    { ocr: { decision: 'confirmed' } })
  assert.match(download.text, /PDF 解析不完整.*job-101/)
  assert.equal(download.text.split(reason).length, 2)
  assert.doesNotMatch(download.text, /人工确认|待核实|补正缺陷/)
})
