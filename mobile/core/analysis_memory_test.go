package mobilecore

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aipanyi/backend/data"
	"aipanyi/backend/db"
	"aipanyi/backend/models"
)

func TestBuildAnalysisMemoryBlockFromLocalState(t *testing.T) {
	db.InitWithOptions(filepath.Join(t.TempDir(), "analysis-memory.db"), db.MobileOptions())
	conn, err := db.Dao.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Dao.AutoMigrate(
		&models.AIResponseResult{},
		&priceAlert{},
		&data.FollowedStock{},
		&tradeEntry{},
		&models.DailyOperationPlan{},
		&models.DailyOperationPlanEvent{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	lastAt := time.Date(2026, 11, 27, 10, 47, 0, 0, time.Local)
	tradeAt := time.Date(2026, 11, 27, 11, 50, 0, 0, time.Local)
	if err := db.Dao.Create(&models.AIResponseResult{
		CreatedAt: lastAt,
		ChatId:    "chat-1",
		ModelName: "deepseek-flash",
		StockCode: "sh601127",
		StockName: "赛力斯",
		Question:  "连续下跌，是不是该清仓了",
		Content:   "结论：不建议情绪化清仓；跌破 38.68 清仓剩余。",
	}).Error; err != nil {
		t.Fatalf("create analysis: %v", err)
	}
	if err := db.Dao.Create(&tradeEntry{
		CreatedAt: tradeAt,
		Code:      "sh601127",
		RequestID: "req-memory-1",
		Kind:      "fill",
		At:        tradeAt,
		Side:      "sell",
		Quantity:  200,
		Price:     425000,
	}).Error; err != nil {
		t.Fatalf("create trade: %v", err)
	}
	if err := db.Dao.Create(&data.FollowedStock{
		StockCode: "sh601127",
		Name:      "赛力斯",
		CostPrice: 185.21,
		Volume:    500,
	}).Error; err != nil {
		t.Fatalf("create followed stock: %v", err)
	}
	if err := db.Dao.Create(&priceAlert{
		StockCode:   "sh601127",
		StockName:   "赛力斯",
		Direction:   "below",
		Price:       38.68,
		Mode:        "strategy",
		Phase:       "intraday",
		Enabled:     false,
		NeedsReview: true,
		Note:        "跌破 38.68 清仓",
	}).Error; err != nil {
		t.Fatalf("create alert: %v", err)
	}

	scenariosJSON, _ := json.Marshal([]models.OperationScenario{
		{Title: "破位", Condition: "跌破 38.68", Action: "清仓剩余", StopLossPriceNum: 38.68},
	})
	plan := models.DailyOperationPlan{
		PlanDate:    "2026-11-27",
		StockCode:   "sh601127",
		StockName:   "赛力斯",
		Status:      "pending",
		EnableAlert: true,
		Scenarios:   string(scenariosJSON),
	}
	if err := db.Dao.Create(&plan).Error; err != nil {
		t.Fatalf("create plan: %v", err)
	}
	eventAt := time.Date(2026, 11, 27, 10, 58, 0, 0, time.Local)
	if err := db.Dao.Create(&models.DailyOperationPlanEvent{
		PlanID:        plan.ID,
		ScenarioIndex: 0,
		AlertType:     "stop_loss",
		EventDay:      "2026-11-27",
		StockCode:     "sh601127",
		ScenarioTitle: "破位",
		Price:         38.6,
		TriggeredAt:   eventAt,
	}).Error; err != nil {
		t.Fatalf("create plan event: %v", err)
	}

	bars := []data.KLineData{
		{Day: "2026-11-26", Close: "39.00", High: "40.10", Low: "38.80"},
		{Day: "2026-11-27", Close: "41.14", High: "41.26", Low: "38.86"},
	}
	block := buildAnalysisMemoryBlock("sh601127", time.Now(), bars)
	if block == "" {
		t.Fatal("expected memory block, got empty")
	}
	for _, want := range []string{
		"上一次分析：无（本次是第一次分析该股票）",
		"上一次分析之后的成交：",
		"2026-11-27 11:50 卖出 200 股 @ 42.50",
		"当前持仓：500 股；成本价 185.21",
		"跌破 38.68",
		"待复核（已停用）",
		"历史交易计划（已失效，仅作历史记录，禁止作为当前可执行方案）",
		"状态：invalidated",
		"已失效：当前持仓不满足计划条件，已失效",
		"止损价 38.68 未跌破（最近收盘 41.14）",
		"触发记录：2026-11-27 10:58 止损触发 @38.60",
		"触发后已有成交：2026-11-27 11:50 卖出 200 股 @42.50",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("block missing %q:\n%s", want, block)
		}
	}
}
