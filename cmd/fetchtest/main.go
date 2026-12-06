package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/ciwang/gold-price-hub/internal/fetcher"
)

// fetchtest 逐源命令行验证工具（M1 验收标准）。
// 用法: go run ./cmd/fetchtest -fetcher sina [-symbols SGE.AU9999,SHFE.AU0]
func main() {
	name := flag.String("fetcher", "sina", "fetcher 名称: sina|icbc|jijinhao|brand|huangjinjiage|sge|jd")
	syms := flag.String("symbols", "", "逗号分隔的规范 symbol（空=该源默认全集）")
	timeout := flag.Duration("timeout", 15*time.Second, "总超时")
	flag.Parse()

	client := fetcher.NewHTTPClient(fetcher.DecorateOptions{
		Timeout:   5 * time.Second,
		HostLimit: 10, // 手动验证放宽限流
		HostBurst: 10,
	})

	var f fetcher.Fetcher
	switch *name {
	case "sina":
		client.SetHeaders(map[string]string{"Referer": "https://finance.sina.com.cn"})
		f = fetcher.NewSinaFetcher(client)
	case "icbc":
		f = fetcher.NewICBCFetcher(client)
	case "jijinhao":
		client.SetHeaders(map[string]string{"Referer": "https://www.cngold.org/"})
		f = fetcher.NewJijinhaoFetcher(client)
	case "brand":
		f = fetcher.NewBrandFetcher(client)
	case "huangjinjiage":
		f = fetcher.NewHJJJFetcher(client)
	case "sge":
		client.SetHeaders(map[string]string{"Referer": "https://www.sge.com.cn/"})
		f = fetcher.NewSGEFetcher(client)
	case "jd":
		f = fetcher.NewJDFetcher(client)
	default:
		fmt.Fprintf(os.Stderr, "未知 fetcher: %s\n", *name)
		os.Exit(2)
	}

	var symbols []string
	if *syms != "" {
		for _, s := range splitComma(*syms) {
			symbols = append(symbols, s)
		}
	} else {
		symbols = f.Symbols()
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	start := time.Now()
	points, err := f.Fetch(ctx, symbols)
	elapsed := time.Since(start)
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ %s 抓取失败 (%v): %v\n", *name, elapsed, err)
		os.Exit(1)
	}
	fmt.Printf("✅ %s 抓取 %d/%d 个品种 (%v)\n", *name, len(points), len(symbols), elapsed)
	for _, sym := range symbols {
		p, ok := points[sym]
		if !ok {
			fmt.Printf("  ⚠️  %-24s 无数据\n", sym)
			continue
		}
		b, _ := json.Marshal(map[string]string{
			"symbol": p.Symbol, "price": fmt.Sprintf("%.2f", p.Price),
			"currency": p.Currency, "unit": p.Unit,
			"quote_time": p.QuoteTime.Format("2006-01-02 15:04:05"), "trade_date": p.TradeDate,
		})
		fmt.Printf("  ✅ %s\n", b)
	}
}

func splitComma(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == ',' {
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
