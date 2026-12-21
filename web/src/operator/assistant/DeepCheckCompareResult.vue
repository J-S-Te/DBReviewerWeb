<script setup lang="ts">
import { computed } from 'vue'
import type { Guide } from './fields'
import { deepCheckGapLocation, type DeepCheckUncomparableIssue, type TaskDeepCheckCompare } from './platformDeepChecks'
import DeepCheckComparedIssue from './DeepCheckComparedIssue.vue'
const props = defineProps<{ result: TaskDeepCheckCompare; guides: Guide[]; baseCheckedAt?: string; currentCheckedAt?: string }>()
const r = computed(() => props.result)
const allZero = computed(() => Object.values(r.value.counts).every(value => value === 0))
function statusLabel(status: 'complete' | 'partial') { return status === 'complete' ? '执行完成 · 覆盖完整（非通过）' : '部分完成 · 覆盖不完整（非通过）' }
function reasonLabel(item: DeepCheckUncomparableIssue) {
  if (item.reason === 'missing_issue_id') return '缺失问题编号：上次或本次原归档问题编号为空，不能配对'
  if (item.reason === 'duplicate_issue_id') return '重复问题编号：同一非空 issueId 在多条出现，全部不能猜配'
  return '编号缺失导致歧义：另一侧存在缺失编号条目，不能宣称上次已解决或本次新增'
}
</script>

<template>
  <section class="compare-result" aria-labelledby="compare-result-title">
    <header class="compare-head">
      <h4 id="compare-result-title">历史自查对比 · 只读集合差异</h4>
      <p>{{ r.qualifiers.notPassProof }}</p>
      <p class="compare-rule">{{ r.qualifiers.matchingRule }}</p>
    </header>

    <section class="compare-checks" aria-label="参与对比的两份历史归档">
      <article class="check-card base">
        <h5>基准 base（调用方指定的比较起点）</h5>
        <p>检查编号 <code>{{ r.baseCheckId }}</code></p>
        <p>平台第 <strong>{{ r.baseRevision }}</strong> 版 · 对象序号 <strong>{{ r.baseObjectIndex }}</strong> · 资源版本 {{ r.baseResourceVersion }}</p>
        <p>归档时间（取自已加载历史列表）{{ baseCheckedAt || '历史列表未提供时间' }}</p>
        <p class="digest">原归档结果摘要 <code>{{ r.baseResultDigest }}</code></p>
      </article>
      <article class="check-card current">
        <h5>当前 current（调用方指定的比较终点）</h5>
        <p>检查编号 <code>{{ r.currentCheckId }}</code></p>
        <p>平台第 <strong>{{ r.currentRevision }}</strong> 版 · 对象序号 <strong>{{ r.currentObjectIndex }}</strong> · 资源版本 {{ r.currentResourceVersion }}</p>
        <p>归档时间（取自已加载历史列表）{{ currentCheckedAt || '历史列表未提供时间' }}</p>
        <p class="digest">原归档结果摘要 <code>{{ r.currentResultDigest }}</code></p>
      </article>
    </section>

    <section class="compare-same" role="status" aria-label="同版与同对象限定">
      <p><strong>修订：{{ r.sameRevision ? '相同' : '不同' }}</strong>（基准第 {{ r.baseRevision }} 版 / 当前第 {{ r.currentRevision }} 版）。{{ r.sameRevision ? '两份归档绑定同一任务修订，仍只是历史归档集合差异，不代表当前草稿通过或已修正。' : '跨修订对比：仅比较两份归档各自记录的问题ID，不能当作同版通过证明或当前有效结论。' }}</p>
      <p><strong>资源版本：{{ r.sameResourceVersion ? '相同' : '不同' }}</strong>（基准 {{ r.baseResourceVersion }} / 当前 {{ r.currentResourceVersion }}）。{{ r.sameResourceVersion ? '版本字符串相同，不代表规则执行或问题集合等同，仍需人工核对。' : '不同资源版本：规则、字段或判断口径可能变化，仅作历史差异参考，不是同版通过证明。' }}</p>
      <p v-if="!r.sameObject" class="scope-danger"><strong>不同对象：不能当作同对象修正结论。</strong>基准为对象序号 {{ r.baseObjectIndex }}，当前为对象序号 {{ r.currentObjectIndex }}；两组问题可能来自不同定级对象，即使 issueId 相同也不能据此认定某对象问题已改正。</p>
      <p v-else><strong>对象相同：</strong>两侧均为对象序号 {{ r.baseObjectIndex }}；仅说明归档对象一致，不把历史对比当作当前对象的通过证明。</p>
      <p v-if="r.limitations.length" class="service-limits"><strong>平台本次附带的限制：</strong></p>
      <ul v-if="r.limitations.length" class="service-limits"><li v-for="(text, index) in r.limitations" :key="index">{{ text }}</li></ul>
    </section>

    <section class="compare-coverage" aria-labelledby="compare-coverage-title">
      <h4 id="compare-coverage-title">两侧历史归档覆盖（不是通过率，也不是已修正证明）</h4>
      <div class="coverage-pair">
        <article v-for="side in (['base', 'current'] as const)" :key="side" :class="['coverage-card', side]">
          <h5>{{ side === 'base' ? '基准 base 覆盖' : '当前 current 覆盖' }} · {{ statusLabel(r.coverage[side].status) }}</h5>
          <p>已查 <strong>{{ r.coverage[side].reviewed }}</strong> 项 · 仍未解决 <strong>{{ r.coverage[side].unresolved }}</strong> 项 · 覆盖缺口 {{ r.coverage[side].gaps.length }} 项 · 质量限制 {{ r.coverage[side].limitations.length }} 项。</p>
          <p v-if="r.coverage[side].status === 'partial'" class="warning">该侧归档覆盖不完整；本次未见问题不等于已核实改正，未查范围不能据此判通过。</p>
          <p v-else>该侧归档为完整覆盖状态，仅描述当时归档执行范围，不是通过或验收批准。</p>
          <p v-if="r.coverage[side].materialNotice">材料提示（原归档）：{{ r.coverage[side].materialNotice }}</p>
          <details class="coverage-detail"><summary>展开本侧覆盖缺口、质量限制（{{ r.coverage[side].gaps.length + r.coverage[side].limitations.length }} 项）</summary>
            <p v-if="!r.coverage[side].gaps.length && !r.coverage[side].limitations.length">原归档未列出额外缺口或质量限制；仍须结合当时执行状态与实质材料人工核对。</p>
            <div v-if="r.coverage[side].gaps.length"><strong>覆盖缺口 · {{ r.coverage[side].gaps.length }}</strong><ul><li v-for="(gap, index) in r.coverage[side].gaps" :key="index"><strong>{{ gap.kind || '未分类缺口' }}</strong>：{{ gap.reason || '平台未说明原因' }}<small v-if="deepCheckGapLocation(gap)"> · {{ deepCheckGapLocation(gap) }}</small></li></ul></div>
            <div v-if="r.coverage[side].limitations.length"><strong>质量限制 · {{ r.coverage[side].limitations.length }}</strong><ul><li v-for="(text, index) in r.coverage[side].limitations" :key="index">{{ text }}</li></ul></div>
          </details>
        </article>
      </div>
    </section>

    <section class="compare-qualifiers" aria-labelledby="compare-qualifiers-title">
      <h4 id="compare-qualifiers-title">平台口径说明（固定提示）</h4>
      <p><strong>resolved 含义：</strong>{{ r.qualifiers.resolvedMeaning }}</p>
      <p><strong>persisted 含义：</strong>{{ r.qualifiers.persistedMeaning }}</p>
      <p><strong>不得作为通过证明：</strong>{{ r.qualifiers.notPassProof }}</p>
      <p><strong>配对规则：</strong>{{ r.qualifiers.matchingRule }}</p>
    </section>

    <section class="compare-counts" aria-label="平台对比计数">
      <h4>平台对比计数 · 四组互不替代</h4>
      <dl class="count-grid"><div><dt>resolved</dt><dd>{{ r.counts.resolved }}</dd></div><div><dt>persisted</dt><dd>{{ r.counts.persisted }}</dd></div><div><dt>added</dt><dd>{{ r.counts.added }}</dd></div><div><dt>uncomparable</dt><dd>{{ r.counts.uncomparable }}</dd></div></dl>
      <p v-if="allZero" class="zero-note" role="status"><strong>没有从上次继承的问题，也没有本次新增或无法配对的条目（四组均为0）。</strong>这只表示两份历史归档没有可比较的问题条目，不代表通过、验收、已修正、风险已清除或当前草稿没有问题。</p>
      <p v-else class="zero-note">以上计数直接采用平台回执；服务端只按稳定 issueId 精确配对，重复/缺失编号不猜配。未在本对比出现不等于核实已改正。</p>
    </section>

    <section class="compare-group resolved" aria-labelledby="compare-resolved-title">
      <h4 id="compare-resolved-title">resolved · 上次有、本次未见 · {{ r.counts.resolved }} 项</h4>
      <p class="meaning">{{ r.qualifiers.resolvedMeaning }} 仅表示基准归档的该 issueId 未出现在当前归档；可能因关闭、移除、覆盖不完整、口径变化或对象不同，<strong>不代表核实已改正</strong>。</p>
      <p v-if="!r.issues.resolved.length" class="empty-group">resolved 为 0：没有“上次有而本次未见”的条目；这不代表没有遗留问题或已经通过。</p>
      <DeepCheckComparedIssue v-for="issue in r.issues.resolved" :key="'resolved-' + issue.issueId" :issue="issue" :guides="guides" label="上次归档原文" />
    </section>

    <section class="compare-group persisted" aria-labelledby="compare-persisted-title">
      <h4 id="compare-persisted-title">persisted · 两份归档仍有同一稳定ID · {{ r.counts.persisted }} 项</h4>
      <p class="meaning">{{ r.qualifiers.persistedMeaning }} 仅表示同一稳定 issueId 在两侧均唯一且精确相等；仍存在不等于已修正，messageChanged 只比较 message 原文字符串。</p>
      <p v-if="!r.issues.persisted.length" class="empty-group">persisted 为 0：没有两侧都能按唯一稳定ID安全配对的条目；不代表问题已解决，无法安全配对的条目另见 uncomparable。</p>
      <article v-for="pair in r.issues.persisted" :key="'persisted-' + pair.issueId" class="persisted-pair">
        <header><strong>稳定问题ID {{ pair.issueId }}</strong><span class="tag">messageChanged = {{ pair.messageChanged ? 'true' : 'false' }}</span></header>
        <p v-if="pair.messageChanged" class="changed-flag"><strong>messageChanged=true：</strong>两侧 message 原文不同。只说明该文本变化，不表示其他字段不变，也不判断已修正或新问题；请展开核对两份原文、证据与原因。</p>
        <p v-else class="changed-flag"><strong>messageChanged=false：</strong>两侧 message 原文相同；仍存在该稳定ID问题，不等于已核实改正，其他字段可能仍需人工核对。</p>
        <div class="pair-grid">
          <DeepCheckComparedIssue :issue="pair.base" :guides="guides" label="基准 base 上次归档原文" />
          <DeepCheckComparedIssue :issue="pair.current" :guides="guides" label="当前 current 本次归档原文" />
        </div>
      </article>
    </section>

    <section class="compare-group added" aria-labelledby="compare-added-title">
      <h4 id="compare-added-title">added · 本次有、上次未见 · {{ r.counts.added }} 项</h4>
      <p class="meaning">仅表示当前归档出现、基准归档没有该稳定 issueId；可能是新发现问题，也可能受修订、对象、资源版本口径或上次覆盖不完整影响，不自动认定为新增风险或已确认。</p>
      <p v-if="!r.issues.added.length" class="empty-group">added 为 0：没有本次唯一ID在基准中未见的安全单侧条目；不代表没有新问题或通过。</p>
      <DeepCheckComparedIssue v-for="issue in r.issues.added" :key="'added-' + issue.issueId" :issue="issue" :guides="guides" label="本次归档原文" />
    </section>

    <section class="compare-group uncomparable" aria-labelledby="compare-uncomparable-title">
      <h4 id="compare-uncomparable-title">uncomparable · 无法安全配对 · {{ r.counts.uncomparable }} 条出现项</h4>
      <p class="meaning">编号缺失、重复或可能歧义的 occurrence 不参与 resolved/persisted/added 判断，<strong>不能当作已修正、已解决、已消失或新增</strong>。一条原始问题在两侧各出现一次可能计为两条 occurrence；计数不等同问题实体数。</p>
      <p v-if="!r.issues.uncomparable.length" class="empty-group">uncomparable 为 0：没有因编号缺失/重复/歧义而无法安全分类的出现项；仍不是通过证明。</p>
      <article v-for="(item, index) in r.issues.uncomparable" :key="'uncomparable-' + index" :class="['uncomparable-item', item.side]">
        <header><strong>{{ reasonLabel(item) }}</strong></header>
        <p class="small">来源侧 {{ item.side === 'base' ? '基准 base（上次归档）' : '当前 current（本次归档）' }} · 外层 issueId {{ item.issueId || '（空字符串，缺失）' }} · 原因代码 {{ item.reason }}</p>
        <p class="meaning">该项未参与已修正/仍存在/新增分类，不能当作 resolved 或 added；请依据原始问题全文、证据与定位人工核对。</p>
        <DeepCheckComparedIssue :issue="item.issue" :guides="guides" :label="item.side === 'base' ? '基准 base 无法配对的原始问题' : '当前 current 无法配对的原始问题'" />
      </article>
    </section>

    <footer class="compare-footer"><p>本对比只读展示两份历史归档的服务端集合差异；不修改草稿、字段、风险、核对标记、审核或正式案件，不清除旧问题，不自动改变当前查看的历史详情候选，不重新执行实时自查或用本地 issueId 猜配。请结合原文、证据、覆盖和对象/修订/资源版本限定人工判断；需要修改时由用户另行编辑保存。</p></footer>
  </section>
</template>

<style scoped>
.compare-result { display: grid; gap: 11px; padding: 14px; border: 2px solid #8ba9c9; border-radius: 10px; background: #f7fbff; min-width: 0; line-height: 1.65; }
.compare-result h4, .compare-result h5 { margin: 0; color: var(--text); }
.compare-result p { margin: 4px 0 0; overflow-wrap: anywhere; }
.compare-head p { color: var(--muted); } .compare-rule { font-size: 12px; }
.compare-checks, .coverage-pair, .pair-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(260px, 100%), 1fr)); gap: 9px; }
.check-card, .coverage-card, .compare-same, .compare-qualifiers, .compare-counts, .compare-group { display: grid; gap: 6px; padding: 10px 12px; border: 1px solid var(--line); border-radius: 8px; background: #fff; min-width: 0; }
.check-card.base { border-left: 4px solid #607d9b; } .check-card.current { border-left: 4px solid var(--primary); }
.check-card p { font-size: 13px; } .check-card code, .digest code { overflow-wrap: anywhere; word-break: break-all; font-size: 12px; }
.compare-same { background: #fffaf1; border-color: #d7a24c; } .scope-danger { padding: 9px 10px; border: 1px solid #c86b51; border-radius: 7px; background: #fff1ed; color: #8d2c17; } .warning { color: #8a450a; }
.service-limits { font-size: 12px; color: var(--muted); } .service-limits ul { margin: 0; padding-left: 20px; }
.coverage-card { background: var(--paper); } .coverage-card .warning { font-size: 13px; } .coverage-detail { font-size: 12px; } .coverage-detail summary { cursor: pointer; font-weight: 500; } .coverage-detail ul { padding-left: 19px; } .coverage-detail li { margin: 4px 0; overflow-wrap: anywhere; }
.compare-qualifiers { background: var(--paper); font-size: 13px; }
.count-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; margin: 0; } .count-grid div { display: grid; gap: 2px; padding: 8px; border-radius: 7px; background: var(--paper); text-align: center; } .count-grid dt { font-size: 12px; color: var(--muted); } .count-grid dd { margin: 0; font-size: 22px; font-weight: 700; color: var(--primary); }
.zero-note { padding: 9px 11px; border-radius: 7px; background: #eef6ff; } .compare-group { border-left-width: 4px; } .compare-group.resolved { border-left-color: #567c9f; } .compare-group.persisted { border-left-color: #ae7d2e; } .compare-group.added { border-left-color: #5e7f59; } .compare-group.uncomparable { border-left-color: #a65447; }
.meaning { font-size: 13px; color: var(--muted); } .empty-group { padding: 8px 10px; border: 1px dashed var(--line); border-radius: 7px; background: var(--paper); font-size: 13px; }
.persisted-pair, .uncomparable-item { display: grid; gap: 6px; padding: 9px; border: 1px solid var(--line); border-radius: 8px; background: #fffdf8; min-width: 0; } .persisted-pair header, .uncomparable-item header { display: flex; gap: 7px; flex-wrap: wrap; align-items: center; } .changed-flag { font-size: 13px; } .uncomparable-item.current { background: #f8fbff; } .small { font-size: 12px; color: var(--muted); }
.compare-footer p { margin: 0; font-size: 12px; color: var(--muted); }
@media (max-width: 640px) { .count-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
