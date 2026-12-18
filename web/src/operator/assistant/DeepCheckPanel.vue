<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import type { Guide } from './fields'
import type { PlatformCheckTarget } from './platformChecks'
import {
  PlatformDeepCheckController, deepCheckEvidenceLocation, deepCheckGapLocation, deepCheckIssueField,
  type PlatformDeepCheckState, type TaskDeepCheckRecord,
} from './platformDeepChecks'

const props = defineProps<{
  guides: Guide[]; owner: string; taskId: string; currentRevision: number; selectedObjectIndex: number;
  draftFingerprint: string; prepare: () => Promise<PlatformCheckTarget>;
}>()
const emit = defineEmits<{ busy: [busy: boolean]; locate: [fieldId: string] }>()
const state = ref<PlatformDeepCheckState>({ phase: 'idle', busy: false, error: '' })
const controller = new PlatformDeepCheckController({
  prepare: () => props.prepare(),
  onState: next => { state.value = next },
})
const lastCheckId = ref('')
const guideIndex = computed(() => new Map(props.guides.map(guide => [guide.fieldId, guide])))
const busy = computed(() => state.value.busy)
const result = computed(() => state.value.result)
const failure = computed(() => state.value.phase === 'error' || state.value.phase === 'blocked')
const phaseLabel = computed(() => {
  if (state.value.phase === 'preparing') return '进行中 · 正在通过保存闸门确认平台修订'
  if (state.value.phase === 'running') return '进行中 · 正在执行只读深度自查'
  if (state.value.phase === 'canceled') return '已取消等待'
  if (state.value.phase === 'blocked') return '未启动 · 保存或冲突前置未满足'
  if (state.value.phase === 'error') {
    if (state.value.failureKind === 'timeout') return '技术失败 · 超时'
    if (state.value.failureKind === 'unavailable') return '不可用 · 未取得结果'
    if (state.value.failureKind === 'quota') return '失败 · 达到深度自查记录上限'
    if (state.value.failureKind === 'conflict') return '失败 · 任务版本冲突'
    return '失败 · 未取得可信结果'
  }
  if (result.value?.status === 'complete') return '执行完成 · 覆盖完整'
  if (result.value?.status === 'partial') return '部分完成 · 覆盖不完整'
  return '尚未开始'
})
const oldRevision = computed(() => !!result.value && result.value.revision !== props.currentRevision)
const oldDraft = computed(() => !!result.value && state.value.origin === 'live' && !!state.value.checkedDraftFingerprint &&
  state.value.checkedDraftFingerprint !== props.draftFingerprint)
const objectMismatch = computed(() => !!result.value && result.value.objectIndex !== props.selectedObjectIndex)

/** 仅记住当前 owner/task 的最近归档编号，便于打开面板 GET 重读；不复制结果、原文或证据。 */
function archiveKey() { return props.owner && props.taskId ? props.owner + '.deep-check-last.' + props.taskId : '' }
function readLastId() {
  try { return archiveKey() ? localStorage.getItem(archiveKey()) || '' : '' } catch { return '' }
}
function rememberId(checkId: string) {
  lastCheckId.value = checkId
  try { if (archiveKey()) localStorage.setItem(archiveKey(), checkId) } catch { /* 编号仅便于重读，平台归档仍是权威。 */ }
}
function startCheck() {
  if (!props.taskId || busy.value) return
  void controller.runCheck(props.draftFingerprint)
}
function cancelCheck() { controller.cancel() }
function reloadArchived() {
  if (!props.taskId || !lastCheckId.value || busy.value) return
  void controller.loadArchived(props.taskId, lastCheckId.value)
}
function evidenceLocations(items: { attachmentId?: string; fileName?: string; scopeId?: string; location?: string; quote?: string; kind?: string; highlightSnippet?: string; anchorRole?: string; visualRegionId?: string; wordAnchor?: { paragraph?: number; table?: number; row?: number; column?: number; tableIndex?: number; rawRow?: number; rawCol?: number } }[]) {
  return items.map(item => ({ location: deepCheckEvidenceLocation(item), quote: item.quote || item.highlightSnippet || '', kind: item.kind || item.anchorRole || '' }))
}
function target(issue: TaskDeepCheckRecord['issues'][number]) {
  return result.value ? deepCheckIssueField(issue, guideIndex.value, result.value.objectIndex, props.selectedObjectIndex) : undefined
}
function fallbackLocation(issue: TaskDeepCheckRecord['issues'][number]) {
  const guide = issue.field ? guideIndex.value.get(issue.field) : undefined
  const parts: string[] = []
  if (issue.field) parts.push(guide?.section || '字段 ' + issue.field)
  if (issue.subject) parts.push('对象/主题：' + issue.subject)
  if (issue.place) parts.push('位置：' + issue.place)
  const evidence = evidenceLocations(issue.evidence).map(item => item.location).filter(Boolean)
  if (evidence.length) parts.push('材料/证据：' + Array.from(new Set(evidence)).join('；'))
  if (parts.length) return parts.join(' · ')
  if (issue.ruleId || issue.code) return '规则 ' + [issue.ruleId, issue.code].filter(Boolean).join(' / ') + '（平台未提供可定位字段或材料位置）'
  return '平台未提供可定位字段或材料位置，请按问题说明人工核对。'
}
function go(issue: TaskDeepCheckRecord['issues'][number]) { const field = target(issue); if (field) emit('locate', field.fieldId) }

watch(() => props.taskId, () => {
  controller.attachTask()
  const id = readLastId()
  lastCheckId.value = id
  if (props.taskId && id) void controller.loadArchived(props.taskId, id)
}, { immediate: true })
watch(() => state.value.result?.checkId, id => { if (id) rememberId(id) })
watch(busy, value => emit('busy', value), { immediate: true, flush: 'sync' })
onScopeDispose(() => { controller.dispose(); emit('busy', false) })
</script>

<template>
  <section class="deep-check" :aria-busy="busy">
    <header class="deep-head">
      <div>
        <h3>草稿深度自查（平台只读）</h3>
        <p>仅对<strong>平台已保存任务</strong>当前对象生成的双件草稿执行无模型综合自查，结果同步归档为不可变只读记录。不自动写回草稿、不清除风险或核对标记、不创建正式案件或预审记录、不自动提交。</p>
        <p class="legacy-note">本工具与「导出前规则预检」及「跨材料 AI 自查」分开：规则预检只运行正式规则；跨材料 AI 自查需要在原工具中另行同意发送；这里的草稿深度自查默认不启用文字质量或图像模型授权，可能因此存在覆盖限制。</p>
      </div>
    </header>
    <p v-if="!taskId" class="error-message" role="alert">当前没有已保存的平台任务，不能启动平台深度自查。本机草稿请先继续人工核对或使用规则预检；不会回退成模型自查。</p>
    <section class="deep-controls" aria-label="启动平台深度自查">
      <button type="button" class="button primary" :disabled="busy || !taskId" @click="startCheck">
        {{ busy ? '正在深度自查，请稍候…' : '开始草稿深度自查' }}
      </button>
      <button v-if="busy" type="button" class="button neutral" @click="cancelCheck">取消等待本次自查</button>
      <button v-if="taskId && lastCheckId && !busy && result?.checkId !== lastCheckId" type="button" class="button neutral" @click="reloadArchived">重新读取最近存档</button>
      <p>启动前会经现有保存闸门确认当前修改已保存到平台、无冲突且任务资源版本一致；有冲突、保存失败或版本变化时不会发出深度自查请求，也不会修改当前页面或草稿。</p>
      <p v-if="lastCheckId" class="digest-line">本机只记最近归档编号 <code>{{ lastCheckId }}</code>，打开时仅通过平台 GET 重读；结果本身不存入 localStorage。</p>
    </section>

    <section class="deep-status" :class="{ failure, canceled: state.phase === 'canceled', running: busy }" role="status" aria-live="polite">
      <strong>{{ phaseLabel }}</strong>
      <p v-if="state.phase === 'idle'">尚未执行本次深度自查。零问题或未执行都不代表通过、审批通过、风险已清除或问题已修正。</p>
      <p v-else-if="state.phase === 'preparing' && busy">正在保存当前修改并核对平台任务修订、对象与资源版本，尚未取得自查结果。</p>
      <p v-else-if="state.phase === 'running'">平台正在同步执行只读深度自查并等待归档。期间可以在本页继续核对，但不会把旧结果显示为本次结果。</p>
      <p v-else-if="failure" role="alert">{{ state.error }} 本次不展示旧检查冒充新结果，也不显示为通过、已修正或风险已清除。</p>
      <p v-else-if="state.phase === 'canceled'">{{ state.error }}</p>
    </section>

    <template v-if="result && state.phase === 'ready'">
      <section v-if="result.status === 'partial'" class="deep-alert partial" role="alert">
        <strong>部分完成 · 覆盖不完整，不能显示为通过</strong>
        <p>本次执行覆盖为 partial。即使问题列表为空，也只能说明本次未发布问题；存在未查范围、未解决事项或质量限制时，不得据此认定草稿已通过、已修正或风险已清除。</p>
      </section>
      <section v-else class="deep-alert complete" role="status">
        <strong>执行完成 · 覆盖完整</strong>
        <p>complete 仅表示本次已执行范围的覆盖状态，不是监管审核通过、批准、已修正或风险已清除。{{ result.issues.length ? '请逐项核对下列问题，它们不会自动改值。' : '本次未发布问题也不等于通过；仍须人工核实事实、附件、签章与实质内容。' }}</p>
      </section>

      <section v-if="oldRevision || oldDraft || state.origin === 'archive' || objectMismatch" class="deep-old" role="status">
        <template v-if="oldRevision"><p><strong>旧版本结果：</strong>仅适用于平台第 {{ result.revision }} 版；当前已保存为第 {{ currentRevision }} 版。不能当作当前版本的结果，请重新自查。</p></template>
        <template v-if="oldDraft"><p><strong>旧稿结果：</strong>检查后当前草稿已有编辑，本结果仅适用于检查时的草稿；不代表修改后的内容，旧问题与负面结论仍保留供核对。</p></template>
        <template v-else-if="state.origin === 'archive'"><p><strong>已存档结果：</strong>这是通过平台 GET 重读的不可变历史结果，仅适用于平台第 {{ result.revision }} 版当时的草稿，不代表当前草稿或当前修订。</p></template>
        <template v-if="objectMismatch"><p><strong>对象不同：</strong>本结果仅针对对象序号 {{ result.objectIndex }}，当前工作台正在编辑对象序号 {{ selectedObjectIndex }}。只读保留展示，不把对象 {{ result.objectIndex }} 的问题定位到当前对象。</p></template>
      </section>

      <section class="deep-meta" aria-label="深度自查归档信息">
        <h4>归档绑定信息</h4>
        <p>检查编号 <code>{{ result.checkId }}</code> · 平台第 {{ result.revision }} 版 · 对象序号 {{ result.objectIndex }} · 创建时间 {{ result.createdAt }}</p>
        <p>资源版本 {{ result.resourceVersion }} · 执行状态 {{ result.status }} · 覆盖状态 {{ result.coverage.status }} · kind {{ result.kind }}</p>
        <p class="digest-line">输入摘要 <code :title="result.inputDigest">{{ result.inputDigest }}</code> · 结果摘要 <code :title="result.resultDigest">{{ result.resultDigest }}</code></p>
      </section>

      <section class="deep-coverage" aria-labelledby="deep-coverage-title">
        <h4 id="deep-coverage-title">核验覆盖范围（不是通过率）</h4>
        <div class="coverage-grid">
          <article><h5>已查范围</h5><p>已执行综合核验明细 <strong>{{ result.coverage.reviewed }}</strong> 项，其中尚未解决 <strong>{{ result.coverage.unresolved }}</strong> 项。</p>
            <p v-if="result.coverage.unresolved > 0" class="warning">仍有未解决事项；未解决不等于已修正，也不得据此宣告通过。</p>
            <p v-else>已查数量仅描述执行范围，不等于质量已获批准或全部通过。</p></article>
          <article><h5>未查／覆盖缺口 · {{ result.coverage.gaps.length }} 项</h5>
            <p v-if="!result.coverage.gaps.length">平台未列出覆盖缺口。仍需结合质量限制及执行状态判断，不能只看问题数。</p>
            <ul v-else><li v-for="(item, index) in result.coverage.gaps" :key="index"><strong>{{ item.kind || '未分类缺口' }}</strong>：{{ item.reason || '平台未说明原因' }}
              <small v-if="deepCheckGapLocation(item)"> · {{ deepCheckGapLocation(item) }}</small></li></ul></article>
          <article><h5>质量限制 · {{ result.coverage.limitations.length }} 项</h5>
            <p v-if="!result.coverage.limitations.length">平台未列出额外质量限制。</p>
            <ul v-else><li v-for="(item, index) in result.coverage.limitations" :key="index">{{ item }}</li></ul></article>
        </div>
        <p v-if="result.coverage.materialNotice" class="material-notice">材料提示：{{ result.coverage.materialNotice }}</p>
      </section>

      <section class="deep-conclusions" aria-labelledby="deep-conclusions-title">
        <h4 id="deep-conclusions-title">最终公开结论 · {{ result.conclusions.length }} 项</h4>
        <p v-if="!result.conclusions.length">本次归档没有发布综合结论。没有结论或零问题均不等于通过。</p>
        <article v-for="item in result.conclusions" :key="item.id">
          <header><strong>{{ item.title }}</strong><span v-if="item.domainLabel || item.domain" class="tag">{{ item.domainLabel || item.domain }}</span></header>
          <p class="conclusion-text">{{ item.conclusion }}</p>
          <p v-if="item.reason">原因／依据：{{ item.reason }}</p>
          <p v-if="item.change">建议改动：{{ item.change }}</p>
          <p v-if="item.ruleIds?.length || item.sources?.length" class="small">规则：{{ item.ruleIds?.join('、') || '未标注' }} · 来源：{{ item.sources?.join('、') || '未标注' }}</p>
          <div v-if="item.evidence.length" class="evidence"><strong>相关材料与证据</strong><ul><li v-for="(ev, index) in evidenceLocations(item.evidence)" :key="index"><span>{{ ev.location || '平台未提供材料位置' }}</span><q v-if="ev.quote">{{ ev.quote }}</q></li></ul></div>
        </article>
      </section>

      <section class="deep-issues" aria-labelledby="deep-issues-title">
        <h4 id="deep-issues-title">已发布问题 · {{ result.issues.length }} 项 <small>（只读，不会自动修改草稿或清除风险）</small></h4>
        <p v-if="!result.issues.length" class="zero-note">本次归档未发布问题。此结果不等于通过、已修正或风险已清除{{ result.status === 'partial' ? '，且本次覆盖不完整。' : '，仍须人工核对实质内容。' }}</p>
        <article v-for="(issue, index) in result.issues" :key="issue.issueId || index" class="deep-issue" :class="'kind-' + (issue.kind || 'unspecified')">
          <header class="issue-head">
            <strong>{{ index + 1 }}. {{ issue.message }}</strong>
            <span class="tag">类型 {{ issue.kind || '未标注' }}</span><span class="tag">状态 {{ issue.status || '未标注' }}</span>
          </header>
          <p class="small">规则 {{ issue.ruleId || '未提供' }} · 代码 {{ issue.code || '未提供' }} · 来源 {{ issue.source || '未提供' }} · 问题编号 {{ issue.issueId }}</p>
          <p v-if="issue.subject || issue.place">关联对象／位置：{{ issue.subject || '未标注' }}{{ issue.place ? ' · ' + issue.place : '' }}</p>
          <div v-if="issue.field || issue.subject || issue.place || issue.evidence.length" class="issue-target">
            <button v-if="target(issue)" type="button" class="button neutral small" :disabled="busy" @click="go(issue)">定位任务字段：{{ target(issue)?.section }} →</button>
            <span v-else class="chapter-locate">章节／材料定位：{{ fallbackLocation(issue) }}</span>
          </div>
          <dl v-if="issue.expected || issue.actual || issue.wrong || issue.correct" class="issue-details">
            <template v-if="issue.expected"><dt>期望／依据</dt><dd>{{ issue.expected }}</dd></template>
            <template v-if="issue.actual"><dt>实际内容</dt><dd>{{ issue.actual }}</dd></template>
            <template v-if="issue.wrong"><dt>问题所在</dt><dd>{{ issue.wrong }}</dd></template>
            <template v-if="issue.correct"><dt>建议／纠正提示</dt><dd>{{ issue.correct }}</dd></template>
          </dl>
          <div v-if="issue.evidence.length" class="evidence"><strong>原件原句／所需材料与证据位置</strong>
            <ul><li v-for="(ev, evidenceIndex) in evidenceLocations(issue.evidence)" :key="evidenceIndex"><span>{{ ev.location || '平台未提供材料位置' }}</span><q v-if="ev.quote">{{ ev.quote }}</q></li></ul></div>
        </article>
      </section>
      <footer class="deep-footer">
        <p>以上为平台归档的只读结果。请按问题原文和材料人工核对；需要修改时由你在工作台决定并保存草稿。结果不会自动采纳建议、清除既有负面结论、自动清除风险、创建正式案件、预审记录或自动提交。</p>
        <button type="button" class="button primary" :disabled="busy || !taskId" @click="startCheck">基于当前已保存草稿重新自查</button>
      </footer>
    </template>
  </section>
</template>

<style scoped>
.deep-check { display: grid; gap: 14px; font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
.deep-head h3, .deep-check h4, .deep-check h5 { margin: 0; color: var(--text); }
.deep-head h3 { font-size: 19px; }
.deep-head p { margin: 5px 0 0; color: var(--muted); }
.legacy-note { padding: 8px 11px; border-left: 3px solid #d7a24c; background: #fff8ea; color: #6d3e05 !important; border-radius: 4px; }
.deep-controls, .deep-status, .deep-meta, .deep-coverage, .deep-conclusions, .deep-issues, .deep-alert, .deep-old, .deep-footer { display: grid; gap: 8px; padding: 12px 14px; border: 1px solid var(--line); border-radius: 9px; background: var(--paper); min-width: 0; }
.deep-controls .button { justify-self: start; }
.deep-controls p, .deep-status p, .deep-alert p, .deep-old p, .deep-meta p, .deep-coverage p, .deep-conclusions p, .deep-issues p, .deep-footer p { margin: 0; color: var(--muted); }
.deep-status strong { font-size: 16px; color: var(--primary); }
.deep-status.failure { border-color: #dca08f; background: #fff1ed; } .deep-status.failure strong { color: #8d2c17; }
.deep-status.canceled { border-color: #d7a24c; background: #fff7e8; } .deep-status.running { border-color: var(--primary); background: var(--c-primary-50, #eef5ff); }
.deep-alert.partial { border-color: #d7a24c; background: #fff7e8; color: #6d3e05; } .deep-alert.partial p { color: #6d3e05; }
.deep-alert.complete { border-color: #80b899; background: #edf8f1; color: #155736; } .deep-alert.complete p { color: #155736; }
.deep-old { border-color: #d7a24c; background: #fffaf0; color: #5c3506; } .deep-old p { color: #5c3506; }
.coverage-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
.coverage-grid article, .deep-conclusions article, .deep-issue { padding: 10px 12px; border: 1px solid var(--line); border-radius: 8px; background: #fff; min-width: 0; }
.coverage-grid ul, .evidence ul { margin: 5px 0 0; padding-left: 19px; display: grid; gap: 4px; }
.deep-conclusions, .deep-issues { gap: 10px; }
.deep-conclusions article, .deep-issue { display: grid; gap: 6px; }
.deep-conclusions header, .issue-head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 7px; }
.tag { padding: 1px 7px; border-radius: 5px; font-size: 12px; background: #eaf7ef; color: #155736; }
.kind-coverage_gap .tag, .small, small { color: var(--muted); font-size: 12px; }
.conclusion-text, .deep-issue strong { color: var(--text); }
.deep-issue { border-left: 4px solid #d18a2e; }
.issue-target { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.chapter-locate { padding: 5px 8px; border-radius: 6px; background: var(--paper); color: var(--text); font-size: 13px; }
.issue-details { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 4px 10px; margin: 0; padding: 8px; background: var(--paper); border-radius: 6px; }
.issue-details dt { color: var(--muted); font-size: 12px; } .issue-details dd { margin: 0; white-space: pre-wrap; }
.evidence { font-size: 13px; } .evidence q { display: block; margin-top: 2px; padding-left: 7px; border-left: 2px solid var(--line); color: var(--text); white-space: pre-wrap; }
.warning { color: #7a4708 !important; } .material-notice { padding: 8px; background: #fff8ea; border-radius: 6px; color: #6d3e05 !important; }
.error-message { margin: 0; padding: 9px 11px; border-radius: 7px; background: #fff1ed; color: #8d2c17; }
.zero-note { padding: 8px 10px; background: #fff8ea; border-radius: 6px; color: #6d3e05 !important; }
.deep-footer { background: #fbfcfe; } .deep-footer .button { justify-self: start; }
@media (max-width: 760px) { .coverage-grid { grid-template-columns: 1fr; } .deep-controls .button, .deep-footer .button { white-space: normal; } }
</style>
