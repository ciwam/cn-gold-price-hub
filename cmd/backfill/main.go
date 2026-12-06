package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/ciwang/gold-price-hub/internal/fetcher"
	"github.com/ciwang/gold-price-hub/internal/store"
)

// backfill SGE 历史日 K 回填（方案 M3：≥1 年，Dailyhq 一次返回 2016 至今）。
// 用法: go run ./cmd/backfill [-data-dir ./data] [-symbol SGE.AU9999]
func main() {
	dataDir := flag.String("data-dir", "./data", "SQLite 数据目录")
	symbol := flag.String("symbol", "SGE.AU9999", "回填品种（当前仅支持 SGE.AU9999）")
	days := flag.Int("days", 400, "回填最近 N 个自然日")
	flag.Parse()

	if *symbol != "SGE.AU9999" {
		log.Fatalf("暂仅支持 SGE.AU9999，got %s", *symbol)
	}

	client := fetcher.NewHTTPClient(fetcher.DecorateOptions{
		Timeout:   15 * time.Second,
		HostLimit: 10,
		HostBurst: 10,
		Headers:   map[string]string{"Referer": "https://www.sge.com.cn/"},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	raw, err := client.PostForm(ctx, "https://www.sge.com.cn/graph/Dailyhq",
		map[string][]string{"instid": {"Au99.99"}})
	if err != nil {
		log.Fatalf("Dailyhq 请求失败: %v", err)
	}
	var resp struct {
		Time [][]any `json:"time"` // [日期, 开, 收, 低, 高]
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		log.Fatalf("JSON 解析: %v", err)
	}
	if len(resp.Time) == 0 {
		log.Fatal("time 数组为空")
	}

	st, err := store.Open(*dataDir)
	if err != nil {
		log.Fatalf("打开存储: %v", err)
	}
	defer st.Close()

	cutoff := time.Now().AddDate(0, 0, -*days).Format("2006-01-02")
	inserted := 0
	points := make([]store.HistoryInsert, 0, len(resp.Time))
	for _, row := range resp.Time {
		if len(row) < 5 {
			continue
		}
		date, _ := row[0].(string)
		close_, _ := toFloat(row[2])
		if date == "" || close_ <= 0 || date < cutoff {
			continue
		}
		points = append(points, store.HistoryInsert{
			Source: "sge", Symbol: *symbol, PriceType: fetcher.PriceTypeExchangeBase,
			TradeDate: date, Ts: date + "T15:30:00+08:00", Price: close_,
		})
	}
	if err := st.InsertHistoryDaily(points); err != nil {
		log.Fatalf("写入失败: %v", err)
	}
	inserted = len(points)
	log.Printf("✅ 回填完成: %s %d 条日 K（自 %s）", *symbol, inserted, cutoff)
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		var f float64
		if _, err := fmt.Sscanf(x, "%f", &f); err == nil {
			return f, true
		}
	}
	return 0, false
}
