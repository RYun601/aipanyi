package data

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"aipanyi/backend/analysismemory"
	"aipanyi/backend/db"
	"aipanyi/backend/logger"
	"aipanyi/backend/models"
	planpkg "aipanyi/backend/plans"
)

// buildAnalysisMemoryBlock 为桌面端 AI 分析汇总该股票上一次分析、之后的成交、
// 当前有效的每日操作计划和行情。移动端有对应实现（mobile/core/analysis_memory.go）。
func buildAnalysisMemoryBlock(stockCode string, now time.Time) string {
	code := strings.TrimSpace(stockCode)
	if code == "" {
		return ""
	}

	var last models.AIResponseResult
	hasLast := db.Dao.Where("stock_code = ? AND is_del = 0", code).
		Order("id desc").First(&last).Error == nil &&
		last.ID > 0 && strings.TrimSpace(last.Content) != ""

	var records []TradingRecord
	query := db.Dao.Where("stock_code = ?", code)
	if hasLast {
		query = query.Where("trading_time > ?", last.CreatedAt)
	}
	if err := query.Order("trading_time desc").Limit(20).Find(&records).Error; err != nil {
		logger.SugaredLogger.Warnf("desktop analysis memory: list trading records failed: %v", err)
	}
	trades := make([]analysismemory.Trade, 0, len(records))
	for i := len(records) - 1; i >= 0; i-- {
		record := records[i]
		trades = append(trades, analysismemory.Trade{
			At:       record.TradingTime,
			Side:     orDefaultText(record.Direction, "成交"),
			Price:    record.Price,
			Quantity: record.Volume,
		})
	}

	follow := NewStockDataApi().GetFollowedStockByStockCode(code)
	if expired, err := planpkg.ExpireOverduePlans(db.Dao, now); err != nil {
		logger.SugaredLogger.Warnf("desktop analysis memory: expire overdue plans failed: %v", err)
	} else if expired > 0 {
		logger.SugaredLogger.Infof("desktop analysis memory: expired overdue plans count=%d", expired)
	}
	plans, err := planpkg.RecentAllPlans(db.Dao, code, 5)
	if err != nil {
		logger.SugaredLogger.Warnf("desktop analysis memory: list plans failed: %v", err)
	}
	memoryPlans := make([]analysismemory.Plan, 0, len(plans))
	for _, plan := range plans {
		var scenarios []models.OperationScenario
		if raw := strings.TrimSpace(plan.Scenarios); raw != "" {
			_ = json.Unmarshal([]byte(raw), &scenarios)
		}
		memoryScenarios := make([]analysismemory.Scenario, 0, len(scenarios))
		allScenarios := make([]analysismemory.Scenario, 0, len(scenarios))
		for _, sc := range scenarios {
			entry := analysismemory.Scenario{
				Title:              sc.Title,
				Condition:          sc.Condition,
				ActionType:         sc.ActionType,
				Action:             sc.Action,
				Position:           sc.Position,
				TriggerPriceMin:    sc.TriggerPriceMin,
				TriggerPriceMax:    sc.TriggerPriceMax,
				StopLossPriceNum:   sc.StopLossPriceNum,
				Target1Min:         sc.Target1Min,
				Target1Max:         sc.Target1Max,
				Target2Min:         sc.Target2Min,
				Target2Max:         sc.Target2Max,
				RequiresPosition:   planpkg.ScenarioRequiresPosition(sc),
				InvalidationReason: sc.InvalidationReason,
			}
			allScenarios = append(allScenarios, entry)
			if (plan.Status == "pending" || plan.Status == "executing") &&
				!planpkg.ScenarioEligible(sc, follow.Volume, planpkg.DesktopPositionRevision) {
				continue
			}
			memoryScenarios = append(memoryScenarios, entry)
		}
		status, reason := plan.Status, plan.InvalidationReason
		if (status == "pending" || status == "executing") && len(memoryScenarios) == 0 {
			status, reason = "invalidated", "当前持仓不满足计划条件，已失效"
			memoryScenarios = allScenarios
			for i := range memoryScenarios {
				if memoryScenarios[i].InvalidationReason == "" {
					memoryScenarios[i].InvalidationReason = reason
				}
			}
		}
		memoryPlans = append(memoryPlans, analysismemory.Plan{
			ID:                 plan.ID,
			PlanDate:           plan.PlanDate,
			PlanEnd:            plan.PlanEndDate,
			Status:             status,
			InvalidationReason: reason,
			Summary:            firstNonEmpty(plan.Summary, plan.OverallJudgment),
			Scenarios:          memoryScenarios,
		})
	}

	bars := analysisKLineBars(code)

	// 旧分析正文可能包含当时带入、但本次未授权的持仓；仅在本机历史中展示，
	// 不再自动注入模型请求。
	var lastAnalysis *analysismemory.Analysis

	since := now.AddDate(0, -1, 0)
	if hasLast {
		since = last.CreatedAt
	}
	events, err := planpkg.EventsSince(db.Dao, code, since, 20)
	if err != nil {
		logger.SugaredLogger.Warnf("desktop analysis memory: list plan events failed: %v", err)
	}
	memoryEvents := make([]analysismemory.PlanEvent, 0, len(events))
	for _, ev := range events {
		memoryEvents = append(memoryEvents, analysismemory.PlanEvent{
			PlanID:        ev.PlanID,
			ScenarioTitle: ev.ScenarioTitle,
			Type:          ev.AlertType,
			At:            ev.TriggeredAt,
			Price:         ev.Price,
		})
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

	return analysismemory.Build(analysismemory.Input{
		StockCode:     code,
		StockName:     follow.Name,
		Now:           now,
		Last:          lastAnalysis,
		Trades:        trades,
		Plans:         memoryPlans,
		Events:        memoryEvents,
		Cost:          follow.CostPrice,
		Quantity:      follow.Volume,
		PositionKnown: true,
		LatestClose:   kLineClose(bars),
		Klines:        klines,
	})
}

// analysisKLineBars 拉取最近 60 根日 K；调用方只做只读展示，失败时返回 nil。
func analysisKLineBars(code string) []KLineData {
	api := NewStockDataApi()
	var rows *[]KLineData
	if strings.HasPrefix(code, "hk") || strings.HasPrefix(code, "gb_") || strings.HasPrefix(code, "us") {
		rows = api.GetHK_KLineData(code, "day", 60)
	} else {
		rows = api.GetKLineData(code, "240", 60)
	}
	if rows == nil {
		return nil
	}
	return *rows
}

func kLineClose(bars []KLineData) float64 {
	for i := len(bars) - 1; i >= 0; i-- {
		if price, err := strconv.ParseFloat(strings.TrimSpace(bars[i].Close), 64); err == nil && price > 0 {
			return price
		}
	}
	return 0
}

func orDefaultText(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
