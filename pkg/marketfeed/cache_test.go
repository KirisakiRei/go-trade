package marketfeed

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ila-engine/pkg/indicators"
)

type stubFeedProvider struct {
	calls atomic.Int32
	delay time.Duration
}

func (s *stubFeedProvider) Name() string { return "stub" }

func (s *stubFeedProvider) FetchCandles(ctx context.Context, symbol, timeframe string, limit int) ([]indicators.Candle, error) {
	s.calls.Add(1)
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return []indicators.Candle{
		{Timestamp: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC), Open: 100, High: 105, Low: 99, Close: 104, IsClosed: true},
	}, nil
}

func TestCachedProviderSingleflightAndBarBoundaryExpiry(t *testing.T) {
	stub := &stubFeedProvider{delay: 25 * time.Millisecond}
	cached := NewCachedProvider(stub)

	// 12:00:50 UTC -> M1 tutup di 12:01:00 UTC (sisa 10 detik, lebih pendek dari maxTTL 20s).
	cur := time.Date(2026, 12, 10, 12, 0, 50, 0, time.UTC)
	cached.now = func() time.Time { return cur }

	// 6 pemanggil paralel untuk key yang sama harus digabung menjadi 1 fetch upstream.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := cached.FetchCandles(context.Background(), "FOREXCOM:XAUUSD", "M1", 100)
			if err != nil || len(got) != 1 {
				t.Errorf("fetch gagal: len=%d err=%v", len(got), err)
			}
		}()
	}
	wg.Wait()
	if stub.calls.Load() != 1 {
		t.Fatalf("singleflight gagal: calls=%d, ingin 1", stub.calls.Load())
	}

	// 5 detik kemudian (12:00:55, masih sebelum bar M1 tutup di 12:01:00) -> wajib cache hit.
	cur = time.Date(2026, 12, 10, 12, 0, 55, 0, time.UTC)
	if _, err := cached.FetchCandles(context.Background(), "FOREXCOM:XAUUSD", "M1", 100); err != nil {
		t.Fatalf("cache hit error: %v", err)
	}
	if stub.calls.Load() != 1 {
		t.Fatalf("sebelum batas tutup bar wajib cache hit: calls=%d, ingin 1", stub.calls.Load())
	}

	// Tepat setelah candle M1 tutup (12:01:01) -> cache wajib kedaluwarsa & fetch ulang (anti stale candle).
	cur = time.Date(2026, 12, 10, 12, 1, 1, 0, time.UTC)
	if _, err := cached.FetchCandles(context.Background(), "FOREXCOM:XAUUSD", "M1", 100); err != nil {
		t.Fatalf("refetch setelah bar close error: %v", err)
	}
	if stub.calls.Load() != 2 {
		t.Fatalf("setelah bar M1 tutup wajib fetch baru: calls=%d, ingin 2", stub.calls.Load())
	}
}
