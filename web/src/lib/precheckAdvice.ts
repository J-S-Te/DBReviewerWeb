import type { Precheck } from './domain'
import { auditCheckpointLabel, localizeAuditCheckpointText } from './filingAuditCheckpointLabels.ts'
import { filingFindingSummary } from './filingFindingSummary.ts'
import { filingReviewMessage } from './filingReviewMessage.ts'

type Advice = NonNullable<Precheck['recommendation']>

// 只接受批次清点回执的完整数量关系，兼容未保存检查点编号的历史批次。
const batchCount = /^(?:本批)?表一声明(\d+)个定级对象，实际定位表二(\d+)张、表三(\d+)张、定级报告(\d+)份，实际数量和本次声明不符[。]?$/u

/**
 * 用途 将已确认的批次数量差异合并为一条说明，不推断缺件属于哪个对象。
 * 参数 message 为批次清点的原始缺陷说明。
 * 返回值 仅缺件时列出差额，存在超额时列出各项实数，无法确认时返回空串。
 */
function batchCorrection(message: string) {
  const counts = batchCount.exec(message.replace(/\s/gu, ''))
  if (!counts) return ''
  const total = Number(counts[1])
  const actual = counts.slice(2).map(Number)
  if (!total || actual.some(n => n > total)) {
    return '申报 ' + total + ' 个定级对象，实际识别到表二 ' + actual[0] +
      ' 张、表三 ' + actual[1] + ' 张、定级报告 ' + actual[2] + ' 份，数量不符。'
  }
  const labels = ['表二', '表三', '定级报告']
  const missing = actual.flatMap((count, i) => count < total
    ? [labels[i] + ' ' + (total - count) + (i === 2 ? ' 份' : ' 张')] : [])
  return missing.length ? '本次申报 ' + total + ' 个定级对象，请补齐' + missing.join('、') + '。' : ''
}

/**
 * 用途 将补正面板首句限定为已确认的主要问题，待核、覆盖情况和明细仍独立展示。
 * 参数 advice 为预审接口返回的建议，ruleTitles 为本批次规则名称。
 * 返回值 一句补正说明，其他审核状态保留服务端原结论。
 */
export function precheckAdviceText(advice: Advice | undefined, ruleTitles: ReadonlyMap<string, string>) {
  if (advice?.action !== 'correct') return advice?.summary
  const issues = advice.confirmedIssues?.filter(issue => issue.status === 'confirmed') ?? []
  for (const issue of issues) {
    const counts = batchCorrection(issue.message)
    if (counts) return counts
  }

  const required = [...new Set(advice.missingMaterials?.map(name => name.trim()).filter(Boolean))]
  if (required.length) {
    const names = required.slice(0, 3).join('、') + (required.length > 3 ? '等必传材料' : '')
    return '备案材料不齐，请补交' + names + '。'
  }

  const [issue] = issues
  if (issues.length === 1 && issue) {
    const summary = filingFindingSummary(issue).replace(/^备案表(?=表[一二三四五六七八九十])/u, '')
    if (summary.length <= 80 && /^(表|报告|定级报告|云平台证明)/u.test(summary) &&
      /却|但|不符|不一致|不同|空白|未填|缺少|漏填|矛盾/u.test(summary) &&
      /^[^。！？\n]+[。！？]?$/u.test(summary) && !summary.includes('请')) {
      return /[。！？]$/u.test(summary) ? summary : summary + '。'
    }
  }
  const points = new Set<string>()
  for (const issue of issues) {
    const point = filingReviewMessage(localizeAuditCheckpointText(issue.message), 'fail').points[0]
    if (point && point.length <= 26 && !/[。！？\n]/u.test(point)) points.add(point)
    if (points.size === 2) break
  }
  if (points.size) return [...points].join('，') + '。'

  const titles = issues.map(issue => {
    const label = auditCheckpointLabel(issue.checkKey || issue.field)
    return label === '审核检查项' ? ruleTitles.get(issue.ruleId ?? '') : label
  }).filter((title): title is string => Boolean(title))
  const names = [...new Set(titles.length ? titles : advice.failedChecks)].slice(0, 2)
  return names.length ? names.join('、') + '存在已确认的填报问题。'
    : advice.summary
}
