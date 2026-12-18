import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, h } from 'vue'
import { renderToString } from 'vue/server-renderer'

const workbench = readFileSync(new URL('../src/operator/assistant/FilingAssistantWorkbench.vue', import.meta.url), 'utf8')
const panel = readFileSync(new URL('../src/operator/assistant/PlatformImportPanel.vue', import.meta.url), 'utf8')
const legacy = readFileSync(new URL('../src/operator/assistant/MaterialTools.vue', import.meta.url), 'utf8')
async function loadPanel() {
  const entry = fileURLToPath(new URL('virtual-platform-import-panel.ts', import.meta.url))
  const output = await build({
    root: fileURLToPath(new URL('../', import.meta.url)), configFile: false, logLevel: 'silent',
    plugins: [vue(), { name: 'platform-import-panel',
      resolveId(id) { return id === entry ? entry : null },
      load(id) { return id === entry ? "export { default as Panel } from '/src/operator/assistant/PlatformImportPanel.vue'" : null } }],
    build: { write: false, lib: { entry, formats: ['es'] },
      rollupOptions: { external: ['vue'], output: { paths: { vue: import.meta.resolve('vue') } } } },
  })
  const chunk = output[0].output.find(item => item.type === 'chunk' && item.isEntry)
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))
}

test('审核取证作为平台工具接入；旧 Word 导入保留但明确标注本机兼容路径，不伪装平台采纳/撤销', () => {
  assert.match(workbench, /import PlatformImportPanel from '\.\/PlatformImportPanel\.vue'/)
  assert.match(workbench, /extract: '审核取证（平台）'/)
  assert.match(workbench, /import: '导入 Word（旧版）'/)
  assert.match(workbench, /\['extract', 'interview', 'import', 'draft_set'\]/)
  assert.match(workbench, /<PlatformImportPanel v-else-if="tool === 'extract'"/)
  assert.match(workbench, /:prepare="platformCheckTarget"/)
  assert.match(workbench, /:commit-task-detail="applyImportTaskDetail"/)
  assert.match(workbench, /applyPlatformTask\(detail, 'loaded', true, true\)/, '采纳/撤销后保留工具面板展示回执')
  assert.match(workbench, /@busy="platformImportBusy = \$event"/)
  assert.match(workbench, /closeToolDialog/)
  assert.match(legacy, /旧版本机识别导入（兼容路径）/)
  assert.match(legacy, /不是平台审核取证：不生成平台候选清单、采纳回执或撤销批次/)
  assert.match(legacy, /审核取证（平台）/)
  // 旧 merge 路径仍保留，不因新增平台路径被删除。
  assert.match(legacy, /@click="merge"/)
  assert.match(legacy, /function merge\(\)/)
})

test('平台取证面板初始状态清楚区分审核取证和旧版本地导入，无平台任务不提供上传，不自动写值', async () => {
  const { Panel } = await loadPanel()
  const batch = { shared: { values: {}, pending: {} }, objects: [{ values: {}, pending: {}, sheets: [{ values: {}, pending: {} }], current: 0 }], selected: 0 }
  const props = { guides: [], batch, owner: 'owner', taskId: '', currentRevision: 0, selectedObjectIndex: 0,
    prepare: async () => { throw new Error('无任务不应触发预检/保存') }, commitTaskDetail: () => { throw new Error('不能自动提交') } }
  const html = await renderToString(createSSRApp({ render: () => h(Panel, props) }))
  assert.match(html, /审核取证（平台）/)
  assert.match(html, /不调用模型，不自动写入任何字段/)
  assert.match(html, /导入 Word（旧版）/)
  assert.match(html, /本机识别后直接合并的兼容路径/)
  assert.match(html, /当前没有已保存的平台任务，不能上传审核取证/)
  assert.match(html, /单个原件 DOCX（≤20 MiB）/)
  assert.match(html, /type="file"/)
  assert.match(html, /disabled/, '没有任务时上传与类别控件禁用')
  assert.equal(html.includes('已保存到平台 · 第'), false)
  assert.equal(html.includes('确认采纳'), false)
  assert.equal(html.includes('撤销本批采纳'), false)
})

test('面板实现保留 ready 限制、显式表六选择、采纳差异确认、回执重读与撤销冲突提示', () => {
  assert.match(panel, /new PlatformImportController/)
  assert.match(panel, /proposalIsWritable\(proposal\)/)
  assert.match(panel, /目标表六（必须明确选择，不会自动取第一张）/)
  assert.match(panel, /v-model="materialKind"/)
  assert.match(panel, /buildAdoptionPreview/)
  assert.match(panel, /批量采纳前核对/)
  assert.match(panel, /采纳后/)
  assert.match(panel, /已保存到平台 · 第 \{\{ state\.applied\.revision \}\} 版/)
  assert.match(panel, /已按采纳回执重新读取平台最新任务内容/)
  assert.match(panel, /确认撤销并生成新版本/)
  assert.match(panel, /只恢复本批写入的字段到采纳前值/)
  assert.match(panel, /若这些字段在采纳后又被编辑，平台将返回冲突并保留你的新编辑/)
  assert.match(panel, /reasonList\(proposal\)/)
  assert.match(panel, /未覆盖或无法识别范围/)
  assert.match(panel, /重试读取最新任务版本（不重复写入）/)
  assert.match(panel, /result-banner applied/)
  assert.match(panel, /void controller\.loadHistory\(\)/, '打开面板即查询平台历史')
  assert.match(panel, /controller\.contextChanged\(\)/, '对象切换清空历史与候选')
  assert.match(panel, /controller\.loadMoreHistory\(\)/)
  assert.doesNotMatch(panel, /filterImportHistory\(|filteredHistory/); assert.match(panel, /normalizeImportHistoryFilters\(candidate\)/); assert.match(panel, /v-for="item in historyState\.items"/); assert.match(panel, /@change="applyHistoryFilters"/); assert.match(panel, /v-model="historyFilters\.materialKind"/); assert.match(panel, /v-model="historyFilters\.objectIndex"/)
  assert.match(panel, /从当前平台任务的服务器历史发现此前上传的取件，不依赖本机最近编号/)
  assert.match(panel, /本机最近取件快捷入口（可选，只作迁移兼容；跨设备历史以上方平台列表为准）/)
  assert.match(panel, /未采纳（含过期）/) ; assert.match(panel, /不是服务端筛选枚举/) ; assert.match(panel, /当前可核对\/已过期/) ; assert.doesNotMatch(panel, /@click="historyFilter =/) ;
  assert.match(panel, /旧候选已过期，不能自动写入或视为当前版本/)
})

test('跨设备历史取件运行时界面：打开即查平台列表、可筛选/加载详情，过期与已采纳/已撤销显示准确且禁用采纳', async t => {
  const { Panel } = await loadPanel()
  const { createRenderer, nextTick } = await import('vue')
  const node = (tag, text = '') => ({ tag, text, props: {}, children: [], parent: null, options: [], addEventListener() {}, removeEventListener() {} })
  const all = item => [item, ...item.children.flatMap(all)]
  const text = item => all(item).map(part => part.text).join('')
  const renderer = createRenderer({
    createElement: tag => node(tag), createText: value => node('#text', value), createComment: () => node('#comment'),
    setText: (item, value) => { item.text = value }, setElementText: (item, value) => { item.children = []; item.text = value },
    patchProp: (item, key, old, value) => { item.props[key] = value }, parentNode: item => item.parent,
    nextSibling: item => item.parent?.children[item.parent.children.indexOf(item) + 1],
    insert: (item, parent, before) => { item.parent = parent; parent.children.splice(before ? parent.children.indexOf(before) : parent.children.length, 0, item) },
    remove: item => item.parent?.children.splice(item.parent.children.indexOf(item), 1),
  })
  const settle = async () => { for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() } }
  const createdAt = ['2026-12-18T10:04:00Z', '2026-12-18T10:03:00Z', '2026-12-18T10:02:00Z', '2026-12-18T10:01:00Z']
  const summary = (importId, fileName, revision, adoptionStatus, extra = {}) => ({ importId, taskId: 'task-1', revision, objectIndex: 0,
    materialKind: 'filing_form', fileName, fileDigest: 'e'.repeat(64), extractionStatus: 'extracted', reviewerRevision: '', resourceVersion: 'rv-1',
    guideVersion: 'g1', mappingVersion: 'm1', counts: { total: 2, ready: 1, needsReview: 1, unsupported: 0 }, createdAt: createdAt.shift(), adoptionStatus, ...extra })
  const items = [
    summary('import-applied', '已采纳.docx', 6, 'applied', { appliedRevision: 7, appliedAt: '2026-12-18T10:05:00Z' }),
    summary('import-undone', '已撤销.docx', 6, 'undone', { appliedRevision: 7, appliedAt: '2026-12-18T10:05:00Z', undoneRevision: 8, undoneAt: '2026-12-18T10:06:00Z' }),
    summary('import-expired', '过期.docx', 5, 'never_applied'),
    summary('import-current', '当前.docx', 6, 'never_applied'),
  ]
  const detail = (item, extraStatus = {}) => ({ importId: item.importId, taskId: 'task-1', revision: item.revision, objectIndex: 0, materialKind: 'filing_form',
    fileName: item.fileName, fileDigest: 'e'.repeat(64), extractionStatus: 'extracted', reviewerRevision: '', resourceVersion: 'rv-1',
    guideVersion: 'g1', mappingVersion: 'm1', createdAt: '2026-12-18T10:00:00Z', ...extraStatus,
    proposal: { counts: { total: 2, ready: 1, needsReview: 1, unsupported: 0 }, proposals: [
      { itemId: 'u1', source: { semantic: 'unit_name', label: '单位名称' }, rawValue: '新单位', normalizedCandidate: '新单位', candidateValue: '新单位',
        status: 'ready', targetScope: 'unit', mappedFields: [{ fieldId: 'form_cover_unit_name', section: '封面 单位名称', value: '新单位' }],
        affectedFieldIds: ['form_cover_unit_name'], evidence: [{ precision: 'cell', table: 1, row: 1, column: 1, quote: '新单位' }], reasons: [] },
    ] } })
  const calls = []
  t.mock.method(globalThis, 'fetch', async url => {
    const target = String(url); calls.push(target)
    const parsed = new URL(target, 'http://fixture.local')
    if (parsed.pathname.endsWith('/imports')) {
      // 测试桩模拟服务端权威筛选（AND）；界面不负责本地过滤。
      const filtered = items.filter(item => (!parsed.searchParams.has('adoptionStatus') || item.adoptionStatus === parsed.searchParams.get('adoptionStatus')) && (!parsed.searchParams.has('materialKind') || item.materialKind === parsed.searchParams.get('materialKind')) && (!parsed.searchParams.has('extractionStatus') || item.extractionStatus === parsed.searchParams.get('extractionStatus')) && (!parsed.searchParams.has('objectIndex') || String(item.objectIndex) === parsed.searchParams.get('objectIndex')))
      return Response.json({ items: filtered })
    }
    if (parsed.pathname.endsWith('/imports/import-applied')) return Response.json(detail(items[0], { adoptionStatus: 'applied', appliedRevision: 7, appliedAt: '2026-12-18T10:05:00Z' }))
    if (parsed.pathname.endsWith('/imports/import-expired')) return Response.json(detail(items[2], { adoptionStatus: 'never_applied' }))
    if (parsed.pathname.endsWith('/imports/import-undone')) return Response.json(detail(items[1], { adoptionStatus: 'undone', appliedRevision: 7, appliedAt: '2026-12-18T10:05:00Z', undoneRevision: 8, undoneAt: '2026-12-18T10:06:00Z' }))
    if (parsed.pathname.endsWith('/imports/import-current')) return Response.json(detail(items[3], { adoptionStatus: 'never_applied' }))
    throw new Error('unexpected fetch ' + target)
  })
  const batch = { shared: { values: {}, pending: {} }, objects: [{ values: {}, pending: {}, sheets: [{ values: {}, pending: {} }], current: 0 }], selected: 0 }
  const guides = [{ fieldId: 'form_cover_unit_name', section: '封面 单位名称', docType: 'filing_form' }]
  const root = node('main')
  const app = renderer.createApp(Panel, { guides, batch, owner: 'owner', taskId: 'task-1', currentRevision: 6, selectedObjectIndex: 0,
    prepare: async () => { throw new Error('只读列表/详情不应触发保存闸门') }, commitTaskDetail: () => { throw new Error('不应自动提交') } })
  app.mount(root); await settle()
  assert.equal(calls[0], '/api/operator/filing-assistant/tasks/task-1/imports', '打开面板直接查平台，不依赖本机 localStorage')
  let pageText = text(root)
  assert.match(pageText, /历史取件（跨设备）/)
  assert.match(pageText, /已采纳 · 平台第 7 版/); assert.match(pageText, /已撤销 · 原采纳第 7 版，撤销生成第 8 版/)
  assert.match(pageText, /未采纳但已过期 · 需重新取证（提取基于第 5 版，当前第 6 版）/)
  assert.match(pageText, /未采纳 · 可核对/)
  const buttons = () => all(root).filter(item => item.tag === 'button')
  // 历史筛选由服务端权威执行：选择采纳状态后清旧列表/cursor并GET；重置不带筛选重新首屏，绝不在客户端二次过滤冒充。
  const adoptionSelect = () => all(root).find(item => item.tag === 'select' && item.props.id === 'import-filter-adoption')
  adoptionSelect().props['onUpdate:modelValue']('applied'); adoptionSelect().props.onChange(); await settle()
  assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports?adoptionStatus=applied')
  pageText = text(root); assert.match(pageText, /已采纳\.docx/); assert.doesNotMatch(pageText, /过期\.docx|当前\.docx|已撤销\.docx/); assert.match(pageText, /当前服务器结果共加载 1 条（匹配当前服务端筛选）/)
  buttons().find(item => /^重置筛选$/.test(text(item).trim())).props.onClick(); await settle()
  assert.equal(calls.at(-1), '/api/operator/filing-assistant/tasks/task-1/imports'); pageText = text(root); assert.match(pageText, /过期\.docx/); assert.match(pageText, /当前\.docx/); assert.match(pageText, /已采纳\.docx/); assert.match(pageText, /已撤销\.docx/)
  // 点击过期历史详情：候选仅只读，不出现可确认采纳按钮。
  await all(root).find(item => item.tag === 'button' && item.props['aria-label'] === '加载历史取件 过期.docx 的候选详情').props.onClick(); await settle()
  pageText = text(root)
  assert.match(pageText, /未采纳但已过期：提取绑定第 5 版，当前平台第 6 版；只能查看，不可采纳，请重新取证/)
  assert.match(pageText, /旧候选已过期，不能自动写入或视为当前版本/)
  assert.equal(all(root).find(item => item.tag === 'input' && item.props['aria-label'] === '选择采纳 单位名称').props.disabled, true)
  assert.equal(buttons().some(item => /确认采纳/.test(text(item))), false, '过期旧 import 不提供采纳按钮')
  // 无本机回执时从列表点开已采纳记录：显示平台状态与空具体候选编号提示，仅提供撤销尝试。
  await all(root).find(item => item.tag === 'button' && item.props['aria-label'] === '加载历史取件 已采纳.docx 的候选详情').props.onClick(); await settle()
  pageText = text(root)
  assert.match(pageText, /已采纳到平台第 7 版；同一取件只能按冲突校验撤销，不能再次采纳/)
  assert.match(pageText, /该取证最近批次已采纳为平台第 7 版；同一取件不能再次采纳/)
  assert.match(pageText, /未在本机保存具体候选编号/)
  assert.equal(all(root).find(item => item.tag === 'input' && item.props['aria-label'] === '选择采纳 单位名称').props.disabled, true)
  assert.equal(buttons().some(item => /确认采纳/.test(text(item))), false)
  assert.ok(buttons().some(item => /撤销本批采纳/.test(text(item)) && item.props.disabled === false))
  // 已撤销详情：既无采纳也无撤销按钮。
  await all(root).find(item => item.tag === 'button' && item.props['aria-label'] === '加载历史取件 已撤销.docx 的候选详情').props.onClick(); await settle()
  pageText = text(root)
  assert.match(pageText, /最近采纳批次已撤销（原采纳第 7 版，撤销生成第 8 版）；不能再次采纳或撤销/)
  assert.equal(all(root).find(item => item.tag === 'input' && item.props['aria-label'] === '选择采纳 单位名称').props.disabled, true)
  assert.equal(buttons().some(item => /确认采纳/.test(text(item))), false)
  assert.equal(buttons().some(item => /该取件最近采纳批次已撤销/.test(text(item))), false)
  // 上一份已采纳历史仍是同任务可独立撤销的批次，任务级回执不冒充当前已撤销取件的撤销入口。
  assert.match(pageText, /平台历史状态显示取件 import-applied/)

  for (const call of calls) assert.equal(call.includes('/apply') || call.includes('/undo') || call.includes('/original'), false, '查看历史不发写请求或下载原件')
  app.unmount()
})