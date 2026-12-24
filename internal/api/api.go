package api

import (
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/ciwang/gold-price-hub/internal/cache"
	"github.com/ciwang/gold-price-hub/internal/calendar"
	"github.com/ciwang/gold-price-hub/internal/store"
)

// Dependencies API 依赖注入。
type Dependencies struct {
	DB        *store.Store
	Cache     *cache.Cache
	Cal       *calendar.Calendar
	FrontendPoll time.Duration // 前端建议轮询间隔（交易时段）
	IdlePoll     time.Duration // 非交易时段建议间隔（60s）
	LimiterR   float64          // 每 IP 限流速率（qps）
	LimiterB   int              // 令牌桶容量
	RecycleCfg RecycleCfg       // 回收估算价差配置
}

// Handler 注册全部 API 路由：/api/health、/api/prices、/api/prices/history、/api/session。
// 限流打在缓存前（方案 §三.5）。
func Handler(deps Dependencies) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", handleHealth(deps))
	mux.HandleFunc("GET /api/prices", handlePrices(deps))
	mux.HandleFunc("GET /api/prices/history", handleHistory(deps))
	mux.HandleFunc("GET /api/session", handleSession(deps))
	mux.HandleFunc("GET /api/recycle-estimate", handleRecycleEstimate(deps))

	var h http.Handler = mux
	h = rateLimit(deps.limiterParams())(h)
	return h
}

// ---- /api/health ----

func handleHealth(deps Dependencies) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dbOK := deps.DB.Healthy()
		status := http.StatusOK
		if !dbOK {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, HealthResponse{OK: dbOK, DB: dbOK})
	}
}

type HealthResponse struct {
	OK bool `json:"ok"`
	DB bool `json:"db"`
}

// ---- /api/prices ----

type PriceItem struct {
	Symbol    string   `json:"symbol"`
	PriceType string   `json:"price_type"`
	Price     float64  `json:"price"`
	Currency  string   `json:"currency"`
	Unit      string   `json:"unit"`
	Source    string   `json:"source"`
	QuoteTime string   `json:"quote_time"`
	Stale     bool     `json:"stale"`
	ChangePct *float64 `json:"change_pct"` // 无昨日基准为 null（前端显示「--」）
}

type PricesResponse struct {
	UpdatedAt    string      `json:"updated_at"`
	PollInterval int         `json:"poll_interval"` // 秒
	Items        []PriceItem `json:"items"`
}

func handlePrices(deps Dependencies) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := deps.DB.AllPrices()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		now := time.Now()
		// 同一 symbol+price_type 可能有多源（jijinhao/huangjinjiage 互为备份），
		// 展示去重：只保留报价时间最新的一条
		type dedupKey struct{ symbol, ptype string }
		latest := make(map[dedupKey]PriceItem, len(rows))
		order := make([]dedupKey, 0, len(rows))
		for _, row := range rows {
			item := PriceItem{
				Symbol:    row.Symbol,
				PriceType: row.PriceType,
				Price:     row.Price,
				Currency:  row.Currency,
				Unit:      row.Unit,
				Source:    row.Source,
				QuoteTime: row.QuoteTime,
			}
			// stale 判定：缓存条目按 3×该源周期；无条目时用兜底 TTL（最大周期）
			if e, ok := deps.Cache.Get(row.Symbol); ok {
				item.Stale = deps.Cache.IsStale(e)
			} else if t, err := time.Parse(time.RFC3339, row.UpdatedAt); err == nil {
				item.Stale = now.Sub(t) > deps.Cache.TTL()
			}
			// 涨跌幅：取昨日收盘基准
			if prev, err := deps.DB.PrevClose(row.Symbol); err == nil && prev > 0 {
				pct := (row.Price - prev) / prev * 100
				item.ChangePct = &pct
			}
			key := dedupKey{row.Symbol, row.PriceType}
			if prev, ok := latest[key]; !ok || item.QuoteTime > prev.QuoteTime {
				if !ok {
					order = append(order, key)
				}
				latest[key] = item
			}
		}
		items := make([]PriceItem, 0, len(order))
		for _, key := range order {
			items = append(items, latest[key])
		}
		writeJSON(w, http.StatusOK, PricesResponse{
			UpdatedAt:    now.In(calendar.Cst).Format(time.RFC3339),
			PollInterval: int(deps.pollInterval().Seconds()),
			Items:        items,
		})
	}
}

func (d Dependencies) pollInterval() time.Duration {
	if d.Cal.IsMarketOpen(time.Now()) {
		return d.FrontendPoll
	}
	return d.IdlePoll
}

// ---- /api/prices/history ----

type HistoryResponse struct {
	Symbol string             `json:"symbol"`
	Points []store.HistoryPoint `json:"points"`
}

func handleHistory(deps Dependencies) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		symbol := r.URL.Query().Get("symbol")
		if symbol == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "缺少 symbol 参数")
			return
		}
		days := 7
		if d, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil {
			switch d {
			case 7, 30, 365:
				days = d
			default:
				writeError(w, http.StatusBadRequest, "bad_request", "days 仅支持 7/30/365")
				return
			}
		}
		// cutoff 按 CST 计算传入（SQLite date('now') 是 UTC，CST 早晨差一天）
		cutoff := time.Now().In(calendar.Cst).AddDate(0, 0, -days).Format("2006-01-02")
		points, err := deps.DB.History(symbol, days, cutoff)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		if points == nil {
			points = []store.HistoryPoint{}
		}
		writeJSON(w, http.StatusOK, HistoryResponse{Symbol: symbol, Points: points})
	}
}

// ---- /api/session ----

type SessionResponse struct {
	MarketOpen   bool   `json:"market_open"`
	PollInterval int    `json:"poll_interval"` // 秒
	NextOpen     string `json:"next_open"`     // 下次开盘时间（ISO8601 +08:00），开盘时为空串
}

func handleSession(deps Dependencies) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		now := time.Now()
		open := deps.Cal.IsMarketOpen(now)
		resp := SessionResponse{
			MarketOpen:   open,
			PollInterval: int(deps.pollInterval().Seconds()),
		}
		if !open {
			if next := nextOpenTime(deps.Cal, now); !next.IsZero() {
				resp.NextOpen = next.In(calendar.Cst).Format(time.RFC3339)
			} // 零值：15 天内无开市时刻（日历数据缺失），留空不展示错误时间
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// nextOpenTime 估算下次开盘时刻（简化：逐分钟向后找第一个开市时刻）。
// 扫描 15 天：最长连休（春节/国庆 8 天）+ 周末也覆盖；仍未命中则返回零值
// （handleSession 输出空串，前端隐藏「下次开盘」而非展示错误时间）。
func nextOpenTime(cal *calendar.Calendar, now time.Time) time.Time {
	c := now.In(calendar.Cst).Truncate(time.Minute)
	for i := 0; i < 24*60*15; i++ {
		c = c.Add(time.Minute)
		if cal.IsMarketOpen(c) {
			return c
		}
	}
	return time.Time{}
}

// ---- 限流 ----

type limiterParams struct{ r float64; b int }

func (d Dependencies) limiterParams() limiterParams {
	r, b := d.LimiterR, d.LimiterB
	if r <= 0 {
		// 2 qps：前端轮询 3 请求/5s（0.6qps）+ 交互请求（走势图切换等）共存，
		// 1 qps 会把交互请求撞成 429
		r = 2.0
	}
	if b <= 0 {
		b = 8
	}
	return limiterParams{r: r, b: b}
}

type ipLimiter struct {
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
	r        float64
	b        int
}

func rateLimit(p limiterParams) func(http.Handler) http.Handler {
	l := &ipLimiter{limiters: make(map[string]*rate.Limiter), r: p.r, b: p.b}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// /api/health 不计限流（供监控探测）
			if r.URL.Path == "/api/health" {
				next.ServeHTTP(w, r)
				return
			}
			ip := clientIP(r)
			if !l.allow(ip) {
				w.Header().Set("Retry-After", "1")
				writeError(w, http.StatusTooManyRequests, "rate_limited", "请求过于频繁，请稍后再试")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (l *ipLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	lim, ok := l.limiters[ip]
	if !ok {
		lim = rate.NewLimiter(rate.Limit(l.r), l.b)
		l.limiters[ip] = lim
		// 简单防膨胀：超 1 万 IP 清空重建
		if len(l.limiters) > 10000 {
			l.limiters = make(map[string]*rate.Limiter)
			lim = rate.NewLimiter(rate.Limit(l.r), l.b)
			l.limiters[ip] = lim
		}
	}
	return lim.Allow()
}

// clientIP 取限流用客户端 IP。
// 仅信任同机反代（RemoteAddr 为回环）传来的 X-Forwarded-For，且取最后一个条目
// （nginx $proxy_add_x_forwarded_for 是追加语义，最后一项才是反代写入的真实 IP）；
// 直连请求一律用 RemoteAddr——XFF 可被客户端任意伪造，无条件信任会绕过限流。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	// 回环直连（同机 nginx 反代）才解析 XFF
	if host != "127.0.0.1" && host != "::1" {
		return host
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return host
	}
	if i := strings.LastIndex(xff, ","); i >= 0 {
		xff = xff[i+1:]
	}
	ip := strings.TrimSpace(xff)
	if ip == "" {
		return host
	}
	return ip
}

// ---- 通用输出 ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": msg},
	})
}

// ---- /api/recycle-estimate ----

type RecycleResponse struct {
	Anchors  map[string]float64             `json:"anchors"`  // 锚点价（SGE.AU9999）
	Ranges   []store.RecycleEstimate        `json:"ranges"`
	AsOf     string                         `json:"as_of"`
}

// RecycleCfg 回收估算配置（银行/品牌两档价差区间）。
type RecycleCfg struct {
	BankRange  [2]float64
	BrandRange [2]float64
}

func handleRecycleEstimate(deps Dependencies) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		row, err := deps.DB.PriceBySymbol("SGE.AU9999")
		if err != nil {
			writeJSON(w, http.StatusOK, RecycleResponse{
				Anchors: map[string]float64{},
				Ranges:  []store.RecycleEstimate{},
				AsOf:    time.Now().In(calendar.Cst).Format(time.RFC3339),
			})
			return
		}
		bank := deps.RecycleCfg.BankRange
		if bank == [2]float64{} {
			bank = [2]float64{10, 30}
		}
		brand := deps.RecycleCfg.BrandRange
		if brand == [2]float64{} {
			brand = [2]float64{10, 25}
		}
		writeJSON(w, http.StatusOK, RecycleResponse{
			Anchors: map[string]float64{"SGE.AU9999": row.Price},
			Ranges:  store.CalcRecycleEstimate(row.Price, bank, brand),
			AsOf:    time.Now().In(calendar.Cst).Format(time.RFC3339),
		})
	}
}
