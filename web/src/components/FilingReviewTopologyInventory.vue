<script setup lang="ts">
import { computed } from 'vue'
import type { FilingRuleEvidence } from '../lib/domain'
import { isFilingPdf, type FilingTopologyGroup, type FilingTopologyRow } from '../lib/filingReviewEvidence'
import { auditCheckpointLabel } from '../lib/filingAuditCheckpointLabels'
import FilingReviewCitation from './FilingReviewCitation.vue'

const props = defineProps<{
  group?: FilingTopologyGroup
  scopeReason?: string
  canLocate: (evidence: FilingRuleEvidence) => boolean
  paragraph: (evidence: FilingRuleEvidence) => string | undefined
  selected: (evidence: FilingRuleEvidence) => boolean
  unavailable: boolean
}>()
const emit = defineEmits<{ select: [evidence: FilingRuleEvidence] }>()
const rows = computed(() => props.group?.rows ?? [])
const priority = { different: 0, pending: 1, matched: 2 }
const ordered = computed(() => [...rows.value].sort((a, b) => priority[a.status] - priority[b.status]))
const visual = computed(() => rows.value.some(row => row.field?.startsWith('topology_visual_')))
const names = computed(() => rows.value.filter(row => row.field === 'topology_asset_identity'))
const matched = computed(() => [...new Set(names.value.filter(row => row.status === 'matched').map(row => row.subject))])
const pendingNames = computed(() => [...new Set(names.value.filter(row => row.status === 'pending').map(row => row.subject))])
const notes = computed(() => {
  const namesOnly = /^(?:同图设备名称待核(?:待人工核验)?|拓扑图与报告 R02 的图文表述需核对[：:]设备名称[。.]请对照同图与报告正文确认[。.]?)$/u
  const missingCount = /(?:暂无|缺少|未给出|无法确认).*(?:数量|台数)|(?:数量|台数).*(?:待核|缺证|不足|仍需核对)/u
  const quantity = new Set(rows.value
    .filter(row => row.field === 'topology_asset_count' && row.status === 'pending')
    .map(row => [row.subject, row.message].filter(Boolean).join(' · ')))
  const listed = new Set(rows.value.flatMap(row => [row.message, row.subject + ' · ' + row.message]))
  const nameNotes: string[] = []
  const other: string[] = []
  for (const line of new Set(props.scopeReason?.split('\n').map(text => text.trim()))) {
    if (!line || listed.has(line)) continue
    if (line.startsWith('请对照拓扑原图与报告 R02，核对尚未匹配的设备：') &&
      line.slice(line.indexOf('：') + 1).replace(/。$/u, '').split('、')
        .every(name => pendingNames.value.includes(name))) continue
    if (namesOnly.test(line)) {
      // 已有对应设备时，沿用明确对象，避免再列没有对象的旧版名称提示。
      if (!pendingNames.value.length) nameNotes.push(line)
    } else if (missingCount.test(line)) {
      quantity.add(line)
    } else {
      other.push(line)
    }
  }
  return { quantity: [...quantity], nameNotes, other }
})
const statuses = { matched: '已核对一致', different: '存在差异', pending: '待核实' } as const
const fields: Record<string, string> = {
  topology_asset_identity: '设备名称',
  topology_asset_count: '设备数量',
  topology_asset_location: '部署位置',
}

/**
 * 用途 把图文对照的检查点压缩为当前图内的维度名称。
 * 参数 field 为原始核验字段，历史回执可能缺少此值。
 * 返回值 短中文维度名，未知字段沿用检查点词表的缺省名称。
 */
function fieldLabel(field?: string) {
  const label = field && Object.hasOwn(fields, field) ? fields[field] : undefined
  return label ?? auditCheckpointLabel(field).replace(/^拓扑图/u, '')
}

/**
 * 用途 为问题句保留引文的起止信息，原始全文仍在逐项对照中。
 * 参数 value 为本条图文回执的对象或引文。
 * 返回值 合并空白后的短摘录，过长时标出省略位置。
 */
function shortExcerpt(value: string) {
  const chars = Array.from(value.trim().replace(/\s+/gu, ' '))
  return chars.length > 23 ? chars.slice(0, 13).join('') + '…' + chars.slice(-9).join('') : chars.join('')
}

/**
 * 用途 只摘取能定位到同一材料的原始引文，未核实的文字不能充当证据。
 * 参数 sources 为本侧的候选依据，diagram 为核对正文归属时的原图依据。
 * 返回值 第一处可定位的非空引文及其来源，缺证时返回空值。
 */
function locatedSource(sources: FilingRuleEvidence[], diagram?: FilingRuleEvidence) {
  return sources.find(ref => ref.attachmentId && ref.kind !== 'image_location' &&
    ref.verificationStatus !== 'unverifiable' && ref.location?.trim() && ref.quote?.trim() &&
    (!diagram || ref.attachmentId === diagram.attachmentId && ref.fileName === diagram.fileName &&
      (ref.scopeId ?? '') === (diagram.scopeId ?? '')))
}

/**
 * 用途 将单项待核或差异写成可直接核对的短句，只对已发布且有双侧依据的差异作肯定表述。
 * 参数 row 为当前原图的一条图文对照。
 * 返回值 包含对象、图文依据或缺证侧以及判断结果的一句话。
 */
function problemSentence(row: FilingTopologyRow) {
  const diagram = locatedSource(row.diagram)
  const name = shortExcerpt(row.subject)
  const field = fieldLabel(row.field)
  if (!diagram) return '「' + name + '」的' + field + '缺少可核实的原图依据。'
  const report = locatedSource(row.report, diagram)?.quote
  const same = diagram.quote.trim() === row.subject.trim()
  const observed = '图示「' + shortExcerpt(diagram.quote) + '」'
  if (row.status === 'different' && report) {
    const target = same ? field : '「' + name + '」的' + field
    return target + '有差异，' + observed + '，正文为「' + shortExcerpt(report) + '」。'
  }
  const focus = same ? observed : '「' + name + '」的图中记录为「' + shortExcerpt(diagram.quote) + '」'
  const source = report ? '正文提到「' + shortExcerpt(report) + '」' : '缺少对应正文依据'
  let action = field
  if (row.field === 'topology_visual_containment') action = '归属关系'
  if (row.field === 'topology_visual_links') {
    if (name.endsWith('（框）')) action = '外框的连接范围'
    else if (!report && row.message?.includes('同框')) return focus + '，缺少正文依据，不能仅凭同框认定直连。'
    else action = '连线端点与方向'
  }
  return focus + '，' + source + '，无法确认' + action + '。'
}

const problems = computed(() => ordered.value.flatMap(row => {
  // 名称和数量待核已在清单中逐项列示，避免把同一事项再提示一次。
  if (row.status === 'matched' || row.status === 'pending' &&
    (row.field === 'topology_asset_identity' || row.field === 'topology_asset_count')) return []
  return [{ index: row.index, sentence: problemSentence(row), status: row.status }]
}))

const stats = computed(() => {
  const total = { matched: 0, pending: 0, different: 0 }
  const dimensions = { pending: new Map<string, number>(), different: new Map<string, number>() }
  for (const row of rows.value) {
    total[row.status]++
    if (row.status === 'matched') continue
    const counts = dimensions[row.status]
    const label = fieldLabel(row.field)
    counts.set(label, (counts.get(label) ?? 0) + 1)
  }
  return { total, dimensions }
})
const overview = computed(() => [
  { label: visual.value ? '名称相符' : '已核对设备', values: matched.value, matched: true },
  { label: '设备名称待核', values: pendingNames.value.length ? pendingNames.value : notes.value.nameNotes },
  { label: '数量缺证', values: notes.value.quantity },
].filter(entry => entry.values.length))
</script>

<template>
  <section v-if="rows.length || scopeReason" class="topology-group">
    <div v-if="group" class="topology-stats" role="group" aria-label="图文对照统计">
      <div class="topology-picture">
        <FilingReviewCitation v-if="group.image && (isFilingPdf(group.image) || canLocate(group.image))"
          :evidence="group.image" :accessible="canLocate(group.image)"
          :paragraph="paragraph(group.image)" :active="selected(group.image)" :unavailable="unavailable"
          compact @select="emit('select', $event)" />
        <span v-else>{{ group.image?.location || '原图位置待确认' }}</span>
      </div>
      <div class="topology-totals">
        <span>图文明细</span>
        <span class="matched">已核 {{ stats.total.matched }} 项</span>
        <span :class="{ pending: stats.total.pending }">待核 {{ stats.total.pending }} 项</span>
        <span :class="{ different: stats.total.different }">差异 {{ stats.total.different }} 项</span>
      </div>
      <template v-for="(counts, status) in stats.dimensions" :key="status">
        <div v-if="counts.size" class="topology-dimensions" :class="status">
          <strong>{{ status === 'pending' ? '待核' : '差异' }}</strong>
          <span v-for="[label, count] in counts" :key="label">{{ label }} {{ count }}</span>
        </div>
      </template>
    </div>
    <div v-if="problems.length" class="topology-problems" role="group" aria-label="图文核对要点">
      <p v-for="item in problems.slice(0, 3)" :key="item.index" class="topology-problem"
        :class="item.status">{{ item.sentence }}</p>
      <details v-if="problems.length > 3">
        <summary>查看其余 {{ problems.length - 3 }} 项核对要点</summary>
        <p v-for="item in problems.slice(3)" :key="item.index" class="topology-problem"
          :class="item.status">{{ item.sentence }}</p>
      </details>
    </div>
    <dl v-if="overview.length" class="topology-overview">
      <div v-for="entry in overview" :key="entry.label">
        <dt :class="{ 'topology-overview-checked': entry.matched }"
          :title="entry.matched ? '仅表示原图与正文的名称相符' : undefined">{{ entry.label }}</dt>
        <dd>
          <details v-if="entry.values.length > 3 || entry.values.join('、').length > 70">
            <summary>共 {{ entry.values.length }} 项，查看明细</summary>
            <p v-for="value in entry.values" :key="value">{{ value }}</p>
          </details>
          <template v-else>{{ entry.values.join('、') }}</template>
        </dd>
      </div>
    </dl>
    <details v-if="notes.other.length > 2 || notes.other.join('').length > 90" class="topology-reasons">
      <summary>{{ group ? '其他核验说明' : '拓扑核验说明' }} · {{ notes.other.length }} 条</summary>
      <p v-for="line in notes.other" :key="line">{{ line }}</p>
    </details>
    <template v-else>
      <p v-for="line in notes.other" :key="line">{{ line }}</p>
    </template>
    <details v-if="rows.length" class="review-topology-inventory">
      <summary>
        {{ visual ? '拓扑图与报告正文对照' : '拓扑资产与 R02 对照' }} · {{ rows.length }} 项
      </summary>
      <p v-if="!visual && matched.length" class="topology-note">
        名称相符仅说明图文都提到了该对象，数量和部署位置需分别核对。
      </p>
      <table :aria-label="visual ? '拓扑图与报告正文对照' : '拓扑资产与报告 R02 对照'">
        <thead>
          <tr>
            <th scope="col">对象 / 核验项</th>
            <th scope="col">图中记录</th>
            <th scope="col">{{ visual ? '报告正文' : 'R02 正文' }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in ordered" :key="row.index" class="topology-row">
            <th scope="row">
              <strong>{{ row.subject }}</strong>
              <small class="topology-status" :data-status="row.status">
                <span class="topology-dot" aria-hidden="true"></span>
                {{ fieldLabel(row.field) }} · {{ statuses[row.status] }}
              </small>
              <small v-if="row.message" class="topology-text" :title="row.message">{{ row.message }}</small>
            </th>
            <td v-for="(sources, side) in [row.diagram, row.report]" :key="side">
              <span v-if="!sources.length" class="muted">暂无对应引文</span>
              <div v-for="(evidence, index) in sources" :key="index" class="topology-source">
                <span v-if="!isFilingPdf(evidence) && evidence.quote" class="topology-text" :title="evidence.quote">{{ evidence.quote }}</span>
                <FilingReviewCitation v-if="isFilingPdf(evidence) || canLocate(evidence)" :evidence="evidence"
                  :accessible="canLocate(evidence)" :paragraph="paragraph(evidence)"
                  :active="selected(evidence)" :unavailable="unavailable" compact @select="emit('select', $event)" />
                <span v-else-if="!evidence.quote" class="muted">{{ evidence.location || '暂无对应引文' }}</span>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </details>
  </section>
</template>

<style scoped>
.topology-group { min-width: 0; font-size: .85rem; line-height: 1.5; overflow-wrap: anywhere; }
.topology-group + .topology-group { margin-block-start: .65rem; }
.topology-group summary { cursor: pointer; color: #315b86; }
.topology-group p { margin: .24rem 0 0; }
.topology-stats { margin-block: .35rem; }
.topology-picture { color: #526476; }
.topology-problem { padding-inline-start: .5rem; border-inline-start: 2px solid currentColor; }
.topology-problems details { margin-block: .25rem; }
.topology-totals, .topology-dimensions { display: flex; flex-wrap: wrap; gap: .1rem .7rem; }
.topology-totals { margin-block: .25rem; color: #526476; font-weight: 600; font-variant-numeric: tabular-nums; }
.topology-dimensions { font-size: .8rem; }
.matched { color: #167045; }
.pending { color: #875400; }
.different { color: #b42335; }
.topology-overview { display: grid; gap: .3rem; margin: .4rem 0; font-size: .85rem; }
.topology-overview > div {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  align-items: baseline;
  column-gap: .55rem;
}
.topology-overview dt { color: #875400; font-weight: 600; }
.topology-overview dt.topology-overview-checked { color: #167045; }
.topology-overview dd { margin: 0; overflow-wrap: anywhere; }

.review-topology-inventory {
  margin-block-start: .45rem;
  border: 1px solid #dbe7f3;
  border-radius: 6px;
  background: #fff;
}
.review-topology-inventory > summary { padding: 6px 10px; cursor: pointer; color: #315b86; font-size: .82rem; }
.topology-note { padding: 0 10px 6px; margin: 0; color: #526476; font-size: .8rem; }
.review-topology-inventory table { width: 100%; border-collapse: collapse; table-layout: fixed; font-size: .8rem; }
.review-topology-inventory th, .review-topology-inventory td {
  padding: 6px 10px;
  border-block-start: 1px solid #e2eaf3;
  text-align: start;
  vertical-align: top;
  overflow-wrap: anywhere;
}
.review-topology-inventory th[scope='row'] { font-weight: normal; }
.topology-row:nth-child(even) { background: #f7f9fc; }
.topology-status, .topology-text { display: block; margin-block-start: .1rem; }
.topology-text { white-space: pre-line; }
.topology-dot {
  display: inline-block;
  width: .52rem;
  height: .52rem;
  margin-inline-end: .15rem;
  border-radius: 50%;
  background: #b7791f;
}
.topology-status[data-status='matched'] .topology-dot { background: #168153; }
.topology-status[data-status='different'] .topology-dot { background: #b42335; }
.topology-source + .topology-source { margin-block-start: .2rem; }
</style>
