import test from 'node:test'
import assert from 'node:assert/strict'
import { buildFilingReviewDownload } from '../src/lib/filingReviewExport.ts'

test('export shows local passes once and keeps only the primary pending result', () => {
  const pass = { ruleId: 'responsible_person', key: 'supervisor', scopeKey: 'A', title: '直接主管',
    status: 'checked', message: '主管人员已核对一致' }
  const pending = { ruleId: 'responsible_person', key: 'phone', scopeKey: 'A', title: '联系电话',
    status: 'insufficient_evidence', message: '尚未收到可验证的检查点回执' }
  const gap = { subcheckRuleId: pending.ruleId, subcheckKey: pending.key, subcheckScopeKey: 'A',
    attachmentId: 'a', location: '表一', reason: pending.message }
  const issue = { issueId: 'same-gap', ruleId: pending.ruleId, checkKey: pending.key, kind: 'coverage',
    status: 'pending', source: 'coverage', message: pending.message,
    evidence: [{ attachmentId: 'a', location: '表一' }] }
  const staleSummary = { ...issue, issueId: 'old-pass', kind: 'pending', source: 'summary',
    message: pass.message, checkKey: pass.key }
  const result = buildFilingReviewDownload([{
    item: { ruleId: pending.ruleId, title: '主管人员' },
    check: { status: 'manual', message: pending.message }, citations: [], issues: [issue, staleSummary],
  }], [], { title: '测试备案', scope: '全部审核项', revision: 1,
    coverage: { status: 'partial', subchecks: [pass, pending], gaps: [gap] } })
  assert.equal(result.text.split('\r\n').filter(Boolean).length, 3)
  assert.equal(result.text.match(/尚未收到可验证的检查点回执/g)?.length, 1)
  assert.match(result.text, /"已通过汇总","已通过"/u)
  assert.equal(result.text.match(/主管人员已核对一致/g)?.length, 1)
})

test('export preserves separate defects on different objects even when their message matches', () => {
  const base = { ruleId: 'assets', checkKey: 'r02', kind: 'defect',
    status: 'confirmed', source: 'deepseek', message: '缺失法定要素' }
  const list = ['a', 'b'].map(id => ({ ...base, issueId: id, evidence: [{ attachmentId: id,
    fileName: id + '.docx', location: '第2段', quote: '未填写' }] }))
  const result = buildFilingReviewDownload([{
    item: { ruleId: 'assets', title: '被测对象资产' }, check: { status: 'fail', message: base.message },
    citations: [], issues: list,
  }], [], { title: '测试备案', scope: '全部审核项', revision: 1 })
  assert.equal(result.text.match(/缺失法定要素/g)?.length, 2)
  assert.match(result.text, /a\.docx/u)
  assert.match(result.text, /b\.docx/u)
})

test('全面审核跨章疑点及未核验范围分行导出，范围不进入问题数', async () => {
  const { filingAuditConclusions, buildAuditConclusionDownload } = await import('../src/lib/filingReviewExport.ts')
  const coverage = { status: 'complete', comprehensive: { status: 'partial', reviewed: 2, unresolved: 1,
    limitations: ['服务中断缺少原句。', '服务中断缺少原句。'] },
  conclusions: [{ id: 'comprehensive:one', domain: 'system', domainLabel: '系统信息与定级',
    title: '业务信息等级与最终结论', reason: '请核对两处等级', checkKey: 'business_grade',
    ruleIds: ['protection_level'], sources: ['全面审核'], conclusion: 'pending',
    evidence: [8, 20].map(n => ({ attachmentId: 'a', fileName: '报告.docx', location: '第 ' + n + ' 段', quote: '核对原句' + n })) }] }
  const context = { title: '合成测试', scope: '全部审核项', revision: 1, coverage }
  const result = filingAuditConclusions([], [], coverage)
  assert.equal(result.conclusionList.length, 1)
  for (const csv of [buildFilingReviewDownload([], [], context), buildAuditConclusionDownload(result, context)]) {
    assert.equal(csv.text.match(/服务中断缺少原句/g)?.length, 1)
    assert.equal(csv.text.match(/请核对两处等级/g)?.length, 1)
    assert.match(csv.text, /第 8 段/u)
    assert.match(csv.text, /第 20 段/u)
  }
})
