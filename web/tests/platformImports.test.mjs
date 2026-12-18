import test from 'node:test'
import assert from 'node:assert/strict'
import { ApiError } from '../src/lib/api.ts'
import { CheckBlockedError } from '../src/operator/assistant/platformChecks.ts'
import {
  IMPORT_FILE_LIMIT, IMPORT_HISTORY_DEFAULT_LIMIT, IMPORT_HISTORY_MAX_LIMIT, ImportContractError, PlatformImportController,
  buildAdoptionPreview, createTaskImport, downloadTaskImportOriginal, evidenceLocation, extractionStatusLabel, filterImportHistory,
  getTaskImport, importErrorMessage, importHistoryErrorMessage, importHistoryBucket, importHistoryStatusLabel, importListQuery, listTaskImports,
  normalizeImportHistoryFilters, IMPORT_HISTORY_OBJECT_INDEX_MAX,
  proposalCandidateText, proposalIsWritable, proposalLocations, proposalReasonText, proposalStatusLabel,
  validateImportFile, validateImportListPage, validateImportRecord, validateImportSelections, validateImportSummary,
} from '../src/operator/assistant/platformImports.ts'

const guides = [
  { fieldId: 'form_cover_unit_name', section: '封面 单位名称', docType: 'filing_form' },
  { fieldId: 'form_t1_01_unit_name', section: '表一 单位名称', docType: 'filing_form' },
  { fieldId: 'report_sign_unit', section: '报告落款单位', docType: 'grading_report' },
  { fieldId: 'form_t2_01_system_name', section: '系统名称', docType: 'filing_form' },
  { fieldId: 'report_title_name', section: '报告标题', docType: 'grading_report' },
  { fieldId: 'report_conclusion_name', section: '报告结论名称', docType: 'grading_report' },
  { fieldId: 'report_summary_name', section: '报告汇总名称', docType: 'grading_report' },
  { fieldId: 'form_t6_01_name', section: '表六 数据名称', docType: 'filing_form' },
  { fieldId: 'form_t6_03_category', section: '表六 数据类别', docType: 'filing_form' },
  { fieldId: 'form_t2_04_business_description', section: '业务描述', docType: 'filing_form' },
]
const target = { taskId: 'task-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', extraSheets: 1 }
function map(fieldId, value, section = guides.find(g => g.fieldId === fieldId).section) {
  return { fieldId, section, docType: guides.find(g => g.fieldId === fieldId).docType, relation: 'same_fact', value }
}
function proposal(itemId, overrides = {}) {
  return {
    itemId, source: { semantic: 'test', label: '测试候选' }, sourceStatus: 'extracted',
    rawValue: '原件原文', normalizedCandidate: '规范化文本', status: 'ready', targetScope: 'object',
    mappedFields: [], affectedFieldIds: [], evidence: [], ownership: { scope: 'object' }, reasons: [], ...overrides,
  }
}
function rawRecord(overrides = {}, proposalsOverride) {
  const proposals = proposalsOverride ?? [
    proposal('u1', { source: { semantic: 'unit_name', label: '单位名称' }, targetScope: 'unit', candidateValue: '新单位',
      mappedFields: [map('form_cover_unit_name', '新单位'), map('form_t1_01_unit_name', '新单位'), map('report_sign_unit', '新单位')],
      affectedFieldIds: ['form_cover_unit_name', 'form_t1_01_unit_name', 'report_sign_unit'],
      evidence: [{ precision: 'cell', table: 1, row: 4, column: 2, quote: '新单位' }] }),
    proposal('o1', { source: { semantic: 'object_name', label: '定级对象名称' }, targetScope: 'object', candidateValue: '新系统',
      mappedFields: [map('form_t2_01_system_name', '新系统'), map('report_title_name', '新系统'),
        map('report_conclusion_name', '新系统'), map('report_summary_name', '新系统')],
      affectedFieldIds: ['form_t2_01_system_name', 'report_title_name', 'report_conclusion_name', 'report_summary_name'],
      evidence: [{ precision: 'paragraph', paragraph: 8, quote: '新系统' }] }),
    proposal('d1', { source: { semantic: 'data_item_name', label: '数据项名称' }, targetScope: 'data_item', targetRef: 'obj/table/1',
      candidateValue: '用户信息', mappedFields: [map('form_t6_01_name', '用户信息')], affectedFieldIds: ['form_t6_01_name'],
      evidence: [{ precision: 'cell', table: 2, row: 3, column: 2, quote: '用户信息' }] }),
    proposal('d2', { source: { semantic: 'data_category', label: '数据类别' }, targetScope: 'data_item', targetRef: 'obj/table/1',
      candidateValue: '个人信息', mappedFields: [map('form_t6_03_category', '个人信息')], affectedFieldIds: ['form_t6_03_category'],
      evidence: [{ precision: 'cell', table: 2, row: 3, column: 3, quote: '个人信息' }] }),
    proposal('r1', { source: { semantic: 'service_audience', label: '服务对象' }, status: 'needs_review',
      rawValue: '师生', normalizedCandidate: '校内人员', mappedFields: [map('form_t2_04_business_description', '')],
      reasons: [{ code: 'source_ambiguous', message: '原件提取存在歧义，请对照原文核实服务对象' }],
      sourceReasons: ['审核服务提示：原句跨页'] }),
    proposal('x1', { source: { semantic: 'unknown_field', label: '未知字段' }, status: 'unsupported', rawValue: '未识别值',
      reasons: [{ code: 'unknown_semantic', message: '当前版本助手映射不支持该提取语义' }] }),
    proposal('e1', { source: { semantic: 'business_description', label: '业务描述' }, status: 'ready', targetScope: 'object',
      mappedFields: [map('form_t2_04_business_description', '')], evidence: [{ precision: 'section', section: '业务描述' }] }),
  ]
  return {
    importId: 'import-1', taskId: 'task-1', revision: 5, objectIndex: 1, materialKind: 'filing_form',
    fileName: '2025备案表.docx', fileDigest: 'c'.repeat(64), extractionStatus: 'partial', reviewerRevision: 'reviewer-r1',
    resourceVersion: 'rv-1', guideVersion: 'g1', mappingVersion: 'm1', createdAt: '2026-12-18T10:00:00Z',
    proposal: { contractVersion: 'extraction-proposals.v1', extractionContractVersion: 'extraction.v1', extractionStatus: 'partial',
      extractionUnsupportedReasons: ['扫描区域无法可靠定位，未识别项留待人工'], guideVersion: 'g1', mappingVersion: 'm1', resourceVersion: 'rv-1',
      counts: { total: 7, ready: 4, needsReview: 1, unsupported: 2 }, proposals }, ...overrides,
  }
}
const record = validateImportRecord(rawRecord(), { taskId: 'task-1', revision: 5, objectIndex: 1, materialKind: 'filing_form' })
const batch = {
  shared: { form_cover_unit_name: '旧单位', form_t1_01_unit_name: '旧单位' },
  objects: [
    { name: '图书系统', values: { report_sign_unit: '旧单位' }, sheets: [] },
    { name: '教务系统', values: { form_t2_01_system_name: '旧系统', report_title_name: '旧系统',
      report_conclusion_name: '旧系统', report_summary_name: '旧系统', report_sign_unit: '旧单位', form_t2_04_business_description: '旧描述' },
      sheets: [{ values: { form_t6_01_name: '旧数据' } }, { values: { form_t6_01_name: '旧数据', form_t6_03_category: '旧类别' } }] },
  ],
}
const context = {
  objectCount: 2, sheetCount: 2, objectLabel: i => batch.objects[i].name, sheetLabel: (oi, si) => oi === 1 && si === 1 ? '交易信息' : '',
  currentValue(location) {
    if (location.scope === 'shared') return batch.shared[location.fieldId] ?? ''
    const object = batch.objects[location.objectIndex]
    if (location.scope === 'sheet') return object.sheets[location.sheetIndex].values[location.fieldId] ?? ''
    return object.values[location.fieldId] ?? ''
  },
}
const detail = (revision) => ({ id: 'task-1', title: '任务', status: 'active', resourceVersion: 'rv-1', currentRevision: revision,
  createdAt: '2026-12-18T09:00:00Z', updatedAt: '2026-12-18T10:00:00Z', content: { schemaVersion: 1, shared: {}, objects: [], selected: 0 } })

test('平台取件客户端用 multipart 只发送 request 与单个 DOCX，校验 20 MiB 与扩展名', async t => {
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url, init }); return Response.json(rawRecord(), { status: 201 }) })
  const file = new File([new Uint8Array([80, 75, 3, 4])], '备案表.docx', { type: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document' })
  await createTaskImport('task-1', file, { expectedRevision: 5, materialKind: 'filing_form', objectIndex: 1 })
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task-1/imports')
  assert.equal(calls[0].init.method, 'POST')
  assert.equal(calls[0].init.headers.has('Content-Type'), false, 'FormData 由浏览器生成 multipart boundary')
  const form = calls[0].init.body
  assert.deepEqual([...form.keys()].sort(), ['original', 'request'])
  assert.deepEqual(JSON.parse(form.get('request')), { expectedRevision: 5, materialKind: 'filing_form', objectIndex: 1 })
  assert.equal(form.get('original').name, '备案表.docx')
  assert.equal(form.get('original').size, 4)
  assert.throws(() => validateImportFile({ name: '旧表.doc', size: 100 }), /只接受单个 DOCX/)
  assert.throws(() => validateImportFile({ name: '扫描件.pdf', size: 100 }), /只接受单个 DOCX/)
  assert.throws(() => validateImportFile({ name: '空.docx', size: 0 }), /为空/)
  assert.throws(() => validateImportFile({ name: '过大.docx', size: IMPORT_FILE_LIMIT + 1 }), /超过 20 MiB/)
})

test('取件响应严格校验任务、修订、对象、材料类别及明确映射值，原件可单独鉴权下载', async t => {
  assert.equal(record.importId, 'import-1')
  assert.equal(record.proposal.proposals.length, 7)
  assert.equal(record.extractionStatus, 'partial')
  assert.deepEqual(record.proposal.extractionUnsupportedReasons, ['扫描区域无法可靠定位，未识别项留待人工'])
  for (const [change, pattern] of [[{ taskId: 'other' }, /不属于当前任务/], [{ revision: 4 }, /不是当前已保存修订/],
    [{ objectIndex: 0 }, /对象与当前对象不一致/], [{ materialKind: 'classification_report' }, /来源材料类别/]]) {
    assert.throws(() => validateImportRecord(rawRecord(change), { taskId: 'task-1', revision: 5, objectIndex: 1, materialKind: 'filing_form' }), pattern)
  }
  const badMapped = rawRecord({}, [proposal('bad', { mappedFields: [{ fieldId: 'form_t2_04_business_description', value: 123 }] })])
  assert.throws(() => validateImportRecord(badMapped, { taskId: 'task-1' }), ImportContractError)
  const unsupported = record.proposal.proposals.find(item => item.itemId === 'x1')
  assert.equal(proposalStatusLabel(unsupported.status), '不支持或无法识别')
  assert.match(proposalReasonText(unsupported).join('；'), /不支持该提取语义/)
  const review = record.proposal.proposals.find(item => item.itemId === 'r1')
  assert.match(proposalReasonText(review).join('；'), /存在歧义.*跨页/)
  assert.match(evidenceLocation(record.proposal.proposals[2].evidence[0]), /表格 2 · 第 3 行 · 第 2 列/)
  assert.match(evidenceLocation(record.proposal.proposals[1].evidence[0]), /第 8 段/)
  assert.match(extractionStatusLabel(record.extractionStatus), /部分完成/)
  const bytes = new Uint8Array([80, 75, 3, 4])
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    assert.equal(url, '/api/operator/filing-assistant/tasks/task-1/imports/import-1/original')
    assert.equal(init.method, 'GET')
    return new Response(bytes, { headers: { 'Content-Type': 'application/vnd.openxmlformats-officedocument.wordprocessingml.document' } })
  })
  assert.equal((await downloadTaskImportOriginal('task-1', 'import-1')).size, 4)
})

test('只允许勾选 ready 且映射有完整值的候选；data_item 必须由用户明确选表六，非 data 不带 sheetIndex', () => {
  const [unit, object, data, , review, unsupported, empty] = record.proposal.proposals
  assert.equal(proposalIsWritable(unit), true)
  assert.equal(proposalIsWritable(data), true)
  assert.equal(proposalIsWritable(review), false)
  assert.equal(proposalIsWritable(unsupported), false)
  assert.equal(proposalIsWritable(empty), false)
  assert.equal(proposalCandidateText(unit), '新单位')
  assert.equal(proposalCandidateText(empty), '无可用候选值')
  let current = validateImportSelections(record, {
    r1: { selected: true }, x1: { selected: true }, e1: { selected: true },
  }, 2, 2)
  assert.equal(current.issues.some(text => /不是 ready/.test(text)), true)
  assert.equal(current.issues.some(text => /没有完整明确/.test(text)), true)
  assert.equal(current.issues.some(text => /不支持/.test(text)) || current.issues.some(text => /不是 ready/.test(text)), true)
  // data_item 未选表六：即使其他候选有效，也不得发送 apply。
  current = validateImportSelections(record, { u1: { selected: true }, d1: { selected: true } }, 2, 2)
  assert.match(current.issues.join('；'), /必须明确选择目标表六/)
  const chosen = validateImportSelections(record, { u1: { selected: true }, d1: { selected: true, sheetIndex: 1 }, d2: { selected: true, sheetIndex: 1 } }, 2, 2)
  assert.deepEqual(chosen.issues, [])
  assert.deepEqual(chosen.selections, [{ proposalId: 'u1' }, { proposalId: 'd1', sheetIndex: 1 }, { proposalId: 'd2', sheetIndex: 1 }])
  assert.equal('sheetIndex' in chosen.selections[0], false)
  assert.match(validateImportSelections(record, { d1: { selected: true, sheetIndex: 2 } }, 2, 2).issues.join(), /必须明确选择目标表六/)
})

test('批量预览按共享/全部对象/指定表六展开影响范围，显示当前值与候选值；重复目标不生成可写计划', () => {
  const selections = { u1: { selected: true }, o1: { selected: true }, d1: { selected: true, sheetIndex: 1 } }
  const preview = buildAdoptionPreview(record, selections, context)
  assert.deepEqual(preview.issues, [])
  assert.equal(preview.rows.length, 9, 'unit 2共享+2对象伴随，object 4本对象，data_item 1指定表六')
  const unitShared = preview.rows.filter(row => row.proposalId === 'u1' && row.scope === 'shared')
  assert.deepEqual(unitShared.map(row => row.fieldId), ['form_cover_unit_name', 'form_t1_01_unit_name'])
  assert.equal(unitShared.every(row => row.before === '旧单位' && row.after === '新单位' && row.changed), true)
  const companions = preview.rows.filter(row => row.proposalId === 'u1' && row.fieldId === 'report_sign_unit')
  assert.deepEqual(companions.map(row => row.objectIndex), [0, 1], 'unit 同事实伴随字段写入全部对象，不只当前对象')
  const objectRows = preview.rows.filter(row => row.proposalId === 'o1')
  assert.equal(objectRows.length, 4)
  assert.equal(objectRows.every(row => row.scope === 'object' && row.objectIndex === 1 && row.changed), true)
  const dataRow = preview.rows.find(row => row.proposalId === 'd1')
  assert.equal(dataRow.scope, 'sheet')
  assert.equal(dataRow.objectIndex, 1)
  assert.equal(dataRow.sheetIndex, 1)
  assert.equal(dataRow.before, '旧数据')
  assert.equal(dataRow.after, '用户信息')
  assert.match(dataRow.targetLabel, /对象 2（教务系统） · 表六 2（交易信息） · 表六 数据名称/)
  // 同一表六的旧值确实来自用户明确选择，不会用第一张默认值。
  assert.equal(batch.objects[1].sheets[0].values.form_t6_01_name, '旧数据')
  const noSheet = buildAdoptionPreview(record, { d1: { selected: true } }, context)
  assert.match(noSheet.issues.join(), /必须明确选择/)
  assert.equal(noSheet.rows.length, 0)
  // 两个候选落到同一对象字段时，前端阻止批量 apply。
  const duplicateRaw = rawRecord({}, [
    proposal('a', { mappedFields: [map('form_t2_01_system_name', '候选甲')] }),
    proposal('b', { mappedFields: [map('form_t2_01_system_name', '候选乙')] }),
  ])
  const duplicate = validateImportRecord(duplicateRaw, { taskId: 'task-1' })
  const clash = validateImportSelections(duplicate, { a: { selected: true }, b: { selected: true } }, 2, 2)
  assert.match(clash.issues.join('；'), /多个所选候选指向同一目标.*系统名称/)
})

function setup(overrides = {}) {
  const states = [], changes = [], calls = { prepare: 0, create: 0, get: 0, apply: [], undo: [], fetch: 0, list: [] }
  let listImpl = overrides.list ?? (async () => ({ items: [] }))
  let applyImpl = overrides.apply ?? (async () => ({ taskId: 'task-1', revision: 6 }))
  let undoImpl = overrides.undo ?? (async () => ({ taskId: 'task-1', revision: 7 }))
  let fetchImpl = overrides.fetchTask ?? (async () => detail(overrides.resultRevision ?? (calls.fetch === 1 ? 6 : 7)))
  const controller = new PlatformImportController({
    taskId: () => typeof overrides.taskId === 'function' ? overrides.taskId() : overrides.taskId ?? 'task-1',
    guides: () => guides, sheetCount: () => 2, objectCount: () => 2,
    prepare: async () => { calls.prepare++; if (overrides.prepareImpl) return await overrides.prepareImpl(calls.prepare); if (overrides.prepareError) throw overrides.prepareError; return overrides.target ?? target },
    onState: state => states.push(state),
    onTaskDetail: (value, change) => { changes.push({ value, change }); if (overrides.onTaskDetail) overrides.onTaskDetail(value, change) },
    createImport: async (id, file, input) => { calls.create++; calls.createInput = input; return overrides.raw ?? rawRecord() },
    getImport: async (id, importId) => { calls.get++; return overrides.raw ?? rawRecord() },
    applyImport: async (id, importId, input) => { calls.apply.push({ id, importId, input }); return await applyImpl(id, importId, input) },
    undoImport: async (id, importId, input) => { calls.undo.push({ id, importId, input }); return await undoImpl(id, importId, input) },
    listImports: async (id, query, signal) => { calls.list.push({ id, query, signal }); return await listImpl(id, query, signal) },
    fetchTask: async id => { calls.fetch++; return await fetchImpl(id) },
    currentRevision: overrides.currentRevision, objectIndex: overrides.objectIndex,
    now: () => overrides.now ?? '2026-12-18T11:00:00Z',
    makeId: (() => { let n = 0; return prefix => prefix + '-' + (++n) })(),
  })
  return { controller, states, changes, calls, setApply(fn) { applyImpl = fn }, setUndo(fn) { undoImpl = fn }, setFetch(fn) { fetchImpl = fn }, setList(fn) { listImpl = fn } }
}
const file = new File([new Uint8Array([80, 75, 3, 4])], '备案表.docx')

async function loaded(setupResult) {
  await setupResult.controller.loadImport('import-1')
  return setupResult
}

test('上传取证先过保存闸门；同步状态 importing → ready，候选仅展示不自动写入', async () => {
  const blocked = setup({ prepareError: new CheckBlockedError('当前任务存在版本冲突，未启动检查。') })
  await blocked.controller.importEvidence(file, 'filing_form')
  assert.equal(blocked.calls.prepare, 1)
  assert.equal(blocked.calls.create, 0, '保存失败/冲突时不调用取证')
  assert.equal(blocked.states.at(-1).phase, 'error')
  assert.match(blocked.states.at(-1).error, /版本冲突.*未启动检查/)
  assert.equal(blocked.states.at(-1).record, undefined)

  const ok = setup({ prepareImpl: async () => { await gate; return target } })
  let release
  const gate = new Promise(resolve => { release = resolve })
  const running = ok.controller.importEvidence(file, 'filing_form')
  await Promise.resolve()
  assert.equal(ok.states.at(-1).phase, 'importing')
  assert.equal(ok.states.at(-1).busy, true)
  assert.equal(ok.states.at(-1).record, undefined)
  release(); await running
  assert.deepEqual(ok.calls.createInput, { expectedRevision: 5, materialKind: 'filing_form', objectIndex: 1 })
  assert.equal(ok.calls.apply.length, 0)
  assert.equal(ok.changes.length, 0, '取证完成不能自动采纳或更新任务')
  assert.equal(ok.states.at(-1).phase, 'ready')
  assert.equal(ok.states.at(-1).busy, false)
  assert.equal(ok.states.at(-1).record.importId, 'import-1')
  assert.deepEqual(ok.states.at(-1).selections, {})
})

test('控制器只接受 ready 有值候选；data_item 选表六前不可勾选，切换非法表六自动取消；可重读归档记录', async () => {
  const s = await loaded(setup())
  const c = s.controller
  assert.equal(c.setSelected('r1', true), false)
  assert.equal(c.setSelected('x1', true), false)
  assert.equal(c.setSelected('e1', true), false)
  assert.equal(c.setSelected('d1', true), false, '未明确选择目标表六前禁止勾选 data_item')
  assert.equal(c.setSelected('u1', true), true)
  assert.equal(c.setSelected('o1', true), true)
  c.selectAllEligible()
  assert.equal(c.setSelected('d1', true), false)
  assert.equal(c.setSheet('d1', 1), true)
  assert.equal(c.setSelected('d1', true), true)
  assert.deepEqual(c.selectionPlan().selections, [{ proposalId: 'u1' }, { proposalId: 'o1' }, { proposalId: 'd1', sheetIndex: 1 }])
  c.setSheet('d1', 2)
  assert.deepEqual(c.selectionPlan().selections, [{ proposalId: 'u1' }, { proposalId: 'o1' }])
  c.setSheet('d1', 0); c.setSelected('d1', true)
  assert.deepEqual(c.selectionPlan().selections.at(-1), { proposalId: 'd1', sheetIndex: 0 })
  assert.equal(s.calls.apply.length, 0, '勾选和选表六不会写任务')
  const reload = setup(); await reload.controller.loadImport('import-1')
  assert.equal(reload.calls.get, 1)
  assert.equal(reload.calls.apply.length, 0)
  assert.equal(reload.states.at(-1).record.fileName, '2025备案表.docx')
})

test('采纳先保存并核对 import 基准，再原子提交 selections；回执后重读详情才显示平台第N版确认', async () => {
  const s = await loaded(setup())
  s.controller.setSelected('u1', true); s.controller.setSheet('d1', 1); s.controller.setSelected('d1', true)
  assert.equal(s.changes.length, 0, '打开候选、勾选、选表六都不改任务')
  assert.equal(await s.controller.applySelected(), true)
  assert.equal(s.calls.prepare, 1, '打开候选只读不写；实际采纳前必须经过一次 flush 保存闸门')
  assert.equal(s.calls.apply.length, 1)
  assert.deepEqual(s.calls.apply[0], { id: 'task-1', importId: 'import-1', input: {
    expectedRevision: 5, operationId: 'extract-apply-1', selections: [{ proposalId: 'u1' }, { proposalId: 'd1', sheetIndex: 1 }],
  } })
  assert.deepEqual(Object.keys(s.calls.apply[0].input).sort(), ['expectedRevision', 'operationId', 'selections'])
  assert.deepEqual(Object.keys(s.calls.apply[0].input.selections[0]), ['proposalId'])
  assert.equal(s.calls.fetch, 1)
  assert.equal(s.changes.length, 1)
  assert.equal(s.changes[0].value.currentRevision, 6)
  assert.deepEqual(s.changes[0].change, { kind: 'apply', importId: 'import-1', revision: 6 })
  assert.equal(s.states.at(-1).phase, 'applied')
  assert.equal(s.states.at(-1).busy, false)
  assert.equal(s.states.at(-1).applied.revision, 6)
  assert.deepEqual(s.states.at(-1).selections, {})
  assert.equal(s.states.some(state => state.phase === 'applied' && state.busy), false)
})

test('保存基准或资源过期、对象切换、重复目标均在发 apply 前阻止；服务端 selection_not_ready 也不改本页', async () => {
  const stale = await loaded(setup({ target: { ...target, revision: 6 } }))
  stale.controller.setSelected('o1', true)
  assert.equal(await stale.controller.applySelected(), false)
  assert.equal(stale.calls.apply.length, 0)
  assert.match(stale.states.at(-1).error, /基于平台第 5 版，当前已保存为第 6 版.*重新取证/)
  const switched = await loaded(setup({ target: { ...target, objectIndex: 0 } }))
  switched.controller.setSelected('o1', true)
  assert.equal(await switched.controller.applySelected(), false)
  assert.equal(switched.calls.apply.length, 0)
  assert.match(switched.states.at(-1).error, /切换到其他定级对象/)
  const resources = await loaded(setup({ target: { ...target, resourceVersion: 'rv-2' } }))
  resources.controller.setSelected('o1', true)
  assert.equal(await resources.controller.applySelected(), false)
  assert.match(resources.states.at(-1).error, /资源版本已变化.*未发起采纳/)
  const duplicateRaw = rawRecord({}, [proposal('a', { mappedFields: [map('form_t2_01_system_name', '甲')] }),
    proposal('b', { mappedFields: [map('form_t2_01_system_name', '乙')] })])
  const clash = await loaded(setup({ raw: duplicateRaw }))
  assert.equal(clash.controller.setSelected('a', true), true); assert.equal(clash.controller.setSelected('b', true), true)
  assert.equal(await clash.controller.applySelected(), false)
  assert.equal(clash.calls.apply.length, 0)
  assert.match(clash.states.at(-1).error, /多个所选候选指向同一目标/)
  const refused = await loaded(setup({ apply: async () => { throw new ApiError(409, 'selection_not_ready', '候选未就绪') } }))
  refused.controller.setSelected('o1', true)
  assert.equal(await refused.controller.applySelected(), false)
  assert.equal(refused.calls.apply.length, 1)
  assert.equal(refused.changes.length, 0)
  assert.equal(refused.states.at(-1).phase, 'error')
  assert.match(refused.states.at(-1).error, /未就绪.*未写入任何字段/)
})

test('采纳网络结果未知时保留操作号与同一 selections，重试不自动换号；确认回执后重读失败只重试 GET', async () => {
  let attempt = 0
  const s = await loaded(setup({ apply: async () => { attempt++; if (attempt === 1) throw new TypeError('network down'); return { taskId: 'task-1', revision: 6 } } }))
  s.controller.setSelected('o1', true)
  assert.equal(await s.controller.applySelected(), false)
  assert.equal(s.states.at(-1).pendingKind, 'apply')
  assert.match(s.states.at(-1).error, /结果尚未确认.*同一操作号.*不自动重复写入/)
  assert.equal(s.controller.setSelected('u1', true), false, '结果未知期间锁定选择，避免改选后重放旧请求')
  assert.equal(await s.controller.applySelected(), true)
  assert.equal(s.calls.apply.length, 2)
  assert.equal(s.calls.apply[1].input.operationId, s.calls.apply[0].input.operationId)
  assert.deepEqual(s.calls.apply[1].input.selections, s.calls.apply[0].input.selections)
  assert.equal(s.states.at(-1).phase, 'applied')
  assert.equal(s.states.at(-1).pendingKind, undefined)

  let fetches = 0
  const r = await loaded(setup({ fetchTask: async () => { fetches++; if (fetches === 1) throw new TypeError('detail offline'); return detail(6) } }))
  r.controller.setSelected('o1', true)
  assert.equal(await r.controller.applySelected(), false)
  assert.equal(r.calls.apply.length, 1)
  assert.equal(r.calls.fetch, 1)
  assert.equal(r.changes.length, 0, '未读到新详情前不冒充页面已经更新')
  assert.equal(r.states.at(-1).pendingKind, 'reload')
  assert.equal(r.states.at(-1).applied.revision, 6)
  assert.match(r.states.at(-1).error, /平台已确认采纳并生成第 6 版.*不会重复采纳/)
  await r.controller.retryDetailLoad()
  assert.equal(r.calls.apply.length, 1, '重试读取不重复 apply')
  assert.equal(r.calls.fetch, 2)
  assert.equal(r.changes.length, 1)
  assert.equal(r.states.at(-1).phase, 'applied')
})

test('撤销前再次保存并只撤销最近采纳批次；生成新版本并重读详情，不直接改本页', async () => {
  const s = await loaded(setup())
  s.controller.setSelected('o1', true); await s.controller.applySelected()
  assert.equal(s.states.at(-1).applied.importId, 'import-1')
  const beforeUndo = s.calls.prepare
  assert.equal(await s.controller.undoLast(), true)
  assert.equal(s.calls.prepare, beforeUndo + 1, '撤销前先经过保存闸门')
  assert.equal(s.calls.undo.length, 1)
  assert.deepEqual({ ...s.calls.undo[0], input: { ...s.calls.undo[0].input, operationId: 'extract-undo' } },
    { id: 'task-1', importId: 'import-1', input: { expectedRevision: 5, operationId: 'extract-undo' } })
  assert.match(s.calls.undo[0].input.operationId, /^extract-undo-/)
  assert.deepEqual(Object.keys(s.calls.undo[0].input).sort(), ['expectedRevision', 'operationId'])
  assert.equal(s.calls.fetch, 2)
  assert.equal(s.changes.length, 2)
  assert.deepEqual(s.changes[1].change, { kind: 'undo', importId: 'import-1', revision: 7 })
  assert.equal(s.states.at(-1).phase, 'undone')
  assert.equal(s.states.at(-1).applied, undefined)
  assert.equal(s.states.at(-1).undone.revision, 7)
})

test('撤销遇后续编辑 409 undo_conflict：保留平台新编辑、列出冲突字段、不清空 applied；结果未知沿用操作号', async () => {
  const conflicts = [
    { scope: 'shared', fieldId: 'form_cover_unit_name' },
    { scope: 'object', objectIndex: 1, fieldId: 'form_t2_01_system_name' },
    { scope: 'sheet', objectIndex: 1, sheetIndex: 1, fieldId: 'form_t6_01_name' },
  ]
  const s = await loaded(setup({ undo: async () => { throw new ApiError(409, 'undo_conflict', '字段已变化', { conflicts }) } }))
  s.controller.setSelected('o1', true); await s.controller.applySelected()
  const changesBefore = s.changes.length
  assert.equal(await s.controller.undoLast(), false)
  assert.equal(s.calls.undo.length, 1)
  assert.equal(s.calls.fetch, 1, '冲突时不再 GET 覆盖当前编辑')
  assert.equal(s.changes.length, changesBefore, '不在客户端恢复任何字段')
  assert.equal(s.states.at(-1).phase, 'error')
  assert.equal(s.states.at(-1).applied.revision, 6)
  assert.equal(s.states.at(-1).pendingKind, undefined)
  const message = s.states.at(-1).error
  assert.match(message, /撤销未执行/)
  assert.match(message, /共享栏目「封面 单位名称」/)
  assert.match(message, /对象 2 的「系统名称」/)
  assert.match(message, /对象 2 的表六 2「表六 数据名称」/)
  assert.match(message, /后来的编辑保持不变/)

  let attempt = 0
  const uncertain = await loaded(setup({ undo: async () => { attempt++; if (attempt === 1) throw new TypeError('response lost'); return { taskId: 'task-1', revision: 7 } } }))
  uncertain.controller.setSelected('o1', true); await uncertain.controller.applySelected()
  assert.equal(await uncertain.controller.undoLast(), false)
  assert.equal(uncertain.states.at(-1).pendingKind, 'undo')
  assert.match(uncertain.states.at(-1).error, /撤销结果尚未确认.*同一操作号.*不自动重复撤销/)
  assert.equal(await uncertain.controller.undoLast(), true)
  assert.equal(uncertain.calls.undo.length, 2)
  assert.equal(uncertain.calls.undo[1].input.operationId, uncertain.calls.undo[0].input.operationId)
  assert.equal(uncertain.states.at(-1).phase, 'undone')
})

test('保存冲突会阻止需先保存的撤销；错误映射覆盖资源/取证繁忙/不支持/无批次且从不声称成功写入', async () => {
  const blocked = await loaded(setup({ prepareImpl: async call => {
    if (call === 1) return target
    throw new CheckBlockedError('当前任务存在版本冲突，未启动检查。')
  } }))
  blocked.controller.setSelected('o1', true)
  assert.equal(await blocked.controller.applySelected(), true)
  assert.equal(blocked.states.at(-1).phase, 'applied')
  assert.equal(await blocked.controller.undoLast(), false)
  assert.equal(blocked.calls.undo.length, 0, '保存冲突时不发送撤销')
  assert.equal(blocked.calls.fetch, 1, '不清空当前任务或覆盖新编辑')
  assert.equal(blocked.states.at(-1).applied.revision, 6)
  assert.match(blocked.states.at(-1).error, /版本冲突.*未启动检查/)
  assert.match(importErrorMessage(new ApiError(409, 'resource_version_mismatch', '旧资源'), '采纳候选'), /资源版本已变化.*未写入任何字段/)
  assert.match(importErrorMessage(new ApiError(409, 'import_stale', '旧取证'), '采纳候选'), /基于旧任务修订.*重新取证/)
  assert.match(importErrorMessage(new ApiError(409, 'sheet_required', '需要表六'), '采纳候选'), /必须明确选择.*未写入任何字段/)
  assert.match(importErrorMessage(new ApiError(409, 'selection_conflict', '冲突'), '采纳候选'), /重复目标.*未写入任何字段/)
  assert.match(importErrorMessage(new ApiError(429, 'extraction_busy', '繁忙'), '上传取证'), /正忙.*没有写入任何字段/)
  assert.match(importErrorMessage(new ApiError(503, 'reviewer_unavailable', '不可用'), '上传取证'), /审核取证服务暂不可用/)
  assert.match(importErrorMessage(new ApiError(504, 'extraction_timeout', '超时'), '上传取证'), /超时.*未写入任何字段/)
  assert.match(importErrorMessage(new ApiError(409, 'nothing_to_undo', '没有批次'), '撤销采纳'), /没有可撤销.*任务未改变/)
  assert.match(importErrorMessage(new ApiError(502, 'assistant_failed', '映射失败'), '上传取证'), /候选映射暂时失败.*未写入任何字段/)
  assert.match(importErrorMessage(new TypeError('offline'), '采纳候选'), /无法连接.*未完成.*本页内容仍保留/)
})

test('页面重载可恢复最近采纳回执供撤销；平台返回 nothing_to_undo 时清除过期入口且不改任务', async () => {
  const applied = { importId: 'import-1', revision: 6, proposalIds: ['o1'], operationId: 'old-op' }
  const restored = setup({ resultRevision: 7 })
  restored.controller.restoreApplied(applied)
  assert.equal(restored.states.at(-1).applied.revision, 6)
  assert.equal(restored.states.at(-1).busy, false)
  assert.equal(await restored.controller.undoLast(), true, '恢复的入口仍须经平台撤销校验并重读')
  assert.equal(restored.calls.prepare, 1)
  assert.equal(restored.calls.undo[0].importId, 'import-1')
  const gone = setup({ undo: async () => { throw new ApiError(409, 'nothing_to_undo', '没有可撤销批次') } })
  gone.controller.restoreApplied(applied)
  assert.equal(await gone.controller.undoLast(), false)
  assert.equal(gone.states.at(-1).applied, undefined, '已无可撤销批次时移除旧快捷入口')
  assert.equal(gone.changes.length, 0)
  assert.match(gone.states.at(-1).error, /没有可撤销.*任务未改变/)
})

function historySummary(importId, overrides = {}) {
  return { importId, taskId: 'task-1', revision: 5, objectIndex: 1, materialKind: 'filing_form', fileName: importId + '.docx',
    fileDigest: 'd'.repeat(64), extractionStatus: 'extracted', reviewerRevision: '', resourceVersion: 'rv-1',
    guideVersion: 'g1', mappingVersion: 'm1', counts: { total: 7, ready: 4, needsReview: 1, unsupported: 2 },
    createdAt: '2026-12-18T10:00:00Z', adoptionStatus: 'never_applied', ...overrides }
}
function appliedSummary(importId, overrides = {}) {
  return historySummary(importId, { adoptionStatus: 'applied', appliedRevision: 6, appliedAt: '2026-12-18T10:05:00Z', ...overrides })
}
function undoneSummary(importId, overrides = {}) {
  return historySummary(importId, { adoptionStatus: 'undone', appliedRevision: 6, appliedAt: '2026-12-18T10:05:00Z',
    undoneRevision: 7, undoneAt: '2026-12-18T10:10:00Z', ...overrides })
}

test('历史取件客户端只发 GET /imports 的合法 limit/cursor，严格校验最终摘要、状态组与稳定分页', async t => {
  assert.equal(IMPORT_HISTORY_DEFAULT_LIMIT, 20); assert.equal(IMPORT_HISTORY_MAX_LIMIT, 100)
  assert.equal(importListQuery(), ''); assert.equal(importListQuery({ limit: 20 }), '?limit=20')
  assert.equal(importListQuery({ cursor: 'b3BhcXVl_-9' }), '?cursor=b3BhcXVl_-9')
  for (const bad of [{ limit: 0 }, { limit: 101 }, { limit: 1.5 }, { limit: '20' }, { cursor: '' }, { cursor: 'bad cursor' }, { cursor: 'a\nb' }, { filter: 'applied' }]) {
    assert.throws(() => importListQuery(bad), ImportContractError, JSON.stringify(bad))
  }
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url, init }); return Response.json({ items: [historySummary('import-c')] }) })
  await listTaskImports('task-1')
  await listTaskImports('task-1', { limit: 2, cursor: 'next_-1' })
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task-1/imports'); assert.equal(calls[0].init.method, 'GET')
  assert.equal(calls[1].url, '/api/operator/filing-assistant/tasks/task-1/imports?limit=2&cursor=next_-1')
  const never = validateImportSummary(historySummary('import-c'), { taskId: 'task-1' })
  assert.equal(never.adoptionStatus, 'never_applied'); assert.equal(Object.hasOwn(never, 'appliedRevision'), false)
  assert.deepEqual(never.counts, { total: 7, ready: 4, needsReview: 1, unsupported: 2 })
  assert.equal(validateImportSummary(appliedSummary('import-c'), { taskId: 'task-1' }).appliedRevision, 6)
  const undone = validateImportSummary(undoneSummary('import-c'), { taskId: 'task-1' })
  assert.equal(undone.adoptionStatus, 'undone'); assert.equal(undone.undoneRevision, 7); assert.equal(undone.appliedRevision, 6)
  const invalidSummaries = [
    historySummary('import-c', { adoptionStatus: 'applied' }),
    historySummary('import-c', { adoptionStatus: 'applied', appliedRevision: 6, appliedAt: '2026-12-18T10:05:00Z', undoneRevision: 7 }),
    historySummary('import-c', { adoptionStatus: 'undone', appliedRevision: 6, appliedAt: '2026-12-18T10:05:00Z' }),
    historySummary('import-c', { adoptionStatus: 'never_applied', appliedRevision: 6 }),
    historySummary('import-c', { adoptionStatus: 'unknown' }),
    historySummary('import-c', { taskId: 'other-task' }),
    historySummary('import-c', { counts: { total: 8, ready: 4, needsReview: 1, unsupported: 2 } }),
    historySummary('import-c', { counts: { total: 7, ready: -1, needsReview: 5, unsupported: 3 } }),
    historySummary('import-c', { fileDigest: 'D'.repeat(64) }), historySummary('import-c', { extractionStatus: 'done' }),
    historySummary('import-c', { materialKind: 'unknown' }), historySummary('import-c', { createdAt: 'not-time' }),
    historySummary('import-c', { resourceVersion: '' }), historySummary('import-c', { reviewerRevision: undefined }),
    { ...historySummary('import-c'), proposal: { proposals: [] } }, // 摘要不得夹带候选原文/提案
    { ...historySummary('import-c'), counts: { total: 7, ready: 4, needsReview: 1, unsupported: 2, extra: 0 } },
  ]
  for (const bad of invalidSummaries) assert.throws(() => validateImportSummary(bad, { taskId: 'task-1' }), ImportContractError)
  const page = validateImportListPage({ items: [historySummary('import-c'), historySummary('import-b'), historySummary('import-a')], nextCursor: 'abc_-' }, { taskId: 'task-1' })
  assert.deepEqual(page.items.map(item => item.importId), ['import-c', 'import-b', 'import-a']); assert.equal(page.nextCursor, 'abc_-')
  assert.throws(() => validateImportListPage({ items: [historySummary('import-b'), historySummary('import-c')] }, { taskId: 'task-1' }), /稳定降序/)
  assert.throws(() => validateImportListPage({ items: [historySummary('import-c'), historySummary('import-c')] }, { taskId: 'task-1' }), /重复/)
  assert.throws(() => validateImportListPage({ items: [], nextCursor: '' }, { taskId: 'task-1' }), ImportContractError)
  assert.throws(() => validateImportListPage({ items: [], other: true }, { taskId: 'task-1' }), ImportContractError)
})

test('历史筛选按当前修订区分可核对/过期并显示准确采纳、撤销状态；不把过期或已处理记录当可采纳', () => {
  const c = validateImportSummary(historySummary('import-c', { revision: 5 }), { taskId: 'task-1' })
  const old = validateImportSummary(historySummary('import-b', { revision: 4, fileName: '' }), { taskId: 'task-1' })
  const applied = validateImportSummary(appliedSummary('import-a'), { taskId: 'task-1' })
  const undone = validateImportSummary(undoneSummary('import-d'), { taskId: 'task-1' })
  const items = [c, applied, old, undone]
  assert.equal(importHistoryBucket(c, 5), 'applicable'); assert.equal(importHistoryBucket(old, 5), 'stale')
  assert.equal(importHistoryBucket(applied, 5), 'applied'); assert.equal(importHistoryBucket(undone, 5), 'undone')
  assert.deepEqual(filterImportHistory(items, 'applicable', 5).map(i => i.importId), ['import-c'])
  assert.deepEqual(filterImportHistory(items, 'stale', 5).map(i => i.importId), ['import-b'])
  assert.deepEqual(filterImportHistory(items, 'applied', 5).map(i => i.importId), ['import-a'])
  assert.deepEqual(filterImportHistory(items, 'undone', 5).map(i => i.importId), ['import-d'])
  assert.equal(filterImportHistory(items, 'all', 5).length, 4)
  assert.match(importHistoryStatusLabel(c, 5), /未采纳 · 可核对/)
  assert.match(importHistoryStatusLabel(old, 5), /已过期.*需重新取证.*第 4 版.*第 5 版/)
  assert.match(importHistoryStatusLabel(applied, 5), /已采纳 · 平台第 6 版/)
  assert.match(importHistoryStatusLabel(undone, 5), /已撤销 · 原采纳第 6 版，撤销生成第 7 版/)
})

test('打开面板查询任务历史，空态、分页加载更多仅用上页完整游标，重复/乱序/错误清空列表', async () => {
  const c = historySummary('import-c'), b = historySummary('import-b'), a = historySummary('import-a')
  const s = setup({ list: async () => ({ items: [c, b], nextCursor: 'opaque_next_1' }) })
  assert.equal(s.states[0].history.items.length, 0)
  await s.controller.loadHistory()
  assert.deepEqual(s.calls.list[0].query, {}, '首屏空查询，不用本机历史或状态作服务端过滤')
  assert.equal(s.calls.list[0].id, 'task-1')
  assert.equal(s.states.some(state => state.history.loading && state.history.items.length === 0), true, '刷新先清空旧列表')
  assert.deepEqual(s.states.at(-1).history.items.map(i => i.importId), ['import-c', 'import-b'])
  assert.equal(s.states.at(-1).history.nextCursor, 'opaque_next_1'); assert.equal(s.states.at(-1).history.loaded, true)
  s.setList(async () => ({ items: [a] }))
  await s.controller.loadMoreHistory()
  assert.deepEqual(s.calls.list[1].query, { cursor: 'opaque_next_1' })
  assert.deepEqual(s.states.at(-1).history.items.map(i => i.importId), ['import-c', 'import-b', 'import-a'])
  assert.equal(s.states.at(-1).history.nextCursor, undefined); assert.equal(s.states.at(-1).history.loadingMore, false)
  await s.controller.loadMoreHistory(); assert.equal(s.calls.list.length, 2, '无 nextCursor 不重复请求')
  // 空态是已成功加载的空列表，而不是错误。
  const empty = setup({ list: async () => ({ items: [] }) }); await empty.controller.loadHistory()
  assert.deepEqual(empty.states.at(-1).history, { items: [], loading: false, loadingMore: false, loaded: true, error: '' })
  // 加载首页错误：清空已有旧列表并显示可重试错误。
  s.setList(async () => { throw new ApiError(503, 'unavailable', '平台暂不可用') })
  await s.controller.loadHistory()
  assert.deepEqual(s.states.at(-1).history.items, []); assert.equal(s.states.at(-1).history.error.includes('加载历史取件'), true)
  assert.equal(s.states.at(-1).history.loaded, false)
  // 加载更多错误或跨页重复/乱序时也清空，不混合旧页。
  s.setList(async () => ({ items: [c], nextCursor: 'p2' })); await s.controller.loadHistory()
  s.setList(async () => { throw new TypeError('network down') }); await s.controller.loadMoreHistory()
  assert.deepEqual(s.states.at(-1).history.items, []); assert.match(s.states.at(-1).history.error, /无法连接平台任务服务/)
  s.setList(async () => ({ items: [c], nextCursor: 'p2' })); await s.controller.loadHistory()
  s.setList(async () => ({ items: [c] })); await s.controller.loadMoreHistory()
  assert.deepEqual(s.states.at(-1).history.items, []); assert.match(s.states.at(-1).history.error, /重复记录/)
  s.setList(async () => ({ items: [b], nextCursor: 'p2' })); await s.controller.loadHistory()
  s.setList(async () => ({ items: [historySummary('import-z')] })); await s.controller.loadMoreHistory()
  assert.deepEqual(s.states.at(-1).history.items, []); assert.match(s.states.at(-1).history.error, /跨页顺序/)
  // 属于其他任务的摘要或旧任务迟到回执不能串入。
  s.setList(async () => ({ items: [historySummary('import-c', { taskId: 'task-other' })] })); await s.controller.loadHistory()
  assert.deepEqual(s.states.at(-1).history.items, []); assert.match(s.states.at(-1).history.error, /不属于当前任务/)
})

test('跨设备从历史摘要打开详情复用现有候选/采纳 UI；刷新后未采纳当前记录可核对，已采纳/已撤销准确限制按钮', async () => {
  const c = historySummary('import-1')
  const s = setup({ list: async () => ({ items: [c] }) })
  await s.controller.loadHistory()
  assert.equal(s.states.at(-1).record, undefined, '列表只给摘要，不自动信任或加载候选')
  assert.equal(s.calls.apply.length + s.calls.get, 0)
  s.controller.attachTask() // 模拟重新打开/无 localStorage 的跨设备面板；平台列表仍可发现。
  await s.controller.loadHistory(); await s.controller.loadImport('import-1')
  assert.equal(s.calls.get, 1); assert.equal(s.states.at(-1).record.importId, 'import-1')
  assert.equal(s.controller.setSelected('u1', true), true, '当前修订/对象上的 ready 候选可继续核对')
  assert.equal(s.controller.selectionPlan().selections.length, 1)
  // 已采纳状态来自详情：即使本机没有任何 applied 回执，也重建只读状态与可撤销入口。
  const applied = await loaded(setup({ raw: rawRecord({ adoptionStatus: 'applied', appliedRevision: 6, appliedAt: '2026-12-18T10:05:00Z' }) }))
  assert.equal(applied.controller.setSelected('u1', true), false, '已采纳取件禁止重新勾选/再次采纳')
  assert.equal(await applied.controller.applySelected(), false)
  assert.equal(applied.calls.prepare, 0, '已采纳在保存闸门/接口前拒绝')
  assert.equal(applied.calls.apply.length, 0)
  assert.match(applied.states.at(-1).error, /已采纳到平台第 6 版.*不能再次采纳.*撤销/)
  assert.equal(applied.states.at(-1).applied.revision, 6); assert.deepEqual(applied.states.at(-1).applied.proposalIds, [])
  applied.setFetch(async () => detail(7))
  assert.equal(await applied.controller.undoLast(), true, '历史已采纳仍可尝试撤销，由平台校验当前字段冲突')
  assert.equal(applied.calls.prepare, 1); assert.equal(applied.calls.undo.length, 1)
  assert.equal(applied.states.at(-1).undone.revision, 7)
  // 已撤销：两个动作都不允许。
  const undone = await loaded(setup({ raw: rawRecord({ adoptionStatus: 'undone', appliedRevision: 6, appliedAt: '2026-12-18T10:05:00Z',
    undoneRevision: 7, undoneAt: '2026-12-18T10:10:00Z' }) }))
  assert.equal(undone.states.at(-1).record.adoptionStatus, 'undone')
  assert.equal(undone.controller.setSelected('u1', true), false)
  assert.equal(await undone.controller.applySelected(), false); assert.match(undone.states.at(-1).error, /已撤销.*不能再次采纳或撤销.*重新取证/)
  assert.equal(await undone.controller.undoLast(), false); assert.match(undone.states.at(-1).error, /没有已采纳且可撤销/)
  assert.equal(undone.calls.prepare, 0); assert.equal(undone.calls.apply.length, 0); assert.equal(undone.calls.undo.length, 0)
})

test('任务修订前进后历史旧候选仍可只读查看但拒绝勾选与采纳，必须重新取证；已采纳/撤销同步历史摘要', async () => {
  let revision = 5
  const s = setup({ currentRevision: () => revision, objectIndex: () => 1, raw: rawRecord({ adoptionStatus: 'never_applied' }) })
  await s.controller.loadImport('import-1')
  assert.equal(s.states.at(-1).record.revision, 5)
  revision = 6
  assert.equal(s.controller.setSelected('u1', true), false, '过期候选不进入勾选状态')
  assert.equal(await s.controller.applySelected(), false)
  assert.match(s.states.at(-1).error, /基于平台第 5 版，当前已保存为第 6 版.*过期.*未发送采纳请求.*重新取证/)
  assert.equal(s.calls.prepare, 0); assert.equal(s.calls.apply.length, 0, '旧 import 不在新修订上发采纳')
  assert.equal(s.states.at(-1).record.importId, 'import-1', '旧候选仍加载供只读查看原因')
  // 对象切换后的旧候选也不能选择；真正发请求前还有 target.objectIndex 兜底。
  let object = 1; revision = 5
  const other = setup({ currentRevision: () => revision, objectIndex: () => object }); await other.controller.loadImport('import-1')
  object = 0; assert.equal(other.controller.setSelected('u1', true), false)
  // 正常采纳/撤销时同步列表中该取件的状态和修订，而不是继续显示过期的 never_applied。
  const fresh = setup({ currentRevision: () => 5, objectIndex: () => 1, list: async () => ({ items: [historySummary('import-1')] }) })
  await fresh.controller.loadHistory(); await fresh.controller.loadImport('import-1')
  fresh.controller.setSelected('u1', true); assert.equal(await fresh.controller.applySelected(), true)
  const afterApply = fresh.states.at(-1).history.items[0]
  assert.equal(afterApply.adoptionStatus, 'applied'); assert.equal(afterApply.appliedRevision, 6); assert.equal(afterApply.appliedAt, '2026-12-18T11:00:00Z')
  assert.equal(fresh.states.at(-1).history.items[0].counts.total, 7)
  fresh.setUndo(async () => ({ taskId: 'task-1', revision: 7 })); fresh.setFetch(async () => detail(7))
  fresh.controller.setSelected('u1', true) // 已被采纳保护：不会生效
  // applied 状态禁止再次 apply，但可尝试 undo 最近批次。
  assert.equal(await fresh.controller.applySelected(), false); assert.equal(fresh.calls.apply.length, 1)
  assert.equal(await fresh.controller.undoLast(), true)
  const afterUndo = fresh.states.at(-1).history.items[0]
  assert.equal(afterUndo.adoptionStatus, 'undone'); assert.equal(afterUndo.appliedRevision, 6); assert.equal(afterUndo.undoneRevision, 7)
  assert.equal(afterUndo.appliedAt, '2026-12-18T11:00:00Z'); assert.equal(afterUndo.undoneAt, '2026-12-18T11:00:00Z')
})

test('切换任务/对象或迟到列表回执不串历史与候选；新任务列表只保留自身摘要', async () => {
  let task = 'task-1', releaseFirst
  const list = (id, query, signal) => new Promise((resolve, reject) => {
    signal?.addEventListener('abort', () => reject(Object.assign(new Error('aborted'), { name: 'AbortError' })))
    if (id === 'task-1' && !releaseFirst) { releaseFirst = () => resolve({ items: [historySummary('import-old', { taskId: 'task-1' })] }); return }
    if (id === 'task-2') { resolve({ items: [historySummary('import-new', { taskId: 'task-2', fileName: '新任务.docx' })] }); return }
    resolve({ items: [] })
  })
  const s = setup({ taskId: () => task, list })
  const stale = s.controller.loadHistory()
  assert.equal(s.states.at(-1).history.loading, true)
  task = 'task-2'; s.controller.attachTask(); releaseFirst(); await stale
  assert.deepEqual(s.states.at(-1).history.items, [], '旧任务响应被中止/代次拒绝，不写进新任务')
  await s.controller.loadHistory()
  assert.deepEqual(s.states.at(-1).history.items.map(item => item.importId), ['import-new'])
  // 对象切换：清空旧历史与已加载候选/勾选后重新查询；已确认回执保留给任务级撤销。
  let object = 1
  const ctx = setup({ objectIndex: () => object, list: async () => ({ items: [historySummary('import-1')] }) })
  await ctx.controller.loadHistory(); await ctx.controller.loadImport('import-1'); ctx.controller.setSelected('u1', true)
  assert.ok(ctx.states.at(-1).record); assert.equal(ctx.controller.selectionPlan().selections.length, 1)
  object = 0; ctx.controller.contextChanged()
  const cleared = ctx.states.at(-1)
  assert.equal(cleared.record, undefined); assert.deepEqual(cleared.selections, {}); assert.equal(cleared.history.loading, true)
  assert.deepEqual(cleared.history.items, [], '切换对象立即清旧列表')
  await Promise.resolve(); await Promise.resolve(); await Promise.resolve()
  assert.deepEqual(ctx.states.at(-1).history.items.map(item => item.importId), ['import-1'], '重新从当前任务查询摘要，不沿用旧候选')
  assert.equal(ctx.states.at(-1).record, undefined)
})

test('导入历史服务端筛选查询：四参数精确枚举/AND/规范objectIndex；未设置不发送，非法值/本地applicable-stale/未知键均拒绝且不发请求', async t => {
  assert.equal(IMPORT_HISTORY_OBJECT_INDEX_MAX, 1_000_000)
  assert.equal(importListQuery(), ''); assert.equal(importListQuery({ materialKind: undefined, extractionStatus: undefined }), '')
  assert.equal(importListQuery({ materialKind: 'filing_form' }), '?materialKind=filing_form')
  assert.equal(importListQuery({ materialKind: 'classification_report' }), '?materialKind=classification_report')
  for (const status of ['extracted', 'partial', 'ambiguous', 'unsupported', 'failed']) assert.equal(importListQuery({ extractionStatus: status }), '?extractionStatus=' + status)
  for (const status of ['never_applied', 'applied', 'undone']) assert.equal(importListQuery({ adoptionStatus: status }), '?adoptionStatus=' + status)
  assert.equal(importListQuery({ objectIndex: 0 }), '?objectIndex=0'); assert.equal(importListQuery({ objectIndex: 12 }), '?objectIndex=12'); assert.equal(importListQuery({ objectIndex: 1_000_000 }), '?objectIndex=1000000')
  assert.equal(importListQuery({ limit: 20, cursor: 'opaque_bound_-1', materialKind: 'classification_report', extractionStatus: 'ambiguous', adoptionStatus: 'undone', objectIndex: 12 }), '?limit=20&cursor=opaque_bound_-1&materialKind=classification_report&extractionStatus=ambiguous&adoptionStatus=undone&objectIndex=12')
  assert.deepEqual(normalizeImportHistoryFilters({ objectIndex: 0, adoptionStatus: 'never_applied', extractionStatus: 'partial', materialKind: 'filing_form' }), { materialKind: 'filing_form', extractionStatus: 'partial', adoptionStatus: 'never_applied', objectIndex: 0 })
  const bad = [
    { materialKind: '' }, { materialKind: 'Filing_Form' }, { materialKind: 'filingForm' }, { materialKind: 'filing_form,classification_report' }, { materialKind: null },
    { extractionStatus: '' }, { extractionStatus: 'done' }, { extractionStatus: 'EXTRACTED' }, { extractionStatus: null },
    { adoptionStatus: '' }, { adoptionStatus: 'applicable' }, { adoptionStatus: 'stale' }, { adoptionStatus: 'APPLIED' }, { adoptionStatus: 'never-applied' },
    { objectIndex: -1 }, { objectIndex: 1_000_001 }, { objectIndex: 1.5 }, { objectIndex: NaN }, { objectIndex: Infinity }, { objectIndex: '1' }, { objectIndex: null },
    { revision: 1 }, { owner: 'other' }, { unitId: 'x' }, { status: 'applied' }, { filter: 'applied' }, { limit: 0 }, { limit: 101 }, { limit: '20' },
  ]
  for (const input of bad) { assert.throws(() => importListQuery(input), ImportContractError, JSON.stringify(input)); assert.throws(() => normalizeImportHistoryFilters(input), ImportContractError, JSON.stringify(input)) }
  for (const input of [null, [], 'materialKind=filing_form']) assert.throws(() => normalizeImportHistoryFilters(input), ImportContractError)
  const calls = []
  t.mock.method(globalThis, 'fetch', async (url, init) => { calls.push({ url: String(url), method: init.method, body: init.body }); return Response.json({ items: [] }) })
  await listTaskImports('task /1'); await listTaskImports('task /1', { limit: 5, cursor: 'abc', materialKind: 'filing_form', extractionStatus: 'partial', adoptionStatus: 'never_applied', objectIndex: 0 })
  assert.equal(calls[0].url, '/api/operator/filing-assistant/tasks/task%20%2F1/imports'); assert.equal(calls[0].method, 'GET')
  assert.equal(calls[1].url, '/api/operator/filing-assistant/tasks/task%20%2F1/imports?limit=5&cursor=abc&materialKind=filing_form&extractionStatus=partial&adoptionStatus=never_applied&objectIndex=0'); assert.equal(calls[1].method, 'GET')
  assert.equal(calls[1].body, undefined)
})

test('历史筛选首屏清旧列表/cursor并发送服务端参数；加载更多只带上一页cursor和完全相同filters；重置/切任务清空筛选绑定', async () => {
  const a = historySummary('import-c'), b = historySummary('import-b'), c = historySummary('import-a')
  const filters = { materialKind: 'filing_form', extractionStatus: 'partial', adoptionStatus: 'never_applied', objectIndex: 1 }
  const s = setup({ list: async () => ({ items: [a], nextCursor: 'bound_filter_cursor_1' }) })
  const pending = s.controller.loadHistory(filters)
  assert.deepEqual(s.calls.list[0].query, filters, '首屏立即发送四筛选AND，不带客户端过滤结果'); assert.deepEqual(s.states.at(-1).history.items, []); assert.equal(s.states.at(-1).history.loading, true); assert.equal(s.states.at(-1).history.nextCursor, undefined)
  await pending; assert.deepEqual(s.states.at(-1).history.items.map(i => i.importId), ['import-c']); assert.equal(s.states.at(-1).history.nextCursor, 'bound_filter_cursor_1')
  s.setList(async () => ({ items: [b] })); await s.controller.loadMoreHistory()
  assert.equal(s.calls.list.length, 2); assert.deepEqual(s.calls.list[1].query, { ...filters, cursor: 'bound_filter_cursor_1' }, '加载更多携带当前完全相同filters及上一页cursor'); assert.equal(s.calls.list[1].id, 'task-1')
  assert.deepEqual(s.states.at(-1).history.items.map(i => i.importId), ['import-c', 'import-b']); assert.equal(s.states.at(-1).history.nextCursor, undefined)
  s.setList(async () => ({ items: [c], nextCursor: 'applied_filter_cursor_2' })); s.controller.loadHistory({ ...filters, adoptionStatus: 'applied' })
  assert.deepEqual(s.calls.list.at(-1).query, { ...filters, adoptionStatus: 'applied' }); assert.equal('cursor' in s.calls.list.at(-1).query, false); assert.deepEqual(s.states.at(-1).history.items, []); assert.equal(s.states.at(-1).history.nextCursor, undefined); await Promise.resolve(); await Promise.resolve(); await Promise.resolve()
  assert.deepEqual(s.states.at(-1).history.items.map(i => i.importId), ['import-a']); assert.equal(s.states.at(-1).history.nextCursor, 'applied_filter_cursor_2')
  s.setList(async () => ({ items: [a, b] })); const clearedRequest = s.controller.loadHistory({}); assert.deepEqual(s.calls.list.at(-1).query, {}); assert.deepEqual(s.states.at(-1).history.items, []); await clearedRequest; assert.deepEqual(s.states.at(-1).history.items.map(i => i.importId), ['import-c', 'import-b'])
  let task = 'task-1'; const switched = setup({ taskId: () => task, list: async () => ({ items: task === 'task-1' ? [a] : [historySummary('import-new', { taskId: 'task-2' })], nextCursor: task === 'task-1' ? 'task_1_cursor' : undefined }) })
  await switched.controller.loadHistory({ materialKind: 'classification_report', adoptionStatus: 'applied' }); assert.deepEqual(switched.calls.list.at(-1).query, { materialKind: 'classification_report', adoptionStatus: 'applied' })
  switched.controller.attachTask(); task = 'task-2'; await switched.controller.loadHistory(); assert.deepEqual(switched.calls.list.at(-1).query, {}, '切换任务重新加载不带旧筛选'); assert.deepEqual(switched.states.at(-1).history.items.map(i => i.importId), ['import-new'])
  const ctx = setup({ list: async () => ({ items: [a] }) }); await ctx.controller.loadHistory({ objectIndex: 0, adoptionStatus: 'never_applied' }); ctx.controller.contextChanged(); assert.deepEqual(ctx.calls.list.at(-1).query, { adoptionStatus: 'never_applied', objectIndex: 0 }); assert.equal(ctx.states.at(-1).history.loading, true)
})

test('服务端筛选错误：非法/旧实例不识别/400 cursor不匹配/403未知查询/404/503均清空列表可手动重试不自动循环；空态保留已选筛选；不改当前候选与未保存勾选', async () => {
  assert.match(importHistoryErrorMessage(new ApiError(400, 'invalid_input', 'bad'), '加载历史取件', true), /筛选或分页参数.*旧平台实例不识别.*cursor 与当前筛选集合不匹配.*不会自动改用未筛选结果或从头继续翻页.*重置筛选或保持相同筛选后手动重试/)
  assert.match(importHistoryErrorMessage(new ApiError(403, 'permission_denied', 'denied'), '加载历史取件', true), /无权使用该历史筛选，或当前平台版本尚未支持所选筛选参数（旧实例可能以权限策略拒绝未知查询参数）.*不用客户端过滤冒充/)
  assert.match(importHistoryErrorMessage(new ApiError(403, 'permission_denied', 'denied'), '加载历史取件', false), /无权访问此任务、原件或取件记录.*加载历史取件/)
  assert.match(importHistoryErrorMessage(new ApiError(404, 'not_found', 'missing'), '加载历史取件', true), /任务或历史取件不存在.*不泄露记录数量/)
  assert.match(importHistoryErrorMessage(new ApiError(503, 'storage_unavailable', 'storage'), '加载历史取件', true), /存储或加密记录读取暂不可用.*旧列表已清空且未采用不可信内容.*不当作没有历史记录.*稍后手动重试/)
  assert.match(importHistoryErrorMessage(new ApiError(401, 'authentication_required', 'auth'), '加载历史取件', true), /登录状态已失效.*当前已加载候选与勾选仍保留/)
  assert.match(importHistoryErrorMessage(new ImportContractError('历史取件对象序号筛选必须为规范非负整数'), '加载历史取件', true), /已清空旧历史列表，不用未筛选或客户端过滤结果冒充服务端筛选/)
  const s = setup({ currentRevision: () => 5, objectIndex: () => 1, raw: rawRecord({ adoptionStatus: 'never_applied' }) })
  await s.controller.loadHistory({ materialKind: 'filing_form', adoptionStatus: 'never_applied', objectIndex: 1 }); await s.controller.loadImport('import-1'); s.controller.setSelected('u1', true)
  const cachedRecord = s.states.at(-1).record, selections = JSON.stringify(s.states.at(-1).selections); assert.equal(selections.includes('u1'), true)
  for (const [error, pattern] of [[new ApiError(400, 'invalid_input', 'bad'), /筛选或分页参数/], [new ApiError(403, 'permission_denied', 'denied'), /旧实例可能以权限策略拒绝未知查询参数/], [new ApiError(404, 'not_found', 'missing'), /不存在、已失效/], [new ApiError(503, 'storage_unavailable', 'down'), /旧列表已清空且未采用不可信内容/], [new TypeError('network'), /无法连接平台任务服务/]]) {
    const countBefore = s.calls.list.length; s.setList(async () => { throw error }); await s.controller.loadHistory({ materialKind: 'filing_form' }); await Promise.resolve(); await Promise.resolve(); await Promise.resolve()
    assert.equal(s.calls.list.length, countBefore + 1, '单次请求失败不自动重试'); assert.deepEqual(s.states.at(-1).history.items, []); assert.equal(s.states.at(-1).history.loaded, false); assert.equal('nextCursor' in s.states.at(-1).history, false); assert.match(s.states.at(-1).history.error, pattern)
    assert.deepEqual(s.states.at(-1).record, cachedRecord, '筛选失败不丢当前候选'); assert.equal(JSON.stringify(s.states.at(-1).selections), selections, '筛选失败不丢未保存勾选')
  }
  const beforeInvalid = s.calls.list.length; for (const invalid of [{ adoptionStatus: 'applicable' }, { adoptionStatus: 'stale' }, { materialKind: 'unknown' }, { extractionStatus: 'done' }, { objectIndex: -1 }, { objectIndex: 1.1 }, { objectIndex: '1' }]) { await s.controller.loadHistory(invalid); assert.equal(s.calls.list.length, beforeInvalid); assert.deepEqual(s.states.at(-1).history.items, []); assert.match(s.states.at(-1).history.error, /未发送请求|不.*冒充服务端筛选|已清空旧历史列表/) ; assert.deepEqual(s.states.at(-1).record, cachedRecord); assert.equal(JSON.stringify(s.states.at(-1).selections), selections) }
  s.setList(async () => ({ items: [] })); await s.controller.loadHistory({ extractionStatus: 'failed', objectIndex: 1 }); await Promise.resolve(); await Promise.resolve(); await Promise.resolve(); assert.equal(s.calls.list.at(-1).query.extractionStatus, 'failed'); assert.equal(s.calls.list.at(-1).query.objectIndex, 1); assert.deepEqual(s.states.at(-1).history.items, []); assert.equal(s.states.at(-1).history.loaded, true); assert.equal(s.states.at(-1).history.error, ''); assert.equal('nextCursor' in s.states.at(-1).history, false); assert.deepEqual(s.states.at(-1).record, cachedRecord)
})

test('采纳/撤销在采纳状态筛选下不把本地补丁冒充服务端筛选：目标不再匹配即移出并按同一筛选重取首屏；默认无筛选仍同步摘要', async () => {
  let revision = 5; let serverStatus = 'never_applied'; const listQueries = []
  const fresh = setup({ currentRevision: () => revision, objectIndex: () => 1, raw: rawRecord({ adoptionStatus: 'never_applied' }), list: async (_id, query) => { listQueries.push(query); return { items: serverStatus === 'never_applied' ? [historySummary('import-1', { revision: 5 })] : serverStatus === 'applied' ? [appliedSummary('import-1', { revision: 5 })] : [undoneSummary('import-1', { revision: 5 })] } } })
  await fresh.controller.loadHistory({ adoptionStatus: 'never_applied' }); await fresh.controller.loadImport('import-1'); fresh.controller.setSelected('u1', true); assert.equal(await fresh.controller.applySelected(), true)
  await Promise.resolve(); await Promise.resolve(); await Promise.resolve()
  assert.deepEqual(listQueries.at(-1), { adoptionStatus: 'never_applied' }); assert.equal(listQueries.length, 2)
  serverStatus = 'applied'; await fresh.controller.loadHistory({ adoptionStatus: 'applied' }); assert.equal(fresh.states.at(-1).history.items[0].adoptionStatus, 'applied'); assert.equal(fresh.states.at(-1).applied.importId, 'import-1')
  fresh.setUndo(async () => ({ taskId: 'task-1', revision: 7 })); fresh.setFetch(async () => detail(7)); serverStatus = 'undone'; assert.equal(await fresh.controller.undoLast(), true); await Promise.resolve(); await Promise.resolve(); await Promise.resolve(); assert.deepEqual(listQueries.at(-1), { adoptionStatus: 'applied' }, '撤销后沿用原 applied 筛选重取，本地不保留已不匹配的 applied 项'); assert.equal(listQueries.length, 4)
})

test('异步导入作业成功结果接入主控制器：仅按importId与固定修订/对象/资源/材料读取完整取件；进行中不动原候选勾选，成功后恢复既有可采纳交互；详情失败保留旧候选；历史按当前服务端筛选刷新', async () => {
  const queries = []; const s = setup({ currentRevision: () => 5, objectIndex: () => 1, raw: rawRecord({ adoptionStatus: 'never_applied' }), list: async (_id, query) => { queries.push(query); return { items: [] } } })
  await s.controller.loadHistory({ materialKind: 'filing_form', adoptionStatus: 'never_applied', objectIndex: 1 }); await s.controller.loadImport('import-1'); s.controller.setSelected('u1', true); assert.equal(s.controller.selectionPlan().selections.length, 1); const originalRecord = s.states.at(-1).record; const getBefore = s.calls.get
  const mismatch = await s.controller.loadCompletedImportJob({ taskId: 'task-1', importId: 'import-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-old', materialKind: 'filing_form' }); assert.equal(mismatch, false); assert.equal(s.calls.get, getBefore + 1); const failed = s.states.at(-1); assert.equal(failed.phase, 'error'); assert.equal(failed.busy, false); assert.match(failed.error, /资源版本与作业固定目标不一致.*未采用.*不把其他版本结果当本次候选/); assert.deepEqual(failed.record, originalRecord, '详情失败不采用错版本取件，原候选只读保留'); assert.equal(s.controller.selectionPlan().selections.length, 1, '原候选勾选不被失败轮询清空')
  const ok = await s.controller.loadCompletedImportJob({ taskId: 'task-1', importId: 'import-1', revision: 5, objectIndex: 1, resourceVersion: 'rv-1', materialKind: 'filing_form' }); assert.equal(ok, true); let state = s.states.at(-1); assert.equal(state.phase, 'ready'); assert.equal(state.busy, false); assert.equal(state.error, ''); assert.equal(state.record.importId, 'import-1'); assert.equal(state.record.revision, 5); assert.equal(state.record.objectIndex, 1); assert.equal(state.record.resourceVersion, 'rv-1'); assert.equal(state.record.materialKind, 'filing_form'); assert.equal(state.record.adoptionStatus, 'never_applied'); assert.deepEqual(state.selections, {}, '新作业完整候选读取成功后清空旧勾选，候选仍需用户重新明确选择'); assert.equal(s.calls.get, getBefore + 2)
  assert.equal(s.controller.setSelected('u1', true), true, '作业结果进入既有候选选择交互'); assert.equal(s.controller.selectionPlan().selections.length, 1); assert.equal(await s.controller.applySelected(), true, '既有采纳流程仍可采纳新作业归档的候选'); state = s.states.at(-1); assert.equal(state.phase, 'applied'); assert.equal(state.applied.importId, 'import-1'); assert.equal(state.applied.revision, 6); assert.equal(s.calls.apply.length, 1, '作业成功本身不自动采纳，只有用户调用 applySelected 才写')
  assert.deepEqual(queries, [{ materialKind: 'filing_form', adoptionStatus: 'never_applied', objectIndex: 1 }]); await s.controller.refreshHistoryAfterJob(); assert.deepEqual(queries, [{ materialKind: 'filing_form', adoptionStatus: 'never_applied', objectIndex: 1 }, { materialKind: 'filing_form', adoptionStatus: 'never_applied', objectIndex: 1 }], '新成功作业后历史刷新沿用当前服务端筛选且无 cursor/未筛选回退'); assert.equal(s.calls.list.length, 2); assert.equal(s.calls.list.at(-1).id, 'task-1')
})

