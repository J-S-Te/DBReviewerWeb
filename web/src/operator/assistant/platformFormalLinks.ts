import { ApiError, apiResponse, isAbort } from '../../lib/api.ts'
import { statuses, type Status } from '../../lib/domain.ts'
import { historyPage, type PortalFiling } from './portal.ts'

const TASKS = '/operator/filing-assistant/tasks'
const UUID = /^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/
const CONTROL = /\p{Cc}/u
export const FORMAL_LINK_NOTE_MAX_RUNES = 200
export const FORMAL_LINK_OBJECT_INDEX_MAX = 1_000_000
export type FormalLinkStatus = Status
export interface TaskFormalLink {
  linkId: string; taskId: string; objectIndex: number; filingId: string; systemName: string; organizationName: string; status: FormalLinkStatus; note: string; createdBy: string; createdAt: string;
}
export interface FormalLinkPage { items: TaskFormalLink[] }
export interface FormalLinkBindInput { objectIndex: number; filingId: string; note?: string }
export interface FormalLinkBindResult { link: TaskFormalLink; created: boolean }
export interface FormalLinkExpected { taskId: string; objectIndex?: number; filingId?: string }
export class FormalLinkContractError extends Error { constructor(message: string) { super(message); this.name = 'FormalLinkContractError' } }
function bad(label: string): never { throw new FormalLinkContractError('正式办件关联响应不合约：' + label + '；未采用该响应。') }
function isRecord(value: unknown): value is Record<string, unknown> { return value !== null && typeof value === 'object' && !Array.isArray(value) }
const REQUIRED_LINK_KEYS = ['linkId', 'taskId', 'objectIndex', 'filingId', 'systemName', 'organizationName', 'status', 'note', 'createdBy', 'createdAt'] as const
/** 校验用户注记：仅字符串，最多200 Unicode字符（按码点，不按UTF-8字节），不允许Unicode控制字符；空串合法。 */
export function validateFormalLinkNote(note: unknown): string {
  if (typeof note !== 'string') throw new FormalLinkContractError('正式办件关联注记必须为字符串，未发送请求。')
  if ([...note].length > FORMAL_LINK_NOTE_MAX_RUNES) throw new FormalLinkContractError('正式办件关联注记最多 200 个 Unicode 字符（当前 ' + [...note].length + '），未发送请求。')
  if (CONTROL.test(note)) throw new FormalLinkContractError('正式办件关联注记不能包含控制字符（如换行、制表或不可见控制符），未发送请求。')
  return note
}
function normalizedObjectIndex(value: unknown, label: string) { if (typeof value !== 'number' || !Number.isInteger(value) || value < 0 || value > FORMAL_LINK_OBJECT_INDEX_MAX) throw new FormalLinkContractError(label + '必须为 0 到 1000000 的整数，未发送请求。'); return value }
/** 绑定入参严格只允许 objectIndex/filingId/note?：不携带单位名、owner、修订、状态或正式流程字段。 */
export function normalizeFormalLinkBindInput(input: unknown): FormalLinkBindInput {
  if (!isRecord(input)) throw new FormalLinkContractError('正式办件关联绑定参数必须为对象，未发送请求。')
  for (const key of Object.keys(input)) if (!['objectIndex', 'filingId', 'note'].includes(key)) throw new FormalLinkContractError('正式办件关联绑定仅接受 objectIndex、filingId 与可选 note，拒绝字段 ' + key + '，未发送请求。')
  const objectIndex = normalizedObjectIndex(input.objectIndex, 'objectIndex '); if (typeof input.filingId !== 'string' || !UUID.test(input.filingId)) throw new FormalLinkContractError('filingId 必须为合法 UUID，未发送请求。')
  const normalized: FormalLinkBindInput = { objectIndex, filingId: input.filingId.toLowerCase() }
  if (input.note !== undefined) normalized.note = validateFormalLinkNote(input.note)
  return normalized
}
/**
 * 用途 严格解码一条公开关联：exact 10字段、UUID、对象序号、当前正式公开元数据、注记/创建时间；不接受任何正文、审核、附件、提交轮次或流程内部字段。
 * 参数 raw 平台响应，expected 绑定当前任务/对象/filing；任何未知/缺失/矛盾字段整体拒绝。返回值规范化公开投影。
 */
export function validateTaskFormalLink(raw: unknown, expected: FormalLinkExpected): TaskFormalLink {
  if (!isRecord(raw)) bad('关联记录不是对象'); for (const key of REQUIRED_LINK_KEYS) if (!(key in raw)) bad('缺少字段 ' + key); for (const key of Object.keys(raw)) if (!(REQUIRED_LINK_KEYS as readonly string[]).includes(key)) bad('未知字段 ' + key)
  for (const key of ['linkId', 'taskId', 'filingId', 'createdBy'] as const) if (typeof raw[key] !== 'string' || !UUID.test(raw[key])) bad(key + ' 必须为合法 UUID')
  const linkId = (raw.linkId as string).toLowerCase(), taskId = (raw.taskId as string).toLowerCase(), filingId = (raw.filingId as string).toLowerCase(), createdBy = (raw.createdBy as string).toLowerCase()
  if (taskId !== expected.taskId.toLowerCase()) throw new FormalLinkContractError('正式办件关联属于其他任务，未采用。')
  const objectIndex = normalizedObjectIndex(raw.objectIndex, '响应 objectIndex '); if (expected.objectIndex !== undefined && objectIndex !== expected.objectIndex) throw new FormalLinkContractError('正式办件关联对象序号与请求不一致，未采用。')
  if (expected.filingId !== undefined && filingId !== expected.filingId.toLowerCase()) throw new FormalLinkContractError('正式办件关联 filingId 与请求不一致，未采用。')
  if (typeof raw.systemName !== 'string' || !raw.systemName.trim()) bad('systemName 必须为非空公开系统名'); if (typeof raw.organizationName !== 'string' || !raw.organizationName.trim()) bad('organizationName 必须为非空公开单位名')
  if (typeof raw.status !== 'string' || !Object.hasOwn(statuses, raw.status)) bad('未知正式办件公开状态'); if (typeof raw.note !== 'string') bad('note 必须为字符串')
  let note: string; try { note = validateFormalLinkNote(raw.note) } catch { bad('note 超过200 Unicode字符或含控制字符') }
  if (typeof raw.createdAt !== 'string' || !raw.createdAt.trim() || !Number.isFinite(Date.parse(raw.createdAt))) bad('createdAt 不是有效时间')
  return { linkId, taskId, objectIndex, filingId, systemName: raw.systemName, organizationName: raw.organizationName, status: raw.status as FormalLinkStatus, note, createdBy, createdAt: raw.createdAt }
}
export function validateFormalLinkPage(raw: unknown, taskId: string): FormalLinkPage {
  if (!isRecord(raw)) bad('关联列表不是对象'); const keys = Object.keys(raw); if (keys.length !== 1 || keys[0] !== 'items' || !Array.isArray(raw.items)) bad('关联列表必须仅含 items 数组')
  const items = raw.items.map(item => validateTaskFormalLink(item, { taskId })), ids = new Set<string>(); let previousIndex = -1
  for (const item of items) { if (ids.has(item.linkId)) bad('关联列表含重复 linkId'); if (item.objectIndex <= previousIndex) bad('关联列表未按 objectIndex 严格递增或同一对象出现多条当前关联'); ids.add(item.linkId); previousIndex = item.objectIndex }
  return { items }
}
function linkPath(taskId: string) { if (!taskId || !taskId.trim() || CONTROL.test(taskId)) throw new FormalLinkContractError('当前平台任务编号无效，未请求正式办件关联。'); return TASKS + '/' + encodeURIComponent(taskId) + '/formal-links' }
async function readJson(response: Response, expectedStatus: number): Promise<unknown> { if (response.status !== expectedStatus) throw new FormalLinkContractError('正式办件关联响应 HTTP 状态不是 ' + expectedStatus + '；未采用该响应。'); try { return await response.json() } catch { bad('响应体不是有效 JSON') } }
/** 只读获取当前任务正式办件关联列表；GET 无 query/body，归档任务也可读取。 */
export async function listTaskFormalLinks(taskId: string, signal?: AbortSignal): Promise<FormalLinkPage> {
  const response = await apiResponse(linkPath(taskId), { method: 'GET', apiRoot: '/api', signal }); return validateFormalLinkPage(await readJson(response, 200), taskId)
}
/**
 * 用途 首次显式绑定或幂等重试同对象+filing：POST only body字段；仅201+created=true为新写入，200+created=false为原链接幂等返回（不改note/时间）。
 * 参数 taskId 平台任务，input objectIndex/filingId/note?；signal取消。返回值规范化link与是否新建；失败抛ApiError/FormalLinkContractError，不自动重试。
 */
export async function createTaskFormalLink(taskId: string, input: FormalLinkBindInput, signal?: AbortSignal): Promise<FormalLinkBindResult> {
  const normalized = normalizeFormalLinkBindInput(input), response = await apiResponse(linkPath(taskId), { method: 'POST', apiRoot: '/api', body: normalized, signal }), flag = response.headers.get('X-Filing-Link-Created')
  if (response.status === 201) { if (flag !== 'true') throw new FormalLinkContractError('新建关联 201 必须带 X-Filing-Link-Created:true，未确认本次写入；不自动重试，请只读刷新列表核对。') }
  else if (response.status === 200) { if (flag !== 'false') throw new FormalLinkContractError('幂等复用 200 必须带 X-Filing-Link-Created:false，未确认本次结果；不自动重试，请只读刷新列表核对。') }
  else throw new FormalLinkContractError('正式办件关联写响应状态不是 201 或 200，未确认本次结果；不自动重试，请只读刷新列表核对。')
  const link = validateTaskFormalLink(await readJson(response, response.status), { taskId, objectIndex: normalized.objectIndex, filingId: normalized.filingId }); return { link, created: response.status === 201 }
}
export interface FormalLinkFailure { kind: 'link_exists' | 'task_archived' | 'not_found' | 'invalid' | 'auth' | 'permission' | 'storage' | 'uncertain' | 'failed'; message: string }
const DISCLAIMER = '本平台仅记录任务对象与既有正式办件的关联；不提交、不改变正式办件状态或审核、不代表本次草稿是已提交件。提交轮次、附件版本、结构化补正、原办件重提请进入正式办理页。'
export function formalLinkDisclaimer() { return DISCLAIMER }
/** 区分列表读取错误：只读失败清空列表、不显示旧任务/其他单位内容，不触发任何写。 */
export function formalLinkListError(error: unknown): string {
  if (error instanceof FormalLinkContractError) return error.message + ' 已清空不可信的旧关联列表，不把旧/部分数据当作当前关联；未执行任何写操作。'
  if (error instanceof ApiError) {
    if (error.code === 'authentication_required' || error.status === 401) return '登录状态已失效，未加载正式办件关联；请重新登录后手动重试。'
    if (error.code === 'permission_denied' || error.status === 403) return '当前账号无权查看此任务的正式办件关联；未显示任何关联，也未执行写操作。'
    if (error.code === 'not_found' || error.status === 404) return '任务不存在、已失效或不属于当前账号单位，未加载正式办件关联；平台不泄露其他归属记录。'
    if (error.code === 'invalid_input' || error.status === 400) return '平台拒绝了正式办件关联列表请求参数，未加载列表；本页只读 GET 不带 query，不会自动重试或修改任务。'
    if (error.code === 'storage_unavailable' || error.status === 503) return '平台存储暂不可用，未加载正式办件关联；旧列表已清空，不当作没有关联，请稍后手动重试。'
    return '加载正式办件关联失败：' + (error.message || '平台拒绝了请求') + '。未保留旧结果冒充当前任务，可手动重试只读列表。'
  }
  if (error instanceof TypeError || error instanceof SyntaxError) return '无法连接平台或关联列表响应中断，未加载当前任务的正式办件关联；旧列表已清空，不当作没有关联；可手动重试只读 GET。'
  return '加载正式办件关联失败：' + (error instanceof Error && error.message ? error.message : '未知错误') + '。未执行任何写操作。'
}
/** POST 错误映射：只有201明确新建、200明确幂等；任何异常不伪报绑定成功，不自动重试写，不提供替换/解除。 */
export function formalLinkBindError(error: unknown): FormalLinkFailure {
  if (error instanceof FormalLinkContractError) return { kind: 'uncertain', message: error.message + ' 本次结果未确认，不会自动重试写入；请先只读刷新关联列表核对，避免重复假设成功。' }
  if (error instanceof ApiError) {
    if (error.code === 'link_exists') return { kind: 'link_exists', message: '该任务对象已关联另一正式办件，平台以 link_exists 拒绝静默覆盖。未替换、未解除原关联，也未写入新关联；一个对象仅保留一条当前关联，本页不提供替换或解除，请核对现有链接或选择未关联对象。' }
    if (error.code === 'task_archived') return { kind: 'task_archived', message: '任务已归档只读，平台以 task_archived 拒绝新建关联；本次未写入。历史关联仍可查看；本页不会尝试替换、解除或自动重试。' }
    if (error.code === 'not_found' || error.status === 404) return { kind: 'not_found', message: '任务或所选正式办件不存在、属于其他账号/单位、不是 filing 办件，或办件单位名与可信会话单位不完全一致；平台统一返回404，未建立关联且不泄露其他归属信息。请刷新当前单位正式件列表后重新选择。' }
    if (error.code === 'invalid_input' || error.status === 400) return { kind: 'invalid', message: '平台拒绝绑定参数：对象序号可能不属于当前任务已保存对象，或 filingId/注记不合法（注记最多200字符且不含控制字符）；本次未写入。请重新选择对象并核对注记。' }
    if (error.code === 'authentication_required' || error.status === 401) return { kind: 'auth', message: '登录状态已失效，未建立正式办件关联；请重新登录后手动操作。' }
    if (error.code === 'permission_denied' || error.status === 403) return { kind: 'permission', message: '当前账号不是运营者、无权绑定或可信会话缺少单位名称；未建立关联，请使用正确的同单位运营者会话。' }
    if (error.code === 'storage_unavailable' || error.status === 503) return { kind: 'storage', message: '平台存储暂不可用，未确认建立关联；不会自动重试写入，请稍后手动重试并先刷新列表核对是否已存在。' }
    if (error.status === 429 || error.status >= 500) return { kind: 'uncertain', message: '平台暂时无法完成绑定（HTTP ' + error.status + '），写入结果未确认；不会自动重试，请先只读刷新关联列表核对，不把未确认当作已关联。' }
    return { kind: 'failed', message: '绑定正式办件关联未完成：' + (error.message || '平台拒绝了请求') + '。未确认写入成功，不会自动重试或替换已有链接。' }
  }
  if (error instanceof TypeError || error instanceof SyntaxError) return { kind: 'uncertain', message: '网络中断或响应读取失败，无法确认平台是否已记录本次关联；不会自动重试写入，不伪报成功或替换。请先只读刷新关联列表核对；若同一对象已用同一 filing 记录，手动重复提交由平台幂等返回原链接且不改注记。' }
  return { kind: 'uncertain', message: '绑定请求出现未知异常，写入结果未确认；不会自动重试或替换已有链接，请只读刷新列表核对。' }
}
/** 正式件选项加载错误：仅同单位只读列表，失败不展示旧单位选项、不能提交绑定。 */
export function formalFilingsLoadError(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === 'authentication_required' || error.status === 401) return '登录状态已失效，无法加载当前单位的正式办件列表；未显示其他单位选项，也未建立关联。请重新登录后重试。'
    if (error.code === 'permission_denied' || error.status === 403) return '当前账号无权查看本单位正式办件列表；不能选择正式办件或建立关联，未显示任何跨单位记录。'
    if (error.code === 'storage_unavailable' || error.status === 503) return '平台存储暂不可用，无法加载当前单位正式办件列表；未建立关联，可稍后手动重试。'
  }
  if (error instanceof TypeError || error instanceof SyntaxError) return '无法连接平台加载当前单位正式办件列表，未显示任何跨单位选项；未建立关联，可手动重试。'
  return '加载同单位正式办件列表失败：' + (error instanceof Error && error.message ? error.message : '未知错误') + '；不会显示外单位候选，也不能提交绑定。'
}
export interface FormalLinkObjectOption { index: number; name: string; current?: boolean }
export interface PlatformFormalLinksState {
  links: TaskFormalLink[]; linksLoading: boolean; linksLoaded: boolean; linksError: string;
  filings: PortalFiling[]; filingsLoading: boolean; filingsLoadingMore: boolean; filingsLoaded: boolean; filingsNextCursor?: string; filingsError: string;
  binding: boolean; bindError: string; bindErrorKind?: FormalLinkFailure['kind']; bindMessage: string; lastCreated?: boolean; lastBoundLinkId?: string;
}
export function initialFormalLinksState(): PlatformFormalLinksState { return { links: [], linksLoading: false, linksLoaded: false, linksError: '', filings: [], filingsLoading: false, filingsLoadingMore: false, filingsLoaded: false, filingsError: '', binding: false, bindError: '', bindMessage: '' } }
export interface PlatformFormalLinksOptions {
  taskId: () => string | null; taskArchived: () => boolean; unit: () => string; objectCount?: () => number; onState?: (state: PlatformFormalLinksState) => void;
  listLinks?: typeof listTaskFormalLinks; bindLink?: typeof createTaskFormalLink; loadFilings?: typeof historyPage;
}
/**
 * 用途 管理正式办件关联面板：任务只读列表、当前单位正式 filing 选项、显式对象+filing POST、成功后刷新；不自动提交/保存/模型/审核。
 * 参数 options 提供当前任务、归档只读状态、可信会话单位（portalScope）、对象数量与可替换端点。返回值控制器；所有写仅用户显式调用 bindLink。
 */
export class PlatformFormalLinksController {
  private state: PlatformFormalLinksState = initialFormalLinksState()
  private readonly options: PlatformFormalLinksOptions; private readonly listApi: typeof listTaskFormalLinks; private readonly bindApi: typeof createTaskFormalLink; private readonly filingsApi: typeof historyPage
  private linksController?: AbortController; private filingsController?: AbortController; private bindController?: AbortController; private generation = 0; private disposed = false
  constructor(options: PlatformFormalLinksOptions) { this.options = options; this.listApi = options.listLinks ?? listTaskFormalLinks; this.bindApi = options.bindLink ?? createTaskFormalLink; this.filingsApi = options.loadFilings ?? historyPage; this.emit() }
  private emit() { this.options.onState?.({ ...this.state, links: this.state.links.map(link => ({ ...link })), filings: this.state.filings.map(filing => ({ ...filing })) }) }
  private update(next: Partial<PlatformFormalLinksState>) { this.state = { ...this.state, ...next }; this.emit() }
  snapshot() { return this.state }
  private stopReads() { this.linksController?.abort(); this.filingsController?.abort(); this.linksController = undefined; this.filingsController = undefined }
  /** 任务/归档只读/单位上下文切换：停止旧读取、丢弃迟到回执并清空旧任务内容；在途写只停止本页等待，不表示服务器未处理。 */
  attachTask() { this.generation++; this.stopReads(); this.bindController?.abort(); this.bindController = undefined; this.state = initialFormalLinksState(); this.emit() }
  /** 只读加载当前任务关联；失败清空列表，归档任务也可读取。 */
  async loadLinks(): Promise<boolean> {
    if (this.disposed) return false; const taskId = this.options.taskId()?.trim() || '', generation = this.generation; this.linksController?.abort()
    if (!taskId) { this.linksController = undefined; this.update({ links: [], linksLoading: false, linksLoaded: false, linksError: '' }); return false }
    const controller = new AbortController(); this.linksController = controller; this.update({ links: [], linksLoading: true, linksLoaded: false, linksError: '', bindError: '', bindMessage: '' })
    try { const page = await this.listApi(taskId, controller.signal); if (this.disposed || controller.signal.aborted || generation !== this.generation || this.linksController !== controller) return false; this.update({ links: page.items, linksLoading: false, linksLoaded: true, linksError: '' }); return true }
    catch (error) { if (this.disposed || controller.signal.aborted || generation !== this.generation || this.linksController !== controller || isAbort(error)) return false; this.update({ links: [], linksLoading: false, linksLoaded: false, linksError: formalLinkListError(error) }); return false }
    finally { if (this.linksController === controller) this.linksController = undefined }
  }
  /** 只读加载当前可信会话单位的正式办件候选；unit 必须来自 portalScope，仅用于列表 platform organization 筛选而不是客户端归属授权。 */
  async loadFilings(cursor?: string): Promise<boolean> {
    if (this.disposed) return false; const taskId = this.options.taskId()?.trim() || '', unit = this.options.unit(), generation = this.generation
    if (!taskId) return false
    if (this.options.taskArchived()) { this.filingsController?.abort(); this.filingsController = undefined; this.update({ filings: [], filingsLoading: false, filingsLoadingMore: false, filingsLoaded: false, filingsNextCursor: undefined, filingsError: '' }); return false }
    if (!unit.trim()) { this.filingsController?.abort(); this.filingsController = undefined; this.update({ filings: [], filingsLoading: false, filingsLoadingMore: false, filingsLoaded: false, filingsNextCursor: undefined, filingsError: '当前会话无法确认运营者本人单位的正式办件范围（需正确运营者会话、单位与页面权限）；未显示任何候选，未加载外单位记录，也不能选择绑定。' }); return false }
    if (cursor !== undefined && (this.state.filingsLoading || this.state.filingsLoadingMore || !this.state.filingsNextCursor)) return false
    const more = cursor !== undefined; this.filingsController?.abort(); const controller = new AbortController(); this.filingsController = controller
    this.update(more ? { filingsLoadingMore: true, filingsError: '' } : { filings: [], filingsLoading: true, filingsLoaded: false, filingsNextCursor: undefined, filingsError: '', bindError: '', bindMessage: '' })
    try {
      const page = await this.filingsApi(unit, controller.signal, cursor); if (this.disposed || controller.signal.aborted || generation !== this.generation || this.filingsController !== controller || this.options.unit() !== unit) return false
      const incoming = page.items.filter(item => item.organizationName === unit)
      const seen = new Set(this.state.filings.map(item => item.id)), merged = more ? [...this.state.filings, ...incoming.filter(item => { if (seen.has(item.id)) return false; seen.add(item.id); return true })] : incoming
      this.update({ filings: merged, filingsLoading: false, filingsLoadingMore: false, filingsLoaded: true, filingsNextCursor: page.nextCursor, filingsError: '' }); return true
    } catch (error) { if (this.disposed || controller.signal.aborted || generation !== this.generation || this.filingsController !== controller || isAbort(error)) return false; this.update(more ? { filingsLoadingMore: false, filingsError: formalFilingsLoadError(error) } : { filings: [], filingsLoading: false, filingsLoadingMore: false, filingsLoaded: false, filingsNextCursor: undefined, filingsError: formalFilingsLoadError(error) }); return false }
    finally { if (this.filingsController === controller) this.filingsController = undefined }
  }
  async loadMoreFilings(): Promise<boolean> { if (!this.state.filingsNextCursor || this.state.filingsLoading || this.state.filingsLoadingMore) return false; return await this.loadFilings(this.state.filingsNextCursor) }
  /**
   * 用途 用户明确选择现有办件后建立关联，已有关联不更新注记。
   * 参数 objectIndex 为对象序号，filingId 为原案标识，note 为首次关联时的可选注记。
   * 返回值 本次关联是否得到确认，关联成功但刷新失败时保留回执。
   */
  async bindLink(objectIndex: number, filingId: string, note?: string): Promise<boolean> {
    if (this.disposed || this.state.binding) return false; const taskId = this.options.taskId()?.trim() || '', generation = this.generation
    if (!taskId) { this.update({ binding: false, bindMessage: '', bindErrorKind: 'invalid', bindError: '当前没有已保存的平台任务，不能建立正式办件关联；本机草稿不会被提交或关联。' }); return false }
    if (this.options.taskArchived()) { this.update({ binding: false, bindMessage: '', bindErrorKind: 'task_archived', bindError: '任务已归档只读，可查看历史关联但不能新建绑定；本页未发送写请求。' }); return false }
    let normalized: FormalLinkBindInput; try { const raw: Record<string, unknown> = { objectIndex, filingId }; if (note !== undefined) raw.note = note; normalized = normalizeFormalLinkBindInput(raw) } catch (error) { const failure = error instanceof FormalLinkContractError ? { kind: 'invalid' as const, message: error.message + ' 未发送 POST，也未修改任何关联。' } : formalLinkBindError(error); this.update({ binding: false, bindMessage: '', bindErrorKind: failure.kind, bindError: failure.message }); return false }
    const count = this.options.objectCount?.(); if (count !== undefined && (normalized.objectIndex >= count)) { this.update({ binding: false, bindMessage: '', bindErrorKind: 'invalid', bindError: '所选对象序号不属于当前任务已保存的对象范围（已保存 ' + count + ' 个对象），未发送 POST；未保存的新对象请先保存任务后再关联。' }); return false }
    const existing = this.state.links.find(link => link.objectIndex === normalized.objectIndex), body: FormalLinkBindInput = { objectIndex: normalized.objectIndex, filingId: normalized.filingId }; if (!existing && normalized.note !== undefined && normalized.note !== '') body.note = normalized.note
    this.bindController?.abort(); const controller = new AbortController(); this.bindController = controller; this.update({ binding: true, bindError: '', bindErrorKind: undefined, bindMessage: '', lastCreated: undefined, lastBoundLinkId: undefined })
    let result: FormalLinkBindResult
    try { result = await this.bindApi(taskId, body, controller.signal) } catch (error) { if (this.disposed || controller.signal.aborted || generation !== this.generation || isAbort(error)) return false; const failure = formalLinkBindError(error); this.update({ binding: false, bindMessage: '', bindErrorKind: failure.kind, bindError: failure.message }); return false }
    if (this.disposed || controller.signal.aborted || generation !== this.generation) return false
    const link = result.link, mergedLinks = [...this.state.links.filter(item => item.linkId !== link.linkId && item.objectIndex !== link.objectIndex), link].sort((a, b) => a.objectIndex - b.objectIndex)
    this.update({ binding: false, links: mergedLinks, linksLoaded: true, linksError: '', lastCreated: result.created, lastBoundLinkId: link.linkId, bindError: '', bindErrorKind: undefined, bindMessage: result.created ? '已在平台记录该任务对象与此正式办件的关联（linkId ' + link.linkId + '）。仅记录关联：不提交、不改变正式办件状态或审核，不代表本次草稿是已提交件；提交轮次、附件版本、结构化补正与原办件重提请进入正式办理页。' : '平台返回该对象已关联同一正式办件（幂等复用原链接 ' + link.linkId + '，未新建）。原注记、创建人与创建时间保持不变，本次没有更新链接；仅记录关联，不提交、不改变正式状态/审核，也不代表本次草稿已提交。' })
    // 成功写入后只读刷新权威列表；刷新失败不回滚/不伪报写入失败，保留响应link并明确提示手动重试列表。
    try { const page = await this.listApi(taskId, controller.signal); if (this.disposed || controller.signal.aborted || generation !== this.generation) return true; this.update({ links: page.items, linksLoaded: true, linksLoading: false, linksError: '' }) } catch (error) { if (this.disposed || controller.signal.aborted || generation !== this.generation || isAbort(error)) return true; this.update({ linksLoading: false, linksError: '绑定响应已成功（' + (result.created ? '新建 201' : '同 filing 幂等 200') + '），但随后刷新关联列表失败：' + (error instanceof FormalLinkContractError ? error.message : error instanceof ApiError ? error.message : '网络中断或平台暂不可用') + ' 当前保留本次平台响应返回的链接；写入成功不撤回，请手动重试只读列表核对。' }) }
    return true
  }
  refreshLinks(): Promise<boolean> { return this.loadLinks() }
  dispose() { this.disposed = true; this.stopReads(); this.bindController?.abort(); this.bindController = undefined }
}
