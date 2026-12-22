package mobilecore

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"aipanyi/backend/db"
	"aipanyi/backend/models"
	planpkg "aipanyi/backend/plans"
	"aipanyi/mobile/alerts"
	"gorm.io/gorm"
)

func setupPlanTradeTestDB(t *testing.T) {
	t.Helper()
	setupTradeTestDB(t)
	if err := db.Dao.AutoMigrate(&models.DailyOperationPlan{}, &models.DailyOperationPlanEvent{}, &analysisAlertBasis{}, &analysisAlertBasis{}); err != nil {
		t.Fatal(err)
	}
}

func saveTestPlan(t *testing.T, scenarios []models.OperationScenario) models.DailyOperationPlan {
	t.Helper()
	raw, _ := json.Marshal(scenarios)
	plan := models.DailyOperationPlan{PlanDate: time.Now().Format("2006-01-02"), PlanEndDate: time.Now().Format("2006-01-02"),
		StockCode: "sh600000", StockName: "测试", Summary: "测试计划", Scenarios: string(raw), Status: "pending", EnableAlert: true}
	if err := db.Dao.Create(&plan).Error; err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestClearPositionInvalidatesDependentPlanAndKeepsObservation(t *testing.T) {
	setupPlanTradeTestDB(t)
	at := baselineTrade(t)
	pos, err := readTradePosition(db.Dao, "sh600000")
	if err != nil {
		t.Fatal(err)
	}
	scenarios := []models.OperationScenario{
		{Title: "观察", ActionType: "observe", Action: "继续观察"},
		{Title: "止盈", ActionType: "reduce", Action: "反弹减仓", PositionRevision: pos.Revision},
	}
	plan := saveTestPlan(t, scenarios)
	if _, err := recordTrade(tradeAt(at.Add(time.Minute), "clear", "sell", 100, "10")); err != nil {
		t.Fatal(err)
	}
	var got models.DailyOperationPlan
	if err := db.Dao.First(&got, plan.ID).Error; err != nil {
		t.Fatal(err)
	}
	var out []models.OperationScenario
	if err := json.Unmarshal([]byte(got.Scenarios), &out); err != nil {
		t.Fatal(err)
	}
	if planpkg.ScenarioEligible(out[1], 0, 2) || out[1].InvalidationReason == "" {
		t.Fatalf("cleared dependent scenario = %+v", out[1])
	}
	if !planpkg.ScenarioEligible(out[0], 0, 2) || got.Status != "pending" {
		t.Fatalf("observation scenario/plan = %+v / %s", out[0], got.Status)
	}
	if _, err := recordTrade(tradeAt(at.Add(2*time.Minute), "reopen", "buy", 10, "10")); err != nil {
		t.Fatal(err)
	}
	if err := db.Dao.First(&got, plan.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(got.Scenarios), &out); err != nil {
		t.Fatal(err)
	}
	if planpkg.ScenarioEligible(out[1], 10, 3) {
		t.Fatal("rebuy restored the old dependent scenario")
	}
}

func TestSavePlanFiltersDependentScenarioAtFlatAndKeepsObservation(t *testing.T) {
	setupPlanTradeTestDB(t)
	at := baselineTrade(t)
	if _, err := recordTrade(tradeAt(at.Add(time.Minute), "clear", "sell", 100, "10")); err != nil {
		t.Fatal(err)
	}
	id, err := savePlanDTO(&planDTO{StockCode: "sh600000", StockName: "测试", Scenarios: []models.OperationScenario{
		{Title: "观察", ActionType: "observe", Action: "继续观察"},
		{Title: "清仓", ActionType: "clear", Action: "清仓剩余"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var row models.DailyOperationPlan
	if err := db.Dao.First(&row, id).Error; err != nil {
		t.Fatal(err)
	}
	var out []models.OperationScenario
	if err := json.Unmarshal([]byte(row.Scenarios), &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Title != "观察" || strings.Contains(row.Summary, "清仓") {
		t.Fatalf("saved scenarios = %+v", out)
	}
}

func TestPositionBoundAlertRejectsZeroHolding(t *testing.T) {
	setupPlanTradeTestDB(t)
	at := baselineTrade(t)
	if _, err := recordTrade(tradeAt(at.Add(time.Minute), "clear", "sell", 100, "10")); err != nil {
		t.Fatal(err)
	}
	err := db.Dao.Transaction(func(tx *gorm.DB) error {
		a := priceAlert{StockCode: "sh600000", StockName: "测试", Market: "A", Direction: "above", Price: 12, Mode: "strategy", Phase: "intraday", MinVolumeRatio: 1, BookSide: "buy", MinBookBias: 0.1, Enabled: false}
		return configureAlertMode(tx, &a, alertDTO{UsePosition: true}, alerts.QuoteSnapshot{})
	})
	if err == nil {
		t.Fatal("a position-bound alert was accepted at zero holding")
	}
}

func TestSellAlertWithoutHoldingBasisCannotEnable(t *testing.T) {
	setupPlanTradeTestDB(t)
	at := baselineTrade(t)
	if _, err := recordTrade(tradeAt(at.Add(time.Minute), "clear", "sell", 100, "10")); err != nil {
		t.Fatal(err)
	}
	pos, _ := readTradePosition(db.Dao, "sh600000")
	a := priceAlert{StockCode: "sh600000", StockName: "测试", Market: "A", Direction: "below", Price: 8, Note: "跌破 8 清仓", Mode: "price", Enabled: true, Revision: 1}
	err := db.Dao.Transaction(func(tx *gorm.DB) error {
		return configureAlertMode(tx, &a, alertDTO{}, alerts.QuoteSnapshot{})
	})
	if err == nil && a.Enabled {
		t.Fatalf("sell alert stayed enabled at zero holding: %+v", a)
	}
	if a.PositionRevision != nil && pos.Quantity == 0 {
		t.Fatalf("flat position was bound as a dependency: %+v", a)
	}
}

func TestPositionSafetyPromptAlwaysDistinguishesFlatFromHeld(t *testing.T) {
	flat := positionSafetyPrompt(0)
	if !strings.Contains(flat, "持仓数量为 0") || !strings.Contains(flat, "卖出、减仓、清仓") {
		t.Fatalf("flat safety prompt = %q", flat)
	}
	held := positionSafetyPrompt(100)
	if strings.Contains(held, "持仓数量为 0") || !strings.Contains(held, "未授权") {
		t.Fatalf("held safety prompt = %q", held)
	}
}

func TestLegacySellAlertWithoutHoldingBasisIsPaused(t *testing.T) {
	setupAlertTestDB(t)
	legacy := priceAlert{StockCode: "sh600000", StockName: "测试", Direction: "below", Price: 8, Note: "跌破 8 清仓", Mode: "price", Enabled: true, Revision: 1}
	if err := db.Dao.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateAlertPositionRequirements(); err != nil {
		t.Fatal(err)
	}
	var stored priceAlert
	if err := db.Dao.First(&stored, legacy.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !stored.RequiresPosition || stored.Enabled || !stored.NeedsReview {
		t.Fatalf("legacy unbound sell alert stayed active: %+v", stored)
	}
}

func TestStructuredRequiresPositionIsNotLostWhenNoteIsShort(t *testing.T) {
	setupAlertTestDB(t)
	results := writeAlerts([]alertDTO{{Code: "sh600000", Direction: "below", Price: 8, Note: "跌破 8", Mode: "strategy",
		Phase: "intraday", MinVolumeRatio: 1.2, BookSide: "sell", MinBookBias: 0.1, Enabled: true,
		RequiresPosition: true, Source: "ai"}}, func(string) alerts.QuoteSnapshot { return alerts.QuoteSnapshot{} })
	if results[0].Status == "saved" {
		t.Fatalf("structured position-dependent alert saved at flat position: %+v", results)
	}
}
