package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SGEFetcher 上海黄金交易所官网接口（方案 §2.1/§四）。
// graph/quotations 分钟级分时；shanghaiAuAuto 上海金基准价 HTML；Dailyhq 日 K。
type SGEFetcher struct {
	client *HTTPClient
}

func NewSGEFetcher(client *HTTPClient) *SGEFetcher {
	return &SGEFetcher{client: client}
}

func (f *SGEFetcher) Name() string { return "sge" }

func (f *SGEFetcher) Symbols() []string {
	return []string{"SGE.AU9999", "SGE.SHAU"}
}

const (
	sgeQuotURL      = "https://www.sge.com.cn/graph/quotations"    // POST instid=Au99.99
	sgeShauURL      = "https://www.sge.com.cn/sjzx/shanghaiAuAuto" // GET ?start_date=&end_date=
	sgeDailyURL     = "https://www.sge.com.cn/graph/Dailyhq"       // POST instid=Au99.99（历史回填）
	sgeInstidAu9999 = "Au99.99"
)

func (f *SGEFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	now := time.Now()
	out := make(map[string]PricePoint)
	var errs []string
	want := make(map[string]bool)
	for _, s := range symbols {
		want[s] = true
	}
	if want["SGE.AU9999"] {
		p, err := f.fetchQuotations(ctx, now)
		if err != nil {
			errs = append(errs, "quotations: "+err.Error())
		} else {
			out["SGE.AU9999"] = p
		}
	}
	if want["SGE.SHAU"] {
		p, err := f.fetchSHAU(ctx, now)
		if err != nil {
			errs = append(errs, "shau: "+err.Error())
		} else {
			out["SGE.SHAU"] = p
		}
	}
	if len(out) == 0 && len(errs) > 0 {
		return nil, fmt.Errorf("sge 全部失败: %s", strings.Join(errs, "; "))
	}
	return out, nil
}

// fetchQuotations 分时接口：{times[], data[], min, max, now, heyue, delaystr}。
// 价格在 data 数组（方案 §五 已知：盘后部分点为 0 需过滤）。
// 非交易时段日盘段会填充静态占位价（实测周日 09:00 起 391 个点全是同一假值），
// 以 delaystr（数据真实截止时刻）为锚恢复每点的绝对时间，只取 <= delaystr 的点。
func (f *SGEFetcher) fetchQuotations(ctx context.Context, now time.Time) (PricePoint, error) {
	form := map[string][]string{"instid": {sgeInstidAu9999}}
	raw, err := f.client.PostForm(ctx, sgeQuotURL, form)
	if err != nil {
		return PricePoint{}, err
	}
	var resp struct {
		Times    []string `json:"times"`
		Data     []string `json:"data"` // 字符串数组（实测）
		Now      string   `json:"now"`
		DelayStr string   `json:"delaystr"` // "2026年12月07日 02:29:54"
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return PricePoint{}, fmt.Errorf("JSON: %w", err)
	}
	cutoff, err := parseSGEDelayStr(resp.DelayStr)
	if err != nil {
		return PricePoint{}, fmt.Errorf("解析 delaystr %q: %w", resp.DelayStr, err)
	}
	// 夜盘 20:00-23:59 时段 delaystr 是「合约日当前时刻」（如合约日 12-08 的 20:48，
	// 晚于真实当前时刻）。数组是合约日完整骨架（昨夜盘+日盘+占位），日盘占位段的
	// 绝对时间 <= cutoff，按 cutoff 过滤会取到日盘 15:30 占位价。
	// 锚定与过滤分离：锚定按 delaystr 日期（首点 20:00 属合约日前一日），
	// 过滤截止用 min(delaystr, now)——夜盘晚段即 now，只取夜盘真实点。
	anchor := cutoff
	filter := cutoff
	if filter.After(now) {
		filter = now
	}
	// 交易日判定（仅周末规则）：anchor 前一日为周末时（如合约日周一、前夜周日）
	// 首点 20:00 实为 filter 当天晚；节假日无夜盘，接口走日盘形态不受影响
	isTradingDay := func(t time.Time) bool {
		wd := t.In(Cst).Weekday()
		return wd != time.Saturday && wd != time.Sunday
	}
	price, lastTime, err := pickSGELastValid(resp.Times, resp.Data, anchor, filter, isTradingDay)
	if err != nil {
		return PricePoint{}, err
	}
	quoteTime := reconstructSGEQuoteTime(lastTime, filter)
	// 兜底：quote_time 不得晚于抓取时刻
	if quoteTime.After(now) {
		quoteTime = now
	}
	return PricePoint{
		Source: f.Name(), Symbol: "SGE.AU9999", PriceType: PriceTypeExchangeBase,
		Price: price, Currency: "CNY", Unit: "g",
		QuoteTime: quoteTime, TradeDate: TradeDateOf(quoteTime), FetchedAt: now,
	}, nil
}

// parseSGEDelayStr 解析 "2026年12月07日 02:29:54" → CST 绝对时刻。
func parseSGEDelayStr(s string) (time.Time, error) {
	return time.ParseInLocation("2006年01月02日 15:04:05", strings.TrimSpace(s), Cst)
}

// pickSGELastValid 在分时数组中取截止时刻前最后一个非零价。
// anchor 锚定首点日期（夜盘 20:00 属 anchor 前一日），filter 为过滤截止时刻；
// 二者分离：夜盘晚段 anchor=合约日（未来日期），filter=now（只取夜盘真实点）。
// 锚定注意：夜盘晚段「首点 20:00 属 anchor 前一晚」只在 anchor 前一日不是
// 周末时成立（anchor=周一合约日 → 前一晚=周日晚，周末无夜盘，首点实为
// filter 当天晚）。先按 anchor 前一日算，若该日非交易日则回退 filter 当天。
func pickSGELastValid(times, data []string, anchor, filter time.Time, isTradingDay func(time.Time) bool) (float64, string, error) {
	// 首点日期锚定：数组总是夜盘 20:00 起（属前一晚），或日盘 09:00 起（属当天）。
	firstDay := anchor
	if len(times) > 0 {
		if t, err := time.ParseInLocation("15:04", times[0], Cst); err == nil && t.Hour() >= 20 {
			prevNight := time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 0, 0, 0, 0, Cst).AddDate(0, 0, -1)
			if isTradingDay != nil && !isTradingDay(prevNight) {
				// anchor 前一日是周末/节假日（如 anchor=周一、前夜=周日）：
				// 该晚无夜盘，首点 20:00 实为 filter 当天晚
				prevNight = time.Date(filter.Year(), filter.Month(), filter.Day(), 0, 0, 0, 0, Cst)
			}
			firstDay = prevNight
		} else if err == nil {
			firstDay = time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 0, 0, 0, 0, Cst)
		}
	}
	day := firstDay
	price := 0.0
	lastTime := ""
	var prevWall int // 前一点 wall 分钟数（-1 = 未知）
	for i, tv := range times {
		if i >= len(data) {
			break // 上游 times/data 长度不一致时防越界 panic
		}
		t, err := time.ParseInLocation("15:04", tv, Cst)
		if err != nil {
			continue
		}
		wall := t.Hour()*60 + t.Minute()
		if i > 0 && prevWall >= 0 && wall < prevWall {
			day = day.AddDate(0, 0, 1) // 跨午夜（夜盘 02:30 → 日盘 09:00 同日；仅 20:00→次日）
		}
		prevWall = wall
		abs := time.Date(day.Year(), day.Month(), day.Day(), t.Hour(), t.Minute(), 0, 0, Cst)
		if abs.After(filter) {
			continue // 占位/未来点
		}
		if p, err := strconv.ParseFloat(strings.TrimSpace(data[i]), 64); err == nil && p > 0 {
			price = p
			lastTime = tv
		}
	}
	if price <= 0 {
		return 0, "", fmt.Errorf("截止 %s 前无有效报价", filter.Format("01-02 15:04"))
	}
	return price, lastTime, nil
}

// reconstructSGEQuoteTime 由末点 HH:MM 与 filter 日期恢复报价时刻（跨日回退与原逻辑一致）。
func reconstructSGEQuoteTime(lastTime string, filter time.Time) time.Time {
	if t, err := time.ParseInLocation("15:04:05", lastTime+":00", Cst); err == nil {
		y, m, d := filter.Date()
		candidate := time.Date(y, m, d, t.Hour(), t.Minute(), t.Second(), 0, Cst)
		if candidate.Sub(filter) > time.Hour {
			candidate = candidate.AddDate(0, 0, -1)
		}
		return candidate
	}
	return filter
}

// fetchSHAU 上海金基准价：HTML 表格行 [交易日期, 合约, 场次, 轮次, 价格, 申报量]。
// 取最近交易日的第 1 轮定价（优先早盘，该日缺早盘场次则取午盘，方案 §四 仲裁锚点）。
func (f *SGEFetcher) fetchSHAU(ctx context.Context, now time.Time) (PricePoint, error) {
	end := now.In(Cst).Format("2006-01-02")
	start := now.In(Cst).AddDate(0, 0, -7).Format("2006-01-02")
	raw, err := f.client.Get(ctx, sgeShauURL+"?start_date="+start+"&end_date="+end)
	if err != nil {
		return PricePoint{}, err
	}
	type row struct {
		date    string
		morning bool
		price   float64
	}
	var rows []row
	for _, r := range sgeTableRowRe.FindAllStringSubmatch(string(raw), -1) {
		// 9 列：r[1]=序号 r[2]=日期 r[3]=合约 r[4]=场次 r[5]=轮次 r[6]=价格
		if strings.TrimSpace(r[3]) != "SHAU" || strings.TrimSpace(r[5]) != "1" {
			continue
		}
		p, err := strconv.ParseFloat(strings.TrimSpace(r[6]), 64)
		if err != nil || p <= 0 {
			continue
		}
		rows = append(rows, row{
			date:    strings.TrimSpace(r[2]),
			morning: strings.Contains(r[4], "早盘"),
			price:   p,
		})
	}
	if len(rows) == 0 {
		return PricePoint{}, fmt.Errorf("未找到 SHAU 第 1 轮定价")
	}
	// 日期最新优先；同日早盘优先于午盘
	best := rows[0]
	for _, r := range rows[1:] {
		if r.date > best.date || (r.date == best.date && r.morning && !best.morning) {
			best = r
		}
	}
	price, tradeDate := best.price, best.date
	quoteTime := now
	if t, err := time.ParseInLocation("2006-01-02", tradeDate, Cst); err == nil {
		quoteTime = t
	}
	return PricePoint{
		Source: f.Name(), Symbol: "SGE.SHAU", PriceType: PriceTypeSHAU,
		Price: price, Currency: "CNY", Unit: "g",
		QuoteTime: quoteTime, TradeDate: tradeDate, FetchedAt: now,
	}, nil
}

// sgeTableRowRe SHAU 表格行提取（实测 9 列：序号,日期,合约,场次,轮次,价格,买量,卖量,?）。
var sgeTableRowRe = regexp.MustCompile(
	`(?s)<tr[^>]*>\s*<td[^>]*>([^<]*)</td>\s*<td[^>]*>([^<]*)</td>\s*<td[^>]*>([^<]*)</td>\s*<td[^>]*>([^<]*)</td>\s*<td[^>]*>([^<]*)</td>\s*<td[^>]*>([^<]*)</td>\s*<td[^>]*>([^<]*)</td>\s*<td[^>]*>([^<]*)</td>\s*<td[^>]*>([^<]*)</td>`)

// DailyK 日 K 数据行。
type DailyK struct {
	Date  string
	Open  float64
	Close float64
	Low   float64
	High  float64
}

// FetchDailyK 拉取 Au99.99 全量日 K（Dailyhq 一次返回 2016 至今）。
func (f *SGEFetcher) FetchDailyK(ctx context.Context) ([]DailyK, error) {
	raw, err := f.client.PostForm(ctx, sgeDailyURL, map[string][]string{"instid": {sgeInstidAu9999}})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Time [][]any `json:"time"` // [日期, 开, 收, 低, 高]
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("Dailyhq JSON: %w", err)
	}
	out := make([]DailyK, 0, len(resp.Time))
	for _, row := range resp.Time {
		if len(row) < 5 {
			continue
		}
		date, _ := row[0].(string)
		o, _ := anyFloat(row[1])
		c, _ := anyFloat(row[2])
		lo, _ := anyFloat(row[3])
		h, _ := anyFloat(row[4])
		if date == "" || c <= 0 {
			continue
		}
		out = append(out, DailyK{Date: date, Open: o, Close: c, Low: lo, High: h})
	}
	return out, nil
}

func anyFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		var f float64
		if _, err := fmt.Sscanf(x, "%f", &f); err == nil {
			return f, true
		}
	}
	return 0, false
}
