<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { api, errorText, isAbort } from '../lib/api'
import { filingIssuesPath } from '../lib/useFilingAuditIssues'
import { filingBenchmarkSample } from '../lib/domain'
import type { Attachment, FilingAuditIssue, FilingIssueDecision,
  FilingReviewItem, FilingRuleEvidence } from '../lib/domain'
import FilingIssueCard from './FilingIssueCard.vue'
import FilingReviewCitation from './FilingReviewCitation.vue'
import V2RouteDialog from './V2RouteDialog.vue'

const props = defineProps<{
  path: string
  jobId: string
  attachments: Attachment[]
  rules: FilingReviewItem[]
  issues: FilingAuditIssue[]
  materialRevision: number
  disabled: boolean
  issueFailure: string
  remarks: Record<string, string>
  review: (issue: FilingAuditIssue, decision: FilingIssueDecision, remark: string,
    markAsBenchmarkSample?: boolean) => Promise<void>
  reload: () => Promise<void>
}>()
const emit = defineEmits<{
  evidence: [evidence: FilingRuleEvidence]
  remark: [id: string, value: string]
  close: []
}>()
const { path, jobId, materialRevision } = props
const empty = { ruleId: '', attachmentId: '', location: '', subject: '', field: '', message: '' }
const draft = ref({ ...empty })
const sample = ref(false)
const samples = ref<Record<string, boolean>>({})
const failure = ref('')
const notice = ref('')
const saving = ref(false)
const request = new AbortController()
const titles = computed(() => new Map(props.rules.map(rule => [rule.ruleId, rule.title])))
const groups = computed(() => [
  { title: '人工补录记录', items: props.issues.filter(item => item.source === 'human'), open: true },
  { title: '逐条问题复核', items: props.issues.filter(item => item.source !== 'human'), open: false },
].filter(group => group.items.length))
const stale = computed(() => props.path !== path || props.jobId !== jobId ||
  props.materialRevision !== materialRevision)
const busy = computed(() => saving.value || stale.value || props.disabled)
const draftCount = computed(() => Number(sample.value || Object.values(draft.value).some(Boolean)) +
  Object.entries(samples.value).filter(([id, checked]) => checked && !props.remarks[id]?.trim()).length)
defineExpose({ saving, draftCount })

/**
 * 用途 保存带原件和审核项的人工补录，刷新工作台共用的问题列表。
 * 参数 无。
 * 返回值 保存结束时完成，失败时保留草稿和漏报标记。
 */
async function add() {
  if (busy.value) return
  saving.value = true
  failure.value = notice.value = ''
  try {
    const endpoint = filingIssuesPath(path, jobId)
    await api<FilingAuditIssue>(endpoint, {
      method: 'POST', signal: request.signal,
      body: { ...draft.value, materialRevision, ...filingBenchmarkSample(sample.value, 'confirmed', 'manual_issue') },
    })
    if (request.signal.aborted || stale.value) return
    notice.value = sample.value ? '已补录缺陷并标记为漏报样本。' : '已补录缺陷。'
    sample.value = false
    draft.value = { ...empty }
    await props.reload()
  } catch (error) {
    if (!isAbort(error)) failure.value = errorText(error)
  } finally {
    saving.value = false
  }
}

onBeforeUnmount(() => request.abort())
</script>

<template>
  <V2RouteDialog label="补录缺陷与逐条问题复核" :width="650" @close="emit('close')">
    <h2>补录缺陷</h2>
    <p class="muted">请填写预审遗漏的问题及其原件位置。勾选后会将这条缺陷标记为漏报样本。</p>
    <form @submit.prevent="add">
      <fieldset class="issue-form" :disabled="busy">
        <label>审核项 <select v-model="draft.ruleId" required>
          <option value="" disabled>选择审核项</option>
          <option v-for="rule in rules" :key="rule.ruleId" :value="rule.ruleId">{{ rule.title }}</option>
        </select></label>
        <label>原件 <select v-model="draft.attachmentId" required>
          <option value="" disabled>选择原件</option>
          <option v-for="file in attachments" :key="file.id" :value="file.id">{{ file.fileName }}</option>
        </select></label>
        <label>原件位置 <input v-model.trim="draft.location" maxlength="300" required /></label>
        <label>备案对象 <input v-model.trim="draft.subject" maxlength="240" /></label>
        <label>问题字段 <input v-model.trim="draft.field" maxlength="100" /></label>
        <label>问题说明 <textarea v-model.trim="draft.message" rows="2" maxlength="2000" required /></label>
        <label class="issue-sample"><input v-model="sample" type="checkbox" />
          标记为评测样本（AI 漏报）
        </label>
        <button class="button primary small" type="submit" :disabled="busy">保存缺陷</button>
      </fieldset>
    </form>
    <p v-if="failure || issueFailure" class="form-message error-message" role="alert">
      {{ failure || issueFailure }}
    </p>
    <p v-if="stale" class="form-message warning-message" role="alert">批次或材料已更新，请核对后重新打开。</p>
    <p v-if="notice" class="form-message" role="status">{{ notice }}</p>
    <details v-for="group in groups" :key="group.title" :open="group.open">
      <summary>{{ group.title }} · {{ group.items.length }} 项</summary>
      <ol class="issue-list">
        <li v-for="item in group.items" :key="item.issueId">
          <strong>{{ titles.get(item.ruleId ?? '') }}</strong>
          <FilingIssueCard :issue="item" :disabled="busy" :review="review"
            :remark="remarks[item.issueId]" v-model:sample="samples[item.issueId]"
            @update:remark="emit('remark', item.issueId, $event)">
            <template #evidence>
              <FilingReviewCitation v-for="(evidence, index) in item.evidence" :key="index"
                :evidence="evidence" :accessible="attachments.some(file => file.id === evidence.attachmentId)"
                @select="emit('evidence', $event)" />
            </template>
          </FilingIssueCard>
        </li>
      </ol>
    </details>
  </V2RouteDialog>
</template>

<style scoped>
h2 { margin: 0; }
.issue-form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .7rem;
  align-items: center; margin: .75rem 0; padding: 0; border: 0; min-width: 0; }
.issue-form label { display: grid; gap: .25rem; }
.issue-form label:has(textarea) { grid-column: 1 / -1; }
.issue-form :is(input, textarea, select) { min-width: 0; }
.issue-form .issue-sample { display: flex; align-items: center; gap: .35rem; }
details { padding: .65rem 0; border-top: 1px solid var(--line); }
summary { color: #315b86; font-weight: 600; cursor: pointer; }
.issue-list { margin: .75rem 0; padding-left: 1.5rem; display: grid; gap: .75rem; }
.issue-list li { min-width: 0; overflow-wrap: anywhere; }
@media (max-width: 540px) { .issue-form { grid-template-columns: minmax(0, 1fr); } }
</style>
