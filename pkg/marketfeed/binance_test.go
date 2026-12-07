package marketfeed

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestBinanceProvider adalah uji integrasi ke API publik Binance.
//
// Sejak Yahoo Finance dihapus, Binance hanya dipakai untuk instrumen kripto.
// Uji ini memakai pasangan kripto yang benar-benar dilayani jalur produksi.
// Bila lingkungan tidak dapat menjangkau internet, uji dilewati: kegagalan
// jaringan bukan bukti kode salah.
func TestBinanceProvider(t *testing.T) {
	provider := NewBinanceProvider()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	candles, err := provider.FetchCandles(ctx, "BTCUSDT", "15m", 100)
	if err != nil {
		t.Skipf("Binance tidak terjangkau dari lingkungan ini: %v", err)
	}

	if len(candles) < 50 {
		t.Fatalf("expected at least 50 candles, got %d", len(candles))
	}

	last := candles[len(candles)-1]
	if last.High < last.Low || last.High < last.Close || last.Low > last.Close {
		t.Fatalf("corrupted candle values: %+v", last)
	}

	t.Logf("Successfully fetched %d candles for BTCUSDT. Latest close: %f at %s (is_closed=%v)",
		len(candles), last.Close, last.Timestamp.Format(time.RFC3339), last.IsClosed)
}

func TestMultiFeedBinanceFuturesAndCryptoDetection(t *testing.T) {
	if !IsCryptoSymbol("PEPEUSDT") || !IsCryptoSymbol("BTCUSD") {
		t.Fatal("PEPEUSDT dan BTCUSD seharusnya dikenali sebagai crypto")
	}
	if IsCryptoSymbol("EURUSD") || IsCryptoSymbol("XAUUSD") || IsCryptoSymbol("USDT") {
		t.Fatal("EURUSD, XAUUSD, atau USDT saja tidak boleh dikenali sebagai crypto")
	}
	if !IsCryptoFeed("BINANCE_FUTURES") || !IsCryptoFeed("bybit") || IsCryptoFeed("FOREXCOM") {
		t.Fatal("IsCryptoFeed tidak sesuai")
	}

	var futuresHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		futuresHits++
		if r.URL.Query().Get("symbol") != "BTCUSDT" {
			t.Errorf("symbol=%q, ingin BTCUSDT", r.URL.Query().Get("symbol"))
		}
		nowMs := time.Now().Add(-2 * time.Hour).UnixMilli()
		rows := make([][]any, 0, 12)
		for i := 0; i < 12; i++ {
			openMs := nowMs + int64(i)*15*60*1000
			closeMs := openMs + 15*60*1000 - 1
			rows = append(rows, []any{float64(openMs), "95000.0", "95200.0", "94900.0", "95100.0", "100.0", float64(closeMs)})
		}
		_ = json.NewEncoder(w).Encode(rows)
	}))
	defer srv.Close()

	mf := NewMultiFeedProvider()
	mf.binanceFutures.baseURL = srv.URL
	mf.SetSymbolFeed("BTCUSD", "BINANCE_FUTURES")

	if got := mf.FeedFor("BTCUSD"); got != "BINANCE_FUTURES" {
		t.Fatalf("FeedFor=%q, ingin BINANCE_FUTURES", got)
	}
	candles, err := mf.FetchCandles(context.Background(), "BTCUSD", "M15", 10)
	if err != nil {
		t.Fatalf("FetchCandles BINANCE_FUTURES gagal: %v", err)
	}
	if futuresHits != 1 || len(candles) < 10 {
		t.Fatalf("futuresHits=%d len=%d, ingin hit 1x dengan >=10 candle", futuresHits, len(candles))
	}

	// Inline target "FEED:SYMBOL" & auto-default *USDT -> BINANCE_FUTURES
	sym, feed := SplitTarget("OANDA:NZDUSD")
	if sym != "NZDUSD" || feed != "OANDA" {
		t.Fatalf("SplitTarget(OANDA:NZDUSD) = (%q, %q)", sym, feed)
	}
	if got := mf.FeedFor("OANDA:NZDUSD"); got != "OANDA" {
		t.Fatalf("FeedFor(OANDA:NZDUSD) = %q, ingin OANDA", got)
	}
	if got := mf.FeedFor("ETHUSDT"); got != "BINANCE_FUTURES" {
		t.Fatalf("FeedFor(ETHUSDT) = %q, ingin BINANCE_FUTURES", got)
	}
	candles2, err := mf.FetchCandles(context.Background(), "BINANCE_FUTURES:BTCUSDT", "M15", 10)
	if err != nil || futuresHits != 2 || len(candles2) < 10 {
		t.Fatalf("FetchCandles inline BINANCE_FUTURES gagal: err=%v hits=%d len=%d", err, futuresHits, len(candles2))
	}
}
