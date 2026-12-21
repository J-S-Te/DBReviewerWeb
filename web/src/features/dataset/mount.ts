import { createApp } from 'vue'

// mountAnnotation 仅在审核工作台的管理员路由按需装载组件及样式，导航离开时释放请求。
export async function mountAnnotation(host: HTMLElement) {
  const { default: Workbench } = await import('./AnnotationWorkbench.vue')
  if (!host.isConnected) return
  const app = createApp(Workbench)
  app.mount(host)
  return () => app.unmount()
}
