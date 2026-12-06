package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ciwang/gold-price-hub/internal/api"
	"github.com/ciwang/gold-price-hub/internal/config"
	"github.com/ciwang/gold-price-hub/internal/store"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatalf("gold-price-hub: %v", err)
	}
}

func run(args []string) error {
	cfg, err := config.Load(args)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.LogDir, 0o755); err != nil {
		return fmt.Errorf("创建日志目录 %s: %w", cfg.LogDir, err)
	}
	log.Printf("配置加载完成: addr=%s data=%s logs=%s", cfg.Server.Addr, cfg.DataDir, cfg.LogDir)

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	log.Printf("SQLite 就绪: %s", filepath.Join(cfg.DataDir, "gold.db"))

	srv := &http.Server{
		Addr:              cfg.Server.Addr,
		Handler:           api.Handler(api.Dependencies{DBHealthy: st.Healthy, StartTime: time.Now()}),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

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
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("HTTP 关闭超时: %v", err)
		}
	}
	log.Println("已退出")
	return nil
}
