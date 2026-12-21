import assert from 'node:assert/strict'
import test from 'node:test'
import { cityFromLoginRoute, loginCityCode, loginDestination, rememberLoginCity } from '../src/lib/loginEntry.ts'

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

test('审核登录回跳保留审核地址，优先使用会话城市，拒绝未知入口', t => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'sessionStorage')
  const storage = new Map()
  Object.defineProperty(globalThis, 'sessionStorage', { configurable: true, value: {
    getItem: key => storage.get(key), setItem: (key, value) => storage.set(key, value),
    removeItem: key => storage.delete(key),
  } })
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, 'sessionStorage', previous)
    else delete globalThis.sessionStorage
  })
  const review = '/review/#reports'
  const query = '?redirect=' + encodeURIComponent(review)
  rememberLoginCity('ningbo')
  assert.equal(loginDestination(review), '/login/ningbo' + query)
  assert.equal(loginDestination(review, '330800'), '/login/quzhou' + query)
  assert.equal(loginDestination(review, '330200'), '/login/ningbo' + query)
  assert.equal(loginDestination(review, ''), '/login' + query)
  assert.equal(loginDestination(review, '//example.invalid'), '/login' + query)
  rememberLoginCity('')
  assert.equal(loginDestination(review), '/login' + query)
})

test('从有效会话恢复城市后，退出和过期回跳保留原入口与业务地址', () => {
  for (const [code, path] of [
    ['330200', '/login/ningbo'], ['330800', '/login/quzhou'], ['331000', '/login/taizhou'],
  ]) {
    rememberLoginCity(code)
    assert.equal(loginDestination(), path)
    assert.equal(loginDestination('/reports?state=draft#list'),
      path + '?redirect=%2Freports%3Fstate%3Ddraft%23list')
  }
  rememberLoginCity('')
  assert.equal(loginDestination(), '/login')
})

test('审核页面过期优先使用已验证账号的城市，非法值不能指定任意登录路径', () => {
  rememberLoginCity('quzhou')
  assert.equal(loginDestination(undefined, '330200'), '/login/ningbo')
  assert.equal(loginDestination(undefined, '//example.invalid'), '/login')
  assert.equal(loginDestination(undefined, ''), '/login')
  assert.equal(loginDestination(), '/login/quzhou')
  rememberLoginCity('')
})
