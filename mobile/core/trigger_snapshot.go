package mobilecore

import (
	"encoding/json"
	"errors"
	"fmt"

	"aipanyi/backend/db"
	"aipanyi/backend/models"
	planpkg "aipanyi/backend/plans"
)

func triggerNotificationPayload(kind string, eventID uint, stockCode string) string {
	return fmt.Sprintf("v2|%s|%d|%s", kind, eventID, stockCode)
}

func ruleSnapshotFromAlert(a priceAlert, conclusion, reason string) triggerRuleSnapshot {
	return triggerRuleSnapshot{
		AlertID: a.ID, Revision: a.Revision, StockCode: a.StockCode, StockName: a.StockName,
		Note: a.Note, Source: a.Source, Direction: a.Direction, Threshold: a.Price,
		Mode: a.Mode, Phase: a.Phase, MinVolumeRatio: a.MinVolumeRatio,
		BookSide: a.BookSide, MinBookBias: a.MinBookBias,
		RequiresPosition: a.RequiresPosition, PositionRevision: a.PositionRevision,
		TriggerConclusion: conclusion, TriggerReason: reason,
	}
}

func snapshotFromEvent(e priceAlertEvent) triggerRuleSnapshot {
	if e.RuleSnapshot != "" {
		var snapshot triggerRuleSnapshot
		if json.Unmarshal([]byte(e.RuleSnapshot), &snapshot) == nil {
			if snapshot.StockName == "" {
				snapshot.StockName = e.StockName
			}
			return snapshot
		}
	}
	// 升级前旧记录只保存了这些字段；不能拿当前规则补成“历史快照”。
	return triggerRuleSnapshot{
		AlertID: e.AlertID, Revision: e.RuleRevision, StockCode: e.StockCode, StockName: e.StockName,
		Direction: e.Direction, Threshold: e.Threshold, Mode: e.Mode,
		TriggerConclusion: alertEventConclusion(e),
	}
}

func alertEventConclusion(e priceAlertEvent) string {
	if e.Mode == "strategy" {
		return "confirmed"
	}
	return "touched"
}

func alertEventRuleState(e priceAlertEvent, rule priceAlert, exists bool) string {
	if !exists {
		return "deleted"
	}
	if rule.Revision != e.RuleRevision {
		return "modified"
	}
	return "current"
}

type planScenarioSnapshot struct {
	PlanID        uint                     `json:"planId"`
	PlanRevision  int64                    `json:"planRevision"`
	PlanDate      string                   `json:"planDate"`
	PlanEndDate   string                   `json:"planEndDate,omitempty"`
	PlanSummary   string                   `json:"planSummary,omitempty"`
	ScenarioIndex int                      `json:"scenarioIndex"`
	AlertType     string                   `json:"alertType"`
	Scenario      models.OperationScenario `json:"scenario"`
}

type planEventContextDTO struct {
	Event       models.DailyOperationPlanEvent `json:"event"`
	Snapshot    planScenarioSnapshot           `json:"snapshot"`
	PlanState   string                         `json:"planState"`
	PlanReason  string                         `json:"planReason,omitempty"`
	HasSnapshot bool                           `json:"hasSnapshot"`
}

func getPlanEventContext(code string, id int64) (planEventContextDTO, error) {
	var out planEventContextDTO
	var event models.DailyOperationPlanEvent
	if err := db.Dao.Where("id = ? AND stock_code = ?", id, normalizeCode(code)).First(&event).Error; err != nil {
		return out, errors.New("该股票的计划触发记录不存在或已清理")
	}
	out.Event = event
	if event.ScenarioSnapshot != "" {
		if err := json.Unmarshal([]byte(event.ScenarioSnapshot), &out.Snapshot); err == nil {
			out.HasSnapshot = true
		}
	}
	var plan models.DailyOperationPlan
	planErr := db.Dao.First(&plan, event.PlanID).Error
	if planErr != nil {
		out.PlanState = "deleted"
		if !out.HasSnapshot {
			out.Snapshot = planScenarioSnapshot{PlanID: event.PlanID, ScenarioIndex: event.ScenarioIndex,
				AlertType: event.AlertType, PlanSummary: event.ScenarioTitle}
		}
		return out, nil
	}
	out.PlanState, out.PlanReason = plan.Status, plan.InvalidationReason
	if plan.PlanRevision > 0 && event.PlanRevision > 0 && plan.PlanRevision != event.PlanRevision {
		out.PlanState = "modified"
	}
	if !out.HasSnapshot {
		var scenarios []models.OperationScenario
		_ = json.Unmarshal([]byte(plan.Scenarios), &scenarios)
		out.Snapshot = planScenarioSnapshot{PlanID: plan.ID, PlanRevision: plan.PlanRevision, PlanDate: plan.PlanDate,
			PlanEndDate: plan.PlanEndDate, PlanSummary: plan.Summary, ScenarioIndex: event.ScenarioIndex,
			AlertType: event.AlertType}
		if event.ScenarioIndex >= 0 && event.ScenarioIndex < len(scenarios) {
			out.Snapshot.Scenario = scenarios[event.ScenarioIndex]
			out.Snapshot.ScenarioIndex = event.ScenarioIndex
		}
	}
	if !plansScenarioEligible(plan, out.Snapshot.Scenario, out.Snapshot.ScenarioIndex) {
		out.PlanState = "invalidated"
		if out.PlanReason == "" {
			out.PlanReason = "该情景已失效，不能作为当前可执行计划"
		}
	}
	return out, nil
}

func plansScenarioEligible(plan models.DailyOperationPlan, snapshot models.OperationScenario, index int) bool {
	if plan.Status != "pending" && plan.Status != "executing" {
		return false
	}
	position, err := readTradePosition(db.Dao, plan.StockCode)
	if err != nil {
		return false
	}
	sc := snapshot
	if index >= 0 {
		var scenarios []models.OperationScenario
		if json.Unmarshal([]byte(plan.Scenarios), &scenarios) == nil && index < len(scenarios) {
			sc = scenarios[index]
		}
	}
	return planpkg.ScenarioEligible(sc, position.Quantity, position.Revision)
}
