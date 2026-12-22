<script setup>
import { computed } from 'vue'

const props = defineProps({
  plans: { type: Array, default: () => [] },
  suggestion: { type: Object, default: null },
  canExtract: { type: Boolean, default: false }
})
const emit = defineEmits(['extract', 'open-suggestion', 'status'])

const statusText = {
  pending: '待执行',
  executing: '执行中',
  completed: '已完成',
  expired: '已作废',
  invalidated: '已失效'
}

const activePlans = computed(() =>
  (props.plans || []).filter((p) => p.status === 'pending' || p.status === 'executing')
)
const historyPlans = computed(() =>
  (props.plans || []).filter((p) => p.status !== 'pending' && p.status !== 'executing')
)

function levels(sc) {
  const parts = []
  if (sc.stopLossPriceNum > 0) parts.push(`止损 ≤ ${Number(sc.stopLossPriceNum).toFixed(2)}`)
  if (sc.triggerPriceMin > 0 && sc.triggerPriceMax > 0) {
    parts.push(`触发 ${Number(sc.triggerPriceMin).toFixed(2)}–${Number(sc.triggerPriceMax).toFixed(2)}`)
  }
  if (sc.target1Min > 0) parts.push(`目标1 ≥ ${Number(sc.target1Min).toFixed(2)}`)
  if (sc.target2Min > 0) parts.push(`目标2 ≥ ${Number(sc.target2Min).toFixed(2)}`)
  return parts.join('；')
}
</script>

<template>
  <div class="card">
    <div class="row">
      <div>
        <div style="font-size: 17px; font-weight: 650">交易计划</div>
        <div class="muted">确认的计划会在盘中按情景触发通知；触发后未记录成交，下次分析会提示「已触发未执行」</div>
      </div>
      <van-button size="small" plain type="primary" :disabled="!canExtract" @click="emit('extract')">
        提取计划
      </van-button>
    </div>

    <div v-if="suggestion" class="card" style="margin-top: 10px; border: 1px solid var(--ap-primary, #1989fa)">
      <div class="row">
        <b>AI 已提取计划，待确认</b>
        <van-button size="small" type="primary" round @click="emit('open-suggestion')">查看并确认</van-button>
      </div>
      <div v-if="suggestion.summary" class="small" style="margin-top: 6px">{{ suggestion.summary }}</div>
    </div>

    <div v-if="!activePlans.length" class="muted" style="padding: 14px 0">
      还没有交易计划。AI 分析完成后点「提取计划」，确认后生效。
    </div>

    <div v-for="plan in activePlans" :key="plan.id" class="plan-row">
      <div class="row">
        <div>
          <b>{{ plan.summary || '交易计划' }}</b>
          <span class="tag-mini" style="margin-left: 6px">{{ statusText[plan.status] || plan.status }}</span>
        </div>
        <span class="muted small">{{ plan.planDate }}<span v-if="plan.planEndDate && plan.planEndDate !== plan.planDate"> 至 {{ plan.planEndDate }}</span></span>
      </div>
      <div v-for="(sc, idx) in plan.scenarios || []" :key="idx" class="plan-scenario">
        <div class="small">
          <b>{{ sc.title || `情景 ${idx + 1}` }}</b>
          <span v-if="sc.action"> · {{ sc.action }}</span>
          <span v-if="sc.position"> · {{ sc.position }}</span>
          <span v-if="sc.invalidationReason" class="tag-mini" style="margin-left: 6px">已失效</span>
        </div>
        <div v-if="sc.condition" class="muted small">条件：{{ sc.condition }}</div>
        <div v-if="levels(sc)" class="muted small">{{ levels(sc) }}</div>
        <div v-if="sc.invalidationReason" class="muted small">{{ sc.invalidationReason }}</div>
      </div>
      <div class="row" style="margin-top: 8px; justify-content: flex-end; gap: 8px">
        <van-button size="mini" plain type="primary" @click="emit('status', plan, 'completed')">标记已完成</van-button>
        <van-button size="mini" plain type="danger" @click="emit('status', plan, 'expired')">作废</van-button>
      </div>
    </div>

    <details v-if="historyPlans.length" style="margin-top: 10px">
      <summary class="muted">历史计划（{{ historyPlans.length }}）</summary>
      <div v-for="plan in historyPlans" :key="plan.id" class="plan-row">
        <div class="row">
          <div>
            <b>{{ plan.summary || '交易计划' }}</b>
            <span class="tag-mini" style="margin-left: 6px">{{ statusText[plan.status] || plan.status }}</span>
          </div>
          <span class="muted small">{{ plan.planDate }}</span>
        </div>
        <div v-if="plan.invalidationReason" class="muted small">{{ plan.invalidationReason }}</div>
        <div v-for="(sc, idx) in plan.scenarios || []" :key="idx" class="plan-scenario">
          <div class="small"><b>{{ sc.title || `情景 ${idx + 1}` }}</b><span v-if="sc.action"> · {{ sc.action }}</span></div>
          <div v-if="sc.invalidationReason" class="muted small">{{ sc.invalidationReason }}</div>
        </div>
      </div>
    </details>
  </div>
</template>

<style scoped>
.plan-row {
  padding: 10px 0;
  border-bottom: 1px solid var(--ap-line, #eee);
}
.plan-scenario {
  margin-top: 6px;
}
</style>
