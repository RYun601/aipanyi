<script setup>
import { computed, reactive } from 'vue'
import { showToast } from 'vant'
import { api } from '../api'

const props = defineProps({
  show: { type: Boolean, default: false },
  plan: { type: Object, default: null }
})
const emit = defineEmits(['update:show', 'saved'])

const state = reactive({ saving: false })

const plan = computed(() => props.plan || null)

function close() {
  if (state.saving) return
  emit('update:show', false)
}

function scenarioLevels(sc) {
  const parts = []
  if (sc.stopLossPriceNum > 0) parts.push(`止损 ≤ ${Number(sc.stopLossPriceNum).toFixed(2)}`)
  if (sc.triggerPriceMin > 0 && sc.triggerPriceMax > 0) {
    parts.push(`触发 ${Number(sc.triggerPriceMin).toFixed(2)}–${Number(sc.triggerPriceMax).toFixed(2)}`)
  } else if (sc.triggerPriceMin > 0) {
    parts.push(`触发 ≥ ${Number(sc.triggerPriceMin).toFixed(2)}`)
  }
  if (sc.target1Min > 0) parts.push(`目标1 ≥ ${Number(sc.target1Min).toFixed(2)}`)
  if (sc.target2Min > 0) parts.push(`目标2 ≥ ${Number(sc.target2Min).toFixed(2)}`)
  return parts.join('；')
}

async function confirm() {
  if (!plan.value || state.saving) return
  state.saving = true
  try {
    await api.savePlan(plan.value)
    showToast('计划已保存，盘中触发会通知你')
    emit('saved')
    emit('update:show', false)
  } catch (e) {
    showToast(e?.message || '保存计划失败')
  } finally {
    state.saving = false
  }
}
</script>

<template>
  <van-popup
    :show="show"
    position="bottom"
    round
    :close-on-click-overlay="!state.saving"
    @update:show="emit('update:show', $event)"
  >
    <div class="sheet">
      <div class="sheet-title">AI 交易计划（待确认）</div>
      <div class="muted" style="margin-bottom: 12px">
        确认后按「计划开始/结束日期」在盘中监控；触发会发通知。AI 提取的计划需要你确认才会生效。
      </div>

      <template v-if="plan">
        <div class="card" style="margin-bottom: 10px">
          <div class="row">
            <b>{{ plan.stockName || plan.stockCode }}</b>
            <span class="tag-mini">{{ plan.planDate }} 起</span>
          </div>
          <div v-if="plan.summary" class="small" style="margin-top: 6px">{{ plan.summary }}</div>
          <div v-if="plan.overallJudgment" class="muted" style="margin-top: 4px">{{ plan.overallJudgment }}</div>
        </div>

        <div v-for="(sc, idx) in plan.scenarios || []" :key="idx" class="card" style="margin-bottom: 10px">
          <div class="row">
            <b>{{ sc.title || `情景 ${idx + 1}` }}</b>
            <span class="tag-mini">{{ sc.actionType || '计划' }}</span>
          </div>
          <div v-if="sc.condition" class="muted" style="margin-top: 4px">条件：{{ sc.condition }}</div>
          <div class="small" style="margin-top: 4px">动作：{{ sc.action || '按计划执行' }}<span v-if="sc.position"> · 仓位：{{ sc.position }}</span></div>
          <div v-if="scenarioLevels(sc)" class="small" style="margin-top: 4px">{{ scenarioLevels(sc) }}</div>
        </div>

        <div v-if="plan.discipline?.length" class="card" style="margin-bottom: 10px">
          <b>操作纪律</b>
          <div v-for="(d, i) in plan.discipline" :key="i" class="small" style="margin-top: 4px">
            {{ d.principle }}：{{ d.detail }}
          </div>
        </div>

        <div v-if="plan.riskWarning" class="hint" style="margin-top: 6px">{{ plan.riskWarning }}</div>
      </template>
      <div v-else class="muted">没有待确认的计划。</div>

      <div class="row" style="margin-top: 14px">
        <van-button plain block round :disabled="state.saving" @click="close">取消</van-button>
        <van-button type="primary" block round :loading="state.saving" :disabled="!plan" @click="confirm">
          确认保存计划
        </van-button>
      </div>
    </div>
  </van-popup>
</template>
