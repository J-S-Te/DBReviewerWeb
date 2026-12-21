<script setup lang="ts">
import type { FilingRuleEvidence } from '../lib/domain'

defineProps<{
  before?: FilingRuleEvidence[]
  after?: FilingRuleEvidence[]
  change?: 'modified' | 'added' | 'removed'
}>()
</script>

<template>
  <div class="quotes">
    <div v-for="side in [
      { title: '补正前', entries: before, absent: change === 'added' },
      { title: '重新提交后', entries: after, absent: change === 'removed' },
    ]" :key="side.title" class="side">
      <strong>{{ side.title }}</strong>
      <div v-for="(entry, index) in side.entries" :key="index">
        <small class="muted">
          {{ [entry.fileName, entry.location].filter(Boolean).join(' · ') || '未提供出处' }}
        </small>
        <blockquote>{{ entry.quote || '未提取到原文' }}</blockquote>
      </div>
      <p v-if="!side.entries?.length" class="muted">
        {{ side.absent ? '此版本无此内容' : '暂无可核对的原文' }}
      </p>
    </div>
  </div>
</template>

<style scoped>
.quotes {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 20rem), 1fr));
  gap: .65rem;
  margin-top: .5rem;
}
.side {
  padding: .6rem .85rem;
  background: var(--c-bg);
  border-radius: var(--radius-sm);
  min-width: 0;
}
.side:last-child { background: var(--c-primary-50); }
.side strong { font-size: .9rem; }
.side small { display: block; margin-top: .35rem; }
blockquote { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
