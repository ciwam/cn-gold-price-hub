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
	// +3.2% 拒绝
	if err := v.Validate(basePoint(800*1.032, t2)); err == nil {
		t.Error("偏离 3.2% 应拒绝（阈值 3%）")
	}
	// +2.9% 通过
	if err := v.Validate(basePoint(800*1.029, t2)); err != nil {
		t.Errorf("偏离 2.9%% 应通过: %v", err)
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
	// 隔夜大涨 4%，超过 3% 阈值但属于隔日首笔，豁免
	if err := v.Validate(basePoint(800*1.04, day2)); err != nil {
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
	// +4.5%：日更源 5% 阈值内通过，常规 3% 会拒
	if err := v.Validate(basePoint(830*1.045, t2)); err != nil {
		t.Errorf("日更源 +4.5%% 应通过: %v", err)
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
