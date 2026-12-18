<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue'
import { ArrowRight, Download, ListChecks } from '@lucide/vue'
import type { NumberedPage } from './batch'
import V2RouteDialog from '../../components/V2RouteDialog.vue'
import { issueLabels, optionValues, pendingIssues, type Guide, type PreflightIssue } from './fields'
import {
  PlatformCheckController, checkActionAvailability, skipItemsFromReport,
  type PlatformCheckState, type PlatformCheckTarget, type TaskExportResult,
} from './platformChecks'

const props = defineProps<{ guides: Map<string, Guide>; pages: NumberedPage[]; prepare: () => Promise<PlatformCheckTarget> }>()
const emit = defineEmits<{
  close: []
  locate: [id: string, issue: PreflightIssue]
  archived: [result: TaskExportResult]
  refreshResource: []
}>()
const state = ref<PlatformCheckState>({ phase: 'idle', error: '', busy: false, canExport: false })
const controller = new PlatformCheckController({
  prepare: () => props.prepare(),
  guides: () => props.guides,
  onState: next => { state.value = next },
})
const first = props.pages[0]!
const extra = props.pages.slice(1).map(page => page.pending)
/** 官方规则问题与已有本机 AI 待核仅并列展示；可跳过项只从已校验的官方报告生成。 */
const official = computed(() => state.value.report?.report.issues ?? [])
const localPending = computed(() => pendingIssues(first.pending, props.guides, extra))
const issues = computed(() => [...localPending.value, ...official.value])
const skipItems = computed(() => state.value.report ? skipItemsFromReport(state.value.report.report) : [])
const failure = computed(() => state.value.phase === 'error' || state.value.phase === 'blocked')
const busy = computed(() => state.value.busy)
const filter = ref('')
const categories = computed(() => Object.entries(issueLabels).map(([code, label]) => ({
  code, label, count: issues.value.filter(i => i.code === code).length,
})).filter(item => item.count))
const visible = computed(() => issues.value.filter(i => !filter.value || i.code === filter.value))
const archive = computed(() => state.value.archive)
const archiveRevision = computed(() => archive.value?.revision ?? state.value.report?.revision ?? null)
const actions = computed(() => checkActionAvailability(state.value, issues.value.length > 0))

function review() {
  if (!busy.value) void controller.runPreflight()
}

/** 只有控制器确认保存版本未变、ZIP 校验通过并取得归档响应头后才触发浏览器下载。 */
async function exportNow() {
  if (busy.value || !state.value.canExport) return
  const result = await controller.exportDraft()
  if (!result) return
  const url = URL.createObjectURL(result.blob)
  try {
    const link = document.createElement('a')
    link.href = url
    link.download = '等保备案与定级报告标准材料包' + (archiveRevision.value ? '-第' + archiveRevision.value + '版' : '') + '.zip'
    link.click()
    emit('archived', result)
  } finally {
    setTimeout(() => URL.revokeObjectURL(url), 30000)
  }
}

function requestClose() {
  if (!busy.value) emit('close')
}

/** 仅在本机并列展示涉及冲突的填写值，将印刷编号还原成选项名称。 */
function display(id: string, issue: PreflightIssue) {
  const rule = props.guides.get(id)?.validatorRule
  const page = id.startsWith('form_t6_') ? props.pages[issue.sheetIndex ?? 0]! : first
  const value = page.values[id]?.trim() ?? ''
  return (rule?.options ? optionValues(rule, value).join('；') : value) || '未填写'
}

onMounted(() => { void controller.runPreflight() })
onScopeDispose(() => controller.dispose())
</script>

<template>
  <V2RouteDialog label="导出前预检" :width="730" @close="requestClose">
    <div class="preflight" :aria-busy="busy">
      <h2><ListChecks :size="21" />导出前预检</h2>
      <div aria-live="polite">
        <p v-if="state.phase === 'preparing'">正在保存当前修改到平台并确认修订…</p>
        <p v-else-if="state.phase === 'preflighting'">正在核验平台已保存版本的当前对象…</p>
        <p v-else-if="state.phase === 'exporting'">正在生成并归档 ZIP 材料包，核对保存版本与归档响应…</p>
        <p v-else-if="failure" class="error-message" role="alert">
          {{ state.report ? '导出未完成。' : '预检未完成。' }}{{ state.error }}
          {{ state.report ? '' : '本次没有通过结论；可重试或按下方说明尝试导出草稿。' }}
        </p>
        <button v-if="failure && state.error.includes('填报资源版本已变化') && !busy" type="button" class="button neutral small" @click="emit('refreshResource')">刷新任务资源版本</button>
        <p v-else-if="state.report" class="success-summary">
          已检查平台<strong>第 {{ state.report.revision }} 版</strong>的当前对象，共 {{ state.report.report.checkedCount }} 项，
          <strong v-if="official.length">发现 {{ official.length }} 处规则问题</strong><strong v-else>未发现已执行规则的问题</strong>。
          <template v-if="localPending.length">另有 {{ localPending.length }} 项本机 AI 待核提示，不计入本次平台预检结论。</template>
          {{ official.length || localPending.length ? '点击问题或关联栏位返回填写。' : '请另行核实事实、附件及签章。' }}
        </p>
        <p v-else>尚未取得平台规则预检结果。本机已有待核提示不等于平台预检结果。</p>
      </div>
      <p v-if="state.report" class="archive-line">
        平台归档预检编号 <code>{{ state.report.checkId }}</code> · 第 {{ state.report.revision }} 版 · 对象序号 {{ state.report.objectIndex }}。
      </p>
      <div v-if="archive" class="archive-box" :class="{ incomplete: !archive.complete }" role="status">
        <template v-if="archive.checkId">
          <strong>{{ archive.complete ? '平台已归档本次导出' : '下载已发起，但归档响应信息不完整' }}</strong>
          <p>导出归档编号：<code>{{ archive.checkId }}</code><template v-if="archive.revision !== null"> · 第 {{ archive.revision }} 版</template><template v-if="archive.objectIndex !== null"> · 对象序号 {{ archive.objectIndex }}</template></p>
          <p v-if="archive.resultDigest" class="digest">结果摘要（SHA-256）：<code :title="archive.resultDigest">{{ archive.resultDigest }}</code></p>
          <p v-if="archive.warnings.length" class="warning">{{ archive.warnings.join('；') }}。不能视为完整归档回执。</p>
        </template>
        <template v-else>
          <strong>下载已发起，但平台未返回归档编号</strong>
          <p class="warning">{{ archive.warnings.join('；') }}。无法确认本次导出已在平台归档，不显示为归档成功。</p>
        </template>
      </div>
      <template v-if="issues.length">
        <div class="filters" role="group" aria-label="问题类型">
          <button type="button" :aria-pressed="!filter" :disabled="busy" @click="filter = ''">全部 {{ issues.length }}</button>
          <button v-for="item in categories" :key="item.code" type="button" :disabled="busy"
            :aria-pressed="filter === item.code" @click="filter = item.code">
            {{ item.label }} {{ item.count }}
          </button>
        </div>
        <ol :key="filter" aria-label="预检问题">
          <li v-for="(issue, index) in visible" :key="issue.code + '-' + issue.fieldId + '-' + index">
            <button type="button" class="problem" :disabled="busy" @click="emit('locate', issue.fieldId, issue)">
              <span class="tag">{{ issueLabels[issue.code] }}</span>
              <span>
                <strong>
                  <template v-if="pages.length > 1 && (issue.fieldId.startsWith('form_t6_') ||
                    issue.relatedFieldIds?.some(id => id.startsWith('form_t6_')))">
                    第 {{ pages[issue.sheetIndex ?? 0]?.values.form_t6_index }} 张 ·
                  </template>
                  {{ guides.get(issue.fieldId)?.section }}
                </strong>
                <span>{{ issue.message }}</span>
                <b v-if="issue.relatedFieldIds?.length">{{ display(issue.fieldId, issue) }}</b>
              </span>
              <ArrowRight :size="16" />
            </button>
            <div v-if="issue.relatedFieldIds?.length" class="peers">
              <button v-for="id in issue.relatedFieldIds" :key="id" type="button" :disabled="busy"
                @click="emit('locate', id, issue)">
                {{ guides.get(id)?.section }} · {{ display(id, issue) }}
              </button>
            </div>
          </li>
        </ol>
      </template>
      <p v-if="!state.report && localPending.length" class="warning">
        以上仅为本页已有的核对提示，不是本次平台规则预检结论，不能据此判断通过。
      </p>
      <p v-if="skipItems.length" class="warning">
        有 {{ skipItems.length }} 处已归档的无效选框将在本次平台导出的副本中跳过，不修改草稿原值。
      </p>
      <footer>
        <small>规则预检与导出使用平台已保存版本，不调用模型；本机 AI 待核与平台规则问题分开标注。</small>
        <button v-if="actions.retryVisible" type="button" class="button neutral" :disabled="actions.retryDisabled" @click="review">
          {{ actions.retryLabel }}
        </button>
        <button type="button" class="button neutral" :disabled="actions.closeDisabled" @click="requestClose">返回填写</button>
        <button v-if="actions.exportVisible" type="button" class="button primary" :disabled="actions.exportDisabled" @click="exportNow">
          <Download :size="15" />{{ actions.exportLabel }}
        </button>
      </footer>
    </div>
  </V2RouteDialog>
</template>

<style scoped>
.preflight { display: grid; gap: 13px; padding: 4px; min-width: 0; }
h2, p, ol { margin: 0; }
h2, footer, .filters, .peers { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
h2 { font-size: 18px; color: var(--primary); }
p, button { font-size: 13px; line-height: 1.6; }
ol { list-style: none; padding: 0; overflow: auto; max-height: min(44dvh, 440px); }
li + li { border-top: 1px solid var(--line); }
button { cursor: pointer; }
.filters button, .peers button {
  padding: 5px 10px; border: 1px solid var(--line); border-radius: 6px;
  background: var(--paper); color: var(--primary);
}
.filters [aria-pressed="true"] { color: white; background: var(--primary); }
.problem {
  display: grid; grid-template-columns: auto minmax(0, 1fr) auto; gap: 10px;
  width: 100%; text-align: left; align-items: start; padding: 12px 6px;
  color: var(--text); border: 0; background: transparent; border-radius: 6px;
}
.problem:hover, .peers button:hover { background: var(--c-primary-50); }
.problem strong, b { display: block; }
.problem strong { margin-bottom: 3px; }
.tag { color: #8a450a; background: #fff2df; padding: 1px 7px; border-radius: 5px; font-size: 12px; }
.peers { padding: 0 6px 10px; }
b, .peers button { max-width: 100%; overflow-wrap: anywhere; text-align: left; font-size: 12px; }
b { color: var(--primary); margin-top: 4px; }
footer { justify-content: end; border-top: 1px solid var(--line); padding-top: 12px; }
small { margin-right: auto; color: var(--muted); }
.warning { color: #91520b; }
.success-summary { color: var(--text); }
.error-message { color: #942f1e; }
.archive-line { color: var(--muted); font-size: 12px; }
code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; overflow-wrap: anywhere; }
.archive-box { display: grid; gap: 4px; padding: 10px 12px; border-radius: 8px; border: 1px solid #8ab99c; background: #edf8f1; color: #155736; font-size: 12px; }
.archive-box.incomplete { border-color: #d7a24c; background: #fff7e8; color: #6d3e05; }
.archive-box .digest code { display: inline-block; max-width: 100%; word-break: break-all; }
@media (max-width: 580px) {
  .preflight { clear: both; padding: 0; gap: 9px; }
  ol { max-height: 36dvh; }
  .filters { gap: 4px; }
  .filters button { font-size: 12px; padding: 4px 6px; }
  small { width: 100%; }
}
</style>
