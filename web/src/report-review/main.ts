import { createApp } from 'vue'
import { createRouter, createWebHistory, RouterView } from 'vue-router'
import { ApiError, errorText, reportReviewReadPath } from '../lib/api'
import { canVisit, refreshSession, reviewLoginDestination, session } from '../lib/session'
import { loginDestination } from '../lib/loginEntry'
import { reportReviewRoutes } from './routes'
import '../style.css'
import '../v2.css'

const router = createRouter({ history: createWebHistory(), routes: reportReviewRoutes })
const watermarkURL = import.meta.env.BASE_URL + 'assets/screen-watermark-v3.mjs'
const root = document.getElementById('app')!

/**
 * 用途 通过同源统一登录或首次改密恢复已校验的审核入口。
 * 参数 passwordChange 表示当前会话必须先修改密码。
 * 返回值 无，浏览器整页跳转。
 */
function authenticate(passwordChange = false) {
  const redirect = reviewLoginDestination(location.pathname) ?? '/review/'
  const destination = passwordChange
    ? '/account/password?' + new URLSearchParams({ redirect })
    : loginDestination(redirect, session.value ? session.value.cityCode ?? '' : undefined)
  location.replace(destination)
}

router.beforeEach(async to => {
  try {
    const actor = await refreshSession()
    if (!actor || actor.mustChangePassword) {
      authenticate(actor?.mustChangePassword)
      return false
    }
    if (!to.matched.length || !canVisit(actor, '/review') || !canVisit(actor, to.path) ||
        !actor.permissions.includes('admin.grade.report.audit') ||
        (to.meta.reviewUpload && !actor.permissions.includes('admin.grade.case.edit'))) {
      location.replace('/review/')
      return false
    }
    document.title = String(to.meta.title)
    return true
  } catch (error) {
    if (error instanceof ApiError && error.code === 'password_change_required') {
      authenticate(true)
      return false
    }
    throw error
  }
})

window.addEventListener('grade-business-session-expired', () => authenticate())

/**
 * 用途 在平台会话通过校验后展示独立审核页面，并沿用 Web 账号水印。
 * 参数 无。
 * 返回值 首次页面挂载任务，资源或导航失败时拒绝。
 */
async function startReview() {
  const { createScreenWatermark } = await import(/* @vite-ignore */ watermarkURL)
  const path = '/api/v1' + reportReviewReadPath('/screen-watermark')
  const watermark = createScreenWatermark(document, path)
  router.afterEach((_to, _from, failure) => {
    if (!failure) watermark.update(session.value)
  })
  const app = createApp(RouterView).use(router)
  await router.isReady()
  root.removeAttribute('role')
  app.mount(root)
}

void startReview().catch(error => {
  root.textContent = errorText(error) + ' 请刷新重试。'
})
