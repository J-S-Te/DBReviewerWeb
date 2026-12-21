import { ApiError } from '../../lib/api.ts'
import type { Attachment } from '../../lib/domain.ts'
import { materialSnapshot, type PortalFiling } from './portal.ts'
import {
  IMPORT_FILE_LIMIT, IMPORT_MATERIAL_KINDS, IMPORT_UUID as uuid, type ImportMaterialKind,
} from './platformImports.ts'

export type ReusableAttachment = Attachment & { kind: ImportMaterialKind }

/**
 * 用途 只允许本单位有效批准备案中的单个 DOCX 进入平台取证选择器。
 * 参数 unit 为会话单位，filing 为用户选择的备案，signal 用于中止过期读取。
 * 返回值 绑定同一材料版本的取证原件目录，无法确定版本时拒绝复用。
 */
export async function reuseSnapshot(unit: string, filing: PortalFiling, signal: AbortSignal) {
  if (!unit || filing.organizationName !== unit || filing.status !== 'approved' ||
      filing.cancelledAt !== undefined) {
    throw new ApiError(409, 'invalid_scope', '所选备案不在当前可复用范围，请刷新后重新选择。')
  }
  const { materialRevision, items } = await materialSnapshot(filing, signal)
  if (typeof materialRevision !== 'number' || !Number.isSafeInteger(materialRevision) ||
      materialRevision < 0 || !Array.isArray(items)) {
    throw new ApiError(409, 'invalid_snapshot', '无法核实材料版本，请刷新附件目录后再试。')
  }
  const files = items.filter((item): item is ReusableAttachment =>
    typeof item?.id === 'string' && uuid.test(item.id) &&
    IMPORT_MATERIAL_KINDS.includes(item.kind as ImportMaterialKind) &&
    typeof item.fileName === 'string' && /\.docx$/i.test(item.fileName) &&
    !/[\\/\p{Cc}]/u.test(item.fileName) && new TextEncoder().encode(item.fileName).length <= 255 &&
    Number.isSafeInteger(item.size) && item.size > 0 && item.size <= IMPORT_FILE_LIMIT)
  return { materialRevision, files }
}
