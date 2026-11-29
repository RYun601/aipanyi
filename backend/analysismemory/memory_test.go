package analysismemory

import (
	"strings"
	"testing"
	"time"
)

func TestBuildReturnsEmptyWithoutAnyFact(t *testing.T) {
	if got := Build(Input{StockCode: "sh600000"}); got != "" {
		t.Fatalf("expected empty block, got %q", got)
	}
}

func TestBuildIncludesAnalysisTradesAndKlines(t *testing.T) {
	lastAt := time.Date(2026, 11, 27, 10, 47, 0, 0, time.Local)
	now := time.Date(2026, 11, 29, 22, 0, 0, 0, time.Local)
	block := Build(Input{
		StockCode: "sh601127",
		StockName: "赛力斯",
		Now:       now,
		Last: &Analysis{
			At:       lastAt,
			Model:    "deepseek-flash",
			Question: "当前价：39.43\n成本价：143.53\n持仓数量：700",
			Content:  "结论：不建议一次性清仓；跌破 38.68 清仓剩余。",
		},
		Trades: []Trade{
			{At: time.Date(2026, 11, 27, 11, 50, 0, 0, time.Local), Side: "卖出", Price: 42.5, Quantity: 200},
		},
		Cost:     185.21,
		Quantity: 500,
		Klines: []Kline{
			{Date: "2026-11-26", Close: "39.00", High: "40.10", Low: "38.80"},
			{Date: "2026-11-27", Close: "41.14", High: "41.26", Low: "38.86"},
		},
	})

	for _, want := range []string{
		"上一次分析：2026-11-27 10:47",
		"当时的问题/数据",
		"跌破 38.68 清仓剩余",
		"当前持仓：500 股；成本价 185.21",
		"2026-11-27 11:50 卖出 200 股 @ 42.50",
		"|2026-11-27|41.14|41.26|38.86|",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("block missing %q:\n%s", want, block)
		}
	}
}

func TestBuildReportsPlanTriggerFactsFromLatestClose(t *testing.T) {
	block := Build(Input{
		StockCode: "sz002594",
		StockName: "比亚迪",
		Now:       time.Date(2026, 11, 29, 22, 0, 0, 0, time.Local),
		Plans: []Plan{
			{
				ID:       12,
				PlanDate: "2026-11-27",
				Status:   "pending",
				Summary:  "跌破 73.10 清仓或大幅减仓",
				Scenarios: []Scenario{
					{Title: "破位", Action: "清仓剩余", StopLossPriceNum: 73.10},
					{Title: "反弹减仓", Action: "减仓 100 股", TriggerPriceMin: 74.45, TriggerPriceMax: 75.38},
					{Title: "目标", Action: "减仓", Target1Min: 80.32, Target1Max: 80.49},
				},
			},
		},
		Events: []PlanEvent{
			{PlanID: 12, ScenarioTitle: "破位", Type: "stop_loss", At: time.Date(2026, 11, 27, 10, 58, 0, 0, time.Local), Price: 73.0},
		},
		Klines: []Kline{
			{Date: "2026-11-26", Close: "73.62"},
			{Date: "2026-11-27", Close: "76.13"},
		},
	})

	for _, want := range []string{
		"计划 #12（2026-11-27）；状态：pending",
		"止损价 73.10 未跌破（最近收盘 76.13）",
		"最近收盘 76.13 未进入触发区间 74.45–75.38",
		"触发记录：2026-11-27 10:58 止损触发 @73.00（破位）",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("block missing %q:\n%s", want, block)
		}
	}

	crossed := Build(Input{
		StockCode: "sz002594",
		Plans: []Plan{{
			ID: 13, Status: "pending",
			Scenarios: []Scenario{{Title: "破位", StopLossPriceNum: 78.0}},
		}},
		Klines: []Kline{{Date: "2026-11-27", Close: "76.13"}},
	})
	if !strings.Contains(crossed, "止损价 78.00 已被最近收盘 76.13 跌破") {
		t.Fatalf("expected crossed stop loss fact, got:\n%s", crossed)
	}
}

func TestBuildReportsTriggeredWithoutTrade(t *testing.T) {
	eventAt := time.Date(2026, 11, 27, 10, 58, 0, 0, time.Local)
	base := Input{
		StockCode: "sh601127",
		Plans: []Plan{{
			ID: 12, PlanDate: "2026-11-27", Status: "pending",
			Scenarios: []Scenario{{Title: "破位", StopLossPriceNum: 38.68}},
		}},
		Events: []PlanEvent{{PlanID: 12, ScenarioTitle: "破位", Type: "stop_loss", At: eventAt, Price: 38.6}},
		Klines: []Kline{{Date: "2026-11-27", Close: "41.14"}},
	}
	block := Build(base)
	if !strings.Contains(block, "触发后未见卖出成交，可能未执行") {
		t.Fatalf("expected unexecuted fact, got:\n%s", block)
	}

	executed := base
	executed.Trades = []Trade{{At: eventAt.Add(time.Hour), Side: "卖出", Price: 38.5, Quantity: 200}}
	block = Build(executed)
	if !strings.Contains(block, "触发后已有成交：2026-11-27 11:58 卖出 200 股 @38.50") {
		t.Fatalf("expected executed fact, got:\n%s", block)
	}
}

func TestBuildMarksAlertState(t *testing.T) {
	triggeredAt := time.Date(2026, 11, 27, 10, 58, 0, 0, time.Local)
	block := Build(Input{
		StockCode: "sz003000",
		Alerts: []Alert{
			{ID: 218, Mode: "strategy", Direction: "below", Price: 8.6, Enabled: false, NeedsReview: true, TriggerCount: 2, LastTriggeredAt: &triggeredAt, Note: "跌破 8.60 清仓"},
			{ID: 219, Mode: "price", Direction: "above", Price: 9.04, Phase: "close", Enabled: true, TriggerCount: 0},
		},
	})
	for _, want := range []string{
		"#218 跌破 8.60（策略）；待复核（已停用）；已触发 2 次，最近 2026-11-27 10:58；跌破 8.60 清仓",
		"#219 突破 9.04（收盘确认）；已启用；未触发",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("block missing %q:\n%s", want, block)
		}
	}
}

func TestBuildTruncatesLongAnalysis(t *testing.T) {
	long := strings.Repeat("很长的分析结论。", 1000)
	block := Build(Input{
		Last: &Analysis{At: time.Now(), Content: long},
	})
	if !strings.Contains(block, "已截断") {
		t.Fatalf("expected truncation marker, got:\n%s", block)
	}
	if runes := len([]rune(block)); runes > 4000 {
		t.Fatalf("memory block too long: %d runes", runes)
	}
}

func TestBuildWithoutLastAnalysisSaysSo(t *testing.T) {
	block := Build(Input{
		Plans:  []Plan{{ID: 1, Status: "pending"}},
		Klines: []Kline{{Date: "2026-11-27", Close: "10.00"}},
	})
	if !strings.Contains(block, "上一次分析：无（本次是第一次分析该股票）") {
		t.Fatalf("missing first-analysis note:\n%s", block)
	}
}
