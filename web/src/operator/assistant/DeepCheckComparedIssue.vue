<script setup lang="ts">
import { computed } from 'vue'
import type { Guide } from './fields'
import { deepCheckEvidenceLocation, type DeepCheckEvidence, type DeepCheckIssue } from './platformDeepChecks'
const props = defineProps<{ issue: DeepCheckIssue; guides: Guide[]; label?: string }>()
const guideIndex = computed(() => new Map(props.guides.map(guide => [guide.fieldId, guide])))
function evidenceLocations(items: DeepCheckEvidence[]) {
  return items.map(item => ({ location: deepCheckEvidenceLocation(item), quote: item.quote || item.highlightSnippet || '', kind: item.kind || item.anchorRole || '' }))
}
function location(issue: DeepCheckIssue) {
  const guide = issue.field ? guideIndex.value.get(issue.field) : undefined, parts: string[] = []
  if (issue.field) parts.push(guide?.section || '字段 ' + issue.field)
  if (issue.subject) parts.push('对象/主题：' + issue.subject)
  if (issue.place) parts.push('位置：' + issue.place)
  const evidence = evidenceLocations(issue.evidence).map(item => item.location).filter(Boolean)
  if (evidence.length) parts.push('材料/证据：' + Array.from(new Set(evidence)).join('；'))
  if (parts.length) return parts.join(' · ')
  if (issue.ruleId || issue.code) return '规则 ' + [issue.ruleId, issue.code].filter(Boolean).join(' / ') + '（平台未提供可定位字段或材料位置）'
  return '平台未提供可定位字段或材料位置，请按问题说明人工核对。'
}
const evidence = computed(() => evidenceLocations(props.issue.evidence))
</script>

<template>
  <details class="compared-issue">
    <summary><strong>{{ label ? label + '：' : '' }}{{ issue.message }}</strong></summary>
    <div class="compared-body">
      <p class="small">问题编号 {{ issue.issueId || '（缺失或空）' }} · 类型 {{ issue.kind || '未标注' }} · 状态 {{ issue.status || '未标注' }} · 来源 {{ issue.source || '未提供' }}</p>
      <p class="small">规则 {{ issue.ruleId || '未提供' }} · 代码 {{ issue.code || '未提供' }} · 关联对象／位置：{{ issue.subject || '未标注' }}{{ issue.place ? ' · ' + issue.place : '' }}</p>
      <p class="small"><strong>定位：</strong>{{ location(issue) }}</p>
      <dl v-if="issue.expected || issue.actual || issue.wrong || issue.correct">
        <template v-if="issue.expected"><dt>期望／依据</dt><dd>{{ issue.expected }}</dd></template>
        <template v-if="issue.actual"><dt>实际内容</dt><dd>{{ issue.actual }}</dd></template>
        <template v-if="issue.wrong"><dt>问题所在／原因</dt><dd>{{ issue.wrong }}</dd></template>
        <template v-if="issue.correct"><dt>建议／纠正提示（原归档）</dt><dd>{{ issue.correct }}</dd></template>
      </dl>
      <div v-if="evidence.length" class="evidence"><strong>原件原句／所需材料与证据位置（{{ evidence.length }} 项）</strong>
        <ul><li v-for="(ev, index) in evidence" :key="index"><span>{{ ev.location || '平台未提供材料位置' }}</span><q v-if="ev.quote">{{ ev.quote }}</q><small v-if="ev.kind"> · {{ ev.kind }}</small></li></ul>
      </div>
      <p v-else class="small">原归档该项未附证据条目；不代表无需核对。</p>
      <p class="small">原因/建议均为历史归档原文，仅只读展示，不表示已核实、已修正或应自动改值。</p>
    </div>
  </details>
</template>

<style scoped>
.compared-issue { border: 1px solid var(--line); border-radius: 7px; padding: 7px 9px; background: #fff; min-width: 0; }
.compared-issue summary { cursor: pointer; overflow-wrap: anywhere; }
.compared-body { display: grid; gap: 5px; margin-top: 6px; min-width: 0; }
.compared-body p, .compared-body dl { margin: 0; }
.small { font-size: 12px; color: var(--muted); line-height: 1.65; }
dl { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 3px 8px; font-size: 12px; } dt { color: var(--muted); font-weight: 500; } dd { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
.evidence { padding: 8px; border-radius: 6px; background: var(--paper); font-size: 12px; } .evidence ul { margin: 5px 0 0; padding-left: 18px; } .evidence li { margin: 4px 0; overflow-wrap: anywhere; } .evidence q { display: block; margin-top: 2px; white-space: pre-wrap; }
</style>
