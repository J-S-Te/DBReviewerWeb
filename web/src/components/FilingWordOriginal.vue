<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'

const props = defineProps<{ url: string }>()
const emit = defineEmits<{ failed: [] }>()
const documentHTML = ref('')
let request: AbortController | undefined

/**
 * 用途 在隔离的页面中显示原始 DOCX 的版式，禁止文档脚本及外部资源加载。
 * 参数 无，地址来自当前授权的备案附件。
 * 返回值 DOCX 读取及浏览器渲染任务。
 */
async function read() {
  request?.abort()
  const current = new AbortController()
  request = current
  documentHTML.value = ''
  try {
    const [response, { renderAsync }] = await Promise.all([
      fetch(props.url, { signal: current.signal, redirect: 'error' }),
      import('docx-preview'),
    ])
    if (!response.ok) throw new Error('Word 原件读取失败')
    const data = await response.blob()
    if (current.signal.aborted) return
    const page = document.createElement('div')
    await renderAsync(data, page, page, {
      breakPages: true, ignoreLastRenderedPageBreak: false, renderAltChunks: false,
      renderComments: false, useBase64URL: true,
    })
    if (current.signal.aborted) return
    if (!page.querySelector('section.docx')) throw new Error('Word 原件没有可预览的页面')
    page.querySelectorAll('a[href]').forEach(link => link.removeAttribute('href'))
    const policy = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; base-uri 'none'; form-action 'none'"
    documentHTML.value = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
      <meta http-equiv="Content-Security-Policy" content="${policy}">
      <style>body{margin:0;background:#e9f0f8}.docx-wrapper{min-width:max-content}</style>
      </head><body>${page.innerHTML}</body></html>`
  } catch {
    if (!current.signal.aborted) emit('failed')
  }
}

watch(() => props.url, () => void read(), { immediate: true })
onBeforeUnmount(() => request?.abort())
</script>

<template>
  <iframe v-if="documentHTML" class="filing-word-frame" sandbox="" title="Word 原文版式" :srcdoc="documentHTML" />
  <p v-else class="word-layout-state muted" role="status">正在读取 Word 原文版式…</p>
</template>

<style scoped>
.filing-word-frame { display: block; width: 100%; height: var(--review-pane-height); border: 0; }
.word-layout-state { padding: 1rem; }
</style>
