// Package plans 提供交易计划（每日操作计划）的共享判定与触发记录。
//
// 桌面端和移动端复用同一套 DailyOperationPlan 模型：桌面端已有
// MonitorDailyOperationPlan 盘中监控，移动端新增的 planMonitor 也调用这里，
// 保证两端的触发口径和执行核对一致。
package plans

import (
	"encoding/json"
	"strings"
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

// Matches 返回当前价命中的最高优先级预警类型：止损 > 情景触发 > 第二目标 > 第一目标。
// 0 值字段不参与判断；observe 情景只用于观察展示，不产生触发通知。
// 一个情景一次只返回一个类型，避免同一价格同时命中多档目标重复通知。
func Matches(sc models.OperationScenario, price float64) []string {
	if price <= 0 || strings.EqualFold(strings.TrimSpace(sc.ActionType), "observe") {
		return nil
	}
	if sc.StopLossPriceNum > 0 && price <= sc.StopLossPriceNum {
		return []string{AlertStopLoss}
	}
	if sc.TriggerPriceMin > 0 && sc.TriggerPriceMax > 0 &&
		price >= sc.TriggerPriceMin && price <= sc.TriggerPriceMax {
		return []string{AlertTrigger}
	}
	if sc.Target2Min > 0 && price >= sc.Target2Min {
		return []string{AlertTarget2}
	}
	if sc.Target1Min > 0 && price >= sc.Target1Min {
		return []string{AlertTarget1}
	}
	return nil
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

// RecentAllPlans 返回某只股票最近的计划（包含已失效、已完成等历史状态），
// 供页面与 AI 记忆区分“当前有效计划”和“历史计划”。
func RecentAllPlans(q *gorm.DB, stockCode string, limit int) ([]models.DailyOperationPlan, error) {
	if limit <= 0 {
		limit = 5
	}
	var out []models.DailyOperationPlan
	err := q.Where("stock_code = ?", stockCode).
		Order("plan_date DESC, id DESC").Limit(limit).Find(&out).Error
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
	_, created, err := RecordEventWithScenario(q, plan, scenarioIndex, models.OperationScenario{Title: scenarioTitle}, alertType, price, at)
	return created, err
}

// MarkEventNotifyResult 记录计划触发事件的通知送达结果（submitted/permission_disabled 等）。
func MarkEventNotifyResult(q *gorm.DB, eventID uint, status string) error {
	if q == nil || eventID == 0 || strings.TrimSpace(status) == "" {
		return nil
	}
	return q.Model(&models.DailyOperationPlanEvent{}).Where("id = ?", eventID).
		Update("notify_result", strings.TrimSpace(status)).Error
}

// ExpireOverduePlans 把已过计划结束日期的 pending/executing 计划标记为 expired。
// 结束日期当天仍然有效，次日才算过期；返回更新的行数。
func ExpireOverduePlans(q *gorm.DB, at time.Time) (int64, error) {
	if q == nil {
		return 0, nil
	}
	day := at.In(time.Local).Format("2006-01-02")
	result := q.Model(&models.DailyOperationPlan{}).
		Where("status IN ?", []string{"pending", "executing"}).
		Where("((plan_end_date = '' OR plan_end_date IS NULL) AND plan_date < ?) "+
			"OR (plan_end_date <> '' AND plan_end_date IS NOT NULL AND plan_end_date < ?)", day, day).
		Update("status", "expired")
	return result.RowsAffected, result.Error
}

// RecordEventWithScenario 记录触发并保存情景快照。快照不可随后的计划编辑改变，
// 因此修改计划后仍能准确展示本次通知对应的原情景。
func RecordEventWithScenario(
	q *gorm.DB,
	plan models.DailyOperationPlan,
	scenarioIndex int,
	scenario models.OperationScenario,
	alertType string,
	price float64,
	at time.Time,
) (models.DailyOperationPlanEvent, bool, error) {
	if q == nil || plan.ID == 0 {
		return models.DailyOperationPlanEvent{}, false, nil
	}
	scenarioTitle := scenario.Title
	if scenarioTitle == "" {
		scenarioTitle = scenario.Condition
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
		PlanRevision:  plan.PlanRevision,
	}
	snapshot := struct {
		PlanID        uint                     `json:"planId"`
		PlanRevision  int64                    `json:"planRevision"`
		PlanDate      string                   `json:"planDate"`
		PlanEndDate   string                   `json:"planEndDate,omitempty"`
		PlanSummary   string                   `json:"planSummary,omitempty"`
		ScenarioIndex int                      `json:"scenarioIndex"`
		AlertType     string                   `json:"alertType"`
		Scenario      models.OperationScenario `json:"scenario"`
	}{plan.ID, plan.PlanRevision, plan.PlanDate, plan.PlanEndDate, plan.Summary, scenarioIndex, alertType, scenario}
	if raw, err := json.Marshal(snapshot); err == nil {
		event.ScenarioSnapshot = string(raw)
	}
	result := q.Clauses(clause.OnConflict{DoNothing: true}).Create(&event)
	if result.Error != nil {
		return models.DailyOperationPlanEvent{}, false, result.Error
	}
	return event, result.RowsAffected > 0, nil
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
