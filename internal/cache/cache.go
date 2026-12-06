package cache

import (
	"sync"
	"time"

	"github.com/ciwang/gold-price-hub/internal/fetcher"
)

// Entry 缓存条目：值 + 本机写入时刻。
type Entry struct {
	Point    fetcher.PricePoint
	WrittenAt time.Time
}

// Cache 进程内缓存（sync.Map + 锁），stale = 3×抓取周期（方案 §四 钉死）。
// 非过期删除：新值覆盖旧值；stale 是展示层判定而非删除。
type Cache struct {
	mu     sync.RWMutex
	data   map[string]Entry
	ttl    time.Duration
}

func New(ttl time.Duration) *Cache {
	return &Cache{data: make(map[string]Entry), ttl: ttl}
}

// Set 写入一批（一个来源的一次抓取结果）。
func (c *Cache) Set(points map[string]fetcher.PricePoint) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for sym, p := range points {
		c.data[sym] = Entry{Point: p, WrittenAt: now}
	}
}

// Get 单条（不存在返回 false）。
func (c *Cache) Get(symbol string) (Entry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.data[symbol]
	return e, ok
}

// Snapshot 全量快照（API /api/prices 用），并标注 stale。
func (c *Cache) Snapshot() map[string]Entry {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]Entry, len(c.data))
	for k, v := range c.data {
		out[k] = v
	}
	return out
}

// IsStale 条目是否超时（写后 3×周期，即构造时的 ttl）。
func (c *Cache) IsStale(e Entry) bool {
	return time.Since(e.WrittenAt) > c.ttl
}

// TTL 返回 stale 阈值。
func (c *Cache) TTL() time.Duration { return c.ttl }
