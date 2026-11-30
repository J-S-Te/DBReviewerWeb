import type { Attachment, FilingReviewItem, FilingRuleCheck, FilingRuleEvidence } from './domain'

export interface FilingTextDocument {
  fileName: string
  member?: string
  category: string
  sections: Array<{
    title: string
    titleParagraph?: number
    paragraphs: string[]
    paragraphNumbers?: number[]
  }>
  truncated?: boolean
  message?: string
}

export interface WordEvidenceTarget {
  attachment: Attachment
  member?: string
  paragraph?: number
}

const rulesByMaterial = new Map<string, readonly string[]>([
  ['filing_form', ['object_number', 'system_and_unit', 'classification_date', 'seals', 'responsible_person', 'protection_level',
    'assets', 'business_description', 'carried_data', 'responsible_entity', 'filing_certificate']],
  ['classification_report', ['system_and_unit', 'classification_date', 'seals', 'responsible_person',
    'protection_level', 'assets', 'business_description', 'carried_data', 'responsible_entity']],
  ['expert_opinion', ['system_and_unit', 'classification_date', 'responsible_person', 'protection_level']],
  ['data_survey', ['carried_data']],
  ['filing_certificate', ['filing_certificate']],
  ['authorization', ['seals']],
])

/**
 * 用途 按附件和归档成员筛选批注，并保留适用材料的缺项检查。
 * 参数 items、checks 为审核表及预审结论，attachment、member 为可选的当前原件与归档成员。
 * 返回值 按审核表顺序排列的条目及其原始出处索引，未选择附件时返回全部条目。
 */
export function reviewRows<T extends FilingReviewItem>(items: readonly T[],
  checks: ReadonlyMap<string, FilingRuleCheck>, attachment?: Attachment, member?: string,
) {
  const applicable = attachment && !member ? rulesByMaterial.get(attachment.kind) : undefined
  return items.flatMap(item => {
    const check = checks.get(item.ruleId)
    const citations = (check?.evidence ?? []).map((evidence, index) => ({ evidence, index }))
    if (!attachment) return [{ item, check, citations }]
    if (!citations.length) {
      return applicable?.includes(item.ruleId) ? [{ item, check, citations }] : []
    }
    const matches = citations.filter(({ evidence }) => evidence.attachmentId === attachment.id &&
      (!member || evidence.fileName === `${attachment.fileName} / ${member}`))
    return matches.length ? [{ item, check, citations: matches }] : []
  })
}

/**
 * 用途 判断所选材料是否支持现有 Word 文字预览。
 * 参数 attachment 为备案附件，member 为可选的备案包成员路径。
 * 返回值 可尝试解析时为真。
 */
export function canPreviewWord(attachment: Attachment, member?: string) {
  return member ? /\.docx?$/i.test(member) : /\.docx?$/i.test(attachment.fileName) ||
    attachment.kind === 'filing_package' && /\.zip$/i.test(attachment.fileName)
}

/**
 * 用途 将已有审核依据映射到准确的附件、归档成员和原文段号。
 * 参数 evidence 为审核依据，attachments 为当前有权读取的附件列表。
 * 返回值 真实出处，缺少对应附件时为空。
 */
export function wordEvidenceTarget(evidence: FilingRuleEvidence, attachments: Attachment[]): WordEvidenceTarget | undefined {
  const attachment = attachments.find(item => item.id === evidence.attachmentId)
  if (!attachment) return
  const prefix = attachment.fileName + ' / '
  const member = attachment.kind === 'filing_package' && evidence.fileName.startsWith(prefix)
    ? evidence.fileName.slice(prefix.length) || undefined : undefined
  const found = /^第\s*([1-9]\d*)\s*段$/.exec(evidence.location)
  const paragraph = found && !evidence.kind && (attachment.kind !== 'filing_package' || member) &&
    canPreviewWord(attachment, member) ? Number(found[1]) : undefined
  return { attachment, member, paragraph }
}

/**
 * 用途 为证据和原文生成一致的段落标识，区分归档中同名文件。
 * 参数 member 是可选归档成员的完整路径，paragraph 是原件段号。
 * 返回值 可匹配的段落标识，缺少段号时为空。
 */
export function wordParagraphKey(member?: string, paragraph?: number) {
  return paragraph === undefined ? undefined : JSON.stringify([member ?? '', paragraph])
}

/**
 * 用途 判断指定原始段号是否存在于本次实际返回的文字预览。
 * 参数 document 为已加载的 Word，number 为原件的解析段号。
 * 返回值 标题或段落文字，缺失或超出预览范围时为空。
 */
export function wordPreviewParagraph(document: FilingTextDocument, number: number) {
  for (const section of document.sections) {
    if (section.titleParagraph === number) return section.title
    const index = section.paragraphNumbers?.indexOf(number) ?? -1
    if (index >= 0) return section.paragraphs[index]
  }
}

/**
 * 用途 将解析段号对应到 DOCX 正文章节或表格单元的渲染段落。
 * 参数 document 为带原始段号的文字，number 为批注段号，rendered 为版式中的段落文字。
 * 返回值 可可靠定位的版式段落索引，内容缺失或有歧义时为空。
 */
export function wordLayoutParagraphIndex(document: FilingTextDocument, number: number, rendered: readonly string[]) {
  /**
   * 用途 忽略 Office 渲染引入的空白差异，保留原文其余字符。
   * 参数 value 为提取或版式渲染的单段文字。
   * 返回值 用于比较的文字。
   */
  const normalize = (value: string) => value.normalize('NFC').replace(/[\s\u200b]+/gu, '')
  const source = document.sections.flatMap(section => [
    ...(section.titleParagraph === undefined ? [] : [{ text: section.title, number: section.titleParagraph }]),
    ...section.paragraphs.map((text, index) => ({ text, number: section.paragraphNumbers?.[index] })),
  ]).map(entry => ({ ...entry, text: normalize(entry.text) })).filter(entry => entry.text)
  const position = source.findIndex(entry => entry.number === number)
  const target = source[position]
  if (!target || document.truncated && position === source.length - 1) return

  const layout = rendered.map((text, index) => ({ index, text: normalize(text) })).filter(entry => entry.text)
  const matches = layout.filter(entry => entry.text === target.text)
  if (matches.length === 1 && source.filter(entry => entry.text === target.text).length === 1) return matches[0]?.index
  if (!document.truncated && matches.length > 1 && layout.length === source.length &&
    source.every((entry, index) => entry.text === layout[index]?.text)) return layout[position]?.index
}
