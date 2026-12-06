package fetcher

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SinaFetcher 新浪财经行情接口（方案 §2.1）。
// https://hq.sinajs.cn/list=gds_AUTD,gds_AU9999,...  需 Referer: https://finance.sina.com.cn，GBK 编码。
type SinaFetcher struct {
	client *HTTPClient
}

func NewSinaFetcher(client *HTTPClient) *SinaFetcher {
	return &SinaFetcher{client: client}
}

func (f *SinaFetcher) Name() string { return "sina" }

// Symbols 支持的全部规范 symbol。
func (f *SinaFetcher) Symbols() []string {
	return []string{"SGE.AU9999", "SGE.AUTD", "SGE.AU100G", "SGE.MAUTD", "SGE.AGTD", "SHFE.AU0", "XAU.USD", "XAU.GC"}
}

// sinaSymbols 规范 symbol → 新浪代码与元信息。
type sinaSym struct {
	code      string // hq.sinajs 代码
	priceType string
	currency  string
	unit      string
	priceIdx  int // 响应字段下标（最新价）
	timeIdx   int // 时间下标
	dateIdx   int // 日期下标
}

var sinaSymbols = map[string]sinaSym{
	"SGE.AU9999": {code: "gds_AU9999", priceType: PriceTypeExchangeBase, currency: "CNY", unit: "g", priceIdx: 0, timeIdx: 6, dateIdx: 12},
	"SGE.AUTD":   {code: "gds_AUTD", priceType: PriceTypeExchangeBase, currency: "CNY", unit: "g", priceIdx: 0, timeIdx: 6, dateIdx: 12},
	"SGE.AU100G": {code: "gds_AU100G", priceType: PriceTypeExchangeBase, currency: "CNY", unit: "g", priceIdx: 0, timeIdx: 6, dateIdx: 12},
	"SGE.MAUTD":  {code: "gds_MAUTD", priceType: PriceTypeExchangeBase, currency: "CNY", unit: "g", priceIdx: 0, timeIdx: 6, dateIdx: 12},
	"SGE.AGTD":   {code: "gds_AGTD", priceType: PriceTypeExchangeBase, currency: "CNY", unit: "kg", priceIdx: 0, timeIdx: 6, dateIdx: 12},
	"SHFE.AU0":   {code: "nf_AU0", priceType: PriceTypeFutures, currency: "CNY", unit: "g", priceIdx: 8, timeIdx: 1, dateIdx: 17},
	"XAU.USD":    {code: "hf_XAU", priceType: PriceTypeIntl, currency: "USD", unit: "oz", priceIdx: 0, timeIdx: 6, dateIdx: 12},
	"XAU.GC":     {code: "hf_GC", priceType: PriceTypeIntl, currency: "USD", unit: "oz", priceIdx: 0, timeIdx: 6, dateIdx: 12},
}

var sinaVarRe = regexp.MustCompile(`var hq_str_([a-zA-Z0-9_]+)="([^"]*)"`)

func (f *SinaFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	// 只处理本 fetcher 支持的 symbol
	var codes []string
	codeToSym := make(map[string]string)
	for _, sym := range symbols {
		meta, ok := sinaSymbols[sym]
		if !ok {
			continue
		}
		codes = append(codes, meta.code)
		codeToSym[meta.code] = sym
	}
	if len(codes) == 0 {
		return map[string]PricePoint{}, nil
	}

	url := "https://hq.sinajs.cn/list=" + strings.Join(codes, ",")
	raw, err := f.client.Get(ctx, url)
	if err != nil {
		return nil, err
	}
	text, err := DecodeGBK(raw)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	out := make(map[string]PricePoint)
	var firstErr error
	for _, m := range sinaVarRe.FindAllStringSubmatch(text, -1) {
		code, body := m[1], m[2]
		sym, ok := codeToSym[code]
		if !ok {
			continue
		}
		fields := strings.Split(body, ",")
		meta := sinaSymbols[sym]
		if meta.priceIdx >= len(fields) {
			continue
		}
		price, err := strconv.ParseFloat(strings.TrimSpace(fields[meta.priceIdx]), 64)
		if err != nil || price <= 0 {
			if firstErr == nil {
				firstErr = fmt.Errorf("sina %s 价格解析失败: %q", sym, fields[meta.priceIdx])
			}
			continue
		}
		quoteTime := parseSinaQuoteTime(fields, meta.timeIdx, meta.dateIdx, now)
		out[sym] = PricePoint{
			Source:    f.Name(),
			Symbol:    sym,
			PriceType: meta.priceType,
			Price:     price,
			Currency:  meta.currency,
			Unit:      meta.unit,
			QuoteTime: quoteTime,
			TradeDate: TradeDateOf(quoteTime),
			FetchedAt: now,
		}
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// parseSinaQuoteTime 时间/日期字段解析；缺失或非法时回退到抓取时刻。
func parseSinaQuoteTime(fields []string, timeIdx, dateIdx int, fallback time.Time) time.Time {
	tm, date := "", ""
	if timeIdx < len(fields) {
		tm = strings.TrimSpace(fields[timeIdx])
	}
	if dateIdx < len(fields) {
		date = strings.TrimSpace(fields[dateIdx])
	}
	if date != "" && tm != "" {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", date+" "+tm, Cst); err == nil {
			return t
		}
		// hf_* 的时间可能带时区外的格式，逐段尝试
		if t, err := time.ParseInLocation("2006-01-02 15:04", date+" "+tm[:min(len(tm), 5)], Cst); err == nil {
			return t
		}
	}
	return fallback
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
