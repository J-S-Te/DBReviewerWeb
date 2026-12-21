<script setup lang="ts">
import type { filingReviewRounds } from '../lib/filingCorrections'

defineProps<{ round: ReturnType<typeof filingReviewRounds>[number] }>()
</script>

<template>
  <div v-if="round.materialSummary || round.items?.length || round.response" class="filing-review-round">
    <p v-if="round.materialSummary">送审材料第 {{ round.revision }} 版 · {{ round.materialSummary }}</p>
    <div v-for="(item, index) in round.items" :key="index" class="review-item">
      <strong>{{ index + 1 }}. {{ item.target }}</strong>
      <p>{{ item.requirement }}</p>
      <p v-if="round.replies.has(index)">答复 · {{ round.replies.get(index) }}</p>
    </div>
    <template v-if="round.response && !round.items?.length">
      <p v-for="answer in round.response.answers" :key="answer.itemIndex">
        退回版本 {{ round.response.returnVersion }} 第 {{ answer.itemIndex + 1 }} 项答复 · {{ answer.reply }}
      </p>
    </template>
  </div>
</template>

<style scoped>
.filing-review-round { overflow-wrap: anywhere; white-space: pre-wrap; }
.review-item { padding: 8px 0; border-bottom: 1px solid var(--line); }
</style>
