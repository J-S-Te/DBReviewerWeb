<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft } from '@lucide/vue'
import InstitutionReportImport from '../components/InstitutionReportImport.vue'
import { queryValue } from '../lib/paging'

const route = useRoute()
const router = useRouter()
const institution = computed(() => queryValue(route.query.institution).trim())
const scopeQuery = computed(() => ({ institution: institution.value || undefined }))

/**
 * 用途 打开刚生成的单份报告草稿。
 * 参数 id 为服务端确认的新报告标识。
 * 返回值 跳转至报告详情的任务。
 */
function openDraft(id: string) {
  return router.push({ path: '/institution/reports/' + encodeURIComponent(id), query: scopeQuery.value })
}
</script>

<template>
  <section class="form-page" aria-labelledby="new-report-title">
    <RouterLink class="back-link" :to="{ path: '/institution/reports', query: scopeQuery }">
      <ArrowLeft :size="16" aria-hidden="true" />返回报告列表
    </RouterLink>
    <header class="page-header">
      <div>
        <h1 id="new-report-title">新建测评报告</h1>
        <p>生成草稿后，可在详情中补充材料并提交审核。</p>
      </div>
    </header>
    <InstitutionReportImport v-if="institution" :key="institution" :institution="institution" single
      @draft-created="openDraft" />
    <p v-else class="form-message warning-message" role="alert">请先在机构报送页选择测评机构。</p>
  </section>
</template>
