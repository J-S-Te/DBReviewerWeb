import assert from 'node:assert/strict'
import { test } from 'node:test'
import { reviewRows, wordEvidenceTarget, wordLayoutParagraphIndex, wordPreviewParagraph } from './filingReviewEvidence.ts'

test('按附件标识和归档成员完整路径定位同名 Word 的原文段号', () => {
  const first = { id: 'a', fileName: '材料.zip', kind: 'filing_package' }
  const chosen = { ...first, id: 'b' }
  assert.deepEqual(wordEvidenceTarget({ attachmentId: 'b', fileName: '材料.zip / 定稿/备案表.docx',
    location: '第 5 段', quote: '系统名称：平台' }, [first, chosen]),
  { attachment: chosen, member: '定稿/备案表.docx', paragraph: 5 })
})

test('仅使用解析器返回的原始段号，图片、缺失和跳过的段落不产生定位', () => {
  const source = { id: 'word', fileName: '材料.DOC', kind: 'filing_form' }
  const evidence = { attachmentId: source.id, fileName: source.fileName, location: '第 2 段' }
  assert.equal(wordEvidenceTarget({ ...evidence, kind: 'image' }, [source])?.paragraph, undefined)
  assert.equal(wordEvidenceTarget({ ...evidence, attachmentId: 'removed' }, [source]), undefined)
  const document = { sections: [{ title: '一、单位情况', titleParagraph: 2,
    paragraphs: ['系统名称：平台', '系统名称：平台'], paragraphNumbers: [3, 5] }] }
  assert.equal(wordPreviewParagraph(document, 2), '一、单位情况')
  assert.equal(wordPreviewParagraph(document, 4), undefined)
  assert.equal(wordPreviewParagraph(document, 5), '系统名称：平台')
})

test('切换附件只显示当前附件的审核依据，并保留适用的无出处规则', () => {
  const form = { id: 'form', fileName: '材料.docx', kind: 'filing_form' }
  const report = { ...form, id: 'report', kind: 'classification_report' }
  const items = [{ ruleId: 'object_number' }, { ruleId: 'assets' }, { ruleId: 'protection_level' }]
  const formEvidence = { attachmentId: 'form', fileName: form.fileName, location: '第 2 段', quote: '备案表级别' }
  const reportEvidence = { ...formEvidence, attachmentId: 'report', quote: '定级报告级别' }
  const checks = new Map([
    ['assets', { evidence: [reportEvidence] }],
    ['protection_level', { evidence: [reportEvidence, formEvidence] }],
  ])
  const selected = reviewRows(items, checks, form)
  assert.deepEqual(selected.map(row => row.item.ruleId), ['object_number', 'protection_level'])
  assert.deepEqual(selected[1].citations, [{ evidence: formEvidence, index: 1 }])
  assert.deepEqual(reviewRows(items, checks, report).map(row => row.item.ruleId), ['assets', 'protection_level'])
  assert.equal(reviewRows(items, checks).length, 3)
})

test('证据打开归档成员后按完整路径收窄批注', () => {
  const archive = { id: 'archive', fileName: '材料包.zip', kind: 'filing_package' }
  const item = { ruleId: 'seals' }
  const first = { attachmentId: archive.id, fileName: '材料包.zip / 草稿/备案表.docx' }
  const second = { ...first, fileName: '材料包.zip / 定稿/备案表.docx' }
  const checks = new Map([['seals', { evidence: [first, second] }]])
  assert.equal(reviewRows([item], checks, archive)[0].citations.length, 2)
  assert.deepEqual(reviewRows([item], checks, archive, '定稿/备案表.docx')[0].citations,
    [{ evidence: second, index: 1 }])
})

test('备案表的表三和表六缺项在当前附件批注中可见', () => {
  const form = { id: 'form', fileName: '备案表.docx', kind: 'filing_form' }
  const items = [{ ruleId: 'responsible_person' }, { ruleId: 'carried_data' }]
  const checks = new Map(items.map(item => [item.ruleId, { status: 'manual', evidence: [] }]))
  assert.deepEqual(reviewRows(items, checks, form).map(row => row.item.ruleId),
    ['responsible_person', 'carried_data'])
})

test('旧版专家意见附件不生成适用规则批注', () => {
  const attachment = { id: 'legacy', fileName: '历史专家意见表.docx', kind: 'expert_opinion' }
  const items = [{ ruleId: 'classification_date' }, { ruleId: 'responsible_person' }]
  assert.deepEqual(reviewRows(items, new Map(), attachment), [])
})

test('版式定位使用正文和表格中的原文，保留原始段号', () => {
  const original = { sections: [{ title: '一、单位情况', titleParagraph: 2,
    paragraphs: ['系统名称： 测试平台', '联系电话'], paragraphNumbers: [4, 7] }] }
  const rendered = ['一、单位情况', '', '系统名称：测试平台', '联系电话']
  assert.equal(wordLayoutParagraphIndex(original, 4, rendered), 2)
  assert.equal(wordLayoutParagraphIndex(original, 3, rendered), undefined)
  assert.equal(wordLayoutParagraphIndex({ ...original, truncated: true }, 7, rendered), undefined)
})

test('版式定位只在正文顺序能消除歧义时选中重复的段落', () => {
  const original = { sections: [{ title: '正文',
    paragraphs: ['甲表', '联系人', '乙表', '联系人'], paragraphNumbers: [1, 2, 3, 4] }] }
  assert.equal(wordLayoutParagraphIndex(original, 4, ['甲表', '联系人', '', '乙表', '联系人']), 4)
  assert.equal(wordLayoutParagraphIndex(original, 4, ['甲表', '联系人', '乙表']), undefined)
  assert.equal(wordLayoutParagraphIndex(original, 4, ['乙表', '联系人', '甲表', '联系人']), undefined)
})

test('跨页拆段不影响按相邻表格文字定位重复的单元格', () => {
  const original = { sections: [{ title: '正文', paragraphs: [
    '备案单位', '信息化中心', '该段在版式预览中跨页', '运营单位', '信息化中心', '联系人电话',
  ], paragraphNumbers: [94, 95, 100, 114, 115, 116] }] }
  const rendered = ['备案单位', '信息化中心', '该段在版式', '预览中跨页',
    '运营单位', '信息化中心', '联系人电话']
  assert.equal(wordLayoutParagraphIndex(original, 95, rendered), 1)
  assert.equal(wordLayoutParagraphIndex(original, 115, rendered), 5)
})

test('局部共有文字顺序不同或重复项数目不同时保留文字定位', () => {
  const original = { sections: [{ title: '正文', paragraphs: [
    '联系人信息', '姓名', '部门', '姓名', '部门', '所属单位',
  ], paragraphNumbers: [1, 2, 3, 4, 5, 6] }] }
  assert.equal(wordLayoutParagraphIndex(original, 4,
    ['联系人信息', '部门', '姓名', '部门', '姓名', '所属单位']), undefined)
  assert.equal(wordLayoutParagraphIndex(original, 4,
    ['联系人信息', '姓名', '部门', '部门', '所属单位']), undefined)
})
