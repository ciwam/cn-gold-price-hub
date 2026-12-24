package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ciwang/gold-price-hub/internal/api"
	"github.com/ciwang/gold-price-hub/internal/cache"
	"github.com/ciwang/gold-price-hub/internal/calendar"
	"github.com/ciwang/gold-price-hub/internal/config"
	"github.com/ciwang/gold-price-hub/internal/fetcher"
	"github.com/ciwang/gold-price-hub/internal/ops"
	"github.com/ciwang/gold-price-hub/internal/scheduler"
	"github.com/ciwang/gold-price-hub/internal/store"
	"github.com/ciwang/gold-price-hub/internal/webui"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatalf("gold-price-hub: %v", err)
	}
}

func buildRegistry(cfg *config.Config) map[string]fetcher.Fetcher {
	// sina 双 Referer 场景：sge tick 与 intl tick 共用一个 fetcher，Referer 取 sina 系
	sinaClient := fetcher.NewHTTPClient(fetcher.DecorateOptions{
		Timeout: 3 * time.Second, HostLimit: 1.0 / 5.0, HostBurst: 1,
		Headers: map[string]string{"Referer": "https://finance.sina.com.cn"},
	})
	sgeClient := fetcher.NewHTTPClient(fetcher.DecorateOptions{
		Timeout: 5 * time.Second, HostLimit: 1.0 / 10.0, HostBurst: 1,
		Headers: map[string]string{"Referer": "https://www.sge.com.cn/"},
	})
	jijinhaoClient := fetcher.NewHTTPClient(fetcher.DecorateOptions{
		Timeout: 5 * time.Second, HostLimit: 1.0 / 10.0, HostBurst: 1,
		Headers: map[string]string{"Referer": "https://www.cngold.org/"},
	})
	brandClient := fetcher.NewHTTPClient(fetcher.DecorateOptions{
		Timeout: 5 * time.Second, HostLimit: 1.0 / 30.0, HostBurst: 1,
	})

	defaultClient := fetcher.NewHTTPClient(fetcher.DecorateOptions{
		Timeout: 5 * time.Second, HostLimit: 1.0 / 10.0, HostBurst: 1,
	})
	tencentClient := fetcher.NewHTTPClient(fetcher.DecorateOptions{
		Timeout: 3 * time.Second, HostLimit: 1.0 / 5.0, HostBurst: 1,
	})

	sina := fetcher.NewSinaFetcher(sinaClient)
	sge := fetcher.NewSGEFetcher(sgeClient)

	registry := map[string]fetcher.Fetcher{
		"icbc":          fetcher.NewICBCFetcher(defaultClient),
		"jijinhao":      fetcher.NewJijinhaoFetcher(jijinhaoClient),
		"brand":         fetcher.NewBrandFetcher(brandClient),
		"huangjinjiage": fetcher.NewHJJJFetcher(defaultClient),
		"jd":            fetcher.NewJDFetcher(defaultClient),
		// 降级链（方案 §四 钉死，按品种分链）：
		//   SGE 现货 新浪 → SGE 官网 → 东财（upstreams.eastmoney 启用时）
		//   国际盘 新浪 → 腾讯
		"sina": sina,
		"sge":  sge,
		"intl": fetcher.NewChainFetcher("intl", sina, fetcher.NewTencentFetcher(tencentClient)),
	}
	if cfg.Upstreams.Eastmoney {
		emClient := fetcher.NewHTTPClient(fetcher.DecorateOptions{
			Timeout: 5 * time.Second, HostLimit: 1.0 / 10.0, HostBurst: 1,
			Headers: map[string]string{"Referer": "https://quote.eastmoney.com/"},
		})
		registry["sge-spot"] = fetcher.NewChainFetcher("sge-spot", sina, sge,
			fetcher.NewEastmoneyFetcher(emClient))
	}
	return registry
}

// rootHandler /api 走 API，其余走 embed 的前端静态文件。
func rootHandler(apiH http.Handler) http.Handler {
	webH, err := webui.Handler()
	if err != nil {
		log.Fatalf("前端资源加载失败（需先 cd web && npm run build）: %v", err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			apiH.ServeHTTP(w, r)
			return
		}
		webH.ServeHTTP(w, r)
	})
}

func run(args []string) error {
	// 全部命令行参数（-config/-data-dir/-log-dir/-holidays）由 config.Load 统一解析
	cfg, err := config.Load(args)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.LogDir, 0o755); err != nil {
		return fmt.Errorf("创建日志目录 %s: %w", cfg.LogDir, err)
	}
	// 应用日志按天滚动 logs/app-YYYYMMDD.log（方案 §四 钉死）。
	// stderr 仅在终端直连时镜像（本地 dev.sh run 看控制台）；
	// 输出被重定向到文件时（远程 nohup 的 server.log）不再镜像，
	// 否则与 app-*.log 完全重复且 server.log 无限增长。
	errW := io.Writer(os.Stderr)
	if fi, err := os.Stderr.Stat(); err != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
		errW = io.Discard
	}
	log.SetOutput(io.MultiWriter(errW, ops.NewRotatingLogger(cfg.LogDir)))
	log.Printf("配置加载完成: addr=%s data=%s logs=%s", cfg.Server.Addr, cfg.DataDir, cfg.LogDir)

	cal, err := calendar.Load(cfg.HolidaysPath)
	if err != nil {
		return err
	}
	log.Printf("交易日历就绪: %s（%d 条节假日）", cfg.HolidaysPath, len(cal.Holidays))

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	log.Printf("SQLite 就绪: %s", filepath.Join(cfg.DataDir, "gold.db"))

	jsonl := store.NewJSONLLogger(cfg.LogDir)
	// 缓存兜底 TTL = 3×最大抓取周期（stale 按源周期算，此值仅用于无缓存条目的回退判定）
	maxPeriod := cfg.Poll.SGE
	for _, p := range []time.Duration{cfg.Poll.Intl, cfg.Poll.ICBC, cfg.Poll.Brand} {
		if p > maxPeriod {
			maxPeriod = p
		}
	}
	c := cache.New(3 * maxPeriod)
	registry := buildRegistry(cfg)
	sched := scheduler.New(cfg, cal, c, st, jsonl, registry)

	// 运维任务：日志 gzip 归档（00:05，保留 90 天）+ SQLite 每日备份（00:10，保留 30 天）
	opsCtx, opsStop := context.WithCancel(context.Background())
	defer opsStop()
	go (&ops.Archiver{LogDir: cfg.LogDir, KeepDays: 90}).Run(opsCtx)
	go (&ops.Backup{
		DBPath: filepath.Join(cfg.DataDir, "gold.db"),
		Dir:    filepath.Join(cfg.DataDir, "backups"), KeepDays: 30,
	}).Run(opsCtx)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	sched.Start(ctx)
	log.Printf("调度器已启动: SGE=%v 国际盘=%v 工行=%v 品牌=%v",
		cfg.Poll.SGE, cfg.Poll.Intl, cfg.Poll.ICBC, cfg.Poll.Brand)

	srv := &http.Server{
		Addr: cfg.Server.Addr,
		Handler: rootHandler(api.Handler(api.Dependencies{
			DB: st, Cache: c, Cal: cal,
			FrontendPoll: cfg.FrontendPoll, IdlePoll: 60 * time.Second,
			RecycleCfg: api.RecycleCfg{BankRange: cfg.RecycleEstimate.Bank, BrandRange: cfg.RecycleEstimate.Brand},
		})),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("HTTP 服务启动: http://0.0.0.0%s", cfg.Server.Addr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP 服务异常退出: %w", err)
		}
	case <-ctx.Done():
		log.Println("收到退出信号，开始优雅关闭...")
		// 先停调度（context 取消会让 ticker 退出），给 in-flight 抓取 1s 收尾缓冲
		stop()
		time.Sleep(1 * time.Second)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("HTTP 关闭超时: %v", err)
		}
	}
	log.Println("已退出")
	return nil
}
