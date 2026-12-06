package api

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ciwang/gold-price-hub/internal/cache"
	"github.com/ciwang/gold-price-hub/internal/calendar"
	"github.com/ciwang/gold-price-hub/internal/fetcher"
	"github.com/ciwang/gold-price-hub/internal/store"
)

func setupDeps(t *testing.T) Dependencies {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c := cache.New(15 * time.Second)
	cal := &calendar.Calendar{Holidays: map[string]string{}}
	return Dependencies{DB: st, Cache: c, Cal: cal, FrontendPoll: 5 * time.Second, IdlePoll: 60 * time.Second}
}

func seedPoint(t *testing.T, deps Dependencies, symbol string, price float64) {
	t.Helper()
	qt := time.Now().In(calendar.Cst)
	pp := fetcher.PricePoint{
		Source: "test", Symbol: symbol, PriceType: fetcher.PriceTypeExchangeBase,
		Price: price, Currency: "CNY", Unit: "g",
		QuoteTime: qt, TradeDate: qt.Format("2006-01-02"), FetchedAt: time.Now(),
	}
	if err := deps.DB.UpsertPrices([]fetcher.PricePoint{pp}); err != nil {
		t.Fatal(err)
	}
	deps.Cache.Set(map[string]fetcher.PricePoint{symbol: pp}, 5*time.Second)
}

func TestPricesEndpoint(t *testing.T) {
	deps := setupDeps(t)
	seedPoint(t, deps, "SGE.AU9999", 806.32)

	req := httptest.NewRequest("GET", "/api/prices", nil)
	rec := httptest.NewRecorder()
	Handler(deps).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"symbol":"SGE.AU9999"`, `"price":806.32`, `"price_type":"exchange_base"`, `"change_pct":null`} {
		if !contains(body, want) {
			t.Errorf("响应缺少 %s\nbody: %s", want, body)
		}
	}
}

func TestHistoryDaysValidation(t *testing.T) {
	deps := setupDeps(t)
	req := httptest.NewRequest("GET", "/api/prices/history?symbol=SGE.AU9999&days=13", nil)
	rec := httptest.NewRecorder()
	Handler(deps).ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Errorf("days=13 应 400, got %d", rec.Code)
	}
	req = httptest.NewRequest("GET", "/api/prices/history", nil)
	rec = httptest.NewRecorder()
	Handler(deps).ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Errorf("缺 symbol 应 400, got %d", rec.Code)
	}
}

func TestRateLimit(t *testing.T) {
	deps := setupDeps(t)
	deps.LimiterR = 1.0
	deps.LimiterB = 2
	h := Handler(deps)

	ok := 0
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest("GET", "/api/session", nil)
		req.RemoteAddr = "1.2.3.4:1000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == 200 {
			ok++
		}
	}
	if ok != 2 {
		t.Errorf("burst=2 应放行 2 次, got %d", ok)
	}
	// health 不受限流
	req := httptest.NewRequest("GET", "/api/health", nil)
	req.RemoteAddr = "1.2.3.4:1000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("health 不应限流, got %d", rec.Code)
	}
}

func TestSessionResponse(t *testing.T) {
	deps := setupDeps(t)
	req := httptest.NewRequest("GET", "/api/session", nil)
	rec := httptest.NewRecorder()
	Handler(deps).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !contains(body, `"market_open"`) || !contains(body, `"poll_interval"`) {
		t.Errorf("session 响应字段缺失: %s", body)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
