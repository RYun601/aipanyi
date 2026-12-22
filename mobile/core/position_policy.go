package mobilecore

import (
	"encoding/json"
	"errors"
	"time"

	"aipanyi/backend/db"
	"aipanyi/backend/logger"
	"aipanyi/backend/models"
	planpkg "aipanyi/backend/plans"
	"gorm.io/gorm"
)

// filterPlanScenariosForCurrentPosition 根据当前账本版本过滤不能执行的计划情景。
// 依赖持仓的情景必须来自与当前持仓版本一致的分析；观察和重新买入情景一直保留。
func filterPlanScenariosForCurrentPosition(code, chatID string, scenarios []models.OperationScenario) ([]models.OperationScenario, tradePosition, error) {
	position, err := readTradePosition(db.Dao, normalizeCode(code))
	if err != nil {
		return nil, position, err
	}
	bound := false
	if chatID != "" && position.Quantity > 0 && position.Revision > 0 {
		var basis analysisAlertBasis
		if db.Dao.First(&basis, "chat_id = ?", chatID).Error == nil {
			bound = basis.PositionRevision == position.Revision
		}
	}
	planpkg.ApplyHoldingPolicy(scenarios, position.Quantity, position.Revision, bound)
	out := make([]models.OperationScenario, 0, len(scenarios))
	for _, sc := range scenarios {
		if planpkg.ScenarioEligible(sc, position.Quantity, position.Revision) {
			out = append(out, sc)
		}
	}
	return out, position, nil
}

// invalidatePlanScenariosForPosition 在成交重放改变持仓后，把依赖旧持仓的情景写成历史。
func invalidatePlanScenariosForPosition(tx *gorm.DB, position tradePosition) error {
	var rows []models.DailyOperationPlan
	if err := tx.Where("stock_code = ? AND status IN ?", position.Code, []string{"pending", "executing"}).
		Order("id").Find(&rows).Error; err != nil {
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
				required := planpkg.ScenarioRequiresPosition(scenarios[j])
				scenarios[j].RequiresPosition = &required
			}
		}
		reason := ""
		if position.Quantity <= 0 {
			reason = "已清仓，依赖持仓的情景已自动失效"
		} else {
			reason = "持仓已变化，依赖旧持仓的情景需要重新确认"
		}
		planpkg.InvalidateScenariosForPosition(scenarios, position.Quantity, position.Revision, reason)
		raw, err := json.Marshal(scenarios)
		if err != nil {
			return err
		}
		updates := map[string]any{"scenarios": string(raw)}
		if !planpkg.AnyScenarioEligible(scenarios, position.Quantity, position.Revision) {
			now := time.Now()
			updates["status"] = "invalidated"
			updates["invalidation_reason"] = reason
			updates["invalidated_at"] = &now
		}
		if err := tx.Model(&models.DailyOperationPlan{}).Where("id = ?", rows[i].ID).Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}

// migrateLegacyPlanPositionPolicy 冻结无法证明持仓依据的旧计划情景。
// 不能把这些计划自动绑定到当前持仓，否则清仓后重新买入会让旧计划复活。
func migrateLegacyPlanPositionPolicy() error {
	if db.Dao == nil {
		return errors.New("数据库未初始化")
	}
	var rows []models.DailyOperationPlan
	if err := db.Dao.Where("status IN ?", []string{"pending", "executing"}).Find(&rows).Error; err != nil {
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
			required := planpkg.ScenarioRequiresPosition(scenarios[j])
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
		raw, err := json.Marshal(scenarios)
		if err != nil {
			return err
		}
		updates := map[string]any{"scenarios": string(raw)}
		if !planpkg.AnyScenarioEligible(scenarios, 0, 0) {
			now := time.Now()
			updates["status"] = "invalidated"
			updates["invalidation_reason"] = "升级前的计划无法确认当前持仓周期，需要重新制定"
			updates["invalidated_at"] = &now
		}
		if err := db.Dao.Model(&models.DailyOperationPlan{}).Where("id = ?", rows[i].ID).Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}

func logPositionPolicyFailure(code, stage string, err error) {
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		logger.SugaredLogger.Warnf("mobile position policy: code=%s stage=%s err=%v", code, stage, err)
	}
}

// alertRequiresPosition 用同一套保守分类识别规则备注中的持仓依赖动作。
func alertRequiresPosition(note string) bool {
	return planpkg.ScenarioRequiresPosition(models.OperationScenario{Action: note})
}

func migrateAlertPositionRequirements() error {
	var rows []priceAlert
	if err := db.Dao.Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		required := alertRequiresPosition(rows[i].Note)
		if rows[i].RequiresPosition == required {
			continue
		}
		updates := map[string]any{"requires_position": required}
		if required && rows[i].PositionRevision == nil {
			// 没有可验证持仓版本的旧卖出规则不能继续自动推送。
			updates["enabled"] = false
			updates["needs_review"] = true
		}
		if err := db.Dao.Model(&priceAlert{}).Where("id = ?", rows[i].ID).Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}
