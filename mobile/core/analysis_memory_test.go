package mobilecore

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aipanyi/backend/data"
	"aipanyi/backend/db"
	"aipanyi/backend/models"
)

func TestBuildAnalysisMemoryBlockFromLocalState(t *testing.T) {
	db.InitWithOptions(filepath.Join(t.TempDir(), "analysis-memory.db"), db.MobileOptions())
	conn, err := db.Dao.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Dao.AutoMigrate(
		&models.AIResponseResult{},
		&priceAlert{},
		&data.FollowedStock{},
		&tradeEntry{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	lastAt := time.Date(2026, 11, 27, 10, 47, 0, 0, time.Local)
	tradeAt := time.Date(2026, 11, 27, 11, 50, 0, 0, time.Local)
	if err := db.Dao.Create(&models.AIResponseResult{
		CreatedAt: lastAt,
		ChatId:    "chat-1",
		ModelName: "deepseek-flash",
		StockCode: "sh601127",
		StockName: "赛力斯",
		Question:  "连续下跌，是不是该清仓了",
		Content:   "结论：不建议情绪化清仓；跌破 38.68 清仓剩余。",
	}).Error; err != nil {
		t.Fatalf("create analysis: %v", err)
	}
	if err := db.Dao.Create(&tradeEntry{
		CreatedAt: tradeAt,
		Code:      "sh601127",
		RequestID: "req-memory-1",
		Kind:      "fill",
		At:        tradeAt,
		Side:      "sell",
		Quantity:  200,
		Price:     425000,
	}).Error; err != nil {
		t.Fatalf("create trade: %v", err)
	}
	if err := db.Dao.Create(&data.FollowedStock{
		StockCode: "sh601127",
		Name:      "赛力斯",
		CostPrice: 185.21,
		Volume:    500,
	}).Error; err != nil {
		t.Fatalf("create followed stock: %v", err)
	}
	if err := db.Dao.Create(&priceAlert{
		StockCode:   "sh601127",
		StockName:   "赛力斯",
		Direction:   "below",
		Price:       38.68,
		Mode:        "strategy",
		Phase:       "intraday",
		Enabled:     false,
		NeedsReview: true,
		Note:        "跌破 38.68 清仓",
	}).Error; err != nil {
		t.Fatalf("create alert: %v", err)
	}

	bars := []data.KLineData{
		{Day: "2026-11-26", Close: "39.00", High: "40.10", Low: "38.80"},
		{Day: "2026-11-27", Close: "41.14", High: "41.26", Low: "38.86"},
	}
	block := buildAnalysisMemoryBlock("sh601127", time.Now(), bars)
	if block == "" {
		t.Fatal("expected memory block, got empty")
	}
	for _, want := range []string{
		"上一次分析：2026-11-27 10:47",
		"跌破 38.68 清仓剩余",
		"上一次分析之后的成交：",
		"2026-11-27 11:50 卖出 200 股 @ 42.50",
		"当前持仓：500 股；成本价 185.21",
		"跌破 38.68",
		"待复核（已停用）",
		"|2026-11-27|41.14|41.26|38.86|",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("block missing %q:\n%s", want, block)
		}
	}
}
