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

const checkingDetails = {
  materials: '正在读取附件和提取可核对的原文，识别备案表、定级报告和可用证据。',
  deepseek: '独立核对备案表填报要求和定级报告正文，保留各自的原文依据。',
  deepseek_compare: '用双方原文对照同一定级对象的字段、业务和服务含义。',
  deepseek_vision: '正在读取已批准的局部图像或将观察结果补入材料审核。',
  deepseek_summary: '汇集单件审核和跨材料证据，生成并核验全部 11 项结论。',
  local_rules: '使用本地规则核对必传材料、可读字段及对应原文。',
  fallback: '模型阶段未完整完成，正在使用可读原文执行本地规则。',
}

/**
 * 用途 根据预审状态和真实材料件数生成可展示的进度。
 * 参数 job 为服务端返回的当前预审任务，now 为当前浏览器时间戳。
 * 返回值 可见的状态、计数和进度值。未计量的阶段只提供当前状态。
 */
export function precheckProgress(job?: Precheck, now = Date.now()) {
  if (!job || job.stale || job.status === 'failed') return
  const started = Date.parse(job.stageStartedAt ?? '')
  const elapsedSeconds = Number.isFinite(started) ? Math.max(0, Math.floor((now - started) / 1000)) : undefined
  if (job.status === 'queued') {
    return { message: '等待后台检查', detail: '预审请求已受理，正在等待后台领取。',
      elapsedSeconds, max: 1, value: 0 }
  }

  const total = job.materialReviewTotal ?? 0
  const processed = job.materialReviews?.filter(material =>
    material.status === 'reviewed' || material.status === 'unreadable' || material.status === 'failed').length ?? 0
  const count = total > 0 ? { total, processed: Math.min(processed, total) } : undefined
  if (job.status === 'succeeded') {
    if (job.checkSource === 'deepseek' && job.fallbackReason) {
      return { message: 'DeepSeek 已保留部分终审结果', count, max: 1, value: 1 }
    }
    const partial = job.materialReviews?.some(material => material.status === 'unreadable' || material.status === 'failed')
    if (partial && job.checkSource === 'deepseek') {
      return { message: 'DeepSeek 已汇总可读材料，部分材料需人工复核', count, max: 1, value: 1 }
    }
    const message = job.checkSource === 'deepseek'
      ? (count ? 'DeepSeek 汇总终审已完成' : 'DeepSeek 预审已完成')
      : '规则检查已完成'
    return { message, count, max: 1, value: 1 }
  }

  const stage = job.progressStage
  const message = stage ? checkingMessages[stage] : '正在检查'
  const detail = stage ? checkingDetails[stage] : undefined
  if (job.progressStage === 'deepseek' && count) {
    return { message, detail, elapsedSeconds, count, max: count.total, value: count.processed }
  }
  return { message, detail, elapsedSeconds, count, max: 1 }
}
