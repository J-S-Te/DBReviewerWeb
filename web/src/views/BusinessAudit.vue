<script setup lang="ts">
import { ChevronLeft, ChevronRight, Download, Search } from '@lucide/vue'
import { computed, onScopeDispose, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import AsyncState from '../components/AsyncState.vue'
import { params } from '../lib/api'
import { formatTime } from '../lib/domain'
import { queryValue, usePagedList } from '../lib/paging'

const activityCategories: Record<string, string> = { auth: '登录认证', operation: '操作事件' }
const activityOutcomes: Record<string, string> = { success: '成功', failure: '失败', denied: '拒绝' }
const deviceLabels: Record<string, string> = { pc: 'PC', mobile: '手机', tablet: '平板', bot: '机器人', unknown: '未知' }

interface ActivityItem {
  id: string
  category: 'auth' | 'operation'
  action: string
  actionLabel: string
  outcome: 'success' | 'failure' | 'denied'
  operator: string
  occurredAt: string
  loginAt: string
  logoutAt?: string
  sourceIp: string
  browser: string
  os: string
  deviceType: string
  method?: string
  routePattern?: string
  statusCode?: number
}

const route = useRoute()
// usePagedList 经 api() 自动补 /api/v1；这里只能传业务相对路径，避免路径重复。
const { keyword, filter: category, extraFilter: outcome, page, loading, failure, load, search, reset, nextPage, previousPage }
  = usePagedList<ActivityItem>(() => '/audit', 'category', () => 'outcome')
const exportURL = computed(() => '/api/v1/audit/export' + params({
  category: queryValue(route.query.category), outcome: queryValue(route.query.outcome), q: queryValue(route.query.q),
}))
const exporting = ref(false)
const exportFailure = ref('')
const exportUnavailable = '暂时无法导出审计日志，请稍后重试。'
const exportErrors: Partial<Record<number, string>> = {
  400: '请核对审计类别、结果和关键词。',
  401: '登录状态已失效，请重新登录后再导出。',
  403: '当前账号无权导出审计日志。',
  422: '当前筛选结果超过导出上限，请缩小筛选范围后重试。',
}
let exportRequest: AbortController | undefined

/** 在筛选条件变化或离开页面时取消旧下载并清除提示。 */
function resetExport() {
  exportRequest?.abort()
  exportRequest = undefined
  exporting.value = false
  exportFailure.value = ''
}

/** 导出已应用筛选的审计日志，并在当前页面反馈下载错误。 */
async function downloadAudit() {
  if (exporting.value) return
  const controller = new AbortController()
  exportRequest = controller
  exporting.value = true
  exportFailure.value = ''
  try {
    const response = await fetch(exportURL.value, { signal: controller.signal, redirect: 'error' })
    if (exportRequest !== controller) return
    if (!response.ok || response.headers.get('Content-Type') !== 'text/csv; charset=utf-8') {
      exportFailure.value = exportErrors[response.status] ?? exportUnavailable
      if (response.status === 401) window.dispatchEvent(new Event('grade-business-session-expired'))
      return
    }
    const contents = await response.blob()
    if (exportRequest !== controller) return
    const objectURL = URL.createObjectURL(contents)
    const link = document.createElement('a')
    link.href = objectURL
    link.download = '审计日志.csv'
    link.click()
    window.setTimeout(() => URL.revokeObjectURL(objectURL), 30000)
  } catch {
    if (exportRequest === controller) exportFailure.value = exportUnavailable
  } finally {
    if (exportRequest === controller) {
      exportRequest = undefined
      exporting.value = false
    }
  }
}

watch(exportURL, resetExport, { flush: 'sync' })
onScopeDispose(resetExport)
</script>

<template>
  <section class="v2-list" aria-label="审计日志">
    <p class="muted" role="note">区县和市级监管员仅显示授权辖区内的审计记录；超级管理员可以查看全部数据。</p>
    <form class="v2-list-toolbar" @submit.prevent="search">
      <div class="v2-toolbar-row">
        <label class="field">
          <span>审计类别</span>
          <select v-model="category" @change="search">
            <option value="">全部类别</option>
            <option v-for="(label, value) in activityCategories" :key="value" :value="value">{{ label }}</option>
          </select>
        </label>
        <label class="field">
          <span>成功与否</span>
          <select v-model="outcome" @change="search">
            <option value="">全部结果</option>
            <option v-for="(label, value) in activityOutcomes" :key="value" :value="value">{{ label }}</option>
          </select>
        </label>
        <label class="field filter-keyword">
          <span>关键词</span>
          <input v-model="keyword" type="search" maxlength="120" placeholder="操作人、操作事件、IP 或浏览器">
        </label>
        <button class="button primary" type="submit"><Search :size="16" aria-hidden="true" />查询</button>
        <button class="button neutral" type="button" @click="reset">重置</button>
        <button class="button neutral" type="button" title="导出已应用筛选的审计日志"
          :disabled="loading || !!failure || exporting" @click="downloadAudit">
          <Download :size="16" aria-hidden="true" />{{ exporting ? '导出中…' : '导出日志' }}
        </button>
      </div>
      <p v-if="exportFailure" class="danger-text" role="alert">{{ exportFailure }}</p>
    </form>

    <div class="panel v2-list-table">
      <AsyncState :loading="loading" :error="failure" :empty="!page.items.length"
        empty-text="暂无登录与操作审计记录。" @retry="load">
        <div class="table-wrap">
          <table class="data-table audit-activity-table">
            <thead><tr>
              <th>操作人</th><th>操作事件</th><th>成功与否</th><th>发生时间</th>
              <th>登录时间</th><th>登出时间</th><th>登录真实IP</th><th>浏览器型号</th><th>操作系统</th><th>登录终端</th>
            </tr></thead>
            <tbody>
              <tr v-for="item in page.items" :key="item.id">
                <td>{{ item.operator || '—' }}</td>
                <td class="audit-object">
                  <span>{{ item.actionLabel }}</span>
                  <small v-if="item.routePattern">{{ item.method }} {{ item.routePattern }}</small>
                  <small v-if="item.statusCode" class="muted">HTTP {{ item.statusCode }}</small>
                </td>
                <td><span class="level-tag" :data-outcome="item.outcome">{{ activityOutcomes[item.outcome] ?? item.outcome }}</span></td>
                <td>{{ formatTime(item.occurredAt) }}</td>
                <td>{{ item.loginAt ? formatTime(item.loginAt) : '—' }}</td>
                <td>{{ item.logoutAt ? formatTime(item.logoutAt) : '—' }}</td>
                <td>{{ item.sourceIp || '—' }}</td>
                <td>{{ item.browser || '—' }}</td>
                <td>{{ item.os || '—' }}</td>
                <td>{{ deviceLabels[item.deviceType] ?? '未知' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </AsyncState>

      <footer v-if="!loading && !failure" class="panel-footer pager">
        <span>本页 {{ page.items.length }} 条</span>
        <div>
          <button class="button neutral small" type="button" :disabled="!route.query.cursor" @click="previousPage">
            <ChevronLeft :size="16" aria-hidden="true" />上一页
          </button>
          <button class="button neutral small" type="button" :disabled="!page.nextCursor" @click="nextPage">
            下一页<ChevronRight :size="16" aria-hidden="true" />
          </button>
        </div>
      </footer>
    </div>
  </section>
</template>

<style scoped>
.audit-object { min-width: 13rem; max-width: 38rem; white-space: normal; overflow-wrap: anywhere; }
.audit-object .level-tag { margin-right: 8px; }
.audit-object small { display: block; margin-top: 4px; }
.audit-activity-table td { vertical-align: top; }
.audit-activity-table th, .audit-activity-table td { white-space: nowrap; }
.audit-activity-table .audit-object { white-space: normal; }
.audit-activity-table .level-tag[data-outcome="success"] { color: #1f7a4d; background: #e4f5eb; }
.audit-activity-table .level-tag[data-outcome="failure"] { color: #a03b2b; background: #fbe9e5; }
.audit-activity-table .level-tag[data-outcome="denied"] { color: #8a5700; background: #fff1d7; }
</style>
