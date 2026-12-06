package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ciwang/gold-price-hub/internal/fetcher"
)

// UpsertPrices 批量写入最新价（先逐条日志成功后才写 DB 的顺序由调用方控制）。
func (s *Store) UpsertPrices(points []fetcher.PricePoint) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO prices
		(source, symbol, price_type, weight, price, currency, unit, quote_time, trade_date, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source, symbol, price_type, weight)
		DO UPDATE SET price=excluded.price, currency=excluded.currency, unit=excluded.unit,
			quote_time=excluded.quote_time, trade_date=excluded.trade_date, updated_at=excluded.updated_at`)
	if err != nil {
		return fmt.Errorf("准备 upsert: %w", err)
	}
	defer stmt.Close()
	for _, p := range points {
		if _, err := stmt.Exec(p.Source, p.Symbol, p.PriceType, 0, p.Price,
			p.Currency, p.Unit, quoteTimeStr(p.QuoteTime), p.TradeDate, nowStr()); err != nil {
			return fmt.Errorf("upsert %s: %w", p.Symbol, err)
		}
	}
	return tx.Commit()
}

// AppendHistory 追加历史（实时快照周期 60s；去重：同 symbol 同价格同分钟跳过）。
func (s *Store) AppendHistory(points []fetcher.PricePoint) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO price_history
		(source, symbol, price_type, trade_date, ts, price)
		VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range points {
		ts := p.QuoteTime.In(CST).Truncate(time.Minute)
		if _, err := stmt.Exec(p.Source, p.Symbol, p.PriceType, p.TradeDate, ts.Format(time.RFC3339), p.Price); err != nil {
			return fmt.Errorf("append history %s: %w", p.Symbol, err)
		}
	}
	return tx.Commit()
}

// MarkSuccess / MarkFail 维护 source_health。
func (s *Store) MarkSuccess(source string) error {
	_, err := s.db.Exec(`INSERT INTO source_health (source, last_success_at, consecutive_fails)
		VALUES (?, ?, 0)
		ON CONFLICT(source) DO UPDATE SET last_success_at=excluded.last_success_at, consecutive_fails=0`,
		source, nowStr())
	return err
}

func (s *Store) MarkFail(source string) error {
	_, err := s.db.Exec(`INSERT INTO source_health (source, last_success_at, consecutive_fails)
		VALUES (?, NULL, 1)
		ON CONFLICT(source) DO UPDATE SET consecutive_fails=consecutive_fails+1`,
		source)
	return err
}

// JSONLLogger append-only 价格日志，按天滚动 logs/prices-YYYYMMDD.jsonl。
type JSONLLogger struct {
	dir string
}

func NewJSONLLogger(dir string) *JSONLLogger {
	return &JSONLLogger{dir: dir}
}

// Append 先于 DB 写入调用；失败返回错误但不阻断（调用方仅告警）。
func (l *JSONLLogger) Append(points []fetcher.PricePoint) error {
	if len(points) == 0 {
		return nil
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return err
	}
	day := time.Now().In(CST).Format("20060102")
	f, err := os.OpenFile(filepath.Join(l.dir, "prices-"+day+".jsonl"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, p := range points {
		rec := priceLogRecord{
			Symbol:    p.Symbol,
			Source:    p.Source,
			PriceType: p.PriceType,
			Price:     p.Price,
			Currency:  p.Currency,
			Unit:      p.Unit,
			QuoteTime: quoteTimeStr(p.QuoteTime),
			TradeDate: p.TradeDate,
			FetchedAt: nowStr(),
		}
		if err := enc.Encode(rec); err != nil {
			return err
		}
	}
	return nil
}

// priceLogRecord JSONL 每行的 schema（方案 §四：PricePoint 序列化 + fetched_at）。
type priceLogRecord struct {
	Symbol    string  `json:"symbol"`
	Source    string  `json:"source"`
	PriceType string  `json:"price_type"`
	Price     float64 `json:"price"`
	Currency  string  `json:"currency"`
	Unit      string  `json:"unit"`
	QuoteTime string  `json:"quote_time"`
	TradeDate string  `json:"trade_date"`
	FetchedAt string  `json:"fetched_at"`
}

// CST 北京时区（与 fetcher.Cst 同值，避免循环依赖重复定义）。
var CST = time.FixedZone("CST", 8*3600)

func quoteTimeStr(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(CST).Format(time.RFC3339)
}

func nowStr() string { return time.Now().In(CST).Format(time.RFC3339) }
