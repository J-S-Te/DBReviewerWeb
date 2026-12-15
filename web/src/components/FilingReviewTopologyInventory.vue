<script setup lang="ts">
import { computed } from 'vue'
import type { FilingRuleEvidence } from '../lib/domain'
import type { FilingTopologyGroup } from '../lib/filingReviewEvidence'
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
        <FilingReviewCitation v-if="group.image && canLocate(group.image)" :evidence="group.image"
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
                <span v-if="evidence.quote" class="topology-text" :title="evidence.quote">{{ evidence.quote }}</span>
                <FilingReviewCitation v-if="canLocate(evidence)" :evidence="evidence" :paragraph="paragraph(evidence)"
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
