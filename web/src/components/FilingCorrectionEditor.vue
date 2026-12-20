<script setup lang="ts">
import type { FilingCorrectionItem } from '../lib/domain'
import { correctionItemLimit, correctionTargetLimit, correctionTextLimit,
  validCorrectionText } from '../lib/filingCorrections'

defineProps<{ disabled: boolean; error?: string }>()
const items = defineModel<FilingCorrectionItem[]>({ required: true })
</script>

<template>
  <section class="correction-editor" aria-label="公开补正项">
    <p>退回原因和补正项将向申请方公开，请核对内容并去除内部意见。</p>
    <small class="muted">可添加至多 {{ correctionItemLimit }} 项，申请方重提时须逐项答复。</small>
    <fieldset v-for="(item, index) in items" :key="index" :disabled="disabled">
      <legend>补正项 {{ index + 1 }}</legend>
      <label class="field">
        <span>材料或字段位置（最多 {{ correctionTargetLimit }} 字）</span>
        <input v-model="item.target" required placeholder="例如备案表第 2 页，单位地址"
          :aria-invalid="!validCorrectionText(item.target, correctionTargetLimit)">
      </label>
      <label class="field">
        <span>补正要求（最多 {{ correctionTextLimit }} 字）</span>
        <textarea v-model="item.requirement" required rows="2" placeholder="请说明需要核对或补充的内容"
          :aria-invalid="!validCorrectionText(item.requirement, correctionTextLimit)" />
      </label>
      <button type="button" class="text-action" @click="items.splice(index, 1)">移除此项</button>
    </fieldset>
    <p v-if="error" class="form-message warning-message" role="status">{{ error }}</p>
    <button class="button neutral small" type="button" :disabled="disabled || items.length >= correctionItemLimit"
      @click="items.push({ target: '', requirement: '' })">添加补正项</button>
  </section>
</template>

<style scoped>
.correction-editor, .correction-editor fieldset { display: grid; gap: 8px; margin-top: 12px; min-width: 0; }
.correction-editor fieldset { padding: 12px; border: 1px solid var(--line); border-radius: 6px; }
.correction-editor button { justify-self: start; }
.correction-editor [aria-invalid=true]:not(:placeholder-shown) { border-color: #b54708; }
</style>
