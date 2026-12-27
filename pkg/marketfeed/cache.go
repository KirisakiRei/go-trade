package marketfeed

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"ila-engine/pkg/indicators"
)

const defaultMaxCacheEntries = 512

type cachedCandleEntry struct {
	candles   []indicators.Candle
	expiresAt time.Time
}

type inflightFetch struct {
	done    chan struct{}
	candles []indicators.Candle
	err     error
}

// CachedProvider membungkus Provider dengan cache singkat boundary-aware serta
// deduplikasi permintaan serentak (singleflight).
//
// Setiap entri kedaluwarsa paling lambat tepat saat penutupan candle timeframe
// bersangkutan, sehingga pergantian bar tidak pernah mengembalikan data lama.
type CachedProvider struct {
	inner      Provider
	now        func() time.Time
	maxEntries int

	mu       sync.Mutex
	entries  map[string]cachedCandleEntry
	inflight map[string]*inflightFetch
}

// NewCachedProvider membuat pembungkus cache + singleflight di atas Provider.
func NewCachedProvider(inner Provider) *CachedProvider {
	return &CachedProvider{
		inner:      inner,
		now:        func() time.Time { return time.Now().UTC() },
		maxEntries: defaultMaxCacheEntries,
		entries:    make(map[string]cachedCandleEntry, 64),
		inflight:   make(map[string]*inflightFetch, 16),
	}
}

func (c *CachedProvider) Name() string {
	return c.inner.Name()
}

func (c *CachedProvider) FetchCandles(ctx context.Context, symbol string, timeframe string, limit int) ([]indicators.Candle, error) {
	key := c.cacheKey(symbol, timeframe, limit)
	now := c.now()

	c.mu.Lock()
	if e, ok := c.entries[key]; ok && now.Before(e.expiresAt) {
		out := cloneCandles(e.candles)
		c.mu.Unlock()
		return out, nil
	}
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			return cloneCandles(call.candles), nil
		}
	}

	call := &inflightFetch{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	candles, err := c.inner.FetchCandles(ctx, symbol, timeframe, limit)

	c.mu.Lock()
	call.candles = candles
	call.err = err
	delete(c.inflight, key)
	if err == nil && len(candles) > 0 {
		fetchedAt := c.now()
		if exp := cacheExpiry(fetchedAt, timeframe); exp.After(fetchedAt) {
			if len(c.entries) >= c.maxEntries {
				c.evictLocked(fetchedAt)
			}
			c.entries[key] = cachedCandleEntry{
				candles:   cloneCandles(candles),
				expiresAt: exp,
			}
		}
	}
	close(call.done)
	c.mu.Unlock()

	if err != nil {
		return nil, err
	}
	return cloneCandles(candles), nil
}

func (c *CachedProvider) cacheKey(symbol, timeframe string, limit int) string {
	feed := ""
	if fr, ok := c.inner.(interface{ FeedFor(string) string }); ok {
		feed = fr.FeedFor(symbol)
	}
	sym, inline := SplitTarget(symbol)
	if inline != "" {
		feed = inline
	}
	return fmt.Sprintf("%s|%s|%s|%d",
		strings.ToUpper(strings.TrimSpace(feed)),
		sym,
		strings.ToUpper(strings.TrimSpace(timeframe)),
		limit,
	)
}

func (c *CachedProvider) evictLocked(now time.Time) {
	for k, v := range c.entries {
		if !now.Before(v.expiresAt) {
			delete(c.entries, k)
		}
	}
	// Jika masih penuh (semua segar), kosongkan agar memori tetap ketat di VPS kecil.
	if len(c.entries) >= c.maxEntries {
		clear(c.entries)
	}
}

func cacheExpiry(now time.Time, timeframe string) time.Time {
	tf := strings.ToUpper(strings.TrimSpace(timeframe))
	var maxTTL time.Duration
	switch tf {
	case "1M", "M1", "1":
		maxTTL = 20 * time.Second
	case "3M", "M3", "3", "5M", "M5", "5":
		maxTTL = 35 * time.Second
	default:
		maxTTL = 45 * time.Second
	}

	exp := now.Add(maxTTL)
	if isMonthlyTF(tf) || isQuarterlyTF(tf) {
		return exp
	}

	dur := ParseTimeframeDuration(tf)
	if dur > 0 && dur <= 24*time.Hour {
		nextClose := now.UTC().Truncate(dur).Add(dur)
		if nextClose.Before(exp) {
			exp = nextClose
		}
	}
	return exp
}

func cloneCandles(src []indicators.Candle) []indicators.Candle {
	if len(src) == 0 {
		return nil
	}
	dst := make([]indicators.Candle, len(src))
	copy(dst, src)
	return dst
}
