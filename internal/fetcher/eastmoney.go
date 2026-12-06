package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// EastmoneyFetcher 东方财富行情（方案 §2.1：JSON 字段全；海外网络实测不稳，
// 作为降级链备用源，境内可达时启用）。
// https://push2.eastmoney.com/api/qt/ulist.np/get?secids=118.AUTD,118.AU9999,113.aum
// secids 市场前缀：118=上金所 113=沪金期货 101=伦敦金（字段 f43=最新价，×1000 整数）
type EastmoneyFetcher struct {
	client *HTTPClient
}

func NewEastmoneyFetcher(client *HTTPClient) *EastmoneyFetcher {
	return &EastmoneyFetcher{client: client}
}

func (f *EastmoneyFetcher) Name() string { return "eastmoney" }

func (f *EastmoneyFetcher) Symbols() []string {
	return []string{"SGE.AU9999", "SGE.AUTD", "SHFE.AU0"}
}

// emSymbols 规范 symbol → 东财 secid 与元信息。
var emSymbols = map[string]struct {
	secid     string
	priceType string
	currency  string
	unit      string
}{
	"SGE.AU9999": {secid: "118.AU9999", priceType: PriceTypeExchangeBase, currency: "CNY", unit: "g"},
	"SGE.AUTD":   {secid: "118.AUTD", priceType: PriceTypeExchangeBase, currency: "CNY", unit: "g"},
	"SHFE.AU0":   {secid: "113.aum", priceType: PriceTypeFutures, currency: "CNY", unit: "g"},
}

type emResp struct {
	Data struct {
		Diff []struct {
			F12 string `json:"f12"` // 代码
			F14 string `json:"f14"` // 名称
			F43 int64  `json:"f43"` // 最新价 ×1000
			F86 string `json:"f86"` // 时间戳（秒）
		} `json:"diff"`
	} `json:"data"`
}

func (f *EastmoneyFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	var secids []string
	idToSym := make(map[string]string)
	for _, sym := range symbols {
		meta, ok := emSymbols[sym]
		if !ok {
			continue
		}
		secids = append(secids, meta.secid)
		idToSym[meta.secid] = sym
	}
	if len(secids) == 0 {
		return map[string]PricePoint{}, nil
	}

	url := "https://push2.eastmoney.com/api/qt/ulist.np/get?fltt=2&fields=f12,f14,f43,f86&secids=" +
		strings.Join(secids, ",")
	raw, err := f.client.Get(ctx, url)
	if err != nil {
		return nil, err
	}
	var resp emResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("JSON: %w", err)
	}
	if len(resp.Data.Diff) == 0 {
		return nil, fmt.Errorf("data.diff 为空（上游可能不可达）")
	}

	now := time.Now()
	out := make(map[string]PricePoint)
	var firstErr error
	for _, d := range resp.Data.Diff {
		sym, ok := idToSym[d.F12]
		if !ok {
			continue
		}
		meta := emSymbols[sym]
		if d.F43 <= 0 {
			if firstErr == nil {
				firstErr = fmt.Errorf("em %s 价格异常: %d", sym, d.F43)
			}
			continue
		}
		quoteTime := now
		if d.F86 != "" {
			if sec, err := strconv.ParseInt(d.F86, 10, 64); err == nil && sec > 0 {
				quoteTime = time.Unix(sec, 0).In(Cst)
			}
		}
		out[sym] = PricePoint{
			Source:    f.Name(),
			Symbol:    sym,
			PriceType: meta.priceType,
			Price:     float64(d.F43) / 1000,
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
	if len(out) == 0 {
		return nil, fmt.Errorf("未匹配到任何 secid（返回 %d 条）", len(resp.Data.Diff))
	}
	return out, nil
}
