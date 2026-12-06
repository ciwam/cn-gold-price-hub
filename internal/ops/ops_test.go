package ops

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openHelper(path string) (*sql.DB, error) {
	return sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
}

func TestRotatingLoggerSwitchesDay(t *testing.T) {
	dir := t.TempDir()
	l := NewRotatingLogger(dir)
	if _, err := l.Write([]byte("line1\n")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	day := time.Now().In(time.FixedZone("CST", 8*3600)).Format("20060102")
	f1 := filepath.Join(dir, "app-"+day+".log")
	if b, err := os.ReadFile(f1); err != nil || string(b) != "line1\n" {
		t.Fatalf("日志内容不符: %q err=%v", b, err)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}
}

func TestArchiverGzipsYesterdayAndPrunes(t *testing.T) {
	dir := t.TempDir()
	cst := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 6, 0, 5, 0, 0, cst)
	yesterday := now.AddDate(0, 0, -1).Format("20060102")

	// 前一日日志 + 过期档（100 天前）
	os.WriteFile(filepath.Join(dir, "app-"+yesterday+".log"), []byte("old log"), 0o644)
	os.WriteFile(filepath.Join(dir, "prices-"+yesterday+".jsonl"), []byte("{\"price\":800}\n"), 0o644)
	old := now.AddDate(0, 0, -100).Format("20060102")
	os.WriteFile(filepath.Join(dir, "app-"+old+".log.gz"), []byte("stale"), 0o644)

	a := &Archiver{LogDir: dir, KeepDays: 90}
	a.RunOnce(now)

	for _, name := range []string{"app-" + yesterday + ".log.gz", "prices-" + yesterday + ".jsonl.gz"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("应生成 %s: %v", name, err)
		}
	}
	// 原文件应删除
	if _, err := os.Stat(filepath.Join(dir, "app-"+yesterday+".log")); !os.IsNotExist(err) {
		t.Error("归档后原日志应删除")
	}
	// 过期档应清理
	if _, err := os.Stat(filepath.Join(dir, "app-"+old+".log.gz")); !os.IsNotExist(err) {
		t.Error("超过 90 天的档应删除")
	}
	// 当日 00:05 前不归档
	dir2 := t.TempDir()
	os.WriteFile(filepath.Join(dir2, "app-"+yesterday+".log"), []byte("x"), 0o644)
	(&Archiver{LogDir: dir2, KeepDays: 90}).RunOnce(time.Date(2026, 12, 6, 0, 4, 0, 0, cst))
	if _, err := os.Stat(filepath.Join(dir2, "app-"+yesterday+".log.gz")); !os.IsNotExist(err) {
		t.Error("00:05 前不应归档")
	}
}

func TestBackupVacuumIntoAndPrune(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "gold.db")
	// 建一个带数据的库
	db, err := openHelper(dbPath)
	if err != nil {
		t.Fatalf("建库失败: %v", err)
	}
	if _, err := db.Exec("CREATE TABLE t(x INT); INSERT INTO t VALUES (42)"); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	db.Close()

	b := &Backup{DBPath: dbPath, Dir: filepath.Join(tmp, "backups"), KeepDays: 30}
	now := time.Date(2026, 12, 6, 0, 10, 0, 0, time.FixedZone("CST", 8*3600))
	b.RunOnce(now)

	dst := filepath.Join(b.Dir, "gold-20261206.db")
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("备份应生成: %v", err)
	}
	// 快照内容可读
	snap, err := openHelper(dst)
	if err != nil {
		t.Fatalf("打开快照失败: %v", err)
	}
	rows, err := snap.Query("SELECT x FROM t")
	if err != nil {
		t.Fatalf("快照查询失败: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("快照应有数据")
	}
	// 过期备份清理
	old := now.AddDate(0, 0, -40).Format("20060102")
	os.WriteFile(filepath.Join(b.Dir, "gold-"+old+".db"), []byte("x"), 0o644)
	b.pruneOld(now)
	if _, err := os.Stat(filepath.Join(b.Dir, "gold-"+old+".db")); !os.IsNotExist(err) {
		t.Error("超过 30 天的备份应删除")
	}
}
