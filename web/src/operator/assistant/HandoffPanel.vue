<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import type { PlatformCheckTarget, TaskExportArchive } from './platformChecks'
import {
  HANDOFF_CONTRACT_VERSION, PlatformHandoffController, type PlatformHandoffState,
} from './platformHandoffs'
import type { Session } from '../../lib/session'
import { portalScope } from './portal'
import ExportArchiveDownload from './ExportArchiveDownload.vue'

const props = defineProps<{
  actor?: Session | null; owner: string; taskId: string; currentRevision: number; selectedObjectIndex: number; draftFingerprint: string;
  prepare: () => Promise<PlatformCheckTarget>; lastExport?: TaskExportArchive;
}>()
const emit = defineEmits<{ busy: [busy: boolean]; export: [] }>()
const state = ref<PlatformHandoffState>({ phase: 'idle', busy: false, error: '' })
const controller = new PlatformHandoffController({
  prepare: () => props.prepare(),
  onState: next => { state.value = next },
})
const lastHandoffId = ref('')
const busy = computed(() => state.value.busy)
const handoff = computed(() => state.value.handoff)
const manifest = computed(() => handoff.value?.manifest)
const failure = computed(() => state.value.phase === 'error' || state.value.phase === 'blocked')
const missingExport = computed(() => state.value.failureKind === 'export_required')
const phaseLabel = computed(() => {
  if (state.value.phase === 'preparing') return '进行中 · 正在通过保存闸门确认平台修订'
  if (state.value.phase === 'running') return '进行中 · 正在冻结送审清单快照'
  if (state.value.phase === 'blocked') return '未启动 · 保存或冲突前置未满足'
  if (state.value.phase === 'error') {
    if (state.value.failureKind === 'export_required') return '未冻结 · 缺少同版本导出归档'
    if (state.value.failureKind === 'archived') return '未冻结 · 任务已归档只读'
    if (state.value.failureKind === 'conflict') return '失败 · 版本或资源不一致'
    if (state.value.failureKind === 'quota') return '失败 · 达到送审清单冻结上限'
    if (state.value.failureKind === 'unavailable') return '不可用 · 平台服务或权限未就绪'
    if (state.value.failureKind === 'invalid') return '失败 · 请求被拒绝或结果不可信'
    if (state.value.failureKind === 'not_found') return '失败 · 任务或清单不存在'
    return '失败 · 未取得可信清单'
  }
  if (handoff.value) return '送审清单已冻结 · 办理准备清单'
  return '尚未冻结送审清单'
})
const oldRevision = computed(() => !!handoff.value && handoff.value.revision !== props.currentRevision)
const oldDraft = computed(() => !!handoff.value && state.value.origin === 'live' && !!state.value.checkedDraftFingerprint &&
  state.value.checkedDraftFingerprint !== props.draftFingerprint)
const objectMismatch = computed(() => !!handoff.value && handoff.value.objectIndex !== props.selectedObjectIndex)
const formalRoute = computed(() => {
  const organization = portalScope(props.actor ?? null, props.owner)
  const current = handoff.value
  if (!organization || !current?.manifest.objectName.trim() || oldRevision.value || oldDraft.value ||
      objectMismatch.value || state.value.origin !== 'live' || busy.value) return
  const query = new URLSearchParams({ organization, taskId: props.taskId, handoffId: current.handoffId })
  return '/operator/filings/new?' + query.toString()
})
const exportHint = computed(() => {
  const current = props.lastExport
  if (!current) return '本页内存中没有最近导出归档回执；平台仍可能已有其他设备或本次会话之前的同版本导出归档，冻结时由后端校验。'
  if (!current.checkId) return '本页最近导出未取得平台归档编号，不能据此确认已导出；请先重新完成预检与导出，冻结时仍以后端归档为准。'
  return '本页最近导出回执：归档编号 ' + current.checkId + ' · 第 ' + (current.revision ?? '?') + ' 版 · 对象序号 ' + (current.objectIndex ?? '?') +
    (current.complete ? ' · 响应头齐全。' : ' · 响应头不完整，不能视为完整归档。') + ' 冻结只引用平台同修订/对象/资源版本的最近 export 归档，不采信客户端自报编号。'
})

/** 只记当前 owner/task 最近 handoffId 供 GET 重读；不复制清单正文或摘要到 localStorage。 */
function archiveKey() { return props.owner && props.taskId ? props.owner + '.handoff-last.' + props.taskId : '' }
function readLastId() { try { return archiveKey() ? localStorage.getItem(archiveKey()) || '' : '' } catch { return '' } }
function rememberId(id: string) { lastHandoffId.value = id; try { if (archiveKey()) localStorage.setItem(archiveKey(), id) } catch { /* 清单仍以平台 GET 为准。 */ } }
function freeze() { if (!props.taskId || busy.value) return; void controller.freeze(props.draftFingerprint) }
function reloadArchived() { if (!props.taskId || !lastHandoffId.value || busy.value) return; void controller.loadArchived(props.taskId, lastHandoffId.value) }
function goExport() { if (!busy.value) emit('export') }

watch(() => props.taskId, () => {
  controller.attachTask()
  const id = readLastId(); lastHandoffId.value = id
  if (props.taskId && id) void controller.loadArchived(props.taskId, id)
}, { immediate: true })
watch(() => state.value.handoff?.handoffId, id => { if (id) rememberId(id) })
watch(busy, value => emit('busy', value), { immediate: true, flush: 'sync' })
onScopeDispose(() => { controller.dispose(); emit('busy', false) })
</script>

<template>
  <section class="handoff" :aria-busy="busy">
    <header class="handoff-head">
      <div>
        <h3>送审清单（冻结快照）</h3>
        <p><strong>这只是办理准备清单，不是提交回执、受理通知或审批结果，不改变正式办理状态。</strong>实际送审仍需由你到原备案办理页核对并提交；本工具不会自动提交、不创建正式案件或预审记录、不写任务、草稿、风险或办理状态。</p>
        <p class="legacy-note">与「导出前规则预检」「草稿深度自查」「历史与补正」分开：规则预检与深度自查不生成此清单；冻结仅由平台自动引用同任务、同修订、同对象、同资源版本且已成功归档的最近 export，不会自动先导出或用旧导出替代，也不调用模型或审核服务。</p>
      </div>
    </header>
    <p v-if="!taskId" class="error-message" role="alert">当前没有已保存的平台任务，不能冻结送审清单。请先打开平台任务并完成草稿核对；不会回退生成假清单或正式提交。</p>
    <section class="handoff-controls" aria-label="冻结送审清单">
      <button type="button" class="button primary" :disabled="busy || !taskId" @click="freeze">
        {{ busy ? '正在冻结送审清单，请稍候…' : '冻结当前送审清单' }}
      </button>
      <button v-if="taskId && lastHandoffId && !busy && handoff?.handoffId !== lastHandoffId" type="button" class="button neutral" @click="reloadArchived">重新读取最近冻结清单</button>
      <p>启动前会经现有保存闸门确认当前修改已保存到平台、无冲突且修订/对象/资源版本一致；若当前修订或对象没有成功导出的归档，后端会拒绝冻结，本页不会自行拼造清单。</p>
      <p class="export-hint" role="note">{{ exportHint }}</p>
      <p v-if="lastHandoffId" class="digest-line">本机只记最近清单编号 <code>{{ lastHandoffId }}</code>，打开时仅通过平台 GET 重读；本机没有保存清单或材料副本。</p>
    </section>

    <section class="handoff-status" :class="{ failure, missing: missingExport, running: busy }" role="status" aria-live="polite">
      <strong>{{ phaseLabel }}</strong>
      <p v-if="state.phase === 'idle'">尚未冻结本次送审清单。未生成清单不代表已导出、已提交或已受理。</p>
      <p v-else-if="state.phase === 'preparing' && busy">正在保存当前修改并核对平台任务修订、对象和资源版本；尚未发出冻结请求。</p>
      <p v-else-if="state.phase === 'running'">平台正在同步选择同版本导出归档并冻结清单，不轮询、不自动提交。</p>
      <template v-else-if="failure">
        <p role="alert">{{ state.error }} 本次未取得可信清单，不展示旧清单冒充本次结果，也不代表已提交或受理。</p>
        <button v-if="missingExport" type="button" class="button neutral" :disabled="busy || !taskId" @click="goExport">前往预检并导出草稿</button>
      </template>
    </section>

    <template v-if="handoff && manifest && state.phase === 'ready'">
      <section v-if="oldRevision || oldDraft || state.origin === 'archive' || objectMismatch" class="handoff-old" role="status">
        <template v-if="oldRevision"><p><strong>旧版本清单：</strong>仅冻结平台第 {{ handoff.revision }} 版；当前已保存为第 {{ currentRevision }} 版。它是不可变历史清单，不冒充当前版本，请基于当前草稿重新核对并重新导出后冻结。</p></template>
        <template v-if="oldDraft"><p><strong>旧稿清单：</strong>冻结后当前草稿又有编辑，本清单只对应冻结时的已保存草稿，不代表修改后的内容。</p></template>
        <template v-if="state.origin === 'archive'"><p><strong>历史存档清单：</strong>这是通过平台 GET 重读的不可变清单，仅代表平台第 {{ handoff.revision }} 版当时的办理准备快照；不是当前送达或提交回执。</p></template>
        <template v-if="objectMismatch"><p><strong>对象不同：</strong>本清单冻结的是对象序号 {{ handoff.objectIndex }}，当前工作台正在编辑对象序号 {{ selectedObjectIndex }}。请勿把该清单套到当前对象。</p></template>
      </section>
      <section class="handoff-notice" role="status">
        <strong>仅为办理准备清单 · 未提交 · 未受理 · 未改变办理状态</strong>
        <p>本记录只表示当时已保存草稿和同版本导出归档的公开摘要已被平台冻结。它不是提交回执、受理凭证、签章或监管批准；不会自动送审、提交、创建或关联任何正式案件。实际提交请到原办理页人工核对并完成。</p>
      </section>

      <p v-if="formalRoute">
        <a class="button primary" :href="formalRoute">前往正式办理</a>
        已关联的对象将返回原办件。请核对最终原件并确认提交。
      </p>
      <section class="handoff-meta" aria-labelledby="handoff-meta-title">
        <h4 id="handoff-meta-title">冻结清单绑定信息</h4>
        <dl>
          <dt>清单编号</dt><dd><code>{{ handoff.handoffId }}</code></dd>
          <dt>记录类型</dt><dd><code>{{ handoff.kind }}</code> · 契约版本 <code>{{ HANDOFF_CONTRACT_VERSION }}</code></dd>
          <dt>任务与草稿修订</dt><dd>任务 <code>{{ handoff.taskId }}</code> · 平台第 {{ handoff.revision }} 版 · 对象序号 {{ handoff.objectIndex }}</dd>
          <dt>对象名（冻结时）</dt><dd>{{ manifest.objectName || '（草稿未记录明确对象名）' }}</dd>
          <dt>草稿明确等级</dt><dd>{{ manifest.confirmedLevel || '未记录明确第一级至第五级' }} <small>（仅草稿保存值，不代表监管确认）</small></dd>
          <dt>资源版本</dt><dd><code>{{ handoff.resourceVersion }}</code></dd>
          <dt>生成时间</dt><dd>{{ handoff.createdAt }}</dd>
          <dt>导出归档号</dt><dd><code>{{ handoff.exportCheckId }}</code> <small>（自动引用的最近同版本 export；不是预检或提交回执）</small>
            <ExportArchiveDownload :task-id="taskId" :check-id="handoff.exportCheckId" label="下载该清单引用的导出件" /></dd>
          <dt>输入摘要</dt><dd><code>{{ handoff.inputDigest }}</code> <small>（与被引用 export 的输入摘要一致）</small></dd>
          <dt>清单结果摘要</dt><dd><code>{{ handoff.resultDigest }}</code> <small>（冻结 manifest 规范 JSON 的 SHA-256）</small></dd>
        </dl>
      </section>

      <section class="handoff-manifest" aria-labelledby="handoff-manifest-title">
        <h4 id="handoff-manifest-title">Manifest 公开快照</h4>
        <dl>
          <dt>契约版本</dt><dd><code>{{ manifest.contractVersion }}</code></dd>
          <dt>对象名</dt><dd>{{ manifest.objectName || '（空字符串：当时无明确合法对象名）' }}</dd>
          <dt>明确等级</dt><dd>{{ manifest.confirmedLevel || '未出现（仅当草稿值明确为第一级至第五级才冻结）' }}</dd>
          <dt>主材料数量</dt><dd>{{ manifest.materialCount }} <small>（平台固定两份主 DOCX：备案表与定级报告；不含兼容 DOC）</small></dd>
          <dt>表六条目数</dt><dd>{{ manifest.sheetCount }} <small>（所选对象冻结时已保存的表六条目数）</small></dd>
          <dt>被引用导出归档</dt><dd><code>{{ manifest.export.checkId }}</code> · 生成于 {{ manifest.export.createdAt }}</dd>
          <dt>导出输入摘要</dt><dd><code>{{ manifest.export.inputDigest }}</code></dd>
          <dt>导出结果摘要</dt><dd><code>{{ manifest.export.resultDigest }}</code> <small>（被引用 ZIP/归档的结果摘要，不等同于上方清单结果摘要）</small></dd>
        </dl>
      </section>

      <section class="handoff-manual" role="note">
        <h4>定位与人工核对</h4>
        <p>平台冻结清单只包含以上公开快照，<strong>不包含字段正文、问题/结论、具体字段或表六定位信息</strong>，也不包含 DOCX/ZIP、提示词或审核内部数据。因此本页不能精确跳转到某一字段：请按对象名、修订、资源版本与导出归档号，在原导出材料及备案办理页人工核对；本工具不会自动打开、提交或覆盖正式材料。</p>
      </section>

      <footer class="handoff-footer">
        <p>清单不可变且只读；后续任务修订、重新导出或再次冻结不会改写本条记录。实际送审前请重新核对最新草稿、附件、签章与办理页状态。</p>
        <button type="button" class="button primary" :disabled="busy || !taskId" @click="freeze">基于当前已保存草稿重新冻结清单</button>
      </footer>
    </template>
  </section>
</template>

<style scoped>
.handoff { display: grid; gap: 14px; font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
.handoff-head h3, .handoff h4 { margin: 0; color: var(--text); }
.handoff-head h3 { font-size: 19px; }
.handoff-head p { margin: 5px 0 0; color: var(--muted); }
.legacy-note { padding: 8px 11px; border-left: 3px solid #d7a24c; background: #fff8ea; color: #6d3e05 !important; border-radius: 4px; }
.handoff-controls, .handoff-status, .handoff-old, .handoff-notice, .handoff-meta, .handoff-manifest, .handoff-manual, .handoff-footer { display: grid; gap: 8px; padding: 12px 14px; border: 1px solid var(--line); border-radius: 9px; background: var(--paper); min-width: 0; }
.handoff-controls .button, .handoff-status .button, .handoff-footer .button { justify-self: start; }
.handoff-controls p, .handoff-status p, .handoff-old p, .handoff-notice p, .handoff-manual p, .handoff-footer p { margin: 0; color: var(--muted); }
.handoff-status strong { font-size: 16px; color: var(--primary); }
.handoff-status.failure { border-color: #dca08f; background: #fff1ed; } .handoff-status.failure strong { color: #8d2c17; }
.handoff-status.missing { border-color: #d7a24c; background: #fff7e8; } .handoff-status.missing strong { color: #6d3e05; }
.handoff-status.running { border-color: var(--primary); background: var(--c-primary-50, #eef5ff); }
.handoff-old { border-color: #d7a24c; background: #fffaf0; color: #5c3506; } .handoff-old p { color: #5c3506; }
.handoff-notice { border-color: #d7a24c; background: #fff7e8; color: #6d3e05; } .handoff-notice p { color: #6d3e05; }
.export-hint { padding: 7px 9px; background: var(--paper); border-radius: 6px; }
dl { display: grid; grid-template-columns: minmax(125px, max-content) minmax(0, 1fr); gap: 7px 14px; margin: 0; }
dt { color: var(--muted); font-size: 13px; } dd { margin: 0; min-width: 0; }
dd small, small { color: var(--muted); font-size: 12px; }
code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; white-space: normal; word-break: break-all; }
.error-message { margin: 0; padding: 9px 11px; border-radius: 7px; background: #fff1ed; color: #8d2c17; }
.handoff-manual { background: #fbfcfe; }
@media (max-width: 680px) { dl { grid-template-columns: 1fr; gap: 2px; } dd { margin-bottom: 8px; } .handoff-controls .button, .handoff-footer .button { white-space: normal; } }
</style>
