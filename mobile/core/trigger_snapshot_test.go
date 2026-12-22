package mobilecore

import (
	"encoding/json"
	"testing"
	"time"

	"aipanyi/backend/db"
	"aipanyi/backend/models"
	planpkg "aipanyi/backend/plans"
)

func TestAlertTriggerSnapshotSurvivesRuleEditAndDeletion(t *testing.T) {
	setupAlertTestDB(t)
	rule := priceAlert{StockCode: "sh600000", StockName: "测试", Direction: "below", Price: 8,
		Note: "跌破 8 清仓", Mode: "strategy", Phase: "intraday", MinVolumeRatio: 1.5,
		BookSide: "sell", MinBookBias: 0.2, Revision: 1, Enabled: true}
	if err := db.Dao.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	event := newAlertEvent(rule, 7.99, time.Now())
	event.RuleSnapshot = string(mustJSON(t, ruleSnapshotFromAlert(rule, "confirmed", "conditions_met")))
	if err := db.Dao.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Dao.Model(&rule).Updates(map[string]any{"price": 9.5, "min_volume_ratio": 2.5, "revision": 2}).Error; err != nil {
		t.Fatal(err)
	}
	rule.Revision, rule.Price, rule.MinVolumeRatio = 2, 9.5, 2.5
	var stored priceAlertEvent
	if err := db.Dao.First(&stored, event.ID).Error; err != nil {
		t.Fatal(err)
	}
	snap := snapshotFromEvent(stored)
	if snap.Threshold != 8 || snap.MinVolumeRatio != 1.5 || snap.BookSide != "sell" || snap.Note != "跌破 8 清仓" {
		t.Fatalf("snapshot changed with rule: %+v", snap)
	}
	if got := alertEventRuleState(stored, rule, true); got != "modified" {
		t.Fatalf("rule state = %q, want modified", got)
	}
	if got := alertEventRuleState(stored, priceAlert{}, false); got != "deleted" {
		t.Fatalf("rule state = %q, want deleted", got)
	}
}

func TestPlanTriggerContextUsesSnapshotAfterPlanEdit(t *testing.T) {
	setupPlanTradeTestDB(t)
	scenario := models.OperationScenario{Title: "破位", Condition: "跌破 8", Action: "清仓剩余", ActionType: "clear", PositionRevision: 1}
	plan := saveTestPlan(t, []models.OperationScenario{scenario})
	plan.PlanRevision = 1
	if err := db.Dao.Save(&plan).Error; err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	event, created, err := planpkg.RecordEventWithScenario(db.Dao, plan, 0, scenario, planpkg.AlertTrigger, 7.9, at)
	if err != nil || !created {
		t.Fatalf("record event: %v created=%v", err, created)
	}
	if err := db.Dao.Model(&plan).Updates(map[string]any{"scenarios": `[{"title":"新的情景","action":"观察"}]`, "plan_revision": 2}).Error; err != nil {
		t.Fatal(err)
	}
	ctx, err := getPlanEventContext("sh600000", int64(event.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !ctx.HasSnapshot || ctx.Snapshot.Scenario.Title != "破位" || ctx.PlanState != "modified" {
		t.Fatalf("plan context = %+v", ctx)
	}
	if _, err := getPlanEventContext("sz000001", int64(event.ID)); err == nil {
		t.Fatal("cross-stock plan event lookup succeeded")
	}
}

func TestLegacyPlanEventWithoutSnapshotDoesNotExposeCurrentScenarioAsHistory(t *testing.T) {
	setupPlanTradeTestDB(t)
	current := saveTestPlan(t, []models.OperationScenario{{Title: "修改后的情景", Action: "观察"}})
	event := models.DailyOperationPlanEvent{PlanID: current.ID, ScenarioIndex: 0, AlertType: "trigger", EventDay: "2026-01-01",
		StockCode: "sh600000", ScenarioTitle: "触发时的标题", Price: 10, TriggeredAt: time.Now()}
	if err := db.Dao.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	ctx, err := getPlanEventContext("sh600000", int64(event.ID))
	if err != nil {
		t.Fatal(err)
	}
	if ctx.HasSnapshot || ctx.Snapshot.Scenario.Title != "" || ctx.Event.ScenarioTitle != "触发时的标题" {
		t.Fatalf("legacy event exposed current plan scenario: %+v", ctx)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
