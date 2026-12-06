package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version    INTEGER PRIMARY KEY,
	applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE IF NOT EXISTS prices (
	source     TEXT NOT NULL,
	symbol     TEXT NOT NULL,
	price_type TEXT NOT NULL,
	weight     INT  NOT NULL DEFAULT 0,
	price      REAL NOT NULL,
	currency   TEXT NOT NULL,
	unit       TEXT NOT NULL,
	quote_time TEXT NOT NULL,
	trade_date TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (source, symbol, price_type, weight)
);
CREATE INDEX IF NOT EXISTS idx_prices_type ON prices(price_type);

CREATE TABLE IF NOT EXISTS price_history (
	source     TEXT NOT NULL,
	symbol     TEXT NOT NULL,
	price_type TEXT NOT NULL,
	trade_date TEXT NOT NULL,
	ts         TEXT NOT NULL,
	price      REAL NOT NULL,
	PRIMARY KEY (source, symbol, price_type, ts)
);
CREATE INDEX IF NOT EXISTS idx_hist_sym ON price_history(symbol, trade_date);

CREATE TABLE IF NOT EXISTS source_health (
	source            TEXT PRIMARY KEY,
	last_success_at   TEXT,
	consecutive_fails INT NOT NULL DEFAULT 0
);

INSERT OR IGNORE INTO schema_migrations (version) VALUES (1);
`

type Store struct {
	db *sql.DB
}

// Open 打开（或创建）数据库，建目录、设 WAL 与 busy_timeout、跑迁移。
func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录 %s: %w", dataDir, err)
	}
	dsn := "file:" + filepath.Join(dataDir, "gold.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite: %w", err)
	}
	// 单写连接，避免 SQLITE_BUSY
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("连接 SQLite: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("执行 DDL: %w", err)
	}
	return &Store{db: db}, nil
}

// Close 关闭连接（WAL checkpoint 在连接关闭时自动执行）。
func (s *Store) Close() error {
	return s.db.Close()
}

// Healthy 报告数据库是否可查询。
func (s *Store) Healthy() bool {
	return s.db != nil && s.db.Ping() == nil
}
