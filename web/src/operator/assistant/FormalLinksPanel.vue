<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import type { Session } from '../../lib/session'
import { statuses } from '../../lib/domain'
import { portalScope } from './portal'
import {
  FORMAL_LINK_NOTE_MAX_RUNES, PlatformFormalLinksController, formalLinkDisclaimer, initialFormalLinksState,
  type FormalLinkObjectOption, type PlatformFormalLinksState,
} from './platformFormalLinks'

const props = defineProps<{
  actor: Session | null; owner: string; taskId: string; taskArchived: boolean; objects: FormalLinkObjectOption[];
}>()
const emit = defineEmits<{ busy: [busy: boolean] }>()
const state = ref<PlatformFormalLinksState>(initialFormalLinksState())
const unit = computed(() => portalScope(props.actor, props.owner))
const selectedIndex = ref<number | ''>(''), selectedFilingId = ref(''), note = ref('')
const controller = new PlatformFormalLinksController({
  taskId: () => props.taskId || null, taskArchived: () => props.taskArchived, unit: () => unit.value,
  objectCount: () => props.objects.length, onState: next => { state.value = next },
})
const busy = computed(() => state.value.binding)
const existingLink = computed(() => selectedIndex.value === '' ? undefined : state.value.links.find(link => link.objectIndex === selectedIndex.value))
const selectedFiling = computed(() => state.value.filings.find(item => item.id === selectedFilingId.value))
const canBind = computed(() => !!props.taskId && !props.taskArchived && !!unit.value && !state.value.binding && !state.value.linksLoading && state.value.linksLoaded && !state.value.linksError && !state.value.filingsLoading && !state.value.filingsLoadingMore && state.value.filingsLoaded && !state.value.filingsError && selectedIndex.value !== '' && selectedIndex.value < props.objects.length && !!selectedFiling.value && selectedFiling.value.organizationName === unit.value)
const noteCount = computed(() => [...note.value].length)
function linkForObject(index: number) { return state.value.links.find(link => link.objectIndex === index) }
function statusLabel(status: string) { return statuses[status as keyof typeof statuses] ?? status }
async function submitBind() {
  if (!canBind.value || selectedIndex.value === '') return
  // 注记只对未关联对象的首次绑定发送；已有链接的对象不发送 note，避免暗示更新原注记。
  const ok = await controller.bindLink(selectedIndex.value, selectedFilingId.value, existingLink.value ? undefined : note.value)
  if (ok) { selectedIndex.value = ''; selectedFilingId.value = ''; note.value = '' }
}
function reloadLinks() { if (!state.value.linksLoading && !state.value.binding) void controller.loadLinks() }
function retryFilings() { if (state.value.filingsLoading || state.value.filingsLoadingMore || state.value.binding) return; if (state.value.filings.length && state.value.filingsNextCursor) void controller.loadMoreFilings(); else void controller.loadFilings() }
function loadMoreFilings() { if (!state.value.binding) void controller.loadMoreFilings() }
watch(() => [props.taskId, props.taskArchived, props.owner, unit.value] as const, () => {
  selectedIndex.value = ''; selectedFilingId.value = ''; note.value = ''; controller.attachTask()
  if (!props.taskId) return
  void controller.loadLinks()
  if (!props.taskArchived && unit.value) void controller.loadFilings()
}, { immediate: true })
watch(() => props.objects.length, count => { if (selectedIndex.value !== '' && selectedIndex.value >= count) { selectedIndex.value = ''; selectedFilingId.value = ''; note.value = '' } })
watch(() => state.value.filings.map(item => item.id).join('|'), () => { if (selectedFilingId.value && !state.value.filings.some(item => item.id === selectedFilingId.value)) selectedFilingId.value = '' })
watch(busy, value => emit('busy', value), { immediate: true, flush: 'sync' })
onScopeDispose(() => { controller.dispose(); emit('busy', false) })
</script>

<template>
  <section class="formal-links" :aria-busy="busy" aria-label="正式办件关联（仅记录关系）">
    <header class="formal-head">
      <h3>正式办件关联（仅记录关系）</h3>
      <p>这里只把当前平台任务的某个定级对象显式关联到<strong>同一单位已有正式备案办件</strong>，与「送审清单」的准备清单冻结是不同能力；不把本机或平台草稿写入正式办件。</p>
    </header>
    <section class="formal-disclaimer" role="note"><strong>仅记录关联，不是提交：</strong>不提交正式办件、不改变正式状态或审核、不代表本次草稿是已提交件、不生成提交/受理回执或材料。提交轮次、附件版本、结构化补正、原办件重提请进入正式办理页。</section>
    <p v-if="!taskId" class="formal-empty" role="status">当前没有已保存的平台任务，不能查看或建立正式办件关联。本机草稿不会被提交或关联到正式办件。</p>
    <template v-else>
      <p v-if="taskArchived" class="archive-readonly" role="status"><strong>任务已归档只读：</strong>可以查看本任务历史正式办件关联；不能新建关联（平台会以 task_archived 拒绝）。本页不显示绑定表单，也不会自动重试绑定、替换或解除历史关联。</p>
      <p v-if="state.bindMessage" class="bind-success" role="status">{{ state.bindMessage }}</p>
      <p v-if="state.bindError" class="bind-error" role="alert">{{ state.bindError }}</p>
      <section class="formal-list" aria-label="当前任务的正式办件关联">
        <div class="formal-list-head">
          <h4>当前任务的正式办件关联</h4>
          <button type="button" class="button neutral small" :disabled="state.linksLoading || state.binding" @click="reloadLinks">{{ state.linksLoading ? '正在读取关联…' : '刷新关联列表' }}</button>
        </div>
        <p v-if="state.linksLoading" role="status">正在从平台读取当前任务的正式办件关联；旧任务/旧单位列表不会混用。</p>
        <div v-else-if="state.linksError" class="links-error" role="alert">
          <p>{{ state.linksError }}</p>
          <button type="button" class="button neutral small" :disabled="state.linksLoading || state.binding" @click="reloadLinks">重试加载关联列表</button>
        </div>
        <p v-else-if="state.linksLoaded && !state.links.length" class="formal-empty" role="status">当前任务尚未记录任何正式办件关联。空态不表示草稿已提交、没有正式办件或审核通过；归档任务只读保留历史关联。</p>
        <ul v-else-if="state.linksLoaded" class="link-items">
          <li v-for="link in state.links" :key="link.linkId" class="link-item">
            <header><strong>对象序号 {{ link.objectIndex }}（第 {{ link.objectIndex + 1 }} 个对象） · {{ link.systemName }}</strong><span class="status-tag">{{ statusLabel(link.status) }}（{{ link.status }}）</span></header>
            <dl>
              <dt>关联系统</dt><dd>{{ link.systemName }}</dd>
              <dt>正式办件单位</dt><dd>{{ link.organizationName }}</dd>
              <dt>正式办件当前公开状态</dt><dd>{{ statusLabel(link.status) }}（{{ link.status }}，只读元数据，不是提交回执或审核结论）</dd>
              <dt>用户注记</dt><dd>{{ link.note || '（未填写注记）' }}</dd>
              <dt>关联创建时间</dt><dd>{{ link.createdAt }}</dd>
              <dt>关联创建人</dt><dd><code>{{ link.createdBy }}</code></dd>
              <dt>关联标识 / 正式办件标识</dt><dd><code>{{ link.linkId }}</code> / <code>{{ link.filingId }}</code></dd>
            </dl>
            <a v-if="link.organizationName === unit && unit" class="button neutral small"
              :href="'/operator/filings/' + encodeURIComponent(link.filingId) + '?organization=' + encodeURIComponent(unit)">
              {{ link.status === 'returned' ? '逐项答复并重新提交' : '查看办理进度与回执' }}
            </a>
          </li>
        </ul>
      </section>

      <section v-if="!taskArchived" class="formal-bind" aria-label="建立正式办件关联">
        <h4>建立关联（需明确选择对象与正式办件）</h4>
        <p>对象取自当前平台任务已保存修订（共 {{ objects.length }} 个）；仅新增但未保存到平台的对象需先保存任务后才可关联。正式办件仅从当前运营者会话所属单位的平台列表加载；单位名称只用于平台列表筛选，服务端仍以可信会话与正式案件归属精确校验，不接受客户端自报单位授权。</p>
        <p v-if="!unit" class="bind-error" role="alert">当前会话或草稿归属无法确认为该运营者本人单位（需正确运营者账号、单位范围、列表页面权限与匹配的 owner），因此未加载正式办件候选，不能绑定；不会显示跨单位选项或接受客户端自报单位。</p>
        <template v-else>
          <div class="formal-form-grid">
            <label for="formal-link-object">关联到哪个任务对象（0 起序号）
              <select id="formal-link-object" v-model="selectedIndex" :disabled="state.binding || state.linksLoading || !state.linksLoaded">
                <option value="">请选择任务对象</option>
                <option v-for="item in objects" :key="item.index" :value="item.index">{{ item.index + 1 }} · {{ item.name }}（对象序号 {{ item.index }}）{{ linkForObject(item.index) ? ' · 已有正式办件关联' : '' }}</option>
              </select>
            </label>
            <label for="formal-link-filing">同单位正式 filing 办件
              <select id="formal-link-filing" v-model="selectedFilingId" :disabled="state.binding || state.filingsLoading || !state.filingsLoaded || !state.filings.length">
                <option value="">请选择当前单位的正式办件</option>
                <option v-for="filing in state.filings" :key="filing.id" :value="filing.id">{{ filing.systemName }} · {{ filing.organizationName }} · {{ statusLabel(filing.status) }}（{{ filing.status }}）· 编号 {{ filing.number }} · {{ filing.id }}</option>
              </select>
            </label>
          </div>
          <p v-if="!objects.length" class="formal-empty" role="status">当前平台任务没有可选择的已保存对象，不能建立关联。</p>
          <p v-if="state.filingsLoading" role="status">正在加载当前单位正式办件列表（仅只读，不调用助手/模型，不改变正式案件）…</p>
          <div v-else-if="state.filingsError && !state.filings.length" class="links-error" role="alert"><p>{{ state.filingsError }}</p><button type="button" class="button neutral small" :disabled="state.binding || state.filingsLoading || state.filingsLoadingMore" @click="retryFilings">重试加载同单位正式办件</button></div>
          <p v-else-if="state.filingsLoaded && !state.filings.length" class="formal-empty" role="status">当前单位暂无可选的正式 filing 办件（列表为空）。不能从其他单位选择，也不支持粘贴外单位编号绕过归属校验。</p>
          <div v-if="state.filingsError && state.filings.length" class="links-error" role="alert"><p>加载更多正式办件失败：{{ state.filingsError }} 已加载的当前单位选项仍保留，可手动重试。</p><button type="button" class="button neutral small" :disabled="state.binding || state.filingsLoading || state.filingsLoadingMore" @click="retryFilings">重试加载更多同单位正式办件</button></div>
          <button v-if="state.filingsNextCursor && !state.filingsError" type="button" class="button neutral small" :disabled="state.binding || state.filingsLoading || state.filingsLoadingMore" @click="loadMoreFilings">{{ state.filingsLoadingMore ? '正在加载更多同单位正式办件…' : '加载更多同单位正式办件' }}</button>
          <p v-if="state.filingsLoaded" class="options-note">仅展示当前会话单位的正式办件 {{ state.filings.length }} 项；列表可能分页，可使用“加载更多”。正式状态/名称来自平台当前公开元数据，仅作核对，不代表本次操作提交或审核结果。</p>
          <label for="formal-link-note">关联注记（可选，仅首次绑定发送，最多 {{ FORMAL_LINK_NOTE_MAX_RUNES }} 个 Unicode 字符，不含换行等控制字符）：{{ noteCount }}/{{ FORMAL_LINK_NOTE_MAX_RUNES }}
            <input id="formal-link-note" v-model="note" type="text" autocomplete="off" :disabled="state.binding || !!existingLink || !state.filingsLoaded" placeholder="例如：用于内部核对关联；不会写入或更新正式办件">
          </label>
          <p v-if="existingLink" class="existing-warning" role="status">所选对象已有关联：<strong>{{ existingLink.systemName }}</strong>（filingId <code>{{ existingLink.filingId }}</code>，原注记“{{ existingLink.note || '无' }}”）。同一 filing 再次提交只会幂等返回原链接，不更新注记/创建时间；若选择另一正式办件，平台将返回 link_exists 且不替换、不解除。本页不提供替换、解除或注记更新。</p>
          <p v-if="selectedFiling && !existingLink" class="options-note">将仅记录关联：对象序号 {{ selectedIndex }} ↔ 正式办件“{{ selectedFiling.systemName }}”（{{ selectedFiling.organizationName }}）。此操作不提交、不改变正式状态或审核，也不代表本任务草稿是已提交件。</p>
          <button type="button" class="button primary" :disabled="!canBind" @click="submitBind">{{ state.binding ? '正在提交关联（不会提交正式办件）…' : '确认记录关联（不提交正式办件）' }}</button>
          <p class="bind-policy">一次只能为所选对象关联一个正式办件；首次绑定可带注记，已有链接只做只读核对或同 filing 幂等校验。不自动重试写入，不提供替换、解除或更新注记；成功绑定后只读刷新列表。</p>
        </template>
      </section>
    </template>
  </section>
</template>

<style scoped>
.formal-links { display: grid; gap: 12px; font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
.formal-head h3, .formal-links h4 { margin: 0; color: var(--text); } .formal-head h3 { font-size: 19px; } .formal-head p { margin: 5px 0 0; color: var(--muted); }
.formal-disclaimer { padding: 10px 12px; border: 1px solid #d7a24c; border-left-width: 4px; border-radius: 7px; background: #fff7e8; color: #6d3e05; }
.formal-list, .formal-bind { display: grid; gap: 9px; padding: 12px 14px; border: 1px solid var(--line); border-radius: 9px; background: var(--paper); min-width: 0; }
.formal-list-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; }
.formal-empty, .archive-readonly { margin: 0; padding: 9px 11px; border: 1px dashed var(--line); border-radius: 7px; color: var(--muted); background: #fff; }
.archive-readonly { border-style: solid; border-color: #d7a24c; background: #fff7e8; color: #6d3e05; }
.link-items { list-style: none; margin: 0; padding: 0; display: grid; gap: 9px; } .link-item { display: grid; gap: 6px; padding: 10px 12px; border: 1px solid var(--line); border-radius: 8px; background: #fff; min-width: 0; }
.link-item header { display: flex; flex-wrap: wrap; gap: 7px; align-items: baseline; justify-content: space-between; } .link-item dl { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 3px 10px; margin: 0; font-size: 13px; } .link-item dt { color: var(--muted); } .link-item dd { margin: 0; min-width: 0; overflow-wrap: anywhere; }
.status-tag { padding: 1px 7px; border-radius: 5px; font-size: 12px; background: #eef5ff; color: var(--primary); }
.formal-form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(250px, 100%), 1fr)); gap: 9px; }
.formal-bind label { display: grid; gap: 4px; min-width: 0; font-size: 13px; color: var(--text); } .formal-bind select, .formal-bind input { width: 100%; min-width: 0; padding: 7px 8px; border: 1px solid var(--line); border-radius: 6px; background: #fff; color: var(--text); font-size: 13px; }
.formal-bind .button { justify-self: start; white-space: normal; text-align: left; max-width: 100%; }
.formal-bind p { margin: 0; color: var(--muted); } .options-note, .bind-policy { font-size: 12px; }
.bind-success { margin: 0; padding: 9px 11px; border: 1px solid #80b899; border-radius: 7px; background: #edf8f1; color: #155736; }
.bind-error, .links-error { margin: 0; padding: 9px 11px; border: 1px solid #dca08f; border-radius: 7px; background: #fff1ed; color: #8d2c17; } .links-error { display: grid; gap: 6px; } .links-error p { margin: 0; } .links-error .button { justify-self: start; }
.existing-warning { padding: 9px 11px; border: 1px solid #d7a24c; border-radius: 7px; background: #fff7e8; color: #6d3e05 !important; font-size: 13px; }
.formal-bind input:disabled, .formal-bind select:disabled { background: #f3f4f6; color: var(--muted); }
@media (max-width: 760px) { .link-item dl { grid-template-columns: 1fr; } .formal-links .button { white-space: normal; } }
</style>
