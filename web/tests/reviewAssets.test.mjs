import assert from 'node:assert/strict'
import { existsSync } from 'node:fs'
import { copyFile, mkdir, mkdtemp, readFile, readdir, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, sep } from 'node:path'
import test from 'node:test'
import { pathToFileURL } from 'node:url'

const reviewDirectory = new URL('../public/review/', import.meta.url)

test('主仓库随平台构建提供精简后的正式审核静态资源', async () => {
  assert.ok(existsSync(reviewDirectory), '缺少随平台构建的审核静态目录')
  const entries = await readdir(reviewDirectory, { recursive: true })
  assert.deepEqual(entries.map(entry => entry.split(sep).join('/')).sort(), [
    'integrated.html',
    'review-platform.mjs',
    'styles.css',
  ])

  const html = await readFile(new URL('integrated.html', reviewDirectory), 'utf8')
  assert.match(html, /href="styles\.css"/)
  assert.match(html, /src="review-platform\.mjs"/)

  const css = await readFile(new URL('styles.css', reviewDirectory), 'utf8')
  assert.doesNotMatch(css, /url\('\/(?:review\/)?assets\//)
  assert.doesNotMatch(css, /\.m8-evidence-|\.m8-run-|\.login-body/)

  const manifest = JSON.parse(await readFile(new URL('../package.json', import.meta.url), 'utf8'))
  const pdfAssets = await readFile(new URL('../src/lib/pdfAssets.ts', import.meta.url), 'utf8')
  assert.ok(pdfAssets.includes(`assets/review-pdf-${manifest.dependencies['pdfjs-dist']}/`),
    '审阅工作台与构建必须使用同一版本的 PDF.js 资源地址')
})

test('工作台入口可以仅凭服务端开放的静态文件启动', async t => {
  const directory = await mkdtemp(join(tmpdir(), 'review-entry-'))
  t.after(() => rm(directory, { recursive: true, force: true }))

  // 审阅入口在 /review/，账号水印由平台 /assets/ 提供。
  const page = join(directory, 'review')
  await mkdir(page)
  await mkdir(join(directory, 'assets'))
  for (const name of ['screen-watermark-v1.mjs', 'screen-watermark-v1.css']) {
    await copyFile(new URL('../assets/' + name, reviewDirectory), join(directory, 'assets', name))
  }
  for (const name of ['integrated.html', 'review-platform.mjs', 'styles.css']) {
    await copyFile(new URL(name, reviewDirectory), join(page, name))
  }
  const entry = await import(pathToFileURL(join(page, 'review-platform.mjs')).href)
  assert.deepEqual(entry.parseRoute(''), { name: 'dashboard', reportID: '' })
})
