package fetcher

import (
	"strings"
	"testing"
	"time"
)

func mustCST(t *testing.T, s string) time.Time {
	t.Helper()
	tm, err := time.ParseInLocation("2006-01-02 15:04", s, Cst)
	if err != nil {
		t.Fatalf("parse %s: %v", s, err)
	}
	return tm
}

func TestTradeDateOf(t *testing.T) {
	cases := []struct {
		in   string // CST 时间
		want string
		desc string
	}{
		{"2026-12-07 10:30", "2026-12-07", "周一盘中归当天"},
		{"2026-12-07 09:00", "2026-12-07", "周一 09:00 整归当天"},
		{"2026-12-07 08:59", "2026-12-04", "周一 03:00-09:00 归上周五"},
		{"2026-12-08 01:30", "2026-12-08", "周二凌晨（周一夜盘尾段）归当天"},
		{"2026-12-08 02:59", "2026-12-08", "夜盘尾段边界 02:59 归当天"},
		{"2026-12-08 09:00", "2026-12-08", "09:00 起归当天（日盘开盘）"},
		{"2026-12-08 08:59", "2026-12-07", "03:00-09:00 归前一交易日"},
		{"2026-12-08 20:00", "2026-12-09", "周二 20:00 夜盘归次一交易日周三"},
		{"2026-12-04 20:00", "2026-12-07", "周五 20:00 夜盘开盘归下周一"},
		{"2026-12-04 21:30", "2026-12-07", "周五夜盘归下周一"},
		{"2026-12-05 01:00", "2026-12-07", "周六凌晨（周五夜盘尾段）归下周一"},
		{"2026-12-05 10:00", "2026-12-04", "周六白天归上一交易日（周五挂牌价生效日）"},
		{"2026-12-06 10:00", "2026-12-04", "周日归上一交易日（周五）"},
		{"2026-12-06 23:00", "2026-12-04", "周日夜间仍归周五"},
		{"2026-12-11 19:59", "2026-12-11", "周五 19:59 仍归当天"},
		{"2026-12-11 20:00", "2026-12-14", "周五 20:00 夜盘归下周一"},
	}
	for _, c := range cases {
		got := TradeDateOf(mustCST(t, c.in))
		if got != c.want {
			t.Errorf("TradeDateOf(%s) = %s, want %s — %s", c.in, got, c.want, c.desc)
		}
	}
}

func TestTradeDateOfThursdayNight(t *testing.T) {
	// 周四 20:00 夜盘 → 当天不再是交易时段归属问题：夜盘属次一交易日周五
	got := TradeDateOf(mustCST(t, "2026-12-10 22:00")) // 12-10 是周四
	if got != "2026-12-11" {
		t.Errorf("周四夜盘应归周五，got %s", got)
	}
}

func TestDecodeGBK(t *testing.T) {
	// GBK 编码的 "黄金"
	gbk := []byte{0xbb, 0xc6, 0xbd, 0xf0}
	out, err := DecodeGBK(gbk)
	if err != nil {
		t.Fatal(err)
	}
	if out != "黄金" {
		t.Errorf("GBK 解码错误: %q", out)
	}
}

func TestStripVarShell(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`var hq_str_gds_AUTD="806.00,805.50";`, `"806.00,805.50"`},
		{`var quot_str=[{"code":"JO_71"}];`, `[{"code":"JO_71"}]`},
		{`var json = [...];`, `[...]`},
		{`  var x= "abc" ;  `, `"abc"`},
		{`[1,2,3]`, `[1,2,3]`}, // 纯内容
	}
	for _, c := range cases {
		got, err := stripVarShell(c.in)
		if err != nil {
			t.Errorf("stripVarShell(%q) err: %v", c.in, err)
			continue
		}
		if strings.TrimSpace(got) != c.want {
			t.Errorf("stripVarShell(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
