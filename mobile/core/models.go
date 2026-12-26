package mobilecore

import "time"

// 说明：本包只把 Start/Stop/Notifier 暴露给 gomobile。
// 其余类型与 MobileApp 方法都保持非导出，避免 gomobile 为 time.Time 等
// 不支持的字段生成 Java 绑定；这些方法只由 webserver 通过反射调用。

// ---------------- 表模型（内部使用） ----------------

type priceAlert struct {
	ID               uint `gorm:"primarykey"`
	CreatedAt        time.Time
	UpdatedAt        time.Time
	StockCode        string  `gorm:"size:20;index" json:"stockCode"`
	StockName        string  `gorm:"size:50" json:"stockName"`
	Market           string  `gorm:"size:10" json:"market"`
	Direction        string  `gorm:"size:10" json:"direction"`
	Price            float64 `json:"price"`
	Note             string  `gorm:"size:200" json:"note"`
	Source           string  `gorm:"size:10" json:"source"`
	Enabled          bool    `gorm:"index" json:"enabled"`
	Mode             string
	Phase            string
	MinVolumeRatio   float64
	BookSide         string
	MinBookBias      float64
	NeedsReview      bool
	Revision         int64 `gorm:"not null;default:1"`
	PositionRevision *int64
	RequiresPosition bool
	StrategyState    string
	InitialNotify    bool
	LastState        string     `gorm:"size:10;default:unknown" json:"lastState"`
	LastTriggeredAt  *time.Time `json:"lastTriggeredAt"`
	TriggerCount     int        `gorm:"default:0" json:"triggerCount"`
}

func (priceAlert) TableName() string { return "mobile_price_alert" }

type priceAlertEvent struct {
	ID           uint `gorm:"primarykey"`
	CreatedAt    time.Time
	AlertID      uint    `gorm:"index" json:"alertId"`
	StockCode    string  `gorm:"size:20;index" json:"stockCode"`
	StockName    string  `gorm:"size:50" json:"stockName"`
	Price        float64 `json:"price"`
	Threshold    float64 `json:"threshold"`
	Direction    string  `gorm:"size:10" json:"direction"`
	Mode         string
	Batch        string `gorm:"index"`
	RuleRevision int64
	Evidence     string
	RuleSnapshot string    `gorm:"type:text"` // 触发时的完整规则快照，不随规则修改变化
	TriggeredAt  time.Time `gorm:"index" json:"triggeredAt"`
	NotifyResult string    `gorm:"size:32" json:"notifyResult,omitempty"`
}

func (priceAlertEvent) TableName() string { return "mobile_price_alert_event" }

type analysisAlertBasis struct {
	ChatID           string `gorm:"primaryKey"`
	PositionRevision int64
}

func (analysisAlertBasis) TableName() string { return "mobile_analysis_alert_basis" }

type mobileSettings struct {
	ID                uint `gorm:"primarykey"`
	DefaultAIConfigID int64
	DefaultPromptID   int64
	AutoExtractAlerts bool
	PollIntervalSec   int
	EnableTools       bool
	Thinking          bool
	PushEnabled       bool
	NewsContext       bool   `gorm:"not null;default:true"`
	TradeFeeRate      string `gorm:"not null;default:''"`
	TradeFeeRulesJSON string `gorm:"not null;default:''"`
}

func (mobileSettings) TableName() string { return "mobile_settings" }

// ---------------- 前端 DTO ----------------

type watchItem struct {
	Code          string  `json:"code"`
	Name          string  `json:"name"`
	Market        string  `json:"market"`
	Price         float64 `json:"price"`
	ChangeAmount  float64 `json:"changeAmount"`
	ChangePercent float64 `json:"changePercent"`
	CostPrice     float64 `json:"costPrice"`
	Volume        int64   `json:"volume"`
	ProfitAmount  float64 `json:"profitAmount"`
	ProfitPercent float64 `json:"profitPercent"`
	HasQuote      bool    `json:"hasQuote"`
	Followed      bool    `json:"followed"`
	QuoteTime     string  `json:"quoteTime"`
}

type stockBasicDTO struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Symbol string `json:"symbol"`
	Market string `json:"market"`
}

type alertSaveResult struct {
	Index   int    `json:"index"`
	Status  string `json:"status"`
	ID      int64  `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
}

type alertDTO struct {
	ID               int64   `json:"id"`
	Code             string  `json:"code"`
	Name             string  `json:"name"`
	Market           string  `json:"market"`
	Direction        string  `json:"direction"`
	Price            float64 `json:"price"`
	Note             string  `json:"note"`
	Source           string  `json:"source"`
	Enabled          bool    `json:"enabled"`
	Mode             string  `json:"mode"`
	Phase            string  `json:"phase"`
	MinVolumeRatio   float64 `json:"minVolumeRatio"`
	BookSide         string  `json:"bookSide"`
	MinBookBias      float64 `json:"minBookBias"`
	NeedsReview      bool    `json:"needsReview"`
	Status           string  `json:"status"`
	Reason           string  `json:"reason"`
	PositionRevision *int64  `json:"positionRevision"`
	UsePosition      bool    `json:"usePosition"`
	RequiresPosition bool    `json:"requiresPosition,omitempty"`
	LastState        string  `json:"lastState"`
	LastTriggeredAt  string  `json:"lastTriggeredAt"`
	TriggerCount     int64   `json:"triggerCount"`
	CreatedAt        string  `json:"createdAt"`
}

type alertEventDTO struct {
	ID            int64                `json:"id"`
	AlertID       int64                `json:"alertId"`
	Code          string               `json:"code"`
	Name          string               `json:"name"`
	Price         float64              `json:"price"`
	Threshold     float64              `json:"threshold"`
	Direction     string               `json:"direction"`
	Mode          string               `json:"mode"`
	Evidence      *alertEvidence       `json:"evidence,omitempty"`
	TriggeredAt   string               `json:"triggeredAt"`
	CurrentStatus string               `json:"currentStatus,omitempty"`
	RuleState     string               `json:"ruleState,omitempty"`
	Batch         string               `json:"batch,omitempty"`
	NotifyResult  string               `json:"notifyResult,omitempty"`
	RuleSnapshot  *triggerRuleSnapshot `json:"ruleSnapshot,omitempty"`
}

type triggerRuleSnapshot struct {
	AlertID           uint    `json:"alertId"`
	Revision          int64   `json:"revision"`
	StockCode         string  `json:"stockCode"`
	StockName         string  `json:"stockName"`
	Note              string  `json:"note,omitempty"`
	Source            string  `json:"source,omitempty"`
	Direction         string  `json:"direction"`
	Threshold         float64 `json:"threshold"`
	Mode              string  `json:"mode,omitempty"`
	Phase             string  `json:"phase,omitempty"`
	MinVolumeRatio    float64 `json:"minVolumeRatio,omitempty"`
	BookSide          string  `json:"bookSide,omitempty"`
	MinBookBias       float64 `json:"minBookBias,omitempty"`
	RequiresPosition  bool    `json:"requiresPosition,omitempty"`
	PositionRevision  *int64  `json:"positionRevision,omitempty"`
	TriggerConclusion string  `json:"triggerConclusion,omitempty"`
	TriggerReason     string  `json:"triggerReason,omitempty"`
}

type alertSuggestionDTO struct {
	Code             string  `json:"code"`
	Name             string  `json:"name"`
	Direction        string  `json:"direction"`
	Price            float64 `json:"price"`
	Note             string  `json:"note"`
	Mode             string  `json:"mode"`
	Phase            string  `json:"phase"`
	MinVolumeRatio   float64 `json:"minVolumeRatio"`
	BookSide         string  `json:"bookSide"`
	MinBookBias      float64 `json:"minBookBias"`
	Valid            bool    `json:"valid"`
	Reason           string  `json:"reason"`
	PositionRevision *int64  `json:"positionRevision"`
	RequiresPosition bool    `json:"requiresPosition,omitempty"`
}

type analysisDTO struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	Content   string `json:"content"`
	Question  string `json:"question"`
	ModelName string `json:"modelName"`
	ChatID    string `json:"chatId"`
	CreatedAt string `json:"createdAt"`
}

type stockDetailDTO struct {
	Item     watchItem    `json:"item"`
	Alerts   []alertDTO   `json:"alerts"`
	Analysis *analysisDTO `json:"analysis,omitempty"`
}

type aiConfigDTO struct {
	ID               int64   `json:"id"`
	Name             string  `json:"name"`
	BaseURL          string  `json:"baseUrl"`
	APIKey           string  `json:"apiKey"`
	ModelName        string  `json:"modelName"`
	ModelType        string  `json:"modelType"`
	MaxTokens        int     `json:"maxTokens"`
	ContextWindow    int     `json:"contextWindow"`
	Temperature      float64 `json:"temperature"`
	TimeOut          int     `json:"timeOut"`
	HTTPProxy        string  `json:"httpProxy"`
	HTTPProxyEnabled bool    `json:"httpProxyEnabled"`
	ExtraHeaders     string  `json:"extraHeaders"`
	Thinking         bool    `json:"thinking"`
	SupportVision    bool    `json:"supportVision"`
}

type aiModelInfoDTO struct {
	ModelName     string `json:"modelName"`
	MaxTokens     int    `json:"maxTokens"`
	ContextWindow int    `json:"contextWindow"`
	Source        string `json:"source"`
}

type promptDTO struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Type    string `json:"type"`
}

type mobileSettingsDTO struct {
	DefaultAIConfigID int64         `json:"defaultAiConfigId"`
	DefaultPromptID   int64         `json:"defaultPromptId"`
	AutoExtractAlerts bool          `json:"autoExtractAlerts"`
	PollIntervalSec   int           `json:"pollIntervalSec"`
	EnableTools       bool          `json:"enableTools"`
	Thinking          bool          `json:"thinking"`
	PushEnabled       bool          `json:"pushEnabled"`
	NewsContext       bool          `json:"newsContext"`
	TradeFeeRate      string        `json:"tradeFeeRate"`
	TradeFeeRules     tradeFeeRules `json:"tradeFeeRules"`
}

type tradeFeeRule struct {
	Mode       string `json:"mode"`
	Rate       string `json:"rate"`
	Commission string `json:"commission"`
	Minimum    string `json:"minimum"`
}

type tradeFeeRules struct {
	Buy  tradeFeeRule `json:"buy"`
	Sell tradeFeeRule `json:"sell"`
}

type versionDTO struct {
	Version string `json:"version"`
	Build   string `json:"build"`
}
