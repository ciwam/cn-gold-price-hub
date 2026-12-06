// Package ops 运维任务：应用日志按天滚动、每日 gzip 归档、SQLite 每日备份。
// 方案 §四（钉死）：应用日志 logs/app-YYYYMMDD.log；每日 00:05 把前一日
// app-*.log 与 prices-*.jsonl gzip 归档，保留 90 天；SQLite 每日 .backup
// 快照写 data/backups/gold-YYYYMMDD.db，保留 30 天。
package ops

import (
	"compress/gzip"
	"context"
	"database/sql"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Archiver 日志 gzip 归档：每日 00:05 压缩前一日日志，保留 keepDays 天。
type Archiver struct {
	LogDir   string
	KeepDays int
}

// Run 阻塞运行归档循环（随 ctx 结束）；启动时先补一次归档（服务重启不漏档）。
func (a *Archiver) Run(ctx context.Context) {
	a.RunOnce(time.Now())
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			a.RunOnce(now)
		}
	}
}

// RunOnce 到达 00:05（且今日未归档）时压缩前一日日志并清理过期档。
func (a *Archiver) RunOnce(now time.Time) {
	cst := time.FixedZone("CST", 8*3600)
	n := now.In(cst)
	marker := filepath.Join(a.LogDir, fmt.Sprintf(".archived-%s", n.Format("2006-01-02")))
	if n.Hour() != 0 || n.Minute() < 5 {
		return
	}
	if _, err := os.Stat(marker); err == nil {
		return // 今日已归档
	}
	yesterday := n.AddDate(0, 0, -1).Format("20060102")
	if err := a.gzipYesterday(yesterday); err != nil {
		log.Printf("[ops] 日志归档失败: %v", err)
		return
	}
	if err := os.WriteFile(marker, []byte(n.Format(time.RFC3339)), 0o644); err != nil {
		log.Printf("[ops] 归档标记写入失败: %v", err)
	}
	a.pruneOldArchives(n)
}

// gzipYesterday 把前一日 app-*.log 与 prices-*.jsonl 压缩为 .gz（原文件删除）。
func (a *Archiver) gzipYesterday(day string) error {
	patterns := []string{"app-" + day + ".log", "prices-" + day + ".jsonl"}
	var archived []string
	for _, p := range patterns {
		src := filepath.Join(a.LogDir, p)
		if _, err := os.Stat(src); err != nil {
			continue // 当日无日志（如未启动）不算失败
		}
		if err := gzipFile(src, src+".gz"); err != nil {
			return err
		}
		if err := os.Remove(src); err != nil {
			return err
		}
		archived = append(archived, p+".gz")
	}
	if len(archived) > 0 {
		log.Printf("[ops] 日志已归档: %s", strings.Join(archived, ", "))
	}
	return nil
}

func gzipFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	zw := gzip.NewWriter(out)
	zw.Name = filepath.Base(src)
	if _, err := io.Copy(zw, in); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return out.Sync()
}

// pruneOldArchives 删除超过 keepDays 的 .gz 档。
func (a *Archiver) pruneOldArchives(now time.Time) {
	if a.KeepDays <= 0 {
		return
	}
	cutoff := now.AddDate(0, 0, -a.KeepDays).Format("20060102")
	entries, err := os.ReadDir(a.LogDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".gz") {
			continue
		}
		// app-20261205.log.gz / prices-20261205.jsonl.gz → 取日期段比较
		base := strings.TrimSuffix(name, ".gz")
		base = strings.TrimSuffix(base, filepath.Ext(base)) // 去掉 .log/.jsonl
		day := ""
		if i := strings.LastIndex(base, "-"); i >= 0 {
			day = base[i+1:]
		}
		if len(day) == 8 && day < cutoff {
			if err := os.Remove(filepath.Join(a.LogDir, name)); err != nil {
				log.Printf("[ops] 过期档删除失败 %s: %v", name, err)
			}
		}
	}
}

// RotatingLogger 按天滚动的应用日志（logs/app-YYYYMMDD.log），写入 std log。
type RotatingLogger struct {
	dir string

	mu   *sync.Mutex
	day  string
	file *os.File
}

func NewRotatingLogger(dir string) *RotatingLogger {
	return &RotatingLogger{dir: dir, mu: &sync.Mutex{}}
}

// Write 实现 io.Writer，按天切文件（供 log.SetOutput）。
func (l *RotatingLogger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	day := time.Now().In(time.FixedZone("CST", 8*3600)).Format("20060102")
	if l.file == nil || day != l.day {
		if l.file != nil {
			l.file.Close()
		}
		if err := os.MkdirAll(l.dir, 0o755); err != nil {
			return 0, err
		}
		f, err := os.OpenFile(filepath.Join(l.dir, "app-"+day+".log"),
			os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return 0, err
		}
		l.file, l.day = f, day
	}
	return l.file.Write(p)
}

// Close 关闭当前日志文件。
func (l *RotatingLogger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		err := l.file.Close()
		l.file = nil
		return err
	}
	return nil
}

// Backup 每日 SQLite 快照（data/backups/gold-YYYYMMDD.db，保留 keepDays 天）。
// 用 VACUUM INTO 产生一致快照（不阻塞主连接的读，WAL 下安全）。
type Backup struct {
	DBPath   string // data/gold.db
	Dir      string // data/backups
	KeepDays int
}

// Run 阻塞运行备份循环：启动时先备份一次，之后每日 00:10 检查执行。
func (b *Backup) Run(ctx context.Context) {
	b.RunOnce(time.Now())
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			b.RunOnce(now)
		}
	}
}

// RunOnce 到达每日 00:10（且今日未备份）时执行快照并清理过期备份。
func (b *Backup) RunOnce(now time.Time) {
	cst := time.FixedZone("CST", 8*3600)
	n := now.In(cst)
	if n.Hour() != 0 || n.Minute() < 10 {
		return
	}
	day := n.Format("20060102")
	dst := filepath.Join(b.Dir, "gold-"+day+".db")
	if _, err := os.Stat(dst); err == nil {
		return // 今日已备份
	}
	if err := b.snapshot(dst); err != nil {
		log.Printf("[ops] SQLite 备份失败: %v", err)
		return
	}
	log.Printf("[ops] SQLite 已备份: %s", dst)
	b.pruneOld(n)
}

// pruneOld 删除超过 keepDays 的旧备份。
func (b *Backup) pruneOld(now time.Time) {
	if b.KeepDays <= 0 {
		return
	}
	cutoff := now.AddDate(0, 0, -b.KeepDays).Format("20060102")
	entries, err := os.ReadDir(b.Dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		// gold-20261205.db → 取日期段比较
		if !strings.HasPrefix(name, "gold-") || !strings.HasSuffix(name, ".db") {
			continue
		}
		day := strings.TrimSuffix(strings.TrimPrefix(name, "gold-"), ".db")
		if len(day) == 8 && day < cutoff {
			if err := os.Remove(filepath.Join(b.Dir, name)); err != nil {
				log.Printf("[ops] 过期备份删除失败 %s: %v", name, err)
			}
		}
	}
}

func (b *Backup) snapshot(dst string) error {
	if err := os.MkdirAll(b.Dir, 0o755); err != nil {
		return err
	}
	// VACUUM INTO 需要目标不存在；SQLite 通过 SQL 内建（modernc 支持）。
	// 直接用 database/sql 连一个只读连接执行，避免依赖 Store 内部句柄。
	tmp := dst + ".tmp"
	os.Remove(tmp)
	if err := vacuumInto(b.DBPath, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func vacuumInto(src, dst string) error {
	db, err := sql.Open("sqlite", "file:"+src+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec("VACUUM INTO '" + dst + "'")
	return err
}
