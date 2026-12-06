package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// JijinhaoFetcher 金投 jijinhao 行情接口（方案 §2.2/附录 A）。
// realtime/quotejs.htm 批量取实时价；history/quotejs.htm 取日更历史价。
// 需 Referer（cngold.org 域）与浏览器 UA；返回顺序不保证，按 q124 匹配。
type JijinhaoFetcher struct {
	client *HTTPClient
}

func NewJijinhaoFetcher(client *HTTPClient) *JijinhaoFetcher {
	return &JijinhaoFetcher{client: client}
}

func (f *JijinhaoFetcher) Name() string { return "jijinhao" }

// jijinhaoSymbols 规范 symbol → JO_ code 与元信息（方案附录 A）。
type jijinhaoSym struct {
	code      string
	priceType string
	variant   string // realtime 或 history（金条挂牌价用 history 即可，两者 code 相同）
}

var jijinhaoSymbols = map[string]jijinhaoSym{
	// 银行金条（日更）
	"BANK.ICBC.BAR":      {code: "JO_78650", priceType: PriceTypeBankBar},
	"BANK.CCB.BAR":       {code: "JO_78648", priceType: PriceTypeBankBar},
	"BANK.BOC.BAR":       {code: "JO_78649", priceType: PriceTypeBankBar},
	"BANK.ABC.BAR":       {code: "JO_321178", priceType: PriceTypeBankBar},
	"BANK.PINGAN.BAR":    {code: "JO_78656", priceType: PriceTypeBankBar},
	"BANK.SPDB.BAR":      {code: "JO_94699", priceType: PriceTypeBankBar},
	"BANK.CHINAGOLD.BAR": {code: "JO_78646", priceType: PriceTypeBankBar},
	// SGE 现货（实时兜底源）
	"SGE.AU9999": {code: "JO_71", priceType: PriceTypeExchangeBase},
	"SGE.AUTD":   {code: "JO_9753", priceType: PriceTypeExchangeBase},
	// 品牌零售（实时 code，附录 A）
	"BRAND.CTF.RETAIL":    {code: "JO_42660", priceType: PriceTypeBrandRetail},
	"BRAND.CSS.RETAIL":    {code: "JO_42625", priceType: PriceTypeBrandRetail},
	"BRAND.LM.RETAIL":     {code: "JO_42634", priceType: PriceTypeBrandRetail},
	"BRAND.CTF.BAR.CRAFT": {code: "JO_56037", priceType: PriceTypeBrandBar},
}

func (f *JijinhaoFetcher) Symbols() []string {
	return []string{
		"BANK.ICBC.BAR", "BANK.CCB.BAR", "BANK.BOC.BAR", "BANK.ABC.BAR",
		"BANK.PINGAN.BAR", "BANK.SPDB.BAR", "BANK.CHINAGOLD.BAR",
		"SGE.AU9999", "SGE.AUTD",
		"BRAND.CTF.RETAIL", "BRAND.CSS.RETAIL", "BRAND.LM.RETAIL", "BRAND.CTF.BAR.CRAFT",
	}
}

// jijinhaoQuote 关键字段：q124=code, q63=现价, q1=最新价, q59=更新时间, q70=涨跌。
type jijinhaoQuote struct {
	Q124 string `json:"q124"`
	Q63  string `json:"q63"`
	Q1   string `json:"q1"`
	Q59  string `json:"q59"`
	Q70  string `json:"q70"`
}

type jijinhaoResp struct {
	Data []struct {
		Quote jijinhaoQuote `json:"quote"`
	} `json:"data"`
}

func (f *JijinhaoFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	var codes []string
	codeToSym := make(map[string]string)
	for _, sym := range symbols {
		meta, ok := jijinhaoSymbols[sym]
		if !ok {
			continue
		}
		codes = append(codes, meta.code)
		codeToSym[meta.code] = sym
	}
	if len(codes) == 0 {
		return map[string]PricePoint{}, nil
	}

	// q59 新鲜度过滤由调用方（scheduler）配合日更语义处理；此处解析后全部返回
	raw, err := f.client.Get(ctx, "https://api.jijinhao.com/realtime/quotejs.htm?codes="+strings.Join(codes, ","))
	if err != nil {
		return nil, err
	}
	body, err := stripVarShell(string(raw))
	if err != nil {
		return nil, err
	}
	var resp []jijinhaoResp
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		return nil, fmt.Errorf("jijinhao JSON 解析: %w", err)
	}

	now := time.Now()
	out := make(map[string]PricePoint)
	for _, item := range resp {
		for _, d := range item.Data {
			q := d.Quote
			sym, ok := codeToSym[q.Q124]
			if !ok {
				continue
			}
			priceStr := q.Q63
			if priceStr == "" {
				priceStr = q.Q1
			}
			var price float64
			if _, err := fmt.Sscanf(priceStr, "%f", &price); err != nil || price <= 0 {
				continue
			}
			quoteTime := now
			if q.Q59 != "" {
				if t, err := time.ParseInLocation("2006-01-02 15:04:05", q.Q59, Cst); err == nil {
					quoteTime = t
				}
			}
			out[sym] = PricePoint{
				Source:    f.Name(),
				Symbol:    sym,
				PriceType: jijinhaoSymbols[sym].priceType,
				Price:     price,
				Currency:  "CNY",
				Unit:      "g",
				QuoteTime: quoteTime,
				TradeDate: TradeDateOf(quoteTime),
				FetchedAt: now,
			}
		}
	}
	return out, nil
}
