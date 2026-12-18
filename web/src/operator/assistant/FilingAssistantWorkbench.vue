<script setup lang="ts">
import { computed, nextTick, onMounted, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { Download, FileCheck2, FileText, Save, Trash2 } from '@lucide/vue'
import AsyncState from '../../components/AsyncState.vue'
import V2RouteDialog from '../../components/V2RouteDialog.vue'
import { isAbort, sessionChangeKey } from '../../lib/api'
import { session } from '../../lib/session'
import FieldGuidePanel from './FieldGuidePanel.vue'
import FilingField from './FilingField.vue'
import PreflightDialog from './PreflightDialog.vue'
import {
  assistantRequest, conflictingObjects, decodeDraft, draftKey, relatedFields, inactiveFields, reuseOptions,
  type DocumentType, type Guide,
  encodeDraft, invalidateChecks, recordCheck, type PendingChecks,
  type Advice, type PreflightIssue, type Validation, type Values,
} from './fields'

const documents = [
  { type: 'filing_form', label: '第一步 · 备案表', icon: FileText },
  { type: 'grading_report', label: '第二步 · 定级报告', icon: FileCheck2 },
] as const
const owner = computed(() => {
  const actor = session.value
  return actor?.roleCode === 'ROLE_OPERATOR' && actor.id
    ? draftKey(actor.id, actor.subjectId || actor.subjectName || '') : ''
})
const guides = shallowRef<Guide[]>([])
const values = ref<Values>({})
const omitted = ref<Record<string, string[] | null>>({})
const guideIndex = computed(() => new Map(guides.value.map(g => [g.fieldId, g])))
const objectConflict = computed(() => conflictingObjects(guideIndex.value, values.value))
const pending = ref<PendingChecks>({})
const checks = ref<Record<string, Validation>>({})
const feedback = ref<Record<string, Advice>>({})
const inactive = computed(() => inactiveFields(guides.value, values.value))
const showAll = ref(false)
const preflightOpen = ref(false)
const located = ref<{ id: string; message: string; aiField?: string }>()
const active = ref('')
const step = ref<DocumentType>('filing_form')
const group = ref('')
const filter = ref('')
const loading = ref(true)
const failure = ref('')
const notice = ref('')
const draftStatus = ref('')
const downloading = ref(false)
const assisting = ref('')
const clearOpen = ref(false)
const keywords = ref<Values>({})
const guideArea = ref<HTMLElement>()
const formArea = ref<HTMLElement>()
const jobs = new Map<string, AbortController>()
const fields = computed(() => guides.value.filter(f => f.docType === step.value))
const filled = computed(() => fields.value.filter(f => values.value[f.fieldId]?.trim()).length)
const groups = computed(() => [...new Set(fields.value.map(groupName))])
const visible = computed(() => fields.value.filter(f => {
  const text = filter.value.trim().toLowerCase()
  if (!text) return (!group.value || groupName(f) === group.value) &&
    (showAll.value || !inactive.value.has(f.fieldId) || located.value?.id === f.fieldId)
  return [f.section, ...(f.validatorRule?.options ?? []), ...(f.validatorRule?.codes ?? [])]
    .some(item => item.toLowerCase().includes(text))
}))
const current = computed(() => visible.value.find(f => f.fieldId === active.value) ?? visible.value[0])

/**
 * 用途 根据原表标题提供快捷分组，历史指引缺少表号时也能填写。
 * 参数 guide 为单空指引。
 * 返回值 归属的表号或报告章节分组。
 */
function groupName(guide: Guide) {
  if (guide.docType === 'filing_form') return guide.section.match(/封面|表[一二三四五六]/)?.[0] ?? '基本信息'
  if (guide.fieldId.startsWith('report_information_')) return '业务信息'
  if (guide.fieldId.startsWith('report_service_')) return '系统服务'
  if (/^report_(conclusion|summary|sign)_/.test(guide.fieldId)) return '结论与落款'
  return '对象描述'
}

/**
 * 用途 切换文档，保留另一份表单的草稿。
 * 参数 type 为目标文档。
 * 返回值 无。
 */
function switchStep(type: DocumentType) {
  step.value = type
  filter.value = ''
  group.value = groups.value[0] ?? ''
  active.value = ''
}

/**
 * 用途 随填报顺序前后翻节，表六结束后转到报告。
 * 参数 delta 为前进或返回的步长。
 * 返回值 无。
 */
function move(delta: number) {
  const target = groups.value[groups.value.indexOf(group.value) + delta]
  if (target) group.value = target
  else switchStep('grading_report')
  active.value = ''
  formArea.value?.scrollIntoView({ block: 'start' })
}

/**
 * 用途 对相同任务仅保留最新请求，防止返回的旧建议覆盖编辑内容。
 * 参数 key 为操作或字段标识。
 * 返回值 该次请求的取消信号。
 */
function begin(key: string) {
  jobs.get(key)?.abort()
  const job = new AbortController()
  jobs.set(key, job)
  return job.signal
}

/**
 * 用途 离开页面、清空或切换账号时停止所有后台请求。
 * 参数 无。
 * 返回值 无。
 */
function cancelAll() {
  jobs.forEach(job => job.abort())
  jobs.clear()
  assisting.value = ''
  downloading.value = false
  clearOpen.value = false
  preflightOpen.value = false
  located.value = undefined
  showAll.value = false
  keywords.value = {}
  omitted.value = {}
  pending.value = {}
}

/**
 * 用途 读取当前账号的指引和独立草稿，权限变化时先清除内存中的前一账号内容。
 * 参数 无。
 * 返回值 异步加载任务，错误在工作台中呈现。
 */
async function load() {
  cancelAll()
  const key = owner.value
  guides.value = []
  values.value = {}
  checks.value = {}
  feedback.value = {}
  notice.value = ''
  failure.value = ''
  draftStatus.value = ''
  loading.value = true
  const signal = begin('load')
  try {
    if (!key) throw new Error('请使用运营者账号登录')
    const list = await assistantRequest('guides', undefined, signal)
    if (signal.aborted) return
    if (!Array.isArray(list) || !list.length) throw new Error('尚无可用的字段指引')
    guides.value = list
    switchStep('filing_form')
    try {
      values.value = decodeDraft(localStorage.getItem(key), list, pending.value)
      draftStatus.value = Object.keys(values.value).length ? '已恢复本机草稿' : '草稿仅保存在本机浏览器'
    } catch {
      draftStatus.value = '本机草稿读取失败，请确认浏览器允许存储'
    }
  } catch (error) {
    if (!signal.aborted) failure.value = message(error)
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

/**
 * 用途 统一反馈断网、格式错误及代理返回的业务信息。
 * 参数 error 为请求异常。
 * 返回值 面向填报人的提示。
 */
function message(error: unknown) {
  return error instanceof Error && !(error instanceof TypeError || error instanceof SyntaxError)
    ? error.message : '无法获取填报服务响应，请稍后重试'
}

/**
 * 用途 保存本账号草稿和待核对栏位，排除模型反馈原文及外发授权。
 * 参数 无。
 * 返回值 无，浏览器禁止存储时明确提示。
 */
function save() {
  if (!owner.value) return
  try {
    localStorage.setItem(owner.value, encodeDraft(values.value, pending.value))
    draftStatus.value = '已保存至本机 ' + new Date().toLocaleTimeString('zh-CN')
  } catch {
    draftStatus.value = '草稿保存失败，请在离开前导出材料'
  }
}

/**
 * 用途 确认后仅移除当前账号的两份草稿。
 * 参数 无。
 * 返回值 无。
 */
function clearDraft() {
  try {
    localStorage.removeItem(owner.value)
    cancelAll()
    values.value = {}
    checks.value = {}
    feedback.value = {}
    notice.value = ''
    draftStatus.value = '已清空当前账号的草稿'
  } catch {
    clearOpen.value = false
    notice.value = '本机存储不可用，未能清空草稿'
  }
}

/**
 * 用途 更新一空并作废依赖旧内容或旧对象的反馈。
 * 参数 id 为字段标识，value 是编辑后的完整文本。
 * 返回值 无。
 */
function edit(id: string, value: string) {
  if ((values.value[id] ?? '') === value) return
  jobs.get(id)?.abort()
  if (invalidateChecks(pending.value, id, guideIndex.value)) {
    notice.value = '原文或关联内容已修改，上次 AI 检查已失效。如需复核请重新检查。'
  }
  delete checks.value[id]
  const objectChanged = guideIndex.value.get(id)?.fact === 'object'
  const conditionalChange = guides.value.some(field => field.showWhen?.fieldId === id)
  if (located.value) located.value.message = ''
  for (const field of guides.value) {
    if (field.fieldId !== id && !field.contextFields?.includes(id) &&
        !((objectChanged || conditionalChange) && field.contextFields?.length)) continue
    delete feedback.value[field.fieldId]
    if (assisting.value === field.fieldId) {
      jobs.get('assist')?.abort()
      assisting.value = ''
    }
  }
  values.value[id] = value
  save()
}

/**
 * 用途 失焦或选择后只运行本空的本地校验。
 * 参数 id 为需要校验的字段标识。
 * 返回值 校验任务，取消或过期时丢弃反馈。
 */
async function validate(id: string) {
  const signal = begin(id)
  try {
    const result = await assistantRequest('validate', { fieldId: id, value: values.value[id] ?? '' }, signal)
    if (!signal.aborted && result.fieldId === id) checks.value[id] = result
  } catch (error) {
    if (!signal.aborted && !isAbort(error)) {
      checks.value[id] = { fieldId: id, valid: false, errors: [message(error)], warnings: [] }
    }
  }
}

/**
 * 用途 定位当前指引，窄屏布局下滚动至随身面板。
 * 参数 id 为用户指定的字段。
 * 返回值 无。
 */
function inspect(id: string) {
  active.value = id
  guideArea.value?.firstElementChild?.scrollTo({ top: 0 })
  if (window.matchMedia('(max-width: 960px)').matches) {
    guideArea.value?.scrollIntoView({ block: 'start' })
  }
}

/**
 * 用途 将范例或模型建议应用到当前空，并触发单空复检。
 * 参数 value 为填报人选择采用的文字。
 * 返回值 无。
 */
function apply(value: string) {
  const id = current.value?.fieldId
  if (!id) return
  edit(id, value)
  void validate(id)
  formArea.value?.querySelector('.selected')?.scrollIntoView({ block: 'nearest' })
}

/**
 * 用途 响应填报人点击生成或检查的操作，发送本空和预览中选中的事实。
 * 参数 fieldId 为点击所在字段，action 为生成或检查，contextValues 为本次关联项。
 * 返回值 模型请求任务，结果只归属于原字段。
 */
async function assist(fieldId: string, action: 'generate' | 'check', contextValues?: Values) {
  if (!owner.value || assisting.value) return
  active.value = fieldId
  const body = {
    fieldId, action, contextValues,
    currentText: values.value[fieldId] ?? '',
    userKeywords: keywords.value[fieldId] ?? '',
  }
  const signal = begin('assist')
  delete keywords.value[fieldId]
  notice.value = ''
  assisting.value = fieldId
  delete feedback.value[fieldId]
  try {
    const result = await assistantRequest('assist', body, signal, true)
    if (signal.aborted) return
    if (result.fieldId !== fieldId) throw new Error('建议与当前填写空不符，已忽略')
    if (recordCheck(pending.value, action, result, Object.keys(contextValues ?? {}))) {
      save()
      if (located.value?.aiField === fieldId) {
        located.value.message = pending.value[fieldId]?.message ?? '本栏复查已通过，请重新预检。'
      }
    }
    const sources = Object.entries(contextValues ?? {}).map(([id, value]) => ({
      section: guideIndex.value.get(id)?.section ?? id, value,
    }))
    feedback.value[fieldId] = {
      ...result, sources, original: body.currentText, keywords: body.userKeywords,
    }
    if (current.value?.fieldId === fieldId) await nextTick(() => inspect(fieldId))
  } catch (error) {
    if (!signal.aborted) notice.value = message(error)
  } finally {
    if (!signal.aborted) assisting.value = ''
  }
}

/**
 * 用途 关闭预检并跨文档、跨章节定位，即使目标条件未触发也允许查看。
 * 参数 id 为点击的填写空，issue 是本次预检发现的问题。
 * 返回值 等待表单刷新后进行键盘聚焦与滚动的任务。
 */
async function locate(id: string, issue: PreflightIssue) {
  const field = guideIndex.value.get(id)
  if (!field) return
  preflightOpen.value = false
  switchStep(field.docType)
  group.value = groupName(field)
  located.value = {
    id, message: issue.message, aiField: issue.code === 'ai' ? issue.fieldId : undefined,
  }
  active.value = id
  await nextTick()
  const input = document.getElementById(id)
  if (!input || !formArea.value?.contains(input)) return
  const entry = input.closest('.entry')
  const checked = entry?.querySelector<HTMLInputElement>('.choices input:checked')
  const target = checked ?? input
  target.focus({ preventScroll: true })
  entry?.scrollIntoView({ block: 'start' })
  guideArea.value?.firstElementChild?.scrollTo({ top: 0 })
}

/**
 * 用途 根据预检决定下载两份材料，无法映射的选框仅从本次导出副本中排除。
 * 参数 skip 为已告知的异常选框，draft 表示按草稿下载。
 * 返回值 下载请求任务。
 */
async function download(skip: string[], draft: boolean) {
  if (downloading.value || !owner.value) return
  preflightOpen.value = false
  const fieldValues = { ...values.value }
  for (const id of skip) delete fieldValues[id]
  const signal = begin('export')
  downloading.value = true
  notice.value = ''
  try {
    const blob = await assistantRequest('export', { fieldValues }, signal)
    if (signal.aborted) return
    const link = document.createElement('a')
    link.href = URL.createObjectURL(blob)
    link.download = '等保备案与定级报告标准材料包.zip'
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 30000)
    notice.value = draft ? '已发起草稿下载，请先核对预检提示再提交。'
      : '已发起下载，请核对两份 Word 材料后到备案办理页上传。'
  } catch (error) {
    if (!signal.aborted) notice.value = message(error)
  } finally {
    if (!signal.aborted) downloading.value = false
  }
}

/**
 * 用途 其他标签页切换登录身份时，清除旧页面并重新经过路由会话校验。
 * 参数 event 为同源存储变更事件。
 * 返回值 无。
 */
function changed(event: StorageEvent) {
  if (event.key === sessionChangeKey) {
    cancelAll()
    values.value = {}
    window.location.reload()
  }
}

watch(owner, load, { immediate: true, flush: 'sync' })
onMounted(() => window.addEventListener('storage', changed))
onScopeDispose(() => {
  cancelAll()
  window.removeEventListener('storage', changed)
})
</script>

<template>
  <section class="assistant" aria-labelledby="assistant-title">
    <header class="v2-page-head">
      <div>
        <h1 id="assistant-title">智能备案填报助手</h1>
        <p role="status">{{ draftStatus || '按空查看填报依据，随时导出两份材料。' }}</p>
      </div>
      <div v-if="guides.length" class="actions">
        <button class="button neutral" type="button" @click="save"><Save :size="15" />保存草稿</button>
        <button class="button neutral" type="button" @click="clearOpen = true">
          <Trash2 :size="15" />清空草稿
        </button>
        <button class="button primary" type="button" :disabled="downloading || !!assisting" @click="preflightOpen = true">
          <Download :size="16" />{{ downloading ? '正在导出…' : assisting ? '等待 AI 处理完成…' : '导出标准 Word 材料包' }}
        </button>
      </div>
    </header>

    <AsyncState :loading="loading" :error="failure" @retry="load">
      <nav class="v2-tabs" aria-label="材料步骤">
        <button v-for="doc in documents" :key="doc.type" type="button"
          class="v2-tab" :class="{ active: doc.type === step }" :aria-pressed="doc.type === step"
          @click="switchStep(doc.type)">
          <component :is="doc.icon" :size="16" />{{ doc.label }}
          <small>{{ guides.filter(f => f.docType === doc.type).length }} 项</small>
        </button>
      </nav>
      <div class="selection">
        <nav class="groups" aria-label="填写章节">
          <button v-for="name in groups" :key="name" type="button" :aria-pressed="!filter && group === name"
            @click="filter = ''; group = name; active = ''">{{ name }}</button>
        </nav>
        <label class="toggle-all"><input v-model="showAll" type="checkbox">显示全部条件项</label>
        <input v-model="filter" type="search" aria-label="查找字段或选项" placeholder="查找字段或选项">
      </div>
      <div v-if="notice" role="status" class="notice">
        <span>{{ notice }}</span><button type="button" aria-label="关闭通知" @click="notice = ''">×</button>
      </div>
      <div v-if="current" class="columns">
        <section ref="formArea" class="panel sheet" aria-label="填写材料">
          <header>
            <strong>{{ filter.trim() ? '匹配结果' : group }} · {{ visible.length }} 项</strong>
            <span>本份已填 {{ filled }} / {{ fields.length }}</span>
            <progress :value="filled" :max="fields.length" aria-label="已填进度" />
          </header>
          <FilingField v-for="field in visible" :key="field.fieldId" :guide="field"
            :selected="current.fieldId === field.fieldId" :value="values[field.fieldId] ?? ''"
            :validation="checks[field.fieldId]" :busy="!!assisting"
            @focus="active = field.fieldId" @inspect="inspect(field.fieldId)"
            @edit="edit(field.fieldId, $event)" @validate="validate(field.fieldId)"
            :related="relatedFields(field, guideIndex, values, objectConflict, inactive)"
            :reuse="reuseOptions(field, guideIndex, values, objectConflict)"
            :inactive="inactive.has(field.fieldId)"
            v-model:omitted="omitted[field.fieldId]" v-model:keywords="keywords[field.fieldId]"
            @assist="(action, contextValues) => assist(field.fieldId, action, contextValues)">
            <div v-if="located?.id === field.fieldId" class="review-return">
              <span>{{ located.message || '填写已变动，请重新预检。' }}</span>
              <button type="button" class="text-action" :disabled="downloading || !!assisting"
                @click="preflightOpen = true">重新预检</button>
            </div>
          </FilingField>
          <footer v-if="!filter.trim()">
            <button v-if="groups.indexOf(group) > 0" type="button" class="text-action"
              @click="move(-1)">上一节</button>
            <button v-if="groups.indexOf(group) < groups.length - 1 || step === 'filing_form'"
              type="button" class="text-action" @click="move(1)">
              {{ groups.indexOf(group) < groups.length - 1 ? '下一节' : '填写定级报告' }} →
            </button>
          </footer>
        </section>
        <div ref="guideArea" class="guide-area">
          <FieldGuidePanel :key="current.fieldId" :guide="current" :busy="assisting === current.fieldId"
            :inactive="inactive.has(current.fieldId)" :result="feedback[current.fieldId]" @apply="apply" />
        </div>
      </div>
      <p v-else class="panel empty">未找到匹配的填写空，请尝试其他字段名或选项编号。</p>
    </AsyncState>

    <PreflightDialog v-if="preflightOpen" :guides="guideIndex" :values="values" :pending="pending"
      @close="preflightOpen = false" @locate="locate" @download="download" />
    <V2RouteDialog v-if="clearOpen" :width="490" label="清空草稿" @close="clearOpen = false">
      <div class="prompt">
        <h2>清空当前账号的草稿？</h2>
        <p>将删除本浏览器中当前单位的备案表和定级报告草稿，清空后无法恢复。</p>
        <div class="actions">
          <button class="button neutral" type="button" @click="clearOpen = false">取消</button>
          <button type="button" class="button danger" @click="clearDraft">确认清空</button>
        </div>
      </div>
    </V2RouteDialog>
  </section>
</template>

<style scoped>
.assistant { min-width: 0; }
.v2-page-head, .actions, .selection, .groups, .sheet header, footer, .notice {
  display: flex; flex-wrap: wrap; align-items: center; gap: 9px;
}
.v2-tab { display: flex; align-items: center; gap: 6px; background: transparent; }
.v2-tab small { font-size: 12px; font-weight: 400; }
.selection { margin: 0 0 15px; justify-content: space-between; }
.selection input { width: min(210px,100%); background: var(--paper); }
.groups { gap: 5px; }
.groups button {
  font-size: 13px; padding: 6px 12px; border-radius: 6px; color: var(--muted);
  background: var(--paper); border: 1px solid var(--line);
}
.groups button:hover { border-color: var(--primary); color: var(--primary); }
.groups [aria-pressed="true"] {
  background: var(--primary); border-color: var(--primary); color: white;
}
.toggle-all, .review-return { display: flex; align-items: center; gap: 7px; font-size: 13px; }
.toggle-all { cursor: pointer; color: var(--muted); }
.toggle-all input { min-height: 0; height: 15px; width: 15px; accent-color: var(--primary); }
.review-return {
  padding: 10px 14px; margin-bottom: 12px; border-radius: 7px;
  justify-content: space-between; background: var(--paper); color: var(--primary);
}
.review-return button { flex: none; }
.columns { display: grid; grid-template-columns: minmax(0, 1.55fr) minmax(320px, 1fr); gap: 18px; }
.guide-area, .sheet { min-width: 0; scroll-margin-top: 90px; }
.sheet { padding: 0; overflow: hidden; align-self: start; }
.sheet header, footer { padding: 13px 19px; }
.sheet header { border-bottom: 1px solid var(--line); }
.sheet header span { margin-left: auto; font-size: 12px; color: var(--muted); }
progress { accent-color: var(--primary); width: 76px; height: 7px; }
footer { border-top: 1px solid var(--line); }
footer button:last-child { margin-left: auto; }
.notice {
  flex-wrap: nowrap; position: fixed; z-index: 15; bottom: 20px; left: 50%; transform: translateX(-50%);
  padding: 10px 16px; background: var(--text); color: white; border-radius: 7px;
  max-width: 90vw; width: max-content; box-shadow: var(--role-elevation);
}
.notice button { border: 0; color: white; background: transparent; font-size: 18px; padding: 4px 6px; }
.empty { padding: 36px; text-align: center; }
.prompt { display: grid; gap: 14px; padding: 24px; }
.prompt h2 { font-size: 17px; margin: 0; }
.prompt p { margin: 0; font-size: 13px; line-height: 1.7; color: var(--muted); }
.prompt .actions { justify-content: flex-end; }
@media (max-width: 960px) {
  .columns { grid-template-columns: 1fr; }
  .selection input { width: 100%; }
}
@media (max-width: 560px) {
  .v2-tab { font-size: 13px; padding: 9px 7px; }
  .v2-tab small, progress { display: none; }
  .actions .button { padding: 7px 9px; }
  .groups button { padding: 6px 9px; }
}
</style>
