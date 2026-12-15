import assert from 'node:assert/strict'
import test from 'node:test'
import { filingTopologyInventory, groupFilingTopologyInventory } from '../src/lib/filingReviewEvidence.ts'

const image = { attachmentId: 'a', fileName: '报告.docx', kind: 'image', visualRegionId: '图一',
  location: '第 11 段 · 内嵌图像 image1.png', quote: '边界防火墙' }
const line = { attachmentId: 'a', fileName: '报告.docx', location: '第 9 段', quote: '边界部署防火墙' }
const sameLocation = { ...line, quote: '两区通过防火墙交换数据' }
const equipment = { field: 'topology_asset_identity', status: 'matched',
  subject: '防火墙', message: '名称一致', evidence: [image, line] }
const link = { domain: 'topology', key: 'topology_visual_links', status: 'pending',
  subject: '防火墙与服务器组', message: '端点待核', evidence: [image, line, sameLocation] }

test('逐图补充关系回执，保留同段独立引文、重复设备实例及不同附件边界', () => {
  const result = filingTopologyInventory([equipment], { id: 'a' }, { items: [
    { ...link, key: equipment.field, subject: equipment.subject, status: 'checked' },
    link, { ...link },
    { ...link, evidence: [{ ...image, visualRegionId: '图二' }] },
    { ...link, evidence: [{ ...image, attachmentId: 'b' }] },
    { ...link, domain: 'consistency', subject: '无关领域' },
    { ...link, key: 'topology_visual_nodes', subject: '防火墙（公众区）', status: 'checked' },
    { ...link, key: 'topology_visual_nodes', subject: '防火墙（区域边界）', status: 'pending' },
    { ...link, key: 'topology_visual_containment', subject: '服务区包含专有区', status: 'defect' },
  ] })
  const groups = groupFilingTopologyInventory(result)
  assert.equal(groups.length, 2)
  assert.equal(groups[0].rows.length, 5)
  assert.equal(groups[1].rows.length, 1)
  assert.equal(groups[1].image.visualRegionId, '图二')
  assert.equal(groups[0].rows.filter(row => row.field === equipment.field).length, 1)
  const relation = groups[0].rows.find(row => row.field === link.key)
  assert.deepEqual(relation.report, [line, sameLocation])
  assert.equal(relation.status, 'pending')
  assert.deepEqual(groups[0].rows.filter(row => row.field === 'topology_visual_nodes')
    .map(row => row.status).sort(), ['matched', 'pending'])
  assert.equal(groups[0].rows.find(row => row.field === 'topology_visual_containment').status, 'different')
})

test('历史回执缺少双边依据时不展示为核对通过，跨材料引文不参与作证', () => {
  const result = filingTopologyInventory([], undefined, { items: [
    { ...link, evidence: undefined },
    { ...link, status: 'checked', evidence: [image, { ...line, attachmentId: 'b' }] },
    { ...link, key: 'topology_visual_zones', subject: '区域甲', status: 'unknown', evidence: [image] },
  ] })
  assert.equal(result.length, 2)
  assert.ok(result.every(row => row.status === 'pending' && row.report.length === 0))
})

test('图像不可核实或正文没有定位，仍显示为待核', () => {
  for (const evidence of [
    [{ ...image, verificationStatus: 'unverifiable' }, line],
    [image, { ...line, location: '' }],
    [{ ...image, location: '' }, line],
  ]) {
    const [row] = filingTopologyInventory([], undefined, { items: [{ ...link, status: 'checked', evidence }] })
    assert.equal(row.status, 'pending')
  }
})
