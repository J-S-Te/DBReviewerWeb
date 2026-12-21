<script setup lang="ts">
import { computed } from 'vue'
import { inactiveFields, optionValues, proofData, proofIDs, type Guide, type Values } from './fields'

const props = defineProps<{ guides: Guide[]; values: Values }>()
const emit = defineEmits<{ locate: [id: string]; review: [] }>()
const index = computed(() => new Map(props.guides.map(g => [g.fieldId, g])))
const inactive = computed(() => inactiveFields(props.guides, props.values))
const analyses = computed(() => ['information', 'service'].map((kind, i) => {
  const base = 'report_' + kind + '_'
  const matrix = index.value.get(base + 'matrix')
  const point = matrix && optionValues(matrix.validatorRule, props.values[matrix.fieldId] || '')[0]
  return {
    title: i ? '系统服务安全' : '业务信息安全',
    cell: point && matrix?.matrix?.[point] || undefined,
    ids: ['form_t3_0' + (i + 1) + '_impact', base + 'subject', base + 'damage', base + 'matrix'],
    levels: ['form_t3_0' + (i + 1) + '_level', base + 'level', 'report_summary_' + kind],
  }
}))
const finalIds = ['form_t3_03_level', 'report_conclusion_level', 'report_summary_level']
const materials = computed(() => props.guides.filter(({ fieldId: id }) =>
  !inactive.value.has(id) && (/^form_t3_0[569]_status$|^form_t5_\d+_provided$/.test(id) ||
    proofIDs.includes(id))).map(g => {
  const id = g.fieldId
  const name = id.replace(/_status$/, '_attachment').replace(/_provided$/, '_filename')
  const value = props.values[id]?.trim()
  const status = proofIDs.includes(id) && !proofData.test(value ?? '') ? '' : value
  const required = index.value.has(name) && name !== id && !inactive.value.has(name)
  const file = required && props.values[name]?.trim()
  return {
    id, label: g.section, target: required && !file ? name : id,
    note: proofIDs.includes(id) ? (status ? '已附图，请核对清晰度' : '待附图') :
      [status || '待确认', required ? file || '待填写附件名' : ''].filter(Boolean).join(' · '),
    missing: !status || (required && !file),
  }
}))
</script>

<template>
  <section class="readiness">
    <h2>定级依据与材料清单</h2>
    <p>按已选坐标对照原件和 GB/T 22240—2020 第 6.4 节表 2、表 3。核对结果由填写人确认，助手不会替您选定等级。</p>
    <div class="matrices">
      <article v-for="item in analyses" :key="item.title">
        <h3>{{ item.title }}</h3>
        <button v-for="id in item.ids" :key="id" type="button" @click="emit('locate', id)">
          <small>{{ index.get(id)?.section }} ↗</small>{{ values[id] || '待填写' }}
        </button>
        <div class="basis">
          <span>原件印刷值　<b>{{ item.cell?.template || '待选坐标' }}</b></span>
          <span>标准参考值　<b>{{ item.cell?.standard || (item.cell ? '请人工确认客体' : '待选坐标') }}</b></span>
          <strong v-if="item.cell?.caution">{{ item.cell.caution }}</strong>
        </div>
        <button v-for="id in item.levels" :key="id" type="button" @click="emit('locate', id)">
          {{ index.get(id)?.section }}　<b>{{ values[id] || '待确认' }}</b> ↗
        </button>
      </article>
    </div>
    <h3>人工填写的定级结论</h3>
    <p>核对两项分级中较高的一项与下列结论是否相符。{{ inactive.has('form_t5_index') ?
      '表五暂未启用，请确认是否达到第三级。' : '请逐项核对表五所列材料。' }}</p>
    <button v-for="id in finalIds" :key="id" type="button" @click="emit('locate', id)">
      {{ index.get(id)?.section }}　<b>{{ values[id] || '待确认' }}</b> ↗
    </button>
    <h3>申报材料清单 · {{ materials.filter(m => m.missing).length }} 项待补充</h3>
    <p>这里只核对填报记录。附件名称不能证明文件已经上传，请在申报办理页核对实物、签字和盖章。</p>
    <button v-for="m in materials" :key="m.id" type="button" @click="emit('locate', m.target)">
      {{ m.label }}　<span :class="{missing:m.missing}">{{ m.note }}</span> ↗
    </button>
    <button type="button" class="button primary" @click="emit('review')">运行全量预检</button>
  </section>
</template>

<style scoped>
.readiness { line-height: 1.6; }
h2, h3, p { margin: 0 0 10px; }
.matrices { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(320px,100%),1fr)); gap: 14px; }
article { border: 1px solid #d8e5e2; border-radius: 10px; padding: 14px; }
small { display: block; color: #48667a; }
.basis { display: grid; gap: 6px; background: #edf7f5; padding: 12px; border-radius: 8px; }
strong, .missing { color: #994512; }
button:not(.primary) { display: block; width: 100%; padding: 8px 0; border: none; border-bottom: 1px solid #e2ebea; background: none; color: #155c54; text-align: left; overflow-wrap: anywhere; cursor: pointer; }
button:not(.primary):hover { background: #f2faf9; }
h3:not(article h3), .primary { margin-top: 20px; }
</style>
