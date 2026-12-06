package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// BrandFetcher 三家品牌官方 API（方案 §2.3）：周大福 / 六福 / 周六福，均免鉴权。
type BrandFetcher struct {
	client *HTTPClient
}

func NewBrandFetcher(client *HTTPClient) *BrandFetcher {
	return &BrandFetcher{client: client}
}

func (f *BrandFetcher) Name() string { return "brand" }

func (f *BrandFetcher) Symbols() []string {
	return []string{
		"BRAND.CTF.RETAIL", "BRAND.CTF.BAR.CRAFT", "BRAND.CTF.INVEST", "BRAND.CTF.RECYCLE",
		"BRAND.LKF.RETAIL", "BRAND.LKF.RECYCLE", "BRAND.LKF.EXCHANGE",
		"BRAND.ZLF.RETAIL.999", "BRAND.ZLF.RETAIL.9999",
	}
}

func (f *BrandFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	now := time.Now()
	out := make(map[string]PricePoint)
	var errs []string
	want := make(map[string]bool)
	for _, s := range symbols {
		want[s] = true
	}

	if err := f.fetchCTF(ctx, want, out, now); err != nil {
		errs = append(errs, "ctf: "+err.Error())
	}
	if err := f.fetchLKF(ctx, want, out, now); err != nil {
		errs = append(errs, "lukfook: "+err.Error())
	}
	if err := f.fetchZLF(ctx, want, out, now); err != nil {
		errs = append(errs, "zlf: "+err.Error())
	}
	if len(out) == 0 && len(errs) > 0 {
		return nil, fmt.Errorf("brand 全部失败: %s", strings.Join(errs, "; "))
	}
	return out, nil
}

// ---- 周大福 ----
// 响应: {"code":200, "data":{"inputTime":"...", "goldPriceDailyListVO":[
//   {"categoryName":"零售金价", "goldPriceInfoListVO":[{"displayName":"足金", "goldPrice":1137.0, "todayDate":"..."}]}, ...]}}

type ctfResp struct {
	Code int `json:"code"`
	Data struct {
		InputTime string `json:"inputTime"`
		List      []struct {
			CategoryName string `json:"categoryName"`
			Items        []struct {
				OriginalName string  `json:"originalName"`
				DisplayName  string  `json:"displayName"`
				SecondName   string  `json:"secondDisplayName"`
				GoldPrice    float64 `json:"goldPrice"`
				TodayDate    string  `json:"todayDate"`
			} `json:"goldPriceInfoListVO"`
		} `json:"goldPriceDailyListVO"`
	} `json:"data"`
}

func (f *BrandFetcher) fetchCTF(ctx context.Context, want map[string]bool, out map[string]PricePoint, now time.Time) error {
	needAny := want["BRAND.CTF.RETAIL"] || want["BRAND.CTF.BAR.CRAFT"] || want["BRAND.CTF.INVEST"] || want["BRAND.CTF.RECYCLE"]
	if !needAny {
		return nil
	}
	u := "https://api2.ctfmall.com/gateway/ctfmall-common2-server/common/ctfTodayGoldPriceNew?timestamp=" +
		strconv.FormatInt(now.UnixMilli(), 10)
	raw, err := f.client.Get(ctx, u)
	if err != nil {
		return err
	}
	var resp ctfResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("CTF JSON: %w", err)
	}
	quoteTime := now
	if resp.Data.InputTime != "" {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", resp.Data.InputTime, Cst); err == nil {
			quoteTime = t
		}
	}
	for _, group := range resp.Data.List {
		for _, item := range group.Items {
			if item.GoldPrice <= 0 {
				continue
			}
			// displayName 区分子类（方案 §2.3 钉死）：足金=零售；工艺金章金条类/投资黄金类=两档投资金
			var sym string
			switch {
			case strings.Contains(item.DisplayName, "回收") || strings.Contains(item.OriginalName, "回收"):
				sym = "BRAND.CTF.RECYCLE"
			case strings.Contains(item.DisplayName, "工艺金"):
				sym = "BRAND.CTF.BAR.CRAFT"
			case strings.Contains(item.DisplayName, "投资"):
				sym = "BRAND.CTF.INVEST"
			case strings.Contains(item.DisplayName, "足金"):
				sym = "BRAND.CTF.RETAIL"
			default:
				continue
			}
			if !want[sym] {
				continue
			}
			out[sym] = PricePoint{
				Source: f.Name(), Symbol: sym, PriceType: priceTypeOf(sym),
				Price: item.GoldPrice, Currency: "CNY", Unit: "g",
				QuoteTime: quoteTime, TradeDate: TradeDateOf(quoteTime), FetchedAt: now,
			}
		}
	}
	return nil
}

// ---- 六福 ----
// 响应: {"status":1, "data":{"record_date":"...", "group":[{"GoldS":1164.8, "GoldB":926, "GoldT":966.1}, ...]}}

type lkfResp struct {
	Status int `json:"status"`
	Data   struct {
		RecordDate string `json:"record_date"`
		Group      []struct {
			GoldS float64 `json:"GoldS"`
			GoldB float64 `json:"GoldB"`
			GoldT float64 `json:"GoldT"`
		} `json:"group"`
	} `json:"data"`
}

func (f *BrandFetcher) fetchLKF(ctx context.Context, want map[string]bool, out map[string]PricePoint, now time.Time) error {
	if !want["BRAND.LKF.RETAIL"] && !want["BRAND.LKF.RECYCLE"] && !want["BRAND.LKF.EXCHANGE"] {
		return nil
	}
	raw, err := f.client.Get(ctx, "https://www.lukfook.com/api/goldprice/page")
	if err != nil {
		return err
	}
	var resp lkfResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("LKF JSON: %w", err)
	}
	if resp.Status != 1 || len(resp.Data.Group) == 0 {
		return fmt.Errorf("LKF 状态异常 status=%d", resp.Status)
	}
	g := resp.Data.Group[0] // 第一组为人民币（元/克），后续为港元/两
	quoteTime := now
	if resp.Data.RecordDate != "" {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", resp.Data.RecordDate, Cst); err == nil {
			quoteTime = t
		}
	}
	items := []struct {
		sym   string
		price float64
	}{
		{"BRAND.LKF.RETAIL", g.GoldS},
		{"BRAND.LKF.RECYCLE", g.GoldB},
		{"BRAND.LKF.EXCHANGE", g.GoldT},
	}
	for _, it := range items {
		if !want[it.sym] || it.price <= 0 {
			continue
		}
		out[it.sym] = PricePoint{
			Source: f.Name(), Symbol: it.sym, PriceType: priceTypeOf(it.sym),
			Price: it.price, Currency: "CNY", Unit: "g",
			QuoteTime: quoteTime, TradeDate: TradeDateOf(quoteTime), FetchedAt: now,
		}
	}
	return nil
}

// ---- 周六福 ----
// 响应: {"code":0, "data":[{"title":"足金999‰", "price":"1132", "updateTime":"..."}, ...]}

type zlfResp struct {
	Code int `json:"code"`
	Data []struct {
		Title      string `json:"title"`
		Price      string `json:"price"`
		UpdateTime string `json:"updateTime"`
	} `json:"data"`
}

func (f *BrandFetcher) fetchZLF(ctx context.Context, want map[string]bool, out map[string]PricePoint, now time.Time) error {
	if !want["BRAND.ZLF.RETAIL.999"] && !want["BRAND.ZLF.RETAIL.9999"] {
		return nil
	}
	raw, err := f.client.Get(ctx, "https://mrg-yun.zlf.cn/admin/goldPrice/getPub")
	if err != nil {
		return err
	}
	var resp zlfResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("ZLF JSON: %w", err)
	}
	if resp.Code != 0 {
		return fmt.Errorf("ZLF 业务错误 code=%d", resp.Code)
	}
	for _, item := range resp.Data {
		// 排除铂金（"足铂999‰" 也含 "999"，会误匹配到铂金价 548）
		if strings.Contains(item.Title, "铂") {
			continue
		}
		var sym string
		switch {
		case strings.Contains(item.Title, "999.9"):
			sym = "BRAND.ZLF.RETAIL.9999"
		case strings.Contains(item.Title, "999"):
			sym = "BRAND.ZLF.RETAIL.999"
		default:
			continue
		}
		if !want[sym] {
			continue
		}
		price, err := strconv.ParseFloat(item.Price, 64)
		if err != nil || price <= 0 {
			continue
		}
		quoteTime := now
		if item.UpdateTime != "" {
			if t, err := time.ParseInLocation("2006-01-02 15:04:05", item.UpdateTime, Cst); err == nil {
				quoteTime = t
			}
		}
		out[sym] = PricePoint{
			Source: f.Name(), Symbol: sym, PriceType: priceTypeOf(sym),
			Price: price, Currency: "CNY", Unit: "g",
			QuoteTime: quoteTime, TradeDate: TradeDateOf(quoteTime), FetchedAt: now,
		}
	}
	return nil
}

func priceTypeOf(sym string) string {
	switch {
	case strings.HasSuffix(sym, "RECYCLE"):
		return PriceTypeBrandRecycle
	case strings.HasSuffix(sym, "EXCHANGE"):
		return PriceTypeBrandExchange
	case strings.Contains(sym, "BAR") || strings.Contains(sym, "INVEST"):
		return PriceTypeBrandBar
	default:
		return PriceTypeBrandRetail
	}
}
