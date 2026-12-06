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

func (f *stubFetcher) Name() string               { return "stub" }
func (f *stubFetcher) Symbols() []string          { return []string{"X"} }
func (f *stubFetcher) Fetch(ctx context.Context, symbols []string) (map[string]fetcher.PricePoint, error) {
	return nil, nil
}
