package calendar

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// Cst 北京时区（与 fetcher.Cst 同值；独立定义避免循环依赖）。
var Cst = time.FixedZone("CST", 8*3600)

// Holiday 节假日条目（方案 §四 schema 钉死）。
type Holiday struct {
	Date    string   `json:"date"`    // YYYY-MM-DD
	Name    string   `json:"name"`
	Markets []string `json:"markets"` // sge / shfe
}

// Calendar 交易日历：节假日表（逐年人工维护）+ 周末规则 + 收盘兜底。
type Calendar struct {
	Holidays map[string]string // date → name（导出以便测试构造；运行时经 Load 填充）
}

// Load 从 JSON 文件加载；文件不存在时只用周末规则（启动不失败）。
func Load(path string) (*Calendar, error) {
	c := &Calendar{Holidays: make(map[string]string)}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return nil, fmt.Errorf("读取日历 %s: %w", path, err)
	}
	var hs []Holiday
	if err := json.Unmarshal(b, &hs); err != nil {
		return nil, fmt.Errorf("解析日历 %s: %w", path, err)
	}
	for _, h := range hs {
		c.Holidays[h.Date] = h.Name
	}
	return c, nil
}

// IsHoliday 指定日期（CST）是否为节假日。
func (c *Calendar) IsHoliday(t time.Time) bool {
	_, ok := c.Holidays[t.In(Cst).Format("2006-01-02")]
	return ok
}

// IsTradingDay 指定日期（CST）是否为交易日：非周末且非节假日。
func (c *Calendar) IsTradingDay(t time.Time) bool {
	cst := t.In(Cst)
	wd := cst.Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return false
	}
	return !c.IsHoliday(cst)
}

// IsMarketOpen 交易所市场当前是否开市（含夜盘）。
// SGE 时段：日盘 09:00-15:30（午休 11:30-13:30 简化为连续）、夜盘 20:00-次日 02:30；
// 周五夜盘到周六 02:30；节假日不开市。
// 注：夜盘是否开市还取决于前一交易日是否为交易日（长假前后休市），由日历覆盖。
func (c *Calendar) IsMarketOpen(now time.Time) bool {
	cst := now.In(Cst)
	h, m := cst.Hour(), cst.Minute()
	minutesOfDay := h*60 + m

	// 周末：周六全天休市（周五夜盘 20:00-24:00 已在上面 Friday 分支处理）
	// 夜盘尾段 00:00-02:30：属于前一自然日夜盘延续，
	//   开市条件 = 前一自然日（周五→周六）是交易日且非节假日
	if minutesOfDay < 150 { // < 02:30
		prev := cst.AddDate(0, 0, -1)
		if c.IsTradingDay(prev) && !c.IsHoliday(cst) {
			return true
		}
		return false
	}
	// 当天不是交易日则日盘不开
	if !c.IsTradingDay(cst) {
		return false
	}
	// 日盘 09:00-15:30
	if minutesOfDay >= 9*60 && minutesOfDay < 15*60+30 {
		return true
	}
	// 夜盘 20:00-24:00（要求次日为交易日；周五夜盘延伸到周六凌晨 02:30，
	// 由上面 <02:30 分支用 IsTradingDay(周五) 处理）
	wd := cst.Weekday()
	if wd == time.Friday {
		return minutesOfDay >= 20*60
	}
	if minutesOfDay >= 20*60 {
		// 夜盘要求次日为交易日：节假日前夜（如国庆前 9-30 晚）实际休市
		return c.IsTradingDay(cst.AddDate(0, 0, 1))
	}
	return false
}

// StaleDetector 收盘兜底：交易时段内连续 10 分钟价格与时间戳均未推进 → 判定收盘。
type StaleDetector struct {
	lastPrice  float64
	lastQuote  time.Time
	lastChange time.Time // 最后一次推进（价格或时间戳变化）的本机时刻
}

// Observe 返回 true 表示「应判定收盘」（10 分钟未推进）。
func (d *StaleDetector) Observe(price float64, quoteTime time.Time, now time.Time) bool {
	if price != d.lastPrice || !quoteTime.Equal(d.lastQuote) {
		d.lastPrice = price
		d.lastQuote = quoteTime
		d.lastChange = now
		return false
	}
	if d.lastChange.IsZero() {
		d.lastChange = now
		return false
	}
	return now.Sub(d.lastChange) >= 10*time.Minute
}
