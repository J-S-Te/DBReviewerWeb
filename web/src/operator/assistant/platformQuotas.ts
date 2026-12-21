/** 阶段 3 平台存储配额：仅将后端 409 quota_exceeded 的公开维度转成清晰文案，不计算或承诺自动清理。 */
export type QuotaDimension = 'tasks' | 'revisions' | 'imports' | 'import_bytes' | 'deep_checks' | 'handoffs'
interface QuotaFailure { code?: unknown; dimension?: unknown; limit?: unknown }
/**
 * 用途 识别平台存储配额错误并按 dimension 返回明确提示。
 * 参数 error 为 ApiError、普通错误或未知对象；只读 code/dimension/limit，不读取正文、文件名或归属。
 * 返回值 配额提示；不是 quota_exceeded 时返回 null，由调用方沿用原错误映射。
 */
export function quotaExceededMessage(error: unknown): string | null {
  if (!error || typeof error !== 'object') return null
  const failure = error as QuotaFailure & { details?: unknown }
  const details = failure.details && typeof failure.details === 'object' ? failure.details as QuotaFailure : failure
  if (failure.code !== 'quota_exceeded' && details.code !== 'quota_exceeded') return null
  const dimension = details.dimension ?? failure.dimension
  const limit = details.limit ?? failure.limit
  if (dimension === 'tasks') return '当前账号在该单位的平台任务数量已达上限（' + (limit ?? 100) + ' 个），本次未创建新任务，现有任务和本页内容均未改变。暂不支持自动清理或删除旧任务，请联系管理员处理。'
  if (dimension === 'revisions') return '该任务已保存的修订数量已达上限（' + (limit ?? 300) + ' 版），本次写入未发生，也未修改任何版本。请从最新版本继续核对；暂不支持自动清理历史版本，请联系管理员处理。'
  if (dimension === 'imports') return '该任务的平台审核取证导入记录已达上限（' + (limit ?? 30) + ' 次），本次未上传成功、未生成候选或修订。请继续核对已有候选；暂不支持自动清理或删除旧导入，请联系管理员处理。'
  if (dimension === 'import_bytes') return '该任务累计的平台审核取证原件已达容量上限（' + (limit ?? 209715200) + ' 字节，约 200 MiB），本次未上传成功、未生成候选或修订。请先人工填写或联系管理员处理；不会自动删除原件或承诺自动清理。'
  if (dimension === 'deep_checks') return '该任务的平台深度自查归档数量已达上限（' + (limit ?? 100) + ' 条），本次未执行完成，也未保存新的检查记录或修改任何草稿、正式案件。暂不支持自动清理旧检查，请联系管理员处理。'
  if (dimension === 'handoffs') return '该任务的平台送审清单冻结记录已达上限（' + (limit ?? 100) + ' 条），本次未生成新的清单记录，也未修改草稿、任务、办理状态或正式案件。暂不支持自动清理旧清单，请联系管理员处理。'
  return '平台存储配额已用尽，本次操作未写入任何内容。暂不支持自动清理，请联系管理员处理。'
}
