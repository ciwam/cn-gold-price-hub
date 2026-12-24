package store

import (
	"testing"
	"time"

	"github.com/ciwang/gold-price-hub/internal/fetcher"
)

// 合成 56k 行（60 交易日 × 2 源分钟行 + 日 K）验证 History 降采样性能与正确性：
// 相关子查询版本在同规模下 >60s（第 3 轮审查实证），窗口函数版本应 <1s。
func TestHistoryDownsamplePerformance(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过大规模合成")
	}
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	base := time.Date(2026, 10, 1, 9, 0, 0, 0, fetcher.Cst)
	var pts []fetcher.PricePoint
	for d := 0; d < 60; d++ {
		day := base.AddDate(0, 0, d)
		if day.Weekday() == 6 || day.Weekday() == 0 {
			continue
		}
		td := day.Format("2006-01-02")
		// 日 K（sge 15:30）
		pts = append(pts, fetcher.PricePoint{
			Source: "sge", Symbol: "SGE.AU9999", PriceType: fetcher.PriceTypeExchangeBase,
			Price: 800, Currency: "CNY", Unit: "g",
			QuoteTime: time.Date(day.Year(), day.Month(), day.Day(), 15, 30, 0, 0, fetcher.Cst),
			TradeDate: td, FetchedAt: day,
		})
		// 每分钟分钟快照 ×2 源（380 分钟 ≈ 夜盘+日盘简化为 09:00-15:30）
		for m := 0; m < 380; m++ {
			for _, src := range []string{"sina", "sge"} {
				qt := time.Date(day.Year(), day.Month(), day.Day(), 9, 0, 0, 0, fetcher.Cst).Add(time.Duration(m) * time.Minute)
				pts = append(pts, fetcher.PricePoint{
					Source: src, Symbol: "SGE.AU9999", PriceType: fetcher.PriceTypeExchangeBase,
					Price: 800 + float64(m%50)*0.1, Currency: "CNY", Unit: "g",
					QuoteTime: qt, TradeDate: td, FetchedAt: day,
				})
			}
		}
	}
	// 分批写入
	for i := 0; i < len(pts); i += 2000 {
		end := i + 2000
		if end > len(pts) {
			end = len(pts)
		}
		if err := st.AppendHistory(pts[i:end]); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("合成行数: %d", len(pts))

	cutoff := base.AddDate(0, 0, 53).Format("2006-01-02") // 最后 7 天
	start := time.Now()
	got, err := st.History("SGE.AU9999", 7, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	t.Logf("7 天窗口 %d 行（%d 合成行库）耗时 %v", len(got), len(pts), elapsed)
	if elapsed > 2*time.Second {
		t.Fatalf("7 天查询 %v 超过 2s 预算——疑似 O(N²) 回归", elapsed)
	}
	// 5 分钟桶：7 天 × 约 92 桶/天 < 1000 点
	if len(got) == 0 || len(got) > 2000 {
		t.Fatalf("降采样点数异常: %d", len(got))
	}
	// 升序
	for i := 1; i < len(got); i++ {
		if got[i].Ts < got[i-1].Ts {
			t.Fatal("结果非升序")
		}
	}
	// 365 天窗口
	start = time.Now()
	gotY, err := st.History("SGE.AU9999", 365, "2000-01-01")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("365 天窗口 %d 行耗时 %v", len(gotY), time.Since(start))
	if time.Since(start) > 2*time.Second {
		t.Fatalf("365 天查询超预算")
	}
	// 每交易日恰 1 点（多源同 ts 按 source DESC 取 sge 胜出）；
	// 60 天窗口内周末约 17 天 + 若干非交易日，允许 38~52 区间，核心是「每天恰 1 点」
	if len(gotY) < 38 || len(gotY) > 52 {
		t.Fatalf("365 天交易日点数异常: %d", len(gotY))
	}
	seen := map[string]int{}
	for _, p := range gotY {
		seen[p.TradeDate]++
	}
	for td, n := range seen {
		if n != 1 {
			t.Fatalf("交易日 %s 出现 %d 点，应为 1", td, n)
		}
	}
	// 全部为 15:30 日 K（source DESC 平局判定取 sge 行）
	for _, p := range gotY {
		if want := p.TradeDate + "T15:30:00+08:00"; p.Ts != want {
			t.Fatalf("365 天视图应取日 K 行 %s，得到 %s", want, p.Ts)
		}
	}
}
