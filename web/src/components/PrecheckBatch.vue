<script setup lang="ts">
defineProps<{ jobId: string }>()
</script>

<template>
  <details class="precheck-batch">
    <summary :title="jobId">审核批次 {{ jobId.slice(0, 8) }}</summary>
    <code>{{ jobId }}</code>
  </details>
</template>

<style scoped>
.precheck-batch { min-width: 0; font-size: .83rem; font-variant-numeric: tabular-nums; }
.precheck-batch summary { color: var(--primary, #155f9e); cursor: pointer; }
.precheck-batch code { overflow-wrap: anywhere; user-select: all; }
</style>
