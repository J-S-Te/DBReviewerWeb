<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { errorText } from '../../lib/api'
import { formatSize, formatTime, levels } from '../../lib/domain'
import type { HistorySelection } from './platformImportJobs'
import type { ImportMaterialKind } from './platformImports'
import { historyPage, type PortalFiling } from './portal'
import { reuseSnapshot } from './historyReuse'

const props = defineProps<{
  unit: string
  systemName: string
  objectIndex: number
  disabled: boolean
}>()
const emit = defineEmits<{
  submit: [source: HistorySelection, materialKind: ImportMaterialKind]
}>()
const open = ref(false)
const keyword = ref('')
const results = ref<Awaited<ReturnType<typeof historyPage>>>()
const filing = ref<PortalFiling>()
const snapshot = ref<Awaited<ReturnType<typeof reuseSnapshot>>>()
const attachmentId = ref('')
const attachment = computed(() => snapshot.value?.files.find(item => item.id === attachmentId.value))
const loading = ref(false)
const failure = ref('')
const locked = computed(() => props.disabled || loading.value)
let request: AbortController | undefined

/**
 * 用途 在查询条件变化、收起或重新搜索时清空旧结果及引用，防止带入旧选择。
 * 参数 无。
 * 返回值 无。
 */
function clearResults() {
  request?.abort()
  loading.value = false
  failure.value = ''
  results.value = undefined
  filing.value = undefined
  snapshot.value = undefined
  attachmentId.value = ''
}
watch(keyword, clearResults, { flush: 'sync' })
onScopeDispose(() => request?.abort())

/**
 * 用途 只在用户操作后读取备案列表或附件，并阻止失效请求写回界面。
 * 参数 load 为带取消信号的目录读取操作。
 * 返回值 无，失败时展示服务端业务错误。
 */
async function readDirectory(load: (signal: AbortSignal) => Promise<void>) {
  request?.abort()
  request = new AbortController()
  const { signal } = request
  loading.value = true
  failure.value = ''
  try {
    await load(signal)
  } catch (error) {
    if (!signal.aborted) failure.value = errorText(error)
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

/**
 * 用途 按关键词查询本单位有效备案，翻页沿用相同条件，不自动选中同名对象。
 * 参数 more 为真时请求下一页并保留之前的选项。
 * 返回值 无。
 */
function search(more = false) {
  if (locked.value) return
  if (!more) clearResults()
  const previous = results.value
  void readDirectory(async signal => {
    const page = await historyPage(props.unit, signal, previous?.nextCursor, { keyword: keyword.value })
    if (signal.aborted) return
    const entries = [...(previous?.items ?? []), ...page.items]
    const unique = new Map(entries.map(item => [item.id, item]))
    results.value = { items: [...unique.values()], nextCursor: page.nextCursor }
  })
}

/**
 * 用途 按用户选择读取该备案当前材料快照，切换备案时废弃之前的原件选择。
 * 参数 event 为备案选择框的变更事件。
 * 返回值 无。
 */
function chooseFiling(event: Event) {
  if (locked.value) return
  const id = (event.target as HTMLSelectElement).value
  const selected = results.value?.items.find(item => item.id === id)
  filing.value = selected
  snapshot.value = undefined
  attachmentId.value = ''
  failure.value = ''
  if (!selected) return
  void readDirectory(async signal => {
    const current = await reuseSnapshot(props.unit, selected, signal)
    if (!signal.aborted) snapshot.value = current
  })
}

/**
 * 用途 提交用户明确选择的单个原件引用给作业控制器，清除选择以避免误重复提交。
 * 参数 无。
 * 返回值 无。
 */
function submit() {
  if (locked.value || !filing.value || !snapshot.value || !attachment.value) return
  emit('submit', {
    filingId: filing.value.id, materialRevision: snapshot.value.materialRevision,
    attachmentId: attachment.value.id, fileName: attachment.value.fileName,
    objectIndex: props.objectIndex,
  }, attachment.value.kind)
  attachmentId.value = ''
}
</script>

<template>
  <section class="reuse" aria-label="复用历史备案材料">
    <div class="actions">
      <button id="history-reuse-open" type="button" class="button neutral"
        :aria-expanded="open" :disabled="disabled" @click="clearResults(); open = !open">
        {{ open ? '收起历史备案' : '从历史备案选择材料' }}
      </button>
      <span>仅限本账号在{{ unit }}有权查看、已批准且未注销的备案。</span>
    </div>
    <template v-if="open">
      <p>目标为第 {{ objectIndex + 1 }} 个对象（{{ systemName || '未命名' }}）。同名仅供参考，请核对备案编号及材料内容。</p>
      <div class="actions">
        <label for="history-reuse-query">系统名称或备案编号</label>
        <input id="history-reuse-query" v-model="keyword" type="search" maxlength="120"
          placeholder="留空查询全部" :disabled="disabled" @keydown.enter.prevent="search()">
        <button id="history-reuse-search" class="button neutral" type="button"
          :disabled="locked" @click="search()">查询备案</button>
      </div>
      <template v-if="results">
        <label v-if="results.items.length" for="history-reuse-filing">已批准备案
          <select id="history-reuse-filing" :value="filing?.id ?? ''"
            :disabled="locked" @change="chooseFiling">
            <option value="">请选择备案</option>
            <option v-for="row in results.items" :key="row.id" :value="row.id">
              {{ row.systemName.trim() === systemName ? '与当前对象同名 · ' : '' }}
              {{ row.systemName }} · {{ row.number }} {{ levels[row.level ?? ''] }}
            </option>
          </select>
        </label>
        <p v-else role="status">当前结果中没有可复用的备案。</p>
        <button v-if="results.nextCursor" id="history-reuse-more" type="button"
          :disabled="locked" class="button neutral small" @click="search(true)">加载更多备案</button>
      </template>
      <p v-if="loading" role="status">正在读取历史备案资料…</p>
      <p v-if="failure" class="error-message" role="alert">{{ failure }}</p>
      <template v-if="filing && snapshot">
        <p>{{ filing.systemName }} · {{ filing.number }} · 材料第 {{ snapshot.materialRevision }} 版</p>
        <template v-if="snapshot.files.length">
          <label for="history-reuse-file">可复用原件
            <select id="history-reuse-file" :value="attachmentId" :disabled="locked"
              @change="attachmentId = ($event.target as HTMLSelectElement).value">
              <option value="">请选择单个 DOCX</option>
              <option v-for="item in snapshot.files" :key="item.id" :value="item.id">
                {{ item.kind === 'filing_form' ? '备案表' : '定级报告' }} · {{ item.fileName }}
                · {{ formatSize(item.size) }} · {{ formatTime(item.uploadedAt) }}
              </option>
            </select>
          </label>
          <p v-if="attachment">{{ attachment.fileName }} · 上传时间 {{ formatTime(attachment.uploadedAt) }}</p>
          <p>平台会保存当前草稿并对所选原件取证。请核对候选差异，明确勾选并确认后才写入。</p>
          <button id="history-reuse-start" type="button" class="button primary"
            :disabled="locked || !attachment" @click="submit">用所选历史材料生成候选</button>
        </template>
        <p v-else role="status">没有可用原件。仅支持 20 MiB 以内的备案表或定级报告 DOCX。</p>
      </template>
    </template>
  </section>
</template>

<style scoped>
.reuse { display: grid; gap: 10px; min-width: 0; background: var(--paper); padding: 13px 15px;
  border: 1px solid var(--line); border-radius: 9px; }
.actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.reuse p { margin: 0; }
.actions span { color: var(--muted); font-size: 13px; }
.reuse label { display: grid; min-width: 0; gap: 4px; }
.reuse input, .reuse select { min-width: 0; padding: 7px; border: 1px solid var(--line);
  border-radius: 6px; background: var(--paper); color: var(--text); }
.reuse input { flex: 1 1 180px; }
.reuse select { width: 100%; }
.reuse button { justify-self: start; white-space: normal; }
</style>
