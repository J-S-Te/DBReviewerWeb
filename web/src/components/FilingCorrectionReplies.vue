<script setup lang="ts">
import { correctionTextLimit, validCorrectionText, type useFilingReplies } from '../lib/filingCorrections'

defineProps<{ replies: ReturnType<typeof useFilingReplies>; disabled: boolean }>()
defineEmits<{ reload: [] }>()
</script>

<template>
  <p v-if="replies.unavailable" class="form-message warning-message" role="alert">
    暂时无法核对本轮退回要求，请刷新后再提交。
    <button type="button" class="text-action" :disabled="disabled" @click="$emit('reload')">刷新详情</button>
  </p>
  <section v-else-if="replies.items.length" class="panel detail-panel" aria-label="补正答复">
    <header class="panel-heading panel-compact">
      <h2>补正答复</h2>
      <small class="muted" role="status">
        已答复 {{ replies.answers.filter(reply => validCorrectionText(reply, correctionTextLimit)).length }}
        / {{ replies.items.length }} 项
      </small>
    </header>
    <div class="reply-fields">
      <p class="muted">
        请逐项说明修改内容和位置，每项最多 {{ correctionTextLimit }} 字。答复仅在本页暂存，重新提交时随原备案送审。
      </p>
      <p v-if="replies.transferIssue" class="form-message warning-message" role="alert">
        {{ replies.transferIssue }}
      </p>
      <div v-for="(item, index) in replies.items" :key="index">
        <label class="field">
          <strong>{{ index + 1 }}. {{ item.target }}</strong>
          <span>{{ item.requirement }}</span>
          <textarea v-model="replies.answers[index]" required rows="2" :disabled="disabled"
            :aria-label="'补正答复 ' + (index + 1) + '，' + item.target" placeholder="填写本项修改说明" />
          <small v-if="replies.answers[index] && !validCorrectionText(replies.answers[index], correctionTextLimit)"
            class="form-message warning-message" role="alert">请填写 1 至 {{ correctionTextLimit }} 字的有效答复。</small>
        </label>
        <div v-if="replies.suggestions[index]" class="reply-proposal">
          <strong>助手草稿</strong>
          <span>{{ replies.suggestions[index] }}</span>
          <button type="button" class="button neutral small" :disabled="disabled || !!replies.answers[index]"
            @click="replies.accept(index)">确认带入第 {{ index + 1 }} 项</button>
          <small class="muted">{{ replies.answers[index] ? '已保留本项手填内容。' : '请先核实实际送审材料。' }}</small>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.reply-fields { display: grid; gap: 12px; padding: 16px; overflow-wrap: anywhere; }
.reply-fields .field > span { white-space: pre-wrap; }
.reply-proposal { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 10px;
  margin-top: 8px; border-radius: 8px; background: var(--c-primary-50); }
</style>
