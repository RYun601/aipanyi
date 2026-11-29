package plans

import (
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
		{price: 42.5, want: []string{AlertTarget1, AlertTarget2}},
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

func mustCreatePlan(t *testing.T, plan models.DailyOperationPlan) models.DailyOperationPlan {
	t.Helper()
	if err := db.Dao.Create(&plan).Error; err != nil {
		t.Fatal(err)
	}
	return plan
}
