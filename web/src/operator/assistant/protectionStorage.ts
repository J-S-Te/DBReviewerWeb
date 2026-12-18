/** 平台任务的本机离页保护副本是浏览器明文存储，与旧版本机草稿键严格分隔。 */
export const PLATFORM_BACKUP_SEGMENT = '.platform-backup.'
export const PROTECTION_PLAINTEXT_NOTICE = '本机离页保护副本为浏览器明文存储，可能包含证明图等敏感原文；共用设备使用后请立即清除。'

export interface ProtectionStorage {
  readonly length: number
  key(index: number): string | null
  getItem(key: string): string | null
  setItem(key: string, value: string): void
  removeItem(key: string): void
}
export interface ProtectionClearResult { removed: string[]; failed: string[]; remaining: number }

export function protectionBackupKey(owner: string, taskId: string) {
  return owner ? owner + PLATFORM_BACKUP_SEGMENT + taskId : ''
}
export function protectionBackupPrefix(owner: string) { return owner ? owner + PLATFORM_BACKUP_SEGMENT : '' }

/**
 * 用途 仅枚举当前 owner 的 platform-backup.* 键；旧版本机草稿、资料库、其他账号和平台任务均不在范围内。
 * 参数 storage 为 localStorage 兼容存储，owner 为当前已认证账号与单位生成的存储身份。
 * 返回值 当前 owner 的备份键数组，键内容不在此处读取或展示。
 */
export function listProtectionBackupKeys(storage: ProtectionStorage, owner: string) {
  const prefix = protectionBackupPrefix(owner)
  if (!prefix) return []
  const keys: string[] = []
  try {
    for (let index = 0; index < storage.length; index++) {
      const key = storage.key(index)
      if (key && key.startsWith(prefix) && key.length > prefix.length) keys.push(key)
    }
  } catch { return [] }
  return keys.sort()
}
export function countProtectionBackups(storage: ProtectionStorage, owner: string) {
  return listProtectionBackupKeys(storage, owner).length
}
export function hasProtectionBackup(storage: ProtectionStorage, owner: string, taskId: string) {
  const key = protectionBackupKey(owner, taskId)
  if (!key) return false
  try { return storage.getItem(key) !== null } catch { return false }
}

/**
 * 用途 删除单个任务在当前 owner 下的明文保护副本；不触碰任何旧草稿或平台数据。
 * 参数 storage、owner、taskId 精确定位到 owner + '.platform-backup.' + taskId。
 * 返回值 是否确认该键已不存在；存储异常或仍有残留时返回假。
 */
export function removeProtectionBackup(storage: ProtectionStorage, owner: string, taskId: string) {
  const key = protectionBackupKey(owner, taskId)
  if (!key) return false
  try {
    storage.removeItem(key)
    return storage.getItem(key) === null
  } catch { return false }
}

/**
 * 用途 显式清除当前 owner 的全部平台离页保护副本，只认当前 owner 前缀，保留旧本机草稿及平台已确认任务。
 * 参数 storage 为 localStorage 兼容存储，owner 为当前账号与单位身份。
 * 返回值 成功移除键、失败残留键及仍存在的当前 owner 备份数；调用方据此更新界面与内存保护引用。
 */
export function clearOwnerProtectionBackups(storage: ProtectionStorage, owner: string): ProtectionClearResult {
  const prefix = protectionBackupPrefix(owner)
  const keys = listProtectionBackupKeys(storage, owner)
  const removed: string[] = []
  const failed: string[] = []
  for (const key of keys) {
    try {
      storage.removeItem(key)
      if (storage.getItem(key) === null) removed.push(key)
      else failed.push(key)
    } catch { failed.push(key) }
  }
  return { removed, failed, remaining: countProtectionBackups(storage, owner) }
}

/** 若刚删除的键正是内存 guard 所指向的当前备份，返回 null；其他键不受影响。 */
export function releaseProtectionReference(storage: ProtectionStorage, owner: string, taskId: string, current: string | null): string | null {
  const key = protectionBackupKey(owner, taskId)
  if (!key) return current
  try { return storage.getItem(key) === null ? null : current } catch { return current }
}

export interface ProtectionReleaseState {
  phase: string; taskId: number | string | null; activeTaskId: string | null; hasUnsavedChanges: boolean; changedElsewhere: boolean;
}
/** 仅在平台明确 confirmed saved、属于当前任务、无未保存修改且无并发本机改动时允许自动删除保护副本。 */
export function canReleaseConfirmedBackup(state: ProtectionReleaseState) {
  return state.phase === 'saved' && !!state.activeTaskId && state.taskId === state.activeTaskId &&
    !state.hasUnsavedChanges && !state.changedElsewhere
}
/** 提示文案只陈述清除结果与平台真实状态，不把清除动作或未同步内容说成平台已保存。 */
export function protectionClearMessage(removed: number, failed: number, hasUnsyncedPageChanges: boolean) {
  const parts: string[] = []
  if (removed > 0) parts.push('已清除当前账号在此浏览器的 ' + removed + ' 份平台明文离页保护副本。')
  else parts.push('当前账号在此浏览器没有可清除的平台离页保护副本。')
  if (failed > 0) parts.push('仍有 ' + failed + ' 份未能清除，请检查浏览器存储权限后重试。')
  parts.push(hasUnsyncedPageChanges
    ? '当前页面内容仍保留，但未保存到平台的修改现在只在内存中，离开可能丢失；清除不等于已保存，请尽快保存到平台。'
    : '平台已确认的任务和版本不受影响，当前页面保持可编辑；后续新的未保存编辑可能重新生成明文保护副本，平台确认保存且无未保存修改后会自动清理。')
  return parts.join('')
}
