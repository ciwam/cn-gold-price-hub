package fetcher

import (
	"testing"
	"time"
)

func sgeCutoff() time.Time {
	c, _ := parseSGEDelayStr("2026年12月07日 02:29:54")
	return c
}

// 周日实测形态：夜盘段真实（20:00 起，跨午夜到 02:30），日盘段 391 个点全是静态占位 777.0。
func TestPickSGELastValidSkipsPlaceholderDaySession(t *testing.T) {
	times := []string{"20:00", "20:01", "02:28", "02:29", "02:30", "09:00", "15:29", "15:30"}
	data := []string{"782.49", "782.49", "806.32", "806.32", "806.32", "777.0", "777.0", "777.0"}
	price, lastTime, err := pickSGELastValid(times, data, sgeCutoff())
	if err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if price != 806.32 {
		t.Fatalf("应取夜盘真实价 806.32，得到 %v", price)
	}
	if lastTime != "02:29" {
		t.Fatalf("末点时间应为 02:29，得到 %s", lastTime)
	}
}

// 正常交易日盘中：日盘段全部 <= cutoff，取最后一个非零（与原「最后非零」行为一致）。
func TestPickSGELastValidNormalIntraday(t *testing.T) {
	c, _ := parseSGEDelayStr("2026年12月07日 10:31:00")
	times := []string{"20:00", "02:30", "09:00", "09:01", "10:30", "10:31"}
	data := []string{"782.49", "806.32", "800.00", "801.00", "803.50", "804.00"}
	price, lastTime, err := pickSGELastValid(times, data, c)
	if err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if price != 804.00 || lastTime != "10:31" {
		t.Fatalf("应取 804.00@10:31，得到 %v@%s", price, lastTime)
	}
}

// 日盘收盘后（cutoff 15:30）：全数组有效，取尾点。
func TestPickSGELastValidAfterClose(t *testing.T) {
	c, _ := parseSGEDelayStr("2026年12月07日 15:30:00")
	times := []string{"20:00", "02:30", "09:00", "15:30"}
	data := []string{"782.49", "806.32", "800.00", "798.88"}
	price, lastTime, err := pickSGELastValid(times, data, c)
	if err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if price != 798.88 || lastTime != "15:30" {
		t.Fatalf("应取 798.88@15:30，得到 %v@%s", price, lastTime)
	}
}

// cutoff 前全为占位/0 → 报错而非返回假数据。
func TestPickSGELastValidAllPlaceholder(t *testing.T) {
	c, _ := parseSGEDelayStr("2026年12月07日 02:29:54")
	times := []string{"09:00", "15:30"}
	data := []string{"777.0", "777.0"}
	if _, _, err := pickSGELastValid(times, data, c); err == nil {
		t.Fatal("cutoff 前无有效点应报错")
	}
}

// 0 值点（方案 §五：盘后部分点为 0）应跳过但不中断。
func TestPickSGELastValidSkipsZeroPoints(t *testing.T) {
	c, _ := parseSGEDelayStr("2026年12月07日 15:30:00")
	times := []string{"20:00", "02:30", "09:00", "09:01", "15:30"}
	data := []string{"782.49", "806.32", "0", "0", "798.88"}
	price, _, err := pickSGELastValid(times, data, c)
	if err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if price != 798.88 {
		t.Fatalf("应取 798.88，得到 %v", price)
	}
}

// delaystr 解析。
func TestParseSGEDelayStr(t *testing.T) {
	c, err := parseSGEDelayStr("2026年12月07日 02:29:54")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if c.Hour() != 2 || c.Minute() != 29 || c.Day() != 7 {
		t.Fatalf("解析结果不符: %s", c)
	}
}

// 报价时刻恢复：夜盘 02:29 与 cutoff 同日（12-07 02:29:54）。
func TestReconstructSGEQuoteTimeNightSession(t *testing.T) {
	cutoff := sgeCutoff()
	qt := reconstructSGEQuoteTime("02:29", cutoff)
	if qt.Month() != time.December || qt.Day() != 7 || qt.Hour() != 2 {
		t.Fatalf("夜盘报价时刻应为 12-07 02:29，得到 %s", qt)
	}
}
