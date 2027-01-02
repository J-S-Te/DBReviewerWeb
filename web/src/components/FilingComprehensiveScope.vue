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
      <span class="audit-scope-overview">
        <strong>{{ reasons.length ? '本批审核范围不完整' : '全面审核明细' }}</strong>
        <span v-if="reasons.length" class="audit-scope-reason">技术异常与未完成范围 · 展开查看</span>
        <span v-if="detail" class="audit-scope-count">核对明细 {{ detail.reviewed }} 项</span>
      </span>
      <span v-if="detail?.materialNotice" class="relation-summary">{{ detail.materialNotice }}</span>
      <span v-if="reviewSummary" class="relation-summary">终审卡片 · {{ reviewSummary }}</span>
      <span v-else-if="detail" class="relation-summary">存疑明细 {{ detail.unresolved }} 项</span>
      <span v-if="relationSummary" class="relation-summary">{{ relationSummary }}</span>
    </summary>
    <ul v-if="reasons.length">
      <li v-for="reason in reasons" :key="reason">{{ reason }}</li>
    </ul>
    <p v-if="detail">核对明细中有 {{ detail.unresolved }} 条存疑。问题按终审卡片统计，同一问题可以有多条依据。</p>
    <p v-if="reasons.length">未完成的核验不计为通过。技术异常不进入人工待核或补正告知单。</p>
  </details>
</template>

<style scoped>
.audit-scope { margin-block-start: .55rem; padding: .55rem .7rem; border: 1px solid #dce7f2; border-radius: 8px; background: #fff; color: #425d78; font-size: .8rem; line-height: 1.55; overflow-wrap: anywhere; }
.audit-scope.incomplete { border-color: #efd49e; background: #fff8e9; color: #6f4e1b; }
summary { cursor: pointer; }
.audit-scope summary { display: flex; flex-direction: column; gap: .18rem; }
.audit-scope summary span { margin-inline-start: 0; }
.audit-scope-overview { display: flex; flex-wrap: wrap; align-items: center; gap: .25rem .45rem; }
.audit-scope-overview strong { color: #31516f; font-size: .82rem; font-weight: 600; }
.audit-scope.incomplete .audit-scope-overview strong { color: inherit; }
.audit-scope-reason { color: #8a6422; }
.audit-scope-count { padding: .02rem .42rem; border-radius: 999px; background: #eaf2fb; color: #3e5c7b; font-size: .74rem; }
.relation-summary { display: block; margin: 0; color: #637a91; font-size: .77rem; font-weight: 400; }
p, ul { margin: .35rem 0 0; }
ul { padding-left: 1.2rem; }
</style>
