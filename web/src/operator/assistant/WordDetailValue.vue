<script setup lang="ts">
import { computed } from 'vue'
import { layoutIDs, subsystemRows, topologyID } from './wordDetails'

const props = defineProps<{ id: string; value: string }>()
const rows = computed(() => props.id === 'report_subsystems' && props.value
  ? subsystemRows(props.value) : [])
</script>

<template>
  <span v-if="!value">未填写</span>
  <span v-else-if="layoutIDs.includes(id)">保留原件版式（含原件文字），仅在匹配时使用，内容不一致时回退 2025 模板。</span>
  <img v-else-if="id === topologyID" :src="value" alt="定级报告网络拓扑图">
  <span v-else-if="rows.length" class="rows">
    <span v-for="(row, i) in rows" :key="i">
      <b>{{ i + 3 }} · {{ row.name || '名称未填写' }}</b>
      <span>{{ row.function || '功能未填写' }}</span>
    </span>
  </span>
  <span v-else>{{ value }}</span>
</template>

<style scoped>
img { display: block; max-width: 100%; max-height: 60vh; object-fit: contain; }
.rows, .rows > span { display: grid; gap: 5px; white-space: pre-wrap; overflow-wrap: anywhere; }
.rows > span + span { border-top: 1px solid var(--line); padding-top: 5px; }
</style>
