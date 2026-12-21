<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { automatic, batchPart, saveBatch, type Batch } from './batch'
import { inactiveFields, proofIDs, type Guide, type Values } from './fields'
import {
  activate, addReference, backup, checkpoint, fileLimit, identity, openVersion,
  prepareShare, receiveShare, references, removeReference, removeVersion, rescue, restoreBackup,
  validity, versions, type Reference,
} from './library'
import { selectedChanges, selectedFields } from './librarySelection'

const props = defineProps<{
  owner: string; batch: Batch; guides: Guide[]; values: Values; unreadable?: boolean
}>()
const emit = defineEmits<{ restore: [batch: Batch]; apply: [values: Values] }>()
const tabs = { history: '草稿版本', share: '离线协作', company: '企业资料', region: '地区模板' }
type Tab = keyof typeof tabs
type Version = ReturnType<typeof versions>[number]

const tab = ref<Tab>('history')
const records = shallowRef<Version[]>([])
const shelf = shallowRef<Reference[]>([])
const active = ref('')
const account = ref('')
const error = ref('')
const message = ref('')
const label = ref('')
const version = ref('')
const expires = ref('')
const notes = ref('')
const recipient = ref('')
const checked = ref<string[]>([])
const query = ref('')
const deleting = ref('')
const preview = shallowRef<{ source: string; batch: Batch }>()
const comparison = shallowRef<{ source: string; values: Values; reference?: Reference }>()
const accepted = ref<string[]>([])
const done = ref<number[]>([])
let generation = 0

const localSize = computed(() => new Blob([saveBatch(props.batch)]).size)
const region = computed(() => shelf.value.find(item => item.kind === 'region' &&
  item.id === active.value && validity(item.expires) !== '已过期'))
const subject = computed(() => props.batch.objects[props.batch.selected])
const entries = computed(() => shelf.value.filter(item => item.kind === tab.value))
const expired = computed(() => shelf.value.filter(item => validity(item.expires) === '已过期'))
const expiring = computed(() => shelf.value.filter(item =>
  ['今天到期', '即将到期'].includes(validity(item.expires))))
const fields = computed(() => {
  const hidden = inactiveFields(props.guides, props.values)
  return props.guides.filter(({ fieldId }) => !automatic.test(fieldId) &&
    !proofIDs.includes(fieldId) && !hidden.has(fieldId) && props.values[fieldId]?.trim() &&
    !batchPart(props.batch, fieldId).pending[fieldId])
})
const shown = computed(() => fields.value.filter(({ section }) => section.includes(query.value.trim())))
const changes = computed(() => {
  const source = comparison.value?.values ?? {}
  return props.guides.filter(({ fieldId }) => Object.hasOwn(source, fieldId) &&
    source[fieldId] !== props.values[fieldId])
})

/**
 * 用途 在用户离开当前核对或切换账号时清除候选，忽略迟到文件。
 * 参数 无。
 * 返回值 无。
 */
function cancelPreview() {
  generation++
  preview.value = undefined
  comparison.value = undefined
  accepted.value = []
  deleting.value = ''
  error.value = ''
  message.value = ''
}

/**
 * 用途 统一展示存储、读取和文件校验失败。
 * 参数 problem 为操作抛出的异常。
 * 返回值 无。
 */
function report(problem: unknown) {
  error.value = problem instanceof Error && !(problem instanceof DOMException) &&
    !(problem instanceof SyntaxError) ? problem.message : '无法读取文件或本机记录，请检查浏览器权限'
}

/**
 * 用途 刷新本机版本记录和资料，互不影响可用部分。
 * 参数 无。
 * 返回值 无。
 */
function reload() {
  records.value = []
  shelf.value = []
  active.value = ''
  account.value = ''
  try {
    account.value = identity(props.owner).account
    records.value = versions(props.owner)
  } catch (problem) {
    report(problem)
  }
  try {
    const data = references(props.owner, props.guides)
    shelf.value = data.items
    active.value = data.active
  } catch (problem) {
    report(problem)
  }
}

/**
 * 用途 进入新分区时清除旧资料与选择，防止跨账号、跨任务带入。
 * 参数 next 为目标分区。
 * 返回值 无。
 */
function switchTab(next: Tab) {
  cancelPreview()
  tab.value = next
  checked.value = []
  query.value = ''
  recipient.value = ''
  label.value = ''
  version.value = ''
  expires.value = ''
  notes.value = ''
}

/**
 * 用途 响应另一标签页对版本或资料的修改，停止过期预览。
 * 参数 event 为同源浏览器的存储变化。
 * 返回值 无。
 */
function onStorage(event: StorageEvent) {
  if (event.key && event.key !== props.owner && !event.key.startsWith(props.owner + '.')) return
  cancelPreview()
  reload()
  message.value = '其他标签页更新了本机记录，请重新核对。'
}

watch(() => props.owner, () => {
  switchTab('history')
  done.value = []
  reload()
}, { immediate: true, flush: 'sync' })
watch(active, () => { done.value = [] })
watch([subject, () => subject.value?.current], () => {
  switchTab(tab.value)
  done.value = []
})
onMounted(() => {
  window.addEventListener('storage', onStorage)
})
onScopeDispose(() => {
  generation++
  if (typeof window !== 'undefined') window.removeEventListener('storage', onStorage)
})

/**
 * 用途 执行一次用户操作，失败时保留填写项便于纠正。
 * 参数 work 为同步操作，notice 为成功时展示的信息。
 * 返回值 无。
 */
function perform(work: () => void, notice = '') {
  error.value = ''
  message.value = ''
  try {
    work()
    if (notice) {
      reload()
      message.value = notice
      deleting.value = ''
    }
  } catch (problem) {
    report(problem)
  }
}

/**
 * 用途 创建明确命名的本机快照。
 * 参数 无。
 * 返回值 无。
 */
function keepVersion() {
  perform(() => {
    checkpoint(props.owner, props.batch, label.value.trim() || '手动保存')
    label.value = ''
  }, '已保存本机版本')
}

/**
 * 用途 在本机生成明文备份、故障原记录或已授权栏位分工包，不发送请求。
 * 参数 share 表示仅导出用户勾选的文字字段。
 * 返回值 无。
 */
function download(share: boolean) {
  perform(() => {
    if (share && checked.value.some(id => !fields.value.some(item => item.fieldId === id))) {
      throw new Error('选中的内容已变化，请重新选择')
    }
    const raw = props.unreadable ? rescue(props.owner) : share
      ? prepareShare(props.owner, recipient.value, checked.value, props.values, props.guides)
      : backup(props.owner, props.batch)
    const link = document.createElement('a')
    link.download = props.unreadable ? '损坏草稿原始记录-仅供排查.json'
      : share ? '备案协作分工包.json' : '备案整批草稿备份.json'
    link.href = URL.createObjectURL(new Blob([raw], { type: 'application/json' }))
    try {
      link.click()
    } finally {
      window.setTimeout(() => URL.revokeObjectURL(link.href), 1000)
    }
  })
}

/**
 * 用途 仅读取用户选中的文件，先展示恢复范围或差异，操作过期后不再处理。
 * 参数 event 为本机文件选择事件，share 表示读取协作分工包。
 * 返回值 文件读取及候选展示完成的承诺，不写入草稿。
 */
async function loadFile(event: Event, share: boolean) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  cancelPreview()
  const current = generation
  try {
    if (!file.size || file.size > fileLimit) throw new Error('请选择不超过 32 MiB 的有效 JSON 文件')
    const raw = await file.text()
    if (current !== generation) return
    if (share) {
      const result = receiveShare(props.owner, raw, props.guides)
      comparison.value = { source: '分工包 · 自报账号 ' + result.sender, values: result.values }
    } else {
      preview.value = { source: file.name, batch: restoreBackup(props.owner, raw, props.guides) }
    }
  } catch (problem) {
    if (current === generation) report(problem)
  }
}

/**
 * 用途 保存企业资料或地区新版本，只有已勾选的文字可以随说明保留。
 * 参数 无。
 * 返回值 无。
 */
function keepReference() {
  perform(() => {
    if (tab.value !== 'company' && tab.value !== 'region') return
    const values = checked.value.length
      ? selectedFields(checked.value, props.values, props.guides) : {}
    addReference(props.owner, {
      kind: tab.value, label: label.value, version: version.value,
      expires: expires.value, notes: notes.value.trim(), values,
    }, props.guides)
    switchTab(tab.value)
  }, '已保存独立版本')
}

/**
 * 用途 把用户核实后的差异交给工作台统一处理，过期资料不可复用。
 * 参数 无。
 * 返回值 无，未选择或条件失效时保留对比。
 */
function apply() {
  perform(() => {
    const result = comparison.value
    if (!result) return
    if (result.reference && validity(result.reference.expires) === '已过期') {
      throw new Error('资料已过期，请核对并建立新版本')
    }
    const changes = selectedChanges(accepted.value, result.values, props.values, props.guides)
    if (!Object.keys(changes).length) throw new Error('已选内容与当前填写一致')
    emit('apply', changes)
  })
}

/**
 * 用途 显示整批当前内容及风险规模，避免把恢复误作局部合并。
 * 参数 batch 为对比中的整批材料。
 * 返回值 对象数、数据表数及未解决的核对数。
 */
function summary(batch: Batch) {
  const sheets = batch.objects.flatMap(item => item.sheets)
  const risks = [batch.shared, ...batch.objects, ...sheets]
    .reduce((total, page) => total + Object.keys(page.pending).length, 0)
  return batch.objects.length + ' 个对象 · ' + sheets.length + ' 张表六 · ' + risks + ' 项待核对'
}
</script>

<template>
  <section v-if="unreadable" class="library">
    <h2>本机草稿无法读取</h2>
    <p>当前账号和单位的原始记录可能损坏。请先下载原始记录，
      再确认是否清空当前批次。清空后可从仍保留的本机版本或已有完整备份恢复。</p>
    <p class="warning">原始记录含敏感明文，仅供人工排查，不能直接导入。
      图片索引无法识别或图片丢失时，文件可能不含全部证明图。</p>
    <p v-if="error" class="error-message" role="alert">{{ error }}</p>
    <div class="row">
      <button type="button" class="button primary" @click="download(false)">下载损坏草稿原始记录</button>
    </div>
  </section>
  <section v-else class="library">
    <h2>本机草稿与资料</h2>
    <p>仅存于此浏览器的当前账号和单位，不自动发送给 AI。清理浏览器前请下载整批备份。</p>
    <div class="row tabs" role="group" aria-label="本机资料分区">
      <button v-for="(title, id) in tabs" :key="id" type="button" :aria-pressed="id === tab"
        @click="switchTab(id)">{{ title }}</button>
    </div>
    <p v-if="expired.length || expiring.length" class="warning">
      {{ expired.length }} 份资料或模板已过期，{{ expiring.length }} 份将在 30 天内到期。
      请核对后建立新版本。
    </p>
    <details v-if="region" class="region" :open="tab === 'region'">
      <summary>当前地区参考 · {{ region.label }} · {{ region.version }} · 仅作补充</summary>
      <p>逐项核对本地要求，勾选仅本次打开面板有效。</p>
      <label v-for="(line, i) in region.notes.split('\n').filter(line => line.trim())" :key="i"
        class="choice">
        <input v-model="done" type="checkbox" :value="i">{{ line }}
      </label>
      <button v-if="Object.keys(region.values).length && !comparison && !preview"
        type="button" class="text-action"
        @click="comparison = { source: region.label + ' · ' + region.version, values: region.values,
          reference: region }">核对模板预填值</button>
    </details>
    <div aria-live="polite">
      <p v-if="error" role="alert" class="error-message">{{ error }}</p>
      <p v-else-if="message">{{ message }}</p>
    </div>

    <template v-if="preview">
      <h3>整批恢复 · {{ preview.source }}</h3>
      <p>当前草稿　{{ summary(batch) }}</p>
      <p>待恢复稿　{{ summary(preview.batch) }}</p>
      <ol class="scroll">
        <li v-for="(obj, i) in preview.batch.objects" :key="i">
          {{ obj.values.form_t2_01_system_name || obj.values.report_title_name || '未命名对象' }}
          · {{ obj.sheets.length }} 张表六
          <span v-if="obj.wordDetails"> · {{ Object.keys(obj.wordDetails).length }} 项 Word 附加内容</span>
        </li>
      </ol>
      <p class="warning">恢复会替换整批材料、证明图、Word 附加内容及核对记录。请先确认文件来源与对象范围。</p>
      <div class="row">
        <button type="button" class="button neutral" @click="cancelPreview">取消</button>
        <button type="button" class="button primary" @click="emit('restore', preview.batch)">
          确认整批恢复
        </button>
      </div>
    </template>

    <template v-else-if="comparison">
      <h3>核对差异 · {{ comparison.source }}</h3>
      <p>封面和表一由整批共享。其他字段仅写入对象 {{ batch.selected + 1 }} 及其当前表六
        {{ (batch.objects[batch.selected]?.current ?? 0) + 1 }}。未勾选的值保持不变。</p>
      <p v-if="!comparison.reference" class="warning">离线文件无法验证发件人身份，请先核实来源及内容。</p>
      <div v-if="changes.length" class="scroll">
        <label v-for="field in changes" :key="field.fieldId" class="choice diff">
          <input v-model="accepted" type="checkbox" :value="field.fieldId">
          <span>
            <strong>{{ field.section }}</strong>
            <span class="before">当前　{{ values[field.fieldId] || '未填写' }}</span>
            <span>候选　{{ comparison.values[field.fieldId] }}</span>
          </span>
        </label>
      </div>
      <p v-else>全部文字与当前填写一致。</p>
      <div class="row">
        <button type="button" class="button neutral" @click="cancelPreview">返回</button>
        <button type="button" class="button primary" :disabled="!accepted.length" @click="apply">
          采纳已核对的 {{ accepted.length }} 项
        </button>
      </div>
    </template>

    <template v-else-if="tab === 'history'">
      <p>{{ summary(batch) }} · 整批约 {{ Math.ceil(localSize / 1024) }} KiB</p>
      <p class="warning">备份含全部对象、证明图和待核对标记，不含历史版本和资料库。
        文件为明文，含敏感信息，请妥善保管。</p>
      <div class="row">
        <button type="button" class="button primary" @click="download(false)">下载整批备份</button>
        <label class="file">导入备份
          <input type="file" accept=".json,application/json" @change="loadFile($event, false)">
        </label>
      </div>
      <h3>本机版本 · {{ records.length }} / 20</h3>
      <p>保留最近 20 份，超过时移除最早一份。选择修改前的版本可撤销整批改动。</p>
      <div class="row">
        <input v-model="label" class="grow" maxlength="80" aria-label="版本名称"
          placeholder="版本名称，例如提交复核前">
        <button type="button" class="button neutral" @click="keepVersion">保存版本</button>
      </div>
      <div class="scroll">
        <article v-for="record in records" :key="record.id">
          <div class="row">
            <strong class="grow">{{ record.label }}</strong>
            <small>{{ new Date(record.time).toLocaleString() }}</small>
            <button class="text-action" type="button" @click="perform(() => {
              preview = { source: record.label, batch: openVersion(owner, record, guides) }
            })">查看并恢复</button>
            <button class="text-action" type="button" @click="deleting = record.id">删除</button>
          </div>
          <div v-if="deleting === record.id" class="row">
            删除此版本后无法恢复。
            <button type="button" class="button neutral" @click="deleting = ''">取消</button>
            <button type="button" class="button danger"
              @click="perform(() => removeVersion(owner, record), '已删除本机版本')">确认删除</button>
          </div>
        </article>
      </div>
    </template>

    <template v-else>
      <template v-if="tab === 'share'">
        <h3>同单位离线分工 · 我的账号编号 {{ account }}</h3>
        <p>选择分工内容并下载，交给同单位收件人复核。对方补充后可用你的账号编号回传分工包。</p>
        <p class="warning">文件为明文，账号编号仅用于核对归属。请检查电话、证件及系统信息，
          确认有权共享并使用安全渠道传递。</p>
        <label class="file">接收分工包
          <input type="file" accept=".json,application/json" @change="loadFile($event, true)">
        </label>
        <label>收件账号编号
          <input v-model="recipient" maxlength="128" placeholder="请向同单位收件人确认编号">
        </label>
      </template>

      <template v-else>
        <p v-if="tab === 'region'">地区模板只能补充本机要求和预填值，不能更改官方 Word 模板、
          政策或平台核对规则。切换后可逐项核对清单。</p>
        <p v-else>按资料来源和版本留存说明及可复用栏位。过期资料仅供查阅。</p>
        <div v-if="entries.length" class="scroll">
          <article v-for="item in entries" :key="item.id">
            <div class="row">
              <strong class="grow">{{ item.label }} · {{ item.version }}</strong>
              <span :class="{ warning: item.expires && validity(item.expires) !== '有效' }">
                {{ item.expires }} {{ validity(item.expires) }}
              </span>
            </div>
            <p class="notes">{{ item.notes }}</p>
            <div class="row">
              <button v-if="tab === 'region'" type="button" class="text-action"
                :disabled="item.id !== active && validity(item.expires) === '已过期'"
                @click="perform(() => activate(owner, item.id === active ? '' : item.id, guides),
                  '已更新本机地区参考')">
                {{ item.id === active ? '停用此版本' : '切换到此版本' }}
              </button>
              <button v-if="Object.keys(item.values).length" type="button" class="text-action"
                :disabled="validity(item.expires) === '已过期' || (tab === 'region' && item.id !== active)"
                @click="comparison = { source: item.label + ' · ' + item.version,
                  values: item.values, reference: item }">
                核对 {{ Object.keys(item.values).length }} 项预填值
              </button>
              <button class="text-action" type="button" @click="deleting = item.id">删除</button>
            </div>
            <div v-if="deleting === item.id" class="row">
              删除此资料后无法恢复。
              <button type="button" class="button neutral" @click="deleting = ''">取消</button>
              <button type="button" class="button danger"
                @click="perform(() => removeReference(owner, item.id, guides), '已删除本机资料')">
                确认删除
              </button>
            </div>
          </article>
        </div>
        <h3>新增{{ tabs[tab] }}版本</h3>
        <div class="row">
          <label class="grow">{{ tab === 'region' ? '地区' : '资料名称' }}
            <input v-model="label" maxlength="80">
          </label>
          <label>版本 <input v-model="version" maxlength="40"></label>
          <label>有效期至（选填）<input v-model="expires" type="date"></label>
        </div>
        <label>{{ tab === 'region' ? '补充要求清单，每行一项' : '资料来源与说明' }}
          <textarea v-model="notes" maxlength="4000" rows="3"></textarea>
        </label>
      </template>

      <details class="picker" :open="tab === 'share'">
        <summary>选择当前填写的文字 · 已选 {{ checked.length }} 项</summary>
        <p>仅展示当前适用的已填文字，排除证明图、自动编号和待核对栏位。</p>
        <input v-model="query" aria-label="筛选文字栏位" placeholder="搜索栏位名称">
        <div class="scroll">
          <label v-for="item in shown" :key="item.fieldId" class="choice">
            <input v-model="checked" type="checkbox" :value="item.fieldId">
            <span><strong>{{ item.section }}</strong>　{{ values[item.fieldId] }}</span>
          </label>
          <p v-if="!shown.length">当前没有匹配的可选文字。</p>
        </div>
      </details>
      <div class="row">
        <button v-if="tab === 'share'" class="button primary" type="button"
          :disabled="!recipient.trim() || !checked.length" @click="download(true)">下载已选分工包</button>
        <button v-else class="button primary" type="button" :disabled="!label.trim() || !version.trim()"
          @click="keepReference">保存{{ tabs[tab] }}</button>
      </div>
    </template>
  </section>
</template>

<style scoped>
.library { display: grid; gap: 12px; font-size: 14px; line-height: 1.65; overflow-wrap: anywhere; }
.library > * { min-width: 0; }
h2, h3, p, ol { margin: 0; }
h2 { font-size: 18px; padding-right: 35px; color: var(--primary); }
h3 { font-size: 15px; }
p, small, .before { color: var(--muted); font-size: 13px; }
.warning { color: #8a450a; }
.error-message { color: #b42318; }
.row { display: flex; gap: 9px; align-items: center; flex-wrap: wrap; }
.row > *, label { max-width: 100%; min-width: 0; }
.grow { flex: 1 1 155px; }
.tabs button {
  background: var(--paper); border: 1px solid var(--line); border-radius: 6px;
  padding: 6px 12px; color: var(--primary); cursor: pointer;
}
.tabs button[aria-pressed="true"] { color: white; background: var(--primary); }
article { padding: 9px 0; border-top: 1px solid var(--line); }
.scroll { max-height: min(36dvh, 350px); overflow: auto; }
input, textarea { min-width: 0; width: 100%; background: var(--paper); }
.file { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; }
input[type=file] { max-width: 100%; width: 235px; }
.choice { display: flex; align-items: baseline; padding: 6px 0; gap: 8px; cursor: pointer; }
.choice input { flex: none; width: 15px; height: 15px; min-height: 0; accent-color: var(--primary); }
.diff + .diff { border-top: 1px solid var(--line); }
.diff span, .notes { display: block; white-space: pre-wrap; }
.region, .picker { padding: 10px 12px; border: 1px solid var(--line); border-radius: 8px; }
.region { background: var(--c-primary-50); }
summary { cursor: pointer; font-weight: 600; }
details p { margin: 7px 0; }
</style>
