package mobilecore

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"aipanyi/backend/data"
	"aipanyi/backend/db"
	"aipanyi/backend/logger"
	"aipanyi/backend/marketcal"
	"aipanyi/backend/models"
	planpkg "aipanyi/backend/plans"
)

// lenActivePlans 返回指定时刻仍有效的启用计划数量，用于常驻通知与状态页展示。
func lenActivePlans(at time.Time) int {
	if db.Dao == nil {
		return 0
	}
	rows, err := planpkg.ActivePlans(db.Dao, at)
	if err != nil {
		return 0
	}
	return len(rows)
}

type planAlertCandidate struct {
	scenarioIndex int
	scenario      models.OperationScenario
	alertType     string
}

func planAlertTypeRank(alertType string) int {
	switch alertType {
	case planpkg.AlertStopLoss:
		return 4
	case planpkg.AlertTrigger:
		return 3
	case planpkg.AlertTarget2:
		return 2
	case planpkg.AlertTarget1:
		return 1
	default:
		return 0
	}
}

func planScenarioActionRank(actionType string) int {
	switch strings.ToLower(strings.TrimSpace(actionType)) {
	case "clear", "stop_loss":
		return 4
	case "reduce", "sell", "take_profit":
		return 3
	case "buy", "add", "add_position":
		return 2
	default:
		return 1
	}
}

// orderPlanAlertCandidates 把同一计划同一轮命中的多个情景按严重程度排序：
// 止损 > 情景触发 > 第二目标 > 第一目标；同类型优先清仓/止损动作，再按情景序号。
func orderPlanAlertCandidates(candidates []planAlertCandidate) {
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if ra, rb := planAlertTypeRank(a.alertType), planAlertTypeRank(b.alertType); ra != rb {
			return ra > rb
		}
		if sa, sb := planScenarioActionRank(a.scenario.ActionType), planScenarioActionRank(b.scenario.ActionType); sa != sb {
			return sa > sb
		}
		return a.scenarioIndex < b.scenarioIndex
	})
}

// planMonitor 在后台服务运行期间检查交易计划的量化情景，触发后写事件并通知。
// 与桌面端 MonitorDailyOperationPlan 共用 backend/plans 的判定口径。
type planMonitor struct {
	interval  func() time.Duration
	now       func() time.Time
	quotes    func(ctx context.Context, codes []string) (map[string]data.StockInfo, error)
	isTrading func(ctx context.Context, market string, at time.Time) bool
}

func newPlanMonitor() *planMonitor {
	return &planMonitor{
		interval:  monitorPollInterval,
		now:       time.Now,
		quotes:    getQuotesContext,
		isTrading: marketcal.IsMonitorTradingTime,
	}
}

func (m *planMonitor) run(ctx context.Context) {
	for ctx.Err() == nil {
		started := time.Now()
		m.tick(ctx)
		wait := m.interval()
		if elapsed := time.Since(started); elapsed < wait {
			wait -= elapsed
		} else {
			wait = 5 * time.Second
		}
		if wait < 5*time.Second {
			wait = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (m *planMonitor) tick(ctx context.Context) {
	now := m.now()
	rows, err := planpkg.ActivePlans(db.Dao, now)
	if err != nil {
		logger.SugaredLogger.Warnf("mobile plan monitor: list plans failed: %v", err)
		return
	}
	if len(rows) == 0 {
		return
	}

	open := make(map[string]bool)
	byCode := make(map[string][]models.DailyOperationPlan)
	codes := make([]string, 0, len(rows))
	for _, plan := range rows {
		market := marketOf(plan.StockCode)
		isOpen, ok := open[market]
		if !ok {
			isOpen = m.isTrading(ctx, market, now)
			open[market] = isOpen
		}
		if !isOpen {
			continue
		}
		if _, exists := byCode[plan.StockCode]; !exists {
			codes = append(codes, plan.StockCode)
		}
		byCode[plan.StockCode] = append(byCode[plan.StockCode], plan)
	}
	if len(codes) == 0 {
		return
	}

	quotes, err := m.quotes(ctx, codes)
	if err != nil {
		logger.SugaredLogger.Warnf("mobile plan monitor: quotes failed: %v", err)
		return
	}
	for code, plans := range byCode {
		price := parsePrice(quotes[code].Price)
		if price <= 0 {
			continue
		}
		position, err := readTradePosition(db.Dao, code)
		if err != nil {
			logger.SugaredLogger.Warnf("mobile plan monitor: read position failed: %v", err)
			continue
		}
		for _, plan := range plans {
			var scenarios []models.OperationScenario
			if err := json.Unmarshal([]byte(plan.Scenarios), &scenarios); err != nil || len(scenarios) == 0 {
				continue
			}
			var candidates []planAlertCandidate
			for idx, scenario := range scenarios {
				if !planpkg.ScenarioEligible(scenario, position.Quantity, position.Revision) {
					continue
				}
				for _, alertType := range planpkg.Matches(scenario, price) {
					candidates = append(candidates, planAlertCandidate{scenarioIndex: idx, scenario: scenario, alertType: alertType})
				}
			}
			if len(candidates) == 0 {
				continue
			}
			orderPlanAlertCandidates(candidates)
			// 同一计划同一轮只取最需要关注的一个情景；即使它今天已经记录过，也不退而推送
			// 同一类型的次要情景，避免跳空/破位时一轮刷多条或后续每轮补发。
			cand := candidates[0]
			event, created, err := planpkg.RecordEventWithScenario(db.Dao, plan, cand.scenarioIndex, cand.scenario, cand.alertType, price, now)
			if err != nil {
				logger.SugaredLogger.Warnf("mobile plan monitor: record event failed: %v", err)
				continue
			}
			if !created {
				continue
			}
			title, body := planNotificationText(plan, cand.scenario, cand.alertType, price)
			payload := triggerNotificationPayload("plan", event.ID, plan.StockCode)
			status := notifyDevice(title, body, payload)
			if err := planpkg.MarkEventNotifyResult(db.Dao, event.ID, status); err != nil {
				logger.SugaredLogger.Warnf("mobile plan trigger: record notify result failed event=%d: %v", event.ID, err)
			}
			logger.SugaredLogger.Infof(
				"mobile plan trigger: plan=%d code=%s scenario=%d type=%s price=%.2f matched=%d notify=%s",
				plan.ID, code, cand.scenarioIndex, cand.alertType, price, len(candidates), status,
			)
		}
	}
}

func planNotificationText(plan models.DailyOperationPlan, scenario models.OperationScenario, alertType string, price float64) (string, string) {
	label := "计划触发"
	switch alertType {
	case planpkg.AlertStopLoss:
		label = "计划止损"
	case planpkg.AlertTarget1:
		label = "计划第一目标"
	case planpkg.AlertTarget2:
		label = "计划第二目标"
	}
	name := plan.StockName
	if name == "" {
		name = stockDisplayName(plan.StockCode)
	}
	title := fmt.Sprintf("【%s】%s", label, name)
	scenarioText := scenario.Title
	if scenarioText == "" {
		scenarioText = scenario.Condition
	}
	action := scenario.Action
	if action == "" {
		action = "按计划执行"
	}
	body := fmt.Sprintf("现价 %.2f；%s；动作：%s；计划 #%d（%s）。尚未记录成交，请核对。",
		price, scenarioText, action, plan.ID, plan.PlanDate)
	return title, body
}
