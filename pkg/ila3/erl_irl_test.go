package ila3

import (
	"testing"
	"time"

	"ila-engine/pkg/indicators"
)

func nyTime(y int, m time.Month, d, hh, mm int) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, nyLocation)
}

func mkCandle(t time.Time, o, h, l, c float64, closed bool) indicators.Candle {
	return indicators.Candle{
		Timestamp: t,
		Open:      o,
		High:      h,
		Low:       l,
		Close:     c,
		IsClosed:  closed,
	}
}

func TestERLValidFTMAndReplaced(t *testing.T) {
	t0 := nyTime(2026, time.December, 7, 0, 0)
	// Swing high di index 1 (high=110), wick tembus di index 3 (high=112, close=109) -> tetap VALID.
	// Close body di index 4 (close=111 > 110) -> FTM.
	cs := []indicators.Candle{
		mkCandle(t0, 100, 105, 99, 104, true),
		mkCandle(t0.Add(time.Hour), 104, 110, 103, 108, true),
		mkCandle(t0.Add(2*time.Hour), 108, 109, 102, 103, true),
		mkCandle(t0.Add(3*time.Hour), 103, 112, 102, 109, true),
	}
	swings := FindERL(cs)
	sh := LatestERL(swings, ERLSwingHigh)
	if sh == nil || sh.Status != StatusValid || sh.Level != 110 {
		t.Fatalf("wick saja tidak boleh menginvalidasi swing high, dapat %+v", sh)
	}

	cs = append(cs, mkCandle(t0.Add(4*time.Hour), 109, 113, 108, 111, true))
	swings = FindERL(cs)
	sh = LatestERL(swings, ERLSwingHigh)
	if sh == nil || sh.Status != StatusFTM || sh.InvalidIndex != 4 {
		t.Fatalf("close body > level wajib FTM di index 4, dapat %+v", sh)
	}

	// Swing high lama digantikan swing high baru sebelum close menembus -> REPLACED, bukan FTM.
	cs2 := []indicators.Candle{
		mkCandle(t0, 100, 105, 99, 104, true),
		mkCandle(t0.Add(time.Hour), 104, 110, 103, 108, true),     // SH #1 (110)
		mkCandle(t0.Add(2*time.Hour), 108, 107, 102, 103, true),
		mkCandle(t0.Add(3*time.Hour), 103, 109, 102, 106, true),   // SH #2 (109)
		mkCandle(t0.Add(4*time.Hour), 106, 108, 101, 102, true),
	}
	sw2 := FindERL(cs2)
	if len(sw2) < 2 {
		t.Fatalf("harus mendeteksi 2 swing high, dapat %d", len(sw2))
	}
	var highs []SwingERL
	for _, s := range sw2 {
		if s.Type == ERLSwingHigh {
			highs = append(highs, s)
		}
	}
	if len(highs) != 2 || highs[0].Status != StatusReplaced || highs[1].Status != StatusValid {
		t.Fatalf("SH lama wajib REPLACED dan SH baru VALID, dapat %+v", highs)
	}
}

func TestIRLValidIFVGAndReplaced(t *testing.T) {
	t0 := nyTime(2026, time.December, 7, 0, 0)
	// SIBI: c1.Low (100) > c3.High (95) -> zona [95..100].
	// Candle 3 wick masuk hingga 102, close 99 -> tetap VALID.
	// Candle 4 close 101 > 100 -> IFVG.
	cs := []indicators.Candle{
		mkCandle(t0, 105, 106, 100, 101, true),
		mkCandle(t0.Add(time.Hour), 101, 102, 94, 95, true),
		mkCandle(t0.Add(2*time.Hour), 95, 95, 90, 91, true),
		mkCandle(t0.Add(3*time.Hour), 91, 102, 91, 99, true),
	}
	fvgs := FindIRL(cs)
	sibi := LatestIRL(fvgs, FVGSIBI)
	if sibi == nil || sibi.Status != StatusValid || sibi.Top != 100 || sibi.Bottom != 95 {
		t.Fatalf("wick tembus zona SIBI tetap VALID, dapat %+v", sibi)
	}

	cs = append(cs, mkCandle(t0.Add(4*time.Hour), 99, 103, 98, 101, true))
	sibi = LatestIRL(FindIRL(cs), FVGSIBI)
	if sibi == nil || sibi.Status != StatusIFVG || sibi.InvalidIndex != 4 {
		t.Fatalf("close > top SIBI wajib IFVG di index 4, dapat %+v", sibi)
	}
}
