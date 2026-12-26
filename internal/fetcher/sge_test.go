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
	price, lastTime, err := pickSGELastValid(times, data, sgeCutoff(), sgeCutoff(), nil)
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
	price, lastTime, err := pickSGELastValid(times, data, c, c, nil)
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
	price, lastTime, err := pickSGELastValid(times, data, c, c, nil)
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
	if _, _, err := pickSGELastValid(times, data, c, c, nil); err == nil {
		t.Fatal("cutoff 前无有效点应报错")
	}
}

// 0 值点（方案 §五：盘后部分点为 0）应跳过但不中断。
func TestPickSGELastValidSkipsZeroPoints(t *testing.T) {
	c, _ := parseSGEDelayStr("2026年12月07日 15:30:00")
	times := []string{"20:00", "02:30", "09:00", "09:01", "15:30"}
	data := []string{"782.49", "806.32", "0", "0", "798.88"}
	price, _, err := pickSGELastValid(times, data, c, c, nil)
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

// 夜盘晚段（周一 20:48，delaystr=合约日 12-08 20:48 晚于真实时刻）：
// 锚定按合约日（首点 20:00 属 12-07 晚），过滤截到 now=12-07 20:48，
// 应取夜盘当前真实价，而非日盘 15:30 的占位价。
func TestPickSGELastValidNightSessionLateSegment(t *testing.T) {
	anchor, _ := parseSGEDelayStr("2026年12月08日 20:48:53") // 合约日时刻（未来）
	now, _ := parseSGEDelayStr("2026年12月07日 20:48:00")    // 真实当前时刻
	times := []string{"20:00", "20:47", "20:48", "09:00", "15:30"}
	data := []string{"778.00", "778.89", "779.00", "771.0", "771.0"} // 日盘段为占位
	price, lastTime, err := pickSGELastValid(times, data, anchor, now, nil)
	if err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if price != 779.00 || lastTime != "20:48" {
		t.Fatalf("夜盘晚段应取 779.00@20:48，得到 %v@%s", price, lastTime)
	}
	qt := reconstructSGEQuoteTime(lastTime, now)
	if qt.Hour() != 20 || qt.Day() != 7 {
		t.Fatalf("quoteTime 应为 12-07 20:48，得到 %s", qt)
	}
	if qt.After(now) {
		t.Fatalf("quoteTime 不得晚于 now: %s > %s", qt, now)
	}
}

// times/data 长度不一致：不得 panic，按可用点正常解析。
func TestPickSGELastValidMismatchedLength(t *testing.T) {
	c := sgeCutoff()
	times := []string{"20:00", "20:01", "02:29", "09:00", "15:30"}
	data := []string{"782.49", "782.49", "806.32"} // 比.times 短
	price, _, err := pickSGELastValid(times, data, c, c, nil)
	if err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if price != 806.32 {
		t.Fatalf("应取 806.32，得到 %v", price)
	}
}

// 夜盘晚段 + 合约日前夜是周末：周六 22:00 抓取，delaystr=周一合约日（12-28）。
// 首点 20:00 实为周六晚（filter 当天），不能按 anchor-1=周日锚定（周日无夜盘）。
// 旧逻辑把首点算成周日 20:00（未来）→ 全部点被 filter 挡掉 → 「无有效报价」。
// 这是 2026-12-25 起生产夜盘 SGE 断流的根因（12-26 周六起每晚 82 次失败）。
func TestPickSGELastValidNightOverWeekendAnchor(t *testing.T) {
	anchor, _ := parseSGEDelayStr("2026年12月28日 02:29:58") // 周一合约日
	filter, _ := parseSGEDelayStr("2026年12月26日 22:31:00") // 周六真实时刻
	times := []string{"20:00", "20:01", "22:30", "09:00", "15:30"}
	data := []string{"782.25", "783.0", "783.5", "777.5", "777.5"} // 日盘段为占位
	// 周末规则判定：周日(12-27)非交易日 → 首点回退到 filter 当天
	isTradingDay := func(t time.Time) bool {
		wd := t.In(Cst).Weekday()
		return wd != time.Saturday && wd != time.Sunday
	}
	price, lastTime, err := pickSGELastValid(times, data, anchor, filter, isTradingDay)
	if err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if price != 783.5 || lastTime != "22:30" {
		t.Fatalf("应取 783.5@22:30，得到 %v@%s", price, lastTime)
	}
}
