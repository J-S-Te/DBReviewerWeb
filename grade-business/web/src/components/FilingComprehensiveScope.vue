<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { reviewPageUpdated } from '../lib/filingReviewVersion'
import type { FilingAuditCoverage } from '../lib/domain'
import { auditReviewSummary, auditRelationSummary, auditScopeLimitations } from '../lib/precheckProgress'

const props = defineProps<{ coverage?: FilingAuditCoverage }>()
const reasons = computed(() => auditScopeLimitations(props.coverage))
const reviewSummary = computed(() => auditReviewSummary(props.coverage))
const detail = computed(() => props.coverage?.comprehensive)
const relationSummary = computed(() => auditRelationSummary(detail.value))

const outdated = ref(false)
let lastCheck = 0

/**
 * 用途 在进入或切回审核结果页时检测发布切换，避免频繁请求和丢失尚未保存的意见。
 * 参数 无。
 * 返回值 异步完成版本检查，不改动本次审核结果及其覆盖状态。
 */
async function checkVersion() {
  if (typeof document === 'undefined' || outdated.value || Date.now() - lastCheck < 30000) return
  const entry = document.querySelector?.('script[type="module"][src^="/assets/index-"]')?.getAttribute('src')
  if (!entry) return
  lastCheck = Date.now()
  outdated.value = await reviewPageUpdated(entry)
}

onMounted(() => {
  void checkVersion()
  if (typeof window !== 'undefined') window.addEventListener?.('focus', checkVersion)
})
onBeforeUnmount(() => {
  if (typeof window !== 'undefined') window.removeEventListener?.('focus', checkVersion)
})
</script>

<template>
  <p v-if="outdated" class="form-message warning-message" role="status">
    审核页面已更新，保存批注后刷新即可查看新版说明。刷新不会改变已保存的审核结果。
  </p>
  <details v-if="detail || reasons.length || reviewSummary" class="audit-scope" :class="{ incomplete: reasons.length }">
    <summary>
      <span v-if="detail?.materialNotice" class="relation-summary">{{ detail.materialNotice }}</span>
      {{ reasons.length ? '本批审核范围不完整 · 查看原因' : '全面审核明细' }}
      <span v-if="detail">核对明细 {{ detail.reviewed }} 项</span>
      <span v-if="reviewSummary" class="relation-summary">终审卡片 · {{ reviewSummary }}</span>
      <span v-else-if="detail">存疑明细 {{ detail.unresolved }} 项</span>
      <span v-if="relationSummary" class="relation-summary">{{ relationSummary }}</span>
    </summary>
    <ul v-if="reasons.length">
      <li v-for="reason in reasons" :key="reason">{{ reason }}</li>
    </ul>
    <p v-if="detail">核对明细中有 {{ detail.unresolved }} 条存疑。问题按终审卡片统计，同一问题可以有多条依据。</p>
    <p v-if="reasons.length">未完成的核验不计为通过，材料待核和外部待查单独统计。</p>
  </details>
</template>

<style scoped>
.audit-scope { padding: 6px 10px; font-size: 13px; line-height: 1.55; overflow-wrap: anywhere; }
.audit-scope.incomplete { color: #804900; background: #fff7e2; border-radius: 6px; }
summary { cursor: pointer; font-weight: 600; }
summary span { margin-inline-start: 8px; font-weight: 400; }
.relation-summary { display: block; margin: 2px 0 0; }
p, ul { margin: 4px 0; }
ul { padding-left: 20px; }
</style>
