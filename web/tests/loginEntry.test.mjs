import assert from 'node:assert/strict'
import test from 'node:test'
import { cityFromLoginRoute, loginCityCode } from '../src/lib/loginEntry.ts'

test('登录入口支持宁波、衢州和台州城市标识', () => {
  assert.equal(cityFromLoginRoute('ningbo'), 'ningbo')
  assert.equal(cityFromLoginRoute('quzhou'), 'quzhou')
  assert.equal(cityFromLoginRoute('taizhou'), 'taizhou')
  assert.equal(cityFromLoginRoute(''), '')
  assert.equal(cityFromLoginRoute('other'), '')
  assert.equal(loginCityCode('ningbo'), '330200')
  assert.equal(loginCityCode('quzhou'), '330800')
  assert.equal(loginCityCode('taizhou'), '331000')
  assert.equal(loginCityCode(''), '')
})
