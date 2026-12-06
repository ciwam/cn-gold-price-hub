package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ICBCFetcher 工商银行免登录行情接口（方案 §2.2）。
// POST https://mybank.icbc.com.cn/servlet/AsynGetDataServlet，无需任何特殊头。
type ICBCFetcher struct {
	client *HTTPClient
}

func NewICBCFetcher(client *HTTPClient) *ICBCFetcher {
	return &ICBCFetcher{client: client}
}

func (f *ICBCFetcher) Name() string { return "icbc" }

func (f *ICBCFetcher) Symbols() []string {
	return []string{"BANK.ICBC.ACC", "BANK.ICBC.ACCUM", "BANK.ICBC.PAPER"}
}

const icbcURL = "https://mybank.icbc.com.cn/servlet/AsynGetDataServlet"

// 各 symbol 的 tranCode 与解析配置。
type icbcSym struct {
	tranCode  string
	extra     url.Values
	priceType string
	unit      string
}

var icbcSymbols = map[string]icbcSym{
	"BANK.ICBC.ACC":   {tranCode: "A00622", priceType: PriceTypeBankAccum, unit: "g"}, // 积存金 ActivePrice
	"BANK.ICBC.ACCUM": {tranCode: "A00505", priceType: PriceTypeBankAccum, unit: "g"}, // 如意金积存 buyprice（单位分）
	"BANK.ICBC.PAPER": {tranCode: "A00500", extra: url.Values{"Area_code": {"0200"}}, priceType: PriceTypeBankPaper, unit: "g"},
}

func (f *ICBCFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	now := time.Now()
	out := make(map[string]PricePoint)
	var errs []string
	for _, sym := range symbols {
		meta, ok := icbcSymbols[sym]
		if !ok {
			continue
		}
		form := url.Values{"tranCode": {meta.tranCode}}
		for k, v := range meta.extra {
			form[k] = v
		}
		raw, err := f.client.PostForm(ctx, icbcURL, form)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", sym, err))
			continue
		}
		pp, err := f.parse(sym, meta, raw, now)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", sym, err))
			continue
		}
		out[sym] = pp
	}
	if len(out) == 0 && len(errs) > 0 {
		return nil, fmt.Errorf("icbc 全部失败: %s", strings.Join(errs, "; "))
	}
	return out, nil
}

// icbcResp 通用外壳：TranErrorCode + 数据数组。
type icbcResp struct {
	TranErrorCode string `json:"TranErrorCode"`
	RF            []struct {
		ProductName string `json:"ProductName"`
		ActivePrice string `json:"ActivePrice"`
		SellPrice   string `json:"SellPrice"`
		ActiveDate  string `json:"ActiveDate"`
	} `json:"rf"`
	PronoInfo []struct {
		BuyPrice  string `json:"buyprice"`
		SellPrice string `json:"sellprice"`
	} `json:"pronoinfo"`
	FreeTips []struct {
		ProdCode  string `json:"prodcode"`
		BuyPrice  string `json:"buyprice"`
		SellPrice string `json:"sellprice"`
		MetalName string `json:"metalname"`
	} `json:"market"`
}

func (f *ICBCFetcher) parse(sym string, meta icbcSym, raw []byte, now time.Time) (PricePoint, error) {
	var resp icbcResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		return PricePoint{}, fmt.Errorf("JSON 解析: %w", err)
	}
	if resp.TranErrorCode != "" && resp.TranErrorCode != "0" {
		return PricePoint{}, fmt.Errorf("业务错误码 %s", resp.TranErrorCode)
	}

	var price float64
	var err error
	switch sym {
	case "BANK.ICBC.ACC":
		// 积存金：展示 ActivePrice（最新价），RegPrice 为定投价仅存档
		if len(resp.RF) == 0 {
			return PricePoint{}, fmt.Errorf("rf 为空")
		}
		price, err = strconv.ParseFloat(resp.RF[0].ActivePrice, 64)
	case "BANK.ICBC.ACCUM":
		// 如意金积存：buyprice 单位为分（82815 = 828.15 元/克）
		if len(resp.PronoInfo) == 0 {
			return PricePoint{}, fmt.Errorf("pronoinfo 为空")
		}
		price, err = strconv.ParseFloat(resp.PronoInfo[0].BuyPrice, 64)
		if err == nil {
			price /= 100
		}
	case "BANK.ICBC.PAPER":
		// 账户贵金属：freeTips 数组里找人民币账户黄金
		found := false
		for _, tip := range resp.FreeTips {
			if strings.Contains(tip.MetalName, "人民币账户黄金") {
				price, err = strconv.ParseFloat(tip.BuyPrice, 64)
				found = true
				break
			}
		}
		if !found {
			return PricePoint{}, fmt.Errorf("未找到人民币账户黄金条目")
		}
	}
	if err != nil {
		return PricePoint{}, fmt.Errorf("价格解析: %w", err)
	}
	if price <= 0 {
		return PricePoint{}, fmt.Errorf("价格 %.2f 非正", price)
	}
	return PricePoint{
		Source:    f.Name(),
		Symbol:    sym,
		PriceType: meta.priceType,
		Price:     price,
		Currency:  "CNY",
		Unit:      meta.unit,
		// 接口无报价时间戳，只能用抓取时刻（方案 §2.2 已知限制）
		QuoteTime: now,
		TradeDate: TradeDateOf(now),
		FetchedAt: now,
	}, nil
}
