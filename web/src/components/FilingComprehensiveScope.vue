<script setup lang="ts">
import { computed } from 'vue'
import { localizeAuditCheckpointText } from '../lib/filingAuditCheckpointLabels'
import type { FilingAuditCoverage } from '../lib/domain'
import { auditRelationSummary, auditScopeLimitations } from '../lib/precheckProgress'

const props = defineProps<{ coverage?: FilingAuditCoverage; includeGaps?: boolean }>()
const reasons = computed(() => auditScopeLimitations(props.coverage))
const detail = computed(() => props.coverage?.comprehensive)
const relationSummary = computed(() => auditRelationSummary(detail.value))
</script>

<template>
  <details v-if="detail || reasons.length" class="audit-scope" :class="{ incomplete: reasons.length }">
    <summary>
      {{ reasons.length ? '本批审核范围不完整 · 查看原因' : '全面审核明细' }}
      <span v-if="detail">记录 {{ detail.reviewed }} 项 · 其中存疑 {{ detail.unresolved }} 项</span>
      <span v-if="relationSummary" class="relation-summary">{{ relationSummary }}</span>
    </summary>
    <ul v-if="reasons.length">
      <li v-for="reason in reasons" :key="reason">{{ reason }}</li>
    </ul>
    <ul v-if="includeGaps && coverage?.gaps?.length">
      <li v-for="(gap, index) in coverage.gaps" :key="index">
        {{ [gap.fileName, gap.location, localizeAuditCheckpointText(gap.reason)].filter(Boolean).join(' · ') }}
      </li>
    </ul>
    <p v-if="detail">存疑按核对明细统计，多项依据可合并为一张卡。未完成的跨章复核不计入存疑。</p>
    <p v-if="reasons.length">未核验内容不计为通过，请对照原件核实，或在补齐条件后从头重审。</p>
  </details>
</template>

<style scoped>
.audit-scope { padding: 6px 10px; font-size: 13px; line-height: 1.55; overflow-wrap: anywhere; }
.audit-scope.incomplete { color: #804900; background: #fff7e2; border-radius: 6px; }
summary { cursor: pointer; font-weight: 600; }
summary span { margin-inline-start: 8px; font-weight: 400; }
.relation-summary { display: block; margin: 2px 0 0; }
p, ul { margin: 4px 0; }
ul { padding-left: 20px; }
</style>
