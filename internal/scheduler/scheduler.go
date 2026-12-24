package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"bytes"

	"github.com/ciwang/gold-price-hub/internal/cache"
	"github.com/ciwang/gold-price-hub/internal/calendar"
	"github.com/ciwang/gold-price-hub/internal/config"
	"github.com/ciwang/gold-price-hub/internal/fetcher"
	"github.com/ciwang/gold-price-hub/internal/store"
)

// Scheduler 抓取编排：实时档 ticker + 日更档 cron + 告警。
type Scheduler struct {
	cfg      *config.Config
	cal      *calendar.Calendar
	cache    *cache.Cache
	st       *store.Store
	jsonl    *store.JSONLLogger
	alerter  *Alerter
	registry map[string]fetcher.Fetcher

	// sanity 校验器：逐源独立（偏离阈值按源分档）
	validators map[string]*fetcher.Validator
	// health 跟踪（内存态，落库由 store 负责）
	mu           sync.Mutex
	lastFetchOK  map[string]time.Time
	staleDetect  map[string]*calendar.StaleDetector
	lastRunDaily map[string]string // 日更任务幂等键: task → "2026-12-07"
}

func New(cfg *config.Config, cal *calendar.Calendar, c *cache.Cache, st *store.Store, jsonl *store.JSONLLogger, registry map[string]fetcher.Fetcher) *Scheduler {
	alerts := NewAlerter(cfg.Alerts.DingtalkWebhook, cfg.Alerts.MinInterval)
	validators := make(map[string]*fetcher.Validator, len(registry))
	dailySources := map[string]bool{"jijinhao": true, "huangjinjiage": true}
	intlSources := map[string]bool{"intl": true} // USD/oz，区间单独放宽
	for name := range registry {
		switch {
		case dailySources[name]:
			validators[name] = fetcher.NewValidator(fetcher.DailySanity())
		case intlSources[name]:
			validators[name] = fetcher.NewValidator(fetcher.IntlSanity())
		default:
			validators[name] = fetcher.NewValidator(fetcher.DefaultSanity())
		}
	}
	return &Scheduler{
		cfg: cfg, cal: cal, cache: c, st: st, jsonl: jsonl, alerter: alerts,
		registry:     registry,
		validators:   validators,
		lastFetchOK:  make(map[string]time.Time),
		staleDetect:  make(map[string]*calendar.StaleDetector),
		lastRunDaily: make(map[string]string),
	}
}

// Start 启动全部调度（阻塞前返回；内部 goroutine 随 ctx 结束）。
func (s *Scheduler) Start(ctx context.Context) {
	// 实时档 ticker
	go s.runTicker(ctx, "sge-tick", s.cfg.Poll.SGE, s.tickRealtime)
	go s.runTicker(ctx, "intl-tick", s.cfg.Poll.Intl, s.tickIntl)
	go s.runTicker(ctx, "brand-tick", s.cfg.Poll.Brand, s.tickBrand)
	// 日更档：每分钟检查一次 cron 时刻（10:30 主任务 / 14:00 补抓 / 11:00+15:00 回收文章）
	go s.runTicker(ctx, "daily-tick", time.Minute, func(c context.Context) { s.tickDaily(c) })
	// 日 K 增量回填（每日 16:30，tickSGEHistory 内部判断时刻）
	go s.runTicker(ctx, "sge-history-tick", time.Minute, s.tickSGEHistory)
	// 启动时近 7 天无日 K（新库/被清理）→ 自动回填 365 天，避免走势图长期空白
	go s.bootstrapHistory(ctx)
	// 启动时立即跑一轮实时抓取（不等第一个 tick）
	go s.tickRealtime(ctx)
	go s.tickBrand(ctx)
	// 启动时立即跑一轮日更抓取（银行金条/品牌零售/SHAU 周末也能拿到最近数据）
	go s.tickDaily(ctx, true)
}

// bootstrapHistory 启动自检：price_history 近 7 天无 SGE 日 K 则全量回填（幂等，仅启动时跑一次）。
func (s *Scheduler) bootstrapHistory(ctx context.Context) {
	latest, err := s.st.LatestHistoryDate("sge", "SGE.AU9999")
	if err != nil {
		log.Printf("[scheduler] 启动回填检查失败: %v", err)
		return
	}
	cutoff := time.Now().In(calendar.Cst).AddDate(0, 0, -7).Format("2006-01-02")
	if latest != "" && latest >= cutoff {
		return // 数据够新
	}
	log.Printf("[scheduler] SGE 日 K 近 7 天缺失（最新 %s），启动回填 365 天…", latest)
	if err := backfillSGEHistory(ctx, s.st, 365, s.registry["sge"]); err != nil {
		log.Printf("[scheduler] 启动回填失败: %v", err)
		return
	}
	log.Printf("[scheduler] 启动回填完成")
}

func (s *Scheduler) runTicker(ctx context.Context, name string, every time.Duration, fn func(context.Context)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.safeTick(name, ctx, fn)
		}
	}
}

// safeTick panic 兜底：任何 fetcher 解析路径的 panic（如上游格式漂移导致
// 数组越界）都不能杀死整个进程——nohup 部署无自动拉起。
func (s *Scheduler) safeTick(name string, ctx context.Context, fn func(context.Context)) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[scheduler] %s tick panic（已恢复）: %v\n%s", name, r, debug.Stack())
			s.alerter.Send(ctx, "panic", fmt.Sprintf("[%s] tick panic（已恢复）: %v", name, r))
		}
	}()
	fn(ctx)
}

// fetchAndStore 抓取 → sanity → JSONL → DB → 缓存 → health 的统一管线。
func (s *Scheduler) fetchAndStore(ctx context.Context, name string, symbols []string) {
	_ = s.fetchAndStoreErr(ctx, name, symbols)
}

// fetchAndStoreErr 同 fetchAndStore 但返回失败原因（供日更任务决定是否标记完成）。
func (s *Scheduler) fetchAndStoreErr(ctx context.Context, name string, symbols []string) error {
	f, ok := s.registry[name]
	if !ok {
		return fmt.Errorf("未知来源 %s", name)
	}
	points, err := f.Fetch(ctx, symbols)
	if err != nil {
		s.markFail(name, err)
		return err
	}
	// sanity 校验，拒绝的跳过并告警
	valid := make([]fetcher.PricePoint, 0, len(points))
	var rejected []string
	for _, p := range points {
		if err := s.validators[name].Validate(p); err != nil {
			rejected = append(rejected, err.Error())
			continue
		}
		valid = append(valid, p)
	}
	if len(rejected) > 0 {
		s.alerter.Send(ctx, "sanity", fmt.Sprintf("[%s] sanity 拒绝 %d 条: %s", name, len(rejected), strings.Join(rejected, "; ")))
	}
	if len(valid) == 0 {
		err := fmt.Errorf("产出 0 条（共 %d，拒绝 %d）", len(points), len(rejected))
		s.markFail(name, err)
		return err
	}
	// JSONL 先写（失败仅告警不阻断）
	if err := s.jsonl.Append(valid); err != nil {
		s.alerter.Send(ctx, "jsonl", fmt.Sprintf("[%s] JSONL 写入失败: %v", name, err))
	}
	if err := s.st.UpsertPrices(valid); err != nil {
		s.alerter.Send(ctx, "db", fmt.Sprintf("[%s] prices 落库失败: %v", name, err))
		s.markFail(name, err)
		return err
	}
	// 实时档品种追加 history 快照
	if s.isRealtime(name) {
		if err := s.st.AppendHistory(valid); err != nil {
			log.Printf("[scheduler] %s history 追加失败: %v", name, err)
		}
	}
	s.cache.Set(pointMap(valid), s.sourcePeriod(name))
	if err := s.st.MarkSuccess(name); err != nil {
		log.Printf("[scheduler] %s health 落库失败: %v", name, err)
	}
	s.mu.Lock()
	s.lastFetchOK[name] = time.Now()
	s.mu.Unlock()
	return nil
}

// sourcePeriod 源的抓取周期（缓存 stale = 3×周期 按源计算）。
func (s *Scheduler) sourcePeriod(name string) time.Duration {
	switch name {
	case "sina", "sge":
		return s.cfg.Poll.SGE
	case "intl":
		return s.cfg.Poll.Intl
	case "icbc", "jd":
		return s.cfg.Poll.ICBC
	case "brand":
		return s.cfg.Poll.Brand
	default:
		return s.cfg.Poll.Intl
	}
}

func (s *Scheduler) isRealtime(name string) bool {
	switch name {
	case "sina", "sge", "icbc", "jd", "brand", "jijinhao", "huangjinjiage", "intl":
		return true
	}
	return false
}

func pointMap(points []fetcher.PricePoint) map[string]fetcher.PricePoint {
	m := make(map[string]fetcher.PricePoint, len(points))
	for _, p := range points {
		m[p.Symbol] = p
	}
	return m
}

func (s *Scheduler) markFail(name string, err error) {
	_ = s.st.MarkFail(name)
	log.Printf("[scheduler] %s 抓取失败: %v", name, err)
	s.mu.Lock()
	n := 0
	s.mu.Unlock()
	// 连续失败 N=3 由 source_health 记录；告警在此处简单触发（去重交给 Alerter）
	s.alerter.Send(context.Background(), "fetch", fmt.Sprintf("[%s] 抓取失败: %v", name, err))
	_ = n
}

// ---- 实时档 tick ----

func (s *Scheduler) tickRealtime(ctx context.Context) {
	if !s.cal.IsMarketOpen(time.Now()) {
		return
	}
	s.fetchAndStore(ctx, "sina", []string{"SGE.AU9999", "SGE.AUTD", "SGE.AU100G", "SGE.MAUTD", "SHFE.AU0"})
	s.fetchAndStore(ctx, "sge", []string{"SGE.AU9999"})
}

func (s *Scheduler) tickIntl(ctx context.Context) {
	s.fetchAndStore(ctx, "intl", []string{"XAU.USD", "XAU.GC"})
}

func (s *Scheduler) tickBrand(ctx context.Context) {
	s.fetchAndStore(ctx, "brand", []string{
		"BRAND.CTF.RETAIL", "BRAND.CTF.BAR.CRAFT", "BRAND.CTF.INVEST", "BRAND.CTF.RECYCLE",
		"BRAND.LKF.RETAIL", "BRAND.LKF.RECYCLE", "BRAND.LKF.EXCHANGE",
		"BRAND.ZLF.RETAIL.999", "BRAND.ZLF.RETAIL.9999",
	})
}

// ---- 日更档 ----

// dailyTasks 日更任务定义：任务名 → (来源, symbols, 触发时刻列表 HH:MM)。
type dailyTask struct {
	source  string
	symbols []string
	times   []string // "HH:MM"
}

func (s *Scheduler) dailyTasks() []dailyTask {
	return []dailyTask{
		{source: "jijinhao", symbols: []string{
			"BANK.ICBC.BAR", "BANK.CCB.BAR", "BANK.BOC.BAR", "BANK.ABC.BAR",
			"BANK.PINGAN.BAR", "BANK.SPDB.BAR", "BANK.CHINAGOLD.BAR",
			"BRAND.CTF.RETAIL", "BRAND.CSS.RETAIL", "BRAND.LM.RETAIL", "BRAND.CTF.BAR.CRAFT",
		}, times: []string{"10:30", "14:00"}},
		{source: "huangjinjiage", symbols: s.registry["huangjinjiage"].Symbols(), times: []string{"10:30", "11:00", "15:00"}},
		// SHAU 上海金基准价：每日早盘 10:15 定价（日更口径，不受交易时段门控）
		{source: "sge", symbols: []string{"SGE.SHAU"}, times: []string{"10:30", "14:00"}},
	}
}

// tickSGEHistory 每日 16:30 起增量回填 SGE 日 K（幂等，INSERT OR IGNORE）。
// 窗口 16:30-17:00（ticker 1min 一跳，错过 16:30 整点也能补跑）；
// 失败不写幂等键，下一分钟自动重试。
func (s *Scheduler) tickSGEHistory(ctx context.Context) {
	key := "sge-history"
	today := time.Now().In(calendar.Cst).Format("2006-01-02")
	hm := time.Now().In(calendar.Cst).Format("15:04")
	if hm < "16:30" || hm >= "17:00" {
		return
	}
	s.mu.Lock()
	done := s.lastRunDaily[key] == today
	s.mu.Unlock()
	if done {
		return
	}
	if err := backfillSGEHistory(ctx, s.st, 30, s.registry["sge"]); err != nil {
		s.alerter.Send(ctx, "backfill", fmt.Sprintf("[sge-history] 增量回填失败: %v", err))
		return // 失败不标记，下分钟重试
	}
	log.Printf("[scheduler] SGE 日 K 增量回填完成 %s", today)
	s.mu.Lock()
	s.lastRunDaily[key] = today
	s.mu.Unlock()
}

// backfillSGEHistory 拉取 Dailyhq 最近 days 自然日的日 K 并写入（供调度与 backfill 命令共用）。
func backfillSGEHistory(ctx context.Context, st *store.Store, days int, f fetcher.Fetcher) error {
	sgeF, ok := f.(interface {
		FetchDailyK(ctx context.Context) ([]fetcher.DailyK, error)
	})
	if !ok {
		return fmt.Errorf("sge fetcher 不支持 FetchDailyK")
	}
	rows, err := sgeF.FetchDailyK(ctx)
	if err != nil {
		return err
	}
	cutoff := time.Now().AddDate(0, 0, -days).Format("2006-01-02")
	points := make([]store.HistoryInsert, 0, len(rows))
	for _, r := range rows {
		if r.Date < cutoff || r.Close <= 0 {
			continue
		}
		points = append(points, store.HistoryInsert{
			Source: "sge", Symbol: "SGE.AU9999", PriceType: fetcher.PriceTypeExchangeBase,
			TradeDate: r.Date, Ts: r.Date + "T15:30:00+08:00", Price: r.Close,
		})
	}
	return st.InsertHistoryDaily(points)
}

// tickDaily 日更任务：仅到触发时刻执行（cron ticker 用）；force=true 时忽略时刻
// 立即跑全部任务（服务启动时补一轮，幂等键 slot=startup）。
func (s *Scheduler) tickDaily(ctx context.Context, force ...bool) {
	now := time.Now().In(calendar.Cst)
	today := now.Format("2006-01-02")
	hm := now.Format("15:04")
	startup := len(force) > 0 && force[0]
	for _, task := range s.dailyTasks() {
		key := task.source
		slot := hm
		if startup {
			slot = "startup"
		} else {
			due := false
			for _, tt := range task.times {
				if hm == tt {
					due = true
					break
				}
			}
			if !due {
				continue
			}
		}
		s.mu.Lock()
		done := s.lastRunDaily[key+"_slot_"+slot] == today
		s.mu.Unlock()
		if done {
			continue // 幂等键：当日该时段已跑过
		}
		log.Printf("[scheduler] 日更任务 %s @%s 启动", key, slot)
		if err := s.fetchAndStoreErr(ctx, task.source, task.symbols); err != nil {
			// 失败不写幂等键：同分钟 ticker 不重跑（key 含 slot），但下个时段槽位
			// 或下次启动 startup 补跑仍会执行；告警由 fetchAndStore 内部发出
			log.Printf("[scheduler] 日更任务 %s @%s 失败: %v", key, slot, err)
			continue
		}
		s.mu.Lock()
		s.lastRunDaily[key+"_slot_"+slot] = today
		s.mu.Unlock()
	}
}

// ---- 告警 ----

// Alerter 钉钉 webhook 告警，同类告警 min_interval 去重；webhook 为空则只记日志。
type Alerter struct {
	webhook     string
	minInterval time.Duration

	mu       sync.Mutex
	lastSent map[string]time.Time
}

func NewAlerter(webhook string, minInterval time.Duration) *Alerter {
	return &Alerter{webhook: webhook, minInterval: minInterval, lastSent: make(map[string]time.Time)}
}

func (a *Alerter) Send(ctx context.Context, kind, msg string) {
	full := fmt.Sprintf("[gold-price-hub][%s] %s", kind, msg)
	log.Printf("[alert] %s", full)
	if a.webhook == "" {
		return
	}
	a.mu.Lock()
	if last, ok := a.lastSent[kind]; ok && time.Since(last) < a.minInterval {
		a.mu.Unlock()
		return // 同类告警去重
	}
	a.lastSent[kind] = time.Now()
	a.mu.Unlock()

	body, _ := json.Marshal(map[string]any{
		"msgtype": "text",
		"text":    map[string]string{"content": full},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.webhook, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	// 独立带超时 client：DefaultClient 无超时，webhook 挂起会永久卡死调用方
	// tick goroutine（Send 在 fetchAndStore/markFail 中同步调用）
	alertClient := &http.Client{Timeout: 5 * time.Second}
	resp, err := alertClient.Do(req)
	if err != nil {
		log.Printf("[alert] 钉钉发送失败: %v", err)
		return
	}
	resp.Body.Close()
}
