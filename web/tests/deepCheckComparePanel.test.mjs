import assert from 'node:assert/strict'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createRenderer, h, nextTick, reactive } from 'vue'

let panelPromise
async function loadPanel() {
  if (!panelPromise) panelPromise = (async () => {
    const entry = fileURLToPath(new URL('virtual-deep-compare-panel.ts', import.meta.url))
    const output = await build({ root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
      plugins: [vue(), { name: 'deep-compare-panel', resolveId(id) { return id === entry ? entry : null }, load(id) { return id === entry ? "export { default as Panel } from '/src/operator/assistant/DeepCheckPanel.vue'" : null } }],
      build: { write: false, lib: { entry, formats: ['es'] }, rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } } })
    const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
    return (await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))).Panel
  })()
  return await panelPromise
}
function host(tag, text = '') { return { tag, text, props: {}, children: [], parent: null } }
function nodes(item) { return [item, ...item.children.flatMap(nodes)] }
function textOf(item) { return nodes(item).map(node => node.text).join('') }
function buttons(root, pattern) { return nodes(root).filter(item => item.tag === 'button' && pattern.test(textOf(item).trim())) }
function byAria(root, label) { const found = nodes(root).find(item => item.tag === 'button' && item.props['aria-label'] === label); assert.ok(found, 'missing button ' + label); return found }
async function settle(count = 12) { for (let i = 0; i < count; i++) { await Promise.resolve(); await nextTick() } }
function makeRenderer() { return createRenderer({ createElement: tag => host(tag), createText: text => host('#text', text), createComment: () => host('#comment'), setText: (node, text) => { node.text = text }, setElementText: (node, text) => { node.children = []; node.text = text }, patchProp: (node, key, old, value) => { node.props[key] = value }, parentNode: node => node.parent, nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1], insert: (node, parent, before) => { node.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, node) }, remove: node => node.parent?.children.splice(node.parent.children.indexOf(node), 1) }) }

const baseId = 'aaaaaaaa-1111-4111-8111-111111111111', currentId = 'bbbbbbbb-2222-4222-8222-222222222222', thirdId = 'cccccccc-3333-4333-8333-333333333333'
const digestA = 'a'.repeat(64), digestB = 'b'.repeat(64)
const guides = [{ fieldId: 'form_t2_04_business_description', docType: 'filing_form', section: '表二 04 业务描述', required: true, validatorRule: { type: 'text' }, howToFill: '说明实际业务' }]
const target = { taskId: 'task-plan', revision: 7, objectIndex: 1, resourceVersion: 'rv-now', extraSheets: 0 }
const baseAt = '2026-12-18T10:00:00Z', currentAt = '2026-12-18T11:00:00Z', thirdAt = '2026-12-18T09:00:00Z'
function summary(checkId, overrides = {}) { return { checkId, kind: 'deep_check', revision: 5, objectIndex: 0, resourceVersion: 'rv-base', status: 'partial', coverage: { status: 'partial', reviewed: 12, unresolved: 2, gapCount: 1, limitationCount: 1 }, createdAt: baseAt, ...overrides } }
const baseSummary = summary(baseId)
const currentSummary = summary(currentId, { revision: 6, objectIndex: 1, resourceVersion: 'rv-current', status: 'complete', coverage: { status: 'complete', reviewed: 8, unresolved: 0, gapCount: 0, limitationCount: 0 }, createdAt: currentAt })
const thirdSummary = summary(thirdId, { revision: 4, createdAt: thirdAt })
function evidence(quote, fileName = '1_备案表.docx') { return { attachmentId: 'deep-form', fileName, location: '表二第3行', quote, kind: 'text', highlightSnippet: quote.slice(0, 4), anchorRole: 'source', visualRegionId: 'vr-1', wordAnchor: { paragraph: 12, table: 1, row: 3, column: 2 } } }
function issue(id, message, overrides = {}) { return { issueId: id, ruleId: 'R-DATA-01', code: 'scope_mismatch', field: 'form_t2_04_business_description', subject: '业务描述', place: '表二 04', kind: 'quality', status: 'unresolved', message, source: 'local_rule', expected: '期望：实际校内用户', actual: '实际：仅内部人员', wrong: '原因：范围过窄', correct: '原归档建议：补充实际范围（不自动写值）', evidence: [evidence('原归档证据：' + message)], ...overrides } }
function fixture() {
  return { taskId: 'task-plan', baseCheckId: baseId, currentCheckId: currentId, baseRevision: 5, currentRevision: 6, baseResourceVersion: 'rv-base', currentResourceVersion: 'rv-current', baseResultDigest: digestA, currentResultDigest: digestB,
    sameRevision: false, sameResourceVersion: false, sameObject: false, baseObjectIndex: 0, currentObjectIndex: 1,
    coverage: { base: { status: 'partial', gaps: [{ kind: 'unreviewed_scope', reason: '基准未覆盖附件扫描页', fileName: '定级报告.docx', location: '附件第4页' }], limitations: ['基准未启用文字质量模型授权'], reviewed: 12, unresolved: 2, materialNotice: '基准材料提示原文' }, current: { status: 'complete', gaps: [], limitations: [], reviewed: 8, unresolved: 0, materialNotice: '当前材料提示原文' } },
    issues: {
      resolved: [issue('resolved-1', '上次有本次未见：描述范围需核对')],
      persisted: [
        { issueId: 'persist-changed', base: issue('persist-changed', '旧原文：仅内部人员', { evidence: [evidence('基准证据原句A', '1_备案表.docx')] }), current: issue('persist-changed', '新原文：仅工作日内部人员', { evidence: [evidence('当前证据原句B', '2_定级报告.docx')] }), messageChanged: true },
        { issueId: 'persist-same', base: issue('persist-same', '原文相同：仍存在的数据项缺口', { evidence: [evidence('相同原文的证据C')] }), current: issue('persist-same', '原文相同：仍存在的数据项缺口', { evidence: [evidence('相同原文的证据C')] }), messageChanged: false },
      ],
      added: [issue('added-1', '本次新出现：对象范围待核对', { evidence: [evidence('新增证据原句D', '1_备案表.docx')] })],
      uncomparable: [
        { side: 'base', reason: 'duplicate_issue_id', issueId: 'dup-1', issue: issue('dup-1', '重复编号原始问题一', { evidence: [evidence('重复编号证据E')] }) },
        { side: 'base', reason: 'missing_issue_id', issueId: '', issue: issue('', '缺失编号原始问题') },
        { side: 'current', reason: 'ambiguous_due_to_missing_issue_id', issueId: 'ambig-1', issue: issue('ambig-1', '另一侧缺编号导致无法安全配对') },
      ],
    },
    counts: { resolved: 1, persisted: 2, added: 1, uncomparable: 3 },
    qualifiers: { resolvedMeaning: '平台resolved口径：上次归档issueId本次未见不是已核实改正。', persistedMeaning: '平台persisted口径：同一稳定ID两份都有，messageChanged仅比message原文。', notPassProof: '平台固定提醒：只是两份历史归档集合差异，不是通过、验收、已修正证明或实时检查。', matchingRule: '平台配对规则：仅唯一非空issueId精确配对，重复缺失不猜。' },
    limitations: ['平台限制：两份归档对象不同，不能当作同对象修正结论。', '平台限制：资源版本不同规则口径可能变化。', '平台限制：基准覆盖不完整未见不等于已修正。', '平台限制：存在uncomparable未参与其他分类。'] }
}
function zeroFixture() { const f = fixture(); f.sameRevision = true; f.currentRevision = 5; f.sameResourceVersion = true; f.currentResourceVersion = 'rv-base'; f.sameObject = true; f.currentObjectIndex = 0; f.coverage = { base: { status: 'complete', gaps: [], limitations: [], reviewed: 5, unresolved: 0 }, current: { status: 'complete', gaps: [], limitations: [], reviewed: 5, unresolved: 0 } }; f.issues = { resolved: [], persisted: [], added: [], uncomparable: [] }; f.counts = { resolved: 0, persisted: 0, added: 0, uncomparable: 0 }; f.limitations = []; return f }
function detailRecord(checkId) { return { checkId, kind: 'deep_check', taskId: 'task-plan', revision: 5, objectIndex: 0, resourceVersion: 'rv-base', inputDigest: digestA, resultDigest: 'c'.repeat(64), status: 'partial', coverage: { status: 'partial', gaps: [{ reason: '历史未覆盖' }], limitations: ['历史限制'], reviewed: 12, unresolved: 2 }, conclusions: [], issues: [issue('resolved-1', '主候选的旧归档问题')], createdAt: baseAt } }

test('从服务器历史选择两条：清楚角色/取消/满两项限制，保存或版本阻塞禁用；POST精确body后只读展示限定、计数、四组证据且不改变当前候选', async t => {
  const Panel = await loadPanel(), renderer = makeRenderer(), root = host('main'), config = reactive({ taskId: 'task-plan', compareBlocked: false })
  const compareCalls = [], listCalls = [], detailCalls = []; let mode = 'deferred', release; const prepared = []
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    const text = String(url)
    if (text.endsWith('/deep-checks/compare')) { compareCalls.push({ url: text, method: init.method, body: JSON.parse(init.body) }); if (mode === 'deferred') return await new Promise(resolve => { release = () => resolve(Response.json(fixture())) }); return Response.json(fixture()) }
    if (text.endsWith('/deep-checks')) { listCalls.push(text); return Response.json({ items: [currentSummary, baseSummary, thirdSummary] }) }
    if (text.includes('/deep-checks/')) { detailCalls.push(text); return Response.json(detailRecord(baseId)) }
    throw new Error('unexpected ' + text)
  })
  renderer.render(h({ render: () => h(Panel, { guides, owner: 'owner-a', taskId: config.taskId, currentRevision: 7, selectedObjectIndex: 1, draftFingerprint: 'fp', prepare: async () => { prepared.push(true); return target }, compareBlocked: config.compareBlocked, onBusy: () => {}, onLocate: () => {}, onRefreshResource: () => {} }) }), root)
  await settle()
  assert.equal(listCalls.length, 1); assert.equal(compareCalls.length, 0); assert.equal(detailCalls.length, 0)
  let text = textOf(root); assert.match(text, /只读历史对比/); assert.match(text, /当前尚未选择对比归档（需恰好2条）。/)
  const pick = id => byAria(root, '选择对比历史 ' + id)
  assert.equal(pick(baseId).props['aria-pressed'], false); assert.equal(pick(baseId).props.disabled, false)
  pick(baseId).props.onClick(); await nextTick(); text = textOf(root)
  assert.equal(pick(baseId).props['aria-pressed'], true); assert.equal(pick(baseId).props.disabled, false); assert.match(textOf(pick(baseId)), /^第1条 · 基准 base · 取消对比$/)
  assert.doesNotMatch(text, /当前尚未选择对比归档/); assert.match(text, /基准 base：.*5 版 \/ 对象 0/); assert.ok(text.includes(baseId)); assert.equal(buttons(root, /^对比所选两条历史自查$/)[0].props.disabled, true)
  // 基准单独已选时保存/版本阻塞：选择、取消和发起对比均禁用。
  config.compareBlocked = true; await nextTick(); assert.equal(pick(baseId).props.disabled, true); assert.equal(pick(currentId).props.disabled, true); assert.equal(buttons(root, /^对比所选两条历史自查$/)[0].props.disabled, true); assert.match(textOf(root), /当前正在保存、切换版本或执行其他受限操作，暂不能选择或发起历史对比；已加载历史列表仍保留。/)
  config.compareBlocked = false; await nextTick(); pick(currentId).props.onClick(); await nextTick(); text = textOf(root)
  assert.match(textOf(pick(baseId)), /^第1条 · 基准 base · 取消对比$/); assert.match(textOf(pick(currentId)), /^第2条 · 当前 current · 取消对比$/)
  assert.ok(text.includes('基准 base：') && text.includes('当前 current：')); assert.match(text, /已选满两条，可发起对比；如需更换，请点击某条“取消对比”后重选。当前选择不会修改任何归档或草稿。/)
  // 最多两项：第三条不可选，主对比按钮此时可用。
  assert.equal(pick(thirdId).props.disabled, true); assert.match(textOf(pick(thirdId)), /对比已满两项/); pick(thirdId).props.onClick(); await nextTick(); text = textOf(root); assert.match(text, /最多选择两条历史归档；请先取消一条已选记录，再选择另一条。同一条不能选为基准和当前两次。/); assert.equal(compareCalls.length, 0)
  // 取消会移除角色；再选同一ID不会重复，角色依顺序重排。
  pick(currentId).props.onClick(); await nextTick(); assert.match(textOf(pick(baseId)), /^第1条 · 基准 base · 取消对比$/); assert.equal(pick(thirdId).props.disabled, false, '取消一条后可选第三条'); pick(currentId).props.onClick(); await nextTick(); assert.match(textOf(pick(currentId)), /^第2条 · 当前 current · 取消对比$/)
  // 发起对比：请求期间禁用选择/取消/详情/刷新/开始自查，旧结果已清；主候选项仍未改变。
  const compareButton = buttons(root, /^对比所选两条历史自查$/)[0]; assert.equal(compareButton.props.disabled, false); compareButton.props.onClick(); await settle(4)
  assert.match(textOf(root), /正在只读对比所选两份历史自查归档/); assert.equal(compareCalls.length, 1); assert.equal(compareCalls[0].url, '/api/operator/filing-assistant/tasks/task-plan/deep-checks/compare'); assert.equal(compareCalls[0].method, 'POST'); assert.equal(compareCalls[0].url.includes('?'), false)
  assert.deepEqual(compareCalls[0].body, { baseCheckId: baseId, currentCheckId: currentId }); assert.deepEqual(Object.keys(compareCalls[0].body).sort(), ['baseCheckId', 'currentCheckId'])
  assert.equal(pick(baseId).props.disabled, true); assert.equal(pick(thirdId).props.disabled, true); assert.equal(buttons(root, /^刷新历史自查$/)[0].props.disabled, true); assert.equal(buttons(root, /^开始草稿深度自查$/)[0].props.disabled, true); assert.equal(byAria(root, '查看历史深度自查 ' + baseId + ' 详情').props.disabled, true); assert.equal(buttons(root, /^正在只读对比两份归档…$/)[0].props.disabled, true)
  release(); await settle(); text = textOf(root); assert.equal(compareCalls.length, 1); assert.equal(detailCalls.length, 0); assert.match(text, /历史自查对比 · 只读集合差异/)
  // 两个归档身份、时间/修订/对象/资源/摘要和 same* 限定。
  for (const fragment of [baseId, currentId, digestA, digestB, '基准 base（调用方指定的比较起点）', '当前 current（调用方指定的比较终点）', baseAt, currentAt, '资源版本 rv-base', '资源版本 rv-current', '平台第 5 版 · 对象序号 0', '平台第 6 版 · 对象序号 1']) assert.ok(text.includes(fragment), 'missing ' + fragment)
  assert.match(text, /修订：不同.*基准第 5 版 \/ 当前第 6 版.*跨修订对比：仅比较两份归档各自记录的问题ID，不能当作同版通过证明或当前有效结论。/)
  assert.match(text, /资源版本：不同.*基准 rv-base \/ 当前 rv-current.*不同资源版本：规则、字段或判断口径可能变化.*不是同版通过证明。/)
  assert.match(text, /不同对象：不能当作同对象修正结论。.*基准为对象序号 0，当前为对象序号 1.*即使 issueId 相同也不能据此认定某对象问题已改正。/)
  assert.match(text, /平台限制：两份归档对象不同，不能当作同对象修正结论。/) ; assert.match(text, /平台限制：存在uncomparable未参与其他分类。/)
  // coverage 两侧完整结构、状态、限制/缺口和平台限定口径。
  assert.match(text, /基准 base 覆盖 · 部分完成 · 覆盖不完整（非通过）/) ; assert.match(text, /已查 12 项 · 仍未解决 2 项 · 覆盖缺口 1 项 · 质量限制 1 项/) ; assert.match(text, /基准未覆盖附件扫描页/) ; assert.match(text, /定级报告\.docx.*附件第4页/) ; assert.match(text, /基准未启用文字质量模型授权/) ; assert.match(text, /基准材料提示原文/)
  assert.match(text, /当前 current 覆盖 · 执行完成 · 覆盖完整（非通过）/) ; assert.match(text, /已查 8 项 · 仍未解决 0 项 · 覆盖缺口 0 项 · 质量限制 0 项/) ; assert.match(text, /当前材料提示原文/) ; assert.match(text, /该侧归档覆盖不完整；本次未见问题不等于已核实改正/)
  for (const q of ['平台resolved口径：上次归档issueId本次未见不是已核实改正。','平台persisted口径：同一稳定ID两份都有，messageChanged仅比message原文。','平台固定提醒：只是两份历史归档集合差异，不是通过、验收、已修正证明或实时检查。','平台配对规则：仅唯一非空issueId精确配对，重复缺失不猜。']) assert.ok(text.includes(q), 'missing qualifier ' + q)
  // counts直接来自服务端；resolved/persisted(两例 messageChanged true/false)/added/uncomparable原始证据、定位、原因全部展示。
  assert.match(text, /resolved · 上次有、本次未见 · 1 项/) ; assert.match(text, /persisted · 两份归档仍有同一稳定ID · 2 项/) ; assert.match(text, /added · 本次有、上次未见 · 1 项/) ; assert.match(text, /uncomparable · 无法安全配对 · 3 条出现项/)
  for (const fragment of ['上次有本次未见：描述范围需核对','原归档证据：上次有本次未见：描述范围需核对','定位：表二 04 业务描述','原因：范围过窄','原归档建议：补充实际范围（不自动写值）','旧原文：仅内部人员','新原文：仅工作日内部人员','基准证据原句A','当前证据原句B','messageChanged = true','messageChanged=true：','只说明该文本变化，不表示其他字段不变，也不判断已修正','messageChanged = false','messageChanged=false：','原文相同：仍存在的数据项缺口','相同原文的证据C','本次新出现：对象范围待核对','新增证据原句D','重复编号原始问题一','缺失编号原始问题','缺失问题编号：上次或本次原归档问题编号为空，不能配对','（缺失或空）','重复问题编号：同一非空 issueId 在多条出现，全部不能猜配','编号缺失导致歧义：另一侧存在缺失编号条目，不能宣称上次已解决或本次新增','另一侧缺编号导致无法安全配对','原归档建议：补充实际范围（不自动写值）','原件原句／所需材料与证据位置','不能当作 resolved 或 added']) assert.ok(text.includes(fragment), 'missing result ' + fragment)
  assert.match(text, /平台对比计数 · 四组互不替代/)
  // 对比不自动改主候选：主区域仍是 idle、未读取详情；显式点击历史详情才加载只属用户动作。
  assert.match(text, /尚未执行本次深度自查/); assert.doesNotMatch(text, /归档绑定信息/); assert.equal(detailCalls.length, 0)
  byAria(root, '查看历史深度自查 ' + baseId + ' 详情').props.onClick(); await settle(); assert.equal(detailCalls.length, 1); text = textOf(root); assert.match(text, /归档绑定信息/) ; assert.match(text, /历史自查对比 · 只读集合差异/)
  // 取消/切换选择立即清空旧结果与角色，保留当前历史详情候选。
  pick(baseId).props.onClick(); await nextTick(); text = textOf(root); assert.doesNotMatch(text, /历史自查对比 · 只读集合差异/) ; assert.doesNotMatch(text, /当前尚未选择对比归档/) ; assert.match(text, /基准 base：.*6 版 \/ 对象 1/); assert.match(text, /归档绑定信息/) ; assert.match(textOf(pick(currentId)), /^第1条 · 基准 base · 取消对比$/) ; assert.equal(pick(thirdId).props.disabled, false); assert.equal(buttons(root, /^对比所选两条历史自查$/)[0].props.disabled, true)
  assert.deepEqual(prepared, [], '历史对比不保存/不调用预检闸门、不触发深度自查或模型') ; assert.equal(compareCalls.length, 1)
})

test('刷新历史或切换任务清空对比结果与选择；错误/503解密不可用不采用旧/部分结果且保留历史列表，手动重试成功', async t => {
  const Panel = await loadPanel(), renderer = makeRenderer(), root = host('main'), config = reactive({ taskId: 'task-plan', compareBlocked: false })
  const compareCalls = [], lists = []; let mode = 'success'
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    const text = String(url)
    if (text.includes('/tasks/task-other/deep-checks')) { lists.push(text); return Response.json({ items: [] }) }
    if (text.endsWith('/deep-checks/compare')) { compareCalls.push({ url: text, method: init.method, body: JSON.parse(init.body) }); if (mode === 'storage') return Response.json({ code: 'storage_unavailable', message: '历史归档解密密钥不可用' }, { status: 503 }); return Response.json(fixture()) }
    if (text.endsWith('/deep-checks')) { lists.push(text); return Response.json({ items: [currentSummary, baseSummary, thirdSummary] }) }
    throw new Error('unexpected ' + text)
  })
  renderer.render(h({ render: () => h(Panel, { guides, owner: 'owner-a', taskId: config.taskId, currentRevision: 7, selectedObjectIndex: 1, draftFingerprint: 'fp', prepare: async () => target, compareBlocked: config.compareBlocked, onBusy: () => {}, onLocate: () => {}, onRefreshResource: () => {} }) }), root); await settle()
  const pick = id => byAria(root, '选择对比历史 ' + id)
  const chooseBoth = async () => { pick(baseId).props.onClick(); await nextTick(); pick(currentId).props.onClick(); await nextTick() }
  await chooseBoth(); buttons(root, /^对比所选两条历史自查$/)[0].props.onClick(); await settle(); assert.match(textOf(root), /历史自查对比 · 只读集合差异/)
  // 刷新历史：立即清空选择与结果后GET新列表，原历史列表重新加载。
  buttons(root, /^刷新历史自查$/)[0].props.onClick(); await settle(); let text = textOf(root)
  assert.equal(lists.length, 2); assert.doesNotMatch(text, /历史自查对比 · 只读集合差异/) ; assert.doesNotMatch(text, /取消对比/) ; assert.match(text, /当前尚未选择对比归档（需恰好2条）。/) ; assert.match(text, /共加载 3 条历史归档/)
  // 错误：503存储/解密不可用不采用旧结果、不发部分数据，错误清楚且原历史列表仍在、选择保留可手动重试。
  await chooseBoth(); mode = 'storage'; buttons(root, /^对比所选两条历史自查$/)[0].props.onClick(); await settle(); text = textOf(root)
  assert.equal(compareCalls.length, 2); assert.match(text, /历史自查对比未完成/) ; assert.match(text, /平台存储或任一历史归档解密暂不可用，本次未取得完整对比、未采用部分结果；保留原历史列表并清除旧对比。请稍后手动重试，不把不可用当作没有遗留问题或已修正。/) ; assert.match(text, /原历史列表仍保留；未采用部分或旧对比结果/)
  assert.doesNotMatch(text, /历史自查对比 · 只读集合差异|上次有本次未见：描述范围需核对|本次新出现：对象范围待核对/) ; for (const id of [baseId, currentId, thirdId]) assert.ok(text.includes(id), '历史列表项保留 ' + id); assert.match(textOf(pick(baseId)), /^第1条 · 基准 base · 取消对比$/); assert.match(textOf(pick(currentId)), /^第2条 · 当前 current · 取消对比$/)
  mode = 'success'; buttons(root, /^重试只读对比$/)[0].props.onClick(); await settle(); text = textOf(root); assert.equal(compareCalls.length, 3); assert.deepEqual(compareCalls[2].body, compareCalls[1].body); assert.match(text, /历史自查对比 · 只读集合差异/); assert.doesNotMatch(text, /历史自查对比未完成/)
  // 切换任务：立即清空旧选择与结果，新任务列表失败/为空也不保留旧任务内容。
  config.taskId = 'task-other'; await nextTick(); text = textOf(root); assert.doesNotMatch(text, /历史自查对比 · 只读集合差异|取消对比|上次有本次未见：描述范围需核对/) ; await settle(); text = textOf(root); assert.match(text, /当前任务还没有已归档的历史深度自查/) ; assert.doesNotMatch(text, /历史自查对比 · 只读集合差异|取消对比/); assert.equal(lists.at(-1).includes('/tasks/task-other/deep-checks'), true)
  assert.equal(compareCalls.every(call => call.method === 'POST' && call.url.endsWith('/deep-checks/compare')), true, '对比只读 POST，无保存/写入/模型调用')
})

test('空四组/同修订同版本同对象展示：没有从上次继承的问题也不报通过、验收或已修正；仍显示同范围限定与原始计数', async t => {
  const Panel = await loadPanel(), renderer = makeRenderer(), root = host('main')
  t.mock.method(globalThis, 'fetch', async url => { const text = String(url); if (text.endsWith('/deep-checks/compare')) return Response.json(zeroFixture()); return Response.json({ items: [currentSummary, baseSummary] }) })
  renderer.render(h(Panel, { guides, owner: 'owner-a', taskId: 'task-plan', currentRevision: 7, selectedObjectIndex: 1, draftFingerprint: 'fp', prepare: async () => target, compareBlocked: false, onBusy: () => {}, onLocate: () => {}, onRefreshResource: () => {} }), root); await settle()
  byAria(root, '选择对比历史 ' + baseId).props.onClick(); await nextTick(); byAria(root, '选择对比历史 ' + currentId).props.onClick(); await nextTick(); buttons(root, /^对比所选两条历史自查$/)[0].props.onClick(); await settle()
  const text = textOf(root); assert.match(text, /历史自查对比 · 只读集合差异/); assert.match(text, /修订：相同.*基准第 5 版 \/ 当前第 5 版/) ; assert.match(text, /资源版本：相同.*基准 rv-base \/ 当前 rv-base/) ; assert.match(text, /对象相同：.*两侧均为对象序号 0.*不把历史对比当作当前对象的通过证明。/)
  assert.doesNotMatch(text, /不同对象：不能当作同对象修正结论。.*基准为对象序号/)
  assert.match(text, /resolved · 上次有、本次未见 · 0 项/) ; assert.match(text, /persisted · 两份归档仍有同一稳定ID · 0 项/) ; assert.match(text, /added · 本次有、上次未见 · 0 项/) ; assert.match(text, /uncomparable · 无法安全配对 · 0 条出现项/)
  for (const group of ['resolved 为 0：没有“上次有而本次未见”的条目；这不代表没有遗留问题或已经通过。','persisted 为 0：没有两侧都能按唯一稳定ID安全配对的条目；不代表问题已解决，无法安全配对的条目另见 uncomparable。','added 为 0：没有本次唯一ID在基准中未见的安全单侧条目；不代表没有新问题或通过。','uncomparable 为 0：没有因编号缺失/重复/歧义而无法安全分类的出现项；仍不是通过证明。']) assert.ok(text.includes(group), 'missing empty group ' + group)
  assert.match(text, /没有从上次继承的问题，也没有本次新增或无法配对的条目（四组均为0）。.*这只表示两份历史归档没有可比较的问题条目，不代表通过、验收、已修正、风险已清除或当前草稿没有问题。/)
})