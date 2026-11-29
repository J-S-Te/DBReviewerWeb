<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { ArrowUpRight, ListOrdered, Map as MapIcon } from '@lucide/vue'
import { districtAsset, loadPublishedDistrictBoundaries } from '../lib/dashboardBoundary'
import { projectDistrictOutlines, type DistrictOutline } from '../lib/dashboardGeo'
import { dashboardNumber } from '../lib/dashboard'
import { risks } from '../lib/domain'
import { hazardPath, hazardStatuses } from '../lib/hazards'
import type { DashboardArea } from '../lib/session'
import type { ResponseSummary, DistrictResponse } from '../lib/districtResponse'
import DashboardSandboxMap from './DashboardSandboxMap.vue'

/**
 * 驾驶舱的区县处置态势面板。
 *
 * 左侧为按综合风险指数浮起的三维沙盘（WebGL 实时渲染，支持环绕缩放与点选下钻），
 * 右侧为重点隐患清单。
 */
const props = defineProps<{
  summary?: ResponseSummary; selected: string | null; detail?: DistrictResponse
  loadingSummary: boolean; failedSummary: boolean; loadingDetail: boolean; failedDetail: boolean
  area?: DashboardArea; locked?: boolean; initialRanking?: boolean
}>()
const emit = defineEmits<{ select: [district: string | null]; retrySummary: []; retryDetail: [] }>()

const outlines = shallowRef<DistrictOutline[]>([])
const mapFailed = ref(false)
const showMap = ref(!props.initialRanking)
const metersPerUnit = ref<number>()

const districtRecords = computed(() => new globalThis.Map(
  (props.summary?.items ?? []).map(item => [item.district, item] as const)))
const districtNames = computed(() => {
  const area = props.area
  const known = area
    ? area.districts.filter(name => props.locked || name !== area.name)
    : outlines.value.map(outline => outline.district)
  return Array.from(new Set([...districtRecords.value.keys(), ...known]))
})
const unassigned = computed(() => props.summary?.withoutDistrict)
const riskRows = computed(() => outlines.value.map(outline => {
  const row = districtRecords.value.get(outline.district)
  const index = row?.riskIndex ?? 0
  return {
    district: outline.district,
    rings: outline.rings,
    label: outline.label,
    value: index,
    level: row?.riskLevel ?? 'none',
  }
}))
const legendRows = [
  { key: 'high', label: '高', range: '66-100', color: '#e0685a' },
  { key: 'mid', label: '中', range: '34-65', color: '#d99b3a' },
  { key: 'low', label: '低', range: '1-33', color: '#3b8fc0' },
  { key: 'none', label: '无', range: '0', color: '#22455f' },
]

const currentScope = computed(() => {
  const detail = props.detail
  const counts = detail?.counts
  const district = detail ? detail.district : props.selected
  const hazards = counts && counts.high + counts.medium + counts.low
  return {
    name: district === null ? (props.area?.name ?? '全域') : district || '未归区',
    systems: hazards ? counts?.systems : undefined,
    hazards: hazards || undefined,
    overdue: hazards ? counts?.overdue : undefined,
    review: hazards ? counts?.pendingReview : undefined,
  }
})

/**
 * 用途 从排名或地图标签切换区县，重复选择当前区县时返回完整范围。
 * 参数 district 为用户选择的区县名称。
 * 返回值 无。
 */
function toggleDistrict(district: string) {
  if (!props.locked) emit('select', district === props.selected ? null : district)
}

/**
 * 用途 读取同源发布的区县边界并投影为三维可用的环坐标，同时换算真实比例。
 * 参数 activate 表示读取时是否切换至地图。
 * 返回值 本次读取任务。
 */
async function showMapData(activate: boolean) {
  if (activate) showMap.value = true
  if (outlines.value.length) return
  try {
    const boundaries = districtAsset || props.area
      ? await loadPublishedDistrictBoundaries()
      : []
    outlines.value = projectDistrictOutlines(boundaries, props.area?.districts)
    mapFailed.value = false

    /* 比例尺换算：北南方向的米距离除以投影后的纵向跨度。 */
    let minLat = 1e9
    let maxLat = -1e9
    for (const boundary of boundaries) {
      for (const polygon of boundary.geometry.coordinates) {
        for (const ring of polygon) {
          for (const point of ring) {
            minLat = Math.min(minLat, point[1])
            maxLat = Math.max(maxLat, point[1])
          }
        }
      }
    }
    let minPy = 1e9
    let maxPy = -1e9
    for (const outline of outlines.value) {
      for (const polygon of outline.rings) {
        for (const [, y] of polygon[0]!) {
          minPy = Math.min(minPy, y)
          maxPy = Math.max(maxPy, y)
        }
      }
    }
    const latMeters = (maxLat - minLat) * 111_320
    metersPerUnit.value = latMeters / Math.max(1, maxPy - minPy)
  } catch {
    outlines.value = []
    mapFailed.value = true
  }
}

onMounted(() => { if (districtAsset) void showMapData(false) })
</script>

<template>
  <div class="district-layout">
    <section class="district-board" aria-label="区县三维沙盘">
      <header class="district-heading">
        <div class="response-switch" role="group" aria-label="区县展示方式">
          <button class="response-button" type="button" :aria-pressed="!showMap" @click="showMap = false">
            <ListOrdered aria-hidden="true" />排名
          </button>
          <button class="response-button" type="button" :aria-pressed="showMap" @click="showMapData(true)">
            <MapIcon aria-hidden="true" />地图
          </button>
        </div>
        <div v-if="!locked" class="response-switch">
          <button v-if="!area && (unassigned?.systems ?? 0) > 0" class="response-button"
            type="button" :aria-pressed="selected === ''" @click="emit('select', '')">未归区</button>
          <button class="response-button" type="button" :aria-pressed="selected === null"
            @click="emit('select', null)">{{ area ? '市域' : '全域' }}</button>
        </div>
      </header>

      <p v-if="failedSummary" class="response-status" role="status">
        {{ summary ? '区县排序更新失败' : '暂时无法读取区县排序' }}
        <button class="response-button" type="button" @click="emit('retrySummary')">重试</button>
      </p>
      <p v-else-if="loadingSummary && !summary" class="response-note" role="status">正在读取区县排序…</p>

      <div v-if="showMap" class="map-stage">
        <DashboardSandboxMap v-if="riskRows.length" class="map-canvas"
          :rows="riskRows" :selected="selected" :meters-per-unit="metersPerUnit"
          :locked="locked" @select="toggleDistrict" />
        <div v-else class="map-empty">
          <MapIcon aria-hidden="true" />
          <p class="response-note" role="status">
            {{ mapFailed ? '辖区地图读取失败' : '尚未配置辖区地图' }}
          </p>
          <button v-if="mapFailed" class="response-button" type="button" @click="showMapData(true)">重试</button>
        </div>

        <div class="map-overlay map-overlay-legend">
          <p class="ov-title">综合风险指数</p>
          <div class="ov-row" v-for="row in legendRows" :key="row.key">
            <i :style="{ background: row.color }" /><span>{{ row.label }}</span><b>{{ row.range }}</b>
          </div>
        </div>
        <div class="map-overlay map-overlay-scope">
          <p class="ov-title">{{ currentScope.name }}</p>
          <div class="ov-row"><span>涉及系统</span><b>{{ dashboardNumber(currentScope.systems) }}</b></div>
          <div class="ov-row"><span>未销项隐患</span><b>{{ dashboardNumber(currentScope.hazards) }}</b></div>
          <div class="ov-row"><span>已逾期</span><b class="hot">{{ dashboardNumber(currentScope.overdue) }}</b></div>
          <div class="ov-row"><span>待监管复核</span><b>{{ dashboardNumber(currentScope.review) }}</b></div>
        </div>
        <div class="map-overlay map-overlay-note">
          风险指数 = 逾期 40% / 高风险 40% / 待复测 20%，满分 100<br>
          区块浮起高度即该区县的综合风险指数
        </div>
      </div>

      <div v-else class="district-scroll">
        <table v-if="districtNames.length">
          <thead><tr><th>区县</th><th>风险指数</th><th>高风险</th><th>逾期</th></tr></thead>
          <tbody>
            <tr v-for="district in districtNames" :key="district" :class="{ picked: district === selected }">
              <th>
                <span v-if="locked">{{ district }}</span>
                <button v-else class="district-name" type="button" :aria-pressed="district === selected"
                  @click="toggleDistrict(district)">{{ district }}</button>
              </th>
              <td class="index" :class="districtRecords.get(district)?.riskLevel">
                {{ dashboardNumber(districtRecords.get(district)?.riskIndex) }}</td>
              <td :class="{ hot: (districtRecords.get(district)?.high ?? 0) > 0 }">
                {{ dashboardNumber(districtRecords.get(district)?.high) }}</td>
              <td :class="{ hot: (districtRecords.get(district)?.overdue ?? 0) > 0 }">
                {{ dashboardNumber(districtRecords.get(district)?.overdue) }}</td>
            </tr>
          </tbody>
        </table>
        <p v-else-if="!loadingSummary && !failedSummary" class="response-note">暂无区县风险记录。</p>
      </div>
    </section>

    <aside class="hazard-panel" aria-label="重点隐患">
      <header><h3>重点隐患</h3><span>逾期优先</span></header>
      <p v-if="failedDetail" class="response-status" role="status">
        {{ props.detail ? '处置态势更新失败，显示最近一次数据' : '暂时无法读取处置态势' }}
        <button class="response-button" type="button" @click="emit('retryDetail')">重试</button>
      </p>
      <p v-else-if="loadingDetail && !props.detail" class="response-note" role="status">正在读取处置态势…</p>
      <ul v-if="props.detail?.tasks.length" class="hazard-list">
        <li v-for="item in props.detail.tasks" :key="item.id">
          <RouterLink v-if="!props.area" class="hazard-item" :to="hazardPath(item.id)">
            <span class="hazard-head">
              <span class="hazard-title">{{ item.title }}</span>
              <span class="hazard-deadline">截止 {{ item.deadline }}</span>
            </span>
            <span class="hazard-meta">
              <span class="chip" :class="item.severity === 'high' ? 'high' : item.severity === 'medium' ? 'mid' : 'low'">
                {{ risks[item.severity] }}</span>
              <span v-if="item.overdue" class="chip high">已逾期</span>
              <span class="chip state">{{ hazardStatuses[item.status] }}</span>
              <span class="hazard-source">{{ item.organizationName }}</span>
            </span>
          </RouterLink>
          <div v-else class="hazard-item">
            <span class="hazard-head">
              <span class="hazard-title">{{ item.title }}</span>
              <span class="hazard-deadline">截止 {{ item.deadline }}</span>
            </span>
            <span class="hazard-meta">
              <span class="chip" :class="item.severity === 'high' ? 'high' : item.severity === 'medium' ? 'mid' : 'low'">
                {{ risks[item.severity] }}</span>
              <span v-if="item.overdue" class="chip high">已逾期</span>
              <span class="chip state">{{ hazardStatuses[item.status] }}</span>
              <span class="hazard-source">{{ item.organizationName }}</span>
            </span>
          </div>
        </li>
      </ul>
      <p v-else-if="!loadingDetail && !failedDetail" class="response-note">当前范围暂无重点事项。</p>
      <div class="hazard-foot">
        <span v-if="props.detail?.counts.high">共 {{ dashboardNumber(props.detail.counts.high) }} 项高风险</span>
        <RouterLink v-if="!props.area" to="/hazards">全部隐患<ArrowUpRight aria-hidden="true" /></RouterLink>
      </div>
    </aside>
  </div>
</template>

<style scoped>
.district-layout{display:grid;grid-template-columns:minmax(0,1fr) 296px;gap:10px;flex:1;min-height:0}
.district-board{display:flex;flex-direction:column;gap:8px;min-width:0;min-height:0}
.district-heading{display:flex;align-items:center;justify-content:space-between;gap:10px}
.response-switch{display:flex;gap:6px}
.response-button{display:inline-flex;align-items:center;gap:5px;padding:4px 9px;border-radius:6px;
  border:1px solid rgba(111,198,255,.34);background:rgba(15,36,56,.6);color:#bdd4e8;font-size:11.5px;
  cursor:pointer;font-family:inherit;transition:.16s}
.response-button svg{width:12px;height:12px}
.response-button[aria-pressed="true"],.response-button:hover{background:#1a4a73;color:#dff1ff;border-color:rgba(141,229,255,.7)}
.response-note,.response-status{margin:0;font-size:11px;color:var(--dashboard-muted)}
.response-status{color:#f6c681}

.map-stage{position:relative;flex:1;min-height:320px;border-radius:8px;overflow:hidden;
  border:1px solid rgba(111,198,255,.26);background:radial-gradient(70% 85% at 50% 58%,rgba(14,48,82,.5),rgba(4,13,24,.86) 74%);
  box-shadow:inset 0 0 46px rgba(0,0,0,.7)}
.map-canvas{position:absolute;inset:0;width:100%;height:100%}
.map-empty{display:grid;justify-items:center;align-content:center;gap:8px;height:100%;text-align:center;color:var(--dashboard-muted)}
.map-empty svg{width:22px;height:22px}
.map-overlay{position:absolute;z-index:2;background:rgba(7,22,38,.74);border:1px solid rgba(111,198,255,.3);
  border-radius:8px;padding:8px 10px;backdrop-filter:blur(9px)}
.map-overlay-legend{top:10px;left:10px;min-width:118px}
.map-overlay-scope{top:10px;right:10px;min-width:136px}
.map-overlay-note{bottom:10px;right:10px;font-size:10.5px;color:var(--dashboard-muted);line-height:1.7;text-align:right}
.ov-title{margin:0 0 5px;font-size:10.5px;letter-spacing:.08em;color:var(--dashboard-muted)}
.ov-row{display:flex;align-items:center;gap:7px;font-size:11px;color:var(--ink-2)}
.ov-row i{width:12px;height:9px;border-radius:2px;flex:none}
.ov-row b{margin-left:auto;font-family:var(--mono);font-weight:500;color:var(--ink)}
.ov-row b.hot{color:var(--danger)}

.map-selectable{cursor:pointer}
.map-selectable:is(:hover,:focus-visible) rect:last-of-type{stroke:#eaf8ff;stroke-width:2}
.map-label-value{font-family:var(--mono);font-size:11px;font-weight:600;fill:#eaf7ff}
.map-label-name{font-family:inherit;font-size:9.5px;fill:#e2f1ff;paint-order:stroke;stroke:rgba(3,12,22,.9);stroke-width:2.6px;stroke-linejoin:round}

.district-scroll{overflow:auto;min-height:0;border:1px solid rgba(111,198,255,.2);border-radius:8px;background:rgba(9,24,40,.5)}
.district-scroll table{width:100%;border-collapse:collapse}
.district-scroll th,.district-scroll td{padding:7px 10px;font-size:12px;border-bottom:1px solid rgba(28,61,88,.6);text-align:right}
.district-scroll thead th{color:var(--dashboard-muted);font-weight:400;font-size:11px;position:sticky;top:0;background:rgba(9,26,44,.96)}
.district-scroll tbody th{text-align:left;font-weight:500}
.district-scroll .picked{background:rgba(36,92,142,.5)}
.district-scroll .index{font-family:var(--mono);font-weight:600}
.district-scroll .index.high{color:var(--danger)}
.district-scroll .index.mid{color:var(--warn)}
.district-scroll .hot{color:var(--danger)}
.district-name{border:0;background:transparent;color:inherit;font:inherit;cursor:pointer;padding:0;text-align:left}
.district-name:hover{color:var(--accent)}

.hazard-panel{display:flex;flex-direction:column;min-height:0;border:1px solid rgba(111,198,255,.24);
  border-radius:8px;background:linear-gradient(160deg,rgba(17,44,72,.52),rgba(8,22,38,.46));overflow:hidden}
.hazard-panel > header{display:flex;align-items:center;justify-content:space-between;padding:8px 11px;
  border-bottom:1px solid rgba(111,198,255,.2);background:rgba(14,40,64,.7);flex:none}
.hazard-panel > header h3{margin:0;font-size:12.5px;font-weight:600;color:#e6f4ff;display:flex;align-items:center;gap:7px}
.hazard-panel > header h3::before{content:"";width:3px;height:12px;border-radius:2px;background:var(--danger);box-shadow:0 0 8px rgba(255,95,112,.8)}
.hazard-panel > header span{font-size:10.5px;color:var(--dashboard-muted)}
.hazard-list{flex:1;min-height:0;overflow:auto;margin:0;padding:0;list-style:none}
.hazard-item{display:grid;gap:4px;padding:8px 11px;border-bottom:1px solid rgba(28,61,88,.6);
  color:inherit;text-decoration:none;transition:.16s}
a.hazard-item:hover{background:rgba(24,62,98,.5)}
.hazard-head{display:flex;align-items:baseline;gap:.5em}
.hazard-title{font-size:12px;color:var(--ink);line-height:1.35;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.hazard-meta{display:flex;align-items:center;gap:5px;flex-wrap:wrap;font-size:10.5px;color:var(--dashboard-muted)}
.hazard-source{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;min-width:0}
.hazard-deadline{margin-left:auto;flex:none;font-family:var(--mono);font-size:.95em;white-space:nowrap}
.chip{display:inline-block;padding:0 5px;border-radius:4px;font-size:10px;line-height:1.6;border:1px solid transparent}
.chip.high{background:rgba(255,95,112,.14);color:#ff9aa5;border-color:rgba(255,95,112,.45)}
.chip.mid{background:rgba(240,180,85,.14);color:#f3c88c;border-color:rgba(240,180,85,.45)}
.chip.low{background:rgba(59,143,192,.16);color:#8fc4ea;border-color:rgba(59,143,192,.45)}
.chip.state{background:rgba(28,60,86,.6);color:var(--ink-2);border-color:rgba(111,198,255,.28)}
.hazard-foot{flex:none;padding:7px 11px;border-top:1px solid rgba(111,198,255,.2);font-size:11px;
  color:var(--dashboard-muted);display:flex;align-items:center;justify-content:space-between;background:rgba(11,30,48,.7)}
.hazard-foot a{color:var(--accent);text-decoration:none;display:inline-flex;align-items:center;gap:3px}
.hazard-foot svg{width:11px;height:11px}
@media (max-width:1400px){
  .district-layout{grid-template-columns:minmax(0,1fr)}
  .hazard-panel{max-height:220px}
}
</style>
