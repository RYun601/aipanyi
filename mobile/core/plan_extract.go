package mobilecore

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"aipanyi/backend/data"
	"aipanyi/backend/db"
	"aipanyi/backend/logger"
	"aipanyi/backend/marketcal"
	"aipanyi/backend/models"
	planpkg "aipanyi/backend/plans"
)

const planExtractSystemPrompt = `你是一个交易计划结构化助手。把一段股票分析整理成可执行的交易计划，只输出 JSON，不要输出 Markdown、解释或代码块。`

// planDTO 是移动端与前端之间传递的交易计划；Scenarios/Discipline 用结构化字段，
// 数据库里仍存 JSON 字符串（复用桌面 DailyOperationPlan）。
type planDTO struct {
	ID                 uint                         `json:"id"`
	StockCode          string                       `json:"stockCode"`
	StockName          string                       `json:"stockName"`
	PlanDate           string                       `json:"planDate"`
	PlanEndDate        string                       `json:"planEndDate"`
	Status             string                       `json:"status"`
	InvalidationReason string                       `json:"invalidationReason,omitempty"`
	AnalysisChatID     string                       `json:"analysisChatId,omitempty"`
	Summary            string                       `json:"summary"`
	OverallJudgment    string                       `json:"overallJudgment"`
	RiskWarning        string                       `json:"riskWarning"`
	EnableAlert        bool                         `json:"enableAlert"`
	Scenarios          []models.OperationScenario   `json:"scenarios"`
	Discipline         []models.OperationDiscipline `json:"discipline"`
}

type planExtractResult struct {
	Summary         string                       `json:"summary"`
	OverallJudgment string                       `json:"overallJudgment"`
	RiskWarning     string                       `json:"riskWarning"`
	Scenarios       []models.OperationScenario   `json:"scenarios"`
	Discipline      []models.OperationDiscipline `json:"discipline"`
}

// extractPlanWithConfig 把一次分析整理成「待用户确认」的计划，不落库。
func extractPlanWithConfig(code, name, analysis string, price float64, cfg data.AIConfig) (*planDTO, error) {
	if strings.TrimSpace(analysis) == "" {
		return nil, errors.New("分析内容为空")
	}
	if len([]rune(analysis)) > 12000 {
		analysis = string([]rune(analysis)[:12000])
	}
	if strings.TrimSpace(name) == "" {
		name = stockDisplayName(code)
	}
	userPrompt := "股票：" + name + "（" + code + "）\n" +
		"当前价：" + fmtPriceOrUnknown(price) + "\n" +
		"分析内容：\n<analysis>\n" + analysis + "\n</analysis>\n\n" +
		`请输出 JSON：{"summary":"一句话总结","overallJudgment":"总体判断","riskWarning":"风险提示",` +
		`"scenarios":[{"title":"情景标题","condition":"触发条件","actionType":"buy|reduce|clear|observe|stop_loss","action":"动作描述","position":"仓位","triggerPriceMin":0,"triggerPriceMax":0,"stopLossPriceNum":0,"target1Min":0,"target1Max":0,"target2Min":0,"target2Max":0}],` +
		`"discipline":[{"principle":"原则","detail":"说明"}]}` + "\n" +
		"规则：\n" +
		"1. 只提取分析中明确给出的价格；没有明确价格就填 0，不要自己推测。\n" +
		"2. 止损价只填在动作类型为 stop_loss，或以止损/清仓为目的的情景；其他情景没有自己独立的止损价就填 0，不要把同一个止损价复制到每个情景。买入/减仓区间填 triggerPriceMin/Max；目标价填 target1/2。\n" +
		"3. 至少 1 个、最多 5 个情景；每个情景必须有明确动作；没有可执行价位时 scenarios 输出空数组。\n" +
		"4. 不要编造分析里没有出现的股票、仓位或价位。"

	content, err := chatOnce(cfg, planExtractSystemPrompt, userPrompt, 0)
	if err != nil {
		return nil, err
	}
	result, err := parsePlanExtraction(content)
	if err != nil {
		return nil, err
	}
	scenarios := sanitizePlanScenarios(result.Scenarios)
	if len(scenarios) == 0 {
		return nil, errors.New("分析中没有可执行的价格计划")
	}
	planDate, planEnd := planDateWindow(code, time.Now())
	return &planDTO{
		StockCode:       normalizeCode(code),
		StockName:       name,
		PlanDate:        planDate,
		PlanEndDate:     planEnd,
		Status:          "pending",
		Summary:         strings.TrimSpace(result.Summary),
		OverallJudgment: strings.TrimSpace(result.OverallJudgment),
		RiskWarning:     strings.TrimSpace(result.RiskWarning),
		EnableAlert:     true,
		Scenarios:       scenarios,
		Discipline:      result.Discipline,
	}, nil
}

func sanitizePlanScenarios(in []models.OperationScenario) []models.OperationScenario {
	out := make([]models.OperationScenario, 0, len(in))
	for _, sc := range in {
		if len(out) >= 5 {
			break
		}
		sc.TriggerPriceMin = nonNegative(sc.TriggerPriceMin)
		sc.TriggerPriceMax = nonNegative(sc.TriggerPriceMax)
		sc.StopLossPriceNum = nonNegative(sc.StopLossPriceNum)
		sc.Target1Min = nonNegative(sc.Target1Min)
		sc.Target1Max = nonNegative(sc.Target1Max)
		sc.Target2Min = nonNegative(sc.Target2Min)
		sc.Target2Max = nonNegative(sc.Target2Max)
		clearNonProtectiveStopLoss(&sc)
		if strings.TrimSpace(sc.Title) == "" && strings.TrimSpace(sc.Action) == "" {
			continue
		}
		out = append(out, sc)
	}
	return out
}

// clearNonProtectiveStopLoss 去掉观察/买入类情景上复用的止损价。
// 这些情景若保留一个复用的止损价，价格跌破时会以“止损”名义推送一条并不存在的保护指令。
func clearNonProtectiveStopLoss(sc *models.OperationScenario) {
	switch strings.ToLower(strings.TrimSpace(sc.ActionType)) {
	case "observe", "hold", "wait", "buy", "add", "add_position":
		sc.StopLossPriceNum = 0
	}
}

// parsePlanExtraction 解析模型返回的计划 JSON，单独拆出便于单测。
func parsePlanExtraction(content string) (*planExtractResult, error) {
	var result planExtractResult
	if err := json.Unmarshal([]byte(extractJSONObject(content)), &result); err != nil {
		return nil, fmt.Errorf("解析计划失败: %w", err)
	}
	return &result, nil
}

func nonNegative(v float64) float64 {
	if v > 0 {
		return v
	}
	return 0
}

// planDateWindow 让计划覆盖下一个交易时段：周末/收盘后创建的计划落到下一个交易日，
// 结束日期顺延 5 天，覆盖连续假期后的第一个交易日。
func planDateWindow(code string, now time.Time) (string, string) {
	day := now
	if start, _, ok := marketcal.NextTradingSession(marketOf(code), now); ok && start.After(now) {
		day = start
	}
	return day.In(time.Local).Format("2006-01-02"), day.In(time.Local).AddDate(0, 0, 5).Format("2006-01-02")
}

// savePlanDTO 把用户确认过的计划写入数据库。
func savePlanDTO(dto *planDTO) (uint, error) {
	if dto == nil {
		return 0, errors.New("计划为空")
	}
	code := normalizeCode(dto.StockCode)
	if code == "" {
		return 0, errors.New("股票代码为空")
	}
	follow := data.NewStockDataApi().GetFollowedStockByStockCode(code)
	if follow.StockCode == "" {
		return 0, errors.New("请先关注该股票")
	}
	scenarios := sanitizePlanScenarios(dto.Scenarios)
	if len(scenarios) == 0 {
		return 0, errors.New("计划还没有可执行的情景")
	}
	filtered, _, err := filterPlanScenariosForCurrentPosition(code, dto.AnalysisChatID, scenarios)
	if err != nil {
		return 0, err
	}
	if len(filtered) == 0 {
		return 0, errors.New("当前没有持仓，计划中的卖出类情景不适用；可以重新提取观察或重新买入计划")
	}
	scenarios = filtered
	planDate := strings.TrimSpace(dto.PlanDate)
	planEnd := strings.TrimSpace(dto.PlanEndDate)
	if planDate == "" {
		planDate, planEnd = planDateWindow(code, time.Now())
	}
	scenariosJSON, err := json.Marshal(scenarios)
	if err != nil {
		return 0, err
	}
	disciplineJSON, err := json.Marshal(dto.Discipline)
	if err != nil {
		return 0, err
	}
	plan := models.DailyOperationPlan{
		PlanDate:        planDate,
		PlanEndDate:     planEnd,
		StockCode:       code,
		StockName:       firstNonEmptyText(dto.StockName, follow.Name),
		OverallJudgment: dto.OverallJudgment,
		Scenarios:       string(scenariosJSON),
		Discipline:      string(disciplineJSON),
		Summary:         dto.Summary,
		RiskWarning:     dto.RiskWarning,
		Status:          "pending",
		AnalysisChatID:  strings.TrimSpace(dto.AnalysisChatID),
		EnableAlert:     true,
		NotifyChannels:  `["app"]`,
	}
	if err := db.Dao.Create(&plan).Error; err != nil {
		return 0, err
	}
	// 计划会改变监控市场（没有启用提醒时也要按计划开窗），保存后立刻重算调度。
	scheduleMonitorRefresh()
	logger.SugaredLogger.Infof("mobile plan saved: id=%d code=%s date=%s scenarios=%d", plan.ID, code, planDate, len(scenarios))
	return plan.ID, nil
}

func listPlanDTOs(code string, limit int) ([]planDTO, error) {
	if expired, err := planpkg.ExpireOverduePlans(db.Dao, time.Now()); err != nil {
		logger.SugaredLogger.Warnf("mobile: expire overdue plans failed: %v", err)
	} else if expired > 0 {
		logger.SugaredLogger.Infof("mobile: expired overdue plans count=%d", expired)
	}
	rows, err := planpkg.RecentAllPlans(db.Dao, normalizeCode(code), limit)
	if err != nil {
		return nil, err
	}
	out := make([]planDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, planFromModel(row))
	}
	return out, nil
}

func planFromModel(row models.DailyOperationPlan) planDTO {
	var scenarios []models.OperationScenario
	if raw := strings.TrimSpace(row.Scenarios); raw != "" {
		_ = json.Unmarshal([]byte(raw), &scenarios)
	}
	var discipline []models.OperationDiscipline
	if raw := strings.TrimSpace(row.Discipline); raw != "" {
		_ = json.Unmarshal([]byte(raw), &discipline)
	}
	return planDTO{
		ID:                 row.ID,
		StockCode:          row.StockCode,
		StockName:          row.StockName,
		PlanDate:           row.PlanDate,
		PlanEndDate:        row.PlanEndDate,
		Status:             row.Status,
		InvalidationReason: row.InvalidationReason,
		AnalysisChatID:     row.AnalysisChatID,
		Summary:            row.Summary,
		OverallJudgment:    row.OverallJudgment,
		RiskWarning:        row.RiskWarning,
		EnableAlert:        row.EnableAlert,
		Scenarios:          scenarios,
		Discipline:         discipline,
	}
}

// ExtractPlan 手动从最近一次分析里提取计划（不落库，等前端确认）。
func (a *mobileApp) ExtractPlan(code string) (*planDTO, error) {
	norm := normalizeCode(code)
	if norm == "" {
		return nil, errors.New("股票代码为空")
	}
	analysis := getAnalysis(norm)
	if analysis == nil || strings.TrimSpace(analysis.Content) == "" {
		return nil, errors.New("还没有 AI 分析结果，请先分析该股票")
	}
	settings := loadMobileSettings()
	aiID := effectiveAIConfigID(settings)
	cfg, ok := findAIConfig(aiID)
	if !ok {
		return nil, errors.New("AI 配置不存在")
	}
	plan, err := extractPlanWithConfig(norm, analysis.Name, analysis.Content, mustPrice(norm), cfg)
	if err != nil || plan == nil {
		return plan, err
	}
	plan.AnalysisChatID = analysis.ChatID
	return filterPlanDTOForPosition(plan)
}

func filterPlanDTOForPosition(plan *planDTO) (*planDTO, error) {
	if plan == nil {
		return nil, errors.New("计划为空")
	}
	scenarios, _, err := filterPlanScenariosForCurrentPosition(plan.StockCode, plan.AnalysisChatID, plan.Scenarios)
	if err != nil {
		return nil, err
	}
	if len(scenarios) == 0 {
		return nil, errors.New("当前没有持仓，分析中的卖出类情景不适用；没有可保存的观察或重新买入情景")
	}
	plan.Scenarios = scenarios
	return plan, nil
}

// SavePlan 保存用户确认过的计划。
func (a *mobileApp) SavePlan(plan planDTO) (uint, error) {
	return savePlanDTO(&plan)
}

// ListPlans 返回该股票未结束的计划。
func (a *mobileApp) ListPlans(code string) ([]planDTO, error) {
	return listPlanDTOs(code, 5)
}

// UpdatePlanStatus 标记计划状态（completed/expired）。
func (a *mobileApp) UpdatePlanStatus(id uint, status string) error {
	status = strings.TrimSpace(status)
	switch status {
	case "completed", "expired", "executing", "pending":
	default:
		return errors.New("不支持的计划状态")
	}
	var existing models.DailyOperationPlan
	if err := db.Dao.First(&existing, id).Error; err != nil {
		return errors.New("计划不存在")
	}
	if (existing.Status == "invalidated" || existing.Status == "expired" || existing.Status == "completed") &&
		(status == "pending" || status == "executing") {
		return errors.New("已失效的计划不能直接恢复，请按当前持仓重新制定")
	}
	result := db.Dao.Model(&models.DailyOperationPlan{}).Where("id = ?", id).Update("status", status)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("计划不存在")
	}
	// 计划作废/完成后，监控市场与下一次窗口可能变化。
	scheduleMonitorRefresh()
	return nil
}

// extractJSONObject 从模型输出中截取 JSON 对象，容忍 ```json 代码块和前后解释。
func extractJSONObject(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}
