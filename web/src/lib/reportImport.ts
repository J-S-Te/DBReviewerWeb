import { api, params } from './api'
import type { CaseMutation } from './domain'

export const reportImportLimit = 50
export const reportImportMaxSize = 20 * 1024 * 1024

export interface ReportImplementationPlan {
  filingNumber: string
  planStatus: string
  plannedStart: string
  plannedEnd: string
  createdAt: string
}

export interface ReportImportMatch extends Partial<ReportImplementationPlan> {
  state: 'matched' | 'not_approved' | 'unmatched' | 'invalid_name'
  implementationId?: string
}

/**
 * 用途 将本批文件名发送给服务端精确匹配实施计划，或重新检索单份报告。
 * 参数 institution 为当前机构，names 为按顺序匹配的文件名，query 为可选检索词，signal 控制取消。
 * 返回值 服务端按输入顺序给出的匹配结果。
 */
export async function findReportPlans(institution: string, names: string[], query?: string, signal?: AbortSignal) {
  const response = await api<{ items: ReportImportMatch[] }>('/institution/reports/import-matches' + params({ institution }), {
    method: 'POST', body: { fileNames: names, query }, signal,
  })
  return response.items
}

/**
 * 用途 上传一份已匹配的报告原件并提交初审。
 * 参数 institution、file 为当前机构及原始文件，implementationId、id 为计划及请求标识，
 *      assessmentPersonId 为单份新报选择的测评人员。
 * 返回值 初审提交回执，重试时复用已保存的报告。
 */
export function submitMatchedReport(institution: string, file: File, implementationId: string, id: string,
  assessmentPersonId?: string,
) {
  const body = new FormData()
  body.append('file', file)
  body.append('implementationId', implementationId)
  body.append('requestId', id)
  if (assessmentPersonId) body.append('assessmentPersonId', assessmentPersonId)
  return api<CaseMutation>('/institution/reports/import-submissions' + params({ institution }), { method: 'POST', body })
}
