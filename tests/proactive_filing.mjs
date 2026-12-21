import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { automatic } from '../web/src/operator/assistant/batch.ts'
import { matchTopics, parseTopics } from '../web/src/operator/assistant/proactive.ts'

const root = '/api/operator/filing-assistant/'
const indexURL = root + 'knowledge/filing-topics'

/**
 * 用途 在已登录且加载独立知识库的隔离工作台，验证草稿读取、手动确认及引用。
 * 参数 page 是临时运营者的浏览器页面，taskId 是该账号自己的合成任务，step 记录验收阶段，expected 为本次明确建立的目录规模。
 * 返回值 无，越权、隐式写入、依据丢失或错误修订均中断验收。
 */
export async function verifyProactiveFiling(page, taskId, step, expected = 76) {
  assert.ok([76,112].includes(expected))
  const base = new URL(page.url())
  assert.match(base.origin, /^http:\/\/127\.0\.0\.1:\d+$/)
  const path = root + 'tasks/' + taskId
  const panel = page.getByRole('region', { name: '随填自查' })
  const chapters = page.getByRole('navigation', { name: '填写章节' })
  const buttons = page.getByRole('navigation', { name: '材料步骤' })
  const writes = []
  const queries = []
  page.on('request', req => {
    const target = new URL(req.url()).pathname
    if (target.endsWith('/facts/confirm')) writes.push(req.postDataJSON())
    if (target.endsWith('/knowledge/answers')) queries.push(req.postDataJSON())
  })
  const directory = await page.request.get(base.origin + indexURL)
  assert.equal(directory.status(), 200)
  const resources = await page.request.get(base.origin + root + 'resources')
  const guides = await page.request.get(base.origin + root + 'guides')
  assert.ok(resources.ok() && guides.ok())
  const data = parseTopics(await directory.json(), (await resources.json()).guideVersion)
  const fields = (await guides.json()).map(item => item.fieldId)
  assert.equal(fields.length, 212)
  const matched = fields.filter(id => !automatic.test(id)).flatMap(id => matchTopics(data.items, [id], {}))
  assert.deepEqual(new Set(matched.map(t => t.key)), new Set(data.items.map(t => t.key)))
  assert.equal(data.items.length, expected)
  /**
   * 用途 读取真实平台中的当前草稿。
   * 参数 无。
   * 返回值 当前任务的持久化内容与版本，读取失败则终止。
   */
  const snapshot = async () => {
    const reply = await page.request.get(base.origin + path)
    assert.equal(reply.status(), 200)
    return await reply.json()
  }

  const ui = { page, panel, chapters, buttons, step }
  const session = { ...ui, path, base, data, snapshot, queries, writes }
  const source = await verifyReference(session)
  await verifyConfirmation(session, source)
  await panel.getByText('名称同步 · 已复查一致').waitFor()
  await verifyMaterials(ui, base, expected)
  await verifyObjects(ui)
  assert.equal(writes.length, 1)
  assert.equal(queries.length, 1)
  step('随填自查 · 逐页核对 ' + expected + ' 个推荐问法和首条引文')
  await verifyAllTopics(page, base.origin, data)
  step('随填自查浏览器验收通过')
}

/**
 * 用途 从名称冲突的提示进入知识问答，验证引文与隔离草稿。
 * 参数 session 包含当前账号的浏览器会话、请求记录及平台读取方法。
 * 返回值 冲突卡片与持久化基线，供后续确认使用。
 */
async function verifyReference(session) {
  const { page, panel, chapters, buttons, step, queries, snapshot, base, data } = session
  step('随填自查 · 表二与报告名称冲突、知识推荐、原文回查')
  await chapters.getByRole('button', { name: '表二', exact: true }).click()
  await page.locator('#form_t2_01_system_name').fill('测试教务系统')
  await buttons.getByRole('button', { name: /定级报告/ }).click()
  await page.locator('#report_title_name').fill('测试招生系统')
  await panel.getByRole('button', { name: /随填自查/ }).click()
  const conflict = panel.locator('article').filter({ hasText: '名称不一致' }).first()
  await conflict.waitFor()
  assert.equal(queries.length, 0)
  const baseline = await snapshot()
  const answer = page.waitForResponse(r => r.url() === base.origin + root + 'knowledge/answers')
  await conflict.getByRole('button', { name: /对象名称或编号/ }).click()
  const result = await (await answer).json()
  assert.equal(result.knowledgeReleaseId, data.knowledgeReleaseId)
  assert.equal(result.citations[0].key, 'kw2-object')
  assert.equal(queries[0].question, data.items.find(t => t.key === 'kw2-object').question)
  assert.ok(!JSON.stringify(queries).includes('测试教务'))
  const dialog = page.getByRole('dialog', { name: '知识问答' })
  await dialog.getByRole('button', { name: /回查原文/ }).first().click()
  await dialog.getByText('来源和版本', { exact: true }).first().click()
  await dialog.getByText(new RegExp(result.citations[0].digest)).first().waitFor()
  await page.keyboard.press('Escape')
  await dialog.waitFor({ state: 'hidden' })
  assert.deepEqual((await snapshot()).content, baseline.content)
  return { conflict, baseline }
}

/**
 * 用途 核实取消、过期保护以及最终一次确认的真实变更范围。
 * 参数 session 为测试会话，source 为上一步卡片与原始草稿。
 * 返回值 无，错误写入或修订异常时终止。
 */
async function verifyConfirmation(session, source) {
  const { conflict, baseline } = source
  const { page, panel, step, data, writes, snapshot, base, path } = session
  step('随填自查 · 取消、预览失效、用户确认、持久化及重新核对')
  const preview = conflict.getByRole('button', { name: /按「表二.*预览整改/ })
  const apply = panel.getByRole('button', { name: '确认同步到草稿' })
  await preview.click()
  assert.match(await conflict.innerText(), /测试招生系统 → 测试教务系统/)
  await panel.getByText('取消整改').click()

  step('随填自查 · 模拟知识撤回，禁止沿用旧预览')
  await preview.click()
  await page.route('**' + indexURL, route => route.fulfill({
    status: 200, json: { catalogVersion: data.catalogVersion, knowledgeReleaseId: null, items: [] },
  }), { times: 1 })
  await apply.click()
  await panel.getByText(/参考知识已变化/).waitFor()
  assert.equal(writes.length, 0)
  assert.deepEqual((await snapshot()).content, baseline.content)
  await panel.getByText('重新核对', { exact: true }).click()
  await preview.click()
  await page.locator('#report_title_name').fill('修订后的测试系统')
  await apply.waitFor({ state: 'hidden' })
  assert.equal(writes.length, 0)
  await conflict.getByText(/修订后的测试系统/).first().waitFor()
  await preview.click()
  const before = await snapshot()
  assert.equal(before.content.objects[0].values.report_title_name, '修订后的测试系统')
  assert.equal(writes.length, 0)
  const saved = page.waitForResponse(r => r.url() === base.origin + path + '/facts/confirm')
  await apply.click()
  const receipt = await saved
  assert.ok(receipt.ok())
  assert.equal(writes.length, 1)
  assert.equal(writes[0].expectedRevision, before.currentRevision)
  assert.equal(writes[0].objectIndex, 0)
  const updated = await snapshot()
  assert.equal(updated.currentRevision, before.currentRevision + 1)
  const expected = structuredClone(before.content)
  for (const id of ['report_title_name', 'report_conclusion_name', 'report_summary_name']) {
    expected.objects[0].values[id] = '测试教务系统'
  }
  assert.deepEqual(updated.content, expected)
  await conflict.waitFor({ state: 'hidden' })
  assert.equal(await page.locator('#report_title_name').inputValue(), '测试教务系统')
}

/**
 * 用途 验证材料适用范围、定位、窄屏和目录中断恢复。
 * 参数 ui 为工作台控件及日志，base 为隔离平台地址，expected 为本批知识数量。
 * 返回值 无。
 */
async function verifyMaterials(ui, base, expected) {
  const { page, buttons, chapters, panel, step } = ui
  step('随填自查 · 三级材料、附件定位与降级后的不适用保护')
  await buttons.getByRole('button', { name: /备案表/ }).click()
  await chapters.getByRole('button', { name: '表三', exact: true }).click()
  await page.locator('input[name=form_t3_03_level][value="第三级"]').check()
  await chapters.getByRole('button', { name: '表五', exact: true }).click()
  await page.locator('input[name=form_t5_01_provided][value="有"]').check()
  const attachment = panel.locator('article').filter({ hasText: /网络拓扑结构及说明.*附件名称/ }).first()
  await attachment.waitFor()
  await attachment.getByRole('button', { name: /附件名称.*未填/ }).click()
  assert.ok(await page.locator('#form_t5_01_filename').evaluate(el => el === document.activeElement))
  await page.locator('#form_t5_01_filename').fill('测试拓扑.pdf')
  await attachment.waitFor({ state: 'hidden' })
  await chapters.getByRole('button', { name: '表三', exact: true }).click()
  await page.locator('input[name=form_t3_03_level][value="第二级"]').check()
  await panel.getByText(/正在核对当前对象/).waitFor({ state: 'hidden' })
  assert.doesNotMatch(await panel.innerText(), /表五已适用/)

  step('随填自查 · 窄屏、目录故障降级与恢复')
  await page.setViewportSize({ width: 390, height: 844 })
  assert.ok(await panel.evaluate(el => el.scrollWidth <= el.clientWidth + 1))
  await page.route('**' + indexURL, route => route.fulfill({ status: 503, json: {} }))
  await panel.getByText('重新核对', { exact: true }).click()
  await panel.getByText(/暂时无法核实知识目录/).waitFor()
  assert.equal(await panel.getByText(/预览整改/).count(), 0)
  await page.unroute('**' + indexURL)
  const restored = page.waitForResponse(r => r.url() === base.origin + indexURL && r.ok())
  await panel.getByText('重新核对', { exact: true }).click()
  await panel.getByText(/暂时无法核实知识目录/).waitFor({ state: 'hidden' })
  assert.equal((await (await restored).json()).items.length, expected)
}

/**
 * 用途 在新对象触发云技术跨表矛盾和证明提示，检查首个对象未受影响。
 * 参数 ui 为工作台控件及日志。
 * 返回值 无。
 */
async function verifyObjects(ui) {
  const { page, chapters, panel, step } = ui
  step('随填自查 · 切换对象保持草稿隔离')
  await page.setViewportSize({ width: 1440, height: 990 })
  await page.getByRole('button', { name: /添加对象/ }).click()
  const selector = page.getByLabel('当前定级对象')
  assert.equal(await selector.inputValue(), '1')
  assert.equal(await page.locator('#form_t2_01_system_name').inputValue(), '')
  assert.doesNotMatch(await panel.innerText(), /测试教务系统/)
  step('随填自查 · 表二与表四云计算冲突和客户证明')
  await page.locator('input[name=form_t2_03_type][value="信息系统"]').check()
  await panel.getByRole('button', { name: /哪些表随单位、对象或数据类别填写/ }).waitFor()
  await page.locator('input[name=form_t2_03_technology][value="云计算技术"]').check()
  await chapters.getByRole('button', { name: '表四', exact: true }).click()
  const noCloud = page.locator('input[name=form_t4_cloud_used][value="否"]')
  await noCloud.check()
  await panel.getByRole('button', { name: /随填自查/ }).click()
  const cloud = panel.locator('article').filter({ hasText: '请核对表二与表四是否使用云计算技术' })
  await cloud.waitFor()
  assert.equal(await cloud.getByRole('button', { name: /预览整改/ }).count(), 0)
  await page.locator('input[name=form_t4_cloud_used][value="是"]').check()
  await page.locator('input[name=form_t4_cloud_role][value="云服务客户"]').check()
  await panel.getByText(/草稿中没有有效的证明图片/).first().waitFor()
  assert.equal(await cloud.count(), 0)
  await noCloud.check()
  await cloud.waitFor()
  assert.doesNotMatch(await panel.innerText(), /草稿中没有有效的证明图片/)
  await selector.selectOption('0')
  assert.equal(await page.locator('#form_t2_01_system_name').inputValue(), '测试教务系统')
  step('统一问题清单 · 跨对象定位、过滤以及规则依赖失败')
  const open = page.getByRole('button', { name: '统一问题清单', exact:true })
  const list = page.getByRole('region', { name:'任务问题清单' })
  await open.click()
  const item = list.locator('article').filter({ hasText:'请核对表二与表四是否使用云计算技术' })
  await item.waitFor()
  assert.match(await item.innerText(), /对象 2/)
  await list.getByLabel('按定级对象筛选').selectOption('0')
  assert.equal(await item.count(),0)
  await list.getByLabel('按定级对象筛选').selectOption('1')
  await item.getByRole('button', { name:'定位修改' }).click()
  assert.equal(await selector.inputValue(),'1')
  await selector.selectOption('0')
  await page.route('**' + root + 'preflight', route => route.abort())
  await open.click()
  await list.getByText(/规则预检未完成/).first().waitFor()
  await page.unroute('**' + root + 'preflight')
  await list.getByRole('button', { name:'重新检查' }).click()
  await item.waitFor()
  await page.getByRole('button', { name:'关闭业务窗口' }).click()

}

/**
 * 用途 经已登录平台逐页回放目录问法，确认本地回答和本人引文指向同一生效页。
 * 参数 page 是合成运营者会话，origin 为隔离平台，data 是经校验的目录。
 * 返回值 无，任何标题对应的标准问法错页、错版或引文失效均失败。
 */
async function verifyAllTopics(page, origin, data) {
  const wiki = origin + root + 'knowledge/'
  for (const topic of data.items) {
    const result = await page.request.post(wiki + 'answers', {
      data: { operationId: randomUUID(), question: topic.question },
    })
    assert.equal(result.status(), 200, topic.key)
    const answer = await result.json()
    assert.equal(answer.catalogVersion, data.catalogVersion)
    assert.equal(answer.knowledgeReleaseId, data.knowledgeReleaseId)
    assert.equal(answer.modelStatus, 'local')
    const citation = answer.citations[0]
    assert.equal(citation?.key, topic.key)
    assert.equal(citation.revision, topic.revision)
    const response = await page.request.get(wiki + 'citations/' + encodeURIComponent(citation.id))
    assert.equal(response.status(), 200, topic.key)
    const source = await response.json()
    assert.equal(source.key, topic.key)
    assert.equal(source.knowledgeReleaseId, data.knowledgeReleaseId)
    assert.equal(source.digest, citation.digest)
    assert.equal(source.quote, citation.quote)
  }
}
