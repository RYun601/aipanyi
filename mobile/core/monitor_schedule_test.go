package mobilecore

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"aipanyi/backend/db"
	"aipanyi/backend/models"
)

type fakeNotifier struct {
	mu       sync.Mutex
	status   int32
	plans    int32
	schedule [3]int64
}

func (f *fakeNotifier) Notify(title, body, payload string) string { return "submitted" }

func (f *fakeNotifier) UpdateMonitorStatus(active, activePlans int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = active
	f.plans = activePlans
}

func (f *fakeNotifier) UpdateMonitorSchedule(startMs, endMs, nextStartMs int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.schedule = [3]int64{startMs, endMs, nextStartMs}
}

func (f *fakeNotifier) lastSchedule() [3]int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.schedule
}

func (f *fakeNotifier) lastStatus() (int32, int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, f.plans
}

func TestRefreshMonitorScheduleClearsWhenNoEnabledAlerts(t *testing.T) {
	dir := t.TempDir()
	db.InitWithOptions(filepath.Join(dir, "monitor.db"), db.MobileOptions())
	if sqlDB, err := db.Dao.DB(); err == nil {
		defer sqlDB.Close()
	}
	if err := db.Dao.AutoMigrate(&priceAlert{}); err != nil {
		t.Fatal(err)
	}

	notifier := &fakeNotifier{}
	setNotifier(notifier)
	defer setNotifier(nil)

	refreshMonitorSchedule()

	if got := notifier.lastSchedule(); got != [3]int64{0, 0, 0} {
		t.Fatalf("schedule = %v, want [0 0 0]", got)
	}
}

func TestEnabledAlertMarketsIncludesPendingPlansWithoutEnabledAlerts(t *testing.T) {
	setupPlanTradeTestDB(t)
	plan := models.DailyOperationPlan{PlanDate: "2020-01-01", PlanEndDate: "2099-12-31",
		StockCode: "sz003000", StockName: "劲仔食品", Status: "pending", EnableAlert: true}
	if err := db.Dao.Create(&plan).Error; err != nil {
		t.Fatal(err)
	}
	markets, err := enabledAlertMarkets()
	if err != nil || len(markets) != 1 || markets[0] != "A" {
		t.Fatalf("markets = %v, err = %v, want [A] from pending plan", markets, err)
	}
	if got := lenActivePlans(time.Now()); got != 1 {
		t.Fatalf("active plans = %d, want 1", got)
	}
	notifier := &fakeNotifier{}
	setNotifier(notifier)
	defer setNotifier(nil)
	updateMonitorCounts()
	if alerts, plans := notifier.lastStatus(); alerts != 0 || plans != 1 {
		t.Fatalf("monitor status = (%d alerts, %d plans), want (0, 1)", alerts, plans)
	}
}
