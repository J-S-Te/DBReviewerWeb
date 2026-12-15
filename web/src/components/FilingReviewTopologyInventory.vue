<script setup lang="ts">
import { computed } from 'vue'
import type { FilingRuleEvidence } from '../lib/domain'
import type { FilingTopologyGroup } from '../lib/filingReviewEvidence'
import { auditCheckpointLabel } from '../lib/filingAuditCheckpointLabels'
import FilingReviewCitation from './FilingReviewCitation.vue'

const props = defineProps<{
  groups: FilingTopologyGroup[]
  scopeReason?: string
  canLocate: (evidence: FilingRuleEvidence) => boolean
  paragraph: (evidence: FilingRuleEvidence) => string | undefined
  selected: (evidence: FilingRuleEvidence) => boolean
  unavailable: boolean
}>()
const emit = defineEmits<{ select: [evidence: FilingRuleEvidence] }>()
const rows = computed(() => props.groups.flatMap(group => group.rows))
const count = computed(() => rows.value.length)
// 每张图先列出差异和待核项，已匹配名称在后，组内保留原来的定位索引。
const orderedGroups = computed(() => props.groups.map(({ image, rows }) => ({
  image,
  rows: [...rows].sort((a, b) => Number(a.status === 'matched') - Number(b.status === 'matched')),
})))
const visual = computed(() => rows.value.filter(row => row.field?.startsWith('topology_visual_')))
const pending = computed(() => visual.value.filter(row => row.status === 'pending'))
const names = computed(() => rows.value.filter(row => row.field === 'topology_asset_identity'))
const matched = computed(() => [...new Set(names.value.filter(row => row.status === 'matched').map(row => row.subject))])
const pendingNames = computed(() => [...new Set(names.value.filter(row => row.status === 'pending').map(row => row.subject))])
const notes = computed(() => {
  const namesOnly = /^(?:同图设备名称待核(?:待人工核验)?|拓扑图与报告 R02 的图文表述需核对[：:]设备名称[。.]请对照同图与报告正文确认[。.]?)$/u
  const missingCount = /(?:暂无|缺少|未给出|无法确认).*(?:数量|台数)|(?:数量|台数).*(?:待核|缺证|不足|仍需核对)/u
  const quantity = new Set(props.groups.flatMap(({ rows }) => rows
    .filter(row => row.field === 'topology_asset_count' && row.status === 'pending')
    .map(row => row.subject + ' · ' + row.message)))
  const nameNotes: string[] = []
  const other: string[] = []
  for (const raw of props.scopeReason?.split('\n') ?? []) {
    const line = raw.trim()
    if (!line) continue
    if (namesOnly.test(line)) {
      // 有逐设备回执时直接列出对应设备，避免沿用没有说明对象的旧批次提示。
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
</script>

<template>
  <dl v-if="groups.length === 1 && (matched.length || pendingNames.length || notes.nameNotes.length) ||
    notes.quantity.length || pending.length"
    class="topology-overview">
    <div v-if="matched.length && groups.length === 1">
      <dt class="topology-overview-checked" title="仅表示原图与正文的名称相符">
        {{ visual.length ? '名称相符' : '已核对设备' }}
      </dt>
      <dd>{{ matched.join('、') }}</dd>
    </div>
    <div v-if="groups.length === 1 && (pendingNames.length || notes.nameNotes.length)">
      <dt>设备名称待核</dt>
      <dd>{{ (pendingNames.length ? pendingNames : notes.nameNotes).join('、') }}</dd>
    </div>
    <div v-if="pending.length">
      <dt>图文待核</dt>
      <dd>{{ pending.length }} 项，展开对照查看逐项依据</dd>
    </div>
    <div v-if="notes.quantity.length">
      <dt>数量缺证</dt>
      <dd>{{ notes.quantity.join('；') }}</dd>
    </div>
  </dl>
  <p v-for="(note, index) in notes.other" :key="index">{{ note }}</p>
  <details v-if="count" class="review-topology-inventory">
    <summary>
      {{ visual.length ? '拓扑图与报告正文对照' : '拓扑资产与 R02 对照' }} · {{ count }} 项
    </summary>
    <p v-if="!visual.length && matched.length" class="topology-note">
      名称相符仅说明图文都提到了该对象，数量和部署位置需分别核对。
    </p>
    <table :aria-label="visual.length ? '拓扑图与报告正文对照' : '拓扑资产与报告 R02 对照'">
      <thead>
        <tr>
          <th scope="col">对象 / 核验项</th>
          <th scope="col">图中记录</th>
          <th scope="col">{{ visual.length ? '报告正文' : 'R02 正文' }}</th>
        </tr>
      </thead>
      <tbody v-for="{ image, rows } in orderedGroups" :key="rows[0]?.index">
        <tr v-if="groups.length > 1" class="topology-image">
          <th colspan="3" scope="rowgroup">
            {{ image ? [image.fileName, image.location].filter(Boolean).join(' · ') : '原图位置待确认' }}
          </th>
        </tr>
        <tr v-for="row in rows" :key="row.index" class="topology-row">
          <th scope="row">
            <strong>{{ row.subject }}</strong>
            <small class="topology-status" :data-status="row.status">
              <span class="topology-dot" aria-hidden="true"></span>
              {{ fields[row.field ?? ''] || auditCheckpointLabel(row.field) }} · {{ statuses[row.status] }}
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
</template>

<style scoped>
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
.topology-image { color: #47627d; background: #eef4fa; }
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
