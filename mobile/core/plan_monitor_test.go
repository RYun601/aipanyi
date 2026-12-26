package mobilecore

import (
	"context"
	"testing"
	"time"

	"aipanyi/backend/data"
	"aipanyi/backend/db"
	"aipanyi/backend/models"
	planpkg "aipanyi/backend/plans"
)

type planTestNotifier struct {
	titles   []string
	bodies   []string
	payloads []string
	status   string
}

func (n *planTestNotifier) Notify(title, body, payload string) string {
	n.titles = append(n.titles, title)
	n.bodies = append(n.bodies, body)
	n.payloads = append(n.payloads, payload)
	return n.status
}

func (*planTestNotifier) UpdateMonitorStatus(int32, int32)          {}
func (*planTestNotifier) UpdateMonitorSchedule(int64, int64, int64) {}

func newTestPlanMonitor(now time.Time, price string) *planMonitor {
	m := newPlanMonitor()
	m.now = func() time.Time { return now }
	m.isTrading = func(context.Context, string, time.Time) bool { return true }
	m.quotes = func(context.Context, []string) (map[string]data.StockInfo, error) {
		return map[string]data.StockInfo{"sh600000": {Price: price}}, nil
	}
	return m
}

func TestPlanMonitorSendsAtMostOneNotificationPerPlanTick(t *testing.T) {
	setupPlanTradeTestDB(t)
	baselineTrade(t)
	pos, err := readTradePosition(db.Dao, "sh600000")
	if err != nil {
		t.Fatal(err)
	}
	rev := pos.Revision
	scenarios := []models.OperationScenario{
		{Title: "持有观察（箱体内）", ActionType: "observe", Action: "持有100股观察，不操作",
			TriggerPriceMin: 8, TriggerPriceMax: 12, StopLossPriceNum: 9, PositionRevision: rev},
		{Title: "反弹压力减仓", ActionType: "reduce", Action: "反弹减仓", StopLossPriceNum: 9, PositionRevision: rev},
		{Title: "破位清仓", ActionType: "clear", Action: "清仓剩余", StopLossPriceNum: 9, PositionRevision: rev},
	}
	plan := saveTestPlan(t, scenarios)
	notifier := &planTestNotifier{status: "permission_disabled"}
	setNotifier(notifier)
	t.Cleanup(func() { setNotifier(nil) })

	now := time.Now()
	monitor := newTestPlanMonitor(now, "8.50")
	monitor.tick(context.Background())
	// 第二轮仍在同一区间：当天已记录过，不应补推次要情景。
	monitor.tick(context.Background())

	if len(notifier.titles) != 1 {
		t.Fatalf("notifications = %d (%v), want 1", len(notifier.titles), notifier.titles)
	}
	if notifier.titles[0] != "【计划止损】测试" {
		t.Fatalf("title = %q", notifier.titles[0])
	}
	var events []models.DailyOperationPlanEvent
	if err := db.Dao.Order("id").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1: %+v", len(events), events)
	}
	e := events[0]
	if e.PlanID != plan.ID || e.ScenarioIndex != 2 || e.AlertType != planpkg.AlertStopLoss {
		t.Fatalf("chosen event = %+v, want clear scenario 2 stop_loss", e)
	}
	if e.NotifyResult != "permission_disabled" {
		t.Fatalf("notify_result = %q, want permission_disabled", e.NotifyResult)
	}
}

func TestPlanMonitorSkipsObservationOnlyScenario(t *testing.T) {
	setupPlanTradeTestDB(t)
	baselineTrade(t)
	pos, err := readTradePosition(db.Dao, "sh600000")
	if err != nil {
		t.Fatal(err)
	}
	saveTestPlan(t, []models.OperationScenario{
		{Title: "持有观察（箱体内）", ActionType: "observe", Action: "持有200股观察，不加仓",
			TriggerPriceMin: 9, TriggerPriceMax: 9.25, StopLossPriceNum: 8.9, PositionRevision: pos.Revision},
	})
	notifier := &planTestNotifier{status: "submitted"}
	setNotifier(notifier)
	t.Cleanup(func() { setNotifier(nil) })

	monitor := newTestPlanMonitor(time.Now(), "9.12")
	monitor.tick(context.Background())

	if len(notifier.titles) != 0 {
		t.Fatalf("observe scenario sent notifications: %v", notifier.titles)
	}
	var count int64
	if err := db.Dao.Model(&models.DailyOperationPlanEvent{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("observe scenario created %d events", count)
	}
}

func TestPlanMonitorNotifiesOnlyHighestTarget(t *testing.T) {
	setupPlanTradeTestDB(t)
	baselineTrade(t)
	pos, err := readTradePosition(db.Dao, "sh600000")
	if err != nil {
		t.Fatal(err)
	}
	saveTestPlan(t, []models.OperationScenario{
		{Title: "冲高止盈", ActionType: "reduce", Action: "止盈减仓",
			Target1Min: 11, Target1Max: 11.5, Target2Min: 12, Target2Max: 12.5, PositionRevision: pos.Revision},
	})
	notifier := &planTestNotifier{status: "submitted"}
	setNotifier(notifier)
	t.Cleanup(func() { setNotifier(nil) })

	monitor := newTestPlanMonitor(time.Now(), "12.50")
	monitor.tick(context.Background())

	if len(notifier.titles) != 1 || notifier.titles[0] != "【计划第二目标】测试" {
		t.Fatalf("notifications = %v, want only second target", notifier.titles)
	}
	var events []models.DailyOperationPlanEvent
	if err := db.Dao.Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].AlertType != planpkg.AlertTarget2 {
		t.Fatalf("events = %+v, want one target2 event", events)
	}
	if events[0].NotifyResult != "submitted" {
		t.Fatalf("notify_result = %q, want submitted", events[0].NotifyResult)
	}
}
