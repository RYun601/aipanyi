package mobilecore

import (
	"encoding/json"
	"strings"
	"testing"

	"aipanyi/backend/models"
)

func TestExtractJSONObjectFromCodeFence(t *testing.T) {
	got := extractJSONObject("```json\n{\"a\":1}\n```")
	if got != "{\"a\":1}" {
		t.Fatalf("got %q", got)
	}
	got = extractJSONObject("前置说明 {\"a\":2} 后置说明")
	if got != "{\"a\":2}" {
		t.Fatalf("got %q", got)
	}
}

func TestParsePlanExtraction(t *testing.T) {
	raw := "```json\n" +
		`{"summary":"破位清仓","overallJudgment":"偏空","riskWarning":"高波动",` +
		`"scenarios":[{"title":"破位","condition":"跌破 38.68","actionType":"stop_loss","action":"清仓剩余","position":"全部","stopLossPriceNum":38.68}],` +
		`"discipline":[{"principle":"纪律","detail":"执行"}]}` + "\n```"
	result, err := parsePlanExtraction(raw)
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary != "破位清仓" || len(result.Scenarios) != 1 || len(result.Discipline) != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
	cleaned := sanitizePlanScenarios(result.Scenarios)
	if len(cleaned) != 1 || cleaned[0].StopLossPriceNum != 38.68 {
		t.Fatalf("unexpected sanitized scenarios: %+v", cleaned)
	}
}

func TestSanitizePlanScenariosDropsEmptyAndNegative(t *testing.T) {
	out := sanitizePlanScenarios([]models.OperationScenario{
		{Title: "ok", Action: "减仓", StopLossPriceNum: -1, TriggerPriceMin: -2, Target1Min: -3},
		{Title: "", Action: ""},
	})
	if len(out) != 1 {
		t.Fatalf("expected 1 scenario, got %+v", out)
	}
	if out[0].StopLossPriceNum != 0 || out[0].TriggerPriceMin != 0 || out[0].Target1Min != 0 {
		t.Fatalf("negative prices must be zeroed: %+v", out[0])
	}
}

func TestSanitizePlanScenariosClearsReusedStopLossOnNonProtectiveScenarios(t *testing.T) {
	out := sanitizePlanScenarios([]models.OperationScenario{
		{Title: "持有观察", ActionType: "observe", Action: "持有200股观察，不加仓", StopLossPriceNum: 8.9, Target1Min: 9.2},
		{Title: "回踩买入", ActionType: "buy", Action: "回踩买入100股", StopLossPriceNum: 8.9},
		{Title: "破位清仓", ActionType: "stop_loss", Action: "清仓剩余", StopLossPriceNum: 8.9},
		{Title: "支撑减仓", ActionType: "reduce", Action: "减仓100股", StopLossPriceNum: 8.8},
	})
	if len(out) != 4 {
		t.Fatalf("expected 4 scenarios, got %+v", out)
	}
	if out[0].StopLossPriceNum != 0 || out[1].StopLossPriceNum != 0 {
		t.Fatalf("observe/buy scenario kept a reused stop loss: %+v", out[:2])
	}
	if out[2].StopLossPriceNum != 8.9 || out[3].StopLossPriceNum != 8.8 {
		t.Fatalf("protective scenarios lost their own stop loss: %+v", out[2:])
	}
}

func TestPlanNotificationText(t *testing.T) {
	plan := models.DailyOperationPlan{ID: 12, StockName: "赛力斯", PlanDate: "2026-11-27"}
	scenario := models.OperationScenario{Title: "破位", Action: "清仓剩余"}
	title, body := planNotificationText(plan, scenario, "stop_loss", 38.6)
	if !strings.Contains(title, "计划止损") || !strings.Contains(title, "赛力斯") {
		t.Fatalf("unexpected title: %s", title)
	}
	for _, want := range []string{"现价 38.60", "破位", "清仓剩余", "计划 #12", "尚未记录成交"} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q: %s", want, body)
		}
	}
}

func TestPlanExtractionResultRoundTripsAsJSON(t *testing.T) {
	dto := planDTO{
		StockCode: "sh601127",
		Scenarios: []models.OperationScenario{{Title: "破位", StopLossPriceNum: 38.68}},
	}
	raw, err := json.Marshal(dto)
	if err != nil {
		t.Fatal(err)
	}
	var back planDTO
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Scenarios) != 1 || back.Scenarios[0].StopLossPriceNum != 38.68 {
		t.Fatalf("round trip lost scenarios: %+v", back)
	}
}
