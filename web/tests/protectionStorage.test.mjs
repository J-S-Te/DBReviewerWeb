import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import {
  PLATFORM_BACKUP_SEGMENT, PROTECTION_PLAINTEXT_NOTICE, canReleaseConfirmedBackup, clearOwnerProtectionBackups,
  countProtectionBackups, hasProtectionBackup, listProtectionBackupKeys, protectionBackupKey, protectionBackupPrefix,
  protectionClearMessage, releaseProtectionReference, removeProtectionBackup,
} from '../src/operator/assistant/protectionStorage.ts'

class FakeStorage {
  #items = new Map()
  failRemove = new Set()
  get length() { return this.#items.size }
  key(index) { return [...this.#items.keys()][index] ?? null }
  getItem(key) { return this.#items.has(key) ? this.#items.get(key) : null }
  setItem(key, value) { this.#items.set(key, String(value)) }
  removeItem(key) { if (this.failRemove.has(key)) throw new Error('storage blocked'); this.#items.delete(key) }
}
const ownerA = 'grade-business.filing-assistant.v1.' + JSON.stringify(['user-a', 'unit-a'])
const ownerB = 'grade-business.filing-assistant.v1.' + JSON.stringify(['user-b', 'unit-a'])
const task1 = '11111111-1111-4111-8111-111111111111'
const task2 = '22222222-2222-4222-8222-222222222222'
function fixture() {
  const storage = new FakeStorage()
  const legacy = JSON.stringify({ form_cover_unit_name: '旧版本机草稿', _pendingChecks: ['x'] })
  const backups = {
    a1: JSON.stringify({ version: 1, taskId: task1, baseRevision: 2, content: { schemaVersion: 1, shared: { proof: 'data:image/png;base64,明文' } } }),
    a2: JSON.stringify({ version: 1, taskId: task2, baseRevision: 1, content: { schemaVersion: 1 } }),
    b1: JSON.stringify({ version: 1, taskId: task1, baseRevision: 1, content: { schemaVersion: 1 } }),
  }
  storage.setItem(ownerA, legacy)
  storage.setItem(ownerA + '.versions', '["本机历史版本保留"]')
  storage.setItem(ownerA + '.library', '["资料库明文保留"]')
  storage.setItem(ownerA + '.legacy-migration', '{"taskId":"x"}')
  storage.setItem(protectionBackupKey(ownerA, task1), backups.a1)
  storage.setItem(protectionBackupKey(ownerA, task2), backups.a2)
  storage.setItem(protectionBackupKey(ownerB, task1), backups.b1)
  storage.setItem(ownerA + '.platform-backup-not-ours', '不同后缀不删除')
  return { storage, legacy, backups }
}

test('明文存储提示明确且不把浏览器副本说成加密；仅统计当前 owner 的 platform-backup.*', () => {
  assert.match(PROTECTION_PLAINTEXT_NOTICE, /浏览器明文存储/)
  assert.match(PROTECTION_PLAINTEXT_NOTICE, /证明图/)
  assert.match(PROTECTION_PLAINTEXT_NOTICE, /共用设备.*清除/)
  assert.doesNotMatch(PROTECTION_PLAINTEXT_NOTICE, /加密保存|已加密|密文/)
  assert.equal(PLATFORM_BACKUP_SEGMENT, '.platform-backup.')
  const { storage } = fixture()
  assert.equal(countProtectionBackups(storage, ownerA), 2)
  assert.deepEqual(listProtectionBackupKeys(storage, ownerA), [protectionBackupKey(ownerA, task1), protectionBackupKey(ownerA, task2)])
  assert.equal(countProtectionBackups(storage, ownerB), 1)
  assert.equal(hasProtectionBackup(storage, ownerA, task1), true)
  assert.equal(hasProtectionBackup(storage, ownerB, task2), false)
})

test('确认清除只删当前 owner 的两个备份键，旧本机草稿、资料库版本、其他账号备份全部保留', () => {
  const { storage, legacy, backups } = fixture()
  const result = clearOwnerProtectionBackups(storage, ownerA)
  assert.deepEqual(result.removed, [protectionBackupKey(ownerA, task1), protectionBackupKey(ownerA, task2)])
  assert.deepEqual(result.failed, [])
  assert.equal(result.remaining, 0)
  assert.equal(storage.getItem(protectionBackupKey(ownerA, task1)), null)
  assert.equal(storage.getItem(protectionBackupKey(ownerA, task2)), null)
  assert.equal(storage.getItem(ownerA), legacy, '旧版本机草稿原文不变')
  assert.equal(storage.getItem(ownerA + '.versions'), '["本机历史版本保留"]')
  assert.equal(storage.getItem(ownerA + '.library'), '["资料库明文保留"]')
  assert.equal(storage.getItem(ownerA + '.legacy-migration'), '{"taskId":"x"}')
  assert.equal(storage.getItem(protectionBackupKey(ownerB, task1)), backups.b1, '其他 owner 的备份不动')
  assert.equal(storage.getItem(ownerA + '.platform-backup-not-ours'), '不同后缀不删除')
  assert.equal(countProtectionBackups(storage, ownerB), 1)
})

test('清除后更新内存 saved 为空，guard 仍匹配；当前页继续编辑会重建保护，保存成功引用再次一致', () => {
  const { storage } = fixture()
  const key = protectionBackupKey(ownerA, task1)
  let saved = storage.getItem(key)
  assert.equal(storage.getItem(key), saved, '清理前 guard 匹配')
  clearOwnerProtectionBackups(storage, ownerA)
  saved = releaseProtectionReference(storage, ownerA, task1, saved)
  assert.equal(saved, null, '删除当前键后内存引用归空，避免被误判其他页面修改')
  assert.equal(storage.getItem(key), saved, '清理后 guardDraft 应继续通过，页面仍可编辑')
  // 下一次未保存编辑的 save() 重新写入保护副本；guard 先过再写。
  const rewritten = JSON.stringify({ version: 1, taskId: task1, baseRevision: 2, content: { schemaVersion: 1, shared: { edit: '新输入' } } })
  assert.equal(storage.getItem(key), saved)
  storage.setItem(key, rewritten)
  saved = storage.getItem(key)
  assert.equal(saved, rewritten)
  assert.equal(countProtectionBackups(storage, ownerA), 1, '后续编辑可能重建保护，等待平台确认保存再自动清理')
  // 清除其它任务或其它 owner 的键不会把当前任务的 saved 误置空。
  const current = saved
  removeProtectionBackup(storage, ownerA, task2)
  assert.equal(storage.getItem(key), current, '清理其他任务不动当前任务引用副本')
  removeProtectionBackup(storage, ownerB, task1)
  assert.equal(storage.getItem(key), current, '清理其他账号不动当前任务引用副本')
})

test('删除失败时不谎报清除完成，保留仍可恢复的引用与剩余计数', () => {
  const { storage } = fixture()
  storage.failRemove.add(protectionBackupKey(ownerA, task1))
  const result = clearOwnerProtectionBackups(storage, ownerA)
  assert.deepEqual(result.removed, [protectionBackupKey(ownerA, task2)])
  assert.deepEqual(result.failed, [protectionBackupKey(ownerA, task1)])
  assert.equal(result.remaining, 1)
  const saved = storage.getItem(protectionBackupKey(ownerA, task1))
  assert.equal(releaseProtectionReference(storage, ownerA, task1, saved), saved, '未删掉的备份仍匹配当前引用')
  assert.match(protectionClearMessage(1, 1, true), /仍有 1 份未能清除/)
})

test('仅平台已确认保存且无未保存修改、任务匹配、无并发本机变化时允许自动清理', () => {
  const clean = { phase: 'saved', taskId: task1, activeTaskId: task1, hasUnsavedChanges: false, changedElsewhere: false }
  assert.equal(canReleaseConfirmedBackup(clean), true)
  for (const phase of ['saving', 'dirty', 'error', 'conflict', 'disabled']) {
    assert.equal(canReleaseConfirmedBackup({ ...clean, phase }), false, phase + ' 不得提前删恢复副本')
  }
  assert.equal(canReleaseConfirmedBackup({ ...clean, hasUnsavedChanges: true }), false, '保存回执后在途新编辑尚未保存，保留保护')
  assert.equal(canReleaseConfirmedBackup({ ...clean, changedElsewhere: true }), false, '其他页面改写本机副本时不删除')
  assert.equal(canReleaseConfirmedBackup({ ...clean, taskId: task2 }), false, '状态不属于当前任务')
  assert.equal(canReleaseConfirmedBackup({ ...clean, activeTaskId: null }), false)
})

test('清除提示区分未保存与已确认：未同步只留在内存、明确不等于已保存；干净页说明平台版本不受影响', () => {
  const unsynced = protectionClearMessage(2, 0, true)
  assert.match(unsynced, /已清除当前账号在此浏览器的 2 份平台明文离页保护副本/)
  assert.match(unsynced, /未保存到平台的修改现在只在内存中.*离开可能丢失/)
  assert.match(unsynced, /清除不等于已保存/)
  assert.doesNotMatch(unsynced, /当前(?:页面)?已保存|已保存到平台|可以安全离开/)
  const clean = protectionClearMessage(1, 0, false)
  assert.match(clean, /平台已确认的任务和版本不受影响/)
  assert.match(clean, /后续新的未保存编辑可能重新生成明文保护副本/)
  assert.match(clean, /确认保存且无未保存修改后会自动清理/)
  assert.match(protectionClearMessage(0, 0, false), /没有可清除/)
})

test('工作台与任务面板接线使用明文提示、确认清理和安全的自动释放条件', () => {
  const workbench = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
  const panel = readFileSync(new URL('../src/operator/assistant/PlatformTaskPanel.vue', import.meta.url), 'utf8')
  assert.match(workbench, /PROTECTION_PLAINTEXT_NOTICE/)
  assert.match(workbench, /class="protection-banner"/)
  assert.match(workbench, /当前账号在此浏览器留有 \{\{ localProtectionCount \}\} 份平台任务离页保护副本/)
  assert.match(workbench, /清除本机保护副本…/)
  assert.match(workbench, /清除本机平台明文保护副本？/)
  assert.match(workbench, /清除不等于已保存，平台保存状态不会因此变为已保存/)
  assert.match(workbench, /不会删除旧版本机草稿、资料库、本机历史版本、平台已确认任务/)
  assert.match(workbench, /clearOwnerProtectionBackups\(localStorage, currentOwner\)/)
  const clearFn = workbench.slice(workbench.indexOf('function clearPlatformProtection()'), workbench.indexOf('function openTool'))
  assert.match(clearFn, /releaseProtectionReference\(localStorage, currentOwner, activeTask\.value\.id, saved\)/)
  assert.doesNotMatch(clearFn, /taskSaveState\.value\s*=/, '清除副本不能改写平台保存状态')
  assert.doesNotMatch(clearFn, /batch\.value\s*=/, '清除副本不能清空当前页面内容')
  const saverBlock = workbench.slice(workbench.indexOf('const saver = new TaskSaver'), workbench.indexOf('const platformStatus'))
  assert.match(saverBlock, /if \(state\.phase === 'saved'\) releaseConfirmedProtection\(state\)/)
  assert.match(workbench, /canReleaseConfirmedBackup\(\{ phase: state\.phase/)
  assert.match(workbench, /if \(previous\) releaseConfirmedProtection\(taskSaveState\.value, previous\)/, '切账号只释放旧 owner 的已确认干净副本')
  const disposeBlock = workbench.slice(workbench.indexOf('onScopeDispose(() => {'), workbench.indexOf('</script>'))
  assert.match(disposeBlock, /releaseConfirmedProtection\(taskSaveState\.value\)[\s\S]*saver\.dispose\(\)/)
  assert.match(workbench, /clean version|干净的已确认版本可从平台重新取得/)
  assert.doesNotMatch(workbench, /saved = writeProtectionRaw\(working, detail\.id, detail\.currentRevision\)/, '仅打开干净任务不再写明文基线副本')
  assert.match(panel, /PROTECTION_PLAINTEXT_NOTICE/)
  assert.match(panel, /protectionCount/)
  assert.match(panel, /emit\('clearProtection'\)/)
  assert.match(panel, /浏览器明文存储，并非加密/)
})
