const key = 'grade-business.login.city'
const cityCodes = new Map([
  ['ningbo', '330200'],
  ['quzhou', '330800'],
  ['taizhou', '331000'],
])
let currentCity: string | undefined

/**
 * 用途 只接受已开放城市的登录路由参数。
 * 参数 value 为路由中的城市值。
 * 返回值 合法的城市拼音，未识别时返回空串。
 */
export function cityFromLoginRoute(value: unknown): string {
  return typeof value === 'string' && cityCodes.has(value) ? value : ''
}

/**
 * 用途 将登录入口转换为接口使用的市级区划代码。
 * 参数 city 为登录入口中的城市拼音。
 * 返回值 对应城市代码，通用入口返回空串。
 */
export function loginCityCode(city: string): string {
  return cityCodes.get(city) ?? ''
}

/**
 * 用途 将会话中的城市代码或旧版保存的城市拼音归一为受支持的入口。
 * 参数 value 为城市代码或拼音，不能直接用作跳转路径。
 * 返回值 城市拼音，未知时使用通用入口。
 */
function loginCity(value: unknown): string {
  for (const [city, code] of cityCodes) {
    if (value === code || value === city) return city
  }
  return ''
}

/**
 * 用途 在登录和恢复会话时记录本标签页的登录入口，供失效后回跳。
 * 参数 city 为已验证账号的城市代码或登录入口拼音，空串表示通用入口。
 * 返回值 无。
 */
export function rememberLoginCity(city: string) {
  currentCity = loginCity(city)
  try {
    if (currentCity) sessionStorage.setItem(key, currentCity)
    else sessionStorage.removeItem(key)
  } catch {
    // 禁用会话存储时仍保留本页已核实的入口。
  }
}

/**
 * 用途 在刷新页面且会话已过期时恢复此前的登录入口。
 * 参数 无。
 * 返回值 当前标签页的城市拼音，无有效记录时返回空串。
 */
function rememberedCity(): string {
  if (currentCity !== undefined) return currentCity
  try {
    return loginCity(sessionStorage.getItem(key))
  } catch {
    return ''
  }
}

/**
 * 用途 生成站内登录地址，供会话超时、主动退出和改密后使用。
 * 参数 redirect 为待恢复的业务地址，cityCode 为明确指定的入口，省略时恢复本标签页记录。
 * 返回值 受支持的登录路径及可选的编码回跳参数。
 */
export function loginDestination(redirect?: string, cityCode?: unknown): string {
  const city = cityCode === undefined ? rememberedCity() : loginCity(cityCode)
  const path = city ? '/login/' + city : '/login'
  return redirect ? path + '?redirect=' + encodeURIComponent(redirect) : path
}
