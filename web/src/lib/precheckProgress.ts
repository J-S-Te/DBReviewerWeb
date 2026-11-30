import type { Precheck } from './domain'

const checkingMessages = {
  materials: '正在读取材料',
  deepseek: 'DeepSeek 正在独立审核备案表和定级报告',
  deepseek_compare: 'DeepSeek 正在续审和核对两份材料',
  deepseek_vision: 'DeepSeek 正在核验已批准的图像区域',
  deepseek_summary: 'DeepSeek 正在汇总终审',
  local_rules: '正在执行本地规则检查',
  fallback: '正在执行本地规则检查',
}

/**
 * 用途 根据预审状态和真实材料件数生成可展示的进度。
 * 参数 job 为服务端返回的当前预审任务。
 * 返回值 可见的状态、计数和进度值。未计量的阶段只提供当前状态。
 */
export function precheckProgress(job?: Precheck) {
  if (!job || job.stale || job.status === 'failed') return
  if (job.status === 'queued') return { message: '等待后台检查', max: 1, value: 0 }

  const total = job.materialReviewTotal ?? 0
  const count = total > 0 ? { total, processed: Math.min(job.materialReviews?.length ?? 0, total) } : undefined
  if (job.status === 'succeeded') {
    const partial = job.materialReviews?.some(material => material.status === 'unreadable' || material.status === 'failed')
    if (partial && job.checkSource === 'deepseek') {
      return { message: 'DeepSeek 已汇总可读材料，部分材料需人工复核', count, max: 1, value: 1 }
    }
    const message = job.checkSource === 'deepseek'
      ? (count ? 'DeepSeek 汇总终审已完成' : 'DeepSeek 预审已完成')
      : '规则检查已完成'
    return { message, count, max: 1, value: 1 }
  }

  const message = job.progressStage ? checkingMessages[job.progressStage] : '正在检查'
  if (job.progressStage === 'deepseek' && count) {
    return { message, count, max: count.total, value: count.processed }
  }
  return { message, count, max: 1 }
}
