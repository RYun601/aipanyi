package mobilecore

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"aipanyi/backend/analysismemory"
	"aipanyi/backend/data"
	"aipanyi/backend/db"
	"aipanyi/backend/logger"
	"aipanyi/backend/models"
	planpkg "aipanyi/backend/plans"
)

// buildAnalysisMemoryBlock 汇总该股票上一次分析、之后的成交、提醒和行情，
// 供 runAnalysis 在调用模型前注入。bars 是已拉取的日 K，避免重复请求。
func buildAnalysisMemoryBlock(code string, now time.Time, bars []data.KLineData) string {
	norm := normalizeCode(code)
	if norm == "" {
		return ""
	}

	var last models.AIResponseResult
	hasLast := db.Dao.Where("stock_code = ? AND is_del = 0", norm).
		Order("id desc").First(&last).Error == nil &&
		last.ID > 0 && strings.TrimSpace(last.Content) != ""

	var entries []tradeEntry
	query := db.Dao.Where("code = ?", norm).Where("kind IN ?", []string{"fill", "baseline"})
	if hasLast {
		query = query.Where("created_at > ?", last.CreatedAt)
	}
	if err := query.Order("id desc").Limit(20).Find(&entries).Error; err != nil {
		logger.SugaredLogger.Warnf("mobile analysis memory: list trades failed: %v", err)
	}
	trades := make([]analysismemory.Trade, 0, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		at := entry.At
		if at.IsZero() {
			at = entry.CreatedAt
		}
		side := "期初"
		switch entry.Side {
		case "buy":
			side = "买入"
		case "sell":
			side = "卖出"
		}
		trades = append(trades, analysismemory.Trade{
			At:       at,
			Side:     side,
			Price:    float64(entry.Price) / float64(tradeScale),
			Quantity: entry.Quantity,
		})
	}

	var alertRows []priceAlert
	if err := db.Dao.Where("stock_code = ?", norm).Order("id desc").Limit(8).Find(&alertRows).Error; err != nil {
		logger.SugaredLogger.Warnf("mobile analysis memory: list alerts failed: %v", err)
	}
	alerts := make([]analysismemory.Alert, 0, len(alertRows))
	for _, row := range alertRows {
		alerts = append(alerts, analysismemory.Alert{
			ID:              row.ID,
			Mode:            row.Mode,
			Direction:       row.Direction,
			Price:           row.Price,
			Phase:           row.Phase,
			Enabled:         row.Enabled,
			NeedsReview:     row.NeedsReview,
			TriggerCount:    row.TriggerCount,
			LastTriggeredAt: row.LastTriggeredAt,
			Note:            row.Note,
		})
	}

	follow := data.NewStockDataApi().GetFollowedStockByStockCode(norm)
	positionNote := ""
	for _, trade := range trades {
		if trade.Side == "卖出" {
			positionNote = "卖出后成本按剩余持仓重算"
			break
		}
	}

	var klines []analysismemory.Kline
	if hasLast {
		lastDay := last.CreatedAt.In(time.Local).Format("2006-01-02")
		for _, bar := range bars {
			if bar.Day < lastDay {
				continue
			}
			klines = append(klines, analysismemory.Kline{
				Date:  bar.Day,
				Close: bar.Close,
				High:  bar.High,
				Low:   bar.Low,
			})
		}
	}

	var lastAnalysis *analysismemory.Analysis
	if hasLast {
		lastAnalysis = &analysismemory.Analysis{
			At:       last.CreatedAt,
			Model:    last.ModelName,
			Question: last.Question,
			Content:  last.Content,
		}
	}

	planRows, err := planpkg.RecentPlans(db.Dao, norm, 3)
	if err != nil {
		logger.SugaredLogger.Warnf("mobile analysis memory: list plans failed: %v", err)
	}
	memoryPlans := make([]analysismemory.Plan, 0, len(planRows))
	for _, row := range planRows {
		var scenarios []models.OperationScenario
		if raw := strings.TrimSpace(row.Scenarios); raw != "" {
			_ = json.Unmarshal([]byte(raw), &scenarios)
		}
		memoryScenarios := make([]analysismemory.Scenario, 0, len(scenarios))
		for _, sc := range scenarios {
			memoryScenarios = append(memoryScenarios, analysismemory.Scenario{
				Title:            sc.Title,
				Condition:        sc.Condition,
				ActionType:       sc.ActionType,
				Action:           sc.Action,
				Position:         sc.Position,
				TriggerPriceMin:  sc.TriggerPriceMin,
				TriggerPriceMax:  sc.TriggerPriceMax,
				StopLossPriceNum: sc.StopLossPriceNum,
				Target1Min:       sc.Target1Min,
				Target1Max:       sc.Target1Max,
				Target2Min:       sc.Target2Min,
				Target2Max:       sc.Target2Max,
			})
		}
		memoryPlans = append(memoryPlans, analysismemory.Plan{
			ID:        row.ID,
			PlanDate:  row.PlanDate,
			PlanEnd:   row.PlanEndDate,
			Status:    row.Status,
			Summary:   firstNonEmptyText(row.Summary, row.OverallJudgment),
			Scenarios: memoryScenarios,
		})
	}

	since := now.AddDate(0, -1, 0)
	if hasLast {
		since = last.CreatedAt
	}
	eventRows, err := planpkg.EventsSince(db.Dao, norm, since, 20)
	if err != nil {
		logger.SugaredLogger.Warnf("mobile analysis memory: list plan events failed: %v", err)
	}
	memoryEvents := make([]analysismemory.PlanEvent, 0, len(eventRows))
	for _, ev := range eventRows {
		memoryEvents = append(memoryEvents, analysismemory.PlanEvent{
			PlanID:        ev.PlanID,
			ScenarioTitle: ev.ScenarioTitle,
			Type:          ev.AlertType,
			At:            ev.TriggeredAt,
			Price:         ev.Price,
		})
	}

	return analysismemory.Build(analysismemory.Input{
		StockCode:    norm,
		StockName:    follow.Name,
		Now:          now,
		Last:         lastAnalysis,
		Trades:       trades,
		Alerts:       alerts,
		Plans:        memoryPlans,
		Events:       memoryEvents,
		Cost:         follow.CostPrice,
		Quantity:     follow.Volume,
		PositionNote: positionNote,
		LatestClose:  latestKLineClose(bars),
		Klines:       klines,
	})
}

func latestKLineClose(bars []data.KLineData) float64 {
	for i := len(bars) - 1; i >= 0; i-- {
		if price, err := strconv.ParseFloat(strings.TrimSpace(bars[i].Close), 64); err == nil && price > 0 {
			return price
		}
	}
	return 0
}

func firstNonEmptyText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
