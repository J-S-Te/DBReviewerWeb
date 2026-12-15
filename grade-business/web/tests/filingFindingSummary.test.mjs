import assert from 'node:assert/strict'
import test from 'node:test'
import { buildAuditConclusionDownload, buildFilingReviewDownload, filingAuditConclusions } from '../src/lib/filingReviewExport.ts'

import { filingFindingSummary } from '../src/lib/filingFindingSummary.ts'
import { precheckAdviceText } from '../src/lib/precheckAdvice.ts'

const storage = {
  id: 'storage', title: '主存储位置', domain: 'business', domainLabel: '业务与数据',
  ruleIds: ['carried_data'], sources: ['本地规则'], checkKey: 'filing_report_data_pair', conclusion: 'pending',
  reason: '3 类数据的主存储位置待核。数据级别相符，报告 R04未能唯一确认这些数据的主存储位置。表六已填写存储位置，请核实机房。R02 的部署环境仅供参照。',
  evidence: ['√1私有云：园区', '√3 行业云：机房', '□2公有云：', '√1私有云：另一园区'].map((quote, index) => ({
    attachmentId: 'a', fileName: '表.doc', location: '第 ' + (12 + index) + ' 段', quote,
  })),
}

test('两个导出都列明选项、数量和缺证章节，保留原件、人工意见和未裁剪的发布原因', () => {
  const coverage = { conclusions: [storage] }
  const result = filingAuditConclusions([], [], coverage)
  const reviews = { storage: { decision: 'dismissed', remark: '现场已复查' } }
  const context = { title: '样例', scope: '全部审核项', revision: 1, coverage, conclusionReviews: reviews }
  for (const csv of [buildAuditConclusionDownload(result, context, reviews), buildFilingReviewDownload([], [], context)]) {
    assert.match(csv.text, /表六勾选了私有云和行业云，但报告 R04 未明确这 3 类数据的主存储位置。/u)
    assert.doesNotMatch(csv.text, /部署环境仅供参照/u)
    assert.match(csv.text, /第 12 段/u)
    assert.match(csv.text, /不采纳.*现场已复查/u)
  }
  assert.equal(result.conclusionList[0].reason, storage.reason)
})

test('预审和审阅共用实填值，未知地点、未选、否定及其他主存储争议不能被改写为缺证', () => {
  const subject = '主存储位置 · 数据组'
  const message = subject + ' · ' + storage.reason
  const issue = { ...storage, status: 'pending', source: 'summary', subject, message, reason: undefined }
  assert.equal(filingFindingSummary(issue), filingFindingSummary(storage))
  const other = { reason: '已核对单位名称。报告 R07 缺少“甲。乙”的影响说明。建议补充说明。' }
  assert.equal(filingFindingSummary(other), '报告 R07 缺少“甲。乙”的影响说明。')
  const bad = { ...storage.evidence[0], verificationStatus: 'unverifiable' }
  assert.match(filingFindingSummary({ ...storage, evidence: [bad] }), /^表六已填存储位置，但报告 R04/u)
  const reason = '表六写“甲机房”，报告 R04 写“乙机房”，地点不一致。'
  assert.equal(filingFindingSummary({ ...storage, reason }), reason)
  assert.equal(filingFindingSummary({ ...issue, source: 'human' }), message)
  assert.equal(filingFindingSummary({ ...storage, carriedOver: true }), storage.reason)
  assert.equal(filingFindingSummary({ reason: '材料已填写。第二项缺少签章。' }), '材料已填写。第二项缺少签章。')
})

test('有两处同源实证才给段号，换附件或依据不可靠时保留原文', () => {
  const reason = '报告正文同时使用「甲业务区」和「乙业务区」，请核对两处区域名称及指代是否一致。'
  const evidence = ['甲业务区', '乙业务区'].map((quote, i) => ({
    quote, attachmentId: 'a', fileName: 'A', verificationStatus: 'verified', wordAnchor: { paragraph: 18 + i },
  }))
  const item = { conclusion: 'pending', checkKey: 'report_network_boundary', reason, evidence }
  assert.match(filingFindingSummary(item), /第18段写“甲业务区”，第19段写“乙业务区”/u)
  evidence[0].attachmentId = 'b'
  assert.equal(filingFindingSummary(item), reason)
  evidence[0].attachmentId = 'a'
  evidence[1].verificationStatus = 'unverifiable'
  assert.equal(filingFindingSummary(item), reason)
})

test('已确认的单一矛盾直达选项，待核仍为问题，人工意见和其他材料优先级不变', () => {
  const issue = { status: 'confirmed', checkKey: 'filing_form_branch_personal_selection',
    message: '表六数据名称列有“身份证号”，表六 06 却勾选“不涉及”，请核对数据清单与勾选项。如确认涉及个人信息，请核对第07项。' }
  const advice = { action: 'correct', confirmedIssues: [issue], failedChecks: [] }
  const headline = precheckAdviceText(advice, new Map())
  assert.equal(headline, '表六数据名称包含“身份证号”，但第06项勾选了“不涉及个人信息”。')
  assert.match(precheckAdviceText({ ...advice, missingMaterials: ['报告'] }, new Map()), /补交报告/u)
  const duty = { status: 'pending', checkKey: 'report_physical_environment',
    message: '模型提示（待人工核对）：已说明系统部署于甲机房，但未明确负责网络管理的单位。请核对责任。' }
  assert.match(filingFindingSummary(duty), /^报告 R02 .*无法确定.*管理网络/u)
  assert.equal(filingFindingSummary({ ...duty, message: '机房地点未填写。' }), '机房地点未填写。')
})

test('图文范围仅汇总同图待核和差异，保留具体设备数量结论', () => {
  const image = { attachmentId: 'file', kind: 'image', fileName: 'A', location: '第 2 段 · 内嵌图像 image2.png' }
  const groups = [
    { image, rows: [{ field: 'topology_visual_links', status: 'pending' }, { status: 'different' }] },
    { image: { ...image, attachmentId: 'other' }, rows: [{ status: 'pending' }] },
  ]
  const finding = { checkKey: 'topology_asset_count', title: '数量核验范围', reason: '原图待核', evidence: [image] }
  assert.match(filingFindingSummary(finding, groups), /1 项有差异，1 项待核（含 1 条连线）/u)
  const reason = '图中3台，正文2台。'
  assert.equal(filingFindingSummary({ ...finding, title: '网关数量', reason }, groups), reason)
})

test('旧版分管待核提示现行三栏姓名口径，保留旧判定和人工原文', () => {
  const reason = '单位负责人和 R05 主管人员不一致，需核实其网络安全分管职责。'
  const old = { checkKey: 'filing_unit_lead_responsibility', conclusion: 'pending', reason }
  assert.match(filingFindingSummary(old), /旧版.*R05.*06、08、10.*任一.*同名/u)
  assert.equal(old.reason, reason)
  assert.equal(filingFindingSummary({ ...old, source: 'human' }), reason)
  assert.equal(filingFindingSummary({ ...old, carriedOver: true }), reason)
  const current = { checkKey: 'responsibility_contact_name', conclusion: 'defect',
    reason: '报告 R05 负责人和表一 06、08、10 已填姓名均不同。' }
  assert.equal(filingFindingSummary(current), current.reason)
})

test('按同图优先列出服务器角色差异，缺少图文事实时不推测拓扑', () => {
  const image = { attachmentId: 'topology', kind: 'image', fileName: 'A', location: '第 3 段 · 内嵌图像 image1.png' }
  const message = '拓扑图标注“业务服务器 1、业务服务器 2”，R02 在管理区列出“应用服务器、数据库服务器”，请核实服务器用途。'
  const rows = [{ field: 'topology_visual_nodes', status: 'pending', message }]
  const finding = { checkKey: 'topology_asset_count', title: '数量核验范围', reason: '原图待核', evidence: [image] }
  assert.equal(filingFindingSummary(finding, [{ image, rows }]), message.replace('请核实服务器用途', '服务器用途无法一一对应'))
  assert.equal(filingFindingSummary(finding, [{ image: { ...image, attachmentId: 'other' }, rows }]), '原图待核')
})

test('历史缺证提示说明需要核对的两处，不推断原件值或宣称缺少附件', () => {
  const reason = '待人工复核跨文件事实，缺少双方可定位的原件锚点'
  const old = { reason, checkKey: 'filing_report_data_pair', conclusion: 'pending' }
  assert.match(filingFindingSummary(old), /表六.*R04/u)
  assert.equal(filingFindingSummary({ ...old, source: 'human' }), reason)
  const difference = '对象 Oa123456789abcefed 的系统名称存在不一致：甲业务系统 / 乙业务系统'
  const summary = filingFindingSummary({ checkKey: 'math_entity_alignment:system_name', reason: difference })
  assert.doesNotMatch(summary, /Oa123456789abcefed/u)
  assert.match(summary, /甲业务系统.*乙业务系统/u)
})

test('互联和对象名引用按来源定位，一侧缺证或未验收时不能代填原文', () => {
  const source = { attachmentId: 'A', anchorRole: 'source', location: '第 4 段', quote: '☑与其他单位连接', verificationStatus: 'verified' }
  const target = { attachmentId: 'B', anchorRole: 'target', location: '第 7 段', quote: '系统无互联', verificationStatus: 'verified' }
  const finding = { checkKey: 'filing_interconnection_consistency', reason: '两份材料对互联的记载不同，请先确认是否属于同一定级对象、范围和时点', conclusion: 'pending', evidence: [target, source] }
  assert.match(filingFindingSummary(finding), /备案表.*☑与其他单位连接.*报告.*系统无互联.*范围.*时点/u)
  for (const evidence of [[source], [source, { ...target, verificationStatus: 'not_checked' }],
    [source, { ...target, attachmentId: 'A' }], [source, target, source]]) {
    assert.equal(filingFindingSummary({ ...finding, evidence }), finding.reason)
  }
  const name = { ...finding, checkKey: 'core_object_name', reason: '跨文件客观事实冲突，备案表实填定级对象名称为甲系统，定级报告实填为乙系统，请先确认两份材料是否属于同一定级对象。',
    evidence: [{ ...source, quote: '甲系统' }, { ...target, quote: '（乙系统）' }] }
  assert.equal(filingFindingSummary(name), '备案表第 4 段为“甲系统”，报告第 7 段为“（乙系统）”，两份材料的定级对象名称不同。')
  assert.equal(filingFindingSummary({ ...name, source: 'human' }), name.reason)
})

test('拓扑核验范围标题适用于多类图文核对，单设备数量结论维持原题', () => {
  const item = { ...storage, title: '拓扑资产数量的核验范围', checkKey: 'topology_asset_count', ruleIds: ['assets'], reason: '单图待核' }
  const other = { ...item, id: 'quantity', title: '接入设备数量' }
  const result = filingAuditConclusions([], [], { conclusions: [item, other] })
  assert.equal(result.conclusionList.find(row => row.id === item.id).title, '拓扑图与报告 R02 图文核验范围')
  assert.equal(result.conclusionList.find(row => row.id === other.id).title, other.title)
})

test('已取证的跨章疑点按实际章节与位置显示一句话，原文仍随卡片保留', () => {
  for (const [key, prompt, chapters, action] of [
    ['service_boundary', 'R02 划定网络边界，R03 和 R10 分别描述服务对象和使用者，请核实各类用户通过哪个入口访问系统。', ['R02', 'R03', 'R10'], '入口'],
    ['business_consequence', '两处原文能否相互印证仍不明确。请核对受损的是哪项业务信息，以及信息受损如何导致所述业务后果。', ['R06', 'R07'], '业务信息'],
    ['service_consequence', '两处原文能否相互印证仍不明确。请核对中断影响的具体服务，区分直接使用者与因业务停办间接受影响的人，并核实两者之间的办理环节。', ['R10', 'R11'], '中断'],
  ]) {
    const evidence = chapters.map((section, i) => ({
      attachmentId: 'r', fileName: '报告.docx', location: '第 ' + (7 + i) + ' 段', quote: section + '章节实际内容',
    }))
    const reason = prompt + chapters.map((section, i) => section + '「' + evidence[i].quote + '」').join(' → ')
    const issue = { ...storage, id: key, checkKey: key, reason, evidence }
    const summary = filingFindingSummary(issue)
    assert.equal(summary.split('。').length, 2)
    assert.doesNotMatch(summary, /请|核实哪|对照报告/u)
    assert.ok(summary.includes(action) && !summary.includes('章节实际内容'))
    for (const ref of evidence) assert.ok(summary.includes(ref.location))
    const coverage = { conclusions: [issue] }
    const result = filingAuditConclusions([], [], coverage)
    assert.equal(result.conclusionList[0].reason, reason)
    const csv = buildAuditConclusionDownload(result, { title: '示例', scope: '全部', revision: 1, coverage })
    assert.ok(csv.text.includes(summary))
    assert.equal(filingFindingSummary({ ...issue, source: 'human', message: reason }), reason)
    assert.equal(filingFindingSummary({ ...issue, evidence: evidence.slice(1) }), reason)
  }
})

test('网络管理责任未明确时，已填写的部署地点和运维职责不当作缺陷', () => {
  const reason = 'R02-02 实填部署地点为甲地，但正文仅说明运维由技术部负责，未明确负责网络管理的单位或部门，请核实。'
  const line = filingFindingSummary({ checkKey: 'report_physical_environment', conclusion: 'pending', reason })
  assert.ok(line.includes('管理网络') && line.includes('R02') && !line.includes('甲地'))
})

test('跨章结论按原文关联章节，证据重排不串段，跨件不代填，人工意见不简写', () => {
  const title = 'R06 列为“销售数据”，R07 写作“销售变更数据”，两处名称的限定词不同。'
  const reason = title + 'R06「销售数据」 → R07「销售变更数据」'
  const evidence = ['销售变更数据', '销售数据'].map((quote, index) =>
    ({ quote, attachmentId: 'doc', location: '第 ' + (9 - index) + ' 段' }))
  const finding = { reason, evidence, conclusion: 'pending', checkKey: 'business_consequence' }
  assert.equal(filingFindingSummary(finding), title)
  assert.equal(filingFindingSummary({ ...finding, sources: ['human'] }), reason)
  assert.equal(filingFindingSummary({ ...finding, evidence: [{ ...evidence[0], attachmentId: 'x' }, evidence[1]] }), reason)
  const old = '请核对受损的是哪项业务信息。R06「销售数据」 → R07「销售数据被篡改后，将导致价格计算失真，影响核算」'
  const prior = { ...finding, reason: old, evidence: [{ ...evidence[0], quote: '销售数据被篡改后，将导致价格计算失真，影响核算' }, evidence[1]] }
  assert.match(filingFindingSummary(prior), /第 8 段.*第 9 段.*价格计算失真.*对应/u)
  assert.doesNotMatch(filingFindingSummary(prior), /请|限定词/u)
})

test('多张表和单位流转说明实际差异，不能把未识别当作未提交', () => {
  const finding = { conclusion: 'pending', checkKey: 'filing_data_caption',
    reason: '表六第 2 张标注（2/4），本份材料仅定位到 3 张，请核实是否漏交、漏识别或标题总数填写有误。' }
  assert.equal(filingFindingSummary(finding), '表六标题标注共 4 张，本次只识别到 3 张，相差 1 张。')
  const flow = { ...finding, checkKey: 'filing_internal_data_flow',
    reason: '已定位表六 10 的流转填报，请核对来源或流出单位的内部归属',
    evidence: ['数据来源单位1____甲部门___', '数据流出单位1____乙部门___'].map(quote =>
      ({ quote, verificationStatus: 'verified', attachmentId: 'doc', location: quote })) }
  assert.match(filingFindingSummary(flow), /来源.*甲部门.*流出.*乙部门.*无法确认.*内部/u)
  assert.doesNotMatch(filingFindingSummary({ ...flow, evidence: [flow.evidence[0]] }), /乙部门|请核/u)
})

test('边界核对保留实值和第4处访问证据，历史三处引文不推断全篇缺少入口', () => {
  const parts = [['R02', '用户通过业务终端，经交换机进行系统访问'], ['R03', '业务系统与订购平台数据库互联'],
    ['R10', '平台服务于学校工作人员'], ['R02', '边界以内是本次定级范围']]
  const head = 'R02 写明“用户通过业务终端”，用户范围与 R10 所列工作人员未能一一对应。'
  const source = parts.map(([section, quote]) => section + '「' + quote + '」')
  const evidence = parts.map(([, quote], i) => ({ attachmentId: 'doc', location: '第 ' + (3 + i) + ' 段', quote }))
  const item = { ...storage, title: '系统边界与服务对象', checkKey: 'service_boundary', evidence,
    reason: head + source.join(' → ') }
  assert.equal(filingFindingSummary(item), head)
  const old = { ...item, evidence: evidence.slice(1),
    reason: 'R02 划定网络边界，R03 描述数据库互联，R10 列出使用者，三处引文未说明用户从哪个入口访问本系统。' +
      [source[3], source[1], source[2]].join(' → ') }
  const line = filingFindingSummary(old)
  assert.match(line, /数据库互联.*不能.*工作人员.*入口/u)
  assert.doesNotMatch(line, /请核|用户通过业务终端|三处引文未说明/u)
  const historical = { ...old, reason: '请对照报告 R02 第 6 段、R03 第 4 段、R10 第 5 段，核实各类服务对象通过哪个入口访问系统。' }
  assert.doesNotMatch(filingFindingSummary(historical), /请对照|核实各类/u)
  assert.equal(filingFindingSummary({ ...historical, source: 'human' }), historical.reason)
  const coverage = { conclusions: [item] }
  const context = { title: '样例', scope: '全部审核项', revision: 1, coverage }
  const result = filingAuditConclusions([], [], coverage)
  for (const csv of [buildAuditConclusionDownload(result, context), buildFilingReviewDownload([], [], context)]) {
    assert.ok(csv.text.includes(head))
  }
})

test('单句职责任务保留实际差异，末尾不再重复待本地核对', () => {
  const reason = '模型提示（待人工核对）：R02 已说明边界设备，未说明保护对象，待本地核对。'
  assert.equal(filingFindingSummary({ reason, conclusion: 'pending' }), 'R02 已说明边界设备，未说明保护对象。')
  assert.equal(filingFindingSummary({ reason, conclusion: 'pending', carriedOver: true }), reason)
})
