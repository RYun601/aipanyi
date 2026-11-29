// Package plans 提供交易计划（每日操作计划）的共享判定与触发记录。
//
// 桌面端和移动端复用同一套 DailyOperationPlan 模型：桌面端已有
// MonitorDailyOperationPlan 盘中监控，移动端新增的 planMonitor 也调用这里，
// 保证两端的触发口径和执行核对一致。
package plans

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"aipanyi/backend/models"
)

const (
	AlertStopLoss = "stop_loss"
	AlertTrigger  = "trigger"
	AlertTarget1  = "target1"
	AlertTarget2  = "target2"
)

// Matches 返回当前价命中的预警类型，按 止损 > 情景触发 > 第一目标 > 第二目标 排列。
// 与桌面端 MonitorDailyOperationPlan 的判定保持一致；0 值字段不参与判断。
func Matches(sc models.OperationScenario, price float64) []string {
	if price <= 0 {
		return nil
	}
	out := make([]string, 0, 4)
	if sc.StopLossPriceNum > 0 && price <= sc.StopLossPriceNum {
		out = append(out, AlertStopLoss)
	}
	if sc.TriggerPriceMin > 0 && sc.TriggerPriceMax > 0 &&
		price >= sc.TriggerPriceMin && price <= sc.TriggerPriceMax {
		out = append(out, AlertTrigger)
	}
	if sc.Target1Min > 0 && price >= sc.Target1Min {
		out = append(out, AlertTarget1)
	}
	if sc.Target2Min > 0 && price >= sc.Target2Min {
		out = append(out, AlertTarget2)
	}
	return out
}

// ActivePlans 返回指定日期有效的、开启预警且状态为 pending/executing 的计划。
func ActivePlans(q *gorm.DB, at time.Time) ([]models.DailyOperationPlan, error) {
	day := at.In(time.Local).Format("2006-01-02")
	var out []models.DailyOperationPlan
	err := q.Where("enable_alert = ?", true).
		Where("status IN ?", []string{"pending", "executing"}).
		Where("((plan_end_date = '' OR plan_end_date IS NULL) AND plan_date = ?) "+
			"OR (plan_end_date <> '' AND plan_end_date IS NOT NULL AND plan_date <= ? AND plan_end_date >= ?)",
			day, day, day).
		Order("plan_date ASC, id ASC").
		Find(&out).Error
	return out, err
}

// RecentPlans 返回某股票仍未结束的计划，供分析记忆核对。
func RecentPlans(q *gorm.DB, stockCode string, limit int) ([]models.DailyOperationPlan, error) {
	if limit <= 0 {
		limit = 3
	}
	var out []models.DailyOperationPlan
	err := q.Where("stock_code = ? AND status IN ?", stockCode, []string{"pending", "executing"}).
		Order("plan_date DESC, id DESC").
		Limit(limit).
		Find(&out).Error
	return out, err
}

// RecordEvent 幂等记录一次计划触发，返回是否新建。
// 同一天同一计划同一情景同一类型只保留一条，避免手机/桌面同时运行时重复通知。
func RecordEvent(
	q *gorm.DB,
	plan models.DailyOperationPlan,
	scenarioIndex int,
	scenarioTitle string,
	alertType string,
	price float64,
	at time.Time,
) (bool, error) {
	if q == nil || plan.ID == 0 {
		return false, nil
	}
	event := models.DailyOperationPlanEvent{
		PlanID:        plan.ID,
		ScenarioIndex: scenarioIndex,
		AlertType:     alertType,
		EventDay:      at.In(time.Local).Format("2006-01-02"),
		StockCode:     plan.StockCode,
		ScenarioTitle: scenarioTitle,
		Price:         price,
		TriggeredAt:   at,
	}
	result := q.Clauses(clause.OnConflict{DoNothing: true}).Create(&event)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// EventsSince 返回某股票在 since 之后的触发记录（新到旧）。
func EventsSince(q *gorm.DB, stockCode string, since time.Time, limit int) ([]models.DailyOperationPlanEvent, error) {
	if limit <= 0 {
		limit = 20
	}
	var out []models.DailyOperationPlanEvent
	err := q.Where("stock_code = ? AND triggered_at >= ?", stockCode, since).
		Order("triggered_at DESC").
		Limit(limit).
		Find(&out).Error
	return out, err
}
