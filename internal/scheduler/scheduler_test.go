package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/ciwang/gold-price-hub/internal/cache"
	"github.com/ciwang/gold-price-hub/internal/calendar"
	"github.com/ciwang/gold-price-hub/internal/config"
	"github.com/ciwang/gold-price-hub/internal/fetcher"
	"github.com/ciwang/gold-price-hub/internal/store"
)

// 验证日更任务表包含 SHAU 且幂等键按 source+slot 独立。
func TestDailyTasksIncludeSHAU(t *testing.T) {
	cfg := &config.Config{Alerts: config.Alerts{MinInterval: time.Minute}}
	cal := &calendar.Calendar{}
	s := New(cfg, cal, cache.New(time.Minute), nil, store.NewJSONLLogger(t.TempDir()),
		map[string]fetcher.Fetcher{
			"jijinhao":      &stubFetcher{},
			"huangjinjiage": &stubFetcher{},
			"sge":           &stubFetcher{},
		})
	var sgeTask *dailyTask
	for i, task := range s.dailyTasks() {
		if task.source == "sge" {
			sgeTask = &s.dailyTasks()[i]
		}
	}
	if sgeTask == nil {
		t.Fatal("dailyTasks 应包含 sge（SHAU）任务")
	}
	if len(sgeTask.symbols) != 1 || sgeTask.symbols[0] != "SGE.SHAU" {
		t.Fatalf("sge 日更任务应只抓 SGE.SHAU，得到 %v", sgeTask.symbols)
	}
	for _, want := range []string{"10:30", "14:00"} {
		found := false
		for _, tt := range sgeTask.times {
			if tt == want {
				found = true
			}
		}
		if !found {
			t.Errorf("sge 日更任务应含 %s 时段，得到 %v", want, sgeTask.times)
		}
	}
}

type stubFetcher struct{}

func (f *stubFetcher) Name() string      { return "stub" }
func (f *stubFetcher) Symbols() []string { return []string{"X"} }
func (f *stubFetcher) Fetch(ctx context.Context, symbols []string) (map[string]fetcher.PricePoint, error) {
	return nil, nil
}

// 日更源（jijinhao/huangjinjiage）整批缓存 period 应为 dailyPeriod（24h）：
// 30min 档（stale=90min）会让日更数据每天 20+ 小时常驻「滞后」灰显。
func TestDailySourceCachePeriod(t *testing.T) {
	cfg := &config.Config{
		Alerts: config.Alerts{MinInterval: time.Minute},
		Poll:   config.Poll{SGE: 5 * time.Second, Intl: time.Minute, ICBC: time.Minute, Brand: 30 * time.Minute},
	}
	cal := &calendar.Calendar{}
	c := cache.New(time.Hour)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(cfg, cal, c, st, store.NewJSONLLogger(t.TempDir()),
		map[string]fetcher.Fetcher{
			"jijinhao": &fixedFetcher{pts: map[string]fetcher.PricePoint{
				"BANK.CCB.BAR": {Source: "jijinhao", Symbol: "BANK.CCB.BAR", PriceType: fetcher.PriceTypeBankBar,
					Price: 824.9, Currency: "CNY", Unit: "g",
					QuoteTime: time.Now().In(fetcher.Cst), TradeDate: fetcher.TradeDateOf(time.Now()), FetchedAt: time.Now()},
			}},
		})
	if err := s.fetchAndStoreErr(context.Background(), "jijinhao", []string{"BANK.CCB.BAR"}); err != nil {
		t.Fatal(err)
	}
	e, ok := c.Get("BANK.CCB.BAR")
	if !ok {
		t.Fatal("缓存中应有 BANK.CCB.BAR")
	}
	if e.Period != dailyPeriod {
		t.Fatalf("日更源缓存 period 应为 %v，得到 %v", dailyPeriod, e.Period)
	}
}

// 混合源 sge：实时品种（AU9999）与日更品种（SHAU）period 拆分。
func TestMixedSourceCachePeriodSplit(t *testing.T) {
	cfg := &config.Config{
		Alerts: config.Alerts{MinInterval: time.Minute},
		Poll:   config.Poll{SGE: 5 * time.Second, Intl: time.Minute, ICBC: time.Minute, Brand: 30 * time.Minute},
	}
	cal := &calendar.Calendar{}
	c := cache.New(time.Hour)
	now := time.Now()
	td := fetcher.TradeDateOf(now)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(cfg, cal, c, st, store.NewJSONLLogger(t.TempDir()),
		map[string]fetcher.Fetcher{
			"sge": &fixedFetcher{pts: map[string]fetcher.PricePoint{
				"SGE.AU9999": {Source: "sge", Symbol: "SGE.AU9999", PriceType: fetcher.PriceTypeExchangeBase,
					Price: 808, Currency: "CNY", Unit: "g", QuoteTime: now.In(fetcher.Cst), TradeDate: td, FetchedAt: now},
				"SGE.SHAU": {Source: "sge", Symbol: "SGE.SHAU", PriceType: fetcher.PriceTypeSHAU,
					Price: 808.7, Currency: "CNY", Unit: "g", QuoteTime: now.In(fetcher.Cst), TradeDate: td, FetchedAt: now},
			}},
		})
	if err := s.fetchAndStoreErr(context.Background(), "sge", []string{"SGE.AU9999", "SGE.SHAU"}); err != nil {
		t.Fatal(err)
	}
	if e, _ := c.Get("SGE.SHAU"); e.Period != dailyPeriod {
		t.Fatalf("SHAU period 应为 %v，得到 %v", dailyPeriod, e.Period)
	}
	if e, _ := c.Get("SGE.AU9999"); e.Period != cfg.Poll.SGE {
		t.Fatalf("AU9999 period 应为 %v，得到 %v", cfg.Poll.SGE, e.Period)
	}
}

type fixedFetcher struct{ pts map[string]fetcher.PricePoint }

func (f *fixedFetcher) Name() string      { return "fixed" }
func (f *fixedFetcher) Symbols() []string { return nil }
func (f *fixedFetcher) Fetch(ctx context.Context, symbols []string) (map[string]fetcher.PricePoint, error) {
	return f.pts, nil
}
