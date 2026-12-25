package ila3

import (
	"testing"
	"time"

	"ila-engine/pkg/indicators"
)

func TestCISDModel1BearishAndBullishMirror(t *testing.T) {
	t0 := nyTime(2026, time.December, 7, 20, 0)
	// Bearish Model 1:
	// Swing High LTF di index 1 (level=105).
	// Rangkaian bullish dimulai di index 3 (open=101), index 4 (high=106 menyapu wick SH 105, close=104 < 105 -> SH tetap VALID).
	// Index 5 bearish close=100 < open(101) -> -CISD Model 1 (sekaligus 1-bar reversal!).
	ltf := []indicators.Candle{
		mkCandle(t0, 100, 103, 99, 102, true),
		mkCandle(t0.Add(5*time.Minute), 102, 105, 101, 103, true),  // SH=105
		mkCandle(t0.Add(10*time.Minute), 103, 104, 100, 101, true), // bearish
		mkCandle(t0.Add(15*time.Minute), 101, 104, 100.5, 103.5, true),
		mkCandle(t0.Add(20*time.Minute), 103.5, 106, 103, 104, true), // peak=106 (wick > 105, close < 105)
		mkCandle(t0.Add(25*time.Minute), 104, 104.5, 99.5, 100, true),
	}

	c := DetectCISDAfter(ltf, TFM5, DirBearish, 5, time.Time{})
	if c == nil || !c.Detected || c.Model != CISDModel1 {
		t.Fatalf("wajib -CISD Model 1 (termasuk 1-bar reversal), dapat %+v", c)
	}
	if c.Level != 101 || c.ExtremeSL != 106 || c.EntryPrice != 100 {
		t.Fatalf("level/SL/entry salah: level=%v sl=%v entry=%v", c.Level, c.ExtremeSL, c.EntryPrice)
	}

	// Wick saja menembus level (close=101.2 >= 101) -> belum terkonfirmasi.
	ltfWick := append([]indicators.Candle(nil), ltf...)
	ltfWick[5] = mkCandle(t0.Add(25*time.Minute), 104, 104.5, 99.0, 101.2, true)
	cw := DetectCISDAfter(ltfWick, TFM5, DirBearish, 5, time.Time{})
	if cw != nil && cw.Detected {
		t.Fatalf("wick saja dilarang mengonfirmasi CISD, dapat %+v", cw)
	}

	// Bullish (+CISD) mirror: balik semua harga (200 - p).
	bull := make([]indicators.Candle, len(ltf))
	for i, x := range ltf {
		bull[i] = mkCandle(x.Timestamp, 200-x.Open, 200-x.Low, 200-x.High, 200-x.Close, true)
	}
	cb := DetectCISDAfter(bull, TFM5, DirBullish, 5, time.Time{})
	if cb == nil || !cb.Detected || cb.Model != CISDModel1 || cb.Level != 99 || cb.ExtremeSL != 94 || cb.EntryPrice != 100 {
		t.Fatalf("wajib +CISD Model 1 mirror, dapat %+v", cb)
	}
}

func TestCISDModel2AndModel3UseOpenOfFirstCandle(t *testing.T) {
	t0 := nyTime(2026, time.December, 7, 20, 0)

	// Model 2: SH (105) jadi FTM (close=107 > 105), ada BISI di rangkaian bullish (c3.Low=104 > c1.High=102)
	// lalu candle bearish close di bawah bottom BISI (102) dan di bawah open candle pertama rangkaian (100.5).
	ltfM2 := []indicators.Candle{
		mkCandle(t0, 100, 103, 99, 102, true),
		mkCandle(t0.Add(5*time.Minute), 102, 105, 101, 103, true),       // SH=105
		mkCandle(t0.Add(10*time.Minute), 103, 104, 100, 100.5, true),    // bearish
		mkCandle(t0.Add(15*time.Minute), 100.5, 102, 100, 101.8, true),  // c1 BISI (high=102), open run=100.5
		mkCandle(t0.Add(20*time.Minute), 101.8, 106, 101.5, 105.5, true), // c2 BISI + close > 105 (FTM!)
		mkCandle(t0.Add(25*time.Minute), 105.5, 108, 104, 107, true),    // c3 BISI (low=104 > 102), peak=108
		mkCandle(t0.Add(30*time.Minute), 107, 107.2, 99.5, 100.0, true), // close=100 < BISI bottom(102) [iFVG!] dan < open(100.5)
	}
	c2 := DetectCISDAfter(ltfM2, TFM5, DirBearish, 3, time.Time{})
	if c2 == nil || !c2.Detected || c2.Model != CISDModel2 || c2.Level != 100.5 {
		t.Fatalf("wajib -CISD Model 2 dengan level=open(100.5), dapat %+v", c2)
	}

	// Model 3: SH FTM, tanpa BISI (tidak ada gap), lalu SWL terbaru FTM DAN close < open candle pertama (101),
	// walaupun close masih di atas low candle pertama (99.5) — sesuai cisd.md New ILA 3.0!
	ltfM3 := []indicators.Candle{
		mkCandle(t0, 102, 103, 101, 102, true),
		mkCandle(t0.Add(5*time.Minute), 102, 105, 101.5, 103, true),     // SH=105
		mkCandle(t0.Add(10*time.Minute), 103, 103.5, 100.8, 101.2, true), // SWL=100.8 (kiri low=101.5, kanan low=101)
		mkCandle(t0.Add(15*time.Minute), 101.2, 104, 101.0, 103.5, true), // bearish->bullish? ganti c2 jadi bearish
		mkCandle(t0.Add(20*time.Minute), 103.5, 107, 103, 106, true),    // SH FTM (close=106 > 105), tidak ada BISI karena low=103 <= high[2]=103.5
		mkCandle(t0.Add(25*time.Minute), 106, 106.2, 100.2, 100.4, true), // close=100.4 < open(101.2) DAN < SWL(100.8) [SWL FTM]
	}
	// Pastikan index 3 low=99.5 tidak membuat SWL baru; buat index 3 open=101.5, low=100.9 (masih > 100.8) dan close > open (bullish)
	ltfM3[3] = mkCandle(t0.Add(15*time.Minute), 101.5, 104.0, 100.9, 103.8, true)
	// Candle 5 close=100.5: < open(101.5) & < SWL(100.8) & < low(100.9)? Buat low index 3 = 100.0 agar benar-benar uji open vs low!
	// Agar SWL tetap di index 2, buat SWL di index 1-2-3 sebelum run:
	ltfM3 = []indicators.Candle{
		mkCandle(t0, 104, 105, 102, 103, true),
		mkCandle(t0.Add(5*time.Minute), 103, 106, 102.5, 104, true),      // SH=106
		mkCandle(t0.Add(10*time.Minute), 104, 104.5, 101.0, 102, true),   // SWL=101.0
		mkCandle(t0.Add(15*time.Minute), 102, 103, 101.2, 101.5, true),   // kanan SWL (bearish, low=101.2 > 101.0)
		mkCandle(t0.Add(20*time.Minute), 101.5, 105, 99.0, 104.5, true),  // runStart: open=101.5, low=99.0!
		mkCandle(t0.Add(25*time.Minute), 104.5, 107.5, 103.5, 106.5, true), // FTM SH (close 106.5 > 106), tidak ada BISI (low 103.5 <= high[3]=103? naikkan high[3]=104)
		mkCandle(t0.Add(30*time.Minute), 106.5, 106.8, 100.0, 100.5, true), // close=100.5 < open(101.5) & < SWL(101.0), MASIH > low(99.0)!
	}
	ltfM3[3].High = 104.0 // hilangkan BISI antara index 3 dan 5
	// Karena index 4 punya low 99.0, index 4 menjadi SWL baru di index 5 (99.0) — pakai SWL 101.0 yang lebih rendah dari low index 4?
	// Atau: SWL=101.0 di index 2, index 4 open=102.0, low=101.2 (di atas 101.0), close break = 100.5 (< SWL 101.0 dan < open 102.0).
	// Untuk menguji open dipakai pada Model 3 (bukan low), pastikan bila close=100.5 (< open 102 & < SWL 101) terkonfirmasi,
	// sedangkan bila SWL belum FTM (close=101.3 < open 102 tapi > SWL 101) belum terkonfirmasi.
	ltfM3[4] = mkCandle(t0.Add(20*time.Minute), 102.0, 105.0, 101.2, 104.5, true)
	ltfM3[5] = mkCandle(t0.Add(25*time.Minute), 104.5, 107.5, 103.5, 106.5, true)
	ltfM3[6] = mkCandle(t0.Add(30*time.Minute), 106.5, 106.8, 101.1, 101.3, true) // < open(102) tapi > SWL(101.0)

	c3Pending := DetectCISDAfter(ltfM3, TFM5, DirBearish, 4, time.Time{})
	if c3Pending != nil && c3Pending.Detected {
		t.Fatalf("Model 3 tanpa SWL FTM wajib belum terkonfirmasi, dapat %+v", c3Pending)
	}

	ltfM3 = append(ltfM3, mkCandle(t0.Add(35*time.Minute), 101.3, 101.5, 100.0, 100.5, true)) // SWL FTM + close < open(102)
	c3 := DetectCISDAfter(ltfM3, TFM5, DirBearish, 4, time.Time{})
	if c3 == nil || !c3.Detected || c3.Model != CISDModel3 || c3.Level != 102.0 {
		t.Fatalf("wajib -CISD Model 3 dengan level=open(102.0), dapat %+v", c3)
	}

	// CISD yang terkonfirmasi SEBELUM readyIdx (readyIdx=8 > confirm=7) wajib ditolak.
	if cBefore := DetectCISDAfter(ltfM3, TFM5, DirBearish, 8, time.Time{}); cBefore != nil && cBefore.Detected {
		t.Fatalf("CISD sebelum readyIdx dilarang dipakai, dapat %+v", cBefore)
	}
}
