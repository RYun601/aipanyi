package data

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"

	"aipanyi/backend/logger"
	"aipanyi/backend/util"
)

// 分析资讯上下文：
//
// 移动端“轻量分析”历史上只带价格/K线，导致用户问到“周五的新闻”时模型只能回答
// “未提供可核验条目”。这里把桌面端个股分析的 8 路资讯（市场新闻、个股新闻、
// 投资者互动、宏观、事件日历、财报、价格）以及政策新闻整理成一段 Markdown，
// 由移动端和桌面端分析共用。
//
// 约定：
//   - 只做事实整理，不判断利好利空；
//   - 每段有长度上限，避免撑爆上下文；
//   - 抓取带超时，超时就用已有部分，不影响分析本体。
const analysisContextSectionLimit = 1800

type analysisSection struct {
	title   string
	content string
}

// BuildAnalysisContextMarkdown 汇总桌面端 8 路行情/资讯 + 政策新闻。
// 价格和 K 线已由调用方放进提示词时，传 emptyPriceKline=true 跳过重复内容。
func BuildAnalysisContextMarkdown(code, stock string, timeout time.Duration, skipPriceKline bool) string {
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	sections := make([]analysisSection, 8)
	var mu sync.Mutex
	set := func(idx int, title, content string) {
		content = strings.TrimSpace(content)
		if content == "" {
			return
		}
		mu.Lock()
		sections[idx] = analysisSection{title: title, content: truncateRunes(content, analysisContextSectionLimit)}
		mu.Unlock()
	}
	crawlTimeout := int64(timeout.Seconds())
	if crawlTimeout < 3 {
		crawlTimeout = 3
	}

	var wg sync.WaitGroup
	wg.Add(7)

	// 1) 市场资讯 + 个股相关资讯（财联社 24 小时，HTTP 源；手机端不能用桌面浏览器抓取）
	go func() {
		defer wg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.SugaredLogger.Warnf("analysis context section panic: %v", r)
			}
		}()
		// 移动端没有桌面端的资讯抓取定时任务，这里直接抓财联社 HTTP 接口，
		// 不写库、不依赖桌面端浏览器，避免手机端因为缺少抓取任务而没有市场资讯。
		items := fetchCLSMarketNews(timeout)
		if len(items) == 0 {
			return
		}
		var market, stockNews strings.Builder
		marketCount, stockCount := 0, 0
		stockCodePlain := plainStockCode(code)
		for _, item := range items {
			content := oneLineText(item.Content)
			if strings.TrimSpace(content) == "" {
				continue
			}
			line := "- " + item.Time + " " + truncateRunes(content, 160)
			if marketCount < 15 {
				market.WriteString(line + "\n")
				marketCount++
			}
			if stockCount < 8 && stockNameRelated(content, stock, stockCodePlain) {
				stockNews.WriteString(line + "\n")
				stockCount++
			}
		}
		set(0, "市场资讯（财联社 24 小时）", market.String())
		set(1, "个股相关资讯", stockNews.String())
	}()

	// 2) 投资者互动
	go func() {
		defer wg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.SugaredLogger.Warnf("analysis context section panic: %v", r)
			}
		}()
		res := NewMarketNewsApi().InteractiveAnswer(1, 20, stock)
		if res == nil || len(res.Results) == 0 {
			return
		}
		results := res.Results
		if len(results) > 6 {
			results = results[:6]
		}
		set(2, "投资者互动", util.MarkdownTableWithTitle("最新投资者互动", results))
	}()

	// 3) 国内宏观
	go func() {
		defer wg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.SugaredLogger.Warnf("analysis context section panic: %v", r)
			}
		}()
		var b strings.Builder
		if res := NewMarketNewsApi().GetGDP(); res != nil {
			b.WriteString(util.MarkdownTableWithTitle("国内生产总值(GDP)", res.GDPResult.Data))
		}
		if res := NewMarketNewsApi().GetCPI(); res != nil {
			b.WriteString(util.MarkdownTableWithTitle("居民消费价格指数(CPI)", res.CPIResult.Data))
		}
		if res := NewMarketNewsApi().GetPPI(); res != nil {
			b.WriteString(util.MarkdownTableWithTitle("工业品出厂价格指数(PPI)", res.PPIResult.Data))
		}
		if res := NewMarketNewsApi().GetPMI(); res != nil {
			b.WriteString(util.MarkdownTableWithTitle("采购经理人指数(PMI)", res.PMIResult.Data))
		}
		set(3, "国内宏观经济数据", b.String())
	}()

	// 4) 近期事件/会议
	go func() {
		defer wg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.SugaredLogger.Warnf("analysis context section panic: %v", r)
			}
		}()
		items := NewMarketNewsApi().ClsCalendar()
		if len(items) == 0 {
			return
		}
		var b strings.Builder
		count := 0
		for _, raw := range items {
			data, err := json.Marshal(raw)
			if err != nil {
				continue
			}
			day := gjson.GetBytes(data, "calendar_day").String()
			if day == "" {
				continue
			}
			list := gjson.GetBytes(data, "items")
			if !list.IsArray() {
				continue
			}
			b.WriteString("\n### " + day + "\n")
			list.ForEach(func(_, value gjson.Result) bool {
				title := strings.TrimSpace(value.Get("title").String())
				if title != "" {
					b.WriteString("- " + truncateRunes(title, 120) + "\n")
					count++
				}
				return count < 12
			})
			if count >= 12 {
				break
			}
		}
		set(4, "近期事件/会议", b.String())
	}()

	// 6) 最新财务数据（东财 F10 HTTP，手机端不跑浏览器抓取）
	go func() {
		defer wg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.SugaredLogger.Warnf("analysis context section panic: %v", r)
			}
		}()
		resp, err := NewStockDataApi().GetStockLatestFinance(code)
		if err != nil || resp == nil {
			return
		}
		set(5, "最新财务数据", f10GenericToMarkdown("最新财务数据", resp))
	}()

	// 7) 价格（K 线由调用方放；这里只补价格快照）
	go func() {
		defer wg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.SugaredLogger.Warnf("analysis context section panic: %v", r)
			}
		}()
		if skipPriceKline {
			return
		}
		prices := SearchStockPriceInfo(stock, code, crawlTimeout)
		if prices == nil || len(*prices) == 0 {
			return
		}
		var b strings.Builder
		for i, price := range *prices {
			if i >= 3 {
				break
			}
			b.WriteString("- " + truncateRunes(oneLineText(price), 160) + "\n")
		}
		set(6, "实时价格快照", b.String())
	}()

	// 8) 政策新闻（国务院政策文件库 + 重点部委官网）
	go func() {
		defer wg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.SugaredLogger.Warnf("analysis context section panic: %v", r)
			}
		}()
		set(7, "政策新闻", BuildPolicyNewsMarkdown(time.Now(), 8*time.Second))
	}()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		logger.SugaredLogger.Warnf("analysis context: fetch timeout after %s, use partial data", timeout)
	}

	mu.Lock()
	snapshot := append([]analysisSection(nil), sections...)
	mu.Unlock()

	var b strings.Builder
	empty := true
	for _, section := range snapshot {
		if section.content != "" {
			empty = false
			break
		}
	}
	if empty {
		return ""
	}
	b.WriteString("## 资讯上下文（行情/资讯 + 政策；价格与 K 线已在上面；来自本机抓取，可能不完整）\n")
	for _, section := range snapshot {
		if section.content == "" {
			continue
		}
		b.WriteString("\n### " + section.title + "\n" + strings.TrimSpace(section.content) + "\n")
	}
	return b.String()
}

// BuildPolicyNewsMarkdown 汇总最近几天的重点部委政策新闻 + 国务院政策文件库检索结果。
// 结果缓存与政策接口一致（5 分钟）；抓取超时返回缓存（可能为空），不会阻塞分析太久。
func BuildPolicyNewsMarkdown(now time.Time, timeout time.Duration) string {
	policyCacheMu.Lock()
	if time.Since(policyCacheAt) < analysisPolicyCacheTTL && strings.TrimSpace(policyCacheText) != "" {
		text := policyCacheText
		policyCacheMu.Unlock()
		return text
	}
	wait := policyCacheInflight
	if wait == nil {
		wait = make(chan struct{})
		policyCacheInflight = wait
		go func() {
			var text string
			defer func() {
				if r := recover(); r != nil {
					logger.SugaredLogger.Warnf("policy news fetch panic: %v", r)
				}
				policyCacheMu.Lock()
				policyCacheText = text
				policyCacheAt = time.Now()
				policyCacheInflight = nil
				close(wait)
				policyCacheMu.Unlock()
			}()
			text = fetchPolicyNewsMarkdown(now)
		}()
	}
	stale := policyCacheText
	policyCacheMu.Unlock()

	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	select {
	case <-wait:
		policyCacheMu.Lock()
		defer policyCacheMu.Unlock()
		return policyCacheText
	case <-time.After(timeout):
		logger.SugaredLogger.Warnf("policy news: fetch timeout after %s", timeout)
		return stale
	}
}

func fetchPolicyNewsMarkdown(now time.Time) string {
	var items []PolicyNewsItem
	if api := NewPolicyNewsApi(); api != nil {
		if res := api.GetKeyDeptPolicyNews(80); res != nil {
			items = append(items, *res...)
		}
	}
	if api := NewGovPolicyLibApi(); api != nil {
		if docs := api.SearchGovPolicyLibrary("资本市场", "title", "", "", "pubtime", 1, 20); docs != nil {
			for _, doc := range *docs {
				date := strings.TrimSpace(doc.Pubtime)
				if len(date) > 10 {
					date = date[:10]
				}
				items = append(items, PolicyNewsItem{
					Title:  doc.Title,
					Url:    doc.Url,
					Date:   date,
					Source: firstNonEmptyText(doc.Puborg, "国务院政策文件库"),
				})
			}
		}
	}
	return formatPolicyNewsBlock(items, now)
}

// formatPolicyNewsBlock 纯格式化：按日期窗口、关键词过滤，去重并限制条数。
func formatPolicyNewsBlock(items []PolicyNewsItem, now time.Time) string {
	if len(items) == 0 {
		return "（政策资讯源暂未返回条目）"
	}
	cutoff := now.AddDate(0, 0, -6).Format("2006-01-02")
	seen := make(map[string]bool, len(items))
	var b strings.Builder
	count := 0
	for _, item := range items {
		title := strings.TrimSpace(item.Title)
		if title == "" || seen[title] {
			continue
		}
		date := strings.TrimSpace(item.Date)
		if date != "" && date < cutoff {
			continue
		}
		if !policyTitleRelevant(title) {
			continue
		}
		seen[title] = true
		line := "- " + date + " " + firstNonEmptyText(item.Source, "政策") + "：" + truncateRunes(title, 160)
		if url := strings.TrimSpace(item.Url); url != "" {
			line += "\n  " + url
		}
		b.WriteString(line + "\n")
		count++
		if count >= 10 {
			break
		}
	}
	if b.Len() == 0 {
		return "（最近 6 天未匹配到资本市场相关政策新闻）"
	}
	return "（本机抓取，未人工核验；只能引用以下条目）\n" + b.String()
}

func policyTitleRelevant(title string) bool {
	keywords := []string{
		"资本市场", "证券", "金融", "货币政策", "利率", "存款", "稳定",
		"国务院常务会议", "金融监管", "财政政策", "印花税", "IPO", "减持",
		"中长期资金", "降准", "降息", "汇率", "上市公司", "证监会", "央行",
	}
	for _, keyword := range keywords {
		if strings.Contains(title, keyword) {
			return true
		}
	}
	return false
}

var (
	policyCacheMu       sync.Mutex
	policyCacheText     string
	policyCacheAt       time.Time
	policyCacheInflight chan struct{}
)

const analysisPolicyCacheTTL = 5 * time.Minute

func oneLineText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + "…"
}

func firstNonEmptyText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// clsTelegraphCacheURL 财联社电报缓存接口（与桌面端 TelegraphList 使用同一个源）。
const clsTelegraphCacheURL = "https://www.cls.cn/api/cache?app=CailianpressWeb&name=telegraph&os=web&sv=8.7.9"

type clsNewsItem struct {
	Time    string
	Content string
	URL     string
}

// fetchCLSMarketNews 直接解析财联社 HTTP 返回，供移动端使用；不依赖数据库和浏览器。
func fetchCLSMarketNews(timeout time.Duration) []clsNewsItem {
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	resp, err := SharedHTTPClient.SetTimeout(timeout).R().
		SetHeader("Referer", "https://www.cls.cn/").
		Get(clsTelegraphCacheURL)
	if err != nil || resp == nil || resp.StatusCode() != 200 {
		logger.SugaredLogger.Warnf("analysis context: cls news fetch failed: %v", err)
		return nil
	}
	var raw struct {
		Data struct {
			RollData []struct {
				Content  string `json:"content"`
				Brief    string `json:"brief"`
				Title    string `json:"title"`
				Ctime    any    `json:"ctime"`
				Time     any    `json:"time"`
				Id       any    `json:"id"`
				Shareurl string `json:"shareurl"`
			} `json:"roll_data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.Body(), &raw); err != nil {
		logger.SugaredLogger.Warnf("analysis context: cls news parse failed: %v", err)
		return nil
	}
	out := make([]clsNewsItem, 0, len(raw.Data.RollData))
	for _, item := range raw.Data.RollData {
		content := strings.TrimSpace(item.Brief)
		if content == "" {
			content = strings.TrimSpace(item.Content)
		}
		if content == "" {
			content = strings.TrimSpace(item.Title)
		}
		if content == "" {
			continue
		}
		url := strings.TrimSpace(item.Shareurl)
		id := anyText(item.Id)
		if url == "" && id != "" {
			url = "https://www.cls.cn/detail/" + id
		}
		out = append(out, clsNewsItem{Time: clsNewsTime(item.Ctime, item.Time), Content: content, URL: url})
		if len(out) >= 20 {
			break
		}
	}
	return out
}

func clsNewsTime(ctime any, fallback any) string {
	if ts := anyText(ctime); ts != "" {
		var sec int64
		if _, err := fmt.Sscanf(ts, "%d", &sec); err == nil && sec > 0 {
			return time.Unix(sec, 0).Format("01-02 15:04")
		}
	}
	return anyText(fallback)
}

func anyText(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(value)
	case float64:
		return strconv.FormatInt(int64(value), 10)
	case json.Number:
		return value.String()
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}
func plainStockCode(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	for _, prefix := range []string{"gb_", "sh", "sz", "bj", "hk", "us"} {
		code = strings.TrimPrefix(code, prefix)
	}
	return code
}

func stockNameRelated(content, stockName, plainCode string) bool {
	if content == "" {
		return false
	}
	if stockName != "" && strings.Contains(content, stockName) {
		return true
	}
	return plainCode != "" && strings.Contains(content, plainCode)
}
