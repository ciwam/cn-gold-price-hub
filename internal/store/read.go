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
// 降采样：365 天按 trade_date 取每日末值（日 K 视图）；7/30 天按 5 分钟时间桶
// 取桶内末值（分时快照混流时限制点数，避免 19 万行 10MB 响应拖垮前端）。
// cutoff 由调用方按 CST 计算传入——SQLite date('now') 是 UTC，CST 早晨差一天。
func (s *Store) History(symbol string, days int, cutoff string) ([]HistoryPoint, error) {
	var rows *sql.Rows
	var err error
	if days >= 365 {
		rows, err = s.db.Query(`SELECT trade_date, MAX(ts), price FROM (
				SELECT trade_date, ts, price, ROW_NUMBER() OVER (
					PARTITION BY trade_date ORDER BY ts DESC, source DESC) AS rn
				FROM price_history WHERE symbol = ? AND trade_date >= ?
			) WHERE rn = 1 GROUP BY trade_date ORDER BY trade_date ASC`, symbol, cutoff)
	} else {
		// 5 分钟桶（300s）：桶序号 = strftime('%s', ts)/300，取桶内 MAX(ts) 行
		rows, err = s.db.Query(`SELECT trade_date, ts, price FROM price_history
			WHERE symbol = ? AND trade_date >= ? AND ts = (
				SELECT MAX(ts) FROM price_history p2
				WHERE p2.symbol = price_history.symbol
				  AND (CAST(strftime('%s', p2.ts) AS INTEGER) / 300) =
				      (CAST(strftime('%s', price_history.ts) AS INTEGER) / 300))
			ORDER BY ts ASC`, symbol, cutoff)
	}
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
	// 基准日取该 symbol 全部行中最新 trade_date（MAX）：同一 symbol 多源多行
	// （如 sina 冻结行 + tencent 活跃行），LIMIT 1 无 ORDER BY 会读到任一物理行
	var curTradeDate string
	if err := s.db.QueryRow(`SELECT MAX(trade_date) FROM prices WHERE symbol = ?`, symbol).Scan(&curTradeDate); err != nil {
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

// HistoryInsert 日 K 插入（backfill 用）。
type HistoryInsert struct {
	Source    string
	Symbol    string
	PriceType string
	TradeDate string
	Ts        string
	Price     float64
}

// LatestHistoryDate 指定来源/品种的最新 trade_date（无数据返回空串）。
func (s *Store) LatestHistoryDate(source, symbol string) (string, error) {
	var d sql.NullString
	err := s.db.QueryRow(`SELECT MAX(trade_date) FROM price_history WHERE source = ? AND symbol = ?`,
		source, symbol).Scan(&d)
	if err != nil {
		return "", err
	}
	return d.String, nil
}

// InsertHistoryDaily 批量插入日 K（幂等：同主键忽略）。
func (s *Store) InsertHistoryDaily(points []HistoryInsert) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO price_history
		(source, symbol, price_type, trade_date, ts, price) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range points {
		if _, err := stmt.Exec(p.Source, p.Symbol, p.PriceType, p.TradeDate, p.Ts, p.Price); err != nil {
			return fmt.Errorf("insert %s %s: %w", p.Symbol, p.TradeDate, err)
		}
	}
	return tx.Commit()
}

// RecycleEstimateInput 回收估算所需输入。
type RecycleEstimateInput struct {
	Au9999Price float64 // SGE.AU9999 最新价
}

// RecycleEstimate 回收参考区间（方案 §2.4 钉死：SGE−[X,Y]，按档分区间）。
type RecycleEstimate struct {
	Kind  string  `json:"kind"`  // bank / brand
	Lo    float64 `json:"lo"`
	Hi    float64 `json:"hi"`
	Note  string  `json:"note"`
}

// CalcRecycleEstimate 基于主锚价计算回收区间。
func CalcRecycleEstimate(au9999 float64, bankRange, brandRange [2]float64) []RecycleEstimate {
	return []RecycleEstimate{
		{Kind: "bank", Lo: au9999 - bankRange[1], Hi: au9999 - bankRange[0],
			Note: "银行回购参考区间（估算），以银行实际报价为准"},
		{Kind: "brand", Lo: au9999 - brandRange[1], Hi: au9999 - brandRange[0],
			Note: "品牌现金回收参考区间（估算），以品牌门店实际报价为准"},
	}
}

// PriceBySymbol 单品种最新价。
func (s *Store) PriceBySymbol(symbol string) (PriceRow, error) {
	var r PriceRow
	err := s.db.QueryRow(`SELECT source, symbol, price_type, weight, price, currency, unit,
		quote_time, trade_date, updated_at FROM prices WHERE symbol = ? LIMIT 1`, symbol).
		Scan(&r.Source, &r.Symbol, &r.PriceType, &r.Weight, &r.Price,
			&r.Currency, &r.Unit, &r.QuoteTime, &r.TradeDate, &r.UpdatedAt)
	return r, err
}
