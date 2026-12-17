const key = 'grade-business.login.city'
const cities = new Set(['ningbo', 'quzhou', 'taizhou'])

export function cityFromLoginRoute(value: unknown): string {
  return typeof value === 'string' && cities.has(value) ? value : ''
}

export function rememberLoginCity(city: string) {
  try {
    if (cities.has(city)) sessionStorage.setItem(key, city)
    else sessionStorage.removeItem(key)
  } catch {
    // 浏览器禁止会话存储时仍允许登录，回跳地址可能回到平台入口。
  }
}

// 审核页传回的城市代码仅用于选择固定登录入口，不参与授权。
export function loginDestination(redirect?: string, cityCode?: string): string {
  let city = ''
  try {
    const stored = sessionStorage.getItem(key)
    if (stored && cities.has(stored)) city = stored
  } catch {
    // 浏览器禁止会话存储时回退到平台入口。
  }
  if (cityCode !== undefined) {
    city = [...cities].find(name => loginCityCode(name) === cityCode) ?? ''
  }
  const path = city ? '/login/' + city : '/login'
  const query = redirect ? '?redirect=' + encodeURIComponent(redirect) : ''
  return path + query
}

export function loginCityCode(city: string): string {
  return city === 'ningbo' ? '330200' : city === 'quzhou' ? '330800' : city === 'taizhou' ? '331000' : ''
}
