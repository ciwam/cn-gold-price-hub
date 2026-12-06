package store

import (
	"database/sql"
	"fmt"
)

// PriceRow prices 表一行（API 层输出用）。
type PriceRow struct {
	Source    string
	Symbol    string
	PriceType string
	Weight    int
	Price     float64
	Currency  string
	Unit      string
	QuoteTime string
	TradeDate string
	UpdatedAt string
}

// AllPrices 全量最新价。
func (s *Store) AllPrices() ([]PriceRow, error) {
	rows, err := s.db.Query(`SELECT source, symbol, price_type, weight, price, currency, unit,
		quote_time, trade_date, updated_at FROM prices ORDER BY price_type, symbol`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PriceRow
	for rows.Next() {
		var r PriceRow
		if err := rows.Scan(&r.Source, &r.Symbol, &r.PriceType, &r.Weight, &r.Price,
			&r.Currency, &r.Unit, &r.QuoteTime, &r.TradeDate, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// History 查询某 symbol 最近 days 天的历史（升序），供 /api/prices/history。
func (s *Store) History(symbol string, days int) ([]HistoryPoint, error) {
	rows, err := s.db.Query(`SELECT trade_date, ts, price FROM price_history
		WHERE symbol = ? AND trade_date >= date('now', ? || ' days')
		ORDER BY ts ASC`, symbol, fmt.Sprintf("-%d", days))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryPoint
	for rows.Next() {
		var p HistoryPoint
		if err := rows.Scan(&p.TradeDate, &p.Ts, &p.Price); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// HistoryPoint 历史点。
type HistoryPoint struct {
	TradeDate string  `json:"trade_date"`
	Ts        string  `json:"ts"`
	Price     float64 `json:"price"`
}

// PrevClose 昨日收盘（涨跌幅基准）：trade_date ≠ 最新 trade_date 的最近一条。
// 无基准返回 sql.ErrNoRows，由调用方决定输出 null。
func (s *Store) PrevClose(symbol string) (float64, error) {
	var curTradeDate string
	if err := s.db.QueryRow(`SELECT trade_date FROM prices WHERE symbol = ? LIMIT 1`, symbol).Scan(&curTradeDate); err != nil {
		return 0, err
	}
	var price float64
	err := s.db.QueryRow(`SELECT price FROM price_history
		WHERE symbol = ? AND trade_date < ?
		ORDER BY ts DESC LIMIT 1`, symbol, curTradeDate).Scan(&price)
	if err == sql.ErrNoRows {
		// 今日无昨日数据：再退一步取同 trade_date 内最早一条（首日兜底，返回 ErrNoRows 更符合方案——首日显示「--」）
		return 0, sql.ErrNoRows
	}
	return price, err
}

// SourceHealthRows 全部来源健康状态。
func (s *Store) SourceHealthRows() ([]SourceHealth, error) {
	rows, err := s.db.Query(`SELECT source, COALESCE(last_success_at,''), consecutive_fails FROM source_health`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceHealth
	for rows.Next() {
		var h SourceHealth
		if err := rows.Scan(&h.Source, &h.LastSuccessAt, &h.ConsecutiveFails); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SourceHealth 来源健康状态。
type SourceHealth struct {
	Source           string `json:"source"`
	LastSuccessAt    string `json:"last_success_at"`
	ConsecutiveFails int    `json:"consecutive_fails"`
}
