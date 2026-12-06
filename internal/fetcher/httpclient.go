package fetcher

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// DecorateOptions 底层 HTTP 客户端参数。
type DecorateOptions struct {
	Timeout   time.Duration     // 单次请求超时
	HostLimit float64           // per-host 令牌桶速率（次/秒）
	HostBurst int               // per-host 桶容量
	Headers   map[string]string // 每个请求都带的头（Referer/UA）
}

// DefaultDecorateOptions 常规上游参数（方案 §四：超时 5s，per-host 每 5s 一次）。
func DefaultDecorateOptions() DecorateOptions {
	return DecorateOptions{
		Timeout:   5 * time.Second,
		HostLimit: 1.0 / 5.0,
		HostBurst: 1,
	}
}

// HTTPClient 所有 fetcher 共用的底层 HTTP 客户端：per-host 限流 + 统一超时 + 统一头。
type HTTPClient struct {
	http *http.Client

	mu      sync.Mutex
	limiter map[string]*rate.Limiter
	limit   float64
	burst   int
	headers map[string]string
	rng     *rand.Rand
	jitter  bool // 日更源错峰抖动
}

func NewHTTPClient(opts DecorateOptions) *HTTPClient {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: opts.Timeout}).DialContext,
		TLSHandshakeTimeout:   opts.Timeout,
		ResponseHeaderTimeout: opts.Timeout,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       90 * time.Second,
	}
	return &HTTPClient{
		http:    &http.Client{Timeout: opts.Timeout, Transport: transport},
		limiter: make(map[string]*rate.Limiter),
		limit:   opts.HostLimit,
		burst:   opts.HostBurst,
		headers: mergeHeaders(opts.Headers, map[string]string{
			"User-Agent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		}),
		rng: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func mergeHeaders(base, extra map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// SetJitter 开启错峰抖动（日更源首次请求前随机延迟 0-5min）。
func (c *HTTPClient) SetJitter(on bool) { c.jitter = on }

// SetHeaders 覆盖/追加默认请求头（如 sina/sge 需要的 Referer）。
func (c *HTTPClient) SetHeaders(h map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.headers == nil {
		c.headers = make(map[string]string)
	}
	for k, v := range h {
		c.headers[k] = v
	}
}

func (c *HTTPClient) limiterFor(host string) *rate.Limiter {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.limiter[host]
	if !ok {
		l = rate.NewLimiter(rate.Limit(c.limit), c.burst)
		c.limiter[host] = l
	}
	return l
}

// Get 按序重试的 GET（退避 5s→30s→5min 封顶），返回响应体。
func (c *HTTPClient) Get(ctx context.Context, rawURL string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, rawURL, nil)
}

// PostForm 按序重试的 POST form。
func (c *HTTPClient) PostForm(ctx context.Context, rawURL string, form url.Values) ([]byte, error) {
	return c.do(ctx, http.MethodPost, rawURL, form)
}

var backoffs = []time.Duration{5 * time.Second, 30 * time.Second, 5 * time.Minute}

func (c *HTTPClient) do(ctx context.Context, method, rawURL string, form url.Values) ([]byte, error) {
	lim := c.limiterFor(hostOf(rawURL))

	var lastErr error
	for attempt := 0; attempt <= len(backoffs); attempt++ {
		if c.jitter && attempt == 0 {
			d := time.Duration(c.rng.Int63n(int64(5 * time.Minute)))
			select {
			case <-time.After(d):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if err := lim.Wait(ctx); err != nil {
			return nil, fmt.Errorf("限流等待: %w", err)
		}
		body, err := c.once(ctx, method, rawURL, form)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if attempt < len(backoffs) {
			select {
			case <-time.After(backoffs[attempt]):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return nil, fmt.Errorf("%s %s 连续 %d 次失败: %w", method, hostOf(rawURL), len(backoffs)+1, lastErr)
}

func (c *HTTPClient) once(ctx context.Context, method, rawURL string, form url.Values) ([]byte, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func hostOf(rawURL string) string {
	s := rawURL
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?"); i >= 0 {
		s = s[:i]
	}
	return s
}
