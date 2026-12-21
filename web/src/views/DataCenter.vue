<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Database, Download, ExternalLink, RefreshCw, Search, ShieldCheck } from '@lucide/vue'
import { api, errorText, isAbort, params } from '../lib/api'
import { formatTime } from '../lib/domain'
import { annotationPath, kinds, lanes, partitions, type Member, reviewPath, root, type Batch, type Release, type Source, type Stage } from '../features/dataset/model'

const tabs = ['数据概览', '材料与生产', '专家标注', '数据质量', '数据集版本'] as const
type Tab = typeof tabs[number]
const tab = ref<Tab>('数据概览')
const loading = ref(false)
const error = ref('')
const notice = ref('')
const batches = ref<Batch[]>([])
const releases = ref<Release[]>([])
const trace = ref<Release>()
const members = ref<Member[]>([])
const line = ref(1)
const sources = ref<Source[]>([])
const chosen = ref<string[]>([])
const importMode = ref('pack')
const importTitle = ref('本地复核')
const external = computed(() => active.value.filter(b => b.external))
function importLocal(event: Event) {
  const body = new FormData(event.target as HTMLFormElement)
  if (!window.confirm('请确认已取得原文使用授权，并核对来源、用途及同源分区。导入后仅创建待标注任务。')) return
  body.set('authorized','true')
  void run(async () => {
    const ids = await api<string[]>(root + '/imports', {method:'POST', body, signal})
    await refresh()
    batchID.value = ids[0]!
    tab.value = '数据概览'
    notice.value = '已接入 ' + ids.length + ' 个批次，重复内容沿用原批次。'
  })
}
const part = ref<Batch['partition']>('train')
const keyword = ref('')
const kind = ref('')
const start = ref(0)
const batchID = ref('')
const controller = new AbortController()
const { signal } = controller
const active = computed(() => batches.value.filter(b => !b.revoked))
const current = computed(() => active.value.find(b => b.id === batchID.value))
const sum = (key: Stage | 'total') => active.value.reduce((n, b) => n + b[key], 0)
const metrics = computed(() => [
  ['有效批次', active.value.length, '数据概览'], ['待标注', sum('open'), '专家标注'],
  ['二审与仲裁', sum('second') + sum('arbitrate'), '数据质量'], ['可入集', sum('ready'), '数据集版本'],
] as const)

async function run(action: () => Promise<void>) {
  if (loading.value) return
  loading.value = true
  notice.value = error.value = ''
  try { await action() }
  catch (err) { if (!isAbort(err)) error.value = errorText(err) }
  finally { loading.value = false }
}

async function loadSources(page: number) {
  const items = await api<Source[]>(root + '/sources' + params({ kind: kind.value, offset: page, q: keyword.value }), { signal })
  sources.value = items
  chosen.value = []
  start.value = page
}
async function refresh() {
  const [rows, versions] = await Promise.all([
    api<Batch[]>(root + '/batches', { signal }),
    api<Release[]>(root + '/releases', { signal }),
  ])
  batches.value = rows
  releases.value = versions
  if (!versions.some(v => v.active && v.id === trace.value?.id)) trace.value = undefined
  if (!current.value) batchID.value = active.value[0]?.id ?? ''
}
function locate(version: Release, n = 1) {
  if (!Number.isInteger(n) || n < 1 || n > version.total) return
  void run(async () => {
    members.value = await api<Member[]>(root + '/releases/' + version.id + '/members' + params({ offset: n-1 }), { signal })
    trace.value = version
    line.value = n
    if (!members.value.length) await refresh()
  })
}
function inspect(member: Member) {
  const b = active.value.find(item => item.id === member.batch)
  if (b) desk(b, 'ready', '', member.task)
}
function change(next: Tab) {
  if (next === '专家标注') {
    location.assign(annotationPath())
    return
  }
  void run(async () => {
    if (next === '材料与生产') await loadSources(0)
    await refresh()
    tab.value = next
  })
}
function desk(b: Batch, filter: Stage | '' = 'open', workLane = '', id = '') {
  if (b.revoked || loading.value) return
  location.assign(annotationPath(b.id, filter, workLane, id))
}

async function produce() {
  const items = sources.value.filter(s => chosen.value.includes(s.kind + s.job) && !s.batch)
  if (!items.length || !window.confirm('将选中的 ' + items.length + ' 个审核批次加入' + partitions[part.value] +
    '。本平台保留未脱敏的原文。请确认已取得原文用于该用途的授权，并已核对同一系统的历年、修订和关联材料属于同一分区。此操作不会重新调用模型。')) return
  await run(async () => {
    let done = 0
    try {
      for (const row of items) {
        batchID.value = await api<string>(root + '/batches', { method: 'POST', body: {
          job: row.job, kind: row.kind, partition: part.value, authorized: true,
        }, signal })
        done++
        notice.value = '已接入 ' + done + ' / ' + items.length + ' 个批次'
      }
    } finally {
      await refresh()
      await loadSources(start.value)
    }
    tab.value = '数据概览'
  })
}
function revoke(b: Batch) {
  if (!window.confirm('撤回「' + b.title + '」的数据使用授权？该批次将停止标注和下载，历史记录保留。')) return
  void run(async () => {
    await api(root + '/batches/' + b.id + '/revoke', { method: 'POST', body: { confirmed: true }, signal })
    await refresh()
    notice.value = '已撤回，请同步处置此前下载的副本。'
  })
}
function publish(format: string) {
  const b = current.value
  if (!b || !window.confirm('版本中将保留所选证据原文，可能含敏感信息。确认本批次具备原文导出授权，且已核对数据分区？将冻结符合条件的 ' + format.toUpperCase() + ' 样本。')) return
  void run(async () => {
    await api(root + '/batches/' + b.id + '/releases', { method: 'POST', body: { format, authorized: true }, signal })
    await refresh()
    notice.value = '版本已冻结，相同内容沿用已有版本。'
  })
}
onMounted(() => {
  if (new URLSearchParams(location.search).get('desk') === '1') {
    location.replace(annotationPath())
    return
  }
  void run(refresh)
})
onUnmounted(() => controller.abort())
</script>

<template>
  <section class="dc" aria-labelledby="dc-title">
    <header class="dc-top">
      <div class="dc-brand"><span><Database :size="22" /></span><div>
        <h2 id="dc-title">AI 数据中心</h2><p>报告审核与备案预审 · 专家标注与数据集管理</p>
      </div></div>
      <div class="dc-actions">
        <RouterLink to="/system/benchmark-samples">备案纠偏样本 <ExternalLink :size="13" /></RouterLink>
        <button class="button neutral small" :disabled="loading" @click="change(tab)"><RefreshCw :size="14" /> 刷新</button>
        <button v-if="tab !== '材料与生产'" class="button primary small" :disabled="loading" @click="change('材料与生产')">接入审核结果</button>
      </div>
    </header>
    <nav class="dc-tabs" aria-label="AI 数据中心">
      <button v-for="name in tabs" :key="name" :disabled="loading" :aria-current="tab === name ? 'page' : undefined" @click="change(name)">{{ name }}</button>
    </nav>
    <p v-if="error" class="dc-error" role="alert">{{ error }}</p>
    <p v-if="notice || loading" class="dc-notice" role="status">{{ loading ? '正在处理…' : notice }}</p>

    <template v-if="tab === '数据概览' || tab === '数据质量'">
      <div v-if="tab==='数据概览' && external.length" class="dc-card">
        <div class="dc-row"><h3>本地复核 · {{ external.reduce((n,b) => n+b.groups,0) }} 组</h3>
          <small>同组原文按来源分别判定，保存后自动继续</small></div>
        <div class="dc-trials">
          <div v-for="b in external" :key="b.id" class="dc-trial">
            <strong>{{ b.title }}</strong>
            <p>{{ b.groups }} 组 · {{ b.total }} 个来源位置 · 待标注 {{ b.open }}</p>
            <progress :max="b.total" :value="b.total-b.open"></progress>
            <button class="button primary small" @click="desk(b,b.open?'open':'')">{{ b.open ? '继续标注' : '查看记录' }}</button>
          </div>
        </div>
      </div>
      <div class="dc-metrics">
        <button v-for="[name, count, page] in metrics" :key="name" :disabled="loading" @click="change(page)">
          <span>{{ name }}</span><strong>{{ count }}</strong>
        </button>
      </div>
      <div class="dc-card">
        <div class="dc-row"><h3>{{ tab === '数据概览' ? '生产批次' : '质量复核' }}</h3>
          <small>共 {{ sum('total') }} 个任务 · 已隔离 {{ sum('hold') }} 个</small></div>
        <p v-if="tab === '数据质量'" class="dc-tip">选择数字查看对应队列。未执行、缺证、解析错误及未经专家确认的判定均不能入集。盲审分歧由第三人仲裁。</p>
        <div v-if="tab==='数据质量' && active.length" class="dc-scroll">
          <table><thead><tr><th>有效批次</th><th>已有人工意见</th><th>专家裁决</th><th>待补证</th><th>覆盖抽查</th><th>入集确认 / 排除</th><th>偏好对候选</th></tr></thead>
            <tbody><tr v-for="b in active" :key="b.id">
              <td><div class="dc-ellipsis" :title="b.title">{{ b.title }}</div><small>{{ b.job.slice(0,8) }}</small></td>
              <td v-if="b.partition==='blind'" colspan="4">独立盲审 · 不展示分流依据</td>
              <template v-else>
                <td v-for="k in (['verify','expert','supplement','coverage'] as const)" :key="k">
                  <button class="dc-link" :aria-label="lanes[k]+' '+b[k]" :disabled="!b[k]" @click="desk(b,'open',k)">{{ b[k] }}</button>
                </td>
              </template>
              <td>{{ b.confirmed }} / {{ b.cleared }}</td><td>{{ b.preferences }}</td>
            </tr></tbody>
          </table>
          <p class="dc-tip">前四列只统计待标注任务，点击数字进入该队列。入集统计按任务计，版本冻结时按输入去重。</p>
        </div>
        <div v-if="batches.length" class="dc-scroll">
          <table><thead><tr><th>审核来源</th><th>分区</th><th>待标注</th><th>二审</th><th>仲裁</th><th>隔离</th><th>可入集</th><th>操作</th></tr></thead>
            <tbody><tr v-for="b in batches" :key="b.id">
              <td><div class="dc-ellipsis" :title="b.title">{{ b.title }}</div>
                <small>{{ b.kind === 'report' ? '测评报告' : '备案预审' }} · {{ b.external ? '外部导入' : '修订 '+b.revision }}{{ b.appendix ? ' · 附录 D '+b.appendix+' 条' : '' }} · {{ formatTime(b.created) }}</small></td>
              <td><span class="dc-pill">{{ partitions[b.partition] }}</span></td>
              <td v-for="k in (['open', 'second', 'arbitrate', 'hold', 'ready'] as const)" :key="k">
                <button class="dc-link" :disabled="b.revoked || !b[k]" @click="desk(b,k)">{{ b[k] }}</button>
              </td>
              <td v-if="b.revoked">已撤回</td>
              <td v-else><div class="dc-actions">
                <button class="dc-link" @click="desk(b,b.open ? 'open' : '')">标注</button>
                <button v-if="tab === '数据质量'" class="dc-link dc-danger" @click="revoke(b)">撤回授权</button>
                <a v-else-if="!b.external && b.partition !== 'blind'" :href="reviewPath(b)" target="_blank" rel="noopener">原审核</a>
              </div></td>
            </tr></tbody>
          </table>
        </div>
        <div v-else-if="!loading && !error" class="dc-empty">
          <ShieldCheck :size="34" /><h3>接入第一批审核结果</h3>
          <p>复用已完成的审核及人工意见，生成独立标注任务。业务办理结果保持不变。</p>
          <button class="button primary" @click="change('材料与生产')">选择材料</button>
        </div>
      </div>
    </template>

    <div v-else-if="tab === '材料与生产'" class="dc-card">
      <form class="dc-import" @submit.prevent="importLocal">
        <h3>导入复核包或生成附录 D 任务</h3>
        <p>新完成的 2.3 报告在接入时自动提取附录 D。历史数据也可使用正式解析 JSON 生成任务。</p>
        <div class="dc-actions">
          <select name="mode" v-model="importMode" aria-label="导入类型">
            <option value="pack">复核包 JSONL</option><option value="publication">附录 D · dbdp-report-v2</option>
          </select>
          <input v-model.trim="importTitle" name="title" required maxlength="60" aria-label="导入批次名称">
          <select name="partition" aria-label="导入分区"><option v-for="(label,k) in partitions" :key="k" :value="k">{{ label }}</option></select>
        </div>
        <label :key="importMode">{{ importMode==='pack'?'复核包':'正式解析结果' }} <input name="data" type="file" :accept="importMode==='pack'?'.jsonl':'.json'" required></label>
        <label v-if="importMode==='pack'">本地来源索引 <input name="index" type="file" accept=".json" required></label>
        <button class="button neutral small" :disabled="loading || !importTitle">导入并生成任务</button>
      </form>
      <p class="dc-tip">接入后保留证据原文，不做脱敏。仅选择已获得对应训练或评测用途授权的材料。</p>
      <div class="dc-row"><h3>已完成的审核</h3><div class="dc-actions">
        <a href="/reports/review-upload" target="_blank" rel="noopener">上传报告 ↗</a>
        <a href="/filings" target="_blank" rel="noopener">备案管理 ↗</a>
        <a href="/filings/history-import" target="_blank" rel="noopener">历史材料导入 ↗</a>
      </div></div>
      <form class="dc-actions dc-pad" @submit.prevent="run(() => loadSources(0))">
        <select v-model="kind" aria-label="材料类型" :disabled="loading" @change="run(() => loadSources(0))">
          <option value="">全部类型</option><option value="report">测评报告</option><option value="filing">备案预审</option>
        </select>
        <input v-model.trim="keyword" type="search" aria-label="搜索材料" placeholder="报告文件名或备案系统名" maxlength="128">
        <button class="button neutral small" :disabled="loading"><Search :size="14" /> 查询</button>
      </form>
      <div v-if="sources.length" class="dc-scroll">
        <table><thead><tr><th>选择</th><th>材料与批次</th><th>来源</th><th>审核创建时间</th><th>状态</th></tr></thead>
          <tbody><tr v-for="s in sources.slice(0,20)" :key="s.kind+s.job">
            <td><input v-model="chosen" type="checkbox" :aria-label="'选择'+s.title" :disabled="!!s.batch || loading" :value="s.kind+s.job"></td>
            <td><div class="dc-ellipsis" :title="s.title">{{ s.title }}</div><small>修订 {{ s.revision }} · {{ s.job.slice(0,8) }}</small></td>
            <td>{{ s.kind === 'filing' ? '备案预审' : s.uploaded ? '独立报告' : '正式报告' }}</td>
            <td>{{ formatTime(s.created) }}</td><td>{{ s.batch ? '已有记录' : '可接入' }}</td>
          </tr></tbody>
        </table>
      </div>
      <p v-else class="dc-empty">暂无可接入的完成批次，请先在现有入口完成报告 V2 审核或备案预审。</p>
      <div class="dc-row">
        <div class="dc-actions"><button class="dc-link" :disabled="!start || loading" @click="run(() => loadSources(start-20))">上一页</button>
          <span>{{ start/20+1 }}</span><button class="dc-link" :disabled="sources.length<=20 || loading" @click="run(() => loadSources(start+20))">下一页</button></div>
        <div class="dc-actions"><select v-model="part" :disabled="loading" aria-label="数据分区">
          <option v-for="(label,key) in partitions" :key="key" :value="key">{{ label }}</option>
        </select><button class="button primary" :disabled="!chosen.length || loading" @click="produce">生成任务（{{ chosen.length }}）</button></div>
      </div>
    </div>

    <template v-else>
      <div v-if="active.length" class="dc-actions dc-select">
        <label for="dc-batch">当前批次</label>
        <select id="dc-batch" v-model="batchID" @change="trace=undefined">
          <option v-for="b in active" :key="b.id" :value="b.id">{{ partitions[b.partition] }} · {{ b.title }} · {{ b.job.slice(0,8) }}</option>
        </select>
        <a v-if="current && !current.external && current.partition !== 'blind'" :href="reviewPath(current)" target="_blank" rel="noopener">查看业务审核 ↗</a>
      </div>
      <p v-else class="dc-empty">还没有有效批次，请先接入审核结果。</p>
      <section v-if="tab==='数据集版本'" class="dc-card">
        <div v-if="current" class="dc-row">
          <h3>冻结原文版本 · {{ current.ready }} 个候选<span v-if="current.partition==='train'"> · {{ current.preferences }} 个偏好对候选</span></h3>
          <div class="dc-actions">
            <button v-for="fmt in current.partition==='train' ? ['sft','dpo'] : ['gold']" :key="fmt" class="button primary small"
              :disabled="loading || !current.ready || (fmt==='dpo' && !current.preferences)" @click="publish(fmt)">生成 {{ fmt.toUpperCase() }}</button>
          </div>
        </div>
        <p class="dc-tip">JSONL 含专家选中的未脱敏原文，请仅在获授权环境中使用。偏好对只使用与专家方向相反的明确机器判定。独立盲测须完成双审或仲裁。改判后旧版本停止下载。</p>
        <div v-if="releases.length" class="dc-scroll">
          <table><thead><tr><th>数据集</th><th>类型</th><th>条数</th><th>生成时间</th><th>版本摘要</th><th>导出</th></tr></thead>
            <tbody><tr v-for="r in releases" :key="r.id">
              <td><div class="dc-ellipsis">{{ r.title }}</div><small>{{ partitions[r.partition] }}</small></td>
              <td>{{ r.format.toUpperCase() }}</td><td>{{ r.total }}</td><td>{{ formatTime(r.created) }}</td>
              <td><code :title="r.digest">{{ r.digest.slice(0,12) }}</code>
                <button v-if="r.active" class="dc-link" :disabled="loading" @click="locate(r)">按行追溯</button></td>
              <td><a v-if="r.active" :href="'/api/v1'+root+'/releases/'+r.id+'/export'" download><Download :size="14" /> 原文 JSONL</a><span v-else>已失效</span></td>
            </tr></tbody>
          </table>
        </div>
        <p v-else class="dc-empty">暂无冻结版本</p>
        <template v-if="trace?.active && members.length">
          <form class="dc-row" @submit.prevent="locate(trace,line)">
            <h3>追溯 {{ trace.format.toUpperCase() }} · {{ trace.digest.slice(0,12) }}</h3>
            <div class="dc-actions">
              <label for="dc-line">JSONL 行号</label>
              <input id="dc-line" v-model.number="line" type="number" min="1" :max="trace.total" required>
              <button class="button neutral small" :disabled="loading">定位</button>
            </div>
          </form>
          <div class="dc-scroll">
            <table><thead><tr><th>文件行号</th><th>任务类别</th><th>标签版本</th><th>操作</th></tr></thead>
              <tbody><tr v-for="m in members" :key="m.task">
                <td>{{ m.line }}</td><td>{{ kinds[m.kind] }}</td><td>V{{ m.version }}</td>
                <td><button class="dc-link" @click="inspect(m)">查看标注与原文</button></td>
              </tr></tbody>
            </table>
          </div>
        </template>
      </section>
    </template>
  </section>
</template>

<style src="../features/dataset/center.css"></style>
