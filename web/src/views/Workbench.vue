<script setup lang="ts">
import { computed } from 'vue'
import AsyncState from '../components/AsyncState.vue'
import { dashboardTabLocation } from '../lib/dashboard'
import { hazardStatuses } from '../lib/hazards'
import { businessBadge } from '../lib/scopedBusiness'
import { refreshWorkbench, workbench } from '../lib/workbench'
import { describeDeadline, workbenchTaskLink, type WorkbenchTask } from '../lib/workbenchItems'

const shortcuts = [
  { to: '/filings', name: '等级保护审核', icon: '▤' },
  { to: '/archives/units', name: '全息档案', icon: '◫' },
  { to: '/alerts', name: '监测预警', icon: '⚠' },
  { to: '/knowledge', name: '智能体', icon: '✦' },
  { to: dashboardTabLocation, name: '驾驶舱', icon: '◉' },
  { to: '/audit', name: '系统管理', icon: '⚙' },
]
const formatNumber = new Intl.NumberFormat('zh-CN')
const { overview: data, loading, failure } = workbench
const remediation = computed(() => data.value?.remediation)
const figures = computed(() => {
  const current = data.value
  return [
    { number: current?.filingTotal, label: '备案总数',
      help: current && `本年新增 ${current.filingsThisYear}`, color: 'blue' },
    { number: current?.implementationOpen, label: '实施报备中',
      help: current && `待监管复核 ${current.implementationInReview}`, color: 'teal' },
    { number: current && current.reportInitial + current.reportFinal, label: '测评待审核',
      help: current && `初审 ${current.reportInitial} / 终审 ${current.reportFinal}`, color: 'warn' },
    { number: current?.activeAlerts, label: '活跃预警', help: '站内待处理及处理中预警', color: 'purple' },
  ]
})
const completionRate = computed(() => data.value?.hazardTotal
  ? `${Math.round(data.value.hazardClosed * 100 / data.value.hazardTotal)}%` : '—')
const tasks = computed(() => {
  const entries = data.value?.tasks ?? []
  const queue: readonly WorkbenchTask[] = data.value?.workflow ? entries : [
    ...entries,
    ...(remediation.value?.pendingPlans ?? []).map(plan => ({
      ...plan, resource: 'remediations' as const, label: '整改规划审核', number: plan.reportNumber,
      status: 'pending_review',
    })),
    ...(remediation.value?.items ?? []).map(item => ({
      ...item, resource: 'hazards' as const, label: hazardStatuses[item.status], number: item.description,
    })),
  ]
  return [...queue].sort((a, b) => (a.deadline ?? '9999-12-31').localeCompare(b.deadline ?? '9999-12-31'))
    .map(task => ({ ...task, to: workbenchTaskLink(task), deadlineInfo: describeDeadline(task.deadline),
      badge: businessBadge(task.status ?? (task.resource === 'filing-applications' ? 'pending_final' : 'pending_initial')),
    }))
})
const queueCount = computed(() => data.value?.workflow?.pending ?? tasks.value.length)

</script>

<template>
  <section>
    <header class="v2-page-head">
      <div><h1>工作台</h1><p>态势总览 · 待我审核 · 临期提醒 · 快捷入口</p></div>
      <RouterLink class="button primary" :to="dashboardTabLocation" target="_blank" rel="noopener">
        ＋ 打开指挥驾驶舱
      </RouterLink>
    </header>

    <div class="v2-stat-grid" aria-label="态势总览">
      <article v-for="figure in figures" :key="figure.label" class="v2-stat-card" :data-color="figure.color">
        <strong>{{ figure.number === undefined ? '—' : formatNumber.format(figure.number) }}</strong>
        <span>{{ figure.label }}</span>
        <small>{{ figure.help || '—' }}</small>
      </article>
    </div>

    <div class="v2-kpi-grid">
      <section class="panel v2-card-pad" aria-labelledby="workbench-queue">
        <header class="v2-section-header">
          <h2 id="workbench-queue">待我审核<span v-if="data">（{{ formatNumber.format(queueCount) }} 项）</span></h2>
          <button class="button neutral small" type="button" :disabled="loading" @click="refreshWorkbench">刷新待办</button>
        </header>
        <AsyncState :loading="loading && !data" :error="failure && !tasks.length ? failure : ''"
          :empty="!tasks.length" empty-text="当前没有待办理事项。" @retry="refreshWorkbench">
          <div class="table-wrap v2-workbench-table">
            <table class="data-table">
              <thead><tr><th>待办事项</th><th>上下文说明</th><th>剩余时限</th><th>操作</th></tr></thead>
              <tbody>
                <tr v-for="item in tasks" :key="item.resource + ':' + item.id">
                  <td><span class="status-badge" :class="item.badge"><span aria-hidden="true"></span>{{ item.label }}</span></td>
                  <td>{{ item.systemName }}<template v-if="item.number"> · {{ item.number }}</template></td>
                  <td class="deadline-cell" :data-urgency="item.urgency ?? item.deadlineInfo.urgency">
                    <time v-if="item.deadline" :datetime="item.deadline">{{ item.deadlineInfo.text }}</time>
                    <small v-if="item.deadline" class="muted">{{ item.deadline }}</small>
                    <span v-else class="muted">{{ item.deadlineInfo.text }}</span>
                  </td>
                  <td><RouterLink class="text-action" :to="item.to">直达处理</RouterLink></td>
                </tr>
              </tbody>
            </table>
          </div>
        </AsyncState>
        <p v-if="queueCount > tasks.length" class="muted queue-note">当前显示前 {{ tasks.length }} 项，完整清单可在各业务模块查看。</p>
        <p v-if="failure && tasks.length" class="form-message error-message" role="status">{{ failure }}</p>
      </section>

      <aside class="panel v2-card-pad" aria-label="关键指标和临期提醒">
        <header class="v2-section-header"><h2>关键指标</h2></header>
        <div class="v2-rate-grid">
          <div><strong>{{ completionRate }}</strong><small>整改完成率</small></div>
          <div><strong>—</strong><small>等保覆盖率</small></div>
        </div>
        <header class="v2-section-header"><h2>临期提醒</h2></header>
        <div v-if="data?.workflow" class="v2-task-list" aria-label="工作流期限">
          <div class="v2-task-card" data-color="danger">
            <strong>工作流已逾期 {{ data.workflow.overdue }} 项</strong>
          </div>
          <div class="v2-task-card" data-color="warn">
            <strong>工作流即将到期 {{ data.workflow.near }} 项</strong>
          </div>
        </div>
        <div v-if="data?.reviewDeadlines" class="v2-task-list" aria-label="备案与测评审核时限">
          <div class="v2-task-card" data-color="warn">
            <strong>审核已逾期 {{ data.reviewDeadlines.overdue }} 项</strong><small>备案与测评审核</small>
          </div>
          <div class="v2-task-card" data-color="blue">
            <strong>10 日内到期 {{ data.reviewDeadlines.near }} 项</strong><small>备案与测评审核</small>
          </div>
          <div class="v2-task-card" data-color="teal">
            <strong>11–30 日内到期 {{ data.reviewDeadlines.upcoming }} 项</strong><small>备案与测评审核</small>
          </div>
        </div>
        <div v-if="remediation" class="v2-task-list">
          <RouterLink class="v2-task-card" data-color="warn" :to="{ path: '/hazards', query: { due: 'overdue' } }">
            <strong>已逾期 {{ remediation.overdue }} 项</strong><small>已逾期隐患</small>
          </RouterLink>
          <RouterLink class="v2-task-card" data-color="blue" :to="{ path: '/hazards', query: { due: 'within_10_days' } }">
            <strong>10 日内到期 {{ remediation.dueWithin10Days }} 项</strong><small>临期隐患</small>
          </RouterLink>
          <div v-if="data" class="v2-task-card" data-color="teal">
            <strong>30 日内到期 {{ data.hazardDueWithin30Days }} 项</strong><small>未销项隐患</small>
          </div>
        </div>
        <nav v-if="remediation" aria-label="整改待办筛选" class="v2-metric-links">
          <RouterLink class="text-action" :to="{ path: '/remediations', query: { status: 'pending_review' } }">待审核整改规划 {{ remediation.pendingPlanReview }}</RouterLink>
          <RouterLink class="text-action" :to="{ path: '/hazards', query: { status: 'pending_review' } }">待复核隐患 {{ remediation.pendingReview }}</RouterLink>
        </nav>
      </aside>
    </div>

    <section class="panel v2-card-pad v2-quick-panel" aria-labelledby="quick-title">
      <header class="v2-section-header"><h2 id="quick-title">快捷入口</h2></header>
      <nav class="v2-quick-grid" aria-label="快捷入口">
        <template v-for="item in shortcuts" :key="item.name">
          <RouterLink v-if="item.to" class="v2-quick" :to="item.to"
            :target="item.to === dashboardTabLocation ? '_blank' : undefined"
            :rel="item.to === dashboardTabLocation ? 'noopener' : undefined">
            <span class="v2-quick-icon" aria-hidden="true">{{ item.icon }}</span>{{ item.name }}
          </RouterLink>
          <span v-else class="v2-quick v2-unavailable" aria-disabled="true" title="本地版本尚未接入">
            <span class="v2-quick-icon" aria-hidden="true">{{ item.icon }}</span>{{ item.name }}
          </span>
        </template>
      </nav>
    </section>
  </section>
</template>

<style scoped>
.v2-stat-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 14px; margin-bottom: 16px; }
.v2-stat-card {
  position: relative; overflow: hidden; background: var(--paper); border: 1px solid var(--line);
  border-radius: var(--radius); padding: 16px; box-shadow: var(--shadow-1);
}
.v2-stat-card::before {
  content: ""; position: absolute; inset: 0 auto 0 0; width: 4px; background: var(--marker, var(--c-info-bg));
}
[data-color="teal"] { --marker: var(--c-teal); }
[data-color="warn"] { --marker: var(--c-warn); }
[data-color="danger"] { --marker: var(--c-danger); }
[data-color="purple"] { --marker: var(--c-purple-bg); }
.v2-stat-card strong, .v2-stat-card span, .v2-stat-card small { display: block; }
.v2-stat-card strong { color: var(--c-primary-700); font-size: 26px; line-height: 1.1; }
.v2-stat-card span { margin-top: 4px; font-size: 13px; color: var(--muted); }
.v2-stat-card small { margin-top: 8px; font-size: 12px; color: var(--c-text-3); }
.v2-kpi-grid { display: grid; grid-template-columns: minmax(0, 2fr) minmax(0, 1fr); gap: 16px; }
.v2-card-pad { padding: 16px; }
.v2-section-header {
  display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 12px;
}
.v2-section-header h2 {
  display: flex; align-items: center; gap: 8px; font-size: 14px; font-weight: 600; letter-spacing: normal;
}
.v2-section-header h2::before { content: ""; width: 3px; height: 14px; border-radius: 2px; background: var(--primary); }
.v2-workbench-table .data-table { min-width: 470px; }
.v2-workbench-table .data-table :is(td, th) { padding: 8px 10px; }
.deadline-cell time { font-weight: 600; }
.deadline-cell small { display: block; margin-top: 2px; }
.deadline-cell[data-urgency="overdue"] time { color: var(--c-danger); }
.deadline-cell[data-urgency="near"] time { color: var(--c-warn); }
.queue-note { margin-top: 8px; font-size: 12px; }
.v2-rate-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; margin-bottom: 14px; }
.v2-rate-grid strong { display: block; font-size: 22px; color: var(--c-primary-700); }
.v2-rate-grid div:first-child strong { color: var(--c-success); }
.v2-rate-grid small { font-size: 12px; color: var(--muted); }
.v2-task-list { display: grid; gap: 10px; }
.v2-task-list + .v2-task-list { margin-top: 10px; }
.v2-task-card {
  position: relative; background: var(--c-surface-2); border: 1px solid var(--line);
  border-radius: 8px; padding: 10px 12px 10px 32px;
}
.v2-task-card::before {
  content: ""; position: absolute; inset: 11px auto 11px 14px; width: 6px;
  border-radius: 3px; background: var(--marker, var(--c-info-bg));
}
.v2-task-card strong { display: block; color: var(--text); font-weight: 500; }
.v2-task-card small { color: var(--muted); font-size: 12px; }
.v2-metric-links { display: flex; flex-wrap: wrap; gap: 10px; margin-top: 10px; font-size: 12px; }
.v2-quick-panel { margin-top: 16px; }
.v2-quick-grid { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 12px; }
.v2-quick {
  display: flex; flex-direction: column; align-items: center; gap: 8px; padding: 16px 8px;
  border: 1px solid var(--line); border-radius: var(--radius); color: var(--muted); font-size: 13px;
}
a.v2-quick:hover { border-color: var(--primary); }
.v2-quick-icon {
  display: grid; place-items: center; width: 38px; height: 38px; border-radius: 10px;
  background: var(--c-info-bg); color: var(--primary); font-size: 18px;
}
@media (max-width: 1080px) {
  .v2-kpi-grid { grid-template-columns: 1fr; }
}
@media (max-width: 760px) {
  .v2-stat-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .v2-quick-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); }
}
</style>
