export const root = '/admin/dataset'
export const partitions = { train: '训练集', dev: '开发验证', blind: '独立盲测' }
export const stages = { open: '待标注', second: '待二审', arbitrate: '待仲裁', hold: '已隔离', ready: '可入集' }
export const lanes: Record<string,string> = { verify: '已有人工意见', expert: '专家裁决', supplement: '待补证', coverage: '覆盖抽查', blind: '独立盲审' }
export const kinds: Record<string, string> = {
  appendix: '附录 D', issue: '问题', review: '待复核', ledger: '未报台账', rule: '规则回执',
  gap: '缺口', conclusion: '备案结论', manual: '人工补录', blind: '独立盲审',
}
export const labels: Record<string, string> = {
  issue: '确认问题', clear: '排除问题', review: '疑点待核', missing: '缺少证据',
  ocr: '解析有误', na: '不适用', reopen: '撤回重审',
}
export interface Source {
  kind: 'report' | 'filing'
  title: string
  job: string
  resource: string
  revision: number
  created: string
  uploaded: boolean
  batch: string
}
export interface Batch extends Omit<Source, 'batch'>, Record<keyof typeof stages, number> {
  id: string
  total: number
  partition: keyof typeof partitions
  revoked: boolean
  external: boolean
  groups: number
  appendix: number
  predicted: number
  disputed: number
  verify: number
  expert: number
  supplement: number
  coverage: number
  preferences: number
  confirmed: number
  cleared: number
}
export interface Member {
  task: string
  line: number
  group?: string
  disputed?: boolean | null
  ordinal: number
  kind: string
  version: number
  batch: string
}
export interface Release {
  batch: string
  id: string
  created: string
  active: boolean
  title: string
  partition: keyof typeof partitions
  format: string
  total: number
  digest: string
}
export type Stage = keyof typeof stages
export interface Row {
  id: string
  group?: string
  disputed?: boolean | null
  ordinal: number
  lane: string
  title: string
  stage: Stage
  rule: string
  kind: string
  prior: string
}
export interface Evidence {
  quote: string
  status?: string
  attachment?: string
  location: string
  pages?: number[]
}
export interface Suggestion {
  verdict: string
  reason: string
  selected: number[]
}
export interface Teacher {
  enabled: boolean
  model: string
  critic: string
  host: string
}
export interface Task {
  batch: string
  prediction?: { model: string, critic: string, disputed: boolean, first: Suggestion, second: Suggestion }
  feedback?: { revision: number, decision: string, remark: string, at: string }[]
  id: string
  version: number
  kind: string
  stage: Stage
  locked: boolean
  requireAll: boolean
  canLabel: boolean
  item: { ref?: string, group?: string, digest?: string, title: string, message: string, outcome: string, prior?: string, rule: string, evidence: Evidence[] | null }
  history: { version: number, verdict: string, notes: string, reason: string, selected: number[], at: string }[]
}

export function reviewPath(s: Source | Batch) {
  if (s.kind === 'filing') return '/filings/' + s.resource + '/material-review?batch=' + s.job
  return '/reports/' + (s.uploaded ? 'review-upload/' : '') + s.resource + '/ai-review'
}

export function usable(e: Evidence) {
  if (!e.quote.trim() || (e.status && !['OK', 'verified'].includes(e.status))) return false
  if (e.pages?.length) return e.pages.every(p => Number.isInteger(p) && p > 0)
  return !!(e.attachment?.trim() && e.location.trim())
}

export function opposite(kind: string, outcome: string, verdict: string) {
  return kind !== 'manual' && ((['ISSUE','defect'].includes(outcome) && verdict === 'clear') ||
    (outcome === 'pass' && verdict === 'issue'))
}

export function decisionText(value: string) {
  const names: Record<string, string> = { incomplete: '需补证', unlabeled: '待独立标注', record: '报载记录', confirmed: '确认问题', dismissed: '驳回问题', checked: '已核验覆盖',
    defect: '缺陷', pass: '通过', issue: '正式问题', review_queue: '待复核', not_run: '未执行', no_finding: '未发现',
    skipped: '跳过', conflict: '冲突', gap: '缺口', manual: '人工补录', pending: '待核', attention: '关注', fail: '不通过' }
  return names[value.toLowerCase()] ?? value
}

// annotationPath 从数据中心进入审核工作台，地址仅含批次、任务标识和队列筛选。
export function annotationPath(batch = '', stage: Stage | '' = 'open', lane = '', task = '') {
  const path = '/review/#annotation'
  if (!batch) return path
  const params = new URLSearchParams({ batch, stage })
  if (lane) params.set('lane', lane)
  if (task) params.set('task', task)
  return path + '?' + params
}
