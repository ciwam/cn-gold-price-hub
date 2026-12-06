package fetcher

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// PriceType 口径标签（方案 §四 枚举，钉死值）。
const (
	PriceTypeExchangeBase    = "exchange_base" // SGE 现货
	PriceTypeFutures         = "futures"       // 沪金期货
	PriceTypeIntl            = "intl"          // 伦敦金/COMEX
	PriceTypeBankBar         = "bank_investment_bar"
	PriceTypeBankAccum       = "bank_accumulation"
	PriceTypeBankPaper       = "bank_paper_gold"
	PriceTypeBrandRetail     = "brand_retail"
	PriceTypeBrandBar        = "brand_investment_bar"
	PriceTypeBrandRecycle    = "brand_recycle"
	PriceTypeBrandExchange   = "brand_exchange_deduct"
	PriceTypeMarketRecycle   = "market_recycle"
	PriceTypeRecycleEstimate = "recycle_estimate"
	PriceTypeSHAU            = "shau_benchmark"
)

// PricePoint 一条价格数据点（方案 §四 钉死结构）。
type PricePoint struct {
	Source    string    // 数据源名，如 sina / icbc / jijinhao
	Symbol    string    // 规范品种名，如 SGE.AU9999（附录 A）
	PriceType string    // 口径标签
	Price     float64   // 统一为 CNY/克（intl 为 USD/oz）
	Currency  string    // 原始口径币种 CNY / USD / HKD
	Unit      string    // 原始口径单位 g / oz / liang
	QuoteTime time.Time // 上游报价时间（naive 时间按 Asia/Shanghai 解释）
	TradeDate string    // 业务日期 YYYY-MM-DD，按 TradeDateOf 规则判定
	FetchedAt time.Time // 本机抓取时间
}

// ValidateErr 校验失败错误，包装具体原因。
type ValidateErr struct {
	Symbol string
	Reason string
}

func (e *ValidateErr) Error() string {
	return fmt.Sprintf("sanity 校验失败 %s: %s", e.Symbol, e.Reason)
}

// ErrStale 由 decorator 标记：来源连续失败超阈值，数据不可信。
var ErrStale = errors.New("source stale")

func min2(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Fetcher 所有数据源的统一接口。返回 map 以 symbol 为键；
// 部分成功部分失败时返回已成功的部分与合并后的 error。
type Fetcher interface {
	Name() string
	// Symbols 该 fetcher 支持的全部规范 symbol（fetchtest 默认全集）。
	Symbols() []string
	Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error)
}
