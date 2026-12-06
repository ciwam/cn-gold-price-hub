package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// JDFetcher 京东金融黄金接口（方案 §2.2）：浙商银行积存金，免 key 免头。
type JDFetcher struct {
	client *HTTPClient
}

func NewJDFetcher(client *HTTPClient) *JDFetcher {
	return &JDFetcher{client: client}
}

func (f *JDFetcher) Name() string { return "jd" }

func (f *JDFetcher) Symbols() []string {
	return []string{"BANK.CZB.ACC"}
}

const jdGoldURL = "https://api.jdjygold.com/gw2/generic/produTools/h5/m/getGoldPrice"

func (f *JDFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	out := make(map[string]PricePoint)
	want := make(map[string]bool)
	for _, s := range symbols {
		want[s] = true
	}
	if !want["BANK.CZB.ACC"] {
		return out, nil
	}
	raw, err := f.client.Get(ctx, jdGoldURL+"?goldCode=CZB-JCJ")
	if err != nil {
		return nil, err
	}
	var resp struct {
		ResultCode int  `json:"resultCode"`
		Success    bool `json:"success"`
		ResultData struct {
			Code string `json:"code"`
			Data struct {
				LastPrice     float64 `json:"lastPrice"`
				HighPrice     float64 `json:"highPrice"`
				LowPrice      float64 `json:"lowPrice"`
				TradeDateTime struct {
					Year       int `json:"year"`
					MonthValue int `json:"monthValue"`
					DayOfMonth int `json:"dayOfMonth"`
					Hour       int `json:"hour"`
					Minute     int `json:"minute"`
					Second     int `json:"second"`
				} `json:"tradeDateTime"`
			} `json:"data"`
		} `json:"resultData"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("JD JSON: %w", err)
	}
	if !resp.Success {
		return nil, fmt.Errorf("JD success=false code=%d", resp.ResultCode)
	}
	d := resp.ResultData.Data
	if d.LastPrice <= 0 {
		return nil, fmt.Errorf("lastPrice 非正: %v", d.LastPrice)
	}
	// tradeDateTime 为无时区 LocalDateTime 字段组，按北京时间拼装
	now := time.Now()
	quoteTime := now
	td := d.TradeDateTime
	if td.Year > 0 {
		quoteTime = time.Date(td.Year, time.Month(td.MonthValue), td.DayOfMonth,
			td.Hour, td.Minute, td.Second, 0, Cst)
	}
	out["BANK.CZB.ACC"] = PricePoint{
		Source: f.Name(), Symbol: "BANK.CZB.ACC", PriceType: PriceTypeBankAccum,
		Price: d.LastPrice, Currency: "CNY", Unit: "g",
		QuoteTime: quoteTime, TradeDate: TradeDateOf(quoteTime), FetchedAt: now,
	}
	return out, nil
}
