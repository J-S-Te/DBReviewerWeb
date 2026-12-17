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

export function loginDestination(redirect?: string): string {
  let city = ''
  try {
    const stored = sessionStorage.getItem(key)
    if (stored && cities.has(stored)) city = stored
  } catch {
    // 浏览器禁止会话存储时回退到平台入口。
  }
  const path = city ? '/login/' + city : '/login'
  const query = redirect ? '?redirect=' + encodeURIComponent(redirect) : ''
  return path + query
}

export function loginCityCode(city: string): string {
  return city === 'ningbo' ? '330200' : city === 'quzhou' ? '330800' : city === 'taizhou' ? '331000' : ''
}
