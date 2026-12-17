<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { api, ApiError, errorText, isAbort } from '../lib/api'
import type { FilingConclusionReviewItem } from '../lib/domain'
import V2RouteDialog from './V2RouteDialog.vue'

const props = defineProps<{
  path: string
  jobId: string
  materialRevision: number
  conclusionIds: string[]
  disabled: boolean
}>()
const emit = defineEmits<{ close: []; saved: [items: FilingConclusionReviewItem[]] }>()
const saving = ref(false)
const comment = ref('')
const failure = ref('')
const request = new AbortController()
defineExpose({ saving, dirty: computed(() => Boolean(comment.value.trim())) })
// 弹窗打开时冻结确认范围，后台刷新不能把新增待核项夹带进这次确认。
const { path, jobId, materialRevision } = props
const conclusionIds = [...props.conclusionIds]
const changed = computed(() => path !== props.path || jobId !== props.jobId ||
  materialRevision !== props.materialRevision || conclusionIds.length !== props.conclusionIds.length ||
  conclusionIds.some((id, index) => id !== props.conclusionIds[index]))

/**
 * 用途 仅一次性确认审核员打开弹窗时看到的全部常规线下查验项。
 * 参数 无。
 * 返回值 服务端回执齐全后通知工作台刷新，冲突或失败时保留备注并显示错误。
 */
async function confirmBatch() {
  if (saving.value || props.disabled || changed.value || !conclusionIds.length) return
  saving.value = true
  failure.value = ''
  try {
    const { items } = await api<{ items: FilingConclusionReviewItem[] }>(
      path + '/reviews/batch-confirm', {
        method: 'POST', signal: request.signal,
        body: { conclusionIds, comment: comment.value.trim(), jobId, materialRevision },
      })
    if (request.signal.aborted || changed.value) return
    const decisions = new Map(items.map(item => [item.id, item.review?.decision]))
    if (items.length !== conclusionIds.length || conclusionIds.some(id => decisions.get(id) !== 'checked')) {
      throw new ApiError(409, 'batch_incomplete', '批量核对回执不完整，请关闭窗口并重新读取。')
    }
    emit('saved', items)
  } catch (error) {
    if (!isAbort(error)) failure.value = errorText(error)
  } finally {
    if (!request.signal.aborted) saving.value = false
  }
}

onBeforeUnmount(() => request.abort())
</script>

<template>
  <V2RouteDialog label="批量确认常规线下查验" :width="480" @close="!saving && emit('close')">
    <form class="batch-review" @submit.prevent="confirmBatch">
      <h2>批量确认已核</h2>
      <p>本批次全部材料中，尚未处理的 {{ conclusionIds.length }} 项常规线下查验将标为已核对。
        当前搜索和附件筛选不影响确认范围。请确认已逐项查验原件。</p>
      <label>统一备注（选填）
        <textarea v-model="comment" rows="3" maxlength="2000" :disabled="saving" />
      </label>
      <p v-if="changed || (disabled && !saving)" class="form-message warning-message" role="alert">
        复核权限、材料版本或待核范围已变化，请关闭窗口并重新读取。
      </p>
      <p v-if="failure" class="form-message error-message" role="alert">{{ failure }}</p>
      <div class="page-actions">
        <button type="button" class="button neutral" :disabled="saving" @click="emit('close')">取消</button>
        <button type="submit" class="button primary" :disabled="disabled || saving || changed">
          {{ saving ? '正在确认…' : '确认已核对' }}
        </button>
      </div>
    </form>
  </V2RouteDialog>
</template>

<style scoped>
.batch-review { display: grid; gap: 1rem; }
.batch-review h2, .batch-review p { margin: 0; }
.batch-review label { display: grid; gap: .35rem; }
.batch-review p { line-height: 1.65; }
</style>
