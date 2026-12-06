package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

// dist 为前端构建产物（构建流程：cd web && npm run build 后，
// 由 Makefile/脚本把 web/dist 拷贝到 internal/webui/dist）。
//
//go:embed all:dist
var dist embed.FS

// Handler 返回前端静态文件 handler。
// SPA 回退：非 /api 路径全部落到 index.html。
func Handler() (http.Handler, error) {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, err
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			path = "index.html"
		}
		if _, err := fs.Stat(sub, path); err != nil {
			// SPA 回退
			r.URL.Path = "/"
		}
		fileServer.ServeHTTP(w, r)
	}), nil
}
