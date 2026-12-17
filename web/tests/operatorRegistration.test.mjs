import assert from 'node:assert/strict'
import test from 'node:test'
import { registrationEntry } from '../src/lib/operatorRegistration.ts'

test('城市注册页按入口查询辖区、提交所属市并返回同一登录入口', () => {
  for (const [city, cityCode] of [
    ['ningbo', '330200'], ['quzhou', '330800'], ['taizhou', '331000'],
  ]) {
    assert.deepEqual(registrationEntry(city), {
      areasPath: '/auth/operator-registrations/areas?city=' + city,
      loginPath: '/login/' + city,
      cityCode,
    })
  }
})

test('仅未传城市的通用注册页可以查询全部辖区', () => {
  assert.deepEqual(registrationEntry(undefined), {
    areasPath: '/auth/operator-registrations/areas',
    loginPath: '/login',
    cityCode: undefined,
  })
  for (const city of [null, '', 'unknown', ['ningbo', 'taizhou']]) {
    assert.equal(registrationEntry(city), null)
  }
})
