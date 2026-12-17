import type { RouteRecordRaw } from 'vue-router'

// 合并运行与独立审核共用同一组入口，保持历史链接和上传标识一致。
export const reportReviewRoutes: RouteRecordRaw[] = [
  { path: '/reports/:id/ai-review', component: () => import('../views/ReportAiReview.vue'),
    props: true, meta: { section: 'reports', title: '智能报告审阅', standalone: true, fullscreenLayout: true } },
  { path: '/reports/review-upload', component: () => import('../views/ReviewUpload.vue'),
    meta: { section: 'reports', title: '上传审核报告', standalone: true, reviewUpload: true } },
  { path: '/reports/review-upload/:id/ai-review', component: () => import('../views/ReportAiReview.vue'),
    props: route => ({ id: route.params.id, uploaded: true }),
    meta: { section: 'reports', title: '智能报告审阅', standalone: true, fullscreenLayout: true } },
]
