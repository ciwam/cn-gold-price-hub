package fetcher

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TencentFetcher 腾讯行情（方案 §2.1：免 Referer、无 SGE 品种，国际盘备用源）。
// https://qt.gtimg.cn/q=hf_XAU,hf_GC  GBK，字段布局与新浪 hf_* 同构：
// v_hf_XAU="价,涨跌,买,卖,高,低,时间,昨收,开盘,0,0,0,日期,名称"
type TencentFetcher struct {
	client *HTTPClient
}

func NewTencentFetcher(client *HTTPClient) *TencentFetcher {
	return &TencentFetcher{client: client}
}

func (f *TencentFetcher) Name() string { return "tencent" }

func (f *TencentFetcher) Symbols() []string {
	return []string{"XAU.USD", "XAU.GC"}
}

// tencentSymbols 规范 symbol → 腾讯代码（字段下标与新浪 hf_* 一致：价 0 / 时间 6 / 日期 12）。
var tencentSymbols = map[string]string{
	"XAU.USD": "hf_XAU",
	"XAU.GC":  "hf_GC",
}

func (f *TencentFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	var codes []string
	codeToSym := make(map[string]string)
	for _, sym := range symbols {
		code, ok := tencentSymbols[sym]
		if !ok {
			continue
		}
		codes = append(codes, code)
		codeToSym[code] = sym
	}
	if len(codes) == 0 {
		return map[string]PricePoint{}, nil
	}

	url := "https://qt.gtimg.cn/q=" + strings.Join(codes, ",")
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
		if len(fields) <= 12 {
			continue
		}
		price, err := strconv.ParseFloat(strings.TrimSpace(fields[0]), 64)
		if err != nil || price <= 0 {
			if firstErr == nil {
				firstErr = fmt.Errorf("tencent %s 价格解析失败: %q", sym, fields[0])
			}
			continue
		}
		quoteTime := parseSinaQuoteTime(fields, 6, 12, now)
		out[sym] = PricePoint{
			Source: f.Name(), Symbol: sym, PriceType: PriceTypeIntl,
			Price: price, Currency: "USD", Unit: "oz",
			QuoteTime: quoteTime, TradeDate: TradeDateOf(quoteTime), FetchedAt: now,
		}
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未解析到任何行情（响应 %d 字节）", len(text))
	}
	return out, nil
}
