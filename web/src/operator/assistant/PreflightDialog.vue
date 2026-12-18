<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue'
import { ArrowRight, Download, ListChecks } from '@lucide/vue'
import { packet, type NumberedPage, type SkippedOption } from './batch'
import V2RouteDialog from '../../components/V2RouteDialog.vue'
import {
  assistantRequest, checkedReport, issueLabels, optionValues, pendingIssues,
  type Guide, type PreflightIssue, type PreflightReport,
} from './fields'

const props = defineProps<{ guides: Map<string, Guide>; pages: NumberedPage[] }>()
const emit = defineEmits<{
  close: []
  locate: [id: string, issue: PreflightIssue]
  download: [skip: SkippedOption[], draft: boolean]
}>()
const report = ref<PreflightReport>()
const failure = ref('')
const filter = ref('')
const controller = new AbortController()
const first = props.pages[0]!
const extra = props.pages.slice(1).map(page => page.pending)
const issues = computed(() => report.value?.issues ??
  (failure.value ? pendingIssues(first.pending, props.guides, extra) : []))
const skip = computed(() => issues.value.filter(i => i.code === 'invalid_option'))
const categories = computed(() => Object.entries(issueLabels).map(([code, label]) => ({
  code, label, count: issues.value.filter(i => i.code === code).length,
})).filter(item => item.count))
const visible = computed(() => issues.value.filter(i => !filter.value || i.code === filter.value))

/**
 * 用途 打开面板时只发送一次全量检查，失败时明确提示尚未检查。
 * 参数 无。
 * 返回值 检查任务，关闭后取消，不保存预检数据。
 */
async function review() {
  failure.value = ''
  try {
    const result = await assistantRequest('preflight', packet(props.pages), controller.signal)
    if (!controller.signal.aborted) report.value = checkedReport(result, props.guides, first.pending, extra)
  } catch (error) {
    if (!controller.signal.aborted) failure.value = error instanceof Error &&
      !(error instanceof TypeError || error instanceof SyntaxError) ? error.message : '预检服务暂时不可用'
  }
}

/**
 * 用途 仅在本机并列展示涉及冲突的填写值，将印刷编号还原成选项名称。
 * 参数 id 为当前问题或关联项的标识，issue 指明所在表六。
 * 返回值 对照文字，空值显示未填写。
 */
function display(id: string, issue: PreflightIssue) {
  const rule = props.guides.get(id)?.validatorRule
  const page = id.startsWith('form_t6_') ? props.pages[issue.sheetIndex ?? 0]! : first
  const value = page.values[id]?.trim() ?? ''
  return (rule?.options ? optionValues(rule, value).join('；') : value) || '未填写'
}

onMounted(review)
onScopeDispose(() => controller.abort())
</script>

<template>
  <V2RouteDialog label="导出前预检" :width="730" @close="emit('close')">
    <div class="preflight">
      <h2><ListChecks :size="21" />导出前预检</h2>
      <div aria-live="polite">
        <p v-if="failure" class="error-message">预检未完成。{{ failure }}。可重试或仅导出草稿。</p>
        <p v-else-if="!report">正在核对备案表和定级报告…</p>
        <p v-else>
          已检查两份材料共 {{ report.checkedCount }} 项，
          <strong>{{ issues.length ? '有 ' + issues.length + ' 处需要核对' : '未发现规则问题' }}</strong>。
          {{ issues.length ? '点击问题或关联栏位返回填写。' : '请另行核实事实、附件及签章。' }}
        </p>
      </div>
      <template v-if="issues.length">
        <div class="filters" role="group" aria-label="问题类型">
          <button type="button" :aria-pressed="!filter" @click="filter = ''">全部 {{ issues.length }}</button>
          <button v-for="item in categories" :key="item.code" type="button"
            :aria-pressed="filter === item.code" @click="filter = item.code">
            {{ item.label }} {{ item.count }}
          </button>
        </div>
        <ol :key="filter" aria-label="预检问题">
          <li v-for="(issue, index) in visible" :key="index">
            <button type="button" class="problem" @click="emit('locate', issue.fieldId, issue)">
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
              <button v-for="id in issue.relatedFieldIds" :key="id" type="button"
                @click="emit('locate', id, issue)">
                {{ guides.get(id)?.section }} · {{ display(id, issue) }}
              </button>
            </div>
          </li>
        </ol>
      </template>
      <p v-if="skip.length" class="warning">
        有 {{ skip.length }} 处选框无法映射，草稿 Word 将留空这些选框，本机原值保留。
      </p>
      <footer>
        <small>本次不调用模型。AI 待核对项来自本机已有检查。</small>
        <button v-if="failure" type="button" class="button neutral" @click="review">重新预检</button>
        <button v-else type="button" class="button neutral" @click="emit('close')">返回填写</button>
        <button v-if="report || failure" type="button" class="button primary"
          @click="emit('download', skip, !report || issues.length > 0)">
          <Download :size="15" />{{ issues.length || failure ? '仍然导出草稿' : '下载标准 Word 材料包' }}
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
@media (max-width: 580px) {
  .preflight { clear: both; padding: 0; gap: 9px; }
  ol { max-height: 36dvh; }
  .filters { gap: 4px; }
  .filters button { font-size: 12px; padding: 4px 6px; }
  small { width: 100%; }
}
</style>
