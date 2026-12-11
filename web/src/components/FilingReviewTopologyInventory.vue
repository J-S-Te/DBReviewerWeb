<script setup lang="ts">
import { computed } from 'vue'
import type { FilingRuleEvidence } from '../lib/domain'
import type { FilingTopologyGroup } from '../lib/filingReviewEvidence'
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
const count = computed(() => props.groups.reduce((total, group) => total + group.rows.length, 0))
const names = computed(() => props.groups.flatMap(({ rows }) =>
  rows.filter(row => row.field === 'topology_asset_identity')))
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
  <dl v-if="matched.length || pendingNames.length || notes.nameNotes.length || notes.quantity.length"
    class="topology-overview">
    <div v-if="matched.length">
      <dt class="topology-overview-checked">已核对设备</dt>
      <dd>{{ matched.join('、') }}</dd>
    </div>
    <div v-if="pendingNames.length || notes.nameNotes.length">
      <dt>设备名称待核</dt>
      <dd>{{ (pendingNames.length ? pendingNames : notes.nameNotes).join('、') }}</dd>
    </div>
    <div v-if="notes.quantity.length">
      <dt>数量缺证</dt>
      <dd>{{ notes.quantity.join('；') }}</dd>
    </div>
  </dl>
  <p v-for="(note, index) in notes.other" :key="index">{{ note }}</p>
  <details v-if="count" class="review-topology-inventory">
    <summary>拓扑资产与 R02 对照 · {{ count }} 项</summary>
    <table aria-label="拓扑资产与报告 R02 对照">
      <thead>
        <tr>
          <th scope="col">设备 / 核验项</th>
          <th scope="col">图中记录</th>
          <th scope="col">R02 正文</th>
        </tr>
      </thead>
      <tbody v-for="{ image, rows } in groups" :key="rows[0]?.index">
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
              {{ fields[row.field ?? ''] || '图文对照' }} · {{ statuses[row.status] }}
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
.topology-text { max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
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
