<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, params, errorText, isAbort } from '../../lib/api'
import { formatTime } from '../../lib/domain'
import { decisionText, kinds, labels, lanes, opposite, root, stages, usable, type Teacher, type Suggestion, type Batch, type Row, type Stage, type Task } from './model'

const props = defineProps<{ batch: Batch, initial: Stage | '', initialLane: string, initialTask: string, reasons: Record<string, string[]> }>()
const emit = defineEmits<{ changed: [] }>()
const stage = ref(props.initial)
const teacher = ref<Teacher>()
const prediction = ref('')
const teaching = ref(false)
const stopping = ref(false)
const kind = ref('')
const lane = ref(props.initialLane)
const sameBasis = ref(false)
const seed = ref('')
const list = ref<Row[]>([])
const task = ref<Task>()
const offset = ref(0)
const selected = ref<number[]>([])
const verdict = ref('')
const reason = ref('')
const notes = ref('')
const approved = ref(false)
const title = ref('')
const loading = ref(false)
const notice = ref('')
const error = ref('')
const controller = new AbortController()
const { signal } = controller
const blind = props.batch.partition === 'blind'
const base = root + '/batches/' + props.batch.id
const decisive = computed(() => ['issue','clear'].includes(verdict.value))
const closed = computed(() => ['ready','hold'].includes(task.value?.stage ?? ''))
const canLabel = computed(() => task.value?.canLabel && task.value.item.evidence?.some(usable))
const valid = computed(() => !!reason.value && (!decisive.value ||
  (canLabel.value && selected.value.length > 0 && (!task.value?.requireAll || selected.value.length===available.value.length) && (reason.value !== '同一事实直接矛盾' || new Set(selected.value.map(n => task.value?.item.evidence?.[n]?.quote)).size > 1))))
const dpo = computed(() => props.batch.partition === 'train' && approved.value && valid.value && task.value &&
  opposite(task.value.kind,task.value.item.outcome,verdict.value) && selected.value.length === task.value.item.evidence?.length)
const available = computed(() => task.value?.item.evidence?.flatMap((ev,i) => usable(ev) ? [i] : []) ?? [])
function resetApproval() {
  approved.value = sameBasis.value = false
}
const prior = computed(() => task.value?.item.prior)
const priorChoice = computed(() => {
  const name=prior.value?.toLowerCase()
  return name==='confirmed' ? 'issue' : name==='dismissed' ? 'clear' : ''
})
function prefill(s: Suggestion) {
  choose(s.verdict)
  reason.value = s.reason
  selected.value = [...s.selected]
}
function syncHistory() {
  void run(async () => {
    const stats = await api<{ imported:number, updated:number, added:number }>(base+'/feedback',{method:'POST', signal})
    await load(offset.value,task.value?.id)
    emit('changed')
    notice.value = '已同步 '+stats.imported+' 条历史意见，更新 '+stats.updated+' 个参考判定，新增 '+stats.added+' 条漏报任务。'
  })
}
function teach(single: boolean) {
  const config=teacher.value
  if (!config?.enabled || !window.confirm('将'+(single?'当前任务':'本批次剩余可标注任务')+'的原文引文发送至 '+config.host+'，分别由 '+config.model+' 和 '+config.critic+' 核对。每条两次调用，可能产生费用。确认已获该用途及调用授权？')) return
  void run(async () => {
    let n=0
    const current = task.value?.id
    teaching.value=true
    stopping.value=false
    try {
      do {
        const result = await api<{done?:boolean}>(base+'/teach',{method:'POST',body:{authorized:true,task:single ? current : ''},signal})
        if (result.done) break
        n++
        notice.value='已完成 '+n+' 条预标注'
      } while (!single && !stopping.value)
    } finally {
      teaching.value=false
      if (!signal.aborted) {
        emit('changed')
        await load(offset.value,current)
      }
    }
    notice.value = '本次完成 '+n+' 条预标注，仅作为参考。'
  })
}
async function run(action: () => Promise<void>) {
  if (loading.value) return
  loading.value = true
  notice.value = error.value = ''
  try { await action() }
  catch (err) { if (!isAbort(err)) error.value = errorText(err) }
  finally { loading.value = false }
}
function choose(key: string) {
  verdict.value = key
  const options = props.reasons[key]
  reason.value = options?.length === 1 ? options[0]! : ''
  resetApproval()
}
async function open(id?: string) {
  task.value = undefined
  selected.value = []
  title.value = notes.value = ''
  choose('')
  if (id) {
    const current=await api<Task>(root + '/tasks/' + id, { signal })
    if (current.batch !== props.batch.id) throw new Error('任务不属于当前批次，请重新选择。')
    task.value=current
    if (closed.value) selected.value=[...(current.history[0]?.selected ?? [])]
    else if (current.requireAll && current.canLabel) selected.value=[...available.value]
  }
}
async function load(start = 0, next?: string) {
  const query = params({ prediction: prediction.value, lane: lane.value, stage: stage.value, kind: kind.value, seed: seed.value, offset: start })
  const rows = await api<Row[]>(base + '/tasks' + query, { signal })
  if (!rows.length && start > 0) return load(start-30, next)
  list.value = rows
  offset.value = start
  await open(rows.slice(0,30).find(r => r.id === next)?.id ?? rows[0]?.id)
}
async function save(reopen = false) {
  const current = task.value
  if (!current || (reopen && !window.confirm('撤回本条后，相关数据集版本将失效。继续重审？'))) return
  await run(async () => {
    const pos = list.value.findIndex(r => r.id === current.id)
    const target = await api<Stage>(root + '/tasks/' + current.id + '/labels', { method: 'POST', signal,
      body: reopen ? { version: current.version, verdict: 'reopen', reason: '撤回重审' } :
        { version: current.version, verdict: verdict.value, reason: reason.value,
          notes: notes.value, selected: selected.value, approved: approved.value, sameBasis: !!dpo.value && sameBasis.value } })
    notice.value = '已记录 · ' + stages[target]
    emit('changed')
    await load(offset.value, list.value[pos+1]?.id)
  })
}
async function supplement() {
  const current = task.value
  if (!current || !title.value) return
  await run(async () => {
    const id = await api<string>(base + '/claims', { method: 'POST', signal,
      body: { title: title.value, tasks: [current.id] } })
    stage.value = 'open'
    lane.value = ''
    kind.value = 'manual'
    await load()
    await open(id)
    notice.value = '已补录主张，请核对证据后独立标注。'
    emit('changed')
  })
}
onMounted(() => run(async () => {
  if (props.batch.partition==='train') teacher.value = await api<Teacher>(root+'/teacher',{signal})
  await load(0,props.initialTask)
  if (props.initialTask && props.initialTask !== task.value?.id) await open(props.initialTask)
}))
onUnmounted(() => controller.abort())
</script>
<template>
  <div class="dc-card">
    <div class="dc-row dc-toolbar">
      <div><strong>{{ batch.groups }} 组 · {{ batch.total }} 个来源位置</strong>
        <small>　待标注 {{ batch.open }} · 可入集 {{ batch.ready }} · 已隔离 {{ batch.hold }}</small></div>
      <div class="dc-actions">
        <button v-if="!blind && !batch.external" class="button neutral small" :disabled="loading" @click="syncHistory">回收历史意见</button>
        <template v-if="teacher?.enabled">
          <button class="button neutral small" :disabled="loading || !canLabel || closed || !!task?.prediction" @click="teach(true)">预标当前条</button>
          <button v-if="!teaching" class="button neutral small" :disabled="loading || !batch.open" @click="teach(false)">批量预标</button>
          <button v-else class="dc-link" @click="stopping=true" :disabled="stopping">{{ stopping?'正在收尾':'本条完成后停止' }}</button>
        </template>
        <small v-else-if="teacher">教师预标注未启用</small>
      </div>
    </div>
    <div class="dc-row">
      <div class="dc-actions">
        <select v-model="stage" :disabled="loading" aria-label="任务状态" @change="run(() => load())">
          <option value="">全部状态</option>
          <option v-for="(label,key) in stages" :key="key" :value="key">{{ label }}（{{ batch[key] }}）</option>
        </select>
        <select v-if="!blind" v-model="lane" :disabled="loading" aria-label="工作队列" @change="run(() => load())">
          <option value="">全部队列</option>
          <template v-for="(name,key) in lanes" :key="key">
            <option v-if="key!=='blind'" :value="key">{{ name }}</option>
          </template>
        </select>
        <select v-if="!blind" v-model="kind" :disabled="loading" aria-label="任务类别" @change="run(() => load())">
          <option value="">全部类别</option>
          <option v-for="(label,key) in kinds" :key="key" :value="key" :disabled="key==='blind'">{{ label }}</option>
        </select>
        <select v-if="teacher?.enabled || batch.predicted" v-model="prediction" :disabled="loading" aria-label="预标结果" @change="run(() => load())">
          <option value="">全部预标状态</option><option value="disputed">教师分歧（{{ batch.disputed }}）</option>
          <option value="done">已预标</option><option value="none">未预标</option>
        </select>
        <button class="dc-link" :disabled="loading" @click="seed = seed ? '' : String(Date.now()); run(() => load())">{{ seed ? '恢复原序' : '随机抽查' }}</button>
      </div>
      <button class="dc-link" :disabled="loading" @click="run(() => load(offset, task?.id))">刷新队列</button>
    </div>
    <p v-if="error" role="alert" class="dc-error">{{ error }}</p>
    <p v-if="notice || loading" role="status" class="dc-notice">{{ teaching ? (notice || '正在预标注…') : loading ? '读取中…' : notice }}</p>
    <div v-if="list.length" class="dc-desk">
      <aside>
        <div class="dc-queue">
          <button v-for="r in list.slice(0,30)" :key="r.id" :disabled="loading" :aria-current="task?.id===r.id ? 'true' : undefined" @click="run(() => open(r.id))">
            <small>#{{ r.ordinal+1 }} · {{ kinds[r.kind] }} · {{ stages[r.stage] }} · {{ lanes[r.lane] }}</small>
            <b>{{ r.title || r.rule || '待核事项' }}</b>
            <small v-if="r.group">{{ r.group }}</small>
            <small v-if="r.disputed!=null">{{ r.disputed?'教师分歧':'已预标' }}</small>
            <small v-if="r.prior">已有复核 · {{ decisionText(r.prior) }}</small>
          </button>
        </div>
        <div class="dc-row">
          <button class="dc-link" :disabled="loading || !offset" @click="run(() => load(offset-30))">上页</button>
          <span>{{ offset/30+1 }}</span>
          <button class="dc-link" :disabled="loading || list.length<=30" @click="run(() => load(offset+30))">下页</button>
        </div>
      </aside>
      <article v-if="task">
        <div class="dc-line"><span class="dc-pill">{{ stages[task.stage] }}</span><small>{{ task.item.rule }} · 版本 {{ task.version }}</small></div>
        <h3>{{ task.item.title || task.item.rule || '核对本项记录' }}</h3>
        <p v-if="blind" class="dc-tip">独立盲审 · 仅依据已提供的原文核对事实关系，不推断原件遗漏。{{ task.requireAll ? '确认或排除问题时须核对全部字段。' : '' }}</p>
        <p v-else-if="task.requireAll && task.canLabel" class="dc-tip">请判断结果记录能否支持报载符合情况。已选中可用的六个字段，报载结论仍需核验。</p>
        <p v-else-if="task.item.outcome==='unlabeled'" class="dc-tip">请核对本来源中的对象、事实和反证，独立确认或排除问题。证据不足时可选择待核。</p>
        <div v-else class="dc-prediction">
          <b>原审核 · {{ decisionText(task.item.outcome) }}</b>
          <p>{{ task.item.message || '未附判断说明' }}</p>
          <p v-if="prior">历史人工意见 · {{ decisionText(prior) }}（仅供参考）</p>
        </div>
        <p v-if="task.item.ref" class="dc-ref"><small :title="task.item.digest">来源 · {{ task.item.ref }}　{{ task.item.digest?.slice(0,12) }}</small></p>
        <details v-if="task.feedback?.length">
          <summary>历史人工意见（{{ task.feedback.length }}）</summary>
          <p v-for="f in task.feedback" :key="f.revision">{{ formatTime(f.at) }} · {{ decisionText(f.decision) }} · {{ f.remark || '无补充说明' }}</p>
          <button v-if="priorChoice && canLabel && !closed" class="dc-link" @click="choose(priorChoice)">带入最新判断方向，待核依据</button>
        </details>
        <details v-if="task.prediction" :open="task.prediction.disputed">
          <summary>{{ task.prediction.disputed?'两次核查有分歧，请独立裁决':'两次核查一致，查看建议' }}</summary>
          <div v-for="(s,i) in [task.prediction.first,task.prediction.second]" :key="i" class="dc-prediction">
            <b>{{ i ? '反证核查 · '+task.prediction.critic : '独立判断 · '+task.prediction.model }}</b>
            <p>{{ labels[s.verdict] }} · {{ s.reason }}　{{ s.selected.map(n=>'E'+(n+1)).join('、') }}</p>
            <button v-if="!closed" class="dc-link" @click="prefill(s)">带入建议并核对</button>
          </div>
        </details>
        <div class="dc-line"><h4>核对证据与反证</h4><small>已选 {{ selected.length }} 项</small>
          <button v-if="!closed && !task.locked && available.length>1" class="dc-link" @click="selected = selected.length === available.length ? [] : [...available]; resetApproval()">{{ selected.length === available.length ? '清空' : '全选有效引文' }}</button></div>
        <div class="dc-evidence">
          <label v-for="(ev,i) in task.item.evidence" :key="i" :class="{ chosen: selected.includes(i) }">
            <span class="dc-line">
              <input v-model="selected" :value="i" type="checkbox" :disabled="!usable(ev) || closed || task.locked" @change="resetApproval">
              <b>E{{ i+1 }}</b><small>{{ ev.attachment==='filing_form'?'备案表 · ':ev.attachment==='classification_report'?'定级报告 · ':'' }}{{ ev.location }} {{ ev.pages?.length ? '物理页 '+ev.pages.join('、') : '' }}</small>
            </span>
            <span>{{ ev.quote || '未交付可引用的原文' }}</span>
            <small v-if="!usable(ev)">定位、引文或核验状态不足，不能入集 {{ ev.status }}</small>
          </label>
        </div>
        <p v-if="!canLabel" class="dc-tip">本项缺少可独立核验的原文或属于范围记录，请保留缺口或提交复核。</p>
        <details v-if="task.history.length" :open="task.stage==='arbitrate' || closed">
          <summary>标注历史（{{ task.history.length }}）</summary>
          <p v-for="h in task.history" :key="h.version">V{{ h.version }} · {{ formatTime(h.at) }} · {{ labels[h.verdict] }} · {{ h.reason }} {{ h.selected.map(n => 'E'+(n+1)).join('、') }} {{ h.notes }}</p>
        </details>
        <p v-if="task.locked" class="dc-tip">你已参与本轮审核，请由另一位系统管理员独立处理。</p>
        <button v-else-if="closed" class="button neutral small" :disabled="loading" @click="save(true)">撤回并重新标注</button>
        <form v-else @submit.prevent="save()">
          <h4>专家判定</h4>
          <div class="dc-actions">
            <template v-for="(label,key) in labels" :key="key">
              <button v-if="key!=='reopen'" type="button" class="dc-choice" :aria-pressed="key===verdict"
                :disabled="loading || (['issue','clear'].includes(key) && !canLabel)" @click="choose(key)">{{ label }}</button>
            </template>
          </div>
          <select v-if="verdict" v-model="reason" required aria-label="判断依据" @change="resetApproval">
            <option value="" disabled>请选择判断依据</option>
            <option v-for="option in reasons[verdict]" :key="option">{{ option }}</option>
          </select>
          <textarea v-model.trim="notes" aria-label="内部备注" placeholder="补充说明、反证或待核内容（仅内部留存）" rows="2" maxlength="1000"></textarea>
          <label v-if="decisive" class="dc-check"><input v-model="approved" type="checkbox" @change="sameBasis=false">
            已核实对象、适用范围和反证，所选原文足以独立判断，允许按原文入集。</label>
          <label v-if="dpo" class="dc-check"><input v-model="sameBasis" type="checkbox">
            机器与专家依据完全相同，已核实相反判定，可生成 DPO 偏好对。</label>
          <small v-if="decisive && !valid">请选择依据及对应引文。直接矛盾至少选择两条不同的引文。</small>
          <div class="dc-actions"><button class="button primary" :disabled="!valid || loading">保存并继续</button>
            <small>{{ blind ? '独立二审，意见不一致时仲裁' : approved ? '仅对应本条主张' : '不进入训练或评测集' }}</small></div>
        </form>
        <details v-if="!blind && available.length && task.kind!=='manual'"><summary>基于此处证据补录漏报</summary>
          <form @submit.prevent="supplement">
            <input v-model.trim="title" maxlength="180" required placeholder="填写遗漏的独立主张" aria-label="补录主张">
            <button class="button neutral small" :disabled="loading || !title">生成补录任务</button>
          </form>
        </details>
      </article>
    </div>
    <p v-else-if="!loading && !error" class="dc-empty">该队列暂无任务，可在上方切换状态或批次。</p>
  </div>
</template>
