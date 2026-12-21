<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue'
import { formatTime, materials } from '../lib/domain'
import { useSubmissionCheck, type SubmissionCheckInput } from '../lib/filingSubmissionCheck'

const props = defineProps<SubmissionCheckInput>()
const { busy, hint, failure, result, check, invalidate } = useSubmissionCheck(props)

const status = {
  identical: '与导出件字节一致',
  changed: '原文有变化',
  manual: '需人工核对',
  wrong_kind: '与另一类导出件相同，请检查材料类别',
}

// 离开当前页面后，其他标签页可能已导出新版本或替换了原件。
onMounted(() => document.addEventListener('visibilitychange', invalidate))
onUnmounted(() => document.removeEventListener('visibilitychange', invalidate))
</script>

<template>
  <section class="submission-check" aria-label="送审件核验">
    <header>
      <h3>送审件核验</h3>
      <button v-if="!hint" type="button" class="button neutral" :disabled="busy" @click="check">
        {{ busy ? '核验中…' : result ? '重新核验' : '核验送审件' }}
      </button>
    </header>
    <p v-if="hint" class="muted">{{ hint }}</p>
    <p v-else-if="!result" class="muted">
      {{ filingId ? '核对已上传的两份原件与关联任务的最新导出。' :
        '点击后将所选双件发送到本平台，与清单对应的最新导出比对。' }}
      核验不保存材料、不调用模型，也不会提交审核。
    </p>
    <p v-if="failure" role="alert" class="form-message warning-message">
      {{ failure }} 本次未完成核验，请人工核对。
    </p>
    <div v-if="result" aria-live="polite">
      <p>任务第 {{ result.revision }} 版 · 对象 {{ result.objectIndex + 1 }} ·
        {{ formatTime(result.exportedAt) }} 导出
        <span v-if="result.version"> · 办件第 {{ result.version }} 版</span>
      </p>
      <article v-for="doc in result.documents" :key="doc.kind">
        <header>
          <strong>{{ materials.filings[doc.kind] }} · {{ doc.fileName }}</strong>
          <strong :class="{ attention: doc.status !== 'identical' }">{{ status[doc.status] }}</strong>
        </header>
        <p v-if="doc.reason">{{ doc.reason }}</p>
        <p v-if="doc.differenceCount">
          共 {{ doc.differenceCount }} 处同序段落文字不同，下方显示前 {{ doc.differences?.length }} 处。
        </p>
        <div v-for="item in doc.differences" :key="item.paragraph" class="excerpt">
          <strong>第 {{ item.paragraph }} 段</strong>
          <p>导出件　{{ item.exported || '（空段）' }}</p>
          <p>送审件　{{ item.actual || '（空段）' }}</p>
        </div>
        <details v-if="doc.fields?.length">
          <summary>关键字段原文</summary>
          <div v-for="field in doc.fields" :key="field.label" class="excerpt">
            <strong>{{ field.label }}线索 · 第 {{ field.paragraph }} 段</strong>
            <p>导出件　{{ field.exported }}</p>
            <p>送审件　{{ field.actual || '（空段）' }}</p>
          </div>
        </details>
        <details>
          <summary>文件摘要（SHA-256）</summary>
          <p>导出件　<code>{{ doc.exportDigest }}</code></p>
          <p>送审件　<code>{{ doc.actualDigest }}</code></p>
        </details>
      </article>
      <p class="muted">字段仅按导出原文定位，同序段落可能错位。签章、图片、表格布局与补充附件请人工核对。
        文件变化后，原自查结果仅适用于生成稿。</p>
    </div>
  </section>
</template>

<style scoped>
.submission-check {
  margin-block: 16px;
  padding: 16px;
  border: 1px solid var(--line);
  border-radius: 8px;
  overflow-wrap: anywhere;
}
header { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; justify-content: space-between; }
h3, p { margin: 0; }
h3 { font-size: 15px; }
p, details { margin-top: 8px; font-size: 13px; line-height: 1.6; }
article { padding-top: 12px; margin-top: 12px; border-top: 1px solid var(--line); font-size: 14px; }
summary { cursor: pointer; font-weight: 500; }
.attention { color: var(--c-danger); }
.excerpt { background: var(--c-surface-2); border-radius: 6px; padding: 10px; margin-top: 8px; }
.excerpt p { white-space: pre-wrap; }
</style>
