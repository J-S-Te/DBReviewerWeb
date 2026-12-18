<script setup lang="ts">
import { onScopeDispose, ref, watch } from 'vue'
import { PlatformExportDownloadController, type ExportArchiveDownloadState } from './platformExportArchive'

const props = defineProps<{ taskId: string; checkId?: string; label?: string }>()
const state = ref<ExportArchiveDownloadState>({ phase: 'idle', busy: false, error: '', message: '' })
const controller = new PlatformExportDownloadController({ taskId: () => props.taskId || null, onState: next => { state.value = next } })
function download() { if (!props.taskId || !props.checkId || state.value.busy) return; void controller.download(props.checkId) }
watch(() => [props.taskId, props.checkId], () => { controller.reset() })
onScopeDispose(() => controller.dispose())
</script>

<template>
  <div v-if="checkId" class="archive-download" :aria-busy="state.busy" :data-check-id="checkId">
    <button type="button" class="button neutral small" :disabled="state.busy || !taskId || !checkId" @click="download">{{ state.busy ? '正在下载已归档导出件…' : (label || '下载已归档导出件') }}</button>
    <p v-if="state.phase === 'downloading'" class="download-note" role="status">正在只读获取平台归档的原始导出 ZIP 并校验完整响应；不会重新生成、保存草稿或提交。</p>
    <p v-else-if="state.phase === 'success'" class="download-success" role="status">{{ state.message }}</p>
    <p v-else-if="state.phase === 'error'" class="download-error" role="alert">{{ state.error }}</p>
  </div>
</template>

<style scoped>
.archive-download { display: grid; gap: 5px; margin-top: 6px; min-width: 0; }
.archive-download .button { justify-self: start; white-space: normal; text-align: left; }
.download-note, .download-success, .download-error { margin: 0; font-size: 12px; line-height: 1.65; overflow-wrap: anywhere; }
.download-note { color: var(--muted); } .download-success { color: #17613e; } .download-error { color: #9b2c1b; }
</style>
