package fetcher

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"
)

// ChainFetcher 按品种分链的降级 fetcher（方案 §四 钉死）：
//   - 主源连续 N=3 次失败 → 切到备源
//   - 主源恢复探测：每 probeEvery 探一次，连续 probeSuccess 次成功 → 切回主源
//   - 每链独立状态，互不影响
type ChainFetcher struct {
	name  string
	chain []Fetcher // chain[0] 为主源，其后为备源，按序降级

	// 触发与恢复参数
	FailLimit    int           // 连续失败 N 次 → 切下一源（默认 3）
	ProbeEvery   time.Duration // 主源恢复探测间隔（默认 5min）
	ProbeSuccess int           // 连续成功次数 → 切回主源（默认 2）

	mu           sync.Mutex
	active       int      // 当前生效的链下标
	consecFails  int      // 当前源连续失败次数
	probeStreak  int      // 主源探测连续成功计数
	lastProbe    time.Time
	lastSwitchAt time.Time
}

func NewChainFetcher(name string, chain ...Fetcher) *ChainFetcher {
	return &ChainFetcher{
		name: name, chain: chain,
		FailLimit: 3, ProbeEvery: 5 * time.Minute, ProbeSuccess: 2,
		lastSwitchAt: time.Now(),
	}
}

func (c *ChainFetcher) Name() string { return c.name }

// Symbols 汇总链内全部 fetcher 支持的 symbol 并集（fetchtest 展示用）。
func (c *ChainFetcher) Symbols() []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range c.chain {
		for _, s := range f.Symbols() {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	return out
}

// Fetch 先请求当前生效源；连续失败达阈值切到下一源；处于探测期时
// 每隔 ProbeEvery 用主源试探一次（成功连续达 ProbeSuccess 切回）。
func (c *ChainFetcher) Fetch(ctx context.Context, symbols []string) (map[string]PricePoint, error) {
	c.mu.Lock()
	active := c.active
	probe := false
	if c.active > 0 && c.shouldProbeLocked() {
		probe = true
	}
	c.mu.Unlock()

	if probe {
		pts, err := c.chain[0].Fetch(ctx, symbols)
		c.mu.Lock()
		if err == nil && len(pts) > 0 {
			c.probeStreak++
			if c.probeStreak >= c.ProbeSuccess {
				log.Printf("[chain:%s] 主源恢复（连续 %d 次探测成功），切回主源", c.name, c.probeStreak)
				c.switchToLocked(0)
			}
		} else {
			c.probeStreak = 0
			// 探测失败也要回写 lastProbe，使闸门按 ProbeEvery 重新闭合；
			// 否则 time.Since(lastProbe) 永远超限，此后每轮 Fetch 都打主源
			c.lastProbe = time.Now()
		}
		c.mu.Unlock()
		if err == nil && len(pts) > 0 {
			return pts, nil
		}
		// 探测失败不作为本轮结果，继续用当前生效源
	}

	pts, err := c.chain[active].Fetch(ctx, symbols)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil && len(pts) > 0 {
		c.consecFails = 0
		return pts, nil
	}
	c.consecFails++
	if c.consecFails >= c.FailLimit && c.active < len(c.chain)-1 {
		next := c.active + 1
		log.Printf("[chain:%s] %s 连续失败 %d 次，降级到 %s",
			c.name, c.chain[c.active].Name(), c.consecFails, c.chain[next].Name())
		c.switchToLocked(next)
		return c.chain[next].Fetch(ctx, symbols)
	}
	if err != nil {
		return nil, err
	}
	return pts, fmt.Errorf("[chain:%s] %s 产出 0 条", c.name, c.chain[active].Name())
}

// shouldProbeLocked 是否该做主源探测（调用方持锁）。
// 探测间隔未到则不探测（避免每次 Fetch 都打主源）。
func (c *ChainFetcher) shouldProbeLocked() bool {
	if c.active == 0 {
		return false
	}
	return time.Since(c.lastProbe) >= c.ProbeEvery
}

func (c *ChainFetcher) switchToLocked(idx int) {
	if idx != c.active {
		c.lastSwitchAt = time.Now()
	}
	c.active = idx
	c.consecFails = 0
	c.probeStreak = 0
	c.lastProbe = time.Now()
}

// ActiveName 当前生效源名（/api/health 展示用）。
func (c *ChainFetcher) ActiveName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.chain[c.active].Name()
}
