import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const source = readFileSync(new URL('../src/views/BusinessAudit.vue', import.meta.url), 'utf8')

test('审计列表使用 api 相对基路径，不会拼成 /api/v1/api/v1/audit', () => {
  assert.match(source, /usePagedList<ActivityItem>\(\(\) => '\/audit', 'category', \(\) => 'outcome', undefined,\s*\{ businessType, caseNumber \}\)/)
  assert.doesNotMatch(source, /usePagedList<ActivityItem>\(\(\) => '\/api\/v1\//)
})

test('审计导出直接 fetch 时保留 /api/v1 基础前缀', () => {
  assert.match(source, /const exportURL = computed\(\(\) => '\/api\/v1\/audit\/export'/)
})
