import assert from 'node:assert/strict'
import test from 'node:test'
import { cityFromLoginRoute, loginCityCode } from '../src/lib/loginEntry.ts'

test('登录入口只接受宁波和衢州城市标识', () => {
  assert.equal(cityFromLoginRoute('ningbo'), 'ningbo')
  assert.equal(cityFromLoginRoute('quzhou'), 'quzhou')
  assert.equal(cityFromLoginRoute(''), '')
  assert.equal(cityFromLoginRoute('other'), '')
  assert.equal(loginCityCode('ningbo'), '330200')
  assert.equal(loginCityCode('quzhou'), '330800')
  assert.equal(loginCityCode(''), '')
})
