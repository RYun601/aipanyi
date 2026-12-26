package plans

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"aipanyi/backend/db"
	"aipanyi/backend/models"
)

func setupPlanTestDB(t *testing.T) {
	t.Helper()
	db.InitWithOptions(filepath.Join(t.TempDir(), "plans.db"), db.MobileOptions())
	conn, err := db.Dao.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Dao.AutoMigrate(&models.DailyOperationPlan{}, &models.DailyOperationPlanEvent{}); err != nil {
		t.Fatal(err)
	}
}

func TestMatchesUsesQuantitativeLevels(t *testing.T) {
	sc := models.OperationScenario{
		StopLossPriceNum: 38.68,
		TriggerPriceMin:  40.58,
		TriggerPriceMax:  40.80,
		Target1Min:       41.40,
		Target2Min:       42.30,
	}
	cases := []struct {
		price float64
		want  []string
	}{
		{price: 38.0, want: []string{AlertStopLoss}},
		{price: 40.65, want: []string{AlertTrigger}},
		{price: 41.0, want: nil},
		{price: 41.5, want: []string{AlertTarget1}},
		{price: 42.5, want: []string{AlertTarget2}},
		{price: 0, want: nil},
	}
	for _, tc := range cases {
		got := Matches(sc, tc.price)
		if len(got) != len(tc.want) {
			t.Fatalf("price=%v got=%v want=%v", tc.price, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("price=%v got=%v want=%v", tc.price, got, tc.want)
			}
		}
	}
}

func TestMatchesSkipsObservationScenariosAndKeepsPriority(t *testing.T) {
	observe := models.OperationScenario{ActionType: "observe",
		StopLossPriceNum: 8.9, TriggerPriceMin: 9.0, TriggerPriceMax: 9.25, Target1Min: 9.2, Target2Min: 9.48}
	for _, price := range []float64{8.5, 9.1, 9.3, 9.6} {
		if got := Matches(observe, price); len(got) != 0 {
			t.Fatalf("observe price=%v got=%v, want no alert", price, got)
		}
	}
	both := models.OperationScenario{StopLossPriceNum: 38.68, TriggerPriceMin: 40.58, TriggerPriceMax: 40.8,
		Target1Min: 41.4, Target2Min: 42.3}
	if got := Matches(both, 38.5); len(got) != 1 || got[0] != AlertStopLoss {
		t.Fatalf("stop loss should win: %v", got)
	}
	if got := Matches(both, 42.5); len(got) != 1 || got[0] != AlertTarget2 {
		t.Fatalf("second target should win: %v", got)
	}
}

func TestScenarioPositionPolicyKeepsObservationAndReentry(t *testing.T) {
	cases := []struct {
		name string
		sc   models.OperationScenario
		want bool
	}{
		{name: "observe", sc: models.OperationScenario{ActionType: "observe", Action: "继续观察"}, want: false},
		{name: "fresh buy", sc: models.OperationScenario{ActionType: "buy", Action: "回踩后重新买入"}, want: false},
		{name: "add position", sc: models.OperationScenario{ActionType: "buy", Action: "突破后加仓"}, want: true},
		{name: "reduce", sc: models.OperationScenario{ActionType: "reduce", Action: "减仓一半"}, want: true},
		{name: "clear", sc: models.OperationScenario{Action: "跌破后清仓剩余"}, want: true},
		{name: "stop loss", sc: models.OperationScenario{ActionType: "stop_loss"}, want: true},
		{name: "conflicting observe text", sc: models.OperationScenario{ActionType: "observe", Action: "跌破 8 清仓"}, want: true},
		{name: "reentry mentioned after clear", sc: models.OperationScenario{ActionType: "observe", Action: "清仓后重新买入"}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ScenarioRequiresPosition(tc.sc); got != tc.want {
				t.Fatalf("requires position = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestApplyHoldingPolicyBindsOnlyWhenHeldAndInvalidatesAfterClear(t *testing.T) {
	wantFalse := false
	scenarios := []models.OperationScenario{
		{ActionType: "observe", Action: "继续观察", RequiresPosition: &wantFalse},
		{ActionType: "reduce", Action: "反弹减仓", PositionRevision: 99},
	}
	ApplyHoldingPolicy(scenarios, 100, 7, true)
	if !ScenarioEligible(scenarios[1], 100, 7) || scenarios[1].PositionRevision != 7 {
		t.Fatalf("held scenario = %+v", scenarios[1])
	}
	InvalidateScenariosForPosition(scenarios, 0, 8, "已清仓")
	if ScenarioEligible(scenarios[1], 0, 8) || scenarios[1].InvalidationReason == "" {
		t.Fatalf("cleared scenario = %+v", scenarios[1])
	}
	if !ScenarioEligible(scenarios[0], 0, 8) {
		t.Fatal("observation scenario must remain eligible after clearing")
	}
	// 重新买入后旧情景仍保持失效，不能自动恢复。
	if ScenarioEligible(scenarios[1], 100, 9) {
		t.Fatal("rebuy restored an invalidated scenario")
	}
}

func TestApplyHoldingPolicyRejectsDependentScenarioWithoutHoldings(t *testing.T) {
	scenarios := []models.OperationScenario{{ActionType: "clear", Action: "清仓"}}
	ApplyHoldingPolicy(scenarios, 0, 5, false)
	if ScenarioEligible(scenarios[0], 0, 5) || scenarios[0].InvalidationReason == "" {
		t.Fatalf("flat dependent scenario = %+v", scenarios[0])
	}
}

func TestEditingExistingDesktopPlanCannotRebindInvalidatedExitScenario(t *testing.T) {
	plan := models.DailyOperationPlan{Status: "pending", Scenarios: `[{"title":"减仓","action":"反弹减仓","actionType":"reduce","requiresPosition":true,"positionRevision":1}]`,
		InvalidationReason: "已清仓"}
	if err := ApplyEditedDesktopPlanPolicy(&plan); err != nil {
		t.Fatal(err)
	}
	if plan.Status != "invalidated" {
		t.Fatalf("edited plan status = %q, want invalidated", plan.Status)
	}
	var scenarios []models.OperationScenario
	if err := json.Unmarshal([]byte(plan.Scenarios), &scenarios); err != nil {
		t.Fatal(err)
	}
	if scenarios[0].PositionRevision != 0 || scenarios[0].InvalidationReason == "" {
		t.Fatalf("edited dependent scenario was rebound: %+v", scenarios[0])
	}
}

func TestActivePlansRespectsDateWindow(t *testing.T) {
	setupPlanTestDB(t)
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-11-29", StockCode: "sh601127", Status: "pending", EnableAlert: true})
	mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-11-30", StockCode: "sh601127", Status: "pending", EnableAlert: true})
	mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-11-27", PlanEndDate: "2026-12-02", StockCode: "sh601127", Status: "executing", EnableAlert: true})
	mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-11-29", StockCode: "sh601127", Status: "completed", EnableAlert: true})

	got, err := ActivePlans(db.Dao, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 active plans, got %d: %+v", len(got), got)
	}
}

func TestRecordEventIsIdempotentPerDay(t *testing.T) {
	setupPlanTestDB(t)
	plan := mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-11-29", StockCode: "sh601127", Status: "pending", EnableAlert: true})
	at := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)

	created, err := RecordEvent(db.Dao, plan, 0, "破位", AlertStopLoss, 38.6, at)
	if err != nil || !created {
		t.Fatalf("first record created=%v err=%v", created, err)
	}
	created, err = RecordEvent(db.Dao, plan, 0, "破位", AlertStopLoss, 38.5, at.Add(time.Minute))
	if err != nil || created {
		t.Fatalf("duplicate must be ignored, created=%v err=%v", created, err)
	}
	var count int64
	if err := db.Dao.Model(&models.DailyOperationPlanEvent{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("expected 1 event, got %d", count)
	}

	// 第二天允许再记录一次。
	created, err = RecordEvent(db.Dao, plan, 0, "破位", AlertStopLoss, 38.4, at.Add(24*time.Hour))
	if err != nil || !created {
		t.Fatalf("next day record created=%v err=%v", created, err)
	}
}

func TestMarkEventNotifyResultPersistsDeliveryStatus(t *testing.T) {
	setupPlanTestDB(t)
	plan := mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-11-29", StockCode: "sh601127", Status: "pending", EnableAlert: true})
	at := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	event, created, err := RecordEventWithScenario(db.Dao, plan, 0, models.OperationScenario{Title: "破位", ActionType: "stop_loss"}, AlertStopLoss, 38.6, at)
	if err != nil || !created {
		t.Fatalf("record event: %v created=%v", err, created)
	}
	if err := MarkEventNotifyResult(db.Dao, event.ID, "permission_disabled"); err != nil {
		t.Fatal(err)
	}
	var stored models.DailyOperationPlanEvent
	if err := db.Dao.First(&stored, event.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.NotifyResult != "permission_disabled" {
		t.Fatalf("notify_result = %q", stored.NotifyResult)
	}
}

func TestExpireOverduePlansKeepsTodayAndExpiresPast(t *testing.T) {
	setupPlanTestDB(t)
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.Local)
	stale := mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-11-30", PlanEndDate: "2026-12-05", StockCode: "sz003000", Status: "pending", EnableAlert: true})
	active := mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-12-23", PlanEndDate: "2026-12-28", StockCode: "sz003000", Status: "pending", EnableAlert: true})
	lastDay := mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-12-20", PlanEndDate: "2026-12-23", StockCode: "sh601127", Status: "executing", EnableAlert: true})
	todayOnly := mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-12-23", StockCode: "sh601127", Status: "pending", EnableAlert: true})
	finished := mustCreatePlan(t, models.DailyOperationPlan{PlanDate: "2026-11-01", PlanEndDate: "2026-11-02", StockCode: "sh601127", Status: "completed", EnableAlert: true})

	changed, err := ExpireOverduePlans(db.Dao, now)
	if err != nil {
		t.Fatal(err)
	}
	if changed != 1 {
		t.Fatalf("changed = %d, want 1", changed)
	}
	status := func(id uint) string {
		var p models.DailyOperationPlan
		if err := db.Dao.First(&p, id).Error; err != nil {
			t.Fatal(err)
		}
		return p.Status
	}
	if status(stale.ID) != "expired" || status(active.ID) != "pending" ||
		status(lastDay.ID) != "executing" || status(todayOnly.ID) != "pending" || status(finished.ID) != "completed" {
		t.Fatalf("unexpected statuses: stale=%s active=%s lastDay=%s todayOnly=%s finished=%s",
			status(stale.ID), status(active.ID), status(lastDay.ID), status(todayOnly.ID), status(finished.ID))
	}
}

func mustCreatePlan(t *testing.T, plan models.DailyOperationPlan) models.DailyOperationPlan {
	t.Helper()
	if err := db.Dao.Create(&plan).Error; err != nil {
		t.Fatal(err)
	}
	return plan
}
