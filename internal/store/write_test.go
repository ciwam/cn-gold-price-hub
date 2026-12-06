package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ciwang/gold-price-hub/internal/fetcher"
)

func testPoint(source, symbol string, price float64) fetcher.PricePoint {
	qt := time.Date(2026, 12, 7, 10, 30, 0, 0, CST)
	return fetcher.PricePoint{
		Source: source, Symbol: symbol, PriceType: fetcher.PriceTypeExchangeBase,
		Price: price, Currency: "CNY", Unit: "g",
		QuoteTime: qt, TradeDate: "2026-12-07", FetchedAt: time.Now(),
	}
}

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestUpsertAndReadBack(t *testing.T) {
	st := openTest(t)
	p1 := testPoint("sina", "SGE.AU9999", 806.00)
	p2 := testPoint("sina", "SGE.AUTD", 806.32)
	if err := st.UpsertPrices([]fetcher.PricePoint{p1, p2}); err != nil {
		t.Fatal(err)
	}
	// 再次 upsert 同键应更新价格而非插入新行
	p1.Price = 810.55
	if err := st.UpsertPrices([]fetcher.PricePoint{p1}); err != nil {
		t.Fatal(err)
	}
	var price float64
	var n int
	if err := st.db.QueryRow(`SELECT price FROM prices WHERE source='sina' AND symbol='SGE.AU9999'`).Scan(&price); err != nil {
		t.Fatal(err)
	}
	if price != 810.55 {
		t.Errorf("upsert 后 price = %v, want 810.55", price)
	}
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM prices`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("行数 = %d, want 2", n)
	}
}

func TestAppendHistoryDedup(t *testing.T) {
	st := openTest(t)
	p := testPoint("sina", "SGE.AU9999", 806.00)
	if err := st.AppendHistory([]fetcher.PricePoint{p}); err != nil {
		t.Fatal(err)
	}
	// 同价格同分钟重复写入应被忽略
	if err := st.AppendHistory([]fetcher.PricePoint{p}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM price_history`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("history 行数 = %d, want 1（同分钟去重）", n)
	}
	// 价格变化后同分钟应新插入（ts 相同但价格不同 → INSERT OR IGNORE 仍会忽略）
	p2 := p
	p2.Price = 807.00
	_ = st.AppendHistory([]fetcher.PricePoint{p2})
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM price_history`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("同 ts 不同价格被 PK 忽略是预期（快照以 60s 周期+分钟截断为准），got %d", n)
	}
}

func TestSourceHealth(t *testing.T) {
	st := openTest(t)
	if err := st.MarkFail("sina"); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkFail("sina"); err != nil {
		t.Fatal(err)
	}
	var fails int
	if err := st.db.QueryRow(`SELECT consecutive_fails FROM source_health WHERE source='sina'`).Scan(&fails); err != nil {
		t.Fatal(err)
	}
	if fails != 2 {
		t.Errorf("连续失败 = %d, want 2", fails)
	}
	if err := st.MarkSuccess("sina"); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow(`SELECT consecutive_fails FROM source_health WHERE source='sina'`).Scan(&fails); err != nil {
		t.Fatal(err)
	}
	if fails != 0 {
		t.Errorf("成功后连续失败应清零, got %d", fails)
	}
	var last string
	if err := st.db.QueryRow(`SELECT last_success_at FROM source_health WHERE source='sina'`).Scan(&last); err != nil {
		t.Fatal(err)
	}
	if last == "" {
		t.Error("last_success_at 应有值")
	}
}

func TestJSONLAppend(t *testing.T) {
	dir := t.TempDir()
	l := NewJSONLLogger(dir)
	if err := l.Append([]fetcher.PricePoint{testPoint("sina", "SGE.AU9999", 806.00)}); err != nil {
		t.Fatal(err)
	}
	day := time.Now().In(CST).Format("20060102")
	f := filepath.Join(dir, "prices-"+day+".jsonl")
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 1 {
		t.Fatalf("JSONL 行数 = %d, want 1", len(lines))
	}
	if !strings.Contains(lines[0], `"symbol":"SGE.AU9999"`) || !strings.Contains(lines[0], "fetched_at") {
		t.Errorf("JSONL 内容不符合预期: %s", lines[0])
	}
}
