package fetcher

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// HJJJFetcher huangjinjiage.cn 今日金价聚合页（方案 §2.3）。
// 静态 HTML 四张表：金店价 / 银行金条 / 回收价 / 国际行情（v1 取前三张）。
type HJJJFetcher struct {
	client *HTTPClient
}

func NewHJJJFetcher(client *HTTPClient) *HJJJFetcher {
	return &HJJJFetcher{client: client}
}

func (f *HJJJFetcher) Name() string { return "huangjinjiage" }

func (f *HJJJFetcher) Symbols() []string {
	return []string{
		"BRAND.CTF.RETAIL", "BRAND.LFX.RETAIL", "BRAND.LM.RETAIL", "BRAND.CSS.RETAIL",
		"BRAND.ZLF.RETAIL.999", "BRAND.CB.RETAIL", "BRAND.CTD.RETAIL",
		"BANK.ICBC.BAR", "BANK.BOC.BAR", "BANK.CCB.BAR", "BANK.ABC.BAR",
		"RECYCLE.MARKET.GENERAL", "RECYCLE.MARKET.K22", "RECYCLE.MARKET.K18",
	}
}

const hjjjURL = "https://www.huangjinjiage.cn/jinrijinjia.html"

var (
	hjjjTableRe = regexp.MustCompile(`(?s)<table[^>]*>(.*?)</table>`)
	hjjjRowRe   = regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`)
	hjjjCellRe  = regexp.MustCompile(`(?s)<t[dh][^>]*>(.*?)</t[dh]>`)
	hjjjTagRe   = regexp.MustCompile(`<[^>]+>`)
	hjjjPriceRe = regexp.MustCompile(`([\d.]+)\s*元/克`)
)

// hjjjBrands 金店表品牌名 → symbol。
var hjjjBrands = map[string]string{
	"周大福": "BRAND.CTF.RETAIL",
	"老凤祥": "BRAND.LFX.RETAIL",
	"老庙":  "BRAND.LM.RETAIL",
	"周生生": "BRAND.CSS.RETAIL",
	"周六福": "BRAND.ZLF.RETAIL.999",
	"菜百":  "BRAND.CB.RETAIL",
	"周大生": "BRAND.CTD.RETAIL",
}

var hjjjBanks = map[string]string{
	"工商银行": "BANK.ICBC.BAR",
	"中国银行": "BANK.BOC.BAR",
	"建设银行": "BANK.CCB.BAR",
	"农业银行": "BANK.ABC.BAR",
}

var hjjjRecycle = map[string]string{
	"黄金回收价格":   "RECYCLE.MARKET.GENERAL",
	"22k金回收价格": "RECYCLE.MARKET.K22",
	"18k金回收价格": "RECYCLE.MARKET.K18",
}

func (f *HJJJFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	want := make(map[string]bool)
	for _, s := range symbols {
		want[s] = true
	}
	raw, err := f.client.Get(ctx, hjjjURL)
	if err != nil {
		return nil, err
	}
	html := string(raw)
	tables := hjjjTableRe.FindAllStringSubmatch(html, -1)
	if len(tables) < 4 {
		return nil, fmt.Errorf("huangjinjiage 表格数不足: got %d", len(tables))
	}

	now := time.Now()
	out := make(map[string]PricePoint)
	// table 1 = 金店价；table 2 = 银行金条；table 3 = 回收价
	f.parseStoreTable(tables[1][1], want, out, now)
	f.parseBankTable(tables[2][1], want, out, now)
	f.parseRecycleTable(tables[3][1], want, out, now)
	return out, nil
}

func cells(row string) []string {
	var out []string
	for _, c := range hjjjCellRe.FindAllStringSubmatch(row, -1) {
		out = append(out, strings.TrimSpace(hjjjTagRe.ReplaceAllString(c[1], "")))
	}
	return out
}

// parsePrice 从 "1137元/克" 提取价格。
func hjjjPrice(s string) (float64, bool) {
	m := hjjjPriceRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	p, err := strconv.ParseFloat(m[1], 64)
	if err != nil || p <= 0 {
		return 0, false
	}
	return p, true
}

func (f *HJJJFetcher) parseStoreTable(t HTML, want map[string]bool, out map[string]PricePoint, now time.Time) {
	for _, row := range hjjjRowRe.FindAllStringSubmatch(string(t), -1) {
		c := cells(row[1])
		if len(c) < 5 {
			continue
		}
		// 页面用全称（老庙黄金/菜百首饰），按前缀包含匹配
		var sym string
		for name, s := range hjjjBrands {
			if strings.Contains(c[0], name) {
				sym = s
				break
			}
		}
		if sym == "" || !want[sym] {
			continue
		}
		price, ok := hjjjPrice(c[2])
		if !ok {
			continue
		}
		quoteTime := now
		if d, err := time.ParseInLocation("2006年01月02日", strings.TrimSpace(c[len(c)-1]), Cst); err == nil {
			quoteTime = d
		}
		out[sym] = PricePoint{
			Source: f.Name(), Symbol: sym, PriceType: PriceTypeBrandRetail,
			Price: price, Currency: "CNY", Unit: "g",
			QuoteTime: quoteTime, TradeDate: TradeDateOf(quoteTime), FetchedAt: now,
		}
	}
}

func (f *HJJJFetcher) parseBankTable(t HTML, want map[string]bool, out map[string]PricePoint, now time.Time) {
	for _, row := range hjjjRowRe.FindAllStringSubmatch(string(t), -1) {
		c := cells(row[1])
		if len(c) < 4 {
			continue
		}
		sym, ok := hjjjBanks[c[0]]
		if !ok || !want[sym] {
			continue
		}
		price, ok := hjjjPrice(c[2])
		if !ok {
			continue
		}
		// 银行表报价时间只有 HH:MM:SS，拼当日日期；
		// 页面滞后（节假日/站点故障未更新）时拼出的是未来时刻，钳到 now
		quoteTime := now
		if tm, err := time.ParseInLocation("15:04:05", strings.TrimSpace(c[len(c)-1]), Cst); err == nil {
			y, m, d := now.In(Cst).Date()
			quoteTime = time.Date(y, m, d, tm.Hour(), tm.Minute(), tm.Second(), 0, Cst)
		}
		if quoteTime.After(now) {
			quoteTime = now
		}
		out[sym] = PricePoint{
			Source: f.Name(), Symbol: sym, PriceType: PriceTypeBankBar,
			Price: price, Currency: "CNY", Unit: "g",
			QuoteTime: quoteTime, TradeDate: TradeDateOf(quoteTime), FetchedAt: now,
		}
	}
}

func (f *HJJJFetcher) parseRecycleTable(t HTML, want map[string]bool, out map[string]PricePoint, now time.Time) {
	for _, row := range hjjjRowRe.FindAllStringSubmatch(string(t), -1) {
		c := cells(row[1])
		if len(c) < 4 {
			continue
		}
		sym, ok := hjjjRecycle[c[0]]
		if !ok || !want[sym] {
			continue
		}
		price, ok := hjjjPrice(c[1])
		if !ok {
			continue
		}
		quoteTime := now
		if d, err := time.ParseInLocation("2006年01月02日", strings.TrimSpace(c[len(c)-1]), Cst); err == nil {
			quoteTime = d
		}
		out[sym] = PricePoint{
			Source: f.Name(), Symbol: sym, PriceType: PriceTypeMarketRecycle,
			Price: price, Currency: "CNY", Unit: "g",
			QuoteTime: quoteTime, TradeDate: TradeDateOf(quoteTime), FetchedAt: now,
		}
	}
}

// HTML 仅是 string 别名，让签名更可读。
type HTML = string
