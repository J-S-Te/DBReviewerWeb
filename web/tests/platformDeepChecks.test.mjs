import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { ApiError } from '../src/lib/api.ts'
import { CheckBlockedError } from '../src/operator/assistant/platformChecks.ts'
import {
  DEEP_CHECK_HISTORY_DEFAULT_LIMIT, DEEP_CHECK_HISTORY_MAX_LIMIT, DeepCheckContractError, PlatformDeepCheckController, deepCheckEvidenceLocation,
  deepCheckFailure, deepCheckGapLocation, deepCheckHistoryErrorMessage, deepCheckIssueField, deepCheckListQuery, getTaskDeepCheck,
  listTaskDeepChecks, requestTaskDeepCheck, validateTaskDeepCheck, validateTaskDeepCheckListPage, validateTaskDeepCheckSummary,
} from '../src/operator/assistant/platformDeepChecks.ts'
import { quotaExceededMessage } from '../src/operator/assistant/platformQuotas.ts'

const checkId = '99999999-1111-4111-8111-111111111111'
const target = { taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', extraSheets: 1 }
const evidence = { attachmentId: 'deep-filing-form', fileName: '1_网络安全等级保护备案表.docx', scopeId: 'scope-1', location: '表二第3行',
  quote: '仅在工作日提供给内部人员', kind: 'text', highlightSnippet: '内部人员', anchorRole: 'source', visualRegionId: 'vr-1',
  wordAnchor: { paragraph: 12, table: 1, row: 3, column: 2, tableIndex: 0, rawRow: 4, rawCol: 3 } }
function rawCheck(overrides = {}) {
  const partial = overrides.status === 'partial' || overrides.status === undefined
  return { checkId, kind: 'deep_check', taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1',
    inputDigest: 'a'.repeat(64), resultDigest: 'b'.repeat(64), status: partial ? 'partial' : 'complete',
    coverage: partial ? { status: 'partial', gaps: [{ kind: 'unreviewed_scope', reason: '未覆盖历史附件扫描页', attachmentId: 'deep-report', fileName: '2_定级报告.docx', scopeId: 'scope-2', location: '附件第4页' }],
      limitations: ['未启用文字质量模型授权', '未启用图像模型授权'], reviewed: 12, unresolved: 2, materialNotice: '仅核对平台导出的本次双件草稿' }
      : { status: 'complete', gaps: [], limitations: [], reviewed: 8, unresolved: 0 },
    conclusions: [{ id: 'c1', domain: 'data', domainLabel: '承载数据', title: '数据描述范围', conclusion: '数据类别描述需人工复核', reason: '正文与表六范围不一致', change: '建议补充数据范围', ruleIds: ['R-DATA-01'], sources: ['local'], evidence: [evidence] }],
    issues: [{ issueId: 'i1', ruleId: 'R-DATA-01', code: 'scope_mismatch', field: 'form_t2_04_business_description', subject: '业务描述', place: '表二 04',
      kind: 'quality', status: 'unresolved', message: '服务对象描述与实际范围不一致', source: 'local_rule', expected: '实际校内用户', actual: '仅内部人员', wrong: '范围过窄', correct: '请补充师生及校外访问范围', evidence: [evidence] }],
    createdAt: '2026-12-18T12:00:00Z', ...overrides }
}

test('深度自查响应严格校验只读归档、修订/对象/资源绑定、状态与覆盖计数，不把不完整当通过', () => {
  const verified = validateTaskDeepCheck(rawCheck(), target)
  assert.equal(verified.kind, 'deep_check'); assert.equal(verified.status, 'partial'); assert.equal(verified.coverage.status, 'partial')
  assert.equal(verified.coverage.reviewed, 12); assert.equal(verified.coverage.unresolved, 2)
  assert.equal(verified.coverage.gaps[0].kind, 'unreviewed_scope'); assert.equal(verified.coverage.limitations.length, 2)
  assert.equal(verified.issues[0].correct, '请补充师生及校外访问范围'); assert.equal(verified.issues[0].evidence[0].wordAnchor.paragraph, 12)
  assert.equal(verified.conclusions[0].ruleIds[0], 'R-DATA-01')
  const complete = validateTaskDeepCheck(rawCheck({ status: 'complete', coverage: rawCheck({ status: 'complete' }).coverage, conclusions: [], issues: [] }), target)
  assert.equal(complete.status, 'complete'); assert.deepEqual(complete.issues, []); assert.deepEqual(complete.conclusions, [])
  const archived = validateTaskDeepCheck(rawCheck({ revision: 4, objectIndex: 0 }), { taskId: 'task-1', checkId })
  assert.equal(archived.revision, 4); assert.equal(archived.objectIndex, 0, 'GET旧归档不要求当前修订/对象')
  const badCases = [
    [rawCheck({ kind: 'preflight' }), /类型/], [rawCheck({ taskId: 'other' }), /其他任务/],
    [rawCheck({ revision: 4 }), /不是本次已保存修订/], [rawCheck({ objectIndex: 0 }), /不是本次请求的定级对象/],
    [rawCheck({ resourceVersion: 'rv-old' }), /资源版本与本次任务不一致/], [rawCheck({ inputDigest: 'ABC' }), /输入摘要/],
    [rawCheck({ resultDigest: 'g'.repeat(64) }), /结果摘要/], [rawCheck({ status: 'failed' }), /执行状态/],
    [rawCheck({ coverage: { ...rawCheck().coverage, status: 'complete' } }), /覆盖状态与执行状态/],
    [rawCheck({ status: 'complete', coverage: { ...rawCheck().coverage, status: 'complete' } }), /完整覆盖状态与缺口/],
    [rawCheck({ coverage: { ...rawCheck().coverage, unresolved: 13 } }), /未解决数量/],
    [rawCheck({ coverage: { ...rawCheck().coverage, reviewed: -1 } }), /已查数量/],
    [rawCheck({ issues: [{ ...rawCheck().issues[0], message: '' }] }), /问题说明/],
    [rawCheck({ issues: [{ ...rawCheck().issues[0], evidence: [{ ...evidence, pdfAnchor: 'raw' }] }] }), /未知字段/],
    [rawCheck({ unexpected: true }), /未知字段/], [rawCheck({ createdAt: 'not-date' }), /检查时间/],
  ]
  for (const [bad, pattern] of badCases) assert.throws(() => validateTaskDeepCheck(bad, target), err => err instanceof DeepCheckContractError && pattern.test(err.message))
  assert.match(deepCheckEvidenceLocation(evidence), /备案表.*第3页|备案表.*表二第3行.*word/i)
  assert.match(deepCheckEvidenceLocation(evidence), /Word 段落 12.*行 4.*列 3/)
  assert.match(deepCheckGapLocation(rawCheck().coverage.gaps[0]), /定级报告\.docx.*附件第4页/)
  const guides = new Map([['form_t2_04_business_description', { fieldId: 'form_t2_04_business_description', section: '表二 04 业务描述' }], ['form_t1_01_unit_name', { fieldId: 'form_t1_01_unit_name', section: '表一 统一社会信用代码' }]])
  assert.equal(deepCheckIssueField(verified.issues[0], guides, 1, 1).section, '表二 04 业务描述')
  assert.equal(deepCheckIssueField(verified.issues[0], guides, 1, 0), undefined, '对象不一致不允许定位当前对象')
  assert.equal(deepCheckIssueField({ ...verified.issues[0], field: 'unknown_field' }, guides, 1, 1), undefined)
})

test('POST/GET只访问 deep-checks 端点，POST 仅发 expectedRevision/objectIndex，GET 无 query', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json(rawCheck(), { status: init.method === 'POST' ? 201 : 200 }) })
  await requestTaskDeepCheck('task /1', { expectedRevision: 5, objectIndex: 1 })
  await getTaskDeepCheck('task /1', checkId)
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task%20%2F1/deep-checks'); assert.equal(calls[0].method, 'POST')
  assert.deepEqual(JSON.parse(calls[0].body), { expectedRevision: 5, objectIndex: 1 }); assert.deepEqual(Object.keys(JSON.parse(calls[0].body)).sort(), ['expectedRevision', 'objectIndex'])
  assert.equal(calls[1].url, '/api/operator/filing-assistant/tasks/task%20%2F1/deep-checks/' + checkId); assert.equal(calls[1].method, 'GET')
  assert.equal(calls[1].url.includes('?'), false)
})

function setup(overrides = {}) {
  const states = [], calls = { prepare: 0, run: [], get: [], list: [] }
  let runImpl = overrides.run ?? (async () => rawCheck(overrides.response))
  let getImpl = overrides.get ?? (async () => rawCheck(overrides.response))
  let listImpl = overrides.list ?? (async () => ({ items: [] }))
  const controller = new PlatformDeepCheckController({
    taskId: () => typeof overrides.taskId === 'function' ? overrides.taskId() : overrides.taskId ?? null,
    prepare: async () => { calls.prepare++; if (overrides.prepareError) throw overrides.prepareError; return overrides.target ?? target },
    onState: state => states.push(state),
    runCheck: async (taskId, input, signal) => { calls.run.push({ taskId, input, signal }); return await runImpl(taskId, input, signal) },
    getCheck: async (taskId, id, signal) => { calls.get.push({ taskId, id, signal }); return await getImpl(taskId, id, signal) },
    listChecks: async (taskId, query, signal) => { calls.list.push({ taskId, query, signal }); return await listImpl(taskId, query, signal) },
  })
  return { controller, states, calls, setRun(fn) { runImpl = fn }, setGet(fn) { getImpl = fn }, setList(fn) { listImpl = fn } }
}

test('启动必须先过保存闸门；成功同步归档绑定修订/对象/资源与来源草稿，只发一次 POST 不写任务或风险', async () => {
  const s = setup(); assert.equal(s.states[0].phase, 'idle')
  assert.equal(await s.controller.runCheck('draft-fp-1'), true)
  assert.equal(s.calls.prepare, 1); assert.equal(s.calls.run[0].taskId, 'task-1')
  assert.deepEqual(s.calls.run[0].input, { expectedRevision: 5, objectIndex: 1 }); assert.equal(s.calls.run[0].signal instanceof AbortSignal, true)
  assert.equal(s.calls.get.length, 0, '同步POST成功不轮询GET')
  assert.equal(s.states.at(-1).phase, 'ready'); assert.equal(s.states.at(-1).origin, 'live'); assert.equal(s.states.at(-1).checkedDraftFingerprint, 'draft-fp-1')
  assert.equal(s.states.at(-1).result.revision, 5); assert.equal(s.states.at(-1).result.objectIndex, 1)
  assert.equal(s.states.some(state => state.phase === 'preparing' && state.busy), true)
  assert.equal(s.states.some(state => state.phase === 'running' && state.busy && !state.result), true, '运行中不显示旧结果为本次')
  // 保存闸门拒绝：冲突/未保存/不可用均不得发 POST。
  for (const error of [new CheckBlockedError('当前任务存在版本冲突，未启动检查。', 'conflict'), new CheckBlockedError('保存失败', 'save_failed'), new CheckBlockedError('无任务', 'no_task')]) {
    const blocked = setup({ prepareError: error }); assert.equal(await blocked.controller.runCheck('fp'), false)
    assert.equal(blocked.calls.run.length, 0); assert.equal(blocked.states.at(-1).busy, false); assert.equal(blocked.states.at(-1).result, undefined)
    assert.equal(['blocked', 'error'].includes(blocked.states.at(-1).phase), true); assert.equal(blocked.states.at(-1).failureKind === 'blocked' || blocked.states.at(-1).failureKind === 'conflict', true)
  }
})
test('失败、超时、不可用、配额上限都分类显示且绝不给旧结果或通过；技术/协议失败不当作已修正', async () => {
  const cases = [
    [new ApiError(504, 'reviewer_timeout', '审核服务响应超时'), 'timeout', 'error', /超时.*未取得可信结果.*不会显示为完成、通过或已修正/],
    [new ApiError(503, 'reviewer_unavailable', '审核服务不可用'), 'unavailable', 'error', /不可用.*未执行完成.*没有可信结果.*不会显示为通过或已修正/],
    [new ApiError(502, 'reviewer_failed', '审核服务异常'), 'failed', 'error', /技术失败或返回无效结果.*不会把失败或技术缺口显示为通过、完成或已修正/],
    [new ApiError(400, 'invalid_input', 'invalid'), 'invalid', 'error', /请求或草稿结构无效.*未完成、未保存检查记录.*不会显示为通过/],
    [new ApiError(409, 'revision_conflict', 'conflict', { currentRevision: 6 }), 'conflict', 'error', /版本已变化.*本次深度自查未完成.*不沿用旧结论/],
    [new ApiError(409, 'quota_exceeded', '平台配额已用尽', { code: 'quota_exceeded', dimension: 'deep_checks', limit: 100 }), 'quota', 'error', /深度自查归档数量已达上限（100 条）.*未执行完成.*未保存新的检查记录.*不支持自动清理/],
    [new TypeError('network down'), 'unavailable', 'error', /无法连接平台或未取得完整响应.*未确认.*不显示为完成、通过或已修正.*不保证未产生归档/],
    [new DeepCheckContractError('深度自查结果格式无效'), 'invalid', 'error', /结果格式无效.*没有可信检查结论.*不显示为通过或已修正/],
  ]
  for (const [error, kind, phase, pattern] of cases) {
    const s = setup({ run: async () => { throw error } }); assert.equal(await s.controller.runCheck('fp'), false)
    const state = s.states.at(-1); assert.equal(state.failureKind, kind); assert.equal(state.phase, phase); assert.equal(state.busy, false); assert.equal(state.result, undefined)
    assert.match(state.error, pattern); assert.equal(s.calls.run.length, 1)
  }
  assert.match(quotaExceededMessage(cases[5][0]), /deep_checks|深度自查归档数量已达上限（100 条）/)
})

test('取消等待立刻显示已取消且不把响应当结果；之后可重新手动发起新的独立检查', async () => {
  let rejectFirst
  const s = setup({ run: () => new Promise((resolve, reject) => { rejectFirst = reject }) })
  const pending = s.controller.runCheck('fp-old')
  for (let i = 0; i < 4; i++) await Promise.resolve()
  assert.equal(s.states.at(-1).phase, 'running'); assert.equal(s.states.at(-1).busy, true)
  s.controller.cancel()
  assert.equal(s.states.at(-1).phase, 'canceled'); assert.equal(s.states.at(-1).busy, false); assert.equal(s.states.at(-1).result, undefined)
  assert.match(s.states.at(-1).error, /已取消等待.*平台可能仍在处理.*不会显示为完成、通过或已修正/)
  assert.equal(s.states.at(-1).result, undefined)
  rejectFirst(Object.assign(new Error('aborted'), { name: 'AbortError' })); assert.equal(await pending, false)
  assert.equal(s.states.at(-1).phase, 'canceled', '迟到中止不覆盖取消状态')
  s.setRun(async () => rawCheck()); assert.equal(await s.controller.runCheck('fp-new'), true)
  assert.equal(s.calls.run.length, 2); assert.equal(s.states.at(-1).checkedDraftFingerprint, 'fp-new')
})

test('GET 仅重读不可变归档并标明 archive 来源，不充当本次新检查；切任务清空结果', async () => {
  const s = setup({ response: { revision: 3, status: 'complete', coverage: rawCheck({ status: 'complete' }).coverage } })
  assert.equal(await s.controller.loadArchived('task-1', checkId), true)
  assert.equal(s.calls.prepare, 0); assert.equal(s.calls.run.length, 0); assert.equal(s.calls.get.length, 1)
  assert.equal(s.states.at(-1).phase, 'ready'); assert.equal(s.states.at(-1).origin, 'archive'); assert.equal(s.states.at(-1).checkedDraftFingerprint, undefined)
  assert.equal(s.states.at(-1).result.revision, 3); assert.equal(s.calls.get[0].id, checkId)
  s.setGet(async () => rawCheck({ taskId: 'other' })); assert.equal(await s.controller.loadArchived('task-1', checkId), false)
  assert.equal(s.states.at(-1).result, undefined); assert.equal(s.states.at(-1).phase, 'error'); assert.match(s.states.at(-1).error, /其他任务|不属于本次/)
  s.controller.attachTask(); assert.equal(s.states.at(-1).phase, 'idle'); assert.equal(s.states.at(-1).result, undefined)
})

test('工作台注册独立深度自查入口，接保存闸门/草稿指纹/定位/忙碌锁；模块与面板没有草稿、风险或正式案件写入', () => {
  const workbench = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
  const panel = readFileSync(new URL('../src/operator/assistant/DeepCheckPanel.vue', import.meta.url), 'utf8')
  const client = readFileSync(new URL('../src/operator/assistant/platformDeepChecks.ts', import.meta.url), 'utf8')
  assert.match(workbench, /import DeepCheckPanel from '.\/DeepCheckPanel.vue'/)
  assert.match(workbench, /deepcheck: '草稿深度自查'/)
  assert.match(workbench, /\['grade', 'ocr', 'selfcheck', 'deepcheck'\]/)
  assert.match(workbench, /<DeepCheckPanel v-else-if="tool === 'deepcheck'"/)
  assert.match(workbench, /:draft-fingerprint="draftFingerprint" :prepare="platformCheckTarget"/)
  assert.match(workbench, /@busy="deepCheckBusy = \$event" @locate="locateDeepCheck"/)
  assert.match(workbench, /if \(tool\.value === 'deepcheck' && deepCheckBusy\.value\) return/)
  assert.match(workbench, /const draftFingerprint = computed\(\(\) => contentFingerprint\(batchSnapshot\(batch\.value\)\)\)/)
  assert.match(workbench, /function locateDeepCheck\(fieldId: string\)[\s\S]*?if \(!guideIndex\.value\.has\(fieldId\)\) return[\s\S]*?jump\(fieldId\)/)
  assert.match(panel, /prepare: \(\) => props\.prepare\(\)/)
  assert.match(panel, /new PlatformDeepCheckJobsController\(/)
  assert.match(panel, /void jobController\.submitJob\(props\.draftFingerprint\)/)
  assert.doesNotMatch(panel, /controller\.runCheck\(|controller\.cancel\(/, '面板主路径不再调用旧同步深查 POST/等待取消')
  assert.match(panel, /void jobController\.cancel\(\)/)
  assert.match(panel, /void jobController\.restore\(\)/)
  assert.match(panel, /controller\.loadCompletedJob\(taskId, checkId, draftFingerprint\)/)
  assert.match(panel, /controller\.refreshHistoryAfterJob\(\)/)
  assert.match(panel, /取消异步作业/)
  assert.match(panel, /重新查询作业状态/)
  assert.match(panel, /重试读取作业结果/)
  assert.match(panel, /重新发现最近作业/)
  assert.match(panel, /state\.origin === 'job'/)
  assert.match(panel, /旧稿结果：.*仅适用于检查时的草稿/)
  assert.match(panel, /旧版本结果：.*仅适用于平台第 \{\{ result\.revision \}\} 版/)
  assert.match(panel, /部分完成 · 覆盖不完整，不能显示为通过/)
  assert.match(panel, /即使问题列表为空.*不得据此认定草稿已通过、已修正或风险已清除/)
  assert.match(panel, /void controller\.loadHistory\(\)/, '打开/切换任务按当前任务加载历史，不依赖本机最近编号')
  assert.match(panel, /historyCountsText\(item\)/)
  assert.match(panel, /计数需查看详情（计数不可用，不当作0）/, '加密归档缺失计数不能当0')
  assert.match(panel, /旧版本 · 第 ' \+ item\.revision \+ ' 版/)
  assert.match(panel, /旧对象 · 序号 ' \+ item\.objectIndex/)
  assert.match(panel, /部分完成 · 覆盖不完整（非通过）/)
  assert.match(panel, /执行完成 · 覆盖完整（非通过）/)
  assert.match(panel, /点击某项后才 GET 读取对应归档详情/)
  assert.match(panel, /重试加载历史自查/)
  assert.match(client, /export async function listTaskDeepChecks/)
  assert.match(client, /deepCheckListQuery\(input\)/)
  assert.match(client, /noUnknown\(value, \['checkId', 'kind', 'revision', 'objectIndex', 'resourceVersion', 'status', 'coverage', 'createdAt'\]/)
  assert.doesNotMatch(panel, /emit\(['"](?:apply|save|submit|correction|guidance|import)['"]/)
  assert.match(client, /TASKS \+ '\/' \+ encodeURIComponent\(taskId\) \+ '\/deep-checks'/)
  assert.match(client, /method: 'POST', apiRoot: ROOT/)
  assert.doesNotMatch(client, /applyTaskImport|undoTaskImport|savePlatformTask|restoreAndLoadTask|createPlatformTask|batchPart|recordCheck\(|refreshCheckState/)
  assert.match(client, /本次未取得可信结果.*不会显示为完成、通过或已修正/)
})

function summary(checkId, overrides = {}) {
  return { checkId, kind: 'deep_check', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', status: 'partial',
    coverage: { status: 'partial', reviewed: 12, unresolved: 2, gapCount: 1, limitationCount: 2 }, createdAt: '2026-12-18T10:00:00Z', ...overrides }
}

test('历史列表客户端只发 GET deep-checks 的 limit/cursor；严格校验摘要、缺失计数不补0、错任务字段/重复/乱序拒绝', async t => {
  assert.equal(DEEP_CHECK_HISTORY_DEFAULT_LIMIT, 20); assert.equal(DEEP_CHECK_HISTORY_MAX_LIMIT, 100)
  assert.equal(deepCheckListQuery(), ''); assert.equal(deepCheckListQuery({ limit: 20 }), '?limit=20'); assert.equal(deepCheckListQuery({ cursor: 'b3BhcXVl_-9' }), '?cursor=b3BhcXVl_-9')
  for (const bad of [{ limit: 0 }, { limit: 101 }, { limit: 1.5 }, { limit: '20' }, { cursor: '' }, { cursor: 'bad cursor' }, { cursor: 'a\nb' }, { status: 'partial' }, { revision: 5 }]) assert.throws(() => deepCheckListQuery(bad), DeepCheckContractError)
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method }); return Response.json({ items: [] }) })
  await listTaskDeepChecks('task-1'); await listTaskDeepChecks('task-1', { limit: 2, cursor: 'next_-1' })
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task-1/deep-checks'); assert.equal(calls[0].method, 'GET')
  assert.equal(calls[1].url, '/api/operator/filing-assistant/tasks/task-1/deep-checks?limit=2&cursor=next_-1')
  const plain = validateTaskDeepCheckSummary(summary('check-d'))
  assert.deepEqual(plain.coverage, { status: 'partial', reviewed: 12, unresolved: 2, gapCount: 1, limitationCount: 2 })
  const encrypted = validateTaskDeepCheckSummary(summary('check-e', { coverage: { status: 'partial' } }))
  assert.deepEqual(encrypted.coverage, { status: 'partial' }); assert.equal('reviewed' in encrypted.coverage, false); assert.equal('gapCount' in encrypted.coverage, false)
  const partialCounts = validateTaskDeepCheckSummary(summary('check-f', { coverage: { status: 'partial', reviewed: 3 } }))
  assert.deepEqual(partialCounts.coverage, { status: 'partial', reviewed: 3 })
  const complete = validateTaskDeepCheckSummary(summary('check-g', { status: 'complete', coverage: { status: 'complete', reviewed: 8, unresolved: 0, gapCount: 0, limitationCount: 0 } }))
  assert.equal(complete.status, 'complete')
  const badSummaries = [
    summary('x', { taskId: 'task-other' }), summary('x', { passed: true }), summary('x', { approved: true }), summary('x', { conclusions: [] }),
    summary('x', { issues: [] }), summary('x', { inputDigest: 'a'.repeat(64) }), summary('x', { kind: 'preflight' }),
    summary('x', { coverage: { status: 'complete', reviewed: 1 } }), summary('x', { coverage: { status: 'partial', reviewed: -1 } }),
    summary('x', { coverage: { status: 'partial', reviewed: 1, unresolved: 2 } }), summary('x', { coverage: { status: 'partial', reviewed: 1.5 } }),
    summary('x', { status: 'complete', coverage: { status: 'complete', gapCount: 1 } }), summary('x', { status: 'complete', coverage: { status: 'complete', limitationCount: 1 } }),
    summary('x', { status: 'failed' }), summary('x', { createdAt: 'bad-date' }), summary(''), summary('x', { revision: 0 }),
  ]
  for (const bad of badSummaries) assert.throws(() => validateTaskDeepCheckSummary(bad), DeepCheckContractError)
  const page = validateTaskDeepCheckListPage({ items: [summary('check-d'), summary('check-c'), summary('check-b')], nextCursor: 'abc_-' })
  assert.deepEqual(page.items.map(item => item.checkId), ['check-d', 'check-c', 'check-b']); assert.equal(page.nextCursor, 'abc_-')
  assert.deepEqual(validateTaskDeepCheckListPage({ items: [] }), { items: [] })
  assert.throws(() => validateTaskDeepCheckListPage({ items: [summary('check-c'), summary('check-d')] }), /稳定降序/)
  assert.throws(() => validateTaskDeepCheckListPage({ items: [summary('check-d'), summary('check-d')] }), /重复/)
  assert.throws(() => validateTaskDeepCheckListPage({ items: [summary('check-d'), summary('check-c', { createdAt: '2026-12-18T11:00:00Z' })] }), /稳定降序/)
  assert.throws(() => validateTaskDeepCheckListPage({ items: [], nextCursor: '' }), DeepCheckContractError)
  assert.throws(() => validateTaskDeepCheckListPage({ items: [], total: 1 }), DeepCheckContractError)
})

test('历史首屏/空态/分页/重复或畸形列表/错误/迟到旧任务回执均不保留错误内容', async () => {
  const d = summary('check-d'), c = summary('check-c'), b = summary('check-b')
  const s = setup({ taskId: 'task-1', list: async () => ({ items: [d, c], nextCursor: 'opaque_1' }) })
  assert.deepEqual(s.states[0].history.items, [])
  await s.controller.loadHistory()
  assert.deepEqual(s.calls.list[0].query, {}); assert.equal(s.calls.list[0].taskId, 'task-1')
  assert.equal(s.states.some(state => state.history.loading && state.history.items.length === 0), true, '加载先清空旧列表')
  assert.deepEqual(s.states.at(-1).history.items.map(item => item.checkId), ['check-d', 'check-c']); assert.equal(s.states.at(-1).history.nextCursor, 'opaque_1')
  s.setList(async () => ({ items: [b] })); await s.controller.loadMoreHistory()
  assert.deepEqual(s.calls.list[1].query, { cursor: 'opaque_1' }); assert.deepEqual(s.states.at(-1).history.items.map(item => item.checkId), ['check-d', 'check-c', 'check-b'])
  assert.equal(s.states.at(-1).history.nextCursor, undefined); await s.controller.loadMoreHistory(); assert.equal(s.calls.list.length, 2)
  const empty = setup({ taskId: 'task-1', list: async () => ({ items: [] }) }); await empty.controller.loadHistory()
  assert.deepEqual(empty.states.at(-1).history, { items: [], loading: false, loadingMore: false, loaded: true, error: '' })
  s.setList(async () => { throw new ApiError(503, 'storage_unavailable', '加密归档密钥不可用') }); await s.controller.loadHistory()
  assert.deepEqual(s.states.at(-1).history.items, []); assert.equal(s.states.at(-1).history.loaded, false); assert.match(s.states.at(-1).history.error, /历史自查存储或加密归档暂不可用.*不等于没有自查或已经通过/)
  assert.equal(s.calls.run.length + s.calls.get.length, 0, '列表失败不自动 POST/GET 详情或解密')
  s.setList(async () => ({ items: [d], nextCursor: 'p2' })); await s.controller.loadHistory()
  s.setList(async () => ({ items: [d] })); await s.controller.loadMoreHistory()
  assert.deepEqual(s.states.at(-1).history.items, []); assert.match(s.states.at(-1).history.error, /重复记录/)
  s.setList(async () => ({ items: [c], nextCursor: 'p2' })); await s.controller.loadHistory()
  s.setList(async () => ({ items: [summary('check-z')] })); await s.controller.loadMoreHistory()
  assert.deepEqual(s.states.at(-1).history.items, []); assert.match(s.states.at(-1).history.error, /跨页顺序/)
  s.setList(async () => ({ items: [summary('check-d', { taskId: 'task-other' })] })); await s.controller.loadHistory()
  assert.deepEqual(s.states.at(-1).history.items, []); assert.match(s.states.at(-1).history.error, /未知字段/)
  // 旧任务迟到响应不可写入新任务列表。
  let active = 'task-old', releaseOld
  const late = setup({ taskId: () => active, list: (taskId, query, signal) => new Promise((resolve, reject) => {
    signal?.addEventListener('abort', () => reject(Object.assign(new Error('aborted'), { name: 'AbortError' })))
    if (taskId === 'task-old') { releaseOld = () => resolve({ items: [summary('check-old')] }); return }
    resolve({ items: [summary('check-new')] })
  }) })
  const oldLoad = late.controller.loadHistory(); active = 'task-new'; late.controller.attachTask(); releaseOld(); await oldLoad
  assert.deepEqual(late.states.at(-1).history.items, [])
  await late.controller.loadHistory(); assert.deepEqual(late.states.at(-1).history.items.map(item => item.checkId), ['check-new'])
})

test('手动刷新历史清空旧列表与当前候选；不自动重查或沿用旧候选。POST成功摘要可进入已加载列表', async () => {
  const first = summary('check-first', { createdAt: '2026-12-18T09:00:00Z' })
  const s = setup({ taskId: 'task-1', list: async () => ({ items: [first] }), get: async () => rawCheck({ checkId: 'check-first', revision: 4 }), response: { checkId: 'check-live', revision: 5, createdAt: '2026-12-18T12:00:00Z' } })
  await s.controller.loadHistory(); assert.equal(s.states.at(-1).history.items.length, 1)
  assert.equal(await s.controller.loadArchived('task-1', 'check-first'), true); assert.equal(s.states.at(-1).result.checkId, 'check-first')
  assert.equal(s.states.at(-1).origin, 'archive')
  const refreshed = s.controller.refreshHistory()
  assert.equal(s.states.at(-1).result, undefined); assert.equal(s.states.at(-1).history.loading, true); assert.deepEqual(s.states.at(-1).history.items, [])
  await refreshed; assert.equal(s.states.at(-1).result, undefined); assert.equal(s.calls.get.length, 1, '刷新只列摘要，不自动 GET 解密候选')
  // 成功新建检查后，已加载的历史摘要同步加入结果（不计作再次 GET/POST）。
  const listCalls = s.calls.list.length, posts = s.calls.run.length
  assert.equal(await s.controller.runCheck('fp-new'), true)
  assert.equal(s.calls.list.length, listCalls); assert.equal(s.calls.run.length, posts + 1)
  const newest = s.states.at(-1).history.items[0]
  assert.equal(newest.checkId, 'check-live'); assert.equal(newest.revision, 5); assert.equal(newest.objectIndex, 1); assert.equal(newest.status, 'partial')
  assert.deepEqual(newest.coverage, { status: 'partial', reviewed: 12, unresolved: 2, gapCount: 1, limitationCount: 2 })
  assert.equal(s.states.at(-1).result.checkId, 'check-live'); assert.equal(s.states.at(-1).origin, 'live')
})
