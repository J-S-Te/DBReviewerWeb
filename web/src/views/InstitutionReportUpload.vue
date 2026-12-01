<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import ReportBatchUpload from '../components/ReportBatchUpload.vue'
import { queryValue } from '../lib/paging'

const route = useRoute()
const institution = computed(() => queryValue(route.query.institution).trim())
</script>

<template>
  <section class="v2-list" aria-label="新建测评报告">
    <RouterLink class="back-link" :to="{ path: '/institution/reports', query: { institution } }">
      ‹ 返回测评报告
    </RouterLink>
    <header class="v2-page-head"><h1>新建测评报告</h1></header>
    <ReportBatchUpload v-if="institution" :institution="institution" single />
    <p v-else class="form-message warning-message">请先在机构报送页选择测评机构。</p>
  </section>
</template>
