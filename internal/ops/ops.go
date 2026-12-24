// Package ops 运维任务：应用日志按天滚动、每日 gzip 归档、SQLite 每日备份。
// 方案 §四（钉死）：应用日志 logs/app-YYYYMMDD.log；每日 00:05 把前一日
// app-*.log 与 prices-*.jsonl gzip 归档，保留 90 天；SQLite 每日 .backup
// 快照写 data/backups/gold-YYYYMMDD.db，保留 30 天。
package ops

import (
	"compress/gzip"
	"context"
	"database/sql"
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

// RunOnce 追赶式归档：任一「昨日及更早的裸日志」存在且其自然日已过
// （CST 已到次日 00:05 后）即压缩归档——停机跨过零点后恢复的第一个
// tick 自动补上欠账，不再依赖「恰好停在 00:05-00:59 窗口」。
func (a *Archiver) RunOnce(now time.Time) {
	cst := time.FixedZone("CST", 8*3600)
	n := now.In(cst)
	// 00:00-00:05 缓冲：午夜后 logger 可能还持有昨日文件（极小窗口），
	// 等到 00:05 再归档与原窗口语义一致
	if n.Hour() == 0 && n.Minute() < 5 {
		return
	}
	entries, err := os.ReadDir(a.LogDir)
	if err != nil {
		return
	}
	today := n.Format("20060102")
	var archived []string
	for _, e := range entries {
		name := e.Name()
		day := ""
		if strings.HasPrefix(name, "app-") && strings.HasSuffix(name, ".log") {
			day = strings.TrimSuffix(strings.TrimPrefix(name, "app-"), ".log")
		} else if strings.HasPrefix(name, "prices-") && strings.HasSuffix(name, ".jsonl") {
			day = strings.TrimSuffix(strings.TrimPrefix(name, "prices-"), ".jsonl")
		}
		// 只归档「完整过去的自然日」；日期段须全数字（防异常文件名误归档）
		if len(day) != 8 || !isAllDigits(day) || day >= today {
			continue
		}
		src := filepath.Join(a.LogDir, name)
		if err := gzipFile(src, src+".gz"); err != nil {
			log.Printf("[ops] 日志归档失败 %s: %v", name, err)
			continue
		}
		if err := os.Remove(src); err != nil {
			log.Printf("[ops] 归档源删除失败 %s: %v", name, err)
			continue
		}
		archived = append(archived, name+".gz")
	}
	if len(archived) > 0 {
		log.Printf("[ops] 日志已归档: %s", strings.Join(archived, ", "))
		a.pruneOldArchives(n)
	}
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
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
	// HistoryKeepDays price_history 保留天数：超过则每日删除（先备份后删除）。
	// 分钟级快照无限增长约 4700 行/交易日；400 天覆盖 /api/history 的 365 天上限。
	HistoryKeepDays int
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

// RunOnce 追赶式备份：CST 00:10 后，今日快照不存在即执行（天然幂等）。
// 停机跨过零点后恢复的第一个 tick 自动补上今日备份；VACUUM INTO 在 WAL
// 下只取读锁，不阻塞业务写入。
func (b *Backup) RunOnce(now time.Time) {
	cst := time.FixedZone("CST", 8*3600)
	n := now.In(cst)
	if n.Hour() == 0 && n.Minute() < 10 {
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
	b.pruneHistory()
}

// pruneHistory 删除超保留期的 price_history 分钟快照行（按 trade_date，CST 口径），
// 保留 sge 源的日 K 骨架行（ts 含 T15:30）——按日豁免会让每个交易日（都有日 K）
// 的分钟行永远删不掉（第 3 轮审查实证）。
// DELETE 不缩小文件——空间在后续 VACUUM INTO 备份的自然复用中逐步回收，
// 不在业务时段做全量 VACUUM（会独占写锁阻塞 intl 每分钟写入）。
func (b *Backup) pruneHistory() {
	if b.HistoryKeepDays <= 0 {
		return
	}
	cutoff := time.Now().In(time.FixedZone("CST", 8*3600)).AddDate(0, 0, -b.HistoryKeepDays).Format("2006-01-02")
	db, err := sql.Open("sqlite", "file:"+b.DBPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		log.Printf("[ops] history 清理打开库失败: %v", err)
		return
	}
	defer db.Close()
	res, err := db.Exec(`DELETE FROM price_history
		WHERE trade_date < ? AND NOT (ts LIKE '%T15:30%' AND source = 'sge')`, cutoff)
	if err != nil {
		log.Printf("[ops] history 清理失败: %v", err)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[ops] price_history 清理 %d 行（保留 %d 天）", n, b.HistoryKeepDays)
	}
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
