import { cityFromLoginRoute, loginCityCode, loginDestination } from './loginEntry.ts'

export const applicantRegistrationPath = '/auth/operator-registrations'
export const reviewRegistrationPath = '/operator-registrations'

/**
 * 用途 用同一城市生成申请辖区查询、提交所需的市代码和登录返回地址。
 * 参数 value 为注册页的 city 查询参数，未提供时使用通用入口。
 * 返回值 对应的注册入口信息，城市未知、为空或重复时返回 null。
 */
export function registrationEntry(value: unknown) {
  const city = cityFromLoginRoute(value)
  if (value !== undefined && !city) return null
  return {
    areasPath: applicantRegistrationPath + '/areas' + (city ? '?city=' + city : ''),
    loginPath: loginDestination(undefined, city),
    cityCode: loginCityCode(city) || undefined,
  }
}

export interface RegistrationArea {
  code: string
  label: string
}

export const registrationStatuses = {
  pending: '待审核',
  approved: '已通过',
  rejected: '已驳回',
}

export interface RegistrationResult {
  status: keyof typeof registrationStatuses
  createdAt: string
  reviewedAt?: string
  reason?: string
}

export interface RegistrationReceipt extends RegistrationResult {
  id: string
  lookupCode: string
}

export interface RegistrationItem extends RegistrationResult {
  id: string
  unitName: string
  creditCode: string
  contactName: string
  phone: string
  username: string
  areaCode: string
  district: string
  requestedDistrict?: string
  reviewConflict?: boolean
  pendingCount?: number
  reviewer?: string
  reviewerRole?: 'ROLE_SYS_ADMIN' | 'ROLE_REGULATOR'
  subjectId?: string
}
