import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { ApiError } from '../src/lib/api.ts'
import {
  DeepCheckCompareController, DeepCheckContractError, deepCheckCompareErrorMessage, normalizeDeepCheckCompareInput,
  requestTaskDeepCheckCompare, validateTaskDeepCheckCompare,
} from '../src/operator/assistant/platformDeepChecks.ts'

const baseId = 'aaaaaaaa-1111-4111-8111-111111111111', currentId = 'bbbbbbbb-2222-4222-8222-222222222222'
const digestA = 'a'.repeat(64), digestB = 'b'.repeat(64)
function evidence(quote, fileName = '1_备案表.docx') { return { attachmentId: 'deep-form', fileName, scopeId: 'scope-1', location: '表二第3行', quote, kind: 'text', highlightSnippet: quote.slice(0, 4), anchorRole: 'source', visualRegionId: 'vr-1', wordAnchor: { paragraph: 12, table: 1, row: 3, column: 2, tableIndex: 0, rawRow: 4, rawCol: 3 } } }
function issue(id, message, overrides = {}) { return { issueId: id, ruleId: 'R-DATA-01', code: 'scope_mismatch', field: 'form_t2_04_business_description', subject: '业务描述', place: '表二 04', kind: 'quality', status: 'unresolved', message, source: 'local_rule', expected: '实际校内用户', actual: '仅内部人员', wrong: '范围过窄', correct: '请核对并补充实际范围', evidence: [evidence('原归档原句：' + message)], ...overrides } }
function fixture(overrides = {}) {
  return { taskId: 'task-1', baseCheckId: baseId, currentCheckId: currentId, baseRevision: 5, currentRevision: 6,
    baseResourceVersion: 'rv-base', currentResourceVersion: 'rv-current', baseResultDigest: digestA, currentResultDigest: digestB,
    sameRevision: false, sameResourceVersion: false, sameObject: false, baseObjectIndex: 0, currentObjectIndex: 1,
    coverage: { base: { status: 'partial', gaps: [{ kind: 'unreviewed_scope', reason: '基准未覆盖历史附件扫描页', fileName: '定级报告.docx', location: '附件第4页' }], limitations: ['基准未启用文字质量模型授权'], reviewed: 12, unresolved: 2, materialNotice: '基准材料提示' },
      current: { status: 'complete', gaps: [], limitations: [], reviewed: 8, unresolved: 0, materialNotice: '当前材料提示' } },
    issues: {
      resolved: [issue('resolved-1', '基准旧问题：描述范围需核对')],
      persisted: [
        { issueId: 'persist-changed', base: issue('persist-changed', '旧原文：仅内部人员'), current: issue('persist-changed', '新原文：仅工作日内部人员', { evidence: [evidence('当前归档证据原文', '2_定级报告.docx')] }), messageChanged: true },
        { issueId: 'persist-same', base: issue('persist-same', '原文不变：仍存在的数据项缺口'), current: issue('persist-same', '原文不变：仍存在的数据项缺口'), messageChanged: false },
      ],
      added: [issue('added-1', '本次归档新出现的问题：对象范围待核对', { evidence: [evidence('本次新增问题证据原文', '1_备案表.docx')] })],
      uncomparable: [
        { side: 'base', reason: 'duplicate_issue_id', issueId: 'dup-1', issue: issue('dup-1', '重复编号的原始问题一') },
        { side: 'base', reason: 'missing_issue_id', issueId: '', issue: issue('', '缺失问题编号的原始问题') },
        { side: 'current', reason: 'ambiguous_due_to_missing_issue_id', issueId: 'ambig-1', issue: issue('ambig-1', '另一侧缺失编号导致无法安全配对的问题') },
      ],
    },
    counts: { resolved: 1, persisted: 2, added: 1, uncomparable: 3 },
    qualifiers: { resolvedMeaning: 'resolved 只表示上次归档的 issueId 本次未见，不是已核实改正。', persistedMeaning: 'persisted 只表示同一稳定 issueId 两份都有；messageChanged 仅表示 message 原文是否变化。', notPassProof: '本对比只是两份历史归档集合差异，不是通过、验收或已修正证明，也不是实时检查。', matchingRule: '仅唯一非空 issueId 精确配对；重复或缺失编号不猜配。' },
    limitations: ['两份归档对象不同，不能当作同对象修正结论。', '两份归档资源版本不同，规则或口径可能变化。', '基准归档覆盖不完整，未见不等于已修正。', '存在无法安全配对的 occurrence。'], ...overrides }
}
function fixtureZero() {
  const f = fixture(); f.sameRevision = true; f.currentRevision = 5; f.sameResourceVersion = true; f.currentResourceVersion = 'rv-base'; f.sameObject = true; f.currentObjectIndex = 0;
  f.coverage = { base: { status: 'complete', gaps: [], limitations: [], reviewed: 5, unresolved: 0 }, current: { status: 'complete', gaps: [], limitations: [], reviewed: 5, unresolved: 0 } }
  f.issues = { resolved: [], persisted: [], added: [], uncomparable: [] }; f.counts = { resolved: 0, persisted: 0, added: 0, uncomparable: 0 }; f.limitations = []; return f
}

test('对比输入严格仅两枚不同合法UUID，规范化小写；POST仅发送baseCheckId/currentCheckId精确body无query', async t => {
  assert.deepEqual(normalizeDeepCheckCompareInput({ baseCheckId: baseId.toUpperCase(), currentCheckId: currentId }), { baseCheckId: baseId, currentCheckId: currentId })
  for (const bad of [null, [], {}, { baseCheckId: baseId }, { currentCheckId: currentId }, { baseCheckId: baseId, currentCheckId: baseId.toUpperCase() }, { baseCheckId: baseId, currentCheckId: currentId, extra: true }, { baseCheckId: 'check-a', currentCheckId: currentId }, { baseCheckId: baseId + 'x', currentCheckId: currentId }, { baseCheckId: baseId, currentCheckId: 3 }]) {
    assert.throws(() => normalizeDeepCheckCompareInput(bad), DeepCheckContractError)
  }
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json(fixture()) })
  await requestTaskDeepCheckCompare('task /1', { baseCheckId: baseId.toUpperCase(), currentCheckId: currentId })
  assert.equal(calls.length, 1); assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task%20%2F1/deep-checks/compare'); assert.equal(calls[0].method, 'POST'); assert.equal(calls[0].url.includes('?'), false)
  assert.deepEqual(JSON.parse(calls[0].body), { baseCheckId: baseId, currentCheckId: currentId }); assert.deepEqual(Object.keys(JSON.parse(calls[0].body)).sort(), ['baseCheckId', 'currentCheckId'])
})

test('对比回执严格exact19字段：两侧身份/修订/对象/版本/摘要、same*一致性、完整coverage、四组原问题与消息标志、counts、限定语和限制', () => {
  const result = validateTaskDeepCheckCompare(fixture(), { taskId: 'task-1', baseCheckId: baseId, currentCheckId: currentId })
  assert.equal(Object.keys(result).length, 19); assert.equal(result.sameRevision, false); assert.equal(result.sameResourceVersion, false); assert.equal(result.sameObject, false); assert.equal(result.baseObjectIndex, 0); assert.equal(result.currentObjectIndex, 1)
  assert.equal(result.baseResultDigest, digestA); assert.equal(result.currentResultDigest, digestB); assert.equal(result.coverage.base.status, 'partial'); assert.equal(result.coverage.base.gaps[0].reason, '基准未覆盖历史附件扫描页'); assert.equal(result.coverage.base.limitations[0], '基准未启用文字质量模型授权'); assert.equal(result.coverage.base.reviewed, 12); assert.equal(result.coverage.base.unresolved, 2); assert.equal(result.coverage.current.status, 'complete'); assert.equal(result.coverage.current.materialNotice, '当前材料提示')
  assert.deepEqual(result.counts, { resolved: 1, persisted: 2, added: 1, uncomparable: 3 }); assert.equal(result.issues.resolved[0].message, '基准旧问题：描述范围需核对'); assert.equal(result.issues.resolved[0].evidence[0].quote, '原归档原句：基准旧问题：描述范围需核对'); assert.equal(result.issues.resolved[0].evidence[0].wordAnchor.paragraph, 12)
  assert.equal(result.issues.persisted[0].messageChanged, true); assert.equal(result.issues.persisted[0].base.message, '旧原文：仅内部人员'); assert.equal(result.issues.persisted[0].current.message, '新原文：仅工作日内部人员'); assert.equal(result.issues.persisted[0].base.evidence[0].fileName, '1_备案表.docx'); assert.equal(result.issues.persisted[0].current.evidence[0].quote, '当前归档证据原文'); assert.equal(result.issues.persisted[1].messageChanged, false)
  assert.equal(result.issues.added[0].issueId, 'added-1'); assert.equal(result.issues.uncomparable.map(item => item.reason).join(','), 'duplicate_issue_id,missing_issue_id,ambiguous_due_to_missing_issue_id'); assert.equal(result.issues.uncomparable[1].issueId, ''); assert.equal(result.issues.uncomparable[1].issue.issueId, ''); assert.equal(result.issues.uncomparable[1].issue.evidence[0].quote, '原归档原句：缺失问题编号的原始问题')
  assert.match(result.qualifiers.notPassProof, /不是通过、验收或已修正证明/); assert.equal(result.limitations.length, 4)
  const zero = validateTaskDeepCheckCompare(fixtureZero(), { taskId: 'task-1', baseCheckId: baseId, currentCheckId: currentId })
  assert.equal(zero.sameRevision, true); assert.equal(zero.sameResourceVersion, true); assert.equal(zero.sameObject, true); assert.deepEqual(zero.issues, { resolved: [], persisted: [], added: [], uncomparable: [] }); assert.deepEqual(zero.counts, { resolved: 0, persisted: 0, added: 0, uncomparable: 0 }); assert.deepEqual(zero.limitations, [])
  const mutate = fn => { const raw = structuredClone(fixture()); fn(raw); return raw }
  const bad = [
    fixture({ passed: true }), fixture({ baseCreatedAt: '2026-12-18T00:00:00Z' }), fixture({ baseCheckId: baseId.toUpperCase() }), mutate(r => { r.currentCheckId = baseId }), mutate(r => { r.baseCheckId = currentId; r.currentCheckId = baseId }), fixture({ taskId: 'other' }),
    mutate(r => { r.sameRevision = true }), mutate(r => { r.sameResourceVersion = true }), mutate(r => { r.sameObject = true }), mutate(r => { r.sameObject = 'false' }), fixture({ baseRevision: 0 }), fixture({ currentObjectIndex: -1 }), fixture({ baseResourceVersion: '' }), fixture({ baseResultDigest: 'A'.repeat(64) }), fixture({ currentResultDigest: 'z'.repeat(64) }),
    mutate(r => { r.coverage.base.status = 'complete' }), mutate(r => { r.coverage.current.unresolved = 9 }), mutate(r => { r.coverage.base.gaps = 'none' }), mutate(r => { r.coverage.base.limitations = 'x' }), mutate(r => { delete r.coverage.current }), mutate(r => { r.coverage.extra = {} }),
    mutate(r => { delete r.issues.uncomparable }), mutate(r => { r.issues.passed = [] }), mutate(r => { r.issues.resolved[0].unexpected = true }), mutate(r => { r.issues.added[0].evidence[0].rawBytes = 'x' }), mutate(r => { r.issues.resolved[0].issueId = '' }),
    mutate(r => { r.issues.persisted[0].base.issueId = 'other' }), mutate(r => { r.issues.persisted[0].messageChanged = false }), mutate(r => { r.issues.persisted[1].messageChanged = true }), mutate(r => { r.issues.persisted[1].messageChanged = 'false' }), mutate(r => { r.issues.persisted[0].previousMessage = 'old' }), mutate(r => { r.issues.persisted[0].base.message = '' }),
    mutate(r => { r.issues.uncomparable[0].reason = 'maybe_same' }), mutate(r => { r.issues.uncomparable[0].side = 'both' }), mutate(r => { r.issues.uncomparable[0].issueId = 'other' }), mutate(r => { r.issues.uncomparable[1].issueId = 'not-empty' }), mutate(r => { r.issues.uncomparable[2].issue.issueId = '' }), mutate(r => { r.issues.uncomparable[1].issue.issueId = 'x' }), mutate(r => { r.issues.uncomparable.push('x') }),
    fixture({ counts: { resolved: 0, persisted: 2, added: 1, uncomparable: 3 } }), fixture({ counts: { resolved: 1, persisted: 2, added: 1 } }), mutate(r => { r.counts.extra = 0 }), mutate(r => { r.counts.added = '1' }),
    mutate(r => { r.qualifiers.notPassProof = '' }), mutate(r => { delete r.qualifiers.matchingRule }), mutate(r => { r.qualifiers.passProof = '通过' }), fixture({ limitations: 'none' }), fixture({ limitations: ['ok', 1] }), mutate(r => { delete r.baseRevision }), mutate(r => { r.extra = true }),
  ]
  for (const raw of bad) assert.throws(() => validateTaskDeepCheckCompare(raw, { taskId: 'task-1', baseCheckId: baseId, currentCheckId: currentId }), DeepCheckContractError)
})

test('只读对比控制器：loading清旧结果→ready发布；非法/400/401/403/404/503解密/429/5xx/网络/畸形全不采用部分结果且不自动重试', async () => {
  const states = [], calls = []
  let release; const controller = new DeepCheckCompareController({ taskId: () => 'task-1', onState: state => states.push(state), compare: async (taskId, input, signal) => { calls.push({ taskId, input, signal }); return await new Promise(resolve => { release = () => resolve(fixture()) }) } })
  const pending = controller.compare(baseId.toUpperCase(), currentId); await Promise.resolve()
  assert.equal(calls.length, 1); assert.deepEqual(calls[0].input, { baseCheckId: baseId, currentCheckId: currentId }); assert.equal(calls[0].taskId, 'task-1'); assert.equal(calls[0].signal instanceof AbortSignal, true)
  assert.equal(states.some(state => state.phase === 'loading' && state.busy && state.result === undefined), true); release(); const result = await pending; assert.ok(result); assert.equal(states.at(-1).phase, 'ready'); assert.equal(states.at(-1).busy, false); assert.equal(states.at(-1).result.counts.persisted, 2); assert.equal(states.at(-1).error, '')
  const invalid = new DeepCheckCompareController({ taskId: () => 'task-1', compare: async () => { throw new Error('must not request') } }); assert.equal(await invalid.compare(baseId, baseId.toUpperCase()), null); assert.equal(invalid.snapshot().phase, 'error'); assert.equal(invalid.snapshot().result, undefined); assert.match(invalid.snapshot().error, /不能将同一条历史深度自查选为基准和当前两次/)
  const invalidStates = []; const inputBad = new DeepCheckCompareController({ taskId: () => 'task-1', onState: state => invalidStates.push(state), compare: async () => { throw new Error('must not request') } }); assert.equal(await inputBad.compare(baseId, baseId.toUpperCase()), null); assert.equal(invalidStates.at(-1).phase, 'error'); assert.equal(invalidStates.at(-1).result, undefined); assert.match(invalidStates.at(-1).error, /不能将同一条历史深度自查选为基准和当前两次/); assert.match(invalidStates.at(-1).error, /未改动历史归档或当前候选/)
  const cases = [
    [new ApiError(400, 'invalid_input', 'bad'), /未接受深度自查历史对比请求.*未执行对比、未取得结果.*重新选择两条不同归档/],
    [new ApiError(401, 'authentication_required', 'auth'), /登录状态已失效.*未取得.*历史归档仍保留/],
    [new ApiError(403, 'permission_denied', 'denied'), /无权对该任务执行深度自查历史对比.*不显示为没有差异或已修正/],
    [new ApiError(404, 'not_found', 'missing'), /任务或任一深度自查归档不存在、已失效.*不披露具体哪条不存在.*未取得对比.*历史列表保留/],
    [new ApiError(503, 'storage_unavailable', 'decrypt'), /平台存储或任一历史归档解密暂不可用.*未取得完整对比、未采用部分结果.*保留原历史列表并清除旧对比.*不把不可用当作没有遗留问题或已修正/],
    [new ApiError(429, 'rate_limited', 'busy'), /服务正忙.*未采用部分结果.*不把繁忙当没有差异或已通过/],
    [new ApiError(500, 'internal', 'failed'), /暂时无法读取或比较.*未采用部分结果.*不显示为通过或已修正/],
    [new TypeError('network'), /无法连接平台或未取得完整对比回执.*未采用部分结果.*不把网络失败当作没有差异/],
  ]
  for (const [error, pattern] of cases) {
    let count = 0; const s = new DeepCheckCompareController({ taskId: () => 'task-1', compare: async () => { count++; throw error } }); assert.equal(await s.compare(baseId, currentId), null); assert.match(deepCheckCompareErrorMessage(error), pattern); count = 0
    const states2 = []; const c2 = new DeepCheckCompareController({ taskId: () => 'task-1', onState: state => states2.push(state), compare: async () => { count++; throw error } }); assert.equal(await c2.compare(baseId, currentId), null); assert.equal(count, 1); assert.equal(states2.at(-1).phase, 'error'); assert.equal(states2.at(-1).busy, false); assert.equal(states2.at(-1).result, undefined); assert.match(states2.at(-1).error, pattern)
  }
  const malformed = new DeepCheckCompareController({ taskId: () => 'task-1', compare: async () => fixture({ counts: { resolved: 0, persisted: 2, added: 1, uncomparable: 3 } }) }); assert.equal(await malformed.compare(baseId, currentId), null); assert.equal(malformed.snapshot().result, undefined)
})

test('任务切换/清空会中止在途对比并丢弃旧结果；对比与主深度自查控制器/候选相互独立', async () => {
  let resolveOld; const states = []; const c = new DeepCheckCompareController({ taskId: () => 'task-1', onState: state => states.push(state), compare: async () => await new Promise(resolve => { resolveOld = resolve }) })
  const pending = c.compare(baseId, currentId); await Promise.resolve(); assert.equal(states.at(-1).phase, 'loading'); c.attachTask(); assert.equal(states.at(-1).phase, 'idle'); assert.equal(states.at(-1).result, undefined); assert.equal(states.at(-1).error, '')
  resolveOld(fixture()); assert.equal(await pending, null); assert.equal(states.at(-1).phase, 'idle', '迟到对比响应不能写回已切换上下文'); assert.equal(states.at(-1).result, undefined)
  const ok = new DeepCheckCompareController({ taskId: () => 'task-1', compare: async () => fixture() }); assert.ok(await ok.compare(baseId, currentId)); assert.equal(ok.snapshot().phase, 'ready'); ok.attachTask(); assert.equal(ok.snapshot().phase, 'idle'); assert.equal(ok.snapshot().result, undefined)
})

test('接线：面板仅从服务器历史选最多两项并禁用保存/版本/加载；只读独立展示结果，刷新历史/切换任务清空对比与选择，不写草稿风险或重算配对', () => {
  const panel = readFileSync(new URL('../src/operator/assistant/DeepCheckPanel.vue', import.meta.url), 'utf8'), wb = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8'), client = readFileSync(new URL('../src/operator/assistant/platformDeepChecks.ts', import.meta.url), 'utf8'), result = readFileSync(new URL('../src/operator/assistant/DeepCheckCompareResult.vue', import.meta.url), 'utf8'), compared = readFileSync(new URL('../src/operator/assistant/DeepCheckComparedIssue.vue', import.meta.url), 'utf8')
  assert.match(panel, /new DeepCheckCompareController\(\{ taskId: \(\) => props\.taskId \|\| null/); assert.match(panel, /const compareDisabled = computed\(\(\) => !!props\.compareBlocked \|\| !props\.taskId \|\| readOnlyBusy\.value \|\| historyState\.value\.loading \|\| historyState\.value\.loadingMore \|\| compareState\.value\.busy\)/)
  assert.match(panel, /else if \(compareSelection\.value\.length >= 2\) \{ compareNotice\.value = '最多选择两条历史归档/); assert.match(panel, /compareSelection\.value = \[\.\.\.compareSelection\.value, item\.checkId\]/); assert.match(panel, /compareController\.attachTask\(\)\n\}/)
  assert.match(panel, /await compareController\.compare\(compareSelection\.value\[0\]!, compareSelection\.value\[1\]!\)/); assert.match(panel, /function refreshHistory\(\) \{ if \(readOnlyBusy\.value \|\| compareState\.value\.busy\) return; resetCompareState\(\); void controller\.refreshHistory\(\) \}/); assert.match(panel, /const readOnlyBusy = computed\(\(\) => mainBusy\.value \|\| jobState\.value\.phase === 'fetching_result'\)/); assert.doesNotMatch(panel.slice(panel.indexOf('function startCheck()'), panel.indexOf('function cancelCheck()')), /resetCompareState\(|controller\.runCheck/)
  assert.match(panel, /controller\.attachTask\(\); jobController\.attachTask\(\); resetCompareState\(\)/); assert.match(panel, /onScopeDispose\(\(\) => \{ jobController\.dispose\(\); controller\.dispose\(\); compareController\.dispose\(\)/) ; assert.match(panel, /if \(compareSelection\.value\.some\(id => !ids\.has\(id\)\)\) resetCompareState\(\)/); assert.match(panel, /<DeepCheckCompareResult v-else-if="compareState\.phase === 'ready' && compareState\.result"/)
  assert.match(panel, /原历史列表仍保留；未采用部分或旧对比结果/); assert.match(panel, /正在只读对比所选两份历史自查归档/); assert.match(panel, /不会改变当前查看的历史详情候选/)
  assert.match(panel, /:disabled="compareDisabled \|\| \(selectedRole\(item\.checkId\) === '' && compareSelection\.length >= 2\)"/); assert.match(panel, /:aria-label="'选择对比历史 ' \+ item\.checkId"/)
  assert.match(wb, /:compare-blocked="taskSaveState\.phase === 'saving' \|\| taskSaveState\.phase === 'dirty' \|\| taskSaveState\.phase === 'conflict' \|\| taskBusy === 'version' \|\| taskBusy === 'open' \|\| factConfirmHold \|\| resourceRefreshHold"/)
  assert.match(result, /不同对象：不能当作同对象修正结论/); assert.match(result, /跨修订对比：仅比较两份归档各自记录的问题ID，不能当作同版通过证明/); assert.match(result, /不同资源版本：规则、字段或判断口径可能变化.*不是同版通过证明/); assert.match(result, /platform|r\.counts\.resolved|r\.counts\.persisted|r\.counts\.added|r\.counts\.uncomparable/)
  assert.match(result, /不代表核实已改正/); assert.match(result, /messageChanged=true：.*只说明该文本变化，不表示其他字段不变，也不判断已修正/); assert.match(result, /没有从上次继承的问题.*不代表通过、验收、已修正/); assert.match(result, /DeepCheckComparedIssue/); assert.match(result, /不能当作 resolved 或 added/)
  assert.match(compared, /原件原句／所需材料与证据位置/); assert.match(compared, /问题所在／原因/); assert.match(compared, /<strong>定位：<\/strong>/); assert.match(compared, /建议／纠正提示（原归档）/); assert.match(compared, /仅只读展示，不表示已核实、已修正或应自动改值/)
  assert.match(client, /TASKS \+ '\/' \+ encodeURIComponent\(taskId\) \+ '\/deep-checks\/compare'/); assert.match(client, /validateTaskDeepCheckCompare\(raw, \{ taskId, \.\.\.input \}\)/)
  const compareSlice = client.slice(client.indexOf('export class DeepCheckCompareController'), client.indexOf('export type DeepCheckFailureKind'))
  assert.doesNotMatch(compareSlice, /savePlatformTask|applyTaskImport|restoreAndLoadTask|requestTaskDeepCheck\(|setTimeout|setInterval|localStorage|issueId ===|reduce\(/)
})
