import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { execFileSync } from 'node:child_process'

const mimeType = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document'

/**
 * 用途 直接在内存中核对测试导出包并提取双件，不向工作区解压文件。
 * 参数 bytes 为隔离平台产生的 ZIP。
 * 返回值 按备案表、定级报告排列的合成 DOCX。
 */
function documents(bytes) {
  const extracted = execFileSync('python3', ['-c', `
import io, zipfile, sys, json, base64
z=zipfile.ZipFile(io.BytesIO(sys.stdin.buffer.read()))
docs=sorted(n for n in z.namelist() if n.endswith('.docx'))
assert len(docs)==2 and all(z.getinfo(n).file_size < 20*1024*1024 for n in docs)
print(json.dumps([[n,base64.b64encode(z.read(n)).decode()] for n in docs]))
`], {input:bytes,maxBuffer:60000000})
  return JSON.parse(extracted).map(([name, data]) => ({ name, mimeType, buffer:Buffer.from(data,'base64') }))
}

/**
 * 用途 对每次真实请求核实状态并给出失败位置，不记录凭据、用户输入或附件。
 * 参数 request 为已发往隔离服务的请求，label 为固定步骤名。
 * 返回值 已核对的响应，失败抛错。
 */
async function checked(request,label) {
  const response = await request
  if (!response.ok()) {
    const code = await response.json().then(data => data.code || data.error?.code).catch(() => '')
    throw new Error(label + ' HTTP ' + response.status() + ' ' + (code || ''))
  }
  return response
}

/**
 * 用途 从空白平台任务准备送审双件并冻结真实清单。
 * 参数 page 为本机运营者页面，task 为其隔离任务 API 地址，unit 为模拟单位。
 * 返回值 原始导出件与不可变交接清单。
 */
async function prepare(page,task,unit) {
  const snapshot = await (await checked(page.request.get(task),'读取平台任务')).json()
  const content = snapshot.content
  assert.equal(content.objects.length,1)
  const system = '教务联调系统'
  Object.assign(content.shared, {form_cover_unit_name:unit,form_t1_01_unit_name:unit})
  Object.assign(content.objects[0].values, {
    form_t2_01_system_name:system, report_title_name:system, report_summary_name:system,
    report_conclusion_name:system, form_t2_05_users:'单位内部人员',
    form_t2_04_business_description:'原有选课服务', form_t3_03_level:'第二级',
    report_conclusion_level:'第二级', report_summary_level:'第二级',
  })
  const data = { expectedRevision:snapshot.currentRevision, operationId:randomUUID(), content,
    resourceVersion:snapshot.resourceVersion, source:'web-edit', changeSummary:'隔离验证送审件' }
  const save = await (await checked(page.request.post(task+'/save',{data}), '保存合成任务')).json()
  const options = {data:{expectedRevision:save.revision,objectIndex:0}}
  const zip = await checked(page.request.post(task+'/exports',options),'导出双件')
  const files = documents(await zip.body())
  const handoff = await (await checked(page.request.post(task+'/handoffs',options),'交接清单')).json()
  return { files,handoff }
}

/**
 * 用途 通过运营者正式首报页验证选中件一致性、错传与重选失效，再显式提交。
 * 参数 page 为合成运营者，base 为隔离平台，unit 为单位，prepared 为真实导出与清单。
 * 返回值 已在隔离库建立的办件编号和版本。
 */
async function initialSubmission(page,base,unit,prepared) {
  const {files, handoff:{taskId,handoffId}} = prepared
  const query = new URLSearchParams({organization:unit,taskId,handoffId})
  await page.goto(base+'/operator/filings/new?'+query)
  const upload = page.locator('.material-fields input[type=file]')
  const kind = page.locator('.material-fields select')
  await upload.setInputFiles(files[0])
  await kind.selectOption('classificationReport')
  await upload.setInputFiles(files[0])
  const verify = page.getByRole('button',{name:'核验送审件',exact:true})
  await verify.click()
  await page.getByText(/与另一类导出件相同/).waitFor()
  await upload.setInputFiles(files[1])
  await verify.waitFor()
  assert.equal(await page.getByText(/与另一类导出件相同/).count(),0)
  await verify.click()
  await page.getByText('与导出件字节一致',{exact:true}).nth(1).waitFor()
  const pending = page.waitForResponse(r=>new URL(r.url()).pathname.endsWith('/filings/submissions'))
  await page.getByRole('button',{name:'确认上传并提交审核'}).click()
  const submitted = await checked(pending, '真实双件送审')
  const filing = await submitted.json()
  await page.waitForURL(u=>u.pathname.endsWith('/'+filing.id))
  return filing
}

/**
 * 用途 审核人员在隔离库发布两个可见补正项。
 * 参数 reviewer 为已登录的测试监管会话，base 为本机平台，filing 为刚提交的实际办件。
 * 返回值 本轮正式退回版本。
 */
async function publishReturn(reviewer,base,filing) {
  const data = {expectedVersion:filing.version,decision:'return_for_correction',comment:'请核实两项公开内容',
    correctionItems:[{target:'表二 05 服务对象',requirement:'补充说明；请核实。'},
      {target:'表二 04 业务描述',requirement:'请说明选课和查询业务。'}]}
  const response = await checked(reviewer.post(base+'/api/v1/filings/'+filing.id+'/review-actions',{data}),'监管退回')
  const result = await response.json()
  assert.equal(result.status,'returned')
  return result.version
}

/**
 * 用途 从第二项公开要求进入学校业务边界主题，核对问法、引文及回查结果。
 * 参数 page 为临时账号页面，list 为任务问题清单，version 为退回时的办件版本。
 * 返回值 无，错页、夹带退回原文或无法回查时失败。
 */
async function verifyReturnKnowledge(page,list,version) {
  const row = list.locator('article').filter({hasText:'请说明选课和查询业务。'})
  const response = page.waitForResponse(r => r.url().endsWith('/knowledge/answers'))
  await row.getByRole('button',{name:'学校教务与校园门户的业务边界'}).click()
  const reply = await response
  const payload = reply.request().postDataJSON()
  assert.equal(payload.question,'学校教务和校园门户如何划分业务')
  assert.doesNotMatch(JSON.stringify(payload),/教务联调系统|原有选课服务|请说明选课/)
  const answer = await reply.json()
  assert.equal(answer.modelStatus,'local')
  assert.equal(answer.citations[0].key,'kw3-school')
  const dialog = page.getByRole('dialog',{name:'知识问答'})
  await dialog.getByRole('button',{name:/回查原文/}).first().click()
  await dialog.getByText('来源和版本',{exact:true}).first().click()
  await dialog.getByText(new RegExp(answer.citations[0].digest)).first().waitFor()
  await page.keyboard.press('Escape')
  await dialog.waitFor({state:'hidden'})
  await page.getByRole('button',{name:'统一问题清单'}).click()
  await list.getByText('退回版本 '+version+' · 第 2 项').waitFor()
}

/**
 * 用途 从统一清单逐项定位、人工更正，重新进入后核对两项进度。
 * 参数 page 为运营者页面，assistant 为原任务入口，version 为退回版本，withThird 为是否验第三批知识。
 * 返回值 无，未核对的事项不能自动写入业务。
 */
async function correct(page,assistant,version,withThird) {
  await page.goto(assistant)
  const list = page.getByRole('region',{name:'任务问题清单'})
  await page.getByRole('button',{name:'统一问题清单'}).click()
  await list.getByText('退回版本 '+version+' · 第 2 项').waitFor()
  const open = list.getByRole('button',{name:'逐项补正与答复'})
  assert.equal(await open.count(),2)
  if (withThird) await verifyReturnKnowledge(page,list,version)
  await open.first().click()
  const card = page.locator('[data-correction-index="0"]')
  await card.getByRole('button',{name:/服务对象.*→/}).click()
  await page.locator('input[name=form_t2_05_users][value="两者均包括"]').check()
  await page.getByRole('button',{name:'历史与补正',exact:true}).click()
  await page.getByLabel('核对第 1 项补正').check()
  await page.locator('[data-correction-index="1"]').getByRole('button',{name:/业务描述.*→/}).click()
  await page.locator('#form_t2_04_business_description').fill('提供选课、成绩查询及校外课程查询服务。')
  await page.getByRole('button',{name:'历史与补正',exact:true}).click()
  await page.getByLabel('核对第 2 项补正').check()
  const transfer = page.getByRole('button',{name:'携带答复草稿返回原办件'})
  await page.waitForFunction(()=>Array.from(document.querySelectorAll('button')).some(
    b=>b.textContent.trim()==='携带答复草稿返回原办件' && !b.disabled))
  await page.reload()
  await page.getByRole('button',{name:'历史与补正',exact:true}).click()
  await page.getByText(/2 \/ 2 项已人工核对/).waitFor()
  await page.locator('[data-correction-index="1"]').getByText(/自动复查.*本栏规则未发现/).waitFor()
  await transfer.click()
  await page.getByRole('button',{name:'确认带入第 1 项'}).waitFor()
}

/**
 * 用途 重新导出、逐件换件、重新核验和确认答复，核实同一原案再次送审及正式回执。
 * 参数 page 为运营者，task 为当前草稿接口，original 为办理接口，scope 为单位查询，version 为退回版本。
 * 返回值 无；任何补正项丢失、串轮次、提前提交均会失败。
 */
async function resubmit(page,task,original,scope,version) {
  const current = await (await checked(page.request.get(task),'读取整改草稿')).json()
  const data = {expectedRevision:current.currentRevision,objectIndex:0}
  const archive = await checked(page.request.post(task+'/exports',{data}),'重新导出')
  const docs = documents(await archive.body())
  const verify = page.getByRole('button',{name:'核验送审件',exact:true})
  await verify.click()
  await page.getByText('原文有变化',{exact:true}).first().waitFor()
  for (const [index,kind] of ['filing_form','classification_report'].entries()) {
    await checked(page.request.post(original+'/attachments'+scope,{multipart:{kind,file:docs[index]}}),'替换附件')
  }
  await page.getByRole('button',{name:'重新核验',exact:true}).click()
  await page.getByText(/本次未完成核验/).waitFor()
  await page.reload()
  await verify.click()
  await page.getByText('与导出件字节一致',{exact:true}).nth(1).waitFor()
  await page.getByRole('link',{name:/根据退回意见继续修改/}).click()
  await page.getByRole('button',{name:'携带答复草稿返回原办件'}).click()
  const replies = page.getByRole('region',{name:'补正答复'})
  for (const i of [1,2]) {
    const text = replies.locator('textarea').nth(i-1)
    await replies.getByRole('button',{name:'确认带入第 '+i+' 项'}).waitFor()
    assert.equal(await text.inputValue(),'')
    await replies.getByRole('button',{name:'确认带入第 '+i+' 项'}).click()
    assert.ok((await text.inputValue()).length>0)
  }
  const before = await (await checked(page.request.get(original+scope),'核实原案')).json()
  assert.equal(before.status,'returned')
  await page.getByRole('button',{name:'重新提交',exact:true}).click()
  const commit = page.waitForResponse(r=>r.url().startsWith(original+'/submit?'))
  await page.getByRole('button',{name:'确认提交',exact:true}).click()
  const result = await (await checked(commit,'原案重提')).json()
  assert.equal(result.id,before.id)
  assert.equal(result.status,'pending_initial')
  const history = await (await checked(page.request.get(original+'/review-history'+scope),'读取回执')).json()
  const response = history.items[0].correctionResponse
  assert.equal(response.returnVersion,version)
  assert.deepEqual(response.answers.map(answer=>answer.itemIndex),[0,1])
}

/**
 * 用途 在新建隔离库串联真实登录的运营者与监管人员，验证退回、重新导出、换件及原案重提。
 * 参数 user 为合成运营者工作台，unit 为测试单位，reviewer 为监管测试请求上下文，step 只报告阶段。
 * withThird 表示本轮同时验证第三批已装载的隔离知识库。
 * 返回值 无，仅允许隔离回环服务。
 */
export async function verifyClosure(user,unit,reviewer,step,withThird = false) {
  const {page,taskId} = user
  const assistant = page.url()
  const base = new URL(assistant).origin
  assert.match(base,/^http:\/\/127\.0\.0\.1:\d+$/)
  assert.match(unit,/^联测单位[甲乙]$/)
  const task = base+'/api/operator/filing-assistant/tasks/'+taskId
  step('V2.0 · 导出和冻结送审清单')
  const prepared = await prepare(page, task, unit)
  step('V2.0 · 选件核验、错传、重选失效和首报')
  const filing = await initialSubmission(page,base,unit,prepared)
  step('V2.0 · 正式退回并逐项处理')
  const version = await publishReturn(reviewer,base,filing)
  await correct(page,assistant,version,withThird)
  if (withThird) step('V2.0 · 退回第二项直接查阅学校场景、标准问法及原文通过')
  step('V2.0 · 旧件差异、独立换件、确认答复和原案重新提交')
  await resubmit(page,task,base+'/api/v1/operator/filings/'+filing.id,
    '?'+new URLSearchParams({organization:unit}),version)
  step('V2.0 · 原案及两条答复回读通过')
}
