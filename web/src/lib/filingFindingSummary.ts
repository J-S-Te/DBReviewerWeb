import type { FilingRuleEvidence } from './domain'
import { filingReviewMessage } from './filingReviewMessage.ts'
import { localizeAuditCheckpointText } from './filingAuditCheckpointLabels.ts'
import { matchFilingTopologyGroup, type FilingTopologyGroup } from './filingReviewEvidence.ts'

type Finding = {
  reason?: string
  message?: string
  subject?: string
  title?: string
  source?: string
  checkKey?: string
  field?: string
  conclusion?: string
  status?: string
  carriedOver?: boolean
  evidence?: FilingRuleEvidence[]
}

/**
 * 用途 从存储地点缺证的结论和勾选行提取表六实填项，避免将部署环境当作数据存储依据。
 * 参数 text 为已发布原因，refs 为本条结论的原件引用。
 * 返回值 仅在报告侧缺证时返回摘要，其他差异保留原有表述。
 */
function storageGap(text: string, refs: FilingRuleEvidence[]) {
  if (!/数据级别相符，报告\s*R04\s*未能唯一确认[^。]*主存储位置/u.test(text) ||
    !text.includes('表六已填写存储位置')) return
  const options = new Set<string>()
  for (const ref of refs) {
    if (ref.verificationStatus === 'unverifiable') continue
    const label = /^[√☑✔✓]\s*\d*\s*([\u4e00-\u9fff]{1,6}云)(?=[：:（(\s]|$)/u.exec(ref.quote.trim())?.[1]
    if (label) options.add(label)
  }
  const selected = [...options].join('、').replace(/、([^、]+)$/u, '和$1')
  const count = /^(\d+)\s*类数据的主存储位置待核/u.exec(text)?.[1]
  const form = selected ? '表六勾选了' + selected : '表六已填存储位置'
  return form + '，但报告 R04 未明确' + (count ? '这 ' + count + ' 类' : '') + '数据的主存储位置。'
}

/**
 * 用途 为正文中两个不同的区域名称标注来源段落，不推断它们是否指向同一对象。
 * 参数 text 为正文名称核对原因，refs 为对应引文和原文锚点。
 * 返回值 同一材料中两处均可唯一定位时返回对照短句，否则沿用原文。
 */
function regionNames(text: string, refs: FilingRuleEvidence[]) {
  const pair = /报告正文同时使用「([^」]+)」和「([^」]+)」/u.exec(text)
  if (!pair || pair[1] === pair[2]) return
  const [left, right] = pair.slice(1).map(name => {
    const found = refs.filter(ref => ref.quote.trim() === name && ref.verificationStatus === 'verified')
    return found.length === 1 ? found[0] : undefined
  })
  const a = left?.wordAnchor?.paragraph
  const b = right?.wordAnchor?.paragraph
  if (!a || !b || a === b || !left?.attachmentId || left.attachmentId !== right?.attachmentId ||
    left.fileName !== right.fileName || left.scopeId !== right.scopeId) return
  return '报告第' + a + '段写“' + pair[1] + '”，第' + b + '段写“' + pair[2] + '”，请核对是否为同一区域。'
}

/**
 * 用途 只汇总与当前范围卡唯一对应的图文对照，避免混入其他原图的待核行。
 * 参数 text 为核验范围说明，refs 为卡片依据，groups 为当前批次的全面审核明细。
 * 返回值 已发布的差异、待核数和数量缺证提示，缺少唯一图源时不推算数量。
 */
function topologyScope(text: string, refs: FilingRuleEvidence[], groups: FilingTopologyGroup[] = []) {
  const rows = matchFilingTopologyGroup(groups, refs)?.rows ?? []
  const pending = rows.filter(row => row.status === 'pending')
  // 只采用本张图已发布的角色差异，不能从同名图符推定实际设备数量。
  const role = pending.find(row => row.field === 'topology_visual_nodes' &&
    row.message?.startsWith('拓扑图标注“') && row.message.endsWith('请核实服务器用途。'))
  if (role) return role.message
  const different = rows.filter(row => row.status === 'different').length
  const links = pending.filter(row => row.field === 'topology_visual_links').length
  const parts = [
    different && different + ' 项有差异',
    pending.length && pending.length + ' 项待核' + (links ? '（含 ' + links + ' 条连线）' : ''),
    text.includes('暂无可复核的同设备、同范围图文数量证据') && '缺少同一范围的设备数量依据',
  ].filter(Boolean)
  if (parts.length) return '拓扑图与报告 R02 对照，' + parts.join('，') + '。'
}

/**
 * 用途 用同一报告的实际章节和段页位置说明跨章待核点，保留详细原句供展开。
 * 参数 key 为跨章关系，text 为发布原因，refs 为按论证顺序定位的报告引文。
 * 返回值 有完整同源引文时返回一句核对提示，无法对齐时沿用原结论。
 */
function relationQuestion(key: string, text: string, refs: FilingRuleEvidence[]) {
  const [first] = refs
  if (!first?.attachmentId || refs.length < 2 || refs.length > 3) return
  const parts = [...text.matchAll(/(R\d{2})「([^」]+)」/gu)]
  if (parts.length !== refs.length || refs.some((ref, i) =>
    ref.attachmentId !== first.attachmentId || ref.fileName !== first.fileName ||
    ref.scopeId !== first.scopeId || !ref.location || ref.verificationStatus === 'unverifiable' ||
    ref.quote !== parts[i]?.[2])) return
  const where = refs.map((ref, i) => parts[i]![1] + ' ' + ref.location).join('、')
  if (key === 'service_boundary' && text.startsWith('R02 划定网络边界，')) {
    return '请对照报告 ' + where + '，核实各类服务对象通过哪个入口访问系统。'
  }
  if (key === 'business_consequence' && text.includes('请核对受损的是哪项业务信息')) {
    return '请对照报告 ' + where + '，核实哪项业务信息受损会导致所述后果。'
  }
  if (key === 'service_consequence' && text.includes('请核对中断影响的具体服务')) {
    return '请对照报告 ' + where + '，核实哪项服务中断会直接影响哪些用户。'
  }
}

/**
 * 用途 提炼已发布的实填值或需要核实的责任分工，不将缺证升级为缺陷。
 * 参数 key 为业务检查点，text 为已去除提示前缀的原因，refs 为该条原件引用。
 * 返回值 匹配明确的疑点时返回短句，其余交给通用摘要处理。
 */
function pendingQuestion(key: string | undefined, text: string, refs: FilingRuleEvidence[]) {
  switch (key) {
    case 'service_boundary':
    case 'business_consequence':
    case 'service_consequence':
      return relationQuestion(key, text, refs)
    case 'filing_report_data_pair':
      if (text.includes('缺少双方可定位的原件锚点') || text.startsWith('模型明确给出缺陷，但引文未')) {
        return '请对照备案表表六与报告 R04 核实数据填报差异，原记录未提供完整的双侧引文。'
      }
      return storageGap(text, refs)
    case 'report_network_boundary':
      return regionNames(text, refs)
    case 'CROSS_DATA_FLOW_CONFLICT': {
      const recipient = /表六\s*10\s*已填流出单位“([^”]+)”[^。]*表六\s*11\s*勾选无交互/u.exec(text)?.[1]
      if (recipient) return '表六第10项填了流出单位“' + recipient + '”，第11项却勾选“无交互”，请核实交互方式。'
      break
    }
    case 'filing_table_6_count': {
      const sheets = /表六已定位\s*(\d+)\s*张/u.exec(text)?.[1]
      if (sheets && text.includes('数据分类最小单元完整清单待核')) {
        return '已找到 ' + sheets + ' 张表六，请按最小数据分类单元清单核对是否齐全。'
      }
      break
    }
    case 'filing_directory_approved_objects':
      if (text.includes('本地历史备案范围尚未核齐')) return '历史备案记录尚未核齐，表一第15项的累计对象数待核。'
      break
    case 'filing_directory_credit':
      if (text.includes('单位名称已填写，本备案未绑定单位名录')) return '备案未绑定单位名录，暂时无法核对表一的单位名称。'
      break
    case 'report_physical_environment':
      if (/(?:已(?:交代|说明|明确)[^。]*部署|实填部署地点为)[^。]*但[^。]*未明确负责网络管理/u.test(text)) {
        return '请对照报告 R01、R05 的职责分工，核实 R02 所述系统由哪个单位或部门管理网络。'
      }
      break
    case 'filing_unit_lead_responsibility':
      // 历史记录保留原判定和详情，避免把旧版分管要求当作本次补件依据。
      return '旧版分管职责待核，现行规则下报告 R05 负责人或主管人与表一 06、08、10 任一人同名即通过。'
  }
}

/**
 * 用途 只对已验收的备案表和报告双侧引文展示实值，保留待核条件。
 * 参数 key 为检查项，text 为原结论，refs 为同一结论的全部依据。
 * 返回值 可直接核对的短句，来源不唯一或内容过长时返回未定义。
 */
function bilateralSummary(key: string | undefined, text: string, refs: FilingRuleEvidence[]) {
  if (refs.length !== 2 || refs.some(ref => !ref.attachmentId || !ref.location ||
    ref.verificationStatus !== 'verified' || ref.kind && ref.kind !== 'text' ||
    !ref.quote?.trim() || ref.quote.length > 56 || /[\r\n]/u.test(ref.quote))) return
  const form = refs.find(ref => ref.anchorRole === 'source')
  const report = refs.find(ref => ref.anchorRole === 'target')
  if (!form || !report || form.attachmentId === report.attachmentId || form.quote === report.quote) return
  if (key === 'filing_interconnection_consistency' && text.includes('互联') && text.includes('范围和时点')) {
    return '备案表' + form.location + '为“' + form.quote + '”，报告' + report.location + '为“' + report.quote + '”，请核实对象、范围和时点是否一致。'
  }
  if (key === 'core_object_name' && text.includes('定级对象名称') && text.includes('是否属于同一')) {
    return '备案表' + form.location + '为“' + form.quote + '”，报告' + report.location + '为“' + report.quote + '”，请核实两份材料是否属于同一定级对象。'
  }
}

/**
 * 用途 为预审、材料审阅和导出生成同一句问题说明，原始依据和人工结论独立保留。
 * 参数 finding 为终审卡或预审问题，groups 为可选的同批次图文对照明细。
 * 返回值 位置和差异明确的短句，无法安全提炼时保留原有事实。
 */
export function filingFindingSummary(finding: Finding, groups: FilingTopologyGroup[] = []) {
  if (finding.source === 'human') return finding.message ?? finding.reason ?? ''
  const raw = finding.reason ?? localizeAuditCheckpointText(finding.message ?? '')
  if (finding.carriedOver) return raw
  const prefix = finding.subject && finding.subject + ' · '
  const body = prefix && raw.startsWith(prefix) ? raw.slice(prefix.length) : raw
  const text = body.replace(/^模型提示[（(]待人工核对[）)][：:]\s*/u, '')
  const key = finding.checkKey || finding.field
  const refs = finding.evidence ?? []
  const bilateral = bilateralSummary(key, text, refs)
  if (bilateral) return bilateral
  if (key === 'math_entity_alignment:system_name') {
    const pair = /^对象 O[0-9a-f]+ 的系统名称存在不一致[：:]\s*(.+?) \/ (.+)$/iu.exec(text)
    if (pair) return '系统名称分别为“' + pair[1] + '”与“' + pair[2] + '”，请核实材料归属。'
  }
  if (key === 'filing_form_branch_personal_selection') {
    const field = /表六数据名称列有“([^”]+)”，表六\s*06\s*却勾选“不涉及”/u.exec(text)?.[1]
    if (field) return '表六数据名称包含“' + field + '”，但第06项勾选了“不涉及个人信息”。'
  }
  if (key === 'filing_data_caption' && /^备案表表六第\s*\d+\s*张标题页码未填完整/u.test(text)) {
    return text.replace(/^备案表/u, '') + (text.endsWith('。') ? '' : '。')
  }
  if (key === 'report_topology_scope' || key === 'topology_asset_count' &&
    /核验范围/u.test(finding.title ?? finding.subject ?? '')) {
    const scope = topologyScope(text, refs, groups)
    if (scope) return scope
  }
  if ((finding.conclusion ?? finding.status) === 'pending') {
    const question = pendingQuestion(key, text, refs)
    if (question) return question
  }
  // 沿用审核说明的引文分句规则。只在疑点本身含位置时去掉旁白，保护跨句对照。
  if (/[。！？\n].+/u.test(text)) {
    const { points } = filingReviewMessage(text, 'manual')
    const [point] = points
    if (points.length === 1 && point && /表[一二三四五六七八九十]|R\d{2}|第\s*\d+\s*[段页项]/u.test(point) &&
      !/^(?:请|建议|应当)/u.test(point) && /未|缺|矛盾|待核|无法/u.test(point)) return point + '。'
  }
  return text || raw
}
