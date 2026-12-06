package api

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"
)

type HealthResponse struct {
	OK bool `json:"ok"`
	DB bool `json:"db"`
}

type Dependencies struct {
	DBHealthy func() bool
	StartTime time.Time
}

// Handler 注册全部 API 路由。限流与业务端点在后续步骤接入。
func Handler(deps Dependencies) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		dbOK := deps.DBHealthy()
		status := http.StatusOK
		if !dbOK {
			status = http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(HealthResponse{OK: dbOK, DB: dbOK})
	})
	return logRequests(mux)
}

var requestCount atomic.Int64

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		requestCount.Add(1)
		_ = start // 接入 slog 后输出请求日志
	})
}
