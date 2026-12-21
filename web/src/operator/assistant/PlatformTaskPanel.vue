<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { FieldChange, SaveState, TaskDetail, TaskSummary, TaskVersion, TaskVersionDetail } from './platformTasks'
import { PROTECTION_PLAINTEXT_NOTICE } from './protectionStorage'

const props = defineProps<{
  activeTask: TaskDetail | null
  tasks: TaskSummary[]
  hasMore: boolean
  busy: string
  error: string
  notice: string
  versions: TaskVersion[]
  selectedVersion: TaskVersionDetail | null
  versionChanges: FieldChange[]
  migrationAvailable: boolean
  migrationNote: string
  migratedTaskId: string
  saveState: SaveState
  protectionCount: number
  protectionMessage?: string
  resourceRefreshBlocked?: boolean
  resourceRefreshPendingKind?: 'refresh' | 'reload'
}>()
const emit = defineEmits<{
  close: []
  refresh: []
  more: []
  open: [id: string]
  create: [title: string]
  migrate: []
  versions: []
  version: [revision: number]
  restore: [revision: number]
  clearProtection: []
  refreshResource: []
  retryResource: []
  unarchive: [id: string]
}>()
const title = ref('')
const confirming = ref<number | null>(null)
const confirmingUnarchive = ref('')
/** 只允许已归档确认恢复；资源刷新仅 active、已保存、无冲突且无待核对操作时可用。 */
const canRefreshResource = computed(() => !!props.activeTask && props.activeTask.status === 'active' && props.saveState.phase === 'saved' && !props.busy && !props.resourceRefreshBlocked && !props.resourceRefreshPendingKind)
watch(() => props.selectedVersion?.revision, () => { confirming.value = null })
watch(() => [props.activeTask?.id, props.activeTask?.status], () => { confirming.value = null; confirmingUnarchive.value = '' })
function askUnarchive(id: string) { if (!props.busy) confirmingUnarchive.value = id }
function unarchive(id: string) { if (props.busy || !id) return; confirmingUnarchive.value = ''; emit('unarchive', id) }

function time(value?: string) {
  if (!value) return '时间未记录'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}
function sourceName(source?: string) {
  const labels: Record<string, string> = {
    create: '新建任务', restore: '版本恢复', 'web-edit': '网页编辑',
    'web-conflict-keep-local': '冲突后保留本页', 'web-protection-recovery': '离页保护恢复',
    'web-guidance': '访谈草稿元数据', 'web-clear': '清空工作副本', 'web-manual': '手动保存',
    'web-correction': '补正草稿元数据',
  }
  return (source && labels[source]) || source || '来源未记录'
}
function actorName(actor?: string) {
  if (!actor) return '操作者未记录'
  return '操作者账号 ' + (actor.length > 12 ? actor.slice(0, 8) + '…' : actor)
}
function submit() {
  const value = title.value.trim()
  if (!value || props.busy) return
  emit('create', value)
}
function restore(revision: number) {
  if (props.busy) return
  confirming.value = null
  emit('restore', revision)
}
</script>

<template>
  <div class="platform-tasks" :aria-busy="!!busy">
    <header class="task-head">
      <div>
        <h2>平台填报任务</h2>
        <p>任务、草稿和版本由平台保存，仅当前账号在所属单位范围内可见。本机草稿只作离页保护和旧稿迁入来源，其中平台离页保护副本是浏览器明文存储，并非加密。</p>
      </div>
      <button type="button" class="button neutral small" :disabled="!!busy" @click="emit('refresh')">
        {{ busy === 'list' ? '正在刷新…' : '刷新列表' }}
      </button>
    </header>
    <section class="protection-notice" aria-label="本机明文离页保护副本提示">
      <div>
        <strong>{{ PROTECTION_PLAINTEXT_NOTICE }}</strong>
        <p v-if="protectionCount > 0">当前账号在此浏览器留有 {{ protectionCount }} 份平台任务离页保护副本。可在共用设备离开前显式清除；清除不会删除旧版本机草稿、资料库或平台已确认任务与版本，当前页面内容仍保留。</p>
        <p v-else>当前没有留存平台离页保护副本；编辑时可能临时生成明文副本，待平台确认保存且当前无未保存修改后自动清理，保存中、失败或冲突时会保留以保护恢复。</p>
        <p v-if="protectionMessage" class="protection-result" role="status">{{ protectionMessage }}</p>
      </div>
      <button v-if="protectionCount > 0" type="button" class="button neutral small" :disabled="!!busy" @click="emit('clearProtection')">清除本机保护副本…</button>
    </section>
    <p v-if="error" class="task-message error-message" role="alert">{{ error }}</p>
    <p v-if="notice" class="task-message success-message" role="status">{{ notice }}</p>

    <div class="task-grid">
      <section class="task-column" aria-labelledby="task-list-title">
        <h3 id="task-list-title">我的任务 <small>{{ tasks.length }} 个已载入</small></h3>
        <form class="create-task" @submit.prevent="submit">
          <label for="new-task-title">新建填报任务</label>
          <div>
            <input id="new-task-title" v-model="title" type="text" maxlength="200" autocomplete="off"
              placeholder="例如 2026 年教务系统首报" :disabled="!!busy" />
            <button type="submit" class="button primary small" :disabled="!!busy || !title.trim()">
              {{ busy === 'create' ? '正在新建…' : '新建并打开' }}
            </button>
          </div>
          <small>新任务会取得平台真实资源版本后创建；失败时不会显示为已保存。</small>
        </form>

        <div v-if="migrationAvailable || migratedTaskId" class="migration">
          <strong>本机旧稿</strong>
          <p>{{ migrationNote }}</p>
          <p v-if="migratedTaskId" class="success-message">这份旧稿已迁入平台任务，后续以平台版本为准，不再重复导入。</p>
          <button v-else type="button" class="button neutral small" :disabled="!!busy" @click="emit('migrate')">
            {{ busy === 'migrate' ? '正在迁入…' : '迁入为新平台任务' }}
          </button>
        </div>

        <p v-if="busy === 'list' && !tasks.length" role="status">正在读取平台任务…</p>
        <p v-else-if="!tasks.length" class="task-empty">当前账号和单位还没有平台任务。可在上方新建，或迁入仍保留的本机旧稿。</p>
        <ul v-else class="task-list">
          <li v-for="task in tasks" :key="task.id" :class="{ active: task.id === activeTask?.id, archived: task.status === 'archived' }">
            <div class="task-item-main">
              <strong>{{ task.title }}</strong>
              <span>第 {{ task.currentRevision }} 版 · 更新于 {{ time(task.updatedAt) }}</span>
              <small>状态 {{ task.status === 'archived' ? '已归档 · 只读' : task.status }} · 资源版本 {{ task.resourceVersion }}</small>
              <small v-if="task.status === 'archived'">归档于 {{ time(task.archivedAt) }} · 仅 30 天恢复窗口内可恢复</small>
            </div>
            <div class="task-item-actions">
              <button type="button" class="button neutral small" :disabled="!!busy || task.id === activeTask?.id"
                @click="emit('open', task.id)">
                {{ task.id === activeTask?.id ? '当前打开' : busy === 'open' ? '正在打开…' : '打开' }}
              </button>
              <button v-if="task.status === 'archived'" type="button" class="button primary small" :disabled="!!busy" @click="askUnarchive(task.id)">恢复任务…</button>
            </div>
            <div v-if="confirmingUnarchive === task.id" class="restore-confirm archive-confirm" role="group" :aria-label="'确认恢复任务 ' + task.title">
              <p><strong>确认恢复归档任务？</strong>仅拥有者在归档后 30 天内可恢复；超过窗口将明确拒绝且不删除数据。</p>
              <p>恢复只把任务改回 active、清空归档标记并更新活动时间，<strong>不新增修订、不改正文/资源版本、不删除历史、旧检查或归档</strong>。恢复后仍需人工核对并重新保存要改的内容。</p>
              <div class="actions">
                <button type="button" class="button neutral small" :disabled="!!busy" @click="confirmingUnarchive = ''">取消</button>
                <button type="button" class="button primary small" :disabled="!!busy" @click="unarchive(task.id)">{{ busy === 'unarchive' ? '正在恢复…' : '确认恢复任务' }}</button>
              </div>
            </div>
          </li>
        </ul>
        <button v-if="hasMore" type="button" class="button neutral small" :disabled="!!busy || busy === 'more'" @click="emit('more')">
          {{ busy === 'more' ? '正在加载…' : '加载更早的任务' }}
        </button>
      </section>

      <section class="task-column active-task" aria-labelledby="active-task-title">
        <h3 id="active-task-title">当前任务与版本</h3>
        <p v-if="!activeTask" class="task-empty">尚未打开平台任务。</p>
        <template v-else>
          <div class="active-summary">
            <strong>{{ activeTask.title }}</strong>
            <span>平台第 {{ activeTask.currentRevision }} 版 · 最后更新 {{ time(activeTask.updatedAt) }}</span>
            <small>任务状态 {{ activeTask.status }} · 资源版本 {{ activeTask.resourceVersion }}</small>
            <small v-if="activeTask.status === 'archived'" class="archived-label">任务已归档 · 归档于 {{ time(activeTask.archivedAt) }} · 只读，不能把本页视为可写已保存</small>
            <small v-else-if="saveState.phase === 'saved'">当前页面已确认保存到平台。</small>
            <small v-else-if="saveState.phase === 'saving' || saveState.phase === 'dirty'">当前页面有修改正在保存或待保存；请以关闭面板后的平台保存状态为准。</small>
            <small v-else-if="saveState.phase === 'conflict'">当前页面有未合并的版本冲突，恢复历史前需先处理当前修改。</small>
            <small v-else-if="saveState.phase === 'error'">当前页面有修改尚未保存到平台，关闭面板不会丢弃本页内容。</small>
          </div>
          <button type="button" class="button neutral small" :disabled="!!busy" @click="emit('versions')">
            {{ busy === 'versions' ? '正在读取版本…' : '查看全部版本' }}
          </button>
          <div v-if="activeTask.status === 'archived'" class="archive-notice" role="status">
            <strong>任务已归档 · 当前内容与历史只读</strong>
            <p>归档时间：{{ time(activeTask.archivedAt) }}。归档任务仍可查看当前内容与历史版本，但不能保存、采纳、撤销、恢复历史版本、事实确认、刷新资源版本或发起新的预检/深度自查/导出等写入。</p>
            <p>仅拥有者可在归档后 30 天恢复窗口内恢复；恢复不新增修订、不改正文或资源版本，不删除任何历史、检查、清单或归档。窗口外恢复会被明确拒绝。</p>
            <template v-if="confirmingUnarchive === activeTask.id && activeTask.status === 'archived'">
              <p class="archive-confirm-question"><strong>确认恢复此归档任务？</strong>恢复为 active 后本页才可继续保存；若在本页残留未保存修改，恢复后仍以平台保存回执为准。</p>
              <div class="actions">
                <button type="button" class="button neutral small" :disabled="!!busy" @click="confirmingUnarchive = ''">暂不恢复</button>
                <button type="button" class="button primary small" :disabled="!!busy" @click="unarchive(activeTask.id)">{{ busy === 'unarchive' ? '正在恢复…' : '确认恢复任务' }}</button>
              </div>
            </template>
            <button v-else type="button" class="button primary small" :disabled="!!busy" @click="askUnarchive(activeTask.id)">恢复任务…</button>
            <small v-if="busy === 'unarchive'" role="status">正在请求平台恢复归档任务并核对最新详情…</small>
          </div>
          <div class="resource-refresh" aria-label="刷新任务资源版本">
            <button type="button" class="button neutral small" :disabled="!canRefreshResource" @click="emit('refreshResource')">
              {{ busy === 'resource-refresh' ? '正在刷新资源版本…' : '刷新任务资源版本' }}
            </button>
            <p v-if="activeTask.status === 'archived'">任务已归档只读，不可刷新资源版本或借此改写任务；请先在恢复窗口内恢复。</p>
            <p>仅当当前页面已保存到平台、没有未保存修改、保存失败或版本冲突时可点。先经保存闸门再请求平台仅刷新任务使用的助手资源版本；不会替换、清空或自动修改任何字段内容。</p>
            <p v-if="saveState.phase !== 'saved'">当前编辑尚未确认为平台已保存版本，暂不能刷新资源版本；请先完成保存或处理冲突。</p>
            <p v-if="resourceRefreshPendingKind">上次刷新结果尚未核对完成，请沿用原操作号/相同修订手动重试；当前自动保存暂停以保留原基准，不会自动重试或修改字段。</p>
            <button v-if="resourceRefreshPendingKind" type="button" class="button primary small" :disabled="!!busy" @click="emit('retryResource')">
              {{ resourceRefreshPendingKind === 'refresh' ? '重试刷新资源版本（沿用原操作号）' : '重试读取最新任务（不重复提交）' }}
            </button>
            <small>相同资源版本只提示已是最新，不新增修订；若版本确有更新，旧检查/旧自查结果仍属于旧版本，需重新预检或自查，不会重标为当前结果。</small>
          </div>
          <div v-if="versions.length" class="version-section">
            <h4>历史版本</h4>
            <p class="hint">版本只读。恢复会在当前最新版本上派生一个新版本，全部中间历史继续保留。</p>
            <ol class="version-list">
              <li v-for="version in versions" :key="version.revision">
                <button type="button" :aria-pressed="selectedVersion?.revision === version.revision"
                  :disabled="!!busy || busy === 'version'" @click="emit('version', version.revision)">
                  <strong>第 {{ version.revision }} 版</strong>
                  <span>{{ time(version.createdAt) }} · {{ actorName(version.actor) }}</span>
                  <small>{{ sourceName(version.source) }} · {{ version.changeSummary || '未填写变更摘要' }}</small>
                  <em v-if="version.revision === activeTask.currentRevision">当前平台版本</em>
                </button>
              </li>
            </ol>
          </div>
          <p v-if="busy === 'version'" role="status">正在读取所选版本内容…</p>
          <div v-if="selectedVersion" class="version-detail">
            <h4>第 {{ selectedVersion.revision }} 版详情</h4>
            <p>生成于 {{ time(selectedVersion.createdAt) }} · {{ actorName(selectedVersion.actor) }}</p>
            <p>来源：{{ sourceName(selectedVersion.source) }}。{{ selectedVersion.changeSummary || '该版本没有填写变更摘要。' }}</p>
            <p v-if="selectedVersion.parentRevision">父版本：第 {{ selectedVersion.parentRevision }} 版</p>
            <div v-if="versionChanges.length" class="version-changes">
              <strong>与当前工作副本的字段差异（最多显示 10 项）</strong>
              <dl>
                <template v-for="(change, index) in versionChanges" :key="index">
                  <dt>{{ change.label }}</dt>
                  <dd><span>此版本：{{ change.before }}</span><span>当前：{{ change.after }}</span></dd>
                </template>
              </dl>
            </div>
            <p v-else>该版本与当前工作副本的字段值一致。</p>
            <p v-if="activeTask.status === 'archived' && selectedVersion.revision !== activeTask.currentRevision" class="archived-label">任务已归档，只读查看历史；不可恢复历史版本或派生新修订。需恢复历史请先在 30 天窗口内恢复任务。</p>
            <template v-else-if="selectedVersion.revision !== activeTask.currentRevision">
              <button v-if="confirming !== selectedVersion.revision" type="button" class="button neutral small"
                :disabled="!!busy" @click="confirming = selectedVersion.revision">恢复此版本…</button>
              <div v-else class="restore-confirm" role="group" aria-label="确认恢复版本">
                <p><strong>从第 {{ selectedVersion.revision }} 版派生新版本？</strong></p>
                <p>确认后会以平台当前第 {{ activeTask.currentRevision }} 版为预期版本，把该历史内容保存为新的下一版。旧版本和中间历史不会被删除。</p>
                <p>此操作只恢复可编辑工作内容，<strong>不会撤销已提交内容、既有回执或正式审核意见</strong>，也不会恢复过去的外发授权。</p>
                <div class="actions">
                  <button type="button" class="button neutral small" :disabled="!!busy" @click="confirming = null">取消</button>
                  <button type="button" class="button primary small" :disabled="!!busy" @click="restore(selectedVersion.revision)">
                    {{ busy === 'restore' ? '正在派生新版本…' : '确认恢复并派生新版本' }}
                  </button>
                </div>
              </div>
            </template>
            <p v-else>这是当前平台版本；如需回到这里的内容，可从其他历史版本恢复，或直接继续编辑。</p>
          </div>
        </template>
      </section>
    </div>
  </div>
</template>

<style scoped>
.platform-tasks { display: grid; gap: 16px; padding: 44px 24px 24px; font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
.task-head { display: flex; align-items: start; justify-content: space-between; gap: 16px; flex-wrap: wrap; }
.task-head h2, .platform-tasks h3, .platform-tasks h4 { margin: 0; color: var(--text); }
.task-head h2 { font-size: 20px; }
.task-head p, .task-message, .hint, .task-empty, .migration p, .version-detail p { margin: 4px 0 0; color: var(--muted); }
.protection-notice { display: flex; align-items: start; justify-content: space-between; gap: 12px; flex-wrap: wrap; padding: 10px 12px; border: 1px solid #d7a24c; border-radius: 8px; background: #fff7e8; color: #6d3e05; font-size: 13px; }
.protection-notice > div { flex: 1 1 420px; min-width: 0; }
.protection-notice p { margin: 3px 0 0; }
.protection-notice .protection-result { color: #155736; }
.protection-notice .button { flex: none; white-space: normal; text-align: left; }
.task-message { padding: 9px 12px; border-radius: 7px; }
.task-message.error-message { background: #fff1ed; color: #8d2c17; }
.task-message.success-message, .success-message { color: #17613e; }
.task-grid { display: grid; grid-template-columns: minmax(0, .95fr) minmax(0, 1.25fr); gap: 18px; align-items: start; }
.task-column { min-width: 0; display: grid; gap: 10px; align-content: start; }
.task-column h3 { font-size: 16px; }
.task-column h3 small { margin-left: 6px; color: var(--muted); font-size: 12px; font-weight: 400; }
.create-task { display: grid; gap: 5px; padding: 12px; border: 1px solid var(--line); border-radius: 9px; background: var(--paper); }
.create-task label { font-weight: 600; }
.create-task > div { display: flex; gap: 8px; flex-wrap: wrap; }
.create-task input { flex: 1 1 180px; min-width: 0; background: #fff; }
.create-task small, .active-summary small, .task-item-main small { color: var(--muted); font-size: 12px; }
.migration, .active-summary, .version-detail, .restore-confirm { display: grid; gap: 5px; padding: 12px; border: 1px solid var(--line); border-radius: 9px; background: var(--paper); }
.resource-refresh { display: grid; gap: 6px; margin: 10px 0; padding: 11px 12px; border: 1px solid #b8cce4; border-radius: 8px; background: #f3f8fe; }
.resource-refresh p, .resource-refresh small { margin: 0; line-height: 1.6; color: var(--muted); font-size: 12px; }
.resource-refresh .button { justify-self: start; white-space: normal; text-align: left; }
.migration .button, .active-summary .button { justify-self: start; }
.task-list { list-style: none; margin: 0; padding: 0; display: grid; gap: 8px; }
.task-list li { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 10px; padding: 10px 12px; border: 1px solid var(--line); border-radius: 9px; background: #fff; }
.task-list li .task-item-main { flex: 1 1 220px; }
.task-list li.active { border-color: var(--primary); box-shadow: inset 3px 0 0 var(--primary); }
.task-item-main { display: grid; min-width: 0; gap: 2px; }
.task-item-main span { color: var(--muted); font-size: 12px; }
.task-list button { flex: none; }
.task-item-actions { display: flex; gap: 6px; flex-wrap: wrap; align-items: center; justify-content: flex-end; }
.task-item-actions .button { flex: none; }
.task-list li.archived { background: #fffaf1; border-color: #d7a24c; }
.archive-notice { display: grid; gap: 6px; margin: 10px 0; padding: 12px; border: 1px solid #d7a24c; border-radius: 8px; background: #fff7e8; color: #6d3e05; }
.archive-notice p, .archive-notice small { margin: 0; line-height: 1.65; color: #6d3e05; }
.archive-notice .button { justify-self: start; white-space: normal; text-align: left; }
.archive-confirm, .archive-confirm-question { flex-basis: 100%; }
.archived-label { color: #7d450a !important; font-weight: 500; }
.version-section { display: grid; gap: 6px; margin-top: 4px; }
.version-list { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; max-height: 230px; overflow: auto; }
.version-list button { display: grid; text-align: left; width: 100%; gap: 2px; padding: 8px 10px; color: var(--text); background: #fff; border: 1px solid var(--line); border-radius: 7px; cursor: pointer; }
.version-list button[aria-pressed="true"] { border-color: var(--primary); background: var(--c-primary-50, #eef5ff); }
.version-list span, .version-list small { color: var(--muted); font-size: 12px; }
.version-list em { color: var(--primary); font-size: 12px; font-style: normal; }
.version-detail { margin-top: 4px; }
.version-changes { margin-top: 6px; }
.version-changes dl { margin: 6px 0 0; display: grid; gap: 6px; }
.version-changes dt { font-weight: 600; }
.version-changes dd { margin: 0 0 4px; display: grid; gap: 2px; color: var(--muted); font-size: 12px; }
.restore-confirm { border-color: #d19b4a; background: #fffaf0; margin-top: 6px; }
.restore-confirm p { margin: 0; }
.actions { display: flex; flex-wrap: wrap; justify-content: end; gap: 8px; margin-top: 5px; }
@media (max-width: 820px) {
  .task-grid { grid-template-columns: 1fr; }
  .platform-tasks { padding: 42px 14px 18px; }
  .task-list li { align-items: start; flex-wrap: wrap; }
}
</style>
