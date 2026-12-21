import assert from 'node:assert/strict'
import test, { beforeEach } from 'node:test'
import { newBatch, newObject, newPage } from '../src/operator/assistant/batch.ts'
import { draftKey } from '../src/operator/assistant/fields.ts'
import { selectedChanges } from '../src/operator/assistant/librarySelection.ts'
import * as library from '../src/operator/assistant/library.ts'

const owner = draftKey('A', '甲')
const peer = draftKey('B', '甲')
const other = draftKey('B', '乙')
const name = 'form_t2_01_system_name'
const image = 'form_t4_cloud_proof'
const data = 'form_t6_01_name'
const phone = 'form_t1_06_phone'
const report = 'report_r04_data'
const guides = [name, image, data, phone, report, 'form_t2_index'].map(fieldId => ({
  fieldId, section: fieldId, validatorRule: { type: 'text' },
}))
const proof = 'data:image/jpeg;base64,QUJD'
const files = new Map()
let denied = ''
beforeEach(() => {
  files.clear()
  denied = ''
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: key => files.get(key) ?? null,
    removeItem: key => files.delete(key),
    setItem: (key, value) => {
      if (key === denied) throw new DOMException('full', 'QuotaExceededError')
      files.set(key, value)
    },
  } })
})

/**
 * 用途 构造不同对象、多张表六与未解决检查并存的批次。
 * 参数 无。
 * 返回值 每次测试独立编辑的材料。
 */
function fixture() {
  const batch = newBatch()
  batch.shared.values[phone] = '未授权的联系方式'
  batch.objects.push(newObject())
  batch.selected = 1
  const obj = batch.objects[1]
  obj.values = { [name]: '系统甲', [image]: proof }
  obj.sheets.push(newPage())
  obj.current = 1
  obj.sheets[1].values[data] = '考勤'
  obj.pending[report] = { edited: true, message: '检查原文', sources: [data] }
  return batch
}

test('迁移旧草稿并共用单份证明图，清空当前草稿后仍可从版本恢复', () => {
  files.set(owner, JSON.stringify({ [name]: '旧值' }))
  assert.equal(library.readLocalDraft(owner, guides).objects[0].values[name], '旧值')
  const draft = fixture()
  library.writeLocalDraft(owner, draft)
  library.checkpoint(owner, draft, '采纳前')
  draft.objects[1].values[name] = '修改后'
  library.writeLocalDraft(owner, draft)
  assert.equal(library.readLocalDraft(owner, guides).objects[1].values[name], '修改后')
  assert.equal([...files.values()].filter(value => value.includes(proof)).length, 1)
  assert.ok(!files.get(owner).includes(proof))
  assert.deepEqual(library.versions(peer), [])
  const [version] = library.versions(owner)
  library.clearLocalDraft(owner)
  assert.equal(files.has(owner), false)
  assert.throws(() => library.openVersion(peer, version, guides))
  const recovered = library.openVersion(owner, version, guides)
  assert.equal(recovered.objects[1].values[name], '系统甲')
  assert.equal(recovered.objects[1].values[image], proof)
  assert.ok(recovered.objects[1].pending[report].edited)
  library.removeVersion(owner, version)
  assert.ok(![...files.values()].join('').includes(proof))
})

test('图片独立写入后主记录空间不足须回滚，不遗留图片或覆盖旧稿', () => {
  files.set(owner, '{}')
  denied = owner
  assert.throws(() => library.writeLocalDraft(owner, fixture()), /空间|容量/)
  assert.deepEqual([...files.entries()], [[owner, '{}']])
})

test('备份可脱离原浏览器恢复张次、证明和风险，拒绝跨账号、污染键和伪造字段', () => {
  const exported = library.backup(owner, fixture())
  assert.doesNotMatch(exported, /检查原文|sources/)
  const draft = library.restoreBackup(owner, exported, guides)
  assert.equal(draft.selected, 1)
  assert.equal(draft.objects[1].current, 1)
  assert.equal(draft.objects[1].sheets[1].values[data], '考勤')
  assert.ok(draft.objects[1].pending[report].edited)
  assert.equal(draft.objects[1].values[image], proof)
  assert.throws(() => library.restoreBackup(peer, exported, guides))
  for (const text of ['{}', 'x', exported.replace(name, '__proto__'),
    exported.replace(name, 'form_t2_index'), exported.replace(name, 'constructor')]) {
    assert.throws(() => library.restoreBackup(owner, text, guides))
  }
  assert.deepEqual([...files], [])
})

test('分工包按同单位指定收件人接收，只能逐项采纳有效文字差异', () => {
  const current = { [name]: '系统甲', [data]: '考勤', [phone]: '未授权', [image]: proof }
  const packet = library.prepareShare(owner, 'B', [name, data], current, guides)
  assert.doesNotMatch(packet, /未授权|base64/)
  assert.throws(() => library.receiveShare(owner, packet, guides))
  assert.throws(() => library.receiveShare(other, packet, guides))
  const sender = library.receiveShare(peer, packet, guides)
  assert.equal(sender.sender, 'A')
  assert.deepEqual(sender.values, { [name]: '系统甲', [data]: '考勤' })
  const old = { [name]: '系统乙' }
  assert.deepEqual(selectedChanges([name], sender.values, old, guides), { [name]: '系统甲' })
  assert.deepEqual(old, { [name]: '系统乙' })
  for (const id of ['__proto__', 'constructor', image, 'form_t2_index', '未知']) {
    assert.throws(() => library.prepareShare(owner, 'B', [id], current, guides))
    assert.throws(() => library.receiveShare(peer, packet.replace(name, id), guides))
  }
  assert.throws(() => library.prepareShare(owner, '', [name], current, guides))
  assert.throws(() => selectedChanges([phone], sender.values, old, guides))
})

test('企业资料按自然日到期，地区模板分版本切换，不覆盖旧版和其他账号', () => {
  const yesterday = new Date(2026, 11, 17, 23, 59)
  assert.equal(library.validity('2026-12-16', yesterday), '已过期')
  assert.equal(library.validity('2026-12-17', yesterday), '今天到期')
  assert.equal(library.validity('2027-01-16', yesterday), '即将到期')
  assert.equal(library.validity('2027-01-17', yesterday), '有效')
  assert.throws(() => library.validity('2026-02-31', yesterday))
  const entry = { kind: 'region', label: '杭州', version: '1', expires: '',
    notes: '补盖印章', values: { [data]: '考勤' } }
  const first = library.addReference(owner, entry, guides)
  const second = library.addReference(owner, { ...entry, version: '2', notes: '复核' }, guides)
  assert.throws(() => library.addReference(owner, entry, guides))
  assert.throws(() => library.addReference(owner, { ...entry, version: '3', values: { [image]: proof } }, guides))
  library.activate(owner, first.id, guides)
  assert.equal(library.references(owner, guides).active, first.id)
  assert.equal(library.references(owner, guides).items.length, 2)
  assert.deepEqual(library.references(peer, guides).items, [])
  library.activate(owner, second.id, guides)
  assert.equal(library.references(owner, guides).active, second.id)
  assert.equal(library.references(owner, guides).items.find(item => item.id === first.id).notes, '补盖印章')
})

test('分工包不能带出条件收起的内容，合并时须一并复核启用条件', () => {
  const toggle = 'form_t4_cloud_used'
  const fields = [
    { fieldId: toggle, validatorRule: { type: 'select', options: ['是', '否'] } },
    { fieldId: name, showWhen: { fieldId: toggle, option: '是' } },
  ]
  const current = { [toggle]: '否', [name]: '保留旧名' }
  const incoming = { [toggle]: '是', [name]: '新值' }
  assert.throws(() => library.prepareShare(owner, 'B', [name], current, fields))
  assert.throws(() => selectedChanges([name], incoming, current, fields))
  assert.deepEqual(selectedChanges([name, toggle], incoming, current, fields), incoming)
})

test('独立证明图丢失时拒绝降级为缺图草稿，不能读取其他单位的同名图片', () => {
  library.writeLocalDraft(owner, fixture())
  const key = [...files.keys()].find(key => key !== owner)
  files.set(key.replace(owner, other), files.get(key))
  files.delete(key)
  assert.throws(() => library.readLocalDraft(owner, guides), /证明图/)
})

test('已过期地区版本不可切换，删除启用版本后停用该地区参考', () => {
  const old = { kind: 'region', label: '杭州', version: '旧版', expires: '2000-01-01',
    notes: '参考', values: {} }
  const record = library.addReference(owner, old, guides)
  assert.throws(() => library.activate(owner, record.id, guides))
  const active = library.addReference(owner, { ...old, version: '新版', expires: '' }, guides)
  library.activate(owner, active.id, guides)
  library.removeReference(owner, active.id, guides)
  assert.equal(library.references(owner, guides).active, '')
  assert.equal(library.references(owner, guides).items.length, 1)
})

test('多笔风险按核对时间写入后，备份按指引顺序恢复也保留每笔的实际关联表六', () => {
  const draft = fixture()
  const obj = draft.objects[1]
  obj.pending[report].sourceSheet = obj.sheets[1].values
  obj.pending[name] = { edited: false, sources: [phone], message: '不持久化的反馈' }
  const file = library.backup(owner, draft)
  const recovered = library.restoreBackup(owner, file, guides)
  const item = recovered.objects[1]
  assert.deepEqual(item.pending[name].sources, [phone])
  assert.deepEqual(item.pending[report].sources, [data])
  assert.equal(item.pending[report].sourceSheet, item.sheets[1].values)
})

test('过多版本只淘汰最早一份，草稿和其他版本仍在引用的证明不可回收', () => {
  const draft = fixture()
  library.writeLocalDraft(owner, draft)
  for (let i = 1; i <= 21; i++) {
    draft.objects[1].values[name] = String(i)
    library.checkpoint(owner, draft, '版本 ' + i)
  }
  const snapshots = library.versions(owner)
  assert.equal(snapshots.length, 20)
  assert.equal(snapshots.at(-1).label, '版本 2')
  assert.equal(library.openVersion(owner, snapshots[0], guides).objects[1].values[image], proof)
  assert.equal(library.readLocalDraft(owner, guides).objects[1].values[image], proof)
})

test('过期或损坏的历史记录不妨碍独立纯文字草稿继续自动保存', () => {
  const batch = newBatch()
  batch.objects[0].values[name] = '新号'
  files.set(owner + '.versions', 'bad')
  library.writeLocalDraft(owner, batch)
  assert.equal(library.readLocalDraft(owner, guides).objects[0].values[name], '新号')
  assert.throws(() => library.versions(owner))
})

test('先勾子栏再勾父栏时按指引顺序输出，工作台逐项编辑能先启用再填写', () => {
  const toggle = 'form_t4_cloud_used'
  const fields = [
    { fieldId: toggle, validatorRule: { type: 'select', options: ['是', '否'] } },
    { fieldId: name, showWhen: { fieldId: toggle, option: '是' } },
  ]
  const incoming = { [toggle]: '是', [name]: '云上平台' }
  assert.deepEqual(Object.keys(selectedChanges([name, toggle], incoming, {}, fields)), [toggle, name])
})

test('损坏草稿救援仅导出本机原文和本单位可读的被引用图片，不伪装成可恢复的整批备份', () => {
  files.set(owner, '不完整原文')
  const raw = library.rescue(owner)
  assert.equal(JSON.parse(raw).raw, '不完整原文')
  assert.throws(() => library.restoreBackup(owner, raw, guides))
  files.delete(owner)
  assert.throws(() => library.rescue(owner))
  library.writeLocalDraft(owner, fixture())
  const key = [...files.keys()].find(key => key !== owner)
  files.set(key.replace(owner, other), '其他单位的图片')
  const archive = library.rescue(owner)
  assert.ok(archive.includes(proof))
  assert.ok(!archive.includes('其他单位的图片'))
  const saved = files.get(owner)
  const truncated = saved.slice(0, -2)
  files.set(owner, truncated)
  assert.throws(() => library.readLocalDraft(owner, guides))
  const damaged = JSON.parse(library.rescue(owner))
  assert.equal(damaged.raw, truncated)
  assert.ok(damaged.indexDamaged)
  assert.deepEqual(damaged.images, [])
  assert.equal(files.get(owner), truncated)
  files.set(owner, saved)
  files.delete(key)
  assert.throws(() => library.readLocalDraft(owner, guides))
  assert.equal(JSON.parse(library.rescue(owner)).raw, files.get(owner))
})
