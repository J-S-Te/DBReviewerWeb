import assert from 'node:assert/strict'

/**
 * 用途 使用本机专用兼容接口回放单栏核对、起草和编辑采纳，验证锚点与风险保留。
 * 参数 page 为隔离单位的空任务，step 为阶段记录，localModel 为本次测试显式配置的回环模型地址。
 * capture 为可选的验收截图函数，只接收合成结果面板。
 * 返回值 无，未隔离、隐式二次调用、未确认写入和撤销不一致均失败。
 */
export async function verifyFieldProposal(page, step, localModel, capture) {
  assert.match(localModel, /^http:\/\/127\.0\.0\.1:\d+$/)
  assert.match(new URL(page.url()).origin, /^http:\/\/127\.0\.0\.1:\d+$/)
  const calls = []
  const target = '/api/operator/filing-assistant/assist'
  page.on('request', request => {
    if (new URL(request.url()).pathname === target) calls.push(request.postDataJSON())
  })
  const original = '该系统主要提供居民档案查询和维护功能。'
  step('本栏建议 · 模拟内部办公和居民档案管理')
  await page.getByRole('button',{ name:'表二', exact:true }).click()
  await page.locator('input[name=form_t2_04_business_type][value="内部办公"]').check()
  await page.locator('input[name=form_t2_05_scope][value="地（市、区）内"]').check()
  const users = page.locator('input[name=form_t2_05_users][value="单位内部人员"]')
  await users.check()
  const field = page.locator('#form_t2_04_business_description')
  await field.fill(original)
  const entry = page.locator('article.entry').filter({ has:field })
  const guide = page.getByLabel('当前空填写指引')
  const preview = guide.getByRole('textbox',{name:'本栏建议文本'})
  const confirm = guide.getByRole('checkbox',{name:/我已核实建议/})
  const accept = guide.getByRole('button',{name:'采纳并填入本栏'})
  const generate = entry.getByRole('button',{name:'根据已填信息起草'})
  await entry.getByRole('button',{name:'核对本栏内容'}).click()
  await preview.waitFor()
  assert.match(await preview.inputValue(),/单位内部人员.*内部办公.*地（市、区）内.*居民档案/)
  assert.equal(await field.inputValue(),original)
  assert.ok(await accept.isDisabled())
  if (capture) await capture(guide.locator('.result'))
  await guide.getByRole('button',{name:/不采纳/}).click()
  assert.equal(await field.inputValue(),original)
  assert.ok(await preview.isHidden())
  await guide.getByRole('button',{name:'重新查看建议'}).click()
  await preview.waitFor()
  assert.ok(await accept.isDisabled())
  assert.equal(calls.length,1)
  assert.equal(calls[0].action,'check')
  step('本栏建议 · 起草、拒绝、改写后重新确认、采纳和撤销')
  await generate.click()
  await preview.waitFor()
  await confirm.check()
  const edited = (await preview.inputValue()) + '由本单位人员核对查询记录。'
  await preview.fill(edited)
  assert.ok(!await confirm.isChecked() && await accept.isDisabled())
  await confirm.check()
  await accept.click()
  assert.equal(await field.inputValue(),edited)
  await entry.getByText(/内容已修改，待复查。请重新核对本栏内容。/).first().waitFor()
  assert.ok(await users.isChecked())
  await guide.getByRole('button',{name:'撤销本栏采纳'}).click()
  assert.equal(await field.inputValue(),original)
  assert.ok(await users.isChecked())
  assert.deepEqual(calls.map(item=>item.action),['check','generate'])
  step('本栏建议 · 不关联时不借用全稿信息，关联项变化后旧建议失效')
  await entry.getByRole('button',{name:'本次不关联'}).click()
  await generate.click()
  await preview.waitFor()
  assert.equal(await preview.inputValue(),original)
  assert.deepEqual(calls[2].contextValues ?? {},{})
  await page.locator('input[name=form_t2_05_users][value="两者均包括"]').check()
  await field.focus()
  assert.ok(await preview.isHidden())
  assert.equal(await field.inputValue(),original)
  assert.equal(calls.length,3)
  step('本栏建议 · 两个按钮均完成，三次显式调用，确认和撤销不重复调用')
}
