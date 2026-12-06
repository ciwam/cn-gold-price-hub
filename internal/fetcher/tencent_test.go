package fetcher

import (
	"testing"
	"time"
)

func TestTencentParse(t *testing.T) {
	// 腾讯响应样本（名称为 GBK 字节，解析不依赖名称）；
	// v_pv_none_match 为腾讯对无效代码的响应，应被忽略
	text := "v_hf_XAU=\"3794.92,1.65,3794.92,3795.27,3795.52,3630.55,05:55:00,3733.27,3735.00,0,0,0,2026-12-05,\\xd7\\xd8\\xbd\\xf0\";\n" +
		"v_hf_GC=\"3820.24,1.31,3820.00,3821.10,3821.80,3653.60,05:59:58,3770.90,3759.10,0,8,1,2026-12-05,\\xc5\\xa3\\xd4\\xbc\\xbd\\xf0\";\n" +
		"v_pv_none_match=\"1\";\n"

	out, err := parseTencent(text, []string{"XAU.USD", "XAU.GC"}, time.Now())
	if err != nil {
		t.Fatalf("parseTencent: %v", err)
	}
	p, ok := out["XAU.USD"]
	if !ok {
		t.Fatal("XAU.USD missing")
	}
	if p.Price != 3794.92 {
		t.Fatalf("price = %v", p.Price)
	}
	if p.Currency != "USD" || p.Unit != "oz" {
		t.Fatalf("currency/unit = %s/%s", p.Currency, p.Unit)
	}
	if p.QuoteTime.Format("2006-01-02 15:04:05") != "2026-12-05 05:55:00" {
		t.Fatalf("quoteTime = %v", p.QuoteTime)
	}
	if _, ok := out["XAU.GC"]; !ok {
		t.Fatal("XAU.GC missing")
	}
}

func TestTencentParseNoMatch(t *testing.T) {
	// 无效代码只返回 v_pv_none_match，应报错（供 ChainFetcher 记失败）
	out, err := parseTencent("v_pv_none_match=\"1\";\n", []string{"XAU.USD"}, time.Now())
	if err == nil {
		t.Fatal("expected error for no-match response")
	}
	if len(out) != 0 {
		t.Fatalf("unexpected out: %v", out)
	}
}
