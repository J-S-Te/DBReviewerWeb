<script setup lang="ts">
import { BookOpenText, Search } from '@lucide/vue'
import { onMounted, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { ApiError } from '../../lib/api'
import { taskOperationId } from './platformTasks'
import {
  askKnowledge, feedbackKinds, lookupCitation, statusNames, submitKnowledgeFeedback,
  type Citation, type KnowledgeAnswer, type KnowledgeFeedback, type Original,
} from './platformKnowledge'

import type { Recommendation } from './proactive'

const props = defineProps<{ fieldId?: string; section?: string; topic?: Recommendation }>()
const controller = new AbortController()
const pending = ref('')
const question = ref(props.topic?.question ?? '')
const withField = ref(false)
const result = shallowRef<KnowledgeAnswer>()
const original = shallowRef<Original>()
const error = ref('')
const kind = ref<KnowledgeFeedback['kind']>('no_answer')
const detail = ref('')
const selected = ref('')
const receipt = ref('')
const feedbackError = ref('')
let questionOperation = ''
let feedbackOperation = ''

/**
 * 用途 清除和旧提问绑定的回答、原文及反馈定位，保留未提交的说明。
 * 参数 无。
 * 返回值 无。
 */
function resetResult() {
  result.value = undefined
  original.value = undefined
  selected.value = ''
  error.value = ''
}

watch([question, withField], () => {
  resetResult()
  questionOperation = ''
})
watch([detail, kind, selected], () => {
  feedbackOperation = ''
  receipt.value = ''
  feedbackError.value = ''
}, { flush: 'sync' })
onScopeDispose(() => controller.abort())
onMounted(() => {
  if (props.topic) void ask(props.topic)
})

/**
 * 用途 对平台拒绝、回执异常及网络中断给出可操作的局部提示。
 * 参数 reason 为接口或网络错误。
 * 返回值 适合展示在知识面板中的说明。
 */
function failure(reason: unknown) {
  if (reason instanceof ApiError && (reason.status < 500 ||
    reason.code === 'invalid_answer' || reason.code === 'invalid_feedback')) return reason.message
  return '知识服务暂时不可用，请稍后重试。关闭窗口即可继续填报。'
}

/**
 * 用途 仅应用户点击提问，重复点击不并发发送，网络失败重试沿用操作号。
 * 参数 topic 为本次从随填自查点击的条目，手动问答不指定。
 * 返回值 无，答复与异常仅更新面板。
 */
async function ask(topic?: Recommendation) {
  if (pending.value || !question.value.trim()) return
  resetResult()
  pending.value = 'answer'
  questionOperation ||= taskOperationId('knowledge')
  try {
    const field = withField.value ? props.fieldId : undefined
    const answer = await askKnowledge(
      questionOperation, question.value.trim().replace(/[\r\n\t]+/g, ' '), field, controller.signal,
    )
    questionOperation = ''
    if (topic && (answer.knowledgeReleaseId !== topic.release || answer.catalogVersion !== topic.catalog ||
        answer.citations[0]?.key !== topic.key || answer.citations[0]?.revision !== topic.revision)) {
      error.value = '该主题已变化或暂时没有可用依据。请重新核对或手动提问。'
      return
    }
    result.value = answer
  } catch (reason) {
    if (reason instanceof ApiError && reason.status === 409) questionOperation = ''
    error.value = failure(reason)
  } finally {
    pending.value = ''
  }
}

/**
 * 用途 逐条回查来源，无法核验时隐藏整份旧回答。
 * 参数 item 是用户选定的引文。
 * 返回值 无，成功展开原文，失败提示重新提问。
 */
async function verify(item: Citation) {
  if (pending.value || !result.value) return
  pending.value = item.id
  original.value = undefined
  try {
    original.value = await lookupCitation(result.value, item, controller.signal)
  } catch {
    resetResult()
    error.value = '当前无法核验原文，已隐藏旧回答。请重新提问。'
  } finally {
    pending.value = ''
  }
}

/**
 * 用途 提交短说明和用户选择的引用定位，未收到有效回执时保留原说明供重试。
 * 参数 无。
 * 返回值 无，回执或错误在反馈区域显示。
 */
async function sendFeedback() {
  if (pending.value || !detail.value.trim()) return
  const item = result.value?.citations.find(ref => ref.id === selected.value)
  const body: KnowledgeFeedback = { kind: kind.value, detail: detail.value.trim() }
  if (item) {
    body.pageKey = item.key
    body.revision = item.revision
    body.clauseId = item.clauseId
    body.releaseId = result.value?.knowledgeReleaseId
  }
  pending.value = 'feedback'
  feedbackError.value = ''
  feedbackOperation ||= taskOperationId('feedback')
  try {
    const id = await submitKnowledgeFeedback(feedbackOperation, body, controller.signal)
    detail.value = ''
    receipt.value = id
  } catch (reason) {
    feedbackError.value = failure(reason)
  } finally {
    pending.value = ''
  }
}
</script>

<template>
  <section class="knowledge">
    <h2><BookOpenText :size="21" />知识问答</h2>
    <p class="hint">
      只检索已发布的填报知识，不读取草稿或附件。请勿输入单位资料、个人信息或案件内容。
    </p>
    <label>
      知识问题
      <textarea v-model="question" aria-label="知识问题" rows="3" maxlength="500"
        :disabled="!!pending" placeholder="例如，表六的个人信息条数按什么单位填写？" />
    </label>
    <div class="row">
      <label v-if="fieldId" class="field-choice">
        <input v-model="withField" type="checkbox" aria-label="关联当前字段" :disabled="!!pending">
        <span>关联当前字段「{{ section }}」<small>仅发送字段编号</small></span>
      </label>
      <button type="button" class="button primary" :disabled="!!pending || !question.trim()" @click="ask()">
        <Search :size="15" />{{ pending === 'answer' ? '正在查询…' : '提问' }}
      </button>
    </div>

    <p v-if="error" role="alert">{{ error }}</p>
    <article v-if="result" aria-live="polite">
      <h3 :class="{ attention: result.status !== 'answered' }">{{ statusNames[result.status] }}</h3>
      <p v-if="result.status === 'answered'" class="answer">{{ result.answer }}</p>
      <p v-for="fact in result.facts" :key="fact">提问中提供的信息 · {{ fact }}</p>
      <p v-for="missing in result.missing" :key="missing">{{ missing }}</p>
      <section v-for="item in result.citations" :key="item.id" class="citation">
        <div class="row">
          <strong>[{{ item.label }}] {{ item.code }} · {{ item.number }}</strong>
          <button type="button" class="text-action" :disabled="!!pending" @click="verify(item)">
            {{ pending === item.id ? '正在核验…' : '回查原文 ' + item.label }}
          </button>
        </div>
        <p v-if="item.conditions">适用条件 · {{ item.conditions }}</p>
        <div v-if="original?.id === item.id" class="original">
          <strong>原文已核验 · {{ original.title }}</strong>
          <blockquote>{{ original.quote }}</blockquote>
          <p>{{ original.edition }} · {{ original.locator }}</p>
          <p v-if="original.effective">{{ original.effective }} 至 {{ original.expires || '长期' }}</p>
          <details>
            <summary>来源和版本</summary>
            <p>知识页 {{ original.key }} · 修订 {{ original.revision }}</p>
            <p>原件 {{ original.sourceId }} · 版本 {{ original.sourceVersion }}</p>
            <p>条款 {{ original.clauseId }}</p>
            <p>发布号 {{ original.knowledgeReleaseId }}</p>
            <p>SHA-256 {{ original.digest }}</p>
          </details>
        </div>
      </section>
      <small>目录 {{ result.catalogVersion }} · 仅供填报参考，请核实后填写。</small>
    </article>

    <details class="feedback">
      <summary>反馈问题</summary>
      <div class="choices">
        <label>
          问题类型
          <select v-model="kind" aria-label="问题类型" :disabled="!!pending">
            <option v-for="(label, value) in feedbackKinds" :key="value" :value="value">
              {{ label }}
            </option>
          </select>
        </label>
        <label v-if="result?.citations.length">
          关联依据
          <select v-model="selected" aria-label="关联依据" :disabled="!!pending">
            <option value="">不关联</option>
            <option v-for="item in result.citations" :key="item.id" :value="item.id">
              [{{ item.label }}] {{ item.code }} · {{ item.number }}
            </option>
          </select>
        </label>
      </div>
      <label>
        问题说明
        <textarea v-model="detail" aria-label="问题说明" rows="3" maxlength="500"
          :disabled="!!pending" placeholder="请简述需要补充或更正的内容，勿粘贴材料原文。" />
      </label>
      <button type="button" class="button neutral" :disabled="!!pending || !detail.trim()"
        @click="sendFeedback">{{ pending === 'feedback' ? '正在提交…' : '提交反馈' }}</button>
      <p v-if="feedbackError" role="alert">{{ feedbackError }}</p>
      <p v-if="receipt" role="status">反馈已提交，等待维护人员核对。反馈编号 {{ receipt }}</p>
    </details>
  </section>
</template>

<style scoped>
.knowledge { font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
h2, .row, .field-choice { display: flex; align-items: center; gap: 8px; }
h2 { margin: 0; font-size: 18px; }
h2 svg, h3, summary { color: var(--primary); }
h3 { margin: 0; font-size: 15px; }
.attention { color: var(--c-warn); }
p { margin: 4px 0; }
.hint, small { color: var(--muted); font-size: 13px; }
small { display: block; margin-top: 8px; }
label { display: grid; gap: 5px; min-width: 0; margin: 12px 0; }
textarea, select { min-width: 0; line-height: 1.55; }
.row { flex-wrap: wrap; justify-content: space-between; }
.row button { margin-left: auto; }
.field-choice { margin: 0; cursor: pointer; font-size: 13px; }
.field-choice input { width: 16px; min-height: 0; height: 16px; flex: none; accent-color: var(--primary); }
.field-choice small { display: inline; margin-left: 5px; font-size: 12px; }
article, [role="alert"] { margin-top: 14px; padding: 12px 14px; border-radius: var(--radius-sm); }
article { background: var(--c-surface-2); border: 1px solid var(--line); }
[role="alert"] { background: var(--c-danger-bg); color: var(--c-danger); }
[role="status"] { color: var(--c-success); }
.answer, blockquote { white-space: pre-wrap; font-size: 15px; }
.citation, .feedback { margin-top: 14px; padding-top: 12px; border-top: 1px solid var(--line); }
.original { margin-top: 8px; font-size: 13px; color: var(--muted); }
blockquote { margin: 6px 0; border-left: 3px solid var(--primary); padding-left: 10px; color: var(--text); }
summary { cursor: pointer; font-weight: 600; }
.choices { display: flex; flex-wrap: wrap; gap: 0 12px; }
.choices label { flex: 1 1 210px; margin-bottom: 0; }
@media (max-width: 560px) {
  textarea, select { font-size: 16px; }
  .button, .text-action { min-height: 40px; }
}
</style>
