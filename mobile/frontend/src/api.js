const TOKEN = (typeof window !== 'undefined' && window.__AIPANYI_TOKEN__) || ''

export class ApiError extends Error {
  constructor(message, status) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

/**
 * 调用 Go 核心的 /api/call。
 * 与桌面端 webserver 的协议一致：{method, args} -> {data} / {error}。
 */
export async function call(method, ...args) {
  if (!TOKEN || TOKEN === '__AIPANYI_TOKEN_VALUE__') {
    throw new ApiError('页面 token 未注入，请通过 Android App 或本地 Web 服务打开', 401)
  }
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), 180000)
  let resp
  try {
    resp = await fetch('/api/call', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Aipanyi-Token': TOKEN
      },
      body: JSON.stringify({ method, args }),
      signal: controller.signal
    })
  } catch (e) {
    if (e && e.name === 'AbortError') throw new ApiError('请求超时，请检查网络或 AI 服务', 0)
    throw new ApiError('无法连接本地服务：' + (e?.message || e), 0)
  } finally {
    clearTimeout(timer)
  }

  const text = await resp.text()
  let payload
  try {
    payload = text ? JSON.parse(text) : {}
  } catch {
    throw new ApiError(text || `HTTP ${resp.status}`, resp.status)
  }
  if (resp.status === 401 || resp.status === 403) {
    throw new ApiError('本地服务鉴权失败，请重启 App', resp.status)
  }
  if (!resp.ok) {
    throw new ApiError(payload.error || `HTTP ${resp.status}`, resp.status)
  }
  if (payload.error) {
    throw new ApiError(payload.error, resp.status)
  }
  return payload.data
}

export const api = {
  // 自选
  getWatchlist: () => call('GetWatchlist'),
  searchStocks: (keyword) => call('SearchStocks', keyword),
  addStock: (code) => call('AddStock', code),
  removeStock: (code) => call('RemoveStock', code),
  setPosition: (code, costPrice, volume) => call('SetPosition', code, Number(costPrice) || 0, Number(volume) || 0),
  getStockDetail: (code) => call('GetStockDetail', code),

  // 成交账本与本地策略
  stageTradeDraft: (draft) => call('StageTradeDraft', draft),
  getTradeDraft: (code) => call('GetTradeDraft', code),
  acknowledgeTradeDraft: (code, id) => call('AcknowledgeTradeDraft', code, id),
  getTradePosition: (code) => call('GetTradePosition', code),
  previewTradeBaseline: (input) => call('PreviewTradeBaseline', input),
  setTradeBaseline: (input) => call('SetTradeBaseline', input),
  previewTrade: (input) => call('PreviewTrade', input),
  recordTrade: (input) => call('RecordTrade', input),
  previewTradeCorrection: (input) => call('PreviewTradeCorrection', input),
  correctTrade: (input) => call('CorrectTrade', input),
  listTrades: (code, beforeId, limit) => call('ListTrades', code, beforeId, limit),
  getTradeStrategy: (code) => call('GetTradeStrategy', code),
  refreshTradeStrategy: (code) => call('RefreshTradeStrategy', code),

  // AI 分析
  startAnalysis: (code, withPosition = false, positionCodes = [], promptId = 0, question = '') =>
    call(
      'StartAnalysis',
      code,
      !!withPosition,
      Array.isArray(positionCodes) ? positionCodes : [],
      Number(promptId) || 0,
      String(question || '')
    ),
  cancelAnalysis: () => call('CancelAnalysis'),
  getAnalysisStatus: () => call('GetAnalysisStatus'),
  getAnalysis: (code) => call('GetAnalysis', code),
  extractAlerts: (code) => call('ExtractAlerts', code),
  extractPlan: (code) => call('ExtractPlan', code),
  savePlan: (plan) => call('SavePlan', plan),
  listPlans: (code) => call('ListPlans', code),
  updatePlanStatus: (id, status) => call('UpdatePlanStatus', Number(id), status),

  // AI 配置
  listAIConfigs: () => call('ListAIConfigs'),
  saveAIConfig: (cfg) => call('SaveAIConfig', cfg),
  deleteAIConfig: (id) => call('DeleteAIConfig', Number(id)),
  testAIConfig: (cfg) => call('TestAIConfig', cfg),
  fetchAiModels: (baseUrl, apiKey, extraHeaders = '') =>
    call('FetchAiModels', baseUrl, apiKey, extraHeaders),
  fetchAiModelInfo: (baseUrl, apiKey, modelName, extraHeaders = '') =>
    call('FetchAiModelInfo', baseUrl, apiKey, modelName, extraHeaders),

  // 提示词
  listPrompts: () => call('ListPrompts'),
  listAnalysisPrompts: () => call('ListAnalysisPrompts'),
  savePrompt: (p) => call('SavePrompt', p),
  deletePrompt: (id) => call('DeletePrompt', Number(id)),

  // 提醒
  listAlerts: (code = '') => call('ListAlerts', code),
  saveAlert: (alert) => call('SaveAlert', alert),
  saveAlertSuggestions: (items) => call('SaveAlertSuggestions', items),
  deleteAlert: (id) => call('DeleteAlert', Number(id)),
  setAlertEnabled: (id, enabled) => call('SetAlertEnabled', Number(id), !!enabled),
  getAlertContext: (code, id) => call('GetAlertContext', code, Number(id)),
  getPlanEventContext: (code, id) => call('GetPlanEventContext', code, Number(id)),
  listAlertEvents: (limit = 100) => call('ListAlertEvents', Number(limit)),

  // 设置
  getSettings: () => call('GetMobileSettings'),
  saveSettings: (s) => call('SaveMobileSettings', s),
  setTradeFeeRules: (rules) => call('SetTradeFeeRules', rules),
  getVersionInfo: () => call('GetVersionInfo'),
  getMonitorStatus: () => call('GetMonitorStatus'),
  getDataSummary: () => call('GetDataSummary'),
  sendTestNotification: () => call('SendTestNotification')
}

export async function submitTradeDraft(draft) {
  await api.stageTradeDraft(draft)
  const submit = {
    baseline: api.setTradeBaseline,
    fill: api.recordTrade,
    correction: api.correctTrade
  }[draft.kind]
  let result
  try {
    result = await submit(draft.input)
  } catch (error) {
    if (!error.status || error.status >= 500) throw error
    await api.acknowledgeTradeDraft(draft.input.code, draft.input.requestId).catch(() => {})
    throw error
  }
  await api.acknowledgeTradeDraft(draft.input.code, draft.input.requestId).catch(() => {})
  return result
}
