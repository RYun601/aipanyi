package mobilecore

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"aipanyi/backend/analysismemory"
	"aipanyi/backend/data"
	"aipanyi/backend/db"
	"aipanyi/backend/logger"
)

const (
	analysisPromptDefault  int64 = 0
	analysisPromptNeutral  int64 = -1
	analysisPromptPosition int64 = -2
)

func positionSafetyPrompt(quantity int64) string {
	if quantity <= 0 {
		return "【持仓安全状态】当前分析股票持仓数量为 0（已清仓）。不得把它当作仍持有，不得给出卖出、减仓、清仓、止盈、止损或加仓等依赖持仓的操作建议；可以给出观察或重新买入计划。"
	}
	return "【持仓安全状态】当前分析股票有持仓。除本次明确勾选的数据外，具体成本、数量和其他持仓均未授权；不要猜测未提供的信息。"
}

// analysisNewsRules 约束模型如何使用本机抓取的资讯上下文，避免把旧记忆或传闻当新闻。
const analysisNewsRules = `【资讯使用规则】
上下文中的「资讯上下文」来自本机抓取，可能不完整：
1. 涉及新闻、政策、消息时，只能引用其中列出的日期、来源和标题；没有列出的消息不要编造。
2. 用户提到的某条新闻不在上下文中时，明确回答“本机资讯源未抓到这条”，并建议重试或粘贴链接/正文，不得用训练记忆代替。
3. 政策原文以来源链接为准，区分“官方发布”和“媒体报道”，不把传闻当事实。`

const defaultAnalysisSystemPromptNeutral = `你是一位严谨的 A 股分析师，擅长基于行情和 K 线给出可执行的交易策略。
要求：
1. 只基于给定数据分析，不编造行情、财务或消息数据。
2. 本次未提供用户的成本、持仓或账户信息；不要假设用户的成本、仓位或现金。
3. 给出趋势判断、关键支撑/压力位、操作建议（买入/持有/减仓/止损）和风险提示。
4. 涉及价格时给出明确数字或区间。
5. 用中文 Markdown 输出，结构清晰。`

const defaultAnalysisSystemPromptPosition = `你是一位严谨的 A 股分析师，擅长把用户已配置的持仓成本、数量、组合权重和实时价格结合起来给出可执行的交易策略。
要求：
1. 只基于给定数据分析，不编造行情、财务或消息数据。
2. 本次只带入了用户勾选的持仓；不要假设未勾选股票、现金或总资产。
3. 以当前分析股票为主，结合组合权重/集中度给出持有/加仓/减仓/止损建议。
4. 涉及价格时给出明确数字或区间。
5. 用中文 Markdown 输出，结构清晰。`

// builtinAnalysisPrompts 返回弹窗中的固定选项。ID 0 表示跟随设置，
// 负数 ID 预留给内置提示词，避免与数据库模板主键冲突。
func builtinAnalysisPrompts() []promptDTO {
	return []promptDTO{
		{ID: analysisPromptDefault, Name: "默认（跟随设置）", Type: "default"},
		{ID: analysisPromptNeutral, Name: "内置：中性分析", Content: defaultAnalysisSystemPromptNeutral, Type: "builtin"},
		{ID: analysisPromptPosition, Name: "内置：持仓分析", Content: defaultAnalysisSystemPromptPosition, Type: "builtin"},
	}
}

func listAnalysisPrompts() []promptDTO {
	out := builtinAnalysisPrompts()
	res := data.NewPromptTemplateApi().GetPromptTemplates("", "")
	if res == nil {
		return out
	}
	for _, p := range *res {
		out = append(out, promptDTO{ID: int64(p.ID), Name: p.Name, Content: p.Content, Type: p.Type})
	}
	return out
}

func getAnalysis(code string) *analysisDTO {
	norm := normalizeCode(code)
	if norm == "" {
		return nil
	}
	res := data.NewDeepSeekOpenAi(context.Background(), 0).GetAIResponseResult(norm)
	if res == nil || strings.TrimSpace(res.Content) == "" {
		return nil
	}
	name := res.StockName
	if name == "" {
		name = stockDisplayName(norm)
	}
	return &analysisDTO{
		Code:      norm,
		Name:      name,
		Content:   res.Content,
		Question:  res.Question,
		ModelName: res.ModelName,
		ChatID:    res.ChatId,
		CreatedAt: res.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

func (a *mobileApp) startAnalysis(code string, withPosition bool, positionCodes []string, promptID int64, question string) (string, error) {
	norm := normalizeCode(code)
	if norm == "" {
		return "", errors.New("股票代码为空")
	}
	f := data.NewStockDataApi().GetFollowedStockByStockCode(norm)
	if f.StockCode == "" {
		return "", errors.New("请先关注该股票")
	}
	settings := loadMobileSettings()
	aiID := effectiveAIConfigID(settings)
	if aiID == 0 {
		return "", errors.New("请先在设置里添加 AI 配置")
	}

	var selected []string
	if withPosition {
		selected = validPositionCodes(positionCodes)
	}

	a.analysisMu.Lock()
	if a.analysisCancel != nil {
		a.analysisMu.Unlock()
		return "", errors.New("已有分析在进行中，请等待完成或先取消")
	}
	ctx, cancel := context.WithCancel(context.Background())
	runID := uuid.NewString()
	a.analysisCancel = cancel
	a.analysisRunID = runID
	a.analysisCode = norm
	a.analysisMu.Unlock()

	name := f.Name
	if strings.TrimSpace(name) == "" {
		name = stockDisplayName(norm)
	}
	go a.runAnalysis(ctx, runID, norm, name, aiID, settings, withPosition, selected, promptID, question)
	return runID, nil
}

func (a *mobileApp) cancelAnalysis() {
	a.analysisMu.Lock()
	cancel := a.analysisCancel
	a.analysisMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *mobileApp) finishAnalysis(runID string) {
	a.analysisMu.Lock()
	if a.analysisRunID == runID {
		a.analysisRunID = ""
		a.analysisCode = ""
		a.analysisCancel = nil
	}
	a.analysisMu.Unlock()
}

func (a *mobileApp) runAnalysis(ctx context.Context, runID, code, name string, aiConfigID int64, settings mobileSettings, withPosition bool, positionCodes []string, promptID int64, question string) {
	logger.SugaredLogger.Infof("runAnalysis entered: run=%s code=%s name=%s ai=%d withPosition=%v positions=%d", runID, code, name, aiConfigID, withPosition, len(positionCodes))
	defer a.finishAnalysis(runID)
	defer func() {
		if r := recover(); r != nil {
			logger.SugaredLogger.Errorf("mobile analysis panic: %v", r)
			emitMobile("mobileAnalysis", map[string]any{
				"runId": runID, "code": code, "done": true,
				"error": "分析异常，请重试",
			})
		}
	}()

	cfg, ok := findAIConfig(aiConfigID)
	if !ok {
		emitMobile("mobileAnalysis", map[string]any{
			"runId": runID, "code": code, "done": true,
			"error": "AI 配置不存在",
		})
		return
	}
	logger.SugaredLogger.Infof("mobile analysis start: run=%s code=%s name=%s ai=%d model=%s", runID, code, name, aiConfigID, cfg.ModelName)
	currentIncluded := withPosition && containsCode(positionCodes, code)
	var basis *int64
	portfolioWriteMu.Lock()
	follow := data.NewStockDataApi().GetFollowedStockByStockCode(code)
	position, err := readTradePosition(db.Dao, code)
	if err != nil {
		portfolioWriteMu.Unlock()
		emitMobile("mobileAnalysis", map[string]any{
			"runId": runID, "code": code, "done": true, "error": "无法读取当前持仓，请重试",
		})
		return
	}
	if currentIncluded && position.Revision > 0 {
		basis = &position.Revision
	}
	portfolioWriteMu.Unlock()
	price := quickPrice(code, follow.Price)
	logger.SugaredLogger.Infof("mobile analysis: price=%.2f", price)
	cost := follow.CostPrice
	volume := follow.Volume
	if position.Revision > 0 {
		volume = position.Quantity
		cost, _ = strconv.ParseFloat(formatTradeMoney(proportionalTradeMoney(position.NetInvested, 1, position.Quantity)), 64)
	}
	klineRows := quickKLineRows(code)
	kline := formatKLineTable(klineRows, 30)
	logger.SugaredLogger.Infof("mobile analysis: kline len=%d", len(klineRows))

	portfolioBlock := ""
	portfolioCount := 0
	if withPosition {
		portfolioBlock, portfolioCount = buildPortfolioPrompt(code, price, positionCodes, follow)
	}
	logger.SugaredLogger.Infof("mobile analysis: portfolio positions=%d currentIncluded=%v", portfolioCount, currentIncluded)

	newsContext := ""
	if settings.NewsContext {
		newsContext = data.BuildAnalysisContextMarkdown(code, name, 12*time.Second, true)
		logger.SugaredLogger.Infof("mobile analysis: news context len=%d", len(newsContext))
	}

	repl := analysisTemplateReplacer(name, code, price, cost, volume, currentIncluded)
	settingConfig := data.GetSettingConfig()
	systemPrompt := buildAnalysisSystemPrompt(settings, repl, withPosition, promptID)
	systemPrompt = strings.TrimSpace(systemPrompt) + "\n\n" + analysismemory.Rules + "\n\n" + analysisNewsRules
	dataBlock := buildAnalysisDataBlock(name, code, price, cost, volume, currentIncluded)
	userPrompt := buildAnalysisUserPrompt(repl, dataBlock, kline, withPosition, portfolioBlock, question, settingConfig.QuestionTemplate, newsContext)
	userPrompt = positionSafetyPrompt(volume) + "\n\n" + userPrompt
	// 历史记忆可能包含以前选过的其他持仓和旧问题文本；只有本次明确授权
	// 当前股票且当前股票确实在勾选清单内时才注入。
	if withPosition && currentIncluded {
		if block := buildAnalysisMemoryBlock(code, time.Now(), klineRows); block != "" {
			userPrompt = block + "\n\n" + userPrompt
			logger.SugaredLogger.Infof("mobile analysis: memory block len=%d", len(block))
		}
	}
	chatID := uuid.NewString()

	logger.SugaredLogger.Infof("mobile analysis: calling AI, prompt len=%d", len(userPrompt))
	// 0 表示由 chatStream 按模型上下文/输出上限解析本次 max_tokens。
	final, err := chatStream(ctx, cfg, systemPrompt, userPrompt, 0,
		func(delta string) {
			emitMobile("mobileAnalysis", map[string]any{
				"runId": runID, "code": code, "delta": delta,
			})
		},
		func(reasoning string) {
			emitMobile("mobileAnalysis", map[string]any{
				"runId": runID, "code": code, "reasoning": reasoning,
			})
		})

	if ctx.Err() != nil {
		emitMobile("mobileAnalysis", map[string]any{
			"runId": runID, "code": code, "done": true, "canceled": true,
		})
		return
	}
	logger.SugaredLogger.Infof("mobile analysis: AI done len=%d err=%v", len(final), err)
	if err != nil {
		logger.SugaredLogger.Errorf("mobile analysis failed: %v", err)
		emitMobile("mobileAnalysis", map[string]any{
			"runId": runID, "code": code, "done": true, "error": err.Error(),
		})
		return
	}
	final = strings.TrimSpace(final)
	if final == "" {
		emitMobile("mobileAnalysis", map[string]any{
			"runId": runID, "code": code, "done": true,
			"error": "AI 未返回内容，请检查 AI 配置或网络",
		})
		return
	}

	if basis != nil {
		if err := db.Dao.Create(&analysisAlertBasis{ChatID: chatID, PositionRevision: *basis}).Error; err != nil {
			emitMobile("mobileAnalysis", map[string]any{
				"runId": runID, "code": code, "done": true, "error": "无法保存分析的持仓版本，请重试",
			})
			return
		}
	}
	data.NewDeepSeekOpenAi(ctx, int(aiConfigID)).SaveAIResponseResult(code, name, final, chatID, question)
	emitMobile("mobileAnalysis", map[string]any{
		"runId": runID, "code": code, "done": true, "saved": true,
	})
	// 分析本体已完成，先释放“进行中”锁；后面的策略提取不阻塞下一次分析。
	a.finishAnalysis(runID)

	if !settings.AutoExtractAlerts {
		return
	}
	if suggestions, err := extractAlertsWithConfig(code, name, final, price, cfg); err != nil {
		// 分析本体已经成功，自动提取只是附加能力；失败只记日志，不再用
		// “AI 未返回文本内容”之类的提示打断用户。手动提取仍会返回错误。
		logger.SugaredLogger.Warnf("mobile: extract alerts failed: %v", err)
	} else {
		assignSuggestionBasis(suggestions, basis)
		// chatId 让前端能判断这份建议是否仍对应当前这份分析结果。
		emitMobile("mobileAlertSuggestions", map[string]any{
			"code": code, "name": name, "chatId": chatID, "suggestions": suggestions,
		})
	}

	// 持仓分析附带一份可执行的交易计划建议；必须由用户在前端确认后才保存。
	if !currentIncluded {
		return
	}
	plan, err := extractPlanWithConfig(code, name, final, price, cfg)
	if err != nil {
		logger.SugaredLogger.Warnf("mobile: extract plan failed: %v", err)
		return
	}
	plan.AnalysisChatID = chatID
	plan, err = filterPlanDTOForPosition(plan)
	if err != nil {
		logger.SugaredLogger.Infof("mobile: plan skipped for current position: %v", err)
		return
	}
	emitMobile("mobilePlanSuggestions", map[string]any{
		"code": code, "name": name, "chatId": chatID, "plan": plan,
	})
}

// analysisTemplateReplacer 复用桌面端模板占位符的三种写法。
// includePosition 为 false 时，成本和持仓占位符填“未提供”，避免模板把旧值/空值误当成持仓。
func analysisTemplateReplacer(name, code string, price, cost float64, volume int64, includePosition bool) *strings.Replacer {
	costText := "未提供"
	volText := "未提供"
	if includePosition {
		costText = "未设置"
		if cost > 0 {
			costText = fmt.Sprintf("%.2f", cost)
		}
		volText = "未设置"
		if volume > 0 {
			volText = fmt.Sprintf("%d", volume)
		}
	}
	priceText := "未知"
	if price > 0 {
		priceText = fmt.Sprintf("%.2f", price)
	}
	return strings.NewReplacer(
		"{{stockName}}", name, "{stockName}", name, "stockName", name,
		"{{stockCode}}", code, "{stockCode}", code, "stockCode", code,
		"{{costPrice}}", costText, "{costPrice}", costText, "costPrice", costText,
		"{{costVolume}}", volText, "{costVolume}", volText, "costVolume", volText,
		"{{price}}", priceText, "{price}", priceText,
	)
}

func buildAnalysisSystemPrompt(settings mobileSettings, repl *strings.Replacer, withPosition bool, promptID int64) string {
	switch promptID {
	case analysisPromptNeutral:
		return defaultAnalysisSystemPromptNeutral
	case analysisPromptPosition:
		if withPosition {
			return defaultAnalysisSystemPromptPosition
		}
		return defaultAnalysisSystemPromptNeutral
	}
	if promptID > 0 {
		if p := data.NewPromptTemplateApi().GetPromptTemplateByID(int(promptID)); strings.TrimSpace(p) != "" {
			return repl.Replace(p)
		}
	}
	// 设置里的默认提示词也可以直接选内置项（-1/-2），此时不查数据库模板。
	switch settings.DefaultPromptID {
	case analysisPromptNeutral:
		return defaultAnalysisSystemPromptNeutral
	case analysisPromptPosition:
		if withPosition {
			return defaultAnalysisSystemPromptPosition
		}
		return defaultAnalysisSystemPromptNeutral
	}
	if settings.DefaultPromptID > 0 {
		if p := data.NewPromptTemplateApi().GetPromptTemplateByID(int(settings.DefaultPromptID)); strings.TrimSpace(p) != "" {
			return repl.Replace(p)
		}
	}
	if p := strings.TrimSpace(data.GetSettingConfig().Prompt); p != "" {
		return repl.Replace(p)
	}
	if withPosition {
		return defaultAnalysisSystemPromptPosition
	}
	return defaultAnalysisSystemPromptNeutral
}

func buildAnalysisUserPrompt(repl *strings.Replacer, dataBlock, kline string, withPosition bool, portfolioBlock, questionOverride, settingQuestion, newsContext string) string {
	custom := strings.TrimSpace(questionOverride)
	if custom == "" {
		custom = strings.TrimSpace(settingQuestion)
	}
	question := custom
	if question == "" {
		if withPosition {
			question = "请以当前股票 {{stockName}}（{{stockCode}}）为主，结合我的成本/持仓和已勾选的组合持仓，给出这只股票的操盘策略：\n" +
				"1. 当前趋势与关键支撑/压力位；\n" +
				"2. 该股在我已勾选持仓中的权重、集中度与组合风险；\n" +
				"3. 持有/加仓/减仓/止损，明确触发价格和数量；\n" +
				"4. 风险提示。\n" +
				"只分析当前股票，不要展开分析其他持仓；不要假设现金或未勾选股票。"
		} else {
			question = "请基于当前价和近 30 日 K 线分析 {{stockName}}（{{stockCode}}）：\n" +
				"1. 当前趋势与关键支撑/压力位；\n" +
				"2. 给出中性的操作建议（买入/持有/减仓/止损）及触发价格；\n" +
				"3. 风险提示。\n" +
				"本次未提供我的成本/持仓信息，请不要假设我的成本、仓位或现金。"
		}
	}
	question = repl.Replace(question)
	out := dataBlock + "\n\n"
	if withPosition && strings.TrimSpace(portfolioBlock) != "" {
		out += portfolioBlock + "\n\n"
	}
	if strings.TrimSpace(newsContext) != "" {
		out += newsContext + "\n\n"
	}
	out += question
	if !withPosition && custom != "" {
		out += "\n\n注意：本次未提供用户的成本、持仓或账户信息；不要假设我的成本、仓位或现金。"
	}
	out += "\n\n若给出盘中价格提醒，请逐条说明触价后还需要满足的条件。" +
		"策略需要盘口确认时，明确写出未来触价时应是买盘占优还是卖盘占优。" +
		"有依据的最低量比、五档挂单量偏向阈值请写明数值，偏向阈值用百分比。" +
		"只描述放量、缩量或站稳时，保持原条件，不据此推定盘口方向；没有依据的数值留空。"
	if strings.TrimSpace(kline) != "" {
		out += "\n\n近 30 日 K 线：\n" + kline
	}
	return out
}

func buildAnalysisDataBlock(name, code string, price, cost float64, volume int64, includePosition bool) string {
	priceText := "未知"
	if price > 0 {
		priceText = fmt.Sprintf("%.2f", price)
	}
	out := fmt.Sprintf("当前数据：\n- 股票：%s（%s）\n- 当前价：%s", name, code, priceText)
	if !includePosition {
		return out
	}
	costText := "未设置"
	if cost > 0 {
		costText = fmt.Sprintf("%.2f", cost)
	}
	volText := "未设置"
	if volume > 0 {
		volText = fmt.Sprintf("%d", volume)
	}
	plText := "未设置"
	if cost > 0 && volume > 0 && price > 0 {
		amount := (price - cost) * float64(volume)
		pct := (price/cost - 1) * 100
		plText = fmt.Sprintf("%+.2f 元（%+.2f%%）", amount, pct)
	}
	return out + fmt.Sprintf("\n- 成本价：%s\n- 持仓数量：%s\n- 持仓盈亏：%s", costText, volText, plText)
}

// validPositionCodes 校验前端勾选的股票：必须在自选里且已配置成本/持仓；按请求顺序去重返回。
func validPositionCodes(requested []string) []string {
	follows := data.NewStockDataApi().GetFollowList(0)
	if follows == nil || len(*follows) == 0 {
		return nil
	}
	allowed := make(map[string]struct{}, len(*follows))
	for _, f := range *follows {
		n := normalizeCode(f.StockCode)
		if n == "" {
			continue
		}
		held := f.CostPrice > 0 && f.Volume > 0
		if position, err := readTradePosition(db.Dao, n); err == nil && position.Revision > 0 {
			held = position.Quantity > 0
		}
		if held {
			allowed[n] = struct{}{}
		}
	}
	out := make([]string, 0, len(requested))
	seen := make(map[string]struct{}, len(requested))
	for _, raw := range requested {
		n := normalizeCode(raw)
		if n == "" {
			continue
		}
		if _, ok := allowed[n]; !ok {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}

func containsCode(codes []string, code string) bool {
	for _, c := range codes {
		if c == code {
			return true
		}
	}
	return false
}

type portfolioRow struct {
	Code         string
	Name         string
	CostPrice    float64
	Volume       int64
	Price        float64
	MarketValue  float64
	CostAmount   float64
	ProfitAmount float64
	Weight       float64
	Fallback     bool
	NoQuote      bool
	Current      bool
}

// buildPortfolioPrompt 只统计用户本次勾选、且已配置成本/持仓的股票。
// 权重按勾选股票的总市值计算，不代表总资产仓位；行情缺失时用自选里上一次价格。
func buildPortfolioPrompt(currentCode string, currentPrice float64, codes []string, current data.FollowedStock) (string, int) {
	if len(codes) == 0 {
		return "", 0
	}
	follows := data.NewStockDataApi().GetFollowList(0)
	if follows == nil || len(*follows) == 0 {
		return "", 0
	}
	byCode := make(map[string]data.FollowedStock, len(*follows))
	for _, f := range *follows {
		byCode[normalizeCode(f.StockCode)] = f
	}
	if current.StockCode != "" {
		byCode[currentCode] = current
	}
	quotes := quickQuotes(codes)

	rows := make([]portfolioRow, 0, len(codes))
	var totalMV, totalCost float64
	for _, code := range codes {
		f, ok := byCode[code]
		if !ok || f.CostPrice <= 0 || f.Volume <= 0 {
			continue
		}
		row := portfolioRow{
			Code:      code,
			Name:      f.Name,
			CostPrice: f.CostPrice,
			Volume:    f.Volume,
			Current:   code == currentCode,
		}
		if row.Name == "" {
			row.Name = stockDisplayName(code)
		}
		price := parsePrice(quotes[code].Price)
		if price <= 0 {
			price = f.Price
			row.Fallback = price > 0
		}
		if code == currentCode && currentPrice > 0 {
			price = currentPrice
			row.Fallback = false
		}
		row.Price = price
		if price <= 0 {
			row.NoQuote = true
		} else {
			row.MarketValue = price * float64(f.Volume)
			row.CostAmount = f.CostPrice * float64(f.Volume)
			row.ProfitAmount = row.MarketValue - row.CostAmount
			totalMV += row.MarketValue
			totalCost += row.CostAmount
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return "", 0
	}

	currentIncluded := false
	currentWeight := 0.0
	for i := range rows {
		if totalMV > 0 {
			rows[i].Weight = rows[i].MarketValue / totalMV * 100
		}
		if rows[i].Current {
			currentIncluded = true
			currentWeight = rows[i].Weight
		}
	}

	var sb strings.Builder
	sb.WriteString("已勾选的持仓（本次仅这些；占比按这些持仓的市值合计计算）：\n")
	sb.WriteString("|股票|代码|成本价|持仓|现价|市值|持仓成本|盈亏|占组合|\n")
	sb.WriteString("|---|---|---|---|---|---|---|---|---|\n")
	hasFallback := false
	hasNoQuote := false
	for _, r := range rows {
		name := r.Name
		if r.Current {
			name += "（当前分析）"
		}
		priceText := "—"
		mvText := "—"
		profitText := "—"
		weightText := "—"
		if !r.NoQuote {
			priceText = fmt.Sprintf("%.2f", r.Price)
			if r.Fallback {
				priceText += "*"
				hasFallback = true
			}
			mvText = fmt.Sprintf("%.2f", r.MarketValue)
			profitText = fmt.Sprintf("%+.2f", r.ProfitAmount)
			weightText = fmt.Sprintf("%.2f%%", r.Weight)
		} else {
			hasNoQuote = true
		}
		sb.WriteString(fmt.Sprintf("|%s|%s|%.2f|%d|%s|%s|%.2f|%s|%s|\n",
			name, r.Code, r.CostPrice, r.Volume, priceText, mvText, r.CostAmount, profitText, weightText))
	}
	sb.WriteString(fmt.Sprintf("\n合计：市值 %.2f 元，持仓成本 %.2f 元，盈亏 %+.2f 元。\n", totalMV, totalCost, totalMV-totalCost))
	if currentIncluded {
		sb.WriteString(fmt.Sprintf("当前股票在本次勾选组合中占 %.2f%%。\n", currentWeight))
	} else {
		sb.WriteString("当前股票不在本次勾选的持仓组合中。\n")
	}
	if hasFallback {
		sb.WriteString("注：带 * 的现价使用了上次行情。\n")
	}
	if hasNoQuote {
		sb.WriteString("注：— 表示暂无行情，相关市值/盈亏/占比未计入合计。\n")
	}
	sb.WriteString("备注：仅包含本次勾选的、已配置成本/持仓的自选股；不含现金、未勾选股票、未配置成本/持仓的股票；占比不代表总资产仓位。")
	return sb.String(), len(rows)
}

func quickQuotes(codes []string) map[string]data.StockInfo {
	ch := make(chan map[string]data.StockInfo, 1)
	go func() {
		q, _ := getQuotes(codes)
		ch <- q
	}()
	select {
	case q := <-ch:
		if q == nil {
			return map[string]data.StockInfo{}
		}
		return q
	case <-time.After(6 * time.Second):
		logger.SugaredLogger.Warnf("mobile: portfolio quote timeout, use stored prices")
		return map[string]data.StockInfo{}
	}
}

func quickPrice(code string, fallback float64) float64 {
	ch := make(chan float64, 1)
	go func() { ch <- mustPrice(code) }()
	select {
	case p := <-ch:
		if p > 0 {
			return p
		}
	case <-time.After(6 * time.Second):
		logger.SugaredLogger.Warnf("mobile: quote timeout for %s, use stored price", code)
	}
	return fallback
}

func quickKLineRows(code string) []data.KLineData {
	ch := make(chan []data.KLineData, 1)
	go func() {
		var rows *[]data.KLineData
		if strings.HasPrefix(code, "hk") || strings.HasPrefix(code, "gb_") || strings.HasPrefix(code, "us") {
			rows = data.NewStockDataApi().GetHK_KLineData(code, "day", 60)
		} else {
			rows = data.NewStockDataApi().GetKLineData(code, "240", 60)
		}
		if rows == nil {
			ch <- nil
			return
		}
		ch <- *rows
	}()
	select {
	case rows := <-ch:
		return rows
	case <-time.After(8 * time.Second):
		logger.SugaredLogger.Warnf("mobile: kline timeout for %s, continue without it", code)
		return nil
	}
}

// formatKLineTable 把日 K 渲染成提示词表格；limit<=0 表示全部。
func formatKLineTable(list []data.KLineData, limit int) string {
	if len(list) == 0 {
		return ""
	}
	start := 0
	if limit > 0 && len(list) > limit {
		start = len(list) - limit
	}
	var sb strings.Builder
	sb.WriteString("|日期|开盘|最高|最低|收盘|成交量|\n|---|---|---|---|---|---|\n")
	for _, k := range list[start:] {
		sb.WriteString(fmt.Sprintf("|%s|%s|%s|%s|%s|%s|\n", k.Day, k.Open, k.High, k.Low, k.Close, k.Volume))
	}
	return sb.String()
}
