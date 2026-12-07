package fetcher

import (
	"testing"
	"time"
)

func basePoint(price float64, quote time.Time) PricePoint {
	return PricePoint{
		Source: "test", Symbol: "SGE.AU9999", PriceType: PriceTypeExchangeBase,
		Price: price, Currency: "CNY", Unit: "g",
		QuoteTime: quote, TradeDate: TradeDateOf(quote),
	}
}

func TestValidateRangeReject(t *testing.T) {
	v := NewValidator(DefaultSanity())
	now := time.Now().In(Cst)

	if err := v.Validate(basePoint(50, now)); err == nil {
		t.Error("低于下限 100 应拒绝")
	}
	if err := v.Validate(basePoint(6000, now)); err == nil {
		t.Error("高于上限 5000 应拒绝")
	}
	if err := v.Validate(basePoint(0, now)); err == nil {
		t.Error("0 应拒绝")
	}
}

func TestValidateDeviationReject(t *testing.T) {
	v := NewValidator(DefaultSanity())
	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, Cst)
	t2 := t1.Add(5 * time.Second)

	// 首笔建立基线
	if err := v.Validate(basePoint(800, t1)); err != nil {
		t.Fatalf("首笔应通过: %v", err)
	}
	// +4.8% 拒绝（阈值 4.5%）
	if err := v.Validate(basePoint(800*1.048, t2)); err == nil {
		t.Error("偏离 4.8% 应拒绝（阈值 4.5%）")
	}
	// +4% 通过（盘中正常波动，2026-12-07 实测曾达 4%）
	if err := v.Validate(basePoint(800*1.04, t2)); err != nil {
		t.Errorf("偏离 4%% 应通过: %v", err)
	}
}

func TestValidateOpenGrace(t *testing.T) {
	v := NewValidator(DefaultSanity())
	// 用相对当前时间的两笔：昨天收盘 + 今天开盘，避免固定日期落入未来被拒
	day1 := time.Now().In(Cst).Add(-24 * time.Hour)
	day2 := time.Now().In(Cst)

	if err := v.Validate(basePoint(800, day1)); err != nil {
		t.Fatal(err)
	}
	// 隔夜大涨 6%，超过 4.5% 阈值但属于隔日首笔，豁免
	if err := v.Validate(basePoint(800*1.06, day2)); err != nil {
		t.Errorf("隔日首笔应豁免: %v", err)
	}
}

func TestValidateDailySanity(t *testing.T) {
	v := NewValidator(DailySanity())
	t1 := time.Date(2026, 12, 7, 10, 30, 0, 0, Cst)
	t2 := t1.Add(1 * time.Hour)

	if err := v.Validate(basePoint(830, t1)); err != nil {
		t.Fatal(err)
	}
	// +5%：日更源 6% 阈值内通过（常规 4.5% 会拒）
	if err := v.Validate(basePoint(830*1.05, t2)); err != nil {
		t.Errorf("日更源 +5%% 应通过: %v", err)
	}
}

func TestValidateMissingQuoteTime(t *testing.T) {
	v := NewValidator(DefaultSanity())
	pp := basePoint(800, time.Time{})
	if err := v.Validate(pp); err == nil {
		t.Error("缺少报价时间应拒绝")
	}
}

func TestValidateFutureQuoteTime(t *testing.T) {
	v := NewValidator(DefaultSanity())
	pp := basePoint(800, time.Now().In(Cst).Add(48*time.Hour))
	if err := v.Validate(pp); err == nil {
		t.Error("报价时间在未来应拒绝")
	}
}

// 交易时段切换（trade_date 变化）：周五日盘收盘 → 周一夜盘开盘，真实跳空 +3.04%
// 属新交易时段，应按放宽阈值（2×4.5%=9%）通过。
func TestValidateSessionChangeAllowsGap(t *testing.T) {
	v := NewValidator(DefaultSanity())
	// 周五 15:30 日盘收盘（trade_date=12-04）
	fri := time.Date(2026, 12, 4, 15, 30, 0, 0, Cst)
	// 周五 20:00 夜盘开盘（trade_date=12-07 周一，TradeDateOf 规则：周五 20:00 后→下周一）
	friNight := time.Date(2026, 12, 4, 20, 0, 0, 0, Cst)

	if err := v.Validate(basePoint(782.49, fri)); err != nil {
		t.Fatalf("日盘收盘应通过: %v", err)
	}
	// 夜盘开盘 +3.04%（真实行情 782.49 → 806.32），trade_date 12-04 → 12-07
	p := basePoint(806.32, friNight)
	if p.TradeDate != "2026-12-07" {
		t.Fatalf("TradeDateOf(周五 20:00) 应为 2026-12-07，得到 %s", p.TradeDate)
	}
	if err := v.Validate(p); err != nil {
		t.Errorf("夜盘开盘跳空 +3.04%% 应通过（时段切换放宽到 9%%）: %v", err)
	}
	// 同 trade_date 盘中跳 5% 仍拒（放宽只用于时段切换）
	p2 := basePoint(806.32*1.05, friNight.Add(10*time.Minute))
	if err := v.Validate(p2); err == nil {
		t.Error("同一时段盘中跳 5% 应拒绝")
	}
	// 时段切换但跳 10%（超 2× 阈值）仍拒——解析错位级别的异常
	v2 := NewValidator(DefaultSanity())
	if err := v2.Validate(basePoint(782.49, fri)); err != nil {
		t.Fatal(err)
	}
	if err := v2.Validate(basePoint(782.49*1.10, friNight)); err == nil {
		t.Error("时段切换跳 10% 应拒绝（超 2× 阈值）")
	}
}
