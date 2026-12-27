package ila3

import (
	"testing"
	"time"

	"ila-engine/pkg/indicators"
)

func TestSSMTRnD1AValidatesImmediatelyOnBreakIncludingRunningCandle(t *testing.T) {
	// 90M cycle blok 18:00-00:00 NY (5m LTF):
	// Q1: 18:00-19:30, Q2: 19:30-21:00.
	klFormed := nyTime(2026, time.December, 7, 18, 0)
	touchFn := func(c indicators.Candle) bool { return c.High >= 100.0 }

	// Q1 punya swing high terkonfirmasi di 18:10 (level 101).
	// Q2 di 19:35 hanya menyamai 101 (==) -> belum menembus (wajib strictly >).
	ltfEqual := []indicators.Candle{
		mkCandle(nyTime(2026, time.December, 7, 18, 5), 98, 99, 97, 98.5, true),
		mkCandle(nyTime(2026, time.December, 7, 18, 10), 98.5, 101, 98, 100.2, true), // Q1 SH=101 + touch KL>=100
		mkCandle(nyTime(2026, time.December, 7, 18, 15), 100.2, 100.5, 98, 99, true),
		mkCandle(nyTime(2026, time.December, 7, 19, 30), 99, 100.8, 98.5, 100.5, true),
		mkCandle(nyTime(2026, time.December, 7, 19, 35), 100.5, 101.0, 100.0, 100.8, true), // == 101, bukan break
	}
	touchesEq := collectKLTouches(ltfEqual, lastClosedIndex(ltfEqual), Cycle90M, TFM5, klFormed, time.Time{}, touchFn)
	if m := detectSSMTMatches(ltfEqual, lastClosedIndex(ltfEqual), Cycle90M, TFM5, DirBearish, klFormed, time.Time{}, touchesEq); len(m) != 0 {
		t.Fatalf("Opsi 1A: menyamai level prevQ (==) tidak boleh jadi SSMT, dapat %+v", m)
	}

	// Candle Q2 di 19:35 masih berjalan (IsClosed=false) dan wick menembus strictly > 101 (high=103)
	// tanpa menunggu swing 3-candle di Q2 -> SSMT Q1-Q2 langsung sah di index 4!
	ltfRunning := append([]indicators.Candle(nil), ltfEqual[:4]...)
	ltfRunning = append(ltfRunning, mkCandle(nyTime(2026, time.December, 7, 19, 35), 100.5, 103.0, 100.0, 102.5, false))
	touchesRun := collectKLTouches(ltfRunning, lastClosedIndex(ltfRunning), Cycle90M, TFM5, klFormed, time.Time{}, touchFn)
	matchesRun := detectSSMTMatches(ltfRunning, lastClosedIndex(ltfRunning), Cycle90M, TFM5, DirBearish, klFormed, time.Time{}, touchesRun)
	if len(matchesRun) != 1 || matchesRun[0].ssmt.Pair != SSMTPairQ1Q2 || matchesRun[0].ssmt.ConfirmIndex != 4 {
		t.Fatalf("Opsi 1A: candle running yang menembus > 101 wajib langsung sah SSMT Q1-Q2 di index 4, dapat %+v", matchesRun)
	}

	// Setelah candle index 4 close (tetap tanpa candle kanan di Q2) -> SSMT Q1-Q2 tetap sah di index 4.
	ltfClosed := append([]indicators.Candle(nil), ltfEqual[:4]...)
	ltfClosed = append(ltfClosed, mkCandle(nyTime(2026, time.December, 7, 19, 35), 100.5, 103.0, 100.0, 102.5, true))
	touchesClosed := collectKLTouches(ltfClosed, lastClosedIndex(ltfClosed), Cycle90M, TFM5, klFormed, time.Time{}, touchFn)
	matchesClosed := detectSSMTMatches(ltfClosed, lastClosedIndex(ltfClosed), Cycle90M, TFM5, DirBearish, klFormed, time.Time{}, touchesClosed)
	if len(matchesClosed) != 1 || matchesClosed[0].ssmt.Pair != SSMTPairQ1Q2 || matchesClosed[0].ssmt.ConfirmIndex != 4 {
		t.Fatalf("Opsi 1A: 1 candle closed yang menembus > 101 wajib sah SSMT Q1-Q2 di index 4, dapat %+v", matchesClosed)
	}
}

func TestSSMTTable43RejectsNonAdjacentQuarterAndCrossCycle(t *testing.T) {
	// Masuk HTF KL hanya di Q1, lalu SSMT terjadi di Q3-Q4 -> ditolak tabel §4.3 (Q1 hanya boleh Q1-Q2).
	klFormed := nyTime(2026, time.December, 7, 18, 0)
	touchFn := func(c indicators.Candle) bool { return c.High >= 105.0 }

	ltf := []indicators.Candle{
		// Q1: touch KL di 18:10 (high 106)
		mkCandle(nyTime(2026, time.December, 7, 18, 5), 100, 102, 99, 101, true),
		mkCandle(nyTime(2026, time.December, 7, 18, 10), 101, 106, 100, 102, true),
		mkCandle(nyTime(2026, time.December, 7, 18, 15), 102, 103, 99, 100, true),
		// Q3 (21:00-22:30): SH di 101 (tidak menyentuh KL 105)
		mkCandle(nyTime(2026, time.December, 7, 21, 5), 99, 100, 98, 99.5, true),
		mkCandle(nyTime(2026, time.December, 7, 21, 10), 99.5, 101, 99, 100, true),
		mkCandle(nyTime(2026, time.December, 7, 21, 15), 100, 100.2, 98, 99, true),
		// Q4 (22:30-00:00): SH di 102 menembus Q3 (101), tapi tidak menyentuh KL 105
		mkCandle(nyTime(2026, time.December, 7, 22, 35), 99, 100.5, 98.5, 100, true),
		mkCandle(nyTime(2026, time.December, 7, 22, 40), 100, 102, 99.5, 100.5, true),
		mkCandle(nyTime(2026, time.December, 7, 22, 45), 100.5, 101, 98, 99, true),
		// Cycle berikutnya Q1 (00:00-01:30): SH di 107 menembus Q4 sebelumnya -> lintas cycle, bukan SSMT!
		mkCandle(nyTime(2026, time.December, 8, 0, 5), 99, 104, 98.5, 103, true),
		mkCandle(nyTime(2026, time.December, 8, 0, 10), 103, 107, 102, 104, true),
		mkCandle(nyTime(2026, time.December, 8, 0, 15), 104, 105, 101, 102, true),
	}

	touches := collectKLTouches(ltf, len(ltf)-1, Cycle90M, TFM5, klFormed, time.Time{}, touchFn)
	matches := detectSSMTMatches(ltf, len(ltf)-1, Cycle90M, TFM5, DirBearish, klFormed, time.Time{}, touches)
	if len(matches) != 0 {
		t.Fatalf("Q1->Q3-Q4 dan Q4->Q1 lintas cycle wajib ditolak, dapat %+v", matches)
	}
}

func TestSSMTFreeOrderAndMultiSSMTPicksLatest(t *testing.T) {
	// Contoh §4.3 & §5.1:
	// - Q1 (18:00-19:30): SH=100, tidak touch KL (KL=104).
	// - Q2 (19:30-21:00): SH=102 (menembus Q1) SEBELUM touch KL; lalu di 20:00 candle touch KL=104 (urutan bebas!).
	// - Q3 (21:00-22:30): SH=106 menembus Q2 & touch KL -> SSMT kedua (Q2-Q3).
	klFormed := nyTime(2026, time.December, 7, 18, 0)
	touchFn := func(c indicators.Candle) bool { return c.High >= 104.0 }

	ltf := []indicators.Candle{
		// Q1 SH=100
		mkCandle(nyTime(2026, time.December, 7, 18, 5), 98, 99, 97, 98.5, true),
		mkCandle(nyTime(2026, time.December, 7, 18, 10), 98.5, 100, 98, 99, true),
		mkCandle(nyTime(2026, time.December, 7, 18, 15), 99, 99.5, 97, 98, true),
		// Q2 SH=102 (SSMT Q1-Q2 terbentuk dulu sebelum touch KL)
		mkCandle(nyTime(2026, time.December, 7, 19, 35), 98, 101, 97.5, 100.5, true),
		mkCandle(nyTime(2026, time.December, 7, 19, 40), 100.5, 102, 100, 101, true),
		mkCandle(nyTime(2026, time.December, 7, 19, 45), 101, 101.5, 99, 100, true), // ConfirmIndex=5
		// Q2 touch KL=104 di index 6 (readyIdx=6 > ConfirmIndex=5)
		mkCandle(nyTime(2026, time.December, 7, 20, 0), 100, 104.5, 99.5, 101, true),
		// Q3 SH=106 (SSMT Q2-Q3 menembus Q2 max=104.5? Pastikan candle 6 bukan SH atau SH Q2 = 104.5)
		mkCandle(nyTime(2026, time.December, 7, 20, 5), 101, 102, 99, 100, true),
		mkCandle(nyTime(2026, time.December, 7, 21, 5), 100, 103, 99.5, 102, true),
		mkCandle(nyTime(2026, time.December, 7, 21, 10), 102, 106, 101, 104, true),
		mkCandle(nyTime(2026, time.December, 7, 21, 15), 104, 105, 101, 102, true),
	}

	touches := collectKLTouches(ltf, len(ltf)-1, Cycle90M, TFM5, klFormed, time.Time{}, touchFn)
	matches := detectSSMTMatches(ltf, len(ltf)-1, Cycle90M, TFM5, DirBearish, klFormed, time.Time{}, touches)
	if len(matches) < 2 {
		t.Fatalf("harus mendeteksi SSMT Q1-Q2 (urutan bebas) dan Q2-Q3, dapat %d: %+v", len(matches), matches)
	}
	if matches[0].ssmt.Pair != SSMTPairQ1Q2 || matches[0].readyIdx != 6 {
		t.Fatalf("SSMT pertama wajib Q1-Q2 dengan readyIdx=6 (saat touch KL), dapat %+v", matches[0])
	}
	last := matches[len(matches)-1]
	if last.ssmt.Pair != SSMTPairQ2Q3 {
		t.Fatalf("SSMT terakhir wajib Q2-Q3, dapat %+v", last)
	}
}
