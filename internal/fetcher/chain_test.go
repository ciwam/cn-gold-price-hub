package fetcher

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeFetcher 可编程的测试 fetcher。
type fakeFetcher struct {
	name  string
	fail  int // 剩余连续失败次数（>0 时 Fetch 返回错误）
	pts   map[string]PricePoint
	calls int
}

func (f *fakeFetcher) Name() string { return f.name }
func (f *fakeFetcher) Symbols() []string {
	var out []string
	for s := range f.pts {
		out = append(out, s)
	}
	return out
}
func (f *fakeFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	f.calls++
	if f.fail > 0 {
		f.fail--
		return nil, errors.New("simulated failure")
	}
	return f.pts, nil
}

func pt(symbol, source string) PricePoint {
	return PricePoint{Source: source, Symbol: symbol, PriceType: PriceTypeExchangeBase, Price: 800}
}

func TestChainFailoverAfterThreeFails(t *testing.T) {
	primary := &fakeFetcher{name: "primary", fail: 3, pts: map[string]PricePoint{"SGE.AU9999": pt("SGE.AU9999", "primary")}}
	backup := &fakeFetcher{name: "backup", pts: map[string]PricePoint{"SGE.AU9999": pt("SGE.AU9999", "backup")}}
	c := NewChainFetcher("sge-spot", primary, backup)
	c.FailLimit = 3

	ctx := context.Background()
	// 前 2 次失败不降级
	for i := 0; i < 2; i++ {
		if _, err := c.Fetch(ctx, []string{"SGE.AU9999"}); err == nil {
			t.Fatalf("第 %d 次失败应返回错误", i+1)
		}
		if got := c.ActiveName(); got != "primary" {
			t.Fatalf("连续失败 %d 次不应降级，当前 = %s", i+1, got)
		}
	}
	// 第 3 次失败 → 降级到 backup 并当场用 backup 重取成功
	got, err := c.Fetch(ctx, []string{"SGE.AU9999"})
	if err != nil {
		t.Fatalf("降级后应成功: %v", err)
	}
	if got["SGE.AU9999"].Source != "backup" {
		t.Fatalf("降级后来源应为 backup，得到 %s", got["SGE.AU9999"].Source)
	}
	if c.ActiveName() != "backup" {
		t.Fatalf("生效源应为 backup，得到 %s", c.ActiveName())
	}
}

func TestChainProbeSwitchBack(t *testing.T) {
	primary := &fakeFetcher{name: "primary", pts: map[string]PricePoint{"SGE.AU9999": pt("SGE.AU9999", "primary")}}
	backup := &fakeFetcher{name: "backup", pts: map[string]PricePoint{"SGE.AU9999": pt("SGE.AU9999", "backup")}}
	c := NewChainFetcher("sge-spot", primary, backup)
	c.FailLimit = 1
	c.ProbeEvery = 0 // 不限流探测间隔，便于测试

	ctx := context.Background()
	// 降级到 backup
	primary.fail = 1
	if _, err := c.Fetch(ctx, []string{"SGE.AU9999"}); err != nil {
		t.Fatalf("降级应成功: %v", err)
	}
	if c.ActiveName() != "backup" {
		t.Fatalf("应已降级到 backup，得到 %s", c.ActiveName())
	}
	// 主源恢复后：第 1 次探测成功 → 用主源结果但保持探测态
	got, err := c.Fetch(ctx, []string{"SGE.AU9999"})
	if err != nil {
		t.Fatalf("探测成功应返回数据: %v", err)
	}
	if got["SGE.AU9999"].Source != "primary" {
		t.Fatalf("探测成功应返回主源数据，得到 %s", got["SGE.AU9999"].Source)
	}
	// 第 2 次探测成功 → 切回主源
	if _, err := c.Fetch(ctx, []string{"SGE.AU9999"}); err != nil {
		t.Fatalf("第二次探测失败: %v", err)
	}
	if c.ActiveName() != "primary" {
		t.Fatalf("连续 2 次探测成功应切回主源，当前 = %s", c.ActiveName())
	}
}

func TestChainProbeFailureKeepsBackup(t *testing.T) {
	primary := &fakeFetcher{name: "primary", fail: 100, pts: map[string]PricePoint{"SGE.AU9999": pt("SGE.AU9999", "primary")}}
	backup := &fakeFetcher{name: "backup", pts: map[string]PricePoint{"SGE.AU9999": pt("SGE.AU9999", "backup")}}
	c := NewChainFetcher("sge-spot", primary, backup)
	c.FailLimit = 1
	c.ProbeEvery = 0

	ctx := context.Background()
	if _, err := c.Fetch(ctx, []string{"SGE.AU9999"}); err != nil {
		t.Fatalf("降级应成功: %v", err)
	}
	got, err := c.Fetch(ctx, []string{"SGE.AU9999"})
	if err != nil {
		t.Fatalf("探测失败应回退 backup: %v", err)
	}
	if got["SGE.AU9999"].Source != "backup" {
		t.Fatalf("探测失败应返回 backup 数据，得到 %s", got["SGE.AU9999"].Source)
	}
	if c.ActiveName() != "backup" {
		t.Fatalf("探测失败不应切回，当前 = %s", c.ActiveName())
	}
}

func TestChainProbeIntervalGating(t *testing.T) {
	primary := &fakeFetcher{name: "primary", pts: map[string]PricePoint{"SGE.AU9999": pt("SGE.AU9999", "primary")}}
	backup := &fakeFetcher{name: "backup", pts: map[string]PricePoint{"SGE.AU9999": pt("SGE.AU9999", "backup")}}
	c := NewChainFetcher("sge-spot", primary, backup)
	c.FailLimit = 1
	c.ProbeEvery = 5 * time.Minute

	ctx := context.Background()
	primary.fail = 1
	if _, err := c.Fetch(ctx, []string{"SGE.AU9999"}); err != nil {
		t.Fatalf("降级应成功: %v", err)
	}
	// 切换后立刻 Fetch：探测间隔未到，不应触发主源请求
	primary.fail = 0
	probeCallsBefore := primary.calls
	if _, err := c.Fetch(ctx, []string{"SGE.AU9999"}); err != nil {
		t.Fatalf("backup 请求应成功: %v", err)
	}
	if primary.calls != probeCallsBefore {
		t.Fatalf("探测间隔未到不应请求主源（主源被调用了 %d 次）", primary.calls-probeCallsBefore)
	}
	if c.ActiveName() != "backup" {
		t.Fatalf("仍应处于 backup，得到 %s", c.ActiveName())
	}
}
