<script setup lang="ts">
import { computed, onScopeDispose, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { errorText, isAbort } from '../../lib/api'
import { formatSize, formatTime, levels, statuses, type Attachment, type Page } from '../../lib/domain'
import { scopedBusinessPath } from '../../lib/scopedBusiness'
import { session } from '../../lib/session'
import { automatic, type Batch } from './batch'
import type { Guide, Values } from './fields'
import {
  historyFiles, historyPage, historyWord, loadFiling, portalDifferences, portalScope,
  returnedOpinion, type PortalFiling,
} from './portal'
import { correctionPlan, correctionRows, correctionSummary, portalState } from './portalTasks'

const props = defineProps<{ owner: string; batch: Batch; guides: Guide[]; values: Values }>()
const emit = defineEmits<{
  apply: [values: Values]
  import: [file: File]
  locate: [id: string]
  review: []
}>()
const route = useRoute()
const unit = computed(() => portalScope(session.value, props.owner))
const subject = computed(() => props.batch.objects[props.batch.selected]!)
const sheet = computed(() => subject.value.sheets[subject.value.current]!)
const state = computed(() => reactive(portalState(props.owner, props.batch)))
const record = computed(() => state.value.selected)
const plan = computed(() => state.value.plan)
const changes = computed(() => record.value ? portalDifferences(props.guides, props.values, record.value) : [])
const fieldOptions = computed(() => props.guides.filter(g => !automatic.test(g.fieldId)))
const rows = computed(() => {
  if (!plan.value) return []
  const values = { ...props.batch.shared.values, ...subject.value.values, ...state.value.sheet?.values }
  return correctionRows(plan.value, values, props.guides)
})
const wrongSheet = computed(() => state.value.sheet !== sheet.value &&
  rows.value.some(row => row.fieldId.startsWith('form_t6_')))
const done = computed(() => rows.value.filter(row => row.done).length)
const link = computed(() => {
  const source = plan.value?.source ?? (!plan.value ? record.value : undefined)
  const path = source?.status === 'returned'
    ? scopedBusinessPath('operator', 'filings', source.id) : '/operator/filings'
  return { path, query: { organization: unit.value } }
})

const page = ref<Page<PortalFiling>>()
const files = ref<Attachment[]>()
const checked = ref<string[]>([])
const busy = ref(false)
const failure = ref('')
const replace = ref(false)
const locating = ref<number>()
let pending: AbortController | undefined

/**
 * 用途 统一管理面板只读请求，拒绝关闭、切换单位或对象后的迟到回执。
 * 参数 work 为接受取消信号的读取操作。
 * 返回值 请求任务，错误保留在当前面板供重试。
 */
async function read(work: (signal: AbortSignal) => Promise<void>) {
  if (!unit.value || busy.value) return
  pending = new AbortController()
  const { signal } = pending
  busy.value = true
  failure.value = ''
  try {
    await work(signal)
  } catch (error) {
    if (!signal.aborted && !isAbort(error)) failure.value = errorText(error)
  } finally {
    if (!signal.aborted) busy.value = false
  }
}

/**
 * 用途 根据用户请求分页查看本人单位的备案。
 * 参数 cursor 为下一页游标，缺省时读取首页。
 * 返回值 无。
 */
function browse(cursor?: string) {
  void read(async signal => {
    const result = await historyPage(unit.value, signal, cursor)
    if (!signal.aborted) page.value = result
  })
}

/**
 * 用途 核实所选记录，仅在从退回办理页进入时直接读取并拆解本次意见。
 * 参数 id 为备案标识，fromDetail 表示从本人退回记录跳转。
 * 返回值 无。
 */
function choose(id: string, fromDetail = false) {
  checked.value = []
  files.value = undefined
  state.value.selected = undefined
  void read(async signal => {
    const selected = await loadFiling(unit.value, id, signal)
    if (signal.aborted) return
    state.value.selected = selected
    page.value = undefined
    if (fromDetail) {
      await loadOpinion(signal)
      if (!signal.aborted) state.value.links.add(id)
    }
  })
}

/**
 * 用途 加载本人最新意见，已有补正进度时只更新待解析文本。
 * 参数 signal 为本次读取的取消信号。
 * 返回值 异步读取任务，错误交给面板显示。
 */
async function loadOpinion(signal: AbortSignal) {
  const selected = record.value!
  const original = await returnedOpinion(selected, signal)
  if (signal.aborted) return
  state.value.text = original
  state.value.opinionSource = selected
  replace.value = false
  if (!plan.value) parseOpinion()
}

/**
 * 用途 按手动输入或平台原文建单，重建前必须再次确认。
 * 参数 无。
 * 返回值 无。
 */
function parseOpinion() {
  const current = state.value
  failure.value = ''
  const next = correctionPlan(current.text, props.guides, props.values, current.opinionSource)
  if (!next.tasks.length) {
    failure.value = '请先填写具体退回意见。'
    return
  }
  if (plan.value && !replace.value) {
    replace.value = true
    return
  }
  current.plan = next
  current.sheet = sheet.value
  locating.value = undefined
  replace.value = false
}

/**
 * 用途 只将用户勾选且仍有差异的字段送到工作台的统一编辑入口。
 * 参数 无。
 * 返回值 无。
 */
function apply() {
  if (!unit.value || busy.value) return
  const items = changes.value.filter(item => checked.value.includes(item.fieldId))
  if (items.length) emit('apply', Object.fromEntries(items.map(item => [item.fieldId, item.after])))
}

/**
 * 用途 在用户主动请求时读取可用于导入比对的原件目录或指定文件。
 * 参数 file 为选中的单份原件，不传时只读取目录。
 * 返回值 无。
 */
function materials(file?: Attachment) {
  const selected = record.value!
  void read(async signal => {
    if (file) {
      const incoming = await historyWord(selected, file, signal)
      if (!signal.aborted) emit('import', incoming)
    } else {
      const items = await historyFiles(selected, signal)
      if (!signal.aborted) files.value = items
    }
  })
}

watch([unit, state, () => route.query.correction], ([name, current, id]) => {
  pending?.abort()
  busy.value = false
  page.value = undefined
  files.value = undefined
  checked.value = []
  failure.value = ''
  replace.value = false
  locating.value = undefined
  if (name && typeof id === 'string' && id && route.query.organization === name &&
      !current.links.has(id) && !current.plan && !current.text) choose(id, true)
}, { immediate: true })
onScopeDispose(() => pending?.abort())
</script>

<template>
  <div class="portal">
    <p v-if="!unit" role="alert">请使用已绑定单位并有备案办理权限的运营者账号。</p>
    <template v-else>
      <section>
        <div class="bar">
          <h3>历史备案复用</h3>
          <button type="button" class="button neutral small" :disabled="busy" @click="browse()">
            {{ page ? '回到首页' : '查看本单位备案' }}
          </button>
        </div>
        <p>登录单位为 {{ unit }}。名称变更请核对最新证照。封面和表一由本批对象共享。</p>
        <p v-if="busy" role="status">正在读取运营者记录…</p>
        <p v-if="failure" class="error-message" role="alert">{{ failure }}</p>
        <div v-if="page" class="history">
          <p v-if="!page.items.length">本页没有可用记录。</p>
          <button v-for="item in page.items" :key="item.id" class="entry" type="button" :disabled="busy"
            @click="choose(item.id)">
            <strong>{{ item.systemName }}</strong>
            <span>{{ item.number || '待分配编号' }} · {{ item.cancelledAt ? '已注销' : statuses[item.status] }}</span>
          </button>
          <button v-if="page.nextCursor" type="button" class="text-action" :disabled="busy"
            @click="browse(page.nextCursor)">下一页</button>
        </div>

        <template v-if="record">
          <div class="bar">
            <strong>{{ record.systemName }} · {{ record.number || '待分配编号' }} ·
              {{ record.cancelledAt ? '已注销' : statuses[record.status] }}
              {{ levels[record.level ?? ''] }}</strong>
            <button v-if="record.status === 'returned' && !record.cancelledAt" type="button"
              class="button neutral small" :disabled="busy" @click="read(loadOpinion)">载入最新退回意见</button>
            <button type="button" class="button neutral small" :disabled="busy" @click="materials()">
              查看可导入的历史原件
            </button>
          </div>
          <div v-if="files" class="history">
            <p>仅支持 12 MiB 以内的 DOC、DOCX 和备案 ZIP。选择后在导入页核对差异。</p>
            <p v-if="!files.length">未找到符合条件的历史原件。</p>
            <button v-for="file in files" :key="file.id" class="entry" type="button" :disabled="busy"
              @click="materials(file)">
              <strong>{{ file.fileName }}</strong>
              <span>{{ formatTime(file.uploadedAt) }} · {{ formatSize(file.size) }} · 导入比对</span>
            </button>
          </div>
          <details v-if="changes.length">
            <summary>查看 {{ changes.length }} 处基本信息差异，逐栏确认后带入</summary>
            <p>当前对象为 {{ values.form_t2_01_system_name || '未命名对象' }}。历史等级须重新核实。</p>
            <label v-for="item in changes" :key="item.fieldId" class="difference">
              <input v-model="checked" type="checkbox" :value="item.fieldId">
              <span>{{ item.section }}</span>
              <span>{{ item.before || '未填写' }} → <b>{{ item.after }}</b></span>
            </label>
            <button type="button" class="button primary small" :disabled="busy || !checked.length" @click="apply">
              带入勾选的 {{ checked.length }} 项
            </button>
          </details>
          <p v-else>没有可带入的基本信息差异。</p>
        </template>
      </section>

      <section>
        <h3>根据退回意见继续修改</h3>
        <p>规则只在本页拆解。关闭面板可继续，刷新或离开工作台后原文和进度会清除。</p>
        <textarea v-model="state.text" rows="3" aria-label="退回意见原文" maxlength="4000"
          placeholder="粘贴退回意见，或从上方退回记录载入。可按行或分号分隔。"
          :disabled="busy" @input="state.opinionSource = undefined; replace = false" />
        <div class="bar">
          <button class="button neutral small" type="button" :disabled="busy || !state.text.trim()"
            @click="parseOpinion">{{ replace ? '确认替换现有任务' : '拆解补正任务' }}</button>
          <template v-if="replace">
            <span>原对照与进度将被替换。</span>
            <button class="text-action" type="button" @click="replace = false">取消</button>
          </template>
        </div>
        <template v-if="plan">
          <div class="bar">
            <strong>{{ done }} / {{ rows.length }} 项已人工核对</strong>
            <progress :value="done" :max="rows.length" aria-label="补正进度" />
            <details><summary>查看本次原文</summary><p>{{ plan.original }}</p></details>
          </div>
          <p v-if="plan.source">
            原退回记录为 {{ plan.source.systemName }}，当前对象为
            {{ values.form_t2_01_system_name || values.report_title_name || '未命名对象' }}。
            请确认两者对应，再替换材料。
          </p>
          <p v-if="wrongSheet" role="alert">
            表六任务属于建单时的数据表，请切回原表。已删除原表时请重新拆解。
          </p>
          <article v-for="(row, index) in rows" :key="index">
            <div class="bar">
              <strong>{{ index + 1 }}. {{ row.task.title }}</strong>
              <button v-if="row.fieldId && row.fieldId !== 'external'" type="button" class="text-action"
                :disabled="wrongSheet && row.fieldId.startsWith('form_t6_')"
                @click="emit('locate', row.fieldId)">{{ row.section }} →</button>
              <span v-else>{{ row.section }}</span>
              <label class="check">
                <input type="checkbox" :checked="row.done"
                  :disabled="!row.fieldId || (wrongSheet && row.fieldId.startsWith('form_t6_'))"
                  @change="row.task.confirmed = row.done ? undefined : row.snapshot">
                {{ row.done ? '已核对' : row.task.confirmed || row.changed ? '待复核' : '待核对' }}
              </label>
            </div>
            <p>退回原文 · {{ row.task.quote }}</p>
            <p>{{ row.advice }}</p>
            <button type="button" class="text-action" @click="locating = locating === index ? undefined : index">
              {{ locating === index ? '收起定位' : row.fieldId ? '调整位置' : '指定补正位置' }}
            </button>
            <select v-if="locating === index" v-model="row.task.fieldId"
              :aria-label="'指定第' + (index + 1) + '项补正位置'" @change="row.task.confirmed = undefined">
              <option value="" disabled>请选择位置</option>
              <option value="external">线下或其他材料</option>
              <option v-for="field in fieldOptions" :key="field.fieldId" :value="field.fieldId">
                {{ field.section }}
              </option>
            </select>
            <details v-if="row.fieldId && row.fieldId !== 'external'">
              <summary>{{ row.changed ? '已修改' : '未改动' }} · 查看补正对照</summary>
              <div class="compare">
                <p>建单时<br>{{ row.before || '未填写' }}</p>
                <p>当前<br>{{ row.after || '未填写' }}</p>
              </div>
            </details>
          </article>
          <details>
            <summary>查看并复制本次修改说明</summary>
            <textarea readonly aria-label="本次修改说明" :value="correctionSummary(rows)" rows="5"
              @focus="($event.target as HTMLTextAreaElement).select()" />
          </details>
        </template>
      </section>
      <section>
        <h3>重新提交前复核</h3>
        <p>逐项核对后运行预检并导出。请到办理页核实系统名称、等级、签章及最新附件，替换材料后再提交。</p>
        <div class="bar">
          <button class="button primary" type="button" :disabled="busy" @click="emit('review')">
            复核当前对象并导出
          </button>
          <RouterLink class="button neutral" :to="link" target="_blank" rel="noopener">打开备案办理页</RouterLink>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.portal { display: grid; font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
section { padding: 12px 0; min-width: 0; }
section + section, article { border-top: 1px solid var(--line); }
article { padding: 12px 0; }
h3, p { margin: 0; }
p { color: var(--muted); white-space: pre-wrap; }
.bar, .check { display: flex; align-items: center; flex-wrap: wrap; gap: 9px; }
.bar { margin: 6px 0; }
.check { margin-left: auto; }
input[type="checkbox"] { min-height: 0; width: 16px; height: 16px; accent-color: var(--primary); }
progress { accent-color: var(--primary); }
textarea, select { width: 100%; margin-top: 6px; }
.history { max-height: 220px; overflow: auto; }
.entry { display: flex; flex-wrap: wrap; text-align: left; justify-content: space-between; width: 100%;
  background: var(--paper); padding: 9px; border: 0; border-bottom: 1px solid var(--line); }
.entry:hover, .difference:hover, .compare p { background: var(--c-primary-50); }
summary { color: var(--primary); cursor: pointer; padding: 4px 0; }
.difference, .compare { display: grid; gap: 6px; align-items: start; padding: 6px; }
.difference { grid-template-columns: auto 1fr 1fr; }
.compare { grid-template-columns: 1fr 1fr; }
.compare p { padding: 8px; max-height: 14em; overflow: auto; color: var(--text); }
@media (max-width: 580px) {
  .difference { grid-template-columns: auto 1fr; }
  .difference span:last-child { grid-column: 2; }
  .compare { grid-template-columns: 1fr; }
}
</style>
