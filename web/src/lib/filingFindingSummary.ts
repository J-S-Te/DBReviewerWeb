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
  sources?: string[]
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
  if (text.includes('请核实具体平台是否与表六实填一致') && text.includes('数据级别相符，报告 R04未能唯一确认')) {
    const platforms = new Set(refs.filter(ref => ref.verificationStatus !== 'unverifiable' && ref.location)
      .map(ref => /^[√☑✔✓]\s*\d*\s*[\u4e00-\u9fff]{1,6}云[_\s：:]+([^_，。；\n]{2,30})/u.exec(ref.quote)?.[1]?.trim())
      .filter(Boolean))
    if (platforms.size === 1) return '表六填写“' + [...platforms][0] + '”，报告 R04 未明确主存储平台，无法确认两处一致。'
    return '表六与报告的数据级别相符，报告 R04 未明确主存储平台。'
  }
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
  return '报告第' + a + '段写“' + pair[1] + '”，第' + b + '段写“' + pair[2] + '”，两处区域名称不同。'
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
  if (role) return role.message?.replace('请核实服务器用途。', '服务器用途无法一一对应。')
  const unmatched = /尚未匹配的设备[：:]([^。\n]+)/u.exec(text)?.[1]?.split('、') ?? []
  const named = unmatched.slice(0, 3).join('、') + (unmatched.length > 3 ? '等' : '')
  const different = rows.filter(row => row.status === 'different').length
  const links = pending.filter(row => row.field === 'topology_visual_links').length
  const parts = [
    named && named + '未能与正文设备一一对应',
    different && different + ' 项有差异',
    pending.length && pending.length + ' 项待核' + (links ? '（含 ' + links + ' 条连线）' : ''),
    text.includes('暂无可复核的同设备、同范围图文数量证据') && '缺少同一范围的设备数量依据',
  ].filter(Boolean)
  if (parts.length) return '拓扑图与报告 R02 对照，' + parts.join('，') + '。'
}

/**
 * 用途 只按同源原文匹配跨章定位，支持表二与报告混排以及旧记录的引文顺序。
 * 参数 key 为关系类型，text 为带章节原文的判定，refs 为可定位的证据。
 * 返回值 优先显示发布的判定，旧版指令转成有依据的疑点，错引时沿用原记录。
 */
function relationVerdict(key: string, text: string, refs: FilingRuleEvidence[]) {
  if (refs.length < 2 || refs.length > 4) return
  // 极早期导出的单句没有章节原文，只说明记录的限制，不推断材料漏填。
  if (key === 'service_boundary' &&
    /^请对照报告 R02 第\s*\d+\s*段、R03 第\s*\d+\s*段(?:、R10 第\s*\d+\s*段)?，核实各类服务对象通过哪个入口访问系统。?$/u.test(text)) {
    return '原审核记录未建立系统接入方式与服务人群的对应关系，无法判定两者范围是否一致。'
  }
  const parts = [...text.matchAll(/(R\d{2}|表二 05)「([^」]+)」/gu)]
  if (parts.length !== refs.length || refs.some(ref =>
    !ref.attachmentId || !ref.location || ref.verificationStatus === 'unverifiable')) return
  const reports = refs.filter(ref => !parts.some(part => part[1] === '表二 05' && ref.quote === part[2]))
  const [first] = reports
  if (!first || reports.length < 2 || reports.some(ref => ref.attachmentId !== first.attachmentId ||
    ref.fileName !== first.fileName || ref.scopeId !== first.scopeId)) return
  if (reports.length !== refs.length && (key !== 'service_consequence' || refs.length !== 3 ||
    refs.some(ref => !reports.includes(ref) && ref.attachmentId === first.attachmentId))) return
  const positions: string[] = []
  if (new Set(parts.map(part => part[2])).size !== parts.length) return
  for (const [, section, quote] of parts) {
    const matches = refs.filter(ref => ref.quote === quote)
    if (matches.length !== 1) return
    positions.push(section + ' ' + matches[0]!.location)
  }
  const head = text.slice(0, parts[0]?.index).trim()
  if (key === 'service_boundary' && head.startsWith('R02 划定网络边界，R03 描述数据库互联，') &&
    head.endsWith('三处引文未说明用户从哪个入口访问本系统。')) {
    const people = parts.find(([, section]) => section === 'R10')?.[2] ?? ''
    const audience = /工作人员/u.test(people) && !/公众|群众|居民用户/u.test(people) ? '工作人员' : '服务人群'
    return 'R03 描述的是数据库互联，不能据此确定 R10 所列' + audience + '的访问入口。'
  }
  if (head && !head.includes('请') && /^[^。]+。$/u.test(head)) return head
  const where = '报告 ' + positions.join('、') + '，'
  if (key === 'service_boundary' && head.startsWith('R02 划定网络边界，')) {
    return where + '网络边界与服务人群已列明，用户的接入入口不明确。'
  }
  if (key === 'business_consequence' && head.includes('请核对受损的是哪项业务信息')) {
    const effect = /(?:将导致|将造成)([^，,。；;！？\n]{3,24})(?=[，,。；;！？]|$)/u.exec(parts[1]?.[2] ?? '')
    const consequence = effect && !/不会|不一定|并非|避免|示例|不应/u.test(parts[1]?.[2] ?? '') ? '所述“' + effect[1] + '”' : '所述受损后果'
    return where + consequence + '与所列业务信息的逐项对应关系不明确。'
  }
  if (key === 'service_consequence') {
    if (head.startsWith('表二 05 仅勾选内部人员') && head.includes('公众在线操作')) {
      return '表二 05 仅选内部人员，报告却把公众在线操作列入中断影响，公众入口归属不明。'
    }
    if (head.includes('请核对中断影响的具体服务')) {
      return where + '服务中断对直接用户与间接受影响人群的影响未区分。'
    }
  }
}

/**
 * 用途 比较已取证的来源和流出单位，不按名称自行认定内外部关系。
 * 参数 refs 为同张表六的单位原句。
 * 返回值 单一来源及去向或未能核实的归属。
 */
function flowVerdict(refs: FilingRuleEvidence[]) {
  const [first] = refs
  if (first?.attachmentId && refs.length === 2 && refs.every(ref => ref.location &&
    ref.attachmentId === first.attachmentId && ref.scopeId === first.scopeId &&
    ref.verificationStatus !== 'unverifiable')) {
    const labels = ['来源', '流出'].map(label => refs.find(ref => ref.quote.startsWith('数据' + label + '单位'))
      ?.quote.match(/^数据(?:来源|流出)单位\s*\d*\s*_+\s*([^_，。；\n]{1,32}?)\s*_+$/u)?.[1])
    if (labels[0]?.trim() && labels[1]?.trim()) {
      const names = labels[0] === labels[1] ? '来源和流出单位均填“' + labels[0] + '”'
        : '来源填“' + labels[0] + '”，流出单位填“' + labels[1] + '”'
      return '表六第10项' + names + '，无法确认是否属于单位内部流转。'
    }
  }
  return '表六第10项已填写流转单位，现有依据无法确认是否属于单位内部流转。'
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
    case 'business_interest':
    case 'service_interest':
    case 'business_data':
    case 'responsibility':
    case 'business_grade':
    case 'service_grade':
    case 'deployment_storage':
      return relationVerdict(key, text, refs)
    case 'filing_internal_data_flow':
      if (text.includes('请核对来源或流出单位的内部归属')) return flowVerdict(refs)
      break
    case 'filing_data_caption': {
      const counts = /表六第\s*\d+\s*张标注[（(]\d+\/(\d+)[）)]，本份材料仅定位到\s*(\d+)\s*张/u.exec(text)
      if (counts && Number(counts[1]) > Number(counts[2])) {
        return '表六标题标注共 ' + counts[1] + ' 张，本次只识别到 ' + counts[2] + ' 张，相差 ' +
          (Number(counts[1]) - Number(counts[2])) + ' 张。'
      }
      break
    }
    case 'filing_report_data_pair':
      if (text.includes('缺少双方可定位的原件锚点') || text.startsWith('模型明确给出缺陷，但引文未')) {
        return '表六与报告 R04 的双侧引文不完整，无法确认数据填报差异。'
      }
      return storageGap(text, refs)
    case 'report_network_boundary':
      return regionNames(text, refs)
    case 'CROSS_DATA_FLOW_CONFLICT': {
      const recipient = /表六\s*10\s*已填流出单位“([^”]+)”[^。]*表六\s*11\s*勾选无交互/u.exec(text)?.[1]
      if (recipient) return '表六第10项填了流出单位“' + recipient + '”，第11项却勾选“无交互”，两项填报有出入。'
      break
    }
    case 'filing_table_6_count': {
      const sheets = /表六已定位\s*(\d+)\s*张/u.exec(text)?.[1]
      if (sheets && text.includes('数据分类最小单元完整清单待核')) {
        return '已找到 ' + sheets + ' 张表六，最小数据分类单元清单未核齐，无法确定应交张数。'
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
      if (/(?:已(?:交代|说明|明确)[^。]*部署|实填部署地点为)[^。]*(?:未明确负责网络管理|负责网络管理的单位或部门未在(?:\s*R02\s*)?正文(?:中明示|明确))/u.test(text)) {
        const basis = text.includes('R01') && text.includes('R05') ? '，R01 和 R05 的职责说明仍' : '，现有引文'
        return '报告 R02 已说明部署地点' + basis + '无法确定由哪个单位或部门管理网络。'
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
    return '备案表' + form.location + '为“' + form.quote + '”，报告' + report.location + '为“' + report.quote + '”，互联记载不同，对象、范围和时点尚未对齐。'
  }
  if (key === 'core_object_name' && text.includes('定级对象名称') && text.includes('是否属于同一')) {
    return '备案表' + form.location + '为“' + form.quote + '”，报告' + report.location + '为“' + report.quote + '”，两份材料的定级对象名称不同。'
  }
}

/**
 * 用途 为预审、材料审阅和导出生成同一句问题说明，原始依据和人工结论独立保留。
 * 参数 finding 为终审卡或预审问题，groups 为可选的同批次图文对照明细。
 * 返回值 位置和差异明确的短句，无法安全提炼时保留原有事实。
 */
export function filingFindingSummary(finding: Finding, groups: FilingTopologyGroup[] = []) {
  if (finding.source === 'human' || finding.sources?.includes('human')) return finding.message ?? finding.reason ?? ''
  const raw = finding.reason ?? localizeAuditCheckpointText(finding.message ?? '')
  if (finding.carriedOver) return raw
  const prefix = finding.subject && finding.subject + ' · '
  const body = prefix && raw.startsWith(prefix) ? raw.slice(prefix.length) : raw
  const content = body.replace(/^模型提示[（(]待人工核对[）)][：:]\s*/u, '')
  const pending = (finding.conclusion ?? finding.status) === 'pending'
  const text = pending && /未|不一致|不足|缺少|无法/u.test(content)
    ? content.replace(/[，,](?:待本地核对|待人工核实|待人工核对)[。]?$/u, '。') : content
  const key = finding.checkKey || finding.field
  const refs = finding.evidence ?? []
  const bilateral = bilateralSummary(key, text, refs)
  if (bilateral) return bilateral
  if (key === 'math_entity_alignment:system_name') {
    const pair = /^对象 O[0-9a-f]+ 的系统名称存在不一致[：:]\s*(.+?) \/ (.+)$/iu.exec(text)
    if (pair) return '系统名称分别为“' + pair[1] + '”与“' + pair[2] + '”，两处名称不同。'
  }
  if (key === 'filing_form_branch_personal_selection') {
    const field = /表六数据名称列有“([^”]+)”，表六\s*06\s*却勾选“不涉及”/u.exec(text)?.[1]
    if (field) return '表六数据名称包含“' + field + '”，但第06项勾选了“不涉及个人信息”。'
  }
  if (key === 'cloud_certificate_content' && /^平台名称、保护等级与表四一致；证明图与表四实填不一致的项目[：:]备案编号。?$/u.test(text)) {
    return '云平台证明与表四的备案编号不同，平台名称和保护等级一致。'
  }
  if (key === 'filing_data_caption' && /^备案表表六第\s*\d+\s*张标题页码未填完整/u.test(text)) {
    return text.replace(/^备案表/u, '') + (text.endsWith('。') ? '' : '。')
  }
  if (key === 'report_topology_scope' || key === 'topology_asset_count' &&
    /核验范围/u.test(finding.title ?? finding.subject ?? '')) {
    const scope = topologyScope(text, refs, groups)
    if (scope) return scope
  }
  if (pending) {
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
