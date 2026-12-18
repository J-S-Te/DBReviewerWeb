<script setup lang="ts">
import { computed, onScopeDispose, ref, shallowRef, watch } from 'vue'
import type { PDFDocumentLoadingTask, PDFDocumentProxy, RenderTask } from 'pdfjs-dist'
import { formatSize } from '../../lib/domain'
import { loadPdfModule, pdfAssetRoot } from '../../lib/pdfAssets'
import type { NumberedPage } from './batch'
import WordDetailValue from './WordDetailValue.vue'
import { wordTitle } from './wordDetails'
import { proofData, type Guide, type Values } from './fields'
import {
  importMaterials, materialSelection, previewLabels, previewMaterials, proofChecks, readProof,
  type MaterialKind, type MaterialWarning,
} from './materialTools'

const props = defineProps<{
  guides: Guide[]
  values: Values
  pages: NumberedPage[]
  incoming?: File
  mode: 'import' | 'preview' | 'ocr'
}>()
const emit = defineEmits<{
  merge: [delta: Values, additional: Values[], wordDetails?: Values]
  resetError: []
  locate: [id: string, sheetIndex?: number]
}>()
const file = shallowRef<File>()
const imported = shallowRef<Awaited<ReturnType<typeof importMaterials>>>()
const fields = computed(() => new Map(props.guides.map(item => [item.fieldId, item.section])))
const checked = ref<string[]>([])
const extra = ref<number[]>([])
const carry = ref<'keep' | 'remove'>()
const selection = computed(() => imported.value && materialSelection(
  imported.value, checked.value, extra.value, props.guides, props.values, carry.value,
))
const ready = computed(() => selection.value &&
  (checked.value.length || selection.value.additional.length) &&
  (!selection.value.reconsider?.length || carry.value))
// 上级取消后同步撤销失效勾选，后续重新启用仍须由用户亲自选择。
watch(selection, plan => {
  if (!plan) return
  const ids = checked.value.filter(id => !plan.excluded.has(id))
  if (ids.length !== checked.value.length) checked.value = ids
})
watch([checked, extra], () => {
  carry.value = undefined
  emit('resetError')
})
const proofs = computed(() => proofChecks(props.guides, props.values))
const selected = ref('')
const proof = computed(() => proofs.value.find(item => item.fieldId === selected.value) ?? proofs.value[0])
const recognized = ref<string>()
const kind = ref<MaterialKind>('docx')
const warnings = ref<MaterialWarning[]>([])
const busy = ref(false)
const failure = ref('')
const url = ref('')
const page = ref(1)
const total = ref(0)
const canvas = ref<HTMLCanvasElement>()
let request: AbortController | undefined
let loading: PDFDocumentLoadingTask | undefined
let pdf: PDFDocumentProxy | undefined
let rendering: RenderTask | undefined

/**
 * 用途 中止旧请求并释放 PDF 读取、渲染及下载地址，不将识别结果带到下一次操作。
 * 参数 无。
 * 返回值 无。
 */
function clearResults() {
  request?.abort()
  rendering?.cancel()
  if (loading) void loading.destroy().catch(() => {
    if (!request?.signal.aborted) failure.value = '上次预览未能正常释放，请关闭面板重试。'
  })
  loading = undefined
  pdf = undefined
  rendering = undefined
  if (url.value) URL.revokeObjectURL(url.value)
  url.value = ''
  total.value = 0
  page.value = 1
  busy.value = false
  failure.value = ''
  warnings.value = []
  recognized.value = undefined
  imported.value = undefined
  checked.value = []
  extra.value = []
}

/**
 * 用途 只提交当前按钮所示的适用字段、确认后的附加项与追加表六，通过工作台统一保存与更新风险。
 * 参数 无。
 * 返回值 无。
 */
function merge() {
  if (!selection.value || !ready.value || busy.value) return
  const { delta, additional, wordDetails } = selection.value
  emit('merge', delta, additional, wordDetails)
}

/**
 * 用途 批量选择识别到的变更，追加表六必须单独确认。
 * 参数 all 表示选中全部差异或取消全部。
 * 返回值 无。
 */
function selectChanges(all: boolean) {
  checked.value = all ? imported.value!.changes.map(item => item.fieldId) : []
}

/**
 * 用途 在本页画布中一次只渲染一个物理页面，限制像素上限。
 * 参数 number 为目标页码，从一开始。
 * 返回值 绘制任务，图像异常时仍可下载 PDF 核实。
 */
async function draw(number: number) {
  const current = pdf
  if (!current || number < 1 || number > total.value) return
  busy.value = true
  try {
    const source = await current.getPage(number)
    if (pdf !== current || !canvas.value) return
    const base = source.getViewport({ scale: 1 })
    const scale = Math.min(2, 4096 / Math.max(base.width, base.height))
    const viewport = source.getViewport({ scale })
    const target = canvas.value
    target.width = Math.ceil(viewport.width)
    target.height = Math.ceil(viewport.height)
    rendering = source.render({ canvas: target, viewport })
    await rendering.promise
    if (pdf === current) page.value = number
  } catch {
    if (pdf === current) failure.value = '当前页无法显示，请下载预览文件查看。'
  } finally {
    if (pdf === current) busy.value = false
  }
}

/**
 * 用途 将内网生成的 PDF 字节直接交给已有的离线阅读器，避免嵌入外部浏览器插件。
 * 参数 signal 为本次预览的中止信号。
 * 返回值 预览任务，接口或阅读器异常时报告具体可用范围。
 */
async function preview(signal: AbortSignal) {
  const result = await previewMaterials(kind.value, props.pages, props.guides, signal)
  if (signal.aborted) return
  warnings.value = result.warnings
  url.value = URL.createObjectURL(result.blob)
  try {
    const [reader, data] = await Promise.all([loadPdfModule(), result.blob.arrayBuffer()])
    if (signal.aborted) return
    const task: PDFDocumentLoadingTask = reader.getDocument({
      data: new Uint8Array(data), cMapUrl: pdfAssetRoot + 'cmaps/', cMapPacked: true,
      standardFontDataUrl: pdfAssetRoot + 'standard_fonts/', wasmUrl: pdfAssetRoot + 'wasm/',
      iccUrl: pdfAssetRoot + 'iccs/', useWasm: false, disableWorkerRendering: true,
    })
    loading = task
    const document = await task.promise
    if (signal.aborted) return
    pdf = document
    total.value = document.numPages
    await draw(1)
  } catch {
    if (!signal.aborted) failure.value = '阅读器无法打开文档，请下载预览文件查看。'
  }
}

/**
 * 用途 按用户选择启动内网导入、证明核对或预览，关闭或更换材料时丢弃旧回执。
 * 参数 无。
 * 返回值 本次工具调用任务，读取或解析失败不影响草稿。
 */
async function run() {
  clearResults()
  request = new AbortController()
  const { signal } = request
  busy.value = true
  try {
    if (props.mode === 'preview') {
      await preview(signal)
    } else if (props.mode === 'import' && file.value) {
      const result = await importMaterials(
        file.value, props.guides, props.values, signal, props.pages[0]?.wordDetails,
      )
      if (signal.aborted) return
      imported.value = result
      warnings.value = result.warnings.map(message => ({ message }))
    } else if (props.mode === 'ocr' && proof.value) {
      const result = await readProof(proof.value, signal)
      if (signal.aborted) return
      recognized.value = result.text
      warnings.value = result.warnings
    }
  } catch (error) {
    if (!signal.aborted) failure.value = error instanceof Error &&
      !(error instanceof TypeError || error instanceof SyntaxError)
      ? error.message : '材料服务暂时不可用，请稍后重试。'
  } finally {
    if (!signal.aborted) busy.value = false
  }
}

watch([() => props.mode, () => props.incoming, () => props.values], () => {
  clearResults()
  file.value = props.incoming
  selected.value = ''
  if (props.mode === 'preview') void run()
}, { immediate: true })
onScopeDispose(clearResults)
</script>

<template>
  <div class="tools">
    <template v-if="mode === 'import'">
      <h3>旧版本机识别导入（兼容路径）</h3>
      <p>只在本机草稿中识别并合并，不是平台审核取证：不生成平台候选清单、采纳回执或撤销批次，也不会自动保存为平台新修订。正式平台任务请使用工具栏「审核取证（平台）」。</p>
      <p>兼容读取本助手导出的 DOC、DOCX 或原始 ZIP，最大 12 MiB；识别仍在内网完成，不调用模型。</p>
      <div class="bar">
        <input type="file" aria-label="选择备案材料" accept=".doc,.docx,.zip" :disabled="busy"
          @change="clearResults(); file = ($event.target as HTMLInputElement).files?.[0]">
        <span v-if="file">{{ file.name }} · {{ formatSize(file.size) }}</span>
        <button type="button" class="button primary" :disabled="!file || busy" @click="run">识别并查看差异</button>
      </div>
    </template>
    <template v-else-if="mode === 'preview'">
      <h3>Word 排版预览</h3>
      <p v-if="pages[0]?.wordDetails?.form_layout">
        {{ Number(pages[0].values.form_t2_total) > 1
          ? '本批有多个已填对象，备案表采用 2025 模板及本批张次。'
          : '原件版式匹配时沿用其印刷张次，请核对是否另有续表。' }}
      </p>
      <p>由内网使用当前对象的适用栏位、证明及 Word 附加内容生成 PDF。请同时核对本机 Word 的分页、选框及图片。</p>
      <div class="bar">
        <button v-for="(label, value) in previewLabels" :key="value" type="button"
          class="button small" :class="kind === value ? 'primary' : 'neutral'" :aria-pressed="kind === value"
          @click="kind = value; run()">{{ label }}</button>
        <a v-if="url" :href="url" :download="previewLabels[kind] + '预览.pdf'" class="text-action">
          下载 PDF 预览
        </a>
      </div>
    </template>
    <template v-else>
      <h3>表四证明图片识别</h3>
      <p>仅将选中的证明和下列三项信息送到内网识别。请核对原件真伪、印章和有效期。</p>
      <p v-if="!proof">当前没有适用的证明栏。请核实表四中采用的技术及责任主体类型。</p>
      <template v-else>
        <div class="bar">
          <button v-for="item in proofs" :key="item.fieldId" type="button" class="button small"
            :class="proof.fieldId === item.fieldId ? 'primary' : 'neutral'"
            :aria-pressed="proof.fieldId === item.fieldId"
            @click="clearResults(); selected = item.fieldId">{{ item.section }}</button>
        </div>
        <div class="comparison">
          <img v-if="proof.image" class="proof" :src="proof.image" :alt="proof.section">
          <p v-else>尚无可识别的图片，请先上传清晰的正向证明。</p>
          <div>
            <button v-for="item in proof.references" :key="item.key" class="field" type="button"
              @click="emit('locate', item.id)">{{ item.label }} · {{ item.value || '未填写' }} →</button>
            <div class="bar">
              <button type="button" class="button neutral small" @click="emit('locate', proof.fieldId)">
                {{ proof.image ? '更换证明' : '去上传证明' }}
              </button>
              <button type="button" class="button primary small" :disabled="!proof.image || busy"
                @click="run">识别并核对</button>
            </div>
          </div>
        </div>
      </template>
    </template>
    <p v-if="busy" role="status">正在处理，请稍候…</p>
    <p v-if="failure" class="error-message" role="alert">{{ failure }}</p>
    <div v-if="warnings.length" class="warnings">
      <strong>{{ mode === 'preview' ? '版式提示' : '核对提示' }} · {{ warnings.length }} 项</strong>
      <div v-for="(item, index) in warnings" :key="index">
        <button v-if="item.fieldId" type="button" class="text-action"
          @click="emit('locate', item.fieldId, item.sheetIndex)">{{ item.message }} →</button>
        <span v-else>{{ item.message }}</span>
      </div>
    </div>
    <template v-if="mode === 'import' && imported && selection">
      <p>封面和表一会影响本批全部对象。首张表六并入当前表，后续表六逐张勾选追加。</p>
      <p>仅带入勾选项。请特别核实历史等级、联系人及附件是否仍适用。</p>
      <p v-if="Object.keys(imported.details).length">
        Word 附加内容只随当前对象保存和排版，不进入 AI 或证明识别。每次预览或导出的请求上限为 4 MiB。
      </p>
      <p v-if="imported.details.form_layout || imported.details.report_layout">
        保留原件版式（含原件文字），仅在匹配时使用，内容不一致时回退 2025 模板。
        请先选择同份文档的全部适用差异，备案表还需勾选所有追加表六。
      </p>
      <small v-if="imported.details.form_layout">原件版式匹配时沿用其印刷张次，请核对是否另有续表。</small>
      <div v-if="imported.changes.length" class="bar">
        <strong>字段差异 · {{ imported.changes.length }} 处</strong>
        <button type="button" class="text-action" @click="selectChanges(true)">全选字段</button>
        <button type="button" class="text-action" @click="selectChanges(false)">取消全选</button>
      </div>
      <p v-else>未发现可带入的字段差异。</p>
      <details v-if="selection.excluded.size" class="warnings">
        <summary>按当前勾选，{{ selection.excluded.size }} 项不适用，保留原稿。查看原因</summary>
        <p v-for="[id, reason] in selection.excluded" :key="id">{{ fields.get(id) ?? wordTitle(id, guides) }} · {{ reason }}</p>
      </details>
      <div class="changes">
        <label v-for="item in imported.changes" :key="item.fieldId" class="difference">
          <span>
            <input v-model="checked" :value="item.fieldId" type="checkbox"
              :disabled="selection.excluded.has(item.fieldId)">
            {{ item.section }}<b v-if="item.verify"> · 核实等级</b>
            <small v-if="selection.excluded.has(item.fieldId)">
              不带入 · {{ selection.excluded.get(item.fieldId) }}
            </small>
          </span>
          <span><small>当前填写</small>
            <WordDetailValue v-if="imported.details[item.fieldId]" :id="item.fieldId" :value="item.before" />
            <img v-else-if="item.image && proofData.test(item.before)" :src="item.before" alt="当前证明">
            <template v-else>{{ item.before || '未填写' }}</template>
          </span>
          <span><small>导入识别</small>
            <WordDetailValue v-if="imported.details[item.fieldId]" :id="item.fieldId" :value="item.after" />
            <img v-else-if="item.image" :src="item.after" alt="导入证明">
            <template v-else>{{ item.after }}</template>
          </span>
        </label>
      </div>
      <div v-for="sheet in imported.additional" :key="sheet.index" class="extra">
        <label><input v-model="extra" type="checkbox" :value="sheet.index">
          追加原件第 {{ sheet.index + 2 }} 张表六 · {{ sheet.values.form_t6_01_name || '未命名' }}
        </label>
        <details><summary>查看识别值</summary>
          <p v-for="(value, id) in sheet.values" :key="id">{{ fields.get(id) }} · {{ value }}</p>
        </details>
      </div>
      <p v-for="id in selection.removed" :key="id" class="warnings">
        已取消对应选项，确认后移除原有的{{ wordTitle(id, guides) }}。
      </p>
      <fieldset v-if="selection.reconsider?.length" class="warnings">
        <legend>请确认原有附加内容是否适用于本次导入</legend>
        <div v-for="id in selection.reconsider" :key="id" class="previous">
          <strong>{{ wordTitle(id, guides) }}</strong>
          <WordDetailValue :id="id" :value="imported.previous[id]!" />
        </div>
        <div class="bar">
          <label><input v-model="carry" type="radio" value="keep">保留以上旧项</label>
          <label><input v-model="carry" type="radio" value="remove">移除以上旧项</label>
        </div>
      </fieldset>
      <button class="button primary" type="button" :disabled="!ready" @click="merge">
        确认带入 {{ checked.length }} 项，追加 {{ selection.additional.length }} 张表六
      </button>
    </template>
    <div v-else-if="mode === 'preview' && url">
      <p v-if="!warnings.length">本次没有返回版式提示，请逐页核实。</p>
      <div v-if="total" class="bar">
        <button class="button neutral small" type="button" :disabled="busy || page <= 1"
          @click="draw(page - 1)">上一页</button>
        <span>第 {{ page }} / {{ total }} 页</span>
        <button class="button neutral small" type="button" :disabled="busy || page >= total"
          @click="draw(page + 1)">下一页</button>
      </div>
      <div v-show="total && !failure" class="reader">
        <canvas ref="canvas" role="img" :aria-label="previewLabels[kind] + '第' + page + '页'" />
      </div>
    </div>
    <template v-else-if="mode === 'ocr' && recognized !== undefined">
      <p v-if="!warnings.length">未发现文字匹配差异。请对照原件人工确认。</p>
      <strong>识别原文</strong>
      <p class="recognized">{{ recognized || '未识别到文字' }}</p>
    </template>
  </div>
</template>

<style scoped>
.tools { display: grid; gap: 10px; font-size: 14px; line-height: 1.6; overflow-wrap: anywhere; }
.tools > * { min-width: 0; }
h3, p { margin: 0; }
p, small { color: var(--muted); }
.bar { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }
.bar input { max-width: 100%; }
.tools > .button { justify-self: start; }
.comparison, .difference { display: grid; gap: 10px; grid-template-columns: 1fr 1fr; }
.difference { grid-template-columns: repeat(3, minmax(0, 1fr)); align-items: start; cursor: pointer; }
.difference:hover, .warnings { background: var(--c-primary-50); }
.difference, .extra, .warnings { padding: 10px; border-bottom: 1px solid var(--line); }
.changes, .recognized { max-height: 42vh; overflow: auto; }
.recognized, .difference span { white-space: pre-wrap; }
.difference small { display: block; }
img { display: block; max-width: 100%; max-height: 155px; object-fit: contain; }
img.proof { max-height: 260px; }
.previous { display: grid; gap: 4px; max-height: 32vh; overflow: auto; margin: 10px 0; }
input[type="radio"], input[type="checkbox"] { min-height: 0; width: 16px; height: 16px; accent-color: var(--primary); }
.text-action, .field { text-align: left; white-space: normal; }
.field { display: block; padding: 8px; background: var(--paper); color: var(--primary); border: 0; }
summary { color: var(--primary); cursor: pointer; }
.reader { max-height: 60vh; overflow: auto; border: 1px solid var(--line); margin-top: 8px; }
canvas { width: 100%; display: block; }
@media (max-width: 600px) {
  .difference, .comparison { grid-template-columns: minmax(0, 1fr); }
}
</style>
