package fetcher

import (
	"fmt"
	"math"
	"sync"
	"time"
)

// SanityParams 校验参数（方案 §四 运维参数表钉死值）。
type SanityParams struct {
	MinPrice      float64 // 价格下限，元/克
	MaxPrice      float64 // 价格上限，元/克
	DeviationPct  float64 // 与上一有效值偏离阈值（0-1，如 0.03 = 3%）
	OpenGrace     bool    // 开盘首笔豁免（报价时间距上一值超 16h 视为首笔）
	SessionFactor float64 // 交易时段切换（trade_date 变化）时的阈值放大倍数（默认 2）
}

// DefaultSanity 常规源参数：区间 (100, 5000)，偏离 4.5%。
// 实时阈值需容纳 SGE 现货盘中正常波动（2026-12-07 实测 3%~4% 的正常 tick 被旧值 3% 误拒）；
// 解析错位级别的异常（抓到别品种的价）通常偏离 >10%，4.5% 仍能拦住。
func DefaultSanity() SanityParams {
	return SanityParams{MinPrice: 100, MaxPrice: 5000, DeviationPct: 0.045, OpenGrace: true, SessionFactor: 2}
}

// DailySanity 日更源放宽参数：偏离 6%。
func DailySanity() SanityParams {
	p := DefaultSanity()
	p.DeviationPct = 0.06
	return p
}

// IntlSanity 国际盘参数：XAU.USD/XAU.GC 为 USD/盎司，与 CNY/克共用区间
// 会在金价破 5000 USD/oz 后全部被拒，单独放宽区间。
func IntlSanity() SanityParams {
	return SanityParams{MinPrice: 500, MaxPrice: 20000, DeviationPct: 0.045, OpenGrace: true, SessionFactor: 2}
}

// Validator 逐 symbol 记忆上一有效值，执行 sanity 校验。
// 内部有锁保护：sge 源会被实时 tick 与日更 tick 两个 goroutine 并发调用。
type Validator struct {
	mu            sync.Mutex
	params        SanityParams
	last          map[string]float64
	lastTime      map[string]time.Time
	lastTradeDate map[string]string
}

func NewValidator(params SanityParams) *Validator {
	return &Validator{
		params:        params,
		last:          make(map[string]float64),
		lastTime:      make(map[string]time.Time),
		lastTradeDate: make(map[string]string),
	}
}

// Validate 校验一条数据；通过则记录为该 symbol 的最新有效值。
func (v *Validator) Validate(pp PricePoint) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if math.IsNaN(pp.Price) || math.IsInf(pp.Price, 0) {
		return &ValidateErr{Symbol: pp.Symbol, Reason: fmt.Sprintf("价格非法: %v", pp.Price)}
	}
	if pp.Price <= v.params.MinPrice || pp.Price >= v.params.MaxPrice {
		return &ValidateErr{Symbol: pp.Symbol, Reason: fmt.Sprintf("价格 %.2f 超出合理区间 (%.0f, %.0f)", pp.Price, v.params.MinPrice, v.params.MaxPrice)}
	}
	if pp.QuoteTime.IsZero() {
		return &ValidateErr{Symbol: pp.Symbol, Reason: "缺少报价时间"}
	}
	if pp.QuoteTime.After(time.Now().Add(24 * time.Hour)) {
		return &ValidateErr{Symbol: pp.Symbol, Reason: fmt.Sprintf("报价时间在未来: %s", pp.QuoteTime)}
	}

	prev, ok := v.last[pp.Symbol]
	if ok {
		// 开盘首笔豁免：与上一有效值的报价时间差超过 16 小时视为隔日首笔
		if v.params.OpenGrace && pp.QuoteTime.Sub(v.lastTime[pp.Symbol]) > 16*time.Hour {
			v.record(pp)
			return nil
		}
		if prev > 0 {
			dev := math.Abs(pp.Price-prev) / prev
			// 交易时段切换（trade_date 变化，如日盘收盘→夜盘开盘）允许真实跳空：
			// 阈值放大 SessionFactor 倍（仍拦解析错位级别的异常），盘中维持原阈值
			limit := v.params.DeviationPct
			if pp.TradeDate != "" && pp.TradeDate != v.lastTradeDate[pp.Symbol] {
				limit *= v.sessionFactor()
			}
			if dev > limit {
				return &ValidateErr{Symbol: pp.Symbol, Reason: fmt.Sprintf("偏离上一有效值 %.2f 达 %.1f%%，超阈值 %.1f%%", prev, dev*100, limit*100)}
			}
		}
	}
	v.record(pp)
	return nil
}

func (v *Validator) sessionFactor() float64 {
	if v.params.SessionFactor <= 0 {
		return 2
	}
	return v.params.SessionFactor
}

func (v *Validator) record(pp PricePoint) {
	v.last[pp.Symbol] = pp.Price
	v.lastTime[pp.Symbol] = pp.QuoteTime
	v.lastTradeDate[pp.Symbol] = pp.TradeDate
}
