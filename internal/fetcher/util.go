package fetcher

import (
	"fmt"
	"strings"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// Cst 时区：所有 naive 时间按 Asia/Shanghai 解释。
var Cst = time.FixedZone("CST", 8*3600)

// DecodeGBK 把 GBK 响应体转 UTF-8。
func DecodeGBK(b []byte) (string, error) {
	dec := simplifiedchinese.GBK.NewDecoder()
	out, err := dec.Bytes(b)
	if err != nil {
		return "", fmt.Errorf("GBK 解码: %w", err)
	}
	return string(out), nil
}

// stripVarShell 去掉 JS 变量赋值外壳：`var xxx = [...];` / `var xxx="...";` → 内容。
// 兼容有无分号、等号两侧空白。若不含 `=` 视为纯内容原样返回。
func stripVarShell(s string) (string, error) {
	s = strings.TrimSpace(s)
	idx := strings.Index(s, "=")
	if idx < 0 {
		return s, nil
	}
	head := strings.TrimSpace(s[:idx])
	if !strings.HasPrefix(head, "var ") && !strings.HasPrefix(head, "window.") && !strings.HasPrefix(head, "var\t") {
		return s, nil
	}
	body := strings.TrimSpace(s[idx+1:])
	body = strings.TrimSuffix(body, ";")
	return strings.TrimSpace(body), nil
}

// TradeDateOf 业务日期判定（方案 §2.0 钉死规则，全部按 CST）：
//   - 00:00 ≤ t < 03:00        → 当天（夜盘 T 日 20:00 开盘，凌晨尾段已属 T+1 交易日即当天）
//   - 03:00 ≤ t < 09:00        → 前一交易日
//   - 周五 20:00 后             → 下周一
//   - 周六 00:00-03:00          → 下周一（周五夜盘尾段）
//   - 周六/周日 白天与夜间      → 上一交易日（周五）：周末没有交易，日更源周末的
//                                 「最后更新时间」对应的挂牌价实际生效于上周五
//   - 工作日 20:00 后           → 次一交易日（夜盘归属）
//   - 其余                      → 当天
//
// 注：法定节假日的修正由交易日历层（M3）在拿到日历后覆盖，本函数只处理周末与时段。
func TradeDateOf(t time.Time) string {
	c := t.In(Cst)
	hour := c.Hour()
	y, m, d := c.Date()

	// 夜盘尾段 00:00-03:00 已属当天（次一交易日），除非当天是周末
	if hour < 3 {
		if c.Weekday() == time.Saturday || c.Weekday() == time.Sunday {
			return nextTradingDay(c).Format("2006-01-02")
		}
		return fmt.Sprintf("%04d-%02d-%02d", y, m, d)
	}
	// 03:00-09:00 归前一交易日
	if hour < 9 {
		return prevTradingDay(c).Format("2006-01-02")
	}
	// 周五 20:00 后 → 下周一（夜盘开盘）
	if c.Weekday() == time.Friday && hour >= 20 {
		return nextTradingDay(c).Format("2006-01-02")
	}
	// 周六/周日 09:00 后（白天与夜间）→ 上一交易日（周五）：
	// 周末不开市，日更源周末显示的「最后更新时间」对应的仍是周五挂牌价
	if c.Weekday() == time.Saturday || c.Weekday() == time.Sunday {
		return prevTradingDay(c).Format("2006-01-02")
	}
	// 工作日 20:00 后夜盘 → 次一交易日（如周四夜盘归周五）
	if hour >= 20 {
		return nextTradingDay(c).Format("2006-01-02")
	}
	return fmt.Sprintf("%04d-%02d-%02d", y, m, d)
}

func nextTradingDay(c time.Time) time.Time {
	n := c.In(Cst).AddDate(0, 0, 1)
	for n.Weekday() == time.Saturday || n.Weekday() == time.Sunday {
		n = n.AddDate(0, 0, 1)
	}
	y, m, d := n.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, Cst)
}

func prevTradingDay(c time.Time) time.Time {
	p := c.In(Cst).AddDate(0, 0, -1)
	for p.Weekday() == time.Saturday || p.Weekday() == time.Sunday {
		p = p.AddDate(0, 0, -1)
	}
	y, m, d := p.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, Cst)
}
