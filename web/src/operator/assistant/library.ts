import { checkedWordDetails, layoutIDs, topologyID } from './wordDetails.ts'
import { checkFields, selectedFields } from './librarySelection.ts'
import { readBatch, saveBatch, type Batch } from './batch.ts'
import { draftKey, proofData, proofIDs, type Guide, type Values } from './fields.ts'

export const fileLimit = 32 * 1024 * 1024
const historyLimit = 20
const invalid = '草稿格式或版本不匹配，请选择本助手导出的完整备份'
const missing = '证明图、拓扑图或版式缺失或损坏，请从完整备份恢复'
const detailFiles = [topologyID, ...layoutIDs]
const assetFields = [...proofIDs, ...detailFiles]

interface ImageLink { slot: number; field: string; token: string }
interface LocalDraft { raw: string; images: ImageLink[] }
interface Version extends LocalDraft {
  id: string
  time: number
  owner: string
  label: string
}

/**
 * 用途 从工作台存储键解析已登录账号及绑定单位，拒绝空归属。
 * 参数 owner 为本次会话生成的草稿键。
 * 返回值 账号和单位标识，归属无效时抛错。
 */
export function identity(owner: string) {
  const pair = parseJSON(owner.slice(owner.indexOf('[')))
  if (!Array.isArray(pair) || pair.length !== 2 ||
      !pair.every(id => typeof id === 'string' && id.trim()) ||
      draftKey(pair[0], pair[1]) !== owner) throw new Error('请先登录已绑定单位的运营者账号')
  return { account: pair[0] as string, subject: pair[1] as string }
}

/**
 * 用途 隔离本机版本和资料记录，避免旧版草稿键与辅助键冲突。
 * 参数 owner 为当前账号和单位的草稿键，part 为记录用途。
 * 返回值 已确认归属的本机存储键。
 */
function libraryKey(owner: string, part: string) {
  identity(owner)
  return owner + '.' + part
}

/**
 * 用途 生成本机版本、资料和证明图的独立编号，支持内网 HTTP。
 * 参数 无。
 * 返回值 由浏览器随机源生成的十六进制标识。
 */
function localID() {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return Array.from(bytes, value => value.toString(16).padStart(2, '0')).join('')
}

/**
 * 用途 限制文件大小及危险键，避免异常包含材料原文。
 * 参数 raw 为待解析的文件、本机记录或页内容。
 * 返回值 解析后的数据，消费方再校验业务结构。
 */
function parseJSON(raw: string) {
  if (typeof raw !== 'string' || raw.length > fileLimit) throw new Error(invalid)
  try {
    return JSON.parse(raw, (key, value) => {
      if (key === '__proto__' || key === 'prototype' || key === 'constructor') throw new Error()
      return value
    })
  } catch {
    throw new Error(invalid)
  }
}

/**
 * 用途 让调用方明确知道存储失败，保留旧内容。
 * 参数 key 为已限定归属的记录键，raw 为待持久化内容。
 * 返回值 无，容量不足或浏览器禁止保存时抛错。
 */
function storeLocal(key: string, raw: string) {
  try {
    localStorage.setItem(key, raw)
  } catch {
    throw new Error('浏览器存储空间不足或不可用，请先下载备份并清理不再需要的版本')
  }
}

/**
 * 用途 校验图片引用，禁止跨账号读取或将证明、拓扑图和版式写入文字字段。
 * 参数 images 为草稿独立存储的图片索引。
 * 返回值 是否全部为本机支持的引用。
 */
function validImages(images: ImageLink[]) {
  return Array.isArray(images) && images.every(link => link &&
    Number.isInteger(link.slot) && link.slot >= 0 && assetFields.includes(link.field) &&
    typeof link.token === 'string' && /^[a-f0-9]{32}$/.test(link.token))
}

/**
 * 用途 兼容原版单对象和多对象本机草稿。
 * 参数 owner 为当前单位下的草稿键。
 * 返回值 草稿正文与独立证明索引。
 */
function currentDraft(owner: string): LocalDraft {
  identity(owner)
  const raw = localStorage.getItem(owner) ?? '{}'
  return unpack(raw)
}

/**
 * 用途 区分旧版裸草稿和带独立图片索引的记录。
 * 参数 raw 为同一时刻读取的原记录。
 * 返回值 正文及已核实的图片索引，异常数据抛错。
 */
function unpack(raw: string): LocalDraft {
  const saved = parseJSON(raw)
  if (saved?._local === undefined) return { raw, images: [] }
  if (saved._local !== 1 || typeof saved.raw !== 'string' || !validImages(saved.images)) throw new Error(invalid)
  return saved
}

/**
 * 用途 只读留存损坏草稿的原始记录及可确认归属的图片，不能作为正常备份导入。
 * 参数 owner 为当前账号与单位的草稿键。
 * 返回值 独立救援文件内容，浏览器未留存原文时抛错。
 */
export function rescue(owner: string) {
  const prefix = libraryKey(owner, 'image.')
  const raw = localStorage.getItem(owner)
  if (raw === null) throw new Error('当前账号和单位没有可读取的原始记录')
  let links: ImageLink[] = []
  let indexDamaged = false
  try {
    links = unpack(raw).images
  } catch {
    // 原文损坏时不能信任任何图片地址，仍保留逐字原文供人工排查。
    indexDamaged = true
  }
  const tokens = new Set(links.map(link => link.token))
  const images = Array.from(tokens, token => ({ token, data: localStorage.getItem(prefix + token) }))
  return JSON.stringify({ format: 'filing-rescue-v1', owner, raw, indexDamaged, images })
}

/**
 * 用途 读取所属账号的版本列表，异常记录禁止覆盖。
 * 参数 owner 为账号与单位的草稿键。
 * 返回值 最新在前的版本。
 */
export function versions(owner: string): Version[] {
  const items = parseJSON(localStorage.getItem(libraryKey(owner, 'versions')) ?? '[]')
  if (!Array.isArray(items) || !items.every(item => item?.owner === owner &&
      typeof item.raw === 'string' && typeof item.label === 'string' &&
      typeof item.id === 'string' && Number.isFinite(item.time) && validImages(item.images))) {
    throw new Error('本机版本记录损坏，请先备份当前材料')
  }
  return items
}

/**
 * 用途 对比完整内容复用证明、拓扑图与原件版式，新图片写入后再提交草稿索引，失败时回收新增图片。
 * 参数 owner 为账号与单位的草稿键，batch 为所有对象，known 为现有图片引用，
 *      commit 为同步写入本次正文及索引的操作。
 * 返回值 无，任一步失败时保留已有记录并抛错。
 */
function saveWithImages(
  owner: string, batch: Batch, known: ImageLink[], commit: (draft: LocalDraft) => void,
) {
  const prefix = libraryKey(owner, 'image.')
  const images: ImageLink[] = []
  const created: string[] = []
  const seen = new Map<string, string>()
  try {
    const objects = batch.objects.map((obj, slot) => {
      const values = { ...obj.values }
      const wordDetails = { ...obj.wordDetails }
      for (const field of assetFields) {
        const container = detailFiles.includes(field) ? wordDetails : values
        const value = container[field]
        if (!value || (proofIDs.includes(field) && !proofData.test(value))) continue
        let token = seen.get(value) ?? known.find(link =>
          localStorage.getItem(prefix + link.token) === value)?.token
        if (!token) {
          token = localID()
          storeLocal(prefix + token, value)
          created.push(prefix + token)
        }
        seen.set(value, token)
        images.push({ slot, field, token })
        delete container[field]
      }
      return { ...obj, values, wordDetails }
    })
    commit({ raw: saveBatch({ ...batch, objects }), images })
  } catch (error) {
    for (const key of created) localStorage.removeItem(key)
    throw error
  }
}

/**
 * 用途 仅在最后一份引用移除后回收本账号的图片。
 * 参数 owner 为账号与单位的草稿键，removed 为本次淘汰或删除的记录。
 * 返回值 无。
 */
function release(owner: string, removed: ImageLink[]) {
  if (!removed.length) return
  const used = new Set([currentDraft(owner), ...versions(owner)]
    .flatMap(item => item.images.map(link => link.token)))
  for (const { token } of removed) {
    if (!used.has(token)) localStorage.removeItem(libraryKey(owner, 'image.' + token))
  }
}

/**
 * 用途 写入当前批次，不修改历史版本，无附加内容的纯文字草稿保持原格式。
 * 参数 owner 为本次账号和单位的存储键，batch 为在编批次。
 * 返回值 无，存储异常时抛错。
 */
export function writeLocalDraft(owner: string, batch: Batch): void {
  const previous = currentDraft(owner)
  const hasImage = batch.objects.some(obj => detailFiles.some(id => obj.wordDetails?.[id]) ||
    proofIDs.some(id => !!obj.values[id]))
  const known = hasImage || previous.images.length
    ? previous.images.concat(versions(owner).flatMap(item => item.images)) : []
  const retained = new Set<string>()
  saveWithImages(owner, batch, known, draft => {
    const raw = draft.images.length ? JSON.stringify({ _local: 1, ...draft }) : draft.raw
    storeLocal(owner, raw)
    for (const link of draft.images) retained.add(link.token)
  })
  release(owner, previous.images.filter(link => !retained.has(link.token)))
}

/**
 * 用途 重组文字、张次、历史风险标记、证明、拓扑图及版式，避免悄悄丢图。
 * 参数 owner 为账号和单位存储键，draft 为本机草稿索引，guides 为本版可填写字段。
 * 返回值 完整批次，图片损坏或不适用时抛错。
 */
function assemble(owner: string, draft: LocalDraft, guides: Guide[]): Batch {
  const batch = readBatch(draft.raw, guides)
  for (const { slot, field, token } of draft.images) {
    const obj = batch.objects[slot]
    const image = localStorage.getItem(libraryKey(owner, 'image.' + token))
    if (!obj || !image) throw new Error(missing)
    if (detailFiles.includes(field)) {
      if (obj.wordDetails?.[field]) throw new Error(missing)
      obj.wordDetails = checkedWordDetails({ ...obj.wordDetails, [field]: image })
    } else {
      if (!proofData.test(image) || !guides.some(g => g.fieldId === field) ||
          Object.hasOwn(obj.values, field)) throw new Error(missing)
      obj.values[field] = image
    }
  }
  return batch
}

/**
 * 用途 加载当前账号已保存的批次，兼容旧版内嵌图片。
 * 参数 owner 为账号和单位的存储键，guides 为最新字段目录。
 * 返回值 可继续填写的批次。
 */
export function readLocalDraft(owner: string, guides: Guide[]): Batch {
  return assemble(owner, currentDraft(owner), guides)
}

/**
 * 用途 清空当前草稿，保留明确保存的版本与资料。损坏的正文也允许用户确认后清空。
 * 参数 owner 为账号和单位的存储键。
 * 返回值 无。
 */
export function clearLocalDraft(owner: string): void {
  identity(owner)
  let images: ImageLink[] = []
  try {
    images = currentDraft(owner).images
  } catch {
    // 无法辨别损坏索引中的图片归属，保留图片以免破坏可恢复的历史版本。
  }
  localStorage.removeItem(owner)
  release(owner, images)
}

/**
 * 用途 在明确保存或关键编辑前冻结整个批次，最多保留最近二十个版本。
 * 参数 owner 为账号与单位的草稿键，batch 为在编批次，label 为保存原因或版本名。
 * 返回值 无，容量不足时抛错供调用方阻止覆盖。
 */
export function checkpoint(owner: string, batch: Batch, label: string): void {
  const key = libraryKey(owner, 'versions')
  const list = versions(owner)
  const known = currentDraft(owner).images.concat(list.flatMap(item => item.images))
  saveWithImages(owner, batch, known, draft => {
    const entry = { ...draft, owner, id: localID(), time: Date.now(), label: label.trim().slice(0, 80) }
    storeLocal(key, JSON.stringify([entry, ...list].slice(0, historyLimit)))
  })
  release(owner, list.slice(historyLimit - 1).flatMap(item => item.images))
}

/**
 * 用途 从当前账号仍然存在的版本获取完整草稿。
 * 参数 owner 为账号与单位草稿键，entry 为用户选择的记录，guides 为本版字段。
 * 返回值 独立批次，版本已失效时抛错。
 */
export function openVersion(owner: string, entry: Version, guides: Guide[]) {
  const saved = versions(owner).find(item => item.id === entry.id && entry.owner === owner)
  if (!saved) throw new Error('版本已移除或不属于当前账号和单位')
  return assemble(owner, saved, guides)
}

/**
 * 用途 删除用户指定的历史版本并回收独占图片。
 * 参数 owner 为账号与单位草稿键，entry 为已确认删除的版本。
 * 返回值 无。
 */
export function removeVersion(owner: string, entry: Version) {
  const list = versions(owner)
  const saved = list.find(item => item.id === entry.id && entry.owner === owner)
  if (!saved) throw new Error('此版本已失效')
  storeLocal(libraryKey(owner, 'versions'), JSON.stringify(list.filter(item => item !== saved)))
  release(owner, saved.images)
}

/**
 * 用途 下载前生成包含证明和未解决风险的跨设备完整备份。
 * 参数 owner 为账号与单位草稿键，batch 为要备份的批次。
 * 返回值 可独立还原的文件内容，过大时抛错。
 */
export function backup(owner: string, batch: Batch) {
  identity(owner)
  if (batch.objects.length > 500 || batch.objects.some(item => item.sheets.length > 100)) {
    throw new Error('备份限 500 个对象，每个对象限 100 张表六，请拆分批次')
  }
  const raw = JSON.stringify({ format: 'filing-backup-v1', owner, raw: saveBatch(batch) })
  if (new Blob([raw]).size > fileLimit) throw new Error('整批备份超过 32 MiB，请拆分批次')
  return raw
}

/**
 * 用途 规范化页内字段顺序，识别会被旧版容错解码静默丢弃的异常内容。
 * 参数 raw 为一张表的序列化内容。
 * 返回值 排序后的字段和值列表。
 */
function orderedPage(raw: string) {
  const page = parseJSON(raw)
  if (!page || typeof page !== 'object' || Array.isArray(page)) throw new Error(invalid)
  return Object.keys(page).sort().map(key => {
    const value = page[key]
    if (key === '_riskScope') {
      // 核对顺序不等于指引顺序。逐项比较依赖范围，忽略各风险的写入顺序。
      const scopes = parseJSON(value)
      if (!scopes || typeof scopes !== 'object' || Array.isArray(scopes)) throw new Error(invalid)
      return [key, Object.keys(scopes).sort().map(id => [id, scopes[id]])]
    }
    if (key === '_pendingChecks' || key === '_recheckFields') {
      if (!Array.isArray(value) || value.some(item => typeof item !== 'string')) throw new Error(invalid)
      return [key, value.sort()]
    }
    if (typeof value !== 'string') throw new Error(invalid)
    return [key, value]
  })
}

/**
 * 用途 对照标准序列化结果检查批次的结构、字段归属、附加项和风险标记。
 * 参数 raw 为备份内的批次正文。
 * 返回值 可比较的批次，结构错误或超限时拒绝加载。
 */
function orderedBatch(raw: string) {
  const batch = parseJSON(raw)
  if (batch?._batch !== 1) return JSON.stringify(orderedPage(raw))
  if (Object.keys(batch).length !== 4 || !Array.isArray(batch.objects) ||
      batch.objects.length > 500) throw new Error(invalid)
  const objects = batch.objects.map((obj: {
    main: string; sheets: string[]; current: number; wordDetails?: Values
  }) => {
    const count = obj?.wordDetails === undefined ? 3 : 4
    if (!obj || Object.keys(obj).length !== count || !Array.isArray(obj.sheets) ||
        obj.sheets.length > 100) throw new Error(invalid)
    const details = obj.wordDetails === undefined ? null : orderedPage(JSON.stringify(obj.wordDetails))
    return [obj.current, orderedPage(obj.main), obj.sheets.map(orderedPage), details]
  })
  return JSON.stringify([batch.selected, orderedPage(batch.shared), objects])
}

/**
 * 用途 只允许相同账号和单位导入受支持的完整备份，防止错误文件覆盖草稿。
 * 参数 owner 为当前账号单位，raw 为文件文本，guides 为本版指引。
 * 返回值 尚未写入的独立批次。
 */
export function restoreBackup(owner: string, raw: string, guides: Guide[]) {
  identity(owner)
  const file = parseJSON(raw)
  if (file?.format !== 'filing-backup-v1' || Object.keys(file).length !== 3) throw new Error(invalid)
  if (file.owner !== owner) throw new Error('备份不属于当前账号和单位')
  try {
    const ordered = orderedBatch(file.raw)
    const batch = readBatch(file.raw, guides)
    if (ordered !== orderedBatch(saveBatch(batch))) throw new Error(invalid)
    return batch
  } catch {
    throw new Error(invalid)
  }
}

/**
 * 用途 为同单位指定经办人生成离线文件，文件内不包含其他材料或模型反馈。
 * 参数 owner 为发件账号单位，recipient 为收件账号编号，ids 为勾选项，
 *      values 为当前填写值，guides 为本版指引。
 * 返回值 由经办人自行安全传递的明文 JSON。
 */
export function prepareShare(
  owner: string, recipient: string, ids: string[], values: Values, guides: Guide[],
) {
  const { account, subject } = identity(owner)
  const to = recipient.trim()
  if (!to || to.length > 128 || to === account) throw new Error('请填写同单位另一账号的编号')
  return JSON.stringify({
    format: 'filing-share-v1', subject, sender: account, recipient: to,
    values: selectedFields(ids, values, guides),
  })
}

/**
 * 用途 检查离线文件归属及内容，文件标注的发件人仍需人工确认。
 * 参数 owner 为接收方账号单位，raw 为文件内容，guides 为指引。
 * 返回值 仅供对比的用户声明身份和文字，不会自动写入草稿。
 */
export function receiveShare(owner: string, raw: string, guides: Guide[]) {
  const { account, subject } = identity(owner)
  const entry = parseJSON(raw)
  if (entry?.format !== 'filing-share-v1' || Object.keys(entry).length !== 5 ||
      typeof entry.sender !== 'string' || !entry.sender.trim() || entry.sender.length > 128 ||
      entry.sender === account) throw new Error('请选择由同单位其他账号导出的分工包')
  if (entry.subject !== subject || entry.recipient !== account) throw new Error('单位或收件账号不符')
  checkFields(entry.values, guides)
  if (!Object.keys(entry.values).length) throw new Error('分工包未包含任何内容')
  return { sender: entry.sender as string, values: entry.values as Values }
}

export interface ReferenceInput {
  kind: 'company' | 'region'
  label: string
  version: string
  expires: string
  notes: string
  values: Values
}
export interface Reference extends ReferenceInput { id: string }
interface Shelf { owner: string; items: Reference[]; active: string }

/**
 * 用途 用本机日历判断到期状态，有效期包含截止日当天。
 * 参数 expires 为日期或空串，today 为本机当前时间。
 * 返回值 资料有效期状态，非法日期抛错。
 */
export function validity(expires: string, today = new Date()) {
  if (expires === '') return '未设期限'
  const date = new Date(expires + 'T00:00:00Z')
  if (typeof expires !== 'string' || !Number.isFinite(date.getTime()) ||
      date.toISOString().slice(0, 10) !== expires) throw new Error('请核对有效期日期')
  const start = Date.UTC(today.getFullYear(), today.getMonth(), today.getDate())
  const days = (date.getTime() - start) / 86400000
  if (days < 0) return '已过期'
  if (!days) return '今天到期'
  return days <= 30 ? '即将到期' : '有效'
}

/**
 * 用途 限制资料与模板只能存放文字、现有栏位及地区补充说明。
 * 参数 entry 为新建或读取的本机资料，guides 为当前栏位指引。
 * 返回值 无，格式或内容异常时抛错。
 */
function checkReference(entry: Reference, guides: Guide[]) {
  if (!entry || typeof entry.id !== 'string' || !entry.id ||
      !['company', 'region'].includes(entry.kind) ||
      typeof entry.label !== 'string' || !entry.label.trim() || entry.label.length > 80 ||
      typeof entry.version !== 'string' || !entry.version.trim() || entry.version.length > 40 ||
      typeof entry.notes !== 'string' || entry.notes.length > 4000) {
    throw new Error('请核对资料名称、版本和填写说明')
  }
  validity(entry.expires)
  checkFields(entry.values, guides)
  if (!entry.notes.trim() && !Object.keys(entry.values).length) {
    throw new Error('请填写资料说明、清单或勾选要复用的字段')
  }
}

/**
 * 用途 读取当前单位的企业资料和地区版本，不改变官方指引或模板。
 * 参数 owner 为账号单位，guides 为当前指引。
 * 返回值 本机资料及启用的地区版本。
 */
export function references(owner: string, guides: Guide[]): Shelf {
  const stored = localStorage.getItem(libraryKey(owner, 'references'))
  if (stored === null) return { owner, items: [], active: '' }
  const shelf = parseJSON(stored)
  if (shelf?.owner !== owner || !Array.isArray(shelf.items) || typeof shelf.active !== 'string') {
    throw new Error('本机资料格式不正确或归属不符')
  }
  for (const item of shelf.items) checkReference(item, guides)
  return shelf
}

/**
 * 用途 追加企业资料或新的地区模板版本，旧版本不可静默覆盖。
 * 参数 owner 为账号单位，input 为已选资料内容，guides 为本版指引。
 * 返回值 已成功保存的版本，重复版本或存储失败时抛错。
 */
export function addReference(owner: string, input: ReferenceInput, guides: Guide[]) {
  const shelf = references(owner, guides)
  const entry = { ...input, label: input.label.trim(), version: input.version.trim(), id: localID() }
  checkReference(entry, guides)
  if (shelf.items.some(item => item.kind === entry.kind && item.label === entry.label &&
      item.version === entry.version)) throw new Error('该版本已存在，请使用新的版本名')
  shelf.items.unshift(entry)
  storeLocal(libraryKey(owner, 'references'), JSON.stringify(shelf))
  return entry
}

/**
 * 用途 切换本机地区填写参考，过期模板不可启用。
 * 参数 owner 为账号单位，id 为目标版本编号或空串停用，guides 为指引。
 * 返回值 无，版本无效时抛错。
 */
export function activate(owner: string, id: string, guides: Guide[]) {
  const shelf = references(owner, guides)
  const target = shelf.items.find(item => item.kind === 'region' && item.id === id)
  if (id && (!target || validity(target.expires) === '已过期')) throw new Error('请选择有效的地区版本')
  shelf.active = id
  storeLocal(libraryKey(owner, 'references'), JSON.stringify(shelf))
}

/**
 * 用途 删除明确选中的本机资料，若正启用则同时停用。
 * 参数 owner 为账号单位，id 为记录编号，guides 为指引。
 * 返回值 无。
 */
export function removeReference(owner: string, id: string, guides: Guide[]) {
  const shelf = references(owner, guides)
  shelf.items = shelf.items.filter(item => item.id !== id)
  if (shelf.active === id) shelf.active = ''
  storeLocal(libraryKey(owner, 'references'), JSON.stringify(shelf))
}
