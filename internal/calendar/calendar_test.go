package calendar

import (
	"testing"
	"time"
)

func cst(t *testing.T, s string) time.Time {
	t.Helper()
	tm, err := time.ParseInLocation("2006-01-02 15:04", s, Cst)
	if err != nil {
		t.Fatal(err)
	}
	return tm
}

func TestIsMarketOpen(t *testing.T) {
	c := &Calendar{Holidays: map[string]string{"2026-10-01": "国庆"}}
	cases := []struct {
		in   string
		want bool
		desc string
	}{
		{"2026-12-07 10:30", true, "周一盘中"},
		{"2026-12-07 08:00", false, "周一开盘前"},
		{"2026-12-07 15:29", true, "日盘收盘前"},
		{"2026-12-07 15:30", false, "日盘收盘时刻"},
		{"2026-12-07 12:00", true, "午休简化为连续开市（简化模型）"},
		{"2026-12-07 20:00", true, "周一夜盘开盘"},
		{"2026-12-07 23:59", true, "周一夜盘尾"},
		{"2026-12-08 01:00", true, "周二凌晨夜盘延续"},
		{"2026-12-08 02:30", false, "夜盘收盘时刻"},
		{"2026-12-11 21:00", true, "周四夜盘"},
		{"2026-12-05 01:00", true, "周六凌晨（周五夜盘延续）"},
		{"2026-12-05 10:00", false, "周六白天"},
		{"2026-12-06 10:00", false, "周日"},
		{"2026-12-04 21:00", true, "周五夜盘"},
		{"2026-10-01 10:00", false, "节假日"},
	}
	for _, tc := range cases {
		if got := c.IsMarketOpen(cst(t, tc.in)); got != tc.want {
			t.Errorf("IsMarketOpen(%s) = %v, want %v — %s", tc.in, got, tc.want, tc.desc)
		}
	}
}

func TestStaleDetector(t *testing.T) {
	d := &StaleDetector{}
	base := time.Now()
	quote := base.Add(-time.Minute)

	// 价格推进 → 不收盘
	if d.Observe(806.0, quote, base) {
		t.Error("首次观察不应判定收盘")
	}
	// 同价格同时间 5 分钟 → 未达阈值
	if d.Observe(806.0, quote, base.Add(5*time.Minute)) {
		t.Error("5 分钟未推进不应判定收盘")
	}
	// 10 分钟 → 判定收盘
	if !d.Observe(806.0, quote, base.Add(10*time.Minute)) {
		t.Error("10 分钟未推进应判定收盘")
	}
	// 时间戳推进（新报价）→ 重置
	if d.Observe(806.0, quote.Add(time.Minute), base.Add(11*time.Minute)) {
		t.Error("时间戳推进应重置计数")
	}
}

// 周五夜盘遇次周一节假日：夜盘归属下一交易日（下周一），节假日则不设夜盘。
// 2027-04-02 周五（交易日）→ 04-05 周一清明节；2027-04-30 周五 → 05-03 劳动节。
func TestIsMarketOpenFridayBeforeHoliday(t *testing.T) {
	c := &Calendar{Holidays: map[string]string{
		"2027-04-05": "清明节",
		"2027-05-03": "劳动节",
		"2027-05-04": "劳动节",
		"2027-05-05": "劳动节",
		"2027-10-01": "国庆节",
	}}
	cases := []struct {
		in   string
		want bool
		desc string
	}{
		{"2027-04-02 21:00", false, "清明节前周五夜盘休市"},
		{"2027-04-03 01:00", false, "周六凌晨（周五夜盘尾段）遇节假日休市"},
		{"2027-04-30 21:00", false, "劳动节前周五夜盘休市"},
		{"2027-05-01 01:00", false, "周六凌晨遇劳动节休市"},
		{"2027-04-09 21:00", true, "普通周五夜盘开市"},
		{"2027-04-10 01:00", true, "普通周六凌晨（周五夜盘尾段）开市"},
		{"2027-10-01 21:00", false, "国庆当天（周五）夜盘休市"},
	}
	for _, tc := range cases {
		got := c.IsMarketOpen(cst(t, tc.in))
		if got != tc.want {
			t.Errorf("IsMarketOpen(%s) = %v, want %v — %s", tc.in, got, tc.want, tc.desc)
		}
	}
}
