<script setup lang="ts">
import { computed } from 'vue'
import { pageSeverity, type AiReviewPageCount } from '../../lib/aiReview'

const props = defineProps<{
  pages: number[]
  total: number
  counts: Map<number, AiReviewPageCount>
  current: number
  related: number[]
}>()
const emit = defineEmits<{ jump: [page: number]; open: [page: number] }>()

interface Marker {
  page: number
  left: number
  level: string
  title: string
  related: boolean
}

/**
 * 用途 按页号把问题分布映射到轨道百分比位置。
 * 参数 无，页号与总页数来自属性。
 * 返回值 带颜色与提示文字的问题页标记，供轨道渲染。
 */
const markers = computed<Marker[]>(() => {
  if (props.total < 2) return []
  return props.pages.map(page => {
    const counts = props.counts.get(page)
    const level = pageSeverity(counts) ?? 'P2'
    const parts = [
      counts?.p0 ? 'P0 ' + counts.p0 : '', counts?.p1 ? 'P1 ' + counts.p1 : '',
      counts?.p2 ? 'P2 ' + counts.p2 : '', counts?.gap ? '缺口 ' + counts.gap : '',
    ].filter(Boolean)
    return {
      page,
      left: ((page - 1) / (props.total - 1)) * 100,
      level: level.toLowerCase(),
      title: '第 ' + page + ' 页 · ' + parts.join(' / '),
      related: props.related.includes(page),
    }
  })
})

/** 用途 计算当前页在轨道上的百分比位置。 */
const cursorLeft = computed(() => props.total < 2 ? 0 : ((Math.min(props.current, props.total) - 1) / (props.total - 1)) * 100)
</script>

<template>
  <div v-if="!total" class="ar-pagemap ar-pagemap-empty">读取原件后显示问题页分布</div>
  <div v-else class="ar-pagemap">
    <div class="ar-pagemap-track" role="list" aria-label="问题页分布">
      <span class="ar-pagemap-cursor" :style="{ left: cursorLeft + '%' }" aria-hidden="true"></span>
      <button v-for="marker in markers" :key="marker.page" type="button" role="listitem"
        class="ar-pagemap-dot" :class="['is-' + marker.level, { 'is-related': marker.related }]"
        :style="{ left: marker.left + '%' }" :title="marker.title"
        :aria-label="marker.title" @click="emit('open', marker.page)"
        @mouseenter="emit('jump', marker.page)"></button>
    </div>
    <div class="ar-pagemap-scale" aria-hidden="true">
      <span>1</span><span>{{ Math.round(total / 4) }}</span>
      <span>{{ Math.round(total / 2) }}</span><span>{{ Math.round(total * 3 / 4) }}</span><span>{{ total }}</span>
    </div>
  </div>
</template>
