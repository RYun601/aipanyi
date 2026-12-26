<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { showConfirmDialog, showToast } from 'vant'
import { api, submitTradeDraft } from '../api'
import { onWS } from '../ws'
import { alertStatus, changeClass, directionText, fmtPercent, fmtPrice, fmtSignedMoney, notifyResultText, timeShort } from '../format'
import MarkdownView from '../components/MarkdownView.vue'
import AlertEdit from '../components/AlertEdit.vue'
import AlertSuggestions from '../components/AlertSuggestions.vue'
import PlanCard from '../components/PlanCard.vue'
import PlanSuggestions from '../components/PlanSuggestions.vue'
import TradeFillEdit from '../components/TradeFillEdit.vue'
import TradeHistory from '../components/TradeHistory.vue'

const props = defineProps({ code: { type: String, required: true } })
const router = useRouter()
const route = useRoute()
const alertContext = ref(null)
const planContext = ref(null)
const alertContextError = ref('')
const planContextError = ref('')
const alertEventId = computed(() => Number(route.query.eventId) || 0)
const planEventId = computed(() => Number(route.query.planEventId) || 0)
const notifyClick = computed(() => String(route.query.notifyClick || ''))
const contextText = { confirmed: "条件仍满足", invalidated: "条件已失效", observing: "等待指标确认", waiting: "等待新鲜行情", touched: "历史触价", batch: "同批策略" }
const ruleStateText = { current: "原规则仍为触发时版本", modified: "原规则已修改，以下是触发时版本", deleted: "原规则已删除或已被替换" }
const planStateText = { pending: "计划执行中", executing: "计划执行中", completed: "计划已完成", expired: "计划已作废", invalidated: "计划已失效", deleted: "原计划已删除", modified: "原计划已修改，以下是触发时版本" }
const planAlertText = { stop_loss: "计划止损", trigger: "情景触发", target1: "第一目标", target2: "第二目标" }

const pendingTrade = ref(null)
const restoringTrade = ref(false)
const tradeStrategy = ref(null)
const tradePosition = computed(() => tradeStrategy.value?.position?.revision ? tradeStrategy.value.position : null)
const showTrade = ref(false)
const showTradeHistory = ref(false)
const editTrade = ref(null)
const editBaseline = ref(false)
const tradeRefreshing = ref(false)
const strategyText = {
  pending: '正在重算',
  quote_pending: '行情待更新',
  rules_pending: '待设定策略条件',
  closed: '已清仓',
  observing: '继续观察',
  waiting_rebuy: '等待回补条件',
  conditions_met: '已有规则条件仍满足',
  outside_session: '等待交易时段'
}
let tradeLoadId = 0
let offTrade = null

const detail = ref(null)
const loading = ref(true)
const running = ref(false)
const draft = ref('')
const reasoning = ref('')
const cost = ref('')
const volume = ref('')
const showPosition = ref(false)
const withPosition = ref(true)
const positionOptions = ref([])
const loadingPositions = ref(false)
const positionContextError = ref('')
let positionLoadSeq = 0
let positionSelectionTouched = false
const showAlertEdit = ref(false)
const editingAlert = ref(null)
const showSuggestions = ref(false)
const suggestions = ref([])
const suggestionsChatId = ref('')
const consumedSuggestionChatId = ref('')
const plans = ref([])
const planSuggestion = ref(null)
const planSuggestionChatId = ref('')
const planSavedChatId = ref('')
const showPlanSuggestion = ref(false)
const showAnalysisSheet = ref(false)
const analysisPrompts = ref([])
const selectedPromptId = ref(0)
const analysisQuestion = ref('')
const loadingAnalysisPrompts = ref(false)
const showPromptPicker = ref(false)
const showPromptPreview = ref(false)
const analysisElsewhere = ref(false)
let offAnalysis = null
let offSuggestions = null
let offPlanSuggestions = null
let statusTimer = null

const item = computed(() => detail.value?.item || {})
const isFlatPosition = computed(() => {
  if (tradePosition.value?.revision) return Number(tradePosition.value.quantity) <= 0
  return Number(item.value.volume || 0) <= 0
})
const alerts = computed(() => detail.value?.alerts || [])
const savedAnalysis = computed(() => detail.value?.analysis || null)
const displayAnalysis = computed(() => draft.value || savedAnalysis.value?.content || '')
const canExtract = computed(() => !running.value && !!displayAnalysis.value.trim())
const currentCode = computed(() => (item.value.code || props.code || '').toLowerCase())
const selectedPositionCodes = computed(() =>
  positionOptions.value.filter((p) => p.selected).map((p) => p.code)
)
const selectedPromptName = computed(() => {
  const selected = analysisPrompts.value.find((p) => Number(p.id) === Number(selectedPromptId.value))
  return selected?.name || '默认（跟随设置）'
})
const promptColumns = computed(() =>
  analysisPrompts.value.map((p) => ({ text: p.name, value: String(p.id) }))
)
const promptPickerValue = computed(() => [String(selectedPromptId.value)])
const previewPrompts = computed(() =>
  analysisPrompts.value.filter((p) => Number(p.id) !== 0 && String(p.content || '').trim() !== '')
)
const allSelected = computed({
  get: () => positionOptions.value.length > 0 && positionOptions.value.every((p) => p.selected),
  set: (v) => {
    positionSelectionTouched = true
    positionOptions.value.forEach((p) => {
      p.selected = !!v
    })
  }
})

async function loadAlertContext() {
  const code = props.code
  const id = alertEventId.value
  const planId = planEventId.value
  const click = notifyClick.value
  alertContext.value = null
  planContext.value = null
  alertContextError.value = ''
  planContextError.value = ''
  if (!id && !planId) return
  try {
    if (id) {
      const result = await api.getAlertContext(code, id)
      if (code === props.code && id === alertEventId.value && click === notifyClick.value) alertContext.value = result
    }
  } catch (e) {
    if (code === props.code && id === alertEventId.value && click === notifyClick.value) {
      alertContextError.value = e?.message || '读取失败，该触发记录不存在或已清理'
    }
  }
  try {
    if (planId) {
      const result = await api.getPlanEventContext(code, planId)
      if (code === props.code && planId === planEventId.value && click === notifyClick.value) planContext.value = result
    }
  } catch (e) {
    if (code === props.code && planId === planEventId.value && click === notifyClick.value) {
      planContextError.value = e?.message || '读取失败，该计划触发记录不存在或已清理'
    }
  }
  if (code === props.code && click === notifyClick.value) {
    await nextTick()
    await new Promise((resolve) => requestAnimationFrame(resolve))
    const anchorId = id ? `trigger-alert-${id}` : `trigger-plan-${planId}`
    const anchor = document.getElementById(anchorId) ||
      document.getElementById(id ? 'trigger-alert-missing' : 'trigger-plan-missing')
    if (anchor) {
      const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
      anchor.scrollIntoView({ block: 'center', behavior: reduce ? 'auto' : 'smooth' })
      anchor.focus({ preventScroll: true })
    }
  }
}

watch([() => props.code, alertEventId, planEventId, notifyClick], loadAlertContext, { immediate: true })

async function load() {
  loading.value = true
  try {
    detail.value = await api.getStockDetail(props.code)
    const it = detail.value?.item || {}
    cost.value = it.costPrice ? String(it.costPrice) : ''
    volume.value = it.volume ? String(it.volume) : ''
  } catch (e) {
    showToast(e?.message || '加载个股失败')
  } finally {
    loading.value = false
  }
}

async function loadTradeDraft() {
  const code = props.code
  try {
    const draft = await api.getTradeDraft(code)
    if (code === props.code) pendingTrade.value = draft
  } catch {
    // Confirmation always checks the persistent draft before sending a new write.
  }
}

async function restoreTradeDraft() {
  if (restoringTrade.value || !pendingTrade.value) return
  restoringTrade.value = true
  try {
    const result = await submitTradeDraft(pendingTrade.value)
    showToast('已核对并恢复上次提交')
    await onTradeSaved(result)
  } catch (error) {
    showToast(error.message || '恢复提交失败')
    await loadTradeDraft()
  } finally {
    restoringTrade.value = false
  }
}

async function loadTradeStrategy(force = false) {
  const code = props.code
  const request = ++tradeLoadId
  if (force) tradeRefreshing.value = true
  try {
    const result = await (force ? api.refreshTradeStrategy(code) : api.getTradeStrategy(code))
    if (code === props.code && request === tradeLoadId) tradeStrategy.value = result
  } catch (e) {
    if (force) showToast(e?.message || '刷新策略失败')
  } finally {
    if (force) tradeRefreshing.value = false
  }
}

function openFill() {
  editTrade.value = null
  editBaseline.value = false
  showTrade.value = true
}

function openBaseline() {
  editTrade.value = null
  editBaseline.value = true
  showTrade.value = true
}

function openTradeCorrection(fill) {
  showTradeHistory.value = false
  editTrade.value = fill
  editBaseline.value = false
  showTrade.value = true
}

function openHistoryBaseline(baseline) {
  showTradeHistory.value = false
  openBaseline()
  editTrade.value = baseline
}

async function onTradeSaved(receipt) {
  const code = props.code
  await Promise.all([loadTradeStrategy(), loadTradeDraft()])
  if (code !== props.code) return
  const current = tradePosition.value || receipt
  if (detail.value?.item) {
    detail.value.item.costPrice = Number(current.netCost)
    detail.value.item.volume = current.quantity
  }
  if (receipt.quantity <= 0) {
    planSuggestion.value = null
    showPlanSuggestion.value = false
    suggestions.value = []
  }
  loadPlans()
  load()
}

function stopStatusPolling() {
  if (statusTimer) {
    window.clearInterval(statusTimer)
    statusTimer = null
  }
}

function startStatusPolling() {
  if (statusTimer) return
  statusTimer = window.setInterval(() => {
    syncAnalysisStatus()
  }, 5000)
}

// 页面在分析途中被切走再回来时，本地 running 状态已经丢失；这里以服务端状态为准。
async function syncAnalysisStatus() {
  try {
    const status = await api.getAnalysisStatus()
    const isRunning = !!status?.running
    const activeCode = String(status?.code || '').toLowerCase()
    if (isRunning && activeCode === currentCode.value) {
      running.value = true
      analysisElsewhere.value = false
    } else if (isRunning) {
      running.value = false
      analysisElsewhere.value = true
    } else {
      const wasRunning = running.value
      running.value = false
      analysisElsewhere.value = false
      if (wasRunning) await load()
    }
    if (isRunning) startStatusPolling()
    else stopStatusPolling()
  } catch {
    // 状态查询失败不应该影响详情页本身。
  }
}

function onAnalysis(payload) {
  if (!payload || payload.code !== props.code) return
  analysisElsewhere.value = false
  if (payload.delta) {
    draft.value += payload.delta
    running.value = true
  }
  if (payload.reasoning) reasoning.value += payload.reasoning
  if (payload.done) {
    running.value = false
    if (payload.error) showToast(payload.error)
    if (payload.canceled) showToast('已取消分析')
    if (payload.saved) load()
  }
}

async function openAnalysisSheet() {
  if (running.value) return
  if (analysisElsewhere.value) {
    showToast('另一只股票正在分析，请稍候')
    return
  }
  if (loadingPositions.value) {
    showToast('正在读取持仓，请稍候')
    return
  }
  analysisQuestion.value = ''
  closePromptOverlays()
  showAnalysisSheet.value = true
  await loadAnalysisPrompts()
}

async function loadAnalysisPrompts() {
  if (analysisPrompts.value.length) return
  loadingAnalysisPrompts.value = true
  try {
    const list = await api.listAnalysisPrompts()
    analysisPrompts.value = Array.isArray(list) ? list : []
    try {
      const settings = await api.getSettings()
      const defaultId = Number(settings?.defaultPromptId) || 0
      selectedPromptId.value = analysisPrompts.value.some((p) => Number(p.id) === defaultId) ? defaultId : 0
    } catch {
      // 读取默认提示词失败不影响选择模板，退回到“跟随设置”。
      selectedPromptId.value = 0
    }
  } catch (e) {
    showToast(e?.message || '读取提示词失败')
    analysisPrompts.value = [
      { id: 0, name: '默认（跟随设置）', content: '', type: 'default' },
      { id: -1, name: '内置：中性分析', content: '', type: 'builtin' },
      { id: -2, name: '内置：持仓分析', content: '', type: 'builtin' }
    ]
    selectedPromptId.value = 0
  } finally {
    loadingAnalysisPrompts.value = false
  }
}

function openPromptPicker() {
  if (loadingAnalysisPrompts.value) return
  showPromptPreview.value = false
  showPromptPicker.value = true
}

function onPromptConfirm(payload) {
  const value = payload?.selectedValues?.[0] ?? payload?.selectedOptions?.[0]?.value
  selectedPromptId.value = Number(value) || 0
  showPromptPicker.value = false
}

function openPromptPreview() {
  showPromptPicker.value = false
  showPromptPreview.value = true
}

function closePromptOverlays() {
  showPromptPicker.value = false
  showPromptPreview.value = false
}

async function confirmStartAnalysis() {
  if (running.value) return
  if (analysisElsewhere.value) {
    showToast('另一只股票正在分析，请稍候')
    return
  }
  if (loadingPositions.value) {
    showToast('正在读取持仓，请稍候')
    return
  }
  showAnalysisSheet.value = false
  running.value = true
  draft.value = ''
  reasoning.value = ''
  resetSuggestionCache()
  try {
    await api.startAnalysis(
      props.code,
      withPosition.value,
      withPosition.value ? selectedPositionCodes.value : [],
      selectedPromptId.value,
      analysisQuestion.value
    )
    showToast('AI 分析已开始')
  } catch (e) {
    running.value = false
    showToast(e?.message || '启动分析失败')
  }
}

function resetPositionContext() {
  withPosition.value = true
  positionOptions.value = []
  positionContextError.value = ''
  positionSelectionTouched = false
  loadPositionOptions(true)
}

async function loadPositionOptions(reset = false) {
  const code = props.code
  const seq = ++positionLoadSeq
  const previous = new Set(positionOptions.value.filter((x) => x.selected).map((x) => x.code))
  positionContextError.value = ''
  loadingPositions.value = true
  try {
    const list = await api.getWatchlist()
    if (seq !== positionLoadSeq || code !== props.code) return
    const positions = (Array.isArray(list) ? list : [])
      .filter((x) => Number(x.costPrice) > 0 && Number(x.volume) > 0)
      .map((x) => ({ ...x, selected: reset || !positionSelectionTouched || previous.has(x.code) }))
    positionOptions.value = positions
  } catch (e) {
    if (seq !== positionLoadSeq || code !== props.code) return
    positionOptions.value = []
    positionContextError.value = e?.message || '读取持仓失败'
  } finally {
    if (seq === positionLoadSeq) loadingPositions.value = false
  }
}

async function onWithPositionChange(v) {
  if (v && !positionOptions.value.length && !loadingPositions.value && positionContextError.value) {
    await loadPositionOptions(false)
  }
}

function onPositionItemChange(p, v) {
  positionSelectionTouched = true
  p.selected = v
}

async function cancelAnalysis() {
  try {
    await api.cancelAnalysis()
  } catch (e) {
    showToast(e?.message || '取消失败')
  }
}

function openPosition() {
  if (tradePosition.value) {
    openBaseline()
    return
  }
  const it = item.value
  cost.value = it.costPrice ? String(it.costPrice) : ''
  volume.value = it.volume ? String(it.volume) : ''
  showPosition.value = true
}

async function savePosition() {
  const c = Number(cost.value)
  const v = Number(volume.value)
  if (!Number.isFinite(c) || c < 0 || !Number.isFinite(v) || v < 0) {
    showToast('请输入正确的成本价和持仓数量')
    return
  }
  try {
    const msg = await api.setPosition(props.code, c, v)
    showToast(msg || '已保存')
    showPosition.value = false
    await load()
    if (withPosition.value) await loadPositionOptions(false)
  } catch (e) {
    showToast(e?.message || '保存失败')
  }
}

function openAddAlert() {
  editingAlert.value = null
  showAlertEdit.value = true
}

function openEditAlert(a) {
  editingAlert.value = a
  showAlertEdit.value = true
}

async function toggleAlert(a, enabled) {
  const old = a.enabled
  a.enabled = enabled
  try {
    await api.setAlertEnabled(a.id, enabled)
  } catch (e) {
    a.enabled = old
    showToast(e?.message || '设置失败')
  }
}

async function removeAlert(a) {
  try {
    await showConfirmDialog({
      title: '删除提醒',
      message: `确定删除 ${a.name || a.code} ${directionText(a.direction)} ${a.price} 的提醒吗？`
    })
  } catch {
    return
  }
  try {
    await api.deleteAlert(a.id)
    showToast('已删除')
    await load()
  } catch (e) {
    showToast(e?.message || '删除失败')
  }
}

function resetSuggestionCache() {
  suggestions.value = []
  suggestionsChatId.value = ''
}

// 分析结束后后台可能已经提取过一份建议；只有它仍对应当前分析结果时才复用，
// 避免用户点“从分析中提取提醒”时再调用一次 AI。
function cachedSuggestionsReady() {
  if (!suggestions.value.length) return false
  const currentChatId = savedAnalysis.value?.chatId || ''
  return !suggestionsChatId.value || !currentChatId || suggestionsChatId.value === currentChatId
}

async function extractAlerts() {
  if (cachedSuggestionsReady()) {
    showSuggestions.value = true
    return
  }
  try {
    const data = await api.extractAlerts(props.code)
    const list = Array.isArray(data) ? data : []
    if (!list.length) {
      showToast('本次分析没有明确价格')
      return
    }
    suggestions.value = list
    suggestionsChatId.value = savedAnalysis.value?.chatId || ''
    showSuggestions.value = true
  } catch (e) {
    showToast(e?.message || '提取提醒失败')
  }
}

function onSuggestionsSaved() {
  // 已确认过的建议不再作为“待查看”缓存，避免保存后再次弹出旧内容。
  const chatId = suggestionsChatId.value || savedAnalysis.value?.chatId || ''
  if (chatId) consumedSuggestionChatId.value = chatId
  resetSuggestionCache()
  load()
}

async function loadPlans() {
  const code = props.code
  try {
    const rows = await api.listPlans(code)
    if (code === props.code) plans.value = Array.isArray(rows) ? rows : []
  } catch {
    if (code === props.code) plans.value = []
  }
}

async function extractPlan() {
  if (running.value) return
  try {
    planSuggestion.value = await api.extractPlan(props.code)
    showPlanSuggestion.value = true
  } catch (e) {
    showToast(e?.message || '提取计划失败')
  }
}

function onPlanSaved() {
  if (planSuggestionChatId.value) planSavedChatId.value = planSuggestionChatId.value
  planSuggestion.value = null
  showPlanSuggestion.value = false
  showToast('计划已保存')
  loadPlans()
}

async function setPlanStatus(plan, status) {
  try {
    await api.updatePlanStatus(plan.id, status)
    showToast(status === 'completed' ? '已标记完成' : '计划已作废')
    loadPlans()
  } catch (e) {
    showToast(e?.message || '更新计划失败')
  }
}

onMounted(() => {
  offTrade = onWS('mobileTradeStrategy', (message) => {
    if (message?.code === currentCode.value) loadTradeStrategy()
  })
  resetPositionContext()
  loadTradeStrategy()
  loadTradeDraft()
  load()
  loadPlans()
  syncAnalysisStatus()
  offAnalysis = onWS('mobileAnalysis', onAnalysis)
  offSuggestions = onWS('mobileAlertSuggestions', (payload) => {
    if (!payload || payload.code !== props.code) return
    // 自动提取失败只写服务端日志；用户手动提取时仍会看到具体错误。
    if (payload.error) return
    // 新一轮分析进行中，旧分析迟到的提取结果不能覆盖缓存。
    if (running.value) return
    // 这份分析的建议已经确认过，迟到的自动提取结果不再缓存。
    if (payload.chatId && payload.chatId === consumedSuggestionChatId.value) return
    // 只缓存，不自动弹窗；用户点“从分析中提取提醒”时再打开确认面板。
    suggestions.value = payload.suggestions || []
    suggestionsChatId.value = payload.chatId || ''
  })
  offPlanSuggestions = onWS('mobilePlanSuggestions', (payload) => {
    if (!payload || payload.code !== props.code || payload.error) return
    if (payload.chatId && payload.chatId === planSavedChatId.value) return
    // 只缓存，由用户点“查看并确认”后再保存；不自动弹窗打断阅读。
    planSuggestion.value = payload.plan || null
    planSuggestionChatId.value = payload.chatId || ''
  })
})

onBeforeUnmount(() => {
  stopStatusPolling()
  offAnalysis && offAnalysis()
  offSuggestions && offSuggestions()
  offPlanSuggestions && offPlanSuggestions()
  offTrade && offTrade()
  tradeLoadId++
})

watch(
  () => props.code,
  () => {
    stopStatusPolling()
    draft.value = ''
    reasoning.value = ''
    running.value = false
    analysisElsewhere.value = false
    resetPositionContext()
    tradeStrategy.value = null
    pendingTrade.value = null
    showTrade.value = false
    showTradeHistory.value = false
    plans.value = []
    planSuggestion.value = null
    planSuggestionChatId.value = ''
    planSavedChatId.value = ''
    showPlanSuggestion.value = false
    resetSuggestionCache()
    loadTradeStrategy()
    loadTradeDraft()
    load()
    loadPlans()
    syncAnalysisStatus()
  }
)
</script>

<template>
  <div>
    <van-nav-bar
      :title="item.name || code"
      left-arrow
      fixed
      placeholder
      @click-left="router.back()"
    />

    <div class="page">
      <van-loading v-if="loading && !detail" style="padding: 80px 0" vertical>加载中</van-loading>

      <template v-else>
        <div v-if="alertContextError" id="trigger-alert-missing" class="card trigger-target" tabindex="-1">
          <div class="row"><b>提醒记录不可用</b><span class="tag-mini">未定位</span></div>
          <div class="small trigger-error">{{ alertContextError }}</div>
          <div class="muted small">原触发记录可能已清理，无法恢复触发时的规则依据。</div>
        </div>
        <div v-if="planContextError" id="trigger-plan-missing" class="card trigger-target" tabindex="-1">
          <div class="row"><b>计划触发记录不可用</b><span class="tag-mini">未定位</span></div>
          <div class="small trigger-error">{{ planContextError }}</div>
          <div class="muted small">原计划触发记录可能已清理，无法恢复触发时的情景依据。</div>
        </div>
        <template v-if="alertContext">
          <div
            v-for="e in alertContext.events"
            :id="`trigger-alert-${e.id}`"
            :key="e.id"
            class="card trigger-target"
            :class="{ 'trigger-target--current': e.id === alertEventId }"
            tabindex="-1"
          >
            <div class="row">
              <b>提醒触发记录 #{{ e.id }}</b>
              <span v-if="e.id === alertEventId" class="tag-mini trigger-now">本次通知</span>
            </div>
            <div class="small trigger-rule-line">
              规则 #{{ e.ruleSnapshot?.alertId || e.alertId }} · 版本 v{{ e.ruleSnapshot?.revision ?? '-' }}
              <span class="tag-mini">{{ alertContext.events.length > 1 ? '同批策略' : contextText[alertContext.status] }}</span>
              <span class="tag-mini">{{ contextText[e.currentStatus] || e.currentStatus }}</span>
            </div>
            <div class="small trigger-facts">
              <div><b>{{ directionText(e.ruleSnapshot?.direction || e.direction) }} {{ fmtPrice(e.ruleSnapshot?.threshold ?? e.threshold) }}</b> · 触发价 {{ fmtPrice(e.price) }} · {{ timeShort(e.triggeredAt) }}</div>
              <div>提醒方式：{{ (e.ruleSnapshot?.mode || e.mode) === 'strategy' ? ((e.ruleSnapshot?.phase || 'intraday') === 'close' ? '收盘确认策略' : '盘中策略') : '纯价格提醒' }}</div>
              <div v-if="e.ruleSnapshot?.note">规则说明：{{ e.ruleSnapshot.note }}</div>
              <div v-if="(e.ruleSnapshot?.mode || e.mode) === 'strategy'">
                条件：量比 ≥ {{ e.ruleSnapshot?.minVolumeRatio || '—' }} ·
                {{ e.ruleSnapshot?.bookSide === 'sell' ? '卖盘占优' : '买盘占优' }} ≥ {{ e.ruleSnapshot?.minBookBias ? fmtPercent(e.ruleSnapshot.minBookBias * 100) : '—' }}
              </div>
              <div v-if="e.evidence">触发行情：量比 {{ e.evidence.volumeRatio ?? '—' }} · 买卖盘 {{ e.evidence.bookBias == null ? '—' : fmtPercent(e.evidence.bookBias * 100) }}</div>
              <div v-if="e.notifyResult && e.notifyResult !== 'submitted'" class="trigger-error">当时通知未展示：{{ notifyResultText(e.notifyResult) }}</div>
            </div>
            <div v-if="e.ruleState && e.ruleState !== 'current'" class="small trigger-rule-state">
              {{ ruleStateText[e.ruleState] || '原规则状态无法确认' }}；本记录展示的是触发时快照，不会定位成另一条规则。
            </div>
            <div v-else-if="!e.ruleSnapshot?.note && e.ruleSnapshot?.source === undefined" class="muted small">
              升级前的旧记录只保存了基础字段，未保存完整规则快照。
            </div>
          </div>
        </template>
        <div
          v-if="planContext"
          :id="`trigger-plan-${planContext.event.id}`"
          class="card trigger-target trigger-target--current"
          tabindex="-1"
        >
          <div class="row">
            <b>计划触发记录 #{{ planContext.event.id }}</b>
            <span class="tag-mini trigger-now">本次通知</span>
          </div>
          <div class="small trigger-rule-line">
            计划 #{{ planContext.snapshot.planId || planContext.event.planId }} · 版本 v{{ planContext.snapshot.planRevision ?? '-' }}
            <span class="tag-mini">{{ planStateText[planContext.planState] || planContext.planState }}</span>
          </div>
          <div class="small trigger-facts">
            <div><b>{{ planContext.snapshot.scenario?.title || planContext.event.scenarioTitle || '计划情景' }}</b> · {{ planAlertText[planContext.event.alertType] || planContext.event.alertType }} · 触发价 {{ fmtPrice(planContext.event.price) }}</div>
            <div>情景序号：第 {{ (planContext.snapshot.scenarioIndex ?? planContext.event.scenarioIndex) + 1 }} 个 · {{ timeShort(planContext.event.triggeredAt) }}</div>
            <div v-if="planContext.snapshot.scenario?.condition">条件：{{ planContext.snapshot.scenario.condition }}</div>
            <div v-if="planContext.snapshot.scenario?.action">动作：{{ planContext.snapshot.scenario.action }}<span v-if="planContext.snapshot.scenario.position"> · 仓位：{{ planContext.snapshot.scenario.position }}</span></div>
            <div v-if="planContext.event.notifyResult && planContext.event.notifyResult !== 'submitted'" class="trigger-error">当时通知未展示：{{ notifyResultText(planContext.event.notifyResult) }}</div>
            <div v-if="planContext.planReason" class="trigger-rule-state">{{ planContext.planReason }}</div>
            <div v-if="planContext.planState === 'modified'">原计划已修改，以上是触发时的情景快照，不会定位到修改后的情景。</div>
            <div v-if="!planContext.hasSnapshot" class="muted">升级前的旧记录未保存完整情景快照，以下仅展示可确认字段。</div>
          </div>
        </div>
        <div class="card">
          <div class="row">
            <div>
              <div class="muted mono">{{ item.code || code }}</div>
              <div class="price-big" :class="changeClass(item.changePercent)">{{ fmtPrice(item.price) }}</div>
              <div class="small" :class="changeClass(item.changePercent)">
                {{ item.changeAmount >= 0 ? '+' : '' }}{{ fmtPrice(item.changeAmount) }} / {{ fmtPercent(item.changePercent) }}
              </div>
            </div>
            <div style="text-align: right">
              <div class="muted">成本 / 持仓</div>
              <div class="price-mid">
                {{ item.costPrice ? fmtPrice(item.costPrice) : '--' }}
                <span class="muted" style="font-size: 13px">/ {{ item.volume || 0 }}</span>
              </div>
              <div v-if="item.costPrice > 0 && item.volume > 0" class="small" :class="changeClass(item.profitAmount)">
                {{ fmtSignedMoney(item.profitAmount) }} ({{ fmtPercent(item.profitPercent) }})
              </div>
              <van-button size="small" plain type="primary" style="margin-top: 6px" @click="openPosition">
                {{ tradePosition ? "对账期初" : "设置成本" }}
              </van-button>
            </div>
          </div>
          <div v-if="item.quoteTime" class="muted" style="margin-top: 8px">行情时间 {{ item.quoteTime }}</div>
        </div>

        <div v-if="item.followed || tradePosition" class="card">
          <div class="row">
            <b>今日策略</b>
            <van-button v-if="tradePosition && item.followed" size="small" plain :loading="tradeRefreshing" @click="loadTradeStrategy(true)">刷新策略</van-button>
          </div>
          <template v-if="tradePosition">
            <div class="muted" style="margin: 6px 0">
              {{ tradeStrategy.tradingDate }} · {{ strategyText[tradeStrategy.status] }}
              <span v-if="tradeStrategy.quoteAt"> · 行情 {{ new Date(tradeStrategy.quoteAt).toLocaleTimeString() }}</span>
            </div>
            <div class="small">剩余 {{ tradePosition.quantity }} 股 · 均价 {{ tradePosition.averageCost }} · 每股净投入 {{ tradePosition.netCost }}</div>
            <div class="small">本轮净投入 {{ tradePosition.netInvested }} · 本段已实现 {{ tradePosition.realized }}</div>
            <template v-if="tradeStrategy.bought && tradeStrategy.tradeIds?.length">
              <div class="small">今日买入 {{ tradeStrategy.bought.quantity }} 股，均价 {{ tradeStrategy.bought.averagePrice }}，净支出 {{ tradeStrategy.bought.netAmount }}</div>
              <div class="small">今日卖出 {{ tradeStrategy.sold.quantity }} 股，均价 {{ tradeStrategy.sold.averagePrice }}，净回款 {{ tradeStrategy.sold.netAmount }}</div>
              <div class="small">今日已实现 {{ tradeStrategy.todayRealized }} · 本轮回补 {{ tradeStrategy.matchedShares }} 股 · 未配对 {{ tradeStrategy.unmatchedShares }} 股</div>
              <div v-if="tradeStrategy.matchedShares" class="small">已回补净差额（含费用） {{ tradeStrategy.matchedSavings }}</div>
            </template>
            <div v-else class="small">已保存期初持仓，当前账段暂无成交。买入或卖出需确认入账后才计入汇总。</div>
          </template>
          <div v-else class="muted" style="margin: 6px 0">可先填写买入或卖出，首次提交前需核对期初持仓。</div>
          <div v-if="pendingTrade" class="small" style="margin-top: 8px">
            有一笔提交待核对
            <van-button size="small" plain :loading="restoringTrade" @click="restoreTradeDraft">恢复上次提交</van-button>
          </div>
          <div class="row" style="margin-top: 8px">
            <van-button v-if="item.followed" :disabled="!!pendingTrade" size="small" type="primary" plain @click="openFill">记录成交</van-button>
            <van-button size="small" plain @click="showTradeHistory = true">{{ tradeStrategy?.tradeIds?.length ? '成交记录及策略依据' : '成交记录' }}</van-button>
          </div>
        </div>

        <div class="card">
          <div class="row">
            <div>
              <div style="font-size: 17px; font-weight: 650">AI 分析</div>
              <div class="muted">
                <span v-if="running">正在分析，请稍候…</span>
                <span v-else-if="analysisElsewhere">另一只股票正在分析，请稍候…</span>
                <span v-else-if="savedAnalysis">上次 {{ savedAnalysis.createdAt }} · {{ savedAnalysis.modelName || 'AI' }}</span>
                <span v-else>点「开始分析」可选提示词和本次问题</span>
              </div>
            </div>
            <div class="row" style="gap: 6px">
              <van-button v-if="running" size="small" plain type="danger" @click="cancelAnalysis">取消</van-button>
              <van-button v-else-if="analysisElsewhere" size="small" disabled>分析进行中</van-button>
              <van-button v-else size="small" type="primary" :disabled="loadingPositions" @click="openAnalysisSheet">开始分析</van-button>
            </div>
          </div>

          <div class="position-toggle">
            <div class="row position-toggle-head">
              <div>
                <div class="position-toggle-title">带入持仓信息</div>
                <div class="muted">默认开启；仅把本次勾选的持仓成本与数量发送给 AI；可随时关闭</div>
              </div>
              <van-switch
                v-model="withPosition"
                size="22px"
                :disabled="running"
                @update:model-value="onWithPositionChange"
              />
            </div>

            <div v-if="withPosition" class="position-picker">
              <div class="row position-picker-head">
                <span class="muted">选择持仓（默认全选，仅列出已配置成本/持仓的股票）</span>
                <van-checkbox
                  v-if="positionOptions.length"
                  v-model="allSelected"
                  shape="square"
                  icon-size="15px"
                  :disabled="running"
                >
                  全选
                </van-checkbox>
              </div>
              <div v-if="loadingPositions" class="muted" style="padding: 8px 0">正在读取持仓…</div>
              <div v-else-if="positionContextError" class="muted" style="padding: 8px 0">
                读取持仓失败：{{ positionContextError }}。本次可不带持仓继续分析。
                <van-button size="mini" plain @click="loadPositionOptions(false)">重试</van-button>
              </div>
              <div v-else-if="!positionOptions.length" class="muted" style="padding: 8px 0">
                当前没有可带入的持仓，本次将带入 0 只，不会发送持仓明细，可正常分析。
              </div>
              <div
                v-for="p in positionOptions"
                :key="p.code"
                class="position-row"
                :class="{ current: p.code === currentCode }"
              >
                <div class="position-main">
                  <div class="position-name">
                    {{ p.name || p.code }}
                    <span class="muted mono">{{ p.code }}</span>
                    <van-tag v-if="p.code === currentCode" type="primary" plain size="mini">当前</van-tag>
                  </div>
                  <div class="muted position-meta">
                    成本 {{ fmtPrice(p.costPrice) }} · 持仓 {{ p.volume }} 股
                    <span v-if="p.costPrice > 0 && p.volume > 0" :class="changeClass(p.profitAmount)">
                      · {{ fmtSignedMoney(p.profitAmount) }} ({{ fmtPercent(p.profitPercent) }})
                    </span>
                  </div>
                </div>
                <van-switch :model-value="p.selected" size="20px" :disabled="running" @update:model-value="(v) => onPositionItemChange(p, v)" />
              </div>
              <div class="muted" style="margin-top: 6px">
                只把勾选的股票和成本/持仓发送给 AI；不含现金、未勾选股票。
              </div>
            </div>
          </div>

          <div v-if="running && !displayAnalysis" style="padding: 18px 0">
            <van-loading size="22">AI 正在读取行情与策略…</van-loading>
          </div>

          <template v-if="displayAnalysis">
            <div class="divider"></div>
            <div v-if="isFlatPosition" class="trigger-rule-state">
              当前已清仓：以下文字仅作为分析参考。卖出、减仓、清仓、止盈、止损等依赖持仓的表述不适用于当前空仓，不能作为有效执行方案；可保存的计划和提醒已按当前持仓过滤。
            </div>
            <MarkdownView :content="displayAnalysis" />
            <details v-if="reasoning" style="margin-top: 10px">
              <summary class="muted">思考过程</summary>
              <div class="muted" style="white-space: pre-wrap; margin-top: 6px">{{ reasoning }}</div>
            </details>
            <div class="row" style="margin-top: 12px">
              <van-button size="small" plain type="primary" :disabled="!canExtract" @click="extractAlerts">
                从分析中提取提醒
              </van-button>
              <span v-if="cachedSuggestionsReady()" class="muted small">
                已提取 {{ suggestions.length }} 条，点击确认
              </span>
            </div>
          </template>
        </div>

        <PlanCard
          :plans="plans"
          :suggestion="planSuggestion"
          :can-extract="!!displayAnalysis && !running"
          @extract="extractPlan"
          @open-suggestion="showPlanSuggestion = true"
          @status="setPlanStatus"
        />

        <div class="card">
          <div class="row">
            <div>
              <div style="font-size: 17px; font-weight: 650">价格提醒</div>
              <div class="muted">交易时段每 30 秒检查一次</div>
            </div>
            <van-button size="small" plain type="primary" @click="openAddAlert">添加</van-button>
          </div>

          <div v-if="!alerts.length" class="muted" style="padding: 14px 0">
            还没有提醒。可以手动添加，也可以让 AI 从分析里提取。
          </div>

          <div v-for="a in alerts" :key="a.id" style="padding: 10px 0; border-bottom: 1px solid var(--ap-line)">
            <div class="row">
              <div>
                <div>
                  <b>{{ directionText(a.direction) }} {{ fmtPrice(a.price) }}</b>
                  <span v-if="a.source === 'ai'" class="tag-mini" style="margin-left: 6px">AI</span>
                </div>
                <div v-if="a.note" class="muted">{{ a.note }}</div>
                <div class="muted">
                  触发 {{ a.triggerCount }} 次
                  <span v-if="a.lastTriggeredAt"> · 最近 {{ timeShort(a.lastTriggeredAt) }}</span>
                </div>
              </div>
              <div class="row" style="gap: 8px">
                <span class="tag-mini">{{ alertStatus(a) }}</span>
                <van-switch :model-value="a.enabled" size="20px" :disabled="a.needsReview" @update:model-value="(v) => toggleAlert(a, v)" />
                <van-icon name="edit" size="18" @click="openEditAlert(a)" />
                <van-icon name="delete-o" size="18" color="#e5484d" @click="removeAlert(a)" />
              </div>
            </div>
          </div>
        </div>

        <div class="hint">
          提醒依赖本地后台服务。若手机清理了 App，通知会停止；请在系统设置里允许自启动、后台活动，并关闭电池优化。
        </div>
      </template>
    </div>

    <van-popup v-model:show="showPosition" position="bottom" round>
      <div class="sheet">
        <div class="sheet-title">成本与持仓</div>
        <div class="muted" style="margin-bottom: 12px">
          默认仅用于本次分析；可在 AI 分析卡片关闭或逐只取消，不会记为永久设置。
        </div>
        <van-cell-group inset style="margin: 0 0 12px">
          <van-field v-model="cost" type="number" label="成本价" placeholder="例如 12.30" input-align="right" />
          <van-field v-model="volume" type="number" label="持仓(股)" placeholder="例如 1000" input-align="right" />
        </van-cell-group>
        <van-button type="primary" block round @click="savePosition">保存</van-button>
      </div>
    </van-popup>

    <van-popup
      v-model:show="showAnalysisSheet"
      position="bottom"
      round
      closeable
      :style="{ maxHeight: '88%' }"
      @closed="closePromptOverlays"
    >
      <div class="sheet analysis-sheet">
        <div class="sheet-title">开始分析</div>
        <div class="muted analysis-sheet-hint">
          选择本次使用的系统提示词，并可补充本次问题。只影响这一次，不会修改设置里的默认提示词。
        </div>

        <div v-if="withPosition" class="analysis-context">
          已带入 {{ selectedPositionCodes.length }} 只持仓
          <span v-if="selectedPositionCodes.includes(currentCode)">（含当前股票）</span>
          <div v-if="!selectedPositionCodes.length" class="muted">本次不带入持仓明细，仍可正常分析。</div>
        </div>
        <div v-else class="analysis-context muted">本次不带入持仓信息</div>

        <div class="analysis-section-title">系统提示词</div>
        <div v-if="loadingAnalysisPrompts" class="muted" style="padding: 8px 0">正在读取提示词…</div>
        <template v-else>
          <van-cell-group inset>
            <van-cell
              title="本次使用"
              :value="selectedPromptName"
              is-link
              clickable
              @click="openPromptPicker"
            />
          </van-cell-group>
          <van-button
            v-if="previewPrompts.length"
            class="prompt-preview-btn"
            size="small"
            type="primary"
            plain
            block
            icon="eye-o"
            @click="openPromptPreview"
          >
            查看提示词全文
          </van-button>
        </template>

        <div class="analysis-section-title">本次问题</div>
        <van-field
          v-model="analysisQuestion"
          type="textarea"
          rows="3"
          autosize
          maxlength="2000"
          show-word-limit
          placeholder="可补充本次关注点，例如：结合我的持仓给出止损位。留空则使用默认问题。"
        />

        <div class="analysis-sheet-actions">
          <van-button block plain @click="showAnalysisSheet = false">取消</van-button>
          <van-button
            block
            type="primary"
            :loading="running"
            :disabled="loadingAnalysisPrompts || loadingPositions"
            @click="confirmStartAnalysis"
          >
            开始分析
          </van-button>
        </div>
      </div>
    </van-popup>

    <van-popup
      v-model:show="showPromptPicker"
      position="bottom"
      round
      :z-index="3000"
    >
      <van-picker
        title="选择系统提示词"
        :columns="promptColumns"
        :model-value="promptPickerValue"
        @confirm="onPromptConfirm"
        @cancel="showPromptPicker = false"
      />
    </van-popup>

    <van-popup
      v-model:show="showPromptPreview"
      position="bottom"
      round
      closeable
      :style="{ height: '86%' }"
      :z-index="3100"
    >
      <div class="sheet prompt-preview-sheet">
        <div class="sheet-title">提示词全文</div>
        <div class="muted prompt-preview-hint">
          这里只查看全文，返回后可在「本次使用」下拉框中选择。内置提示词和已保存模板都会列在下面。
        </div>
        <div v-for="p in previewPrompts" :key="p.id" class="prompt-preview-card">
          <div class="prompt-preview-head">
            <div class="prompt-preview-name">{{ p.name }}</div>
            <van-tag
              v-if="Number(p.id) === Number(selectedPromptId)"
              type="primary"
              plain
              size="mini"
            >
              本次选中
            </van-tag>
            <van-tag v-else type="default" plain size="mini">
              {{ p.type === 'builtin' ? '内置' : '已保存' }}
            </van-tag>
          </div>
          <div class="prompt-full-content">{{ p.content }}</div>
        </div>
        <div class="muted prompt-preview-note">
          「默认（跟随设置）」会使用设置页当前选中的系统提示词，不在这里重复展示正文。
        </div>
        <van-button block plain round @click="showPromptPreview = false">返回</van-button>
      </div>
    </van-popup>

    <TradeFillEdit
      :key="code"
      v-model:show="showTrade"
      :code="code"
      :baseline="editBaseline"
      :fill="editTrade"
      :alert-event-id="alertContext ? alertEventId : 0"
      :legacy-cost="item.costPrice || 0"
      :legacy-volume="item.volume || 0"
      :position="tradePosition"
      @saved="onTradeSaved"
    />
    <TradeHistory
      :key="'history-' + code"
      v-model:show="showTradeHistory"
      :code="code"
      :revision="tradePosition?.revision || 0"
      :highlights="tradeStrategy?.tradeIds || []"
      @edit="openTradeCorrection"
      @edit-baseline="openHistoryBaseline"
      @saved="onTradeSaved"
    />
    <AlertEdit
      v-model:show="showAlertEdit"
      :stock="{ code: item.code || code, name: item.name || '' }"
      :alert="editingAlert"
      :has-ledger="!!tradePosition && tradePosition.quantity > 0"
      @saved="load"
    />

    <AlertSuggestions
      v-model:show="showSuggestions"
      :code="item.code || code"
      :name="item.name || ''"
      :suggestions="suggestions"
      @saved="onSuggestionsSaved"
    />

    <PlanSuggestions
      v-model:show="showPlanSuggestion"
      :plan="planSuggestion"
      @saved="onPlanSaved"
    />
  </div>
</template>

<style scoped>
.position-toggle {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--ap-line);
}
.position-toggle-head {
  justify-content: space-between;
  gap: 12px;
}
.position-toggle-title {
  font-size: 15px;
  font-weight: 650;
}
.position-picker {
  margin-top: 10px;
}
.position-picker-head {
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 2px;
}
.position-row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 9px 0;
  border-bottom: 1px solid var(--ap-line);
}
.position-row.current {
  background: var(--ap-primary-soft, rgba(25, 137, 250, 0.06));
  margin: 0 -8px;
  padding-left: 8px;
  padding-right: 8px;
  border-radius: 8px;
}
.position-main {
  flex: 1;
  min-width: 0;
}
.position-name {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 14px;
  font-weight: 600;
}
.position-meta {
  font-size: 12px;
  margin-top: 2px;
  line-height: 1.45;
}
.analysis-sheet {
  padding-bottom: calc(16px + env(safe-area-inset-bottom));
}
.analysis-sheet-hint {
  margin-bottom: 10px;
  line-height: 1.55;
}
.analysis-context {
  margin: 6px 0 2px;
  font-size: 13px;
  font-weight: 600;
}
.analysis-section-title {
  margin: 14px 0 6px;
  font-size: 14px;
  font-weight: 650;
}
.prompt-preview-btn {
  margin-top: 8px;
}
.prompt-preview-sheet {
  padding-bottom: calc(18px + env(safe-area-inset-bottom));
}
.prompt-preview-hint {
  margin-bottom: 12px;
  line-height: 1.55;
}
.prompt-preview-card {
  padding: 12px 0;
  border-bottom: 1px solid var(--ap-line);
}
.prompt-preview-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 8px;
}
.prompt-preview-name {
  min-width: 0;
  font-size: 14px;
  font-weight: 650;
}
.prompt-full-content {
  color: var(--ap-text-2, #4b5563);
  font-size: 13px;
  line-height: 1.65;
  white-space: pre-wrap;
  word-break: break-word;
}
.prompt-preview-note {
  margin: 12px 0;
  line-height: 1.55;
}
.analysis-sheet-actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
  margin-top: 16px;
}
.trigger-target {
  scroll-margin-top: 64px;
  outline: none;
}
.trigger-target--current {
  border: 2px solid var(--ap-primary);
  box-shadow: 0 0 0 4px rgba(37, 99, 235, 0.14);
}
.trigger-target--current:focus-visible {
  box-shadow: 0 0 0 5px rgba(37, 99, 235, 0.28);
}
.trigger-now {
  background: var(--ap-primary);
  color: #fff;
  font-weight: 650;
}
.trigger-rule-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 8px;
}
.trigger-facts {
  margin-top: 8px;
  line-height: 1.65;
}
.trigger-rule-state {
  margin-top: 8px;
  padding: 7px 9px;
  border-left: 3px solid var(--ap-warn);
  border-radius: 4px;
  background: #fff7ed;
  color: #9a3412;
  line-height: 1.55;
}
.trigger-error {
  margin-top: 8px;
  color: #b42318;
  line-height: 1.6;
}
@media (prefers-reduced-motion: reduce) {
  * { scroll-behavior: auto; }
}
</style>
