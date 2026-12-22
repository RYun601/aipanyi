package plans

import (
	"encoding/json"
	"strings"
	"time"

	"aipanyi/backend/models"
	"gorm.io/gorm"
)

// DesktopPositionRevision 是桌面端计划绑定当前持仓字段时使用的固定版本号。
// 桌面端没有成交账本，任何持仓字段修改都会直接把依赖情景写成失效。
const DesktopPositionRevision int64 = 1

// ScenarioRequiresPosition 判断一条计划情景是否依赖已有持仓。
// 服务端始终以动作类型和动作文本复核，不信任模型自行声明的标签。
func ScenarioRequiresPosition(sc models.OperationScenario) bool {
	kind := strings.ToLower(strings.TrimSpace(sc.ActionType))
	switch kind {
	case "reduce", "clear", "stop_loss", "sell", "take_profit", "add", "add_position", "hold":
		return true
	}
	text := strings.Join([]string{sc.Title, sc.Action, sc.Condition}, " ")
	// “清仓后重新买入”等重新进入计划不依赖当前持仓。
	reentry := strings.NewReplacer("清仓后重新买入", "", "卖出后重新买入", "", "重新买入", "", "重新建仓", "")
	text = reentry.Replace(text)
	return strings.Contains(text, "加仓") || strings.Contains(text, "补仓") ||
		strings.Contains(text, "增持") || strings.Contains(text, "减仓") ||
		strings.Contains(text, "清仓") || strings.Contains(text, "止损") ||
		strings.Contains(text, "止盈") || strings.Contains(text, "卖出") ||
		strings.Contains(text, "离场") || strings.Contains(text, "持有")
}

// ApplyHoldingPolicy 在保存计划前写入服务端持仓适用性。
// bind 表示本次分析/保存是否拥有可验证的当前持仓版本。
func ApplyHoldingPolicy(scenarios []models.OperationScenario, quantity, revision int64, bind bool) {
	for i := range scenarios {
		requires := ScenarioRequiresPosition(scenarios[i])
		scenarios[i].RequiresPosition = &requires
		scenarios[i].InvalidationReason = ""
		scenarios[i].PositionRevision = 0
		if !requires {
			continue
		}
		if bind && quantity > 0 && revision > 0 {
			scenarios[i].PositionRevision = revision
		} else {
			scenarios[i].InvalidationReason = "当前没有可验证的持仓，依赖持仓的情景不能执行"
		}
	}
}

// InvalidateScenariosForPosition 在持仓变化时把依赖旧持仓的情景标为失效。
// 已失效的情景不会被重新买入恢复。
func InvalidateScenariosForPosition(scenarios []models.OperationScenario, quantity, revision int64, reason string) {
	if strings.TrimSpace(reason) == "" {
		if quantity <= 0 {
			reason = "已清仓，依赖持仓的情景已失效"
		} else {
			reason = "持仓已变化，依赖旧持仓的情景需要重新确认"
		}
	}
	for i := range scenarios {
		if !ScenarioRequiresPosition(scenarios[i]) || scenarios[i].InvalidationReason != "" {
			continue
		}
		if quantity <= 0 || scenarios[i].PositionRevision == 0 || scenarios[i].PositionRevision != revision {
			scenarios[i].InvalidationReason = reason
		}
	}
}

// ScenarioEligible 返回情景是否可以作为当前有效方案执行/推送。
func ScenarioEligible(sc models.OperationScenario, quantity, revision int64) bool {
	if sc.InvalidationReason != "" {
		return false
	}
	if !ScenarioRequiresPosition(sc) {
		return true
	}
	return quantity > 0 && revision > 0 && sc.PositionRevision == revision
}

// AnyScenarioEligible 判断计划是否至少还有一条可执行情景。
func AnyScenarioEligible(scenarios []models.OperationScenario, quantity, revision int64) bool {
	for _, sc := range scenarios {
		if ScenarioEligible(sc, quantity, revision) {
			return true
		}
	}
	return false
}

// ApplyDesktopPlanPolicy 为桌面端计划写入持仓适用性（无成交账本，只能按当前数量绑定）。
func ApplyDesktopPlanPolicy(plan *models.DailyOperationPlan, quantity int64) error {
	var scenarios []models.OperationScenario
	if raw := strings.TrimSpace(plan.Scenarios); raw != "" {
		if err := json.Unmarshal([]byte(raw), &scenarios); err != nil {
			return err
		}
	}
	ApplyHoldingPolicy(scenarios, quantity, DesktopPositionRevision, quantity > 0)
	raw, err := json.Marshal(scenarios)
	if err != nil {
		return err
	}
	plan.Scenarios = string(raw)
	return nil
}

// ApplyEditedDesktopPlanPolicy 对修改已有计划做保守处理：旧持仓情景不能因为
// 保存编辑而重新绑定到当前持仓，必须重新制定计划。
func ApplyEditedDesktopPlanPolicy(plan *models.DailyOperationPlan) error {
	var scenarios []models.OperationScenario
	if raw := strings.TrimSpace(plan.Scenarios); raw != "" {
		if err := json.Unmarshal([]byte(raw), &scenarios); err != nil {
			return err
		}
	}
	for i := range scenarios {
		required := ScenarioRequiresPosition(scenarios[i])
		scenarios[i].RequiresPosition = &required
		if required {
			scenarios[i].PositionRevision = 0
			scenarios[i].InvalidationReason = "计划内容已修改，请按当前持仓重新制定"
		}
	}
	raw, err := json.Marshal(scenarios)
	if err != nil {
		return err
	}
	plan.Scenarios = string(raw)
	if !AnyScenarioEligible(scenarios, 0, DesktopPositionRevision) &&
		(plan.Status == "pending" || plan.Status == "executing") {
		plan.Status = "invalidated"
		plan.InvalidationReason = "计划内容已修改，请按当前持仓重新制定"
	}
	return nil
}

// InvalidateDesktopPlanScenarios 在桌面端修改持仓字段后，把所有依赖持仓的旧情景标为失效。
// 只改变依赖情景，不删除原有内容，也不会因为之后重新填回持仓而恢复。
func InvalidateDesktopPlanScenarios(q *gorm.DB, stockCode string, quantity int64, reason string) error {
	var rows []models.DailyOperationPlan
	if err := q.Where("stock_code = ? AND status IN ?", stockCode, []string{"pending", "executing"}).Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		var scenarios []models.OperationScenario
		if raw := rows[i].Scenarios; raw != "" {
			if err := json.Unmarshal([]byte(raw), &scenarios); err != nil {
				continue
			}
		}
		for j := range scenarios {
			if scenarios[j].RequiresPosition == nil {
				required := ScenarioRequiresPosition(scenarios[j])
				scenarios[j].RequiresPosition = &required
			}
			if ScenarioRequiresPosition(scenarios[j]) && scenarios[j].InvalidationReason == "" {
				// 桌面端没有递增的持仓版本；任何一次持仓字段修改都应让旧情景失效。
				scenarios[j].InvalidationReason = reason
			}
		}
		raw, _ := json.Marshal(scenarios)
		updates := map[string]any{"scenarios": string(raw)}
		if !AnyScenarioEligible(scenarios, quantity, DesktopPositionRevision) {
			updates["status"] = "invalidated"
			updates["invalidation_reason"] = reason
			updates["invalidated_at"] = time.Now()
		}
		if err := q.Model(&models.DailyOperationPlan{}).Where("id = ?", rows[i].ID).Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}

// MigrateLegacyPlans 为升级前没有持仓适用性标记的计划补分类。
// 依赖持仓但没有可验证版本的旧情景会被冻结，不能自动绑定到当前持仓。
func MigrateLegacyPlans(q *gorm.DB) error {
	var rows []models.DailyOperationPlan
	if err := q.Where("status IN ?", []string{"pending", "executing"}).Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		var scenarios []models.OperationScenario
		if raw := rows[i].Scenarios; raw != "" {
			if err := json.Unmarshal([]byte(raw), &scenarios); err != nil {
				continue
			}
		}
		changed := false
		for j := range scenarios {
			if scenarios[j].RequiresPosition != nil {
				continue
			}
			required := ScenarioRequiresPosition(scenarios[j])
			scenarios[j].RequiresPosition = &required
			changed = true
			if required {
				scenarios[j].PositionRevision = 0
				scenarios[j].InvalidationReason = "升级前的计划无法确认当前持仓周期，需要重新制定"
			}
		}
		if !changed {
			continue
		}
		raw, _ := json.Marshal(scenarios)
		updates := map[string]any{"scenarios": string(raw)}
		if !AnyScenarioEligible(scenarios, 0, DesktopPositionRevision) {
			now := time.Now()
			updates["status"] = "invalidated"
			updates["invalidation_reason"] = "升级前的计划无法确认当前持仓周期，需要重新制定"
			updates["invalidated_at"] = now
		}
		if err := q.Model(&models.DailyOperationPlan{}).Where("id = ?", rows[i].ID).Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}
