// Package analysismemory 把「上一次分析 + 之后的成交/行情 + 当前计划」整理成一段事实块。
//
// 移动端轻量分析和桌面端 AI 分析在调用模型前注入这段内容，让模型能核对上一次的
// 结论和计划，而不是每次从零开始。这里只做事实整理，不做交易决策。
package analysismemory

import (
	"fmt"
	"strings"
	"time"
)

// Rules 是追加到 system prompt 的核对规则。按产品要求只提示，不强制交易。
const Rules = `【历史核对规则】
每次回答前，先核对用户消息中「上一次分析与计划核对」列出的事实：
1. 明确指出上一次给出的关键价位/动作是否已经触发（以收盘价或现价为准），以及用户是否已经按计划操作（以成交记录为准）。
2. 若当前仍有效的计划已触发但成交记录里没有对应操作，必须指出「已触发未执行」；已失效的历史计划不能再当作有效计划，不能据其建议减仓、清仓、加仓或止损。
3. 若本次结论与上一次的方向或关键价位不同，必须给出新的依据（价格、量能、消息或持仓变化），并说明原计划为何失效；不得无理由反向。
4. 若没有上一次分析，就按当前数据正常分析。`

const (
	maxAnalysisRunes = 1200
	maxQuestionRunes = 300
	maxTradesShown   = 10
	maxKlinesShown   = 8
	maxAlertsShown   = 8
	maxPlansShown    = 3
)

// Trade 是一笔已记录的成交。
type Trade struct {
	At       time.Time
	Side     string // 买入 / 卖出
	Price    float64
	Quantity int64
}

// Alert 是一条价格提醒/策略规则（移动端）。
type Alert struct {
	ID              uint
	Mode            string // price / strategy
	Direction       string // above / below
	Price           float64
	Phase           string // intraday / close
	Enabled         bool
	NeedsReview     bool
	TriggerCount    int
	LastTriggeredAt *time.Time
	Note            string
}

// Scenario 是交易计划中的一个情景（桌面「每日操作计划」，移动端沿用同一模型）。
type Scenario struct {
	Title              string
	Condition          string
	ActionType         string
	Action             string
	Position           string
	TriggerPriceMin    float64
	TriggerPriceMax    float64
	StopLossPriceNum   float64
	Target1Min         float64
	Target1Max         float64
	Target2Min         float64
	Target2Max         float64
	RequiresPosition   bool
	InvalidationReason string
}

// Plan 是一份交易计划。
type Plan struct {
	ID                 uint
	PlanDate           string
	PlanEnd            string
	Status             string
	Summary            string
	InvalidationReason string
	// Scenarios 是该计划的情景列表。
	Scenarios []Scenario
}

// PlanEvent 是计划触发记录。
type PlanEvent struct {
	PlanID        uint
	ScenarioTitle string
	Type          string // stop_loss / trigger / target1 / target2
	At            time.Time
	Price         float64
}

// Analysis 是上一次保存的分析。
type Analysis struct {
	At       time.Time
	Model    string
	Question string
	Content  string
}

// Kline 是一根日 K。
type Kline struct {
	Date  string
	Close string
	High  string
	Low   string
}

// Input 是事实块的输入。平台各自负责从自己的数据库/行情接口取数。
type Input struct {
	StockCode string
	StockName string
	Now       time.Time

	Last   *Analysis
	Trades []Trade
	Alerts []Alert
	Plans  []Plan
	Events []PlanEvent

	Cost     float64
	Quantity int64
	// PositionKnown 表示调用方提供了权威持仓事实（即使数量为 0）。
	PositionKnown bool
	// PositionNote 说明成本口径变化等原因，例如「卖出后按剩余持仓重算净成本」。
	PositionNote string

	// LatestClose 是最近一个交易日的收盘价（用于程序核对计划价位）。
	// 为 0 时从 Klines 最后一条解析。
	LatestClose float64
	// Klines 按时间升序排列，最后一条为最近交易日；只用于展示「上一次分析之后」的行情。
	Klines []Kline
}

// Build 生成注入提示词的历史核对块；没有可核对的事实返回空串。
func Build(in Input) string {
	if in.Last == nil && len(in.Trades) == 0 && len(in.Alerts) == 0 && len(in.Plans) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("## 上一次分析与计划核对（本机数据库事实）\n")
	if !in.Now.IsZero() {
		b.WriteString("- 记录时间：" + in.Now.Format("2006-01-02 15:04") + "\n")
	}
	if in.StockName != "" || in.StockCode != "" {
		b.WriteString(fmt.Sprintf("- 股票：%s（%s）\n", orDefault(in.StockName, "未知"), in.StockCode))
	}

	writeLastAnalysis(&b, in.Last)
	writePosition(&b, in)
	writeTrades(&b, in)
	writeKlines(&b, in)
	writeAlerts(&b, in)
	writePlans(&b, in)

	b.WriteString("\n（以上为数据库中的事实；历史结论可能已经过时，请结合本次行情判断。）\n")
	return b.String()
}

func writeLastAnalysis(b *strings.Builder, last *Analysis) {
	if last == nil {
		b.WriteString("\n- 上一次分析：无（本次是第一次分析该股票）\n")
		return
	}
	b.WriteString(fmt.Sprintf("\n- 上一次分析：%s（模型：%s）\n",
		last.At.Format("2006-01-02 15:04"), orDefault(last.Model, "未知")))
	if q := trimRunes(strings.TrimSpace(last.Question), maxQuestionRunes); q != "" {
		b.WriteString("  - 当时的问题/数据（节选）：" + oneLine(q) + "\n")
	}
	if c := trimRunes(strings.TrimSpace(last.Content), maxAnalysisRunes); c != "" {
		b.WriteString("  - 当时的结论（节选，可能已过时）：\n")
		b.WriteString(indent(c, "    ") + "\n")
	}
}

func writePosition(b *strings.Builder, in Input) {
	if !in.PositionKnown && in.Quantity <= 0 && in.Cost <= 0 {
		return
	}
	if in.PositionKnown && in.Quantity <= 0 {
		b.WriteString("\n- 当前持仓：0 股（已清仓，不能按持仓状态给出卖出、减仓、清仓、止盈、止损或加仓建议）\n")
		return
	}
	b.WriteString(fmt.Sprintf("\n- 当前持仓：%d 股；成本价 %.2f", in.Quantity, in.Cost))
	if in.PositionNote != "" {
		b.WriteString("（" + in.PositionNote + "）")
	}
	b.WriteString("\n")
}

func writeTrades(b *strings.Builder, in Input) {
	b.WriteString("\n- 上一次分析之后的成交：")
	if len(in.Trades) == 0 {
		b.WriteString("无\n")
		return
	}
	b.WriteString("\n")
	for i, t := range in.Trades {
		if i >= maxTradesShown {
			break
		}
		b.WriteString(fmt.Sprintf("  - %s %s %d 股 @ %.2f\n",
			t.At.Format("2006-01-02 15:04"), orDefault(t.Side, "成交"), t.Quantity, t.Price))
	}
	if len(in.Trades) > maxTradesShown {
		b.WriteString(fmt.Sprintf("  - …另有 %d 笔未列出\n", len(in.Trades)-maxTradesShown))
	}
}

func writeKlines(b *strings.Builder, in Input) {
	if in.Last == nil || len(in.Klines) == 0 {
		return
	}
	b.WriteString("\n- 上一次分析之后的日 K（最近 " + fmt.Sprint(minInt(len(in.Klines), maxKlinesShown)) + " 根）：\n")
	b.WriteString("  |日期|收盘|最高|最低|\n  |---|---|---|---|\n")
	for i, k := range in.Klines {
		if i >= maxKlinesShown {
			break
		}
		b.WriteString(fmt.Sprintf("  |%s|%s|%s|%s|\n", k.Date, orDefault(k.Close, "—"), orDefault(k.High, "—"), orDefault(k.Low, "—")))
	}
}

func writeAlerts(b *strings.Builder, in Input) {
	if len(in.Alerts) == 0 {
		return
	}
	b.WriteString("\n- 该股最近的提醒/规则：\n")
	for i, a := range in.Alerts {
		if i >= maxAlertsShown {
			break
		}
		state := "已启用"
		if a.NeedsReview {
			state = "待复核（已停用）"
		} else if !a.Enabled {
			state = "已停用"
		}
		line := fmt.Sprintf("  - #%d %s %s", a.ID, directionText(a.Direction), priceText(a.Price))
		if a.Phase == "close" {
			line += "（收盘确认）"
		}
		if a.Mode == "strategy" {
			line += "（策略）"
		}
		line += "；" + state
		if a.TriggerCount > 0 {
			line += fmt.Sprintf("；已触发 %d 次", a.TriggerCount)
			if a.LastTriggeredAt != nil {
				line += "，最近 " + a.LastTriggeredAt.Format("2006-01-02 15:04")
			}
		} else {
			line += "；未触发"
		}
		if n := trimRunes(strings.TrimSpace(a.Note), 80); n != "" {
			line += "；" + oneLine(n)
		}
		b.WriteString(line + "\n")
	}
}

func writePlans(b *strings.Builder, in Input) {
	if len(in.Plans) == 0 {
		return
	}
	var currentPlans, historicalPlans []Plan
	for _, p := range in.Plans {
		if p.Status == "pending" || p.Status == "executing" {
			currentPlans = append(currentPlans, p)
		} else {
			historicalPlans = append(historicalPlans, p)
		}
	}
	latestClose, haveClose := in.LatestClose, in.LatestClose > 0
	if !haveClose {
		latestClose, haveClose = latestCloseFromKlines(in.Klines)
	}
	if len(currentPlans) > 0 {
		b.WriteString("\n- 当前仍有效的交易计划：\n")
		writePlanList(b, currentPlans, in, latestClose, haveClose)
	}
	if len(historicalPlans) > 0 {
		b.WriteString("\n- 历史交易计划（已失效，仅作历史记录，禁止作为当前可执行方案）：\n")
		writePlanList(b, historicalPlans, in, latestClose, haveClose)
	}
}

func writePlanList(b *strings.Builder, plans []Plan, in Input, latestClose float64, haveClose bool) {
	for i, p := range plans {
		if i >= maxPlansShown {
			break
		}
		head := fmt.Sprintf("  - 计划 #%d", p.ID)
		if p.PlanDate != "" {
			head += "（" + p.PlanDate
			if p.PlanEnd != "" && p.PlanEnd != p.PlanDate {
				head += " 至 " + p.PlanEnd
			}
			head += "）"
		}
		head += "；状态：" + orDefault(p.Status, "未知")
		if p.InvalidationReason != "" {
			head += "（" + p.InvalidationReason + "）"
		}
		if s := trimRunes(strings.TrimSpace(p.Summary), 120); s != "" {
			head += "；" + oneLine(s)
		}
		b.WriteString(head + "\n")
		for j, sc := range p.Scenarios {
			line := fmt.Sprintf("    - 情景%d", j+1)
			if sc.Title != "" {
				line += " " + sc.Title
			}
			if sc.Action != "" {
				line += "；动作：" + sc.Action
			}
			if sc.Position != "" {
				line += "；仓位：" + sc.Position
			}
			if sc.InvalidationReason != "" {
				line += "；已失效：" + sc.InvalidationReason
			}
			if facts := scenarioFacts(sc, latestClose, haveClose); facts != "" {
				line += "；" + facts
			}
			b.WriteString(line + "\n")
		}
		for _, ev := range in.Events {
			if ev.PlanID != p.ID {
				continue
			}
			b.WriteString(fmt.Sprintf("    - 触发记录：%s %s @%.2f", ev.At.Format("2006-01-02 15:04"), eventText(ev.Type), ev.Price))
			if ev.ScenarioTitle != "" {
				b.WriteString("（" + ev.ScenarioTitle + "）")
			}
			b.WriteString("\n")
		}
		if fact := executionFact(in, p.ID); fact != "" {
			b.WriteString("    - 执行核对（程序计算）：" + fact + "\n")
		}
	}
}

// executionFact 用成交记录核对计划触发后是否有对应操作。
// 只做事实提示，不判断对错；止损/目标视为卖出方向，情景触发视为买入方向。
func executionFact(in Input, planID uint) string {
	var latest *PlanEvent
	for i := range in.Events {
		ev := &in.Events[i]
		if ev.PlanID != planID {
			continue
		}
		if latest == nil || ev.At.After(latest.At) {
			latest = ev
		}
	}
	if latest == nil {
		return ""
	}
	wantSide := "卖出"
	if latest.Type == "trigger" {
		wantSide = "买入"
	}
	for _, trade := range in.Trades {
		if !trade.At.After(latest.At) {
			continue
		}
		if strings.Contains(trade.Side, wantSide) {
			return fmt.Sprintf("触发后已有成交：%s %s %d 股 @%.2f",
				trade.At.Format("2006-01-02 15:04"), trade.Side, trade.Quantity, trade.Price)
		}
	}
	return fmt.Sprintf("触发后未见%s成交，可能未执行（触发时间 %s，类型 %s）",
		wantSide, latest.At.Format("2006-01-02 15:04"), eventText(latest.Type))
}

// scenarioFacts 用最近收盘价核对计划情景，属于程序计算，不依赖模型。
func scenarioFacts(sc Scenario, close float64, haveClose bool) string {
	if !haveClose {
		return ""
	}
	var facts []string
	if sc.StopLossPriceNum > 0 {
		if close <= sc.StopLossPriceNum {
			facts = append(facts, fmt.Sprintf("止损价 %.2f 已被最近收盘 %.2f 跌破", sc.StopLossPriceNum, close))
		} else {
			facts = append(facts, fmt.Sprintf("止损价 %.2f 未跌破（最近收盘 %.2f）", sc.StopLossPriceNum, close))
		}
	}
	if sc.TriggerPriceMin > 0 && sc.TriggerPriceMax > 0 {
		if close >= sc.TriggerPriceMin && close <= sc.TriggerPriceMax {
			facts = append(facts, fmt.Sprintf("最近收盘 %.2f 已进入触发区间 %.2f–%.2f", close, sc.TriggerPriceMin, sc.TriggerPriceMax))
		} else {
			facts = append(facts, fmt.Sprintf("最近收盘 %.2f 未进入触发区间 %.2f–%.2f", close, sc.TriggerPriceMin, sc.TriggerPriceMax))
		}
	}
	if sc.Target1Min > 0 && close >= sc.Target1Min {
		facts = append(facts, fmt.Sprintf("最近收盘 %.2f 已达第一目标 %.2f", close, sc.Target1Min))
	}
	if sc.Target2Min > 0 && close >= sc.Target2Min {
		facts = append(facts, fmt.Sprintf("最近收盘 %.2f 已达第二目标 %.2f", close, sc.Target2Min))
	}
	return strings.Join(facts, "；")
}

func latestCloseFromKlines(klines []Kline) (float64, bool) {
	for i := len(klines) - 1; i >= 0; i-- {
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(klines[i].Close), "%f", &f); err == nil && f > 0 {
			return f, true
		}
	}
	return 0, false
}

func directionText(direction string) string {
	switch direction {
	case "below":
		return "跌破"
	case "above":
		return "突破"
	default:
		return "触价"
	}
}

func priceText(price float64) string {
	return fmt.Sprintf("%.2f", price)
}

func eventText(eventType string) string {
	switch eventType {
	case "stop_loss":
		return "止损触发"
	case "trigger":
		return "情景触发"
	case "target1":
		return "第一目标达成"
	case "target2":
		return "第二目标达成"
	default:
		return "触发"
	}
}

func orDefault(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

func trimRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…（已截断）"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
