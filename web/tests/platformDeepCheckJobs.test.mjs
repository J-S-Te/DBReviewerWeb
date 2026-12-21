import test from 'node:test'
import assert from 'node:assert/strict'
import { ApiError } from '../src/lib/api.ts'
import {
  DEEP_CHECK_JOB_ERROR_CODES, DEEP_CHECK_JOB_ERROR_MESSAGES, DEEP_CHECK_JOB_POLL_INTERVAL_MS, DeepCheckJobContractError, PlatformDeepCheckJobsController,
  cancelDeepCheckJob, createDeepCheckJob, deepCheckJobCreateFailure, deepCheckJobListQuery, getDeepCheckJob, isTransientDeepCheckJobPollError, jobCancelFailure, jobFailureMessage, listDeepCheckJobs, validateTaskDeepCheckJob,
} from '../src/operator/assistant/platformDeepCheckJobs.ts'

const taskId = '11111111-1111-4111-8111-111111111111', jobId = 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', checkId = '99999999-1111-4111-8111-111111111111'
const target = { taskId, revision: 5, objectIndex: 1, resourceVersion: 'rv-1', extraSheets: 1 }
function job(status = 'queued', extra = {}) {
  const base = { jobId, taskId, revision: 5, objectIndex: 1, resourceVersion: 'rv-1', status, cancelRequested: false, attempts: 0, createdAt: '2026-12-18T12:00:00Z', updatedAt: '2026-12-18T12:00:01Z' }
  if (status === 'running') return { ...base, attempts: 1, startedAt: '2026-12-18T12:00:02Z', ...extra }
  if (status === 'succeeded') return { ...base, status: 'succeeded', attempts: 1, startedAt: '2026-12-18T12:00:02Z', finishedAt: '2026-12-18T12:01:00Z', checkId, updatedAt: '2026-12-18T12:01:00Z', ...extra }
  if (status === 'failed') return { ...base, attempts: 3, startedAt: '2026-12-18T12:00:02Z', finishedAt: '2026-12-18T12:01:00Z', errorCode: 'worker_interrupted', ...extra }
  if (status === 'cancelled') return { ...base, cancelRequested: true, finishedAt: '2026-12-18T12:00:30Z', updatedAt: '2026-12-18T12:00:30Z', ...extra }
  return { ...base, ...extra }
}
function expected(extra = {}) { return { taskId, jobId, revision: 5, objectIndex: 1, resourceVersion: 'rv-1', ...extra } }
async function flush(count = 8) { for (let i = 0; i < count; i++) await Promise.resolve() }

test('作业响应严格白名单：合法状态/终态形状/安全码通过；未知状态字段、错任务/作业/目标、坏时间/摘要/错误码/终态矛盾全部拒绝', () => {
  for (const status of ['queued', 'running', 'succeeded', 'failed', 'cancelled']) { const raw = job(status); const parsed = validateTaskDeepCheckJob(raw, expected()); assert.equal(parsed.status, status); assert.equal(parsed.jobId, jobId); assert.equal(parsed.taskId, taskId) }
  assert.equal(validateTaskDeepCheckJob(job('succeeded', { checkId: checkId.toUpperCase() }), expected()).checkId, checkId)
  for (const code of DEEP_CHECK_JOB_ERROR_CODES) { const parsed = validateTaskDeepCheckJob(job('failed', { errorCode: code }), expected()); assert.equal(parsed.errorCode, code); assert.ok(DEEP_CHECK_JOB_ERROR_MESSAGES[code].length > 20) }
  const bad = [
    null, [], 'queued', {}, { ...job(), extra: 1 }, { ...job(), claimToken: 'secret' }, { ...job(), progress: 50 }, { ...job(), body: 'leak' },
    { ...job(), jobId: 'job-1' }, { ...job(), taskId: 'task-1' }, { ...job(), status: 'pending' }, { ...job(), status: 'succeeded ' }, { ...job(), status: 'canceled' },
    { ...job(), cancelRequested: 'false' }, { ...job(), attempts: -1 }, { ...job(), attempts: 17 }, { ...job(), attempts: 1.5 }, { ...job(), attempts: '1' }, { ...job(), revision: 0 }, { ...job(), revision: '5' }, { ...job(), objectIndex: -1 }, { ...job(), objectIndex: 1.2 }, { ...job(), resourceVersion: '' }, { ...job(), resourceVersion: 'rv\n1' },
    { ...job(), createdAt: 'not-time' }, { ...job(), updatedAt: '' }, { ...job(), startedAt: 'nope' }, { ...job(), finishedAt: 1 },
    { ...job(), checkId }, { ...job(), errorCode: 'internal_error' }, { ...job(), finishedAt: '2026-12-18T12:01:00Z' }, { ...job('running'), checkId }, { ...job('running'), errorCode: 'internal_error' }, { ...job('running'), finishedAt: '2026-12-18T12:01:00Z' }, { ...job('running'), attempts: 0 }, { ...job('running'), startedAt: undefined },
    { ...job('succeeded'), checkId: undefined }, { ...job('succeeded'), checkId: 'not-uuid' }, { ...job('succeeded'), errorCode: 'internal_error' }, { ...job('succeeded'), finishedAt: undefined }, { ...job('succeeded'), cancelRequested: true },
    { ...job('failed'), errorCode: undefined }, { ...job('failed'), errorCode: 'unknown_code' }, { ...job('failed'), errorCode: 'INTERNAL_ERROR' }, { ...job('failed'), checkId }, { ...job('failed'), finishedAt: undefined }, { ...job('failed'), attempts: 0 },
    { ...job('cancelled'), finishedAt: undefined }, { ...job('cancelled'), errorCode: 'internal_error' }, { ...job('cancelled'), checkId }, { ...job('cancelled'), cancelRequested: false, startedAt: 'bad' },
    { ...job('succeeded', { checkId }), taskId: '22222222-2222-4222-8222-222222222222' }, { ...job('succeeded', { checkId }), jobId: 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb' }, { ...job('succeeded', { checkId }), revision: 6 }, { ...job('succeeded', { checkId }), objectIndex: 2 }, { ...job('succeeded', { checkId }), resourceVersion: 'rv-2' },
  ]
  for (const input of bad) assert.throws(() => validateTaskDeepCheckJob(input, expected()), DeepCheckJobContractError, JSON.stringify(input))
})

test('作业客户端：创建202只认jobId与X-Filing-Job-Created；重复复用false；GET/cancel严格200；非202/缺头/JSON畸形/错误码均拒绝或ApiError，不调用同步deep-checks', async t => {
  const calls = []; let mode = 'created'
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body, headers: init.headers });
    if (mode === 'created') return Response.json(job('queued'), { status: 202, headers: { 'X-Filing-Job-Created': 'true', Location: '/api/operator/filing-assistant/tasks/' + taskId + '/deep-check-jobs/' + jobId } })
    if (mode === 'reused') return Response.json(job('running'), { status: 202, headers: { 'X-Filing-Job-Created': 'false' } })
    if (mode === 'missing-header') return Response.json(job('queued'), { status: 202 })
    if (mode === 'bad-header') return Response.json(job('queued'), { status: 202, headers: { 'X-Filing-Job-Created': 'TRUE' } })
    if (mode === 'bad-status') return Response.json(job('queued'), { status: 201, headers: { 'X-Filing-Job-Created': 'true' } })
    if (mode === 'json-error') return new Response('{broken', { status: 202, headers: { 'X-Filing-Job-Created': 'true', 'Content-Type': 'application/json' } })
    if (mode === 'get') return Response.json(job('running'))
    if (mode === 'cancel') return Response.json(job('cancelled'))
    if (mode === 'cancel409') return Response.json({ code: 'job_not_cancellable', message: '终态不可取消' }, { status: 409 })
    if (mode === 'quota') return Response.json({ code: 'quota_exceeded', message: '达到上限' }, { status: 409 })
    throw new Error('unexpected mode ' + mode)
  })
  const created = await createDeepCheckJob(taskId, { expectedRevision: 5, objectIndex: 1 })
  assert.equal(calls.length, 1); assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/' + taskId + '/deep-check-jobs'); assert.equal(calls[0].method, 'POST'); assert.deepEqual(JSON.parse(calls[0].body), { expectedRevision: 5, objectIndex: 1 }); assert.equal(calls[0].url.endsWith('/deep-checks'), false); assert.equal(calls[0].headers.has('Range'), false)
  assert.equal(created.created, true); assert.equal(created.job.jobId, jobId); assert.equal(created.job.status, 'queued'); assert.equal('blob' in created.job, false)
  mode = 'reused'; const reused = await createDeepCheckJob(taskId, { expectedRevision: 5, objectIndex: 1 }); assert.equal(reused.created, false); assert.equal(reused.job.jobId, jobId); assert.equal(reused.job.status, 'running')
  for (const [problem, Status] of [['missing-header', 202], ['bad-header', 202], ['bad-status', 201], ['json-error', 202]]) { mode = problem; await assert.rejects(createDeepCheckJob(taskId, { expectedRevision: 5, objectIndex: 1 }), problem === 'bad-status' ? e => e instanceof DeepCheckJobContractError && /HTTP 状态不是 202/.test(e.message) : problem === 'json-error' ? e => e instanceof DeepCheckJobContractError && /不是有效 JSON/.test(e.message) : e => e instanceof DeepCheckJobContractError, problem) }
  mode = 'get'; const got = await getDeepCheckJob(taskId, jobId, { revision: 5, objectIndex: 1, resourceVersion: 'rv-1' }); assert.equal(got.status, 'running'); const gc = calls.at(-1); assert.equal(gc.url, '/api/operator/filing-assistant/tasks/' + taskId + '/deep-check-jobs/' + jobId); assert.equal(gc.url.includes('?'), false); assert.equal(gc.method, 'GET'); assert.equal(gc.body, undefined)
  mode = 'cancel'; const cancelled = await cancelDeepCheckJob(taskId, jobId, { revision: 5, objectIndex: 1, resourceVersion: 'rv-1' }); assert.equal(cancelled.status, 'cancelled'); const cc = calls.at(-1); assert.equal(cc.url, '/api/operator/filing-assistant/tasks/' + taskId + '/deep-check-jobs/' + jobId + '/cancel'); assert.equal(cc.url.includes('?'), false); assert.equal(cc.method, 'POST'); assert.equal(cc.body, undefined)
  mode = 'cancel409'; await assert.rejects(cancelDeepCheckJob(taskId, jobId), e => e instanceof ApiError && e.status === 409 && e.code === 'job_not_cancellable')
  await assert.rejects(createDeepCheckJob('task-1', { expectedRevision: 5 }), DeepCheckJobContractError); await assert.rejects(getDeepCheckJob(taskId, 'bad'), DeepCheckJobContractError); await assert.rejects(cancelDeepCheckJob(taskId, 'bad'), DeepCheckJobContractError)
  assert.equal(calls.every(call => call.url.includes('/deep-check-jobs') && !call.url.endsWith('/deep-checks')), true)
})

test('作业列表只读GET limit/cursor：稳定降序白名单、错任务/重复/乱序/坏cursor拒绝；查询参数严格校验', async t => {
  const newer = job('running', { jobId: 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb', createdAt: '2026-12-18T12:05:00Z', updatedAt: '2026-12-18T12:05:01Z' }), older = job('succeeded'), calls = []
  let payload = { items: [newer, older], nextCursor: 'next_-1' }; let status = 200
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json(payload, { status }) })
  assert.equal(deepCheckJobListQuery(), ''); assert.equal(deepCheckJobListQuery({ limit: 20 }), '?limit=20'); assert.equal(deepCheckJobListQuery({ limit: 2, cursor: 'next_-1' }), '?limit=2&cursor=next_-1')
  for (const bad of [{ limit: 0 }, { limit: 101 }, { limit: 1.5 }, { limit: '2' }, { cursor: '' }, { cursor: 1 }, { cursor: 'x\ny' }, { extra: 1 }, { limit: 2, status: 'queued' }]) assert.throws(() => deepCheckJobListQuery(bad), DeepCheckJobContractError)
  const page = await listDeepCheckJobs(taskId, { limit: 2, cursor: 'next_-1' }); assert.deepEqual(page.items.map(item => item.jobId), [newer.jobId, jobId]); assert.equal(page.nextCursor, 'next_-1'); assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/' + taskId + '/deep-check-jobs?limit=2&cursor=next_-1'); assert.equal(calls[0].method, 'GET'); assert.equal(calls[0].body, undefined)
  await listDeepCheckJobs(taskId); assert.equal(calls.at(-1).url, '/api/operator/filing-assistant/tasks/' + taskId + '/deep-check-jobs')
  for (const badPayload of [{ items: [], extra: 1 }, {}, { items: 'x' }, { items: [jobId] }, { items: [older, newer] }, { items: [newer, newer] }, { items: [job('queued', { taskId: '22222222-2222-4222-8222-222222222222' })] }, { items: [], nextCursor: '' }, { items: [], nextCursor: 1 }, { items: [older, { ...older, jobId: 'cccccccc-cccc-4ccc-8ccc-cccccccccccc', createdAt: '2026-12-18T12:05:00Z' }] }]) { payload = badPayload; await assert.rejects(listDeepCheckJobs(taskId), DeepCheckJobContractError, JSON.stringify(badPayload)) }
  payload = { items: [] }; status = 503; await assert.rejects(listDeepCheckJobs(taskId), e => e instanceof ApiError && e.status === 503)
  await assert.rejects(listDeepCheckJobs('task-1'), DeepCheckJobContractError)
})

function setup(overrides = {}) {
  const states = [], sleeps = [], calls = { create: [], get: [], cancel: [], list: [], load: [], history: 0, remembered: [], forgotten: 0 }
  let createImpl = overrides.create ?? (async () => ({ job: job('queued'), created: true })), getImpl = overrides.get ?? (async () => job('succeeded')), cancelImpl = overrides.cancel ?? (async () => job('cancelled')), listImpl = overrides.list ?? (async () => ({ items: [] })), loadImpl = overrides.load ?? (async () => true)
  const controller = new PlatformDeepCheckJobsController({
    taskId: () => overrides.taskId ?? taskId, prepare: overrides.prepare ?? (async () => target), onState: state => states.push(state),
    createJob: async (id, input, signal) => { calls.create.push({ id, input, signal }); return await createImpl(id, input, signal) },
    getJob: async (id, targetJob, exp, signal) => { calls.get.push({ id, jobId: targetJob, exp, signal }); return await getImpl(id, targetJob, exp, signal) },
    cancelJob: async (id, targetJob, exp, signal) => { calls.cancel.push({ id, jobId: targetJob, exp, signal }); return await cancelImpl(id, targetJob, exp, signal) },
    listJobs: async (id, input, signal) => { calls.list.push({ id, input, signal }); return await listImpl(id, input, signal) },
    loadResult: async (id, cid, draft) => { calls.load.push({ id, cid, draft }); return await loadImpl(id, cid, draft) },
    refreshHistory: async () => { calls.history++ },
    getRecentJobId: overrides.getRecent ?? (() => ''), rememberJobId: id => { calls.remembered.push(id) }, forgetRecentJobId: () => { calls.forgotten++ },
    sleep: overrides.sleep ?? (async ms => { sleeps.push(ms) }), ...(overrides.options ?? {}),
  })
  return { controller, states, sleeps, calls, setGet(fn) { getImpl = fn }, setCancel(fn) { cancelImpl = fn }, setCreate(fn) { createImpl = fn }, setList(fn) { listImpl = fn }, setLoad(fn) { loadImpl = fn } }
}

test('异步主流程：保存闸门→POST作业→queued等待→running→succeeded后才GET checkId详情并刷新历史；不把202/进行中当结果，不调用同步POST', async () => {
  let getCount = 0; const s = setup({ get: async () => { getCount++; return getCount === 1 ? job('running') : job('succeeded') } })
  assert.equal(s.states[0].phase, 'idle'); assert.equal(s.calls.create.length, 0, '构造不自动创建')
  const result = await s.controller.submitJob('draft-fp-new'); assert.equal(result, true)
  assert.equal(s.calls.create.length, 1); assert.deepEqual(s.calls.create[0].input, { expectedRevision: 5, objectIndex: 1 }); assert.equal(s.calls.get.length, 2); assert.deepEqual(s.sleeps, [DEEP_CHECK_JOB_POLL_INTERVAL_MS, DEEP_CHECK_JOB_POLL_INTERVAL_MS]); assert.equal(DEEP_CHECK_JOB_POLL_INTERVAL_MS, 1500)
  assert.deepEqual(s.states.map(state => state.phase).filter((phase, i, all) => i === 0 || phase !== all[i - 1]), ['idle', 'preparing', 'creating', 'queued', 'running', 'fetching_result', 'succeeded'])
  const firstQueued = s.states.find(state => state.phase === 'queued'); assert.equal(firstQueued.busy, true); assert.equal(firstQueued.message.includes('不代表完成或通过'), true); assert.equal(s.states.find(state => state.phase === 'running').message.includes('尚未取得结果'), true)
  const fetching = s.states.find(state => state.phase === 'fetching_result'); assert.equal(fetching.job.status, 'succeeded'); assert.equal(fetching.busy, true)
  assert.equal(s.calls.load.length, 1); assert.deepEqual(s.calls.load[0], { id: taskId, cid: checkId, draft: 'draft-fp-new' }); assert.equal(s.calls.history, 1); assert.deepEqual(s.calls.remembered, [jobId])
  const done = s.states.at(-1); assert.equal(done.phase, 'succeeded'); assert.equal(done.busy, false); assert.equal(done.resultLoaded, true); assert.equal(done.error, ''); assert.match(done.message, /已完成，已重新读取平台归档结果并刷新历史列表.*不自动改值.*不是监管审核通过/)
  assert.equal(s.states.some(state => state.error.includes('审核通过') && state.phase === 'succeeded'), false); assert.equal(s.calls.get.every(call => call.exp.taskId === taskId && call.exp.jobId === jobId && call.exp.revision === 5 && call.exp.objectIndex === 1 && call.exp.resourceVersion === 'rv-1'), true)
})

test('重复活跃复用同一job：X-Filing-Job-Created=false不重复新建；终态 failed 各安全码与 cancelled 仅展示安全状态，不读取检查不显示通过', async () => {
  const reused = setup({ create: async () => ({ job: job('running'), created: false }), get: async () => job('succeeded') })
  assert.equal(await reused.controller.submitJob('fp'), true); assert.equal(reused.calls.create.length, 1); assert.equal(reused.states.find(state => state.phase === 'running').created, false); assert.match(reused.states.find(state => state.phase === 'running').message, /平台复用已有活跃作业，未重复创建/)
  for (const code of DEEP_CHECK_JOB_ERROR_CODES) { const s = setup({ create: async () => ({ job: job('queued'), created: true }), get: async () => job('failed', { errorCode: code }) }); assert.equal(await s.controller.submitJob('fp'), false); const state = s.states.at(-1); assert.equal(state.phase, 'failed'); assert.equal(state.busy, false); assert.equal(state.job.errorCode, code); assert.equal(state.error, jobFailureMessage(code)); assert.equal(state.resultLoaded, undefined); assert.equal(s.calls.load.length, 0); assert.equal(s.calls.history, 0); assert.match(state.error, /未归档|未保存|未产生|未完成|未取得|未归档可信|失败/) }
  const cancelled = setup({ get: async () => job('cancelled') }); assert.equal(await cancelled.controller.submitJob('fp'), false); const c = cancelled.states.at(-1); assert.equal(c.phase, 'cancelled'); assert.equal(c.busy, false); assert.equal(c.error, ''); assert.match(c.message, /已取消，平台未归档检查结果.*不等于通过/) ; assert.equal(cancelled.calls.load.length, 0); assert.equal(cancelled.calls.history, 0)
})

test('取消只在用户调用且queued/running：queued立即cancelled；running登记cancelRequested后继续只读轮询到最终cancelled；终态/已请求不调用', async () => {
  // queued：注入手动sleep，确认不会自行cancel。
  const deferred = () => { const waits = []; return { waits, sleep: (ms, signal) => new Promise(resolve => { const entry = { ms, resolve, signal }; waits.push(entry); signal?.addEventListener('abort', resolve) }) } }
  const q = deferred(); let qGet = 0; const qs = setup({ sleep: q.sleep, cancel: async () => job('cancelled'), get: async () => { qGet++; return job('cancelled') } })
  let p = qs.controller.submitJob('fp'); await flush(); assert.equal(qs.states.at(-1).phase, 'queued'); assert.equal(qs.calls.cancel.length, 0, '用户未点击不自动取消'); assert.equal(qs.calls.get.length, 0)
  assert.equal(await qs.controller.cancel(), true); await flush(14); assert.equal(qs.calls.cancel.length, 1); assert.equal(qs.calls.cancel[0].jobId, jobId); assert.equal(qs.calls.cancel[0].exp.revision, 5); assert.equal(qs.calls.get.length, 1, '登记终态后立即只读确认'); assert.equal(qs.states.at(-1).phase, 'cancelled'); assert.equal(qs.states.at(-1).busy, false); assert.equal(qs.calls.load.length, 0); assert.equal(await p, false)
  // running：取消返回 cancelRequested=true，不是终态；继续轮询，最终 cancelled。
  const r = deferred(); let rGet = 0; const rs = setup({ sleep: r.sleep, create: async () => ({ job: job('queued'), created: true }), get: async () => { rGet++; return rGet === 1 ? job('running') : rGet === 2 ? job('running', { cancelRequested: true }) : job('cancelled') }, cancel: async () => job('running', { cancelRequested: true }) })
  p = rs.controller.submitJob('fp'); await flush(); assert.equal(rs.states.at(-1).phase, 'queued'); r.waits.shift().resolve(); await flush(12); assert.equal(rGet, 1); assert.equal(rs.states.at(-1).phase, 'running'); assert.equal(rs.calls.cancel.length, 0)
  assert.equal(await rs.controller.cancel(), true); await flush(12); assert.equal(rs.calls.cancel.length, 1); assert.equal(rGet, 2); assert.equal(rs.states.at(-1).phase, 'cancel_requested'); assert.equal(rs.states.at(-1).job.cancelRequested, true); assert.match(rs.states.at(-1).message, /取消请求已登记，等待平台终止并确认最终状态/)
  assert.equal(await rs.controller.cancel(), false, '已登记取消不重复调用'); assert.equal(rs.calls.cancel.length, 1)
  for (const pending of r.waits.splice(0)) pending.resolve(); await flush(18); assert.equal(rGet, 3); assert.equal(rs.states.at(-1).phase, 'cancelled'); assert.equal(rs.states.at(-1).busy, false); assert.equal(rs.calls.load.length, 0); assert.equal(await p, false)
  for (const status of ['succeeded', 'failed', 'cancelled']) { const t = setup({ create: async () => ({ job: job(status), created: true }) }); await t.controller.submitJob('fp'); const before = t.calls.cancel.length; assert.equal(await t.controller.cancel(), false, status + ' 终态不调用取消'); assert.equal(t.calls.cancel.length, before) }
})

test('取消异常不伪成功：job_not_cancellable竞态重新GET确认终态；网络/503结果未确认保留轮询不自动重复取消', async () => {
  const deferred = () => { const waits = []; return { waits, sleep: (ms, signal) => new Promise(resolve => { const entry = { ms, resolve }; waits.push(entry); signal?.addEventListener('abort', resolve) }) } }
  const a = deferred(); let ac = 0; const race = setup({ sleep: a.sleep, get: async () => { ac++; return ac === 1 ? job('running') : job('succeeded') }, cancel: async () => { throw new ApiError(409, 'job_not_cancellable', '已结束') } })
  let p = race.controller.submitJob('fp'); await flush(); a.waits.shift().resolve(); await flush(12); assert.equal(race.states.at(-1).phase, 'running'); assert.equal(await race.controller.cancel(), false); await flush(16); assert.equal(race.calls.cancel.length, 1); assert.equal(ac, 2, '409后立即只读GET确认真实终态'); assert.equal(race.states.at(-1).phase, 'succeeded'); assert.equal(race.calls.load.length, 1); assert.equal(race.states.at(-1).cancelError, ''); assert.equal(await p, true)
  for (const error of [new TypeError('network'), new ApiError(503, 'storage_unavailable', '暂不可用')]) {
    const b = deferred(); let bc = 0; const s = setup({ sleep: b.sleep, get: async () => { bc++; return bc === 1 ? job('running') : job('cancelled') }, cancel: async () => { throw error } }); let q = s.controller.submitJob('fp'); await flush(); b.waits.shift().resolve(); await flush(12); assert.equal(s.states.at(-1).phase, 'running'); assert.equal(await s.controller.cancel(), false); await flush(10); assert.equal(s.calls.cancel.length, 1); assert.equal(s.states.at(-1).cancelling, false); assert.match(s.states.at(-1).cancelError, /取消请求结果未确认|取消结果未确认/); assert.match(s.states.at(-1).cancelError, /不会自动重复取消.*继续.*查询最终状态/); assert.equal(s.states.at(-1).busy, true, '作业仍继续轮询'); assert.equal(s.calls.cancel.length, 1, '不自动重发取消'); b.waits.shift().resolve(); await flush(16); assert.equal(s.states.at(-1).phase, 'cancelled'); assert.equal(bc, 2); await q }
})

test('轮询网络/503有界退避：临时错误按1000/2000/4000/8000ms重试，恢复清零；耗尽停止自动并保留job可手动重试，不重新创建不显示成功', async () => {
  const errors = [new TypeError('network'), new ApiError(503, 'storage_unavailable', '暂不可用'), new TypeError('cut'), new ApiError(503, 'storage_unavailable', 'still'), new TypeError('again')]
  let gets = 0; const s = setup({ get: async () => { const next = errors[gets++]; if (next) throw next; return job('succeeded') } })
  const first = await s.controller.submitJob('fp'); assert.equal(first, false); assert.equal(gets, 5); assert.deepEqual(s.sleeps, [1500, 1000, 2000, 4000, 8000], '正常轮询1500ms，临时错误指数退避封顶8000ms，总尝试有界')
  assert.equal(s.calls.create.length, 1); assert.equal(s.calls.load.length, 0); assert.equal(s.calls.history, 0); assert.equal(s.states.some(state => state.phase === 'succeeded' || state.phase === 'fetching_result'), false)
  const exhausted = s.states.at(-1); assert.equal(exhausted.phase, 'error'); assert.equal(exhausted.busy, false); assert.equal(exhausted.failureKind, 'poll_exhausted'); assert.equal(exhausted.retryable, 'poll'); assert.equal(exhausted.transientFailures, 5); assert.equal(exhausted.job.status, 'queued', '最后已知非终态原样保留'); assert.match(exhausted.error, /已停止自动轮询.*最后已知状态为 queued，不等于成功或失败.*不会自动重新提交作业或改用同步POST.*手动重试/)
  // 耗尽后不自行再请求。
  const callsAtStop = gets; await flush(10); assert.equal(gets, callsAtStop); assert.equal(s.sleeps.length, 5)
  assert.equal(await s.controller.retryPoll(), true); assert.equal(gets, 6, '手动重试立即GET原job，不再等首轮'); assert.equal(s.calls.create.length, 1, '不重新提交/创建作业'); assert.equal(s.calls.load.length, 1); assert.equal(s.states.at(-1).phase, 'succeeded'); assert.match(s.states.find(state => /查询作业状态临时失败/.test(state.message)).message, /查询作业状态临时失败/) ; assert.equal(s.states.find(state => /查询作业状态临时失败/.test(state.message)).job.status, 'queued')
  // 失败后恢复：单次503退避后成功会清零计数并继续正常间隔。
  let n = 0; const recover = setup({ get: async () => { n++; if (n === 1) throw new ApiError(503, 'storage_unavailable', 'busy'); return n === 2 ? job('running') : job('succeeded') } }); assert.equal(await recover.controller.submitJob('fp'), true); assert.deepEqual(recover.sleeps, [1500, 1000, 1500]); const runningSeen = recover.states.find(state => state.phase === 'running'); assert.equal(runningSeen.transientFailures, 0); assert.equal(runningSeen.nextRetryMs, undefined)
})

test('确定性轮询错误/畸形响应不重试：404/401/403、未知字段、错任务/作业/目标立即停止且无结果；协议错误不伪装网络重试', async () => {
  const cases = [ [new ApiError(404, 'not_found', 'missing'), 'failed', /不存在、已失效.*已停止轮询.*不显示为完成或通过/], [new ApiError(401, 'authentication_required', 'auth'), 'unavailable', /登录状态已失效.*已停止轮询.*不把最后看到的状态当作成功/], [new ApiError(403, 'permission_denied', 'deny'), 'unavailable', /无权查询.*已停止轮询/], [new ApiError(400, 'invalid_input', 'bad'), 'invalid', /拒绝.*停止轮询.*未取得最终状态/] ]
  for (const [error, kind, pattern] of cases) { const s = setup({ get: async () => { throw error } }); assert.equal(await s.controller.submitJob('fp'), false); assert.equal(s.calls.get.length, 1); assert.equal(s.sleeps.length, 1, '仅正常间隔，不额外退避重试'); assert.equal(s.calls.load.length, 0); assert.equal(s.states.at(-1).phase, 'error'); assert.equal(s.states.at(-1).failureKind, kind); assert.equal(s.states.at(-1).retryable, undefined); assert.equal(s.states.at(-1).busy, false); assert.match(s.states.at(-1).error, pattern); assert.equal(isTransientDeepCheckJobPollError(error), false) }
  for (const malformed of [ { ...job('running'), unknown: 1 }, { ...job('running'), taskId: '22222222-2222-4222-8222-222222222222' }, { ...job('running'), jobId: 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb' }, { ...job('running'), revision: 6 }, { ...job('running'), objectIndex: 2 }, { ...job('running'), resourceVersion: 'rv-2' }, { ...job('running'), status: 'almost_done' } ]) { const s = setup({ get: async () => malformed }); assert.equal(await s.controller.submitJob('fp'), false); assert.equal(s.calls.get.length, 1); assert.equal(s.sleeps.length, 1, '严格契约错误不按网络瞬时错误重试'); assert.equal(s.states.at(-1).phase, 'error'); assert.equal(s.states.at(-1).failureKind, 'invalid'); assert.equal(s.states.at(-1).busy, false); assert.match(s.states.at(-1).error, /停止轮询.*未把排队\/执行中当作成功或失败.*不会自动改用同步POST/); assert.equal(s.calls.load.length, 0) }
})

test('任务切换/卸载停止轮询与迟到隔离：等待中attach/取消；在途GET迟到成功不写状态不读check不刷新历史', async () => {
  const deferred = () => { const waits = []; return { waits, sleep: (ms, signal) => new Promise(resolve => { const entry = { ms, resolve, signal }; waits.push(entry); signal?.addEventListener('abort', resolve) }) } }
  const a = deferred(); const first = setup({ sleep: a.sleep }); const p1 = first.controller.submitJob('fp'); await flush(); assert.equal(first.states.at(-1).phase, 'queued'); first.controller.attachTask(); assert.equal(await p1, false); assert.equal(first.states.at(-1).phase, 'idle'); assert.equal(first.states.at(-1).busy, false); assert.equal(first.states.at(-1).job, undefined); await flush(10); assert.equal(first.calls.get.length, 0); assert.equal(first.calls.load.length, 0)
  const b = deferred(); let releaseGet; const second = setup({ sleep: b.sleep, get: async () => await new Promise(resolve => { releaseGet = resolve }) }); const p2 = second.controller.submitJob('fp'); await flush(); assert.equal(second.states.at(-1).phase, 'queued'); b.waits.shift().resolve(); await flush(8); assert.equal(second.calls.get.length, 1); second.controller.attachTask(); assert.equal(second.states.at(-1).phase, 'idle'); releaseGet(job('succeeded')); await flush(16); assert.equal(await p2, false); assert.equal(second.states.at(-1).phase, 'idle'); assert.equal(second.states.at(-1).job, undefined); assert.equal(second.calls.load.length, 0); assert.equal(second.calls.history, 0)
  const c = deferred(); const third = setup({ sleep: c.sleep }); const p3 = third.controller.submitJob('fp'); await flush(); third.controller.dispose(); assert.equal(await p3, false); await flush(8); assert.equal(third.calls.get.length, 0); assert.equal(third.states.some(state => state.phase === 'fetching_result'), false)
})

test('跨设备恢复先查平台列表：优先活跃作业继续轮询；无活跃取最近终态；succeeded读取详情/历史；failed/cancelled展示安全终态不读结果', async () => {
  const running = job('running'), succeeded = job('succeeded')
  // 列表含活跃（不是首项）时优先恢复它；GET刷新后成功并读结果。
  let polled = 0; const a = setup({ list: async () => ({ items: [succeeded, running] }), get: async () => { polled++; return polled === 1 ? job('running') : job('succeeded') } }); assert.equal(await a.controller.restore(), true); assert.deepEqual(a.calls.list[0].input, { limit: 10 }); assert.equal(a.calls.list[0].id, taskId); assert.equal(a.calls.create.length, 0, '恢复不重新POST'); assert.equal(a.calls.get[0].jobId, jobId); assert.equal(a.calls.get[0].exp.revision, 5); assert.equal(a.calls.get[0].exp.resourceVersion, 'rv-1'); assert.equal(polled, 2); assert.equal(a.states.some(state => state.phase === 'running'), true); assert.deepEqual(a.calls.load[0], { id: taskId, cid: checkId, draft: undefined }); assert.equal(a.calls.history, 1); assert.equal(a.states.at(-1).phase, 'succeeded'); assert.equal(a.states.at(-1).created, undefined); assert.match(a.states.at(-1).message, /已完成，已重新读取/)
  // 无活跃取最新终态 succeeded → GET详情并刷新历史。
  const s = setup({ list: async () => ({ items: [succeeded] }) }); assert.equal(await s.controller.restore(), true); assert.equal(s.calls.create.length, 0); assert.equal(s.calls.load.length, 1); assert.equal(s.calls.history, 1); assert.equal(s.states.at(-1).phase, 'succeeded')
  // 最近失败/取消：不读取结果、不轮询、不重新提交。
  const f = setup({ list: async () => ({ items: [job('failed', { errorCode: 'quota_exceeded' })] }) }); assert.equal(await f.controller.restore(), false); assert.equal(f.states.at(-1).phase, 'failed'); assert.equal(f.states.at(-1).job.errorCode, 'quota_exceeded'); assert.equal(f.calls.load.length, 0); assert.equal(f.calls.get.length, 0); assert.equal(f.calls.create.length, 0)
  const c = setup({ list: async () => ({ items: [job('cancelled')] }) }); assert.equal(await c.controller.restore(), false); assert.equal(c.states.at(-1).phase, 'cancelled'); assert.equal(c.calls.load.length, 0); assert.equal(c.calls.create.length, 0)
})

test('恢复兜底与错误：列表空/失败时才用本机最近jobId GET；404清理兜底；列表失败无兜底可手动重新发现；归档任务只读仍可发现成功结果', async () => {
  const succeeded = job('succeeded')
  // 列表权威为空，但本机最近jobId仍在：GET重查并恢复成功。
  const fallback = setup({ list: async () => ({ items: [] }), getRecent: () => jobId, get: async () => succeeded }); assert.equal(await fallback.controller.restore(), true); assert.equal(fallback.calls.list.length, 1); assert.equal(fallback.calls.get.length, 1, '列表空后按本机jobId只读GET重新查询'); assert.equal(fallback.calls.load.length, 1); assert.equal(fallback.states.at(-1).phase, 'succeeded'); assert.deepEqual(fallback.calls.remembered, [jobId])
  // 列表网络失败，本机jobId兜底GET成功仍可恢复（不以localStorage为唯一）。
  const fallback2 = setup({ list: async () => { throw new TypeError('offline') }, getRecent: () => jobId, get: async () => job('failed', { errorCode: 'reviewer_failed' }) }); assert.equal(await fallback2.controller.restore(), false); assert.equal(fallback2.calls.list.length, 1); assert.equal(fallback2.calls.get.length, 1); assert.equal(fallback2.states.at(-1).phase, 'failed'); assert.equal(fallback2.states.at(-1).job.errorCode, 'reviewer_failed')
  // 列表空且本机ID已404：清理并回 idle。
  const stale = setup({ list: async () => ({ items: [] }), getRecent: () => jobId, get: async () => { throw new ApiError(404, 'not_found', 'gone') } }); assert.equal(await stale.controller.restore(), false); assert.equal(stale.calls.get.length, 1); assert.equal(stale.calls.forgotten, 1); assert.equal(stale.states.at(-1).phase, 'idle')
  // 列表失败且无本机兜底：明确恢复错误可手动重试；不声称无作业/完成。
  let fail = true; const retry = setup({ list: async () => { if (fail) throw new ApiError(503, 'storage_unavailable', 'down'); return { items: [succeeded] } } }); assert.equal(await retry.controller.restore(), false); assert.equal(retry.states.at(-1).phase, 'error'); assert.equal(retry.states.at(-1).failureKind, 'recovery'); assert.equal(retry.states.at(-1).retryable, 'recovery'); assert.equal(retry.states.at(-1).busy, false); assert.match(retry.states.at(-1).error, /恢复最近异步作业失败.*不显示为完成、通过或没有作业.*重新发现最近作业/); assert.equal(retry.calls.create.length, 0); fail = false; assert.equal(await retry.controller.restore(), true); assert.equal(retry.states.at(-1).phase, 'succeeded')
  // 已归档任务仅查询/恢复，不发送写操作；恢复成功使用同一 check GET。
  const archived = setup({ taskId: '33333333-3333-4333-8333-333333333333', list: async () => ({ items: [job('succeeded', { taskId: '33333333-3333-4333-8333-333333333333' })] }), get: async () => job('succeeded', { taskId: '33333333-3333-4333-8333-333333333333' }) }); assert.equal(await archived.controller.restore(), true); assert.equal(archived.calls.load[0].id, '33333333-3333-4333-8333-333333333333'); assert.equal(archived.calls.create.length, 0); assert.equal(archived.calls.cancel.length, 0)
})

test('失败读取归档结果与手动重试只重试GET详情：job成功但loadResult失败不显示成功/不重新提交；重试成功刷新历史', async () => {
  let loadAttempt = 0; const s = setup({ list: async () => ({ items: [job('succeeded')] }), load: async () => { loadAttempt++; return loadAttempt > 1 } }); assert.equal(await s.controller.restore(), false); let state = s.states.at(-1); assert.equal(state.phase, 'error'); assert.equal(state.failureKind, 'result_load_failed'); assert.equal(state.retryable, 'result'); assert.equal(state.resultLoaded, false); assert.equal(state.job.status, 'succeeded'); assert.match(state.error, /作业已成功归档为检查.*读取该归档详情失败.*未展示为检查结果，也未当作通过.*只重试 GET 详情，不会重新提交或创建作业/); assert.equal(s.calls.load.length, 1); assert.equal(s.calls.create.length, 0); assert.equal(s.calls.history, 0)
  assert.equal(await s.controller.retryResultLoad(), true); state = s.states.at(-1); assert.equal(state.phase, 'succeeded'); assert.equal(state.retryable, undefined); assert.equal(s.calls.load.length, 2); assert.equal(s.calls.create.length, 0); assert.equal(s.calls.list.length, 1, '重试结果不重查/重建作业'); assert.equal(s.calls.history, 1)
})
