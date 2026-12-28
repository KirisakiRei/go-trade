package ila3

import (
	"math"
	"testing"
	"time"

	"ila-engine/pkg/indicators"
)

// TestEvaluatorEndToEndWeeklySellAndCrossCycleCISD menguji skenario lengkap:
// Weekly cycle (D -> H1), HTF SIBI Daily valid [110..113], masuk KL & SSMT Q2-Q3 (Selasa->Rabu),
// dan -CISD baru terkonfirmasi di hari Jumat (di luar Weekly cycle — RnD 3A), RR 1:2.
func TestEvaluatorEndToEndWeeklySellAndCrossCycleCISD(t *testing.T) {
	// HTF Daily membentuk SIBI [110..113]: c0.Low=113 > c2.High=110 (terbentuk 6 Des 18:00 NY).
	htf := []indicators.Candle{
		mkCandle(nyTime(2026, time.December, 3, 18, 0), 116, 117, 113, 114, true), // c1 SIBI (low=113)
		mkCandle(nyTime(2026, time.December, 4, 18, 0), 114, 114.5, 108, 109, true),
		mkCandle(nyTime(2026, time.December, 5, 18, 0), 109, 110, 105, 106, true), // c3 SIBI (high=110) -> zona [110..113]
		mkCandle(nyTime(2026, time.December, 6, 18, 0), 106, 108, 105, 107, true),
		mkCandle(nyTime(2026, time.December, 7, 18, 0), 107, 109.2, 106, 108.5, true),
		mkCandle(nyTime(2026, time.December, 8, 18, 0), 108.5, 111.5, 107, 109, true), // masuk zona SIBI, close < 113 (VALID)
		mkCandle(nyTime(2026, time.December, 9, 18, 0), 109, 109.5, 106.5, 107, true),
	}

	// LTF H1:
	// - Q2 (Selasa: Sen 7 Des 18:00 - Sel 8 Des 18:00): SH = 109.0
	// - Q3 (Rabu:   Sel 8 Des 18:00 - Rab 9 Des 18:00): SH = 111.5 (masuk SIBI >= 110 & tembus Q2=109.0) -> Weekly Cycle SSMT Q2-Q3
	// - Jumat 11 Des (di luar Weekly cycle): rangkaian bullish menyapu LTF SH 109.5, lalu -CISD Model 1!
	ltf := []indicators.Candle{
		// Q2 Selasa SH = 109.0
		mkCandle(nyTime(2026, time.December, 8, 1, 0), 105, 107, 104, 106.5, true),
		mkCandle(nyTime(2026, time.December, 8, 2, 0), 106.5, 109.0, 106, 108, true),
		mkCandle(nyTime(2026, time.December, 8, 3, 0), 108, 108.2, 105, 106, true),
		// Q3 Rabu SH = 111.5 (masuk SIBI >= 110 & tembus Q2 SH 109.0)
		mkCandle(nyTime(2026, time.December, 9, 1, 0), 106, 109.5, 105.5, 109, true),
		mkCandle(nyTime(2026, time.December, 9, 2, 0), 109, 111.5, 108.5, 109.8, true), // Mid Q3 + touch SIBI
		mkCandle(nyTime(2026, time.December, 9, 3, 0), 109.8, 110.2, 107, 108, true),   // Right Q3 -> SSMT Q2-Q3 sah!
		// Kamis: candle jeda rendah lalu bentuk LTF SH = 109.5
		mkCandle(nyTime(2026, time.December, 10, 1, 0), 108, 108.5, 107.0, 107.8, true),
		mkCandle(nyTime(2026, time.December, 10, 2, 0), 107.8, 109.5, 107.5, 108.5, true), // LTF SH = 109.5
		mkCandle(nyTime(2026, time.December, 10, 3, 0), 108.5, 108.8, 106, 107, true),     // bearish
		// Jumat 11 Des (di luar Weekly cycle): rangkaian naik sapu wick LTF SH 109.5 lalu -CISD
		mkCandle(nyTime(2026, time.December, 11, 2, 0), 107, 109.8, 106.8, 109.0, true), // open=107, peak=109.8 >= 109.5, close < 109.5
		mkCandle(nyTime(2026, time.December, 11, 3, 0), 109.0, 109.2, 105.5, 106.0, true),
	}

	ev := NewEvaluator()

	// Sebelum candle Jumat close (index 0..8): status wajib WAIT_LTF_CISD dengan SSMT Q2-Q3.
	waitSetup := ev.EvaluateILA3(htf, ltf[:9], "D1", "H1", "XAUUSD")
	if waitSetup.Status != StatusWaitLTFCISD {
		t.Fatalf("sebelum CISD wajib WAIT_LTF_CISD, dapat %s (%s)", waitSetup.Status, waitSetup.Summary)
	}
	if waitSetup.SSMT == nil || waitSetup.SSMT.Pair != SSMTPairQ2Q3 {
		t.Fatalf("wajib mendeteksi SSMT Q2-Q3, dapat %+v", waitSetup.SSMT)
	}

	// Setelah candle Jumat close: -CISD terkonfirmasi lintas cycle -> READY_TO_ENTRY, RR 1:2!
	readySetup := ev.EvaluateILA3(htf, ltf, "D1", "H1", "XAUUSD")
	if readySetup.Status != StatusReady || readySetup.Bias != DirBearish {
		t.Fatalf("CISD hari Jumat wajib READY_TO_ENTRY BEARISH, dapat %s %s (%s)", readySetup.Status, readySetup.Bias, readySetup.Summary)
	}
	wantRisk := math.Abs(106.0 - 109.8)
	wantTP := 106.0 - 2*wantRisk
	if math.Abs(readySetup.EntryPrice-106.0) > 1e-9 || math.Abs(readySetup.StopLoss-109.8) > 1e-9 || math.Abs(readySetup.TakeProfit-wantTP) > 1e-9 || readySetup.RiskReward != 2.0 {
		t.Fatalf("perhitungan posisi salah: entry=%v sl=%v tp=%v (want %v) rr=%v",
			readySetup.EntryPrice, readySetup.StopLoss, readySetup.TakeProfit, wantTP, readySetup.RiskReward)
	}

	// RnD 2A (iFVG): jika HTF Daily close body > 113 (iFVG) sebelum CISD terkonfirmasi, pencarian CISD langsung BATAL!
	htfIFVG := append([]indicators.Candle(nil), htf...)
	htfIFVG[6] = mkCandle(nyTime(2026, time.December, 9, 18, 0), 109, 114.5, 108.5, 114.0, true) // close 114 > 113 -> iFVG!
	batalSetup := ev.EvaluateILA3(htfIFVG, ltf[:8], "D1", "H1", "XAUUSD")
	if batalSetup.Status != StatusInvalid {
		t.Fatalf("RnD 2A: HTF SIBI iFVG sebelum CISD wajib INVALIDATED, dapat %s (%s)", batalSetup.Status, batalSetup.Summary)
	}
	if batalAfter := ev.EvaluateILA3(htfIFVG, ltf, "D1", "H1", "XAUUSD"); batalAfter.Status == StatusReady {
		t.Fatalf("RnD 2A: setelah HTF SIBI iFVG dilarang READY_TO_ENTRY, dapat %+v", batalAfter)
	}
}

// TestEvaluatorRnD2AReplacedHTFKeyLevelCancelsPendingCISD memastikan bila HTF swing high lama
// digantikan oleh HTF swing high baru sebelum CISD terkonfirmasi, pencarian CISD lama langsung gugur.
func TestEvaluatorRnD2AReplacedHTFKeyLevelCancelsPendingCISD(t *testing.T) {
	// HTF Daily: SH #1 = 110 di index 1, lalu di index 5 (Rabu) high = 111.5, index 6 (Kamis) high = 109.5.
	// Sebelum Kamis close (htf[:6]), SH #1 (110) masih VALID -> SSMT Q2-Q3 aktif -> WAIT_LTF_CISD.
	// Begitu Kamis close (htf[:7]), terbentuk SH #2 (111.5) yang menggantikan SH #1 -> pencarian CISD lama batal!
	htf := []indicators.Candle{
		mkCandle(nyTime(2026, time.December, 3, 18, 0), 100, 106, 99, 105, true),
		mkCandle(nyTime(2026, time.December, 4, 18, 0), 105, 110, 104, 107, true), // SH #1 = 110
		mkCandle(nyTime(2026, time.December, 5, 18, 0), 107, 108, 102, 104, true),
		mkCandle(nyTime(2026, time.December, 6, 18, 0), 104, 107, 102, 106, true),
		mkCandle(nyTime(2026, time.December, 7, 18, 0), 106, 109, 104, 108, true),
		mkCandle(nyTime(2026, time.December, 8, 18, 0), 108, 111.5, 106, 109, true), // calon SH #2 = 111.5
		mkCandle(nyTime(2026, time.December, 9, 18, 0), 109, 109.5, 105, 106, true), // mengonfirmasi SH #2 -> SH #1 REPLACED
	}

	ltf := []indicators.Candle{
		mkCandle(nyTime(2026, time.December, 8, 1, 0), 105, 107, 104, 106.5, true),
		mkCandle(nyTime(2026, time.December, 8, 2, 0), 106.5, 109.0, 106, 108, true),
		mkCandle(nyTime(2026, time.December, 8, 3, 0), 108, 108.2, 105, 106, true),
		mkCandle(nyTime(2026, time.December, 9, 1, 0), 106, 109.5, 105.5, 109, true),
		mkCandle(nyTime(2026, time.December, 9, 2, 0), 109, 111.5, 108.5, 109.8, true),
		mkCandle(nyTime(2026, time.December, 9, 3, 0), 109.8, 110.2, 107, 108, true),
	}

	ev := NewEvaluator()
	beforeReplace := ev.EvaluateILA3(htf[:6], ltf, "D1", "H1", "XAUUSD")
	if beforeReplace.Status != StatusWaitLTFCISD {
		t.Fatalf("sebelum SH #1 digantikan wajib WAIT_LTF_CISD, dapat %s (%s)", beforeReplace.Status, beforeReplace.Summary)
	}

	afterReplace := ev.EvaluateILA3(htf, ltf, "D1", "H1", "XAUUSD")
	if afterReplace.Status == StatusWaitLTFCISD || afterReplace.Status == StatusReady {
		t.Fatalf("RnD 2A: setelah SH #1 digantikan SH #2 (111.5), pencarian CISD lama wajib gugur, dapat %s (%s)", afterReplace.Status, afterReplace.Summary)
	}
}

func TestEvaluatorRejectsInvalidTimeframePair(t *testing.T) {
	ev := NewEvaluator()
	s := ev.EvaluateILA3(nil, nil, "H4", "M5", "XAUUSD")
	if s.Status != StatusWaitHTFKeyLevel {
		t.Fatalf("pasangan tidak sesuai tabel wajib tidak ready, dapat %s", s.Status)
	}
}

// TestEvaluatorHTFRunningCandleAllowsEntryWithoutWaitingHTFClose memastikan sesuai
// klarifikasi HTF close timing: selama candle HTF terbaru masih berjalan (IsClosed=false)
// sehingga HTF key level masih valid, konfirmasi CISD di LTF langsung menghasilkan READY_TO_ENTRY.
func TestEvaluatorHTFRunningCandleAllowsEntryWithoutWaitingHTFClose(t *testing.T) {
	// HTF Daily SIBI [110..113] terbentuk 5 Des, candle Daily terbaru 9 Des masih RUNNING (IsClosed=false)
	// bahkan dengan harga sementara di atas 113 (belum close, sehingga belum menjadi iFVG!).
	htf := []indicators.Candle{
		mkCandle(nyTime(2026, time.December, 3, 18, 0), 116, 117, 113, 114, true),
		mkCandle(nyTime(2026, time.December, 4, 18, 0), 114, 114.5, 108, 109, true),
		mkCandle(nyTime(2026, time.December, 5, 18, 0), 109, 110, 105, 106, true),
		mkCandle(nyTime(2026, time.December, 6, 18, 0), 106, 108, 105, 107, true),
		mkCandle(nyTime(2026, time.December, 7, 18, 0), 107, 109.2, 106, 108.5, true),
		mkCandle(nyTime(2026, time.December, 8, 18, 0), 108.5, 111.5, 107, 109, true),
		mkCandle(nyTime(2026, time.December, 9, 18, 0), 109, 114.5, 108.5, 113.8, false), // running HTF!
	}

	ltf := []indicators.Candle{
		// Q2 Selasa SH = 109.0
		mkCandle(nyTime(2026, time.December, 8, 1, 0), 105, 107, 104, 106.5, true),
		mkCandle(nyTime(2026, time.December, 8, 2, 0), 106.5, 109.0, 106, 108, true),
		mkCandle(nyTime(2026, time.December, 8, 3, 0), 108, 108.2, 105, 106, true),
		// Q3 Rabu: 1 candle menembus 109.0 & masuk SIBI >= 110 (Opsi 1A langsung sah!)
		mkCandle(nyTime(2026, time.December, 9, 1, 0), 106, 111.2, 105.5, 109.5, true),
		// LTF SH = 109.5 lalu -CISD terkonfirmasi di hari yang sama saat HTF Daily masih berjalan
		mkCandle(nyTime(2026, time.December, 9, 2, 0), 109.5, 111.6, 108.8, 110.2, true),
		mkCandle(nyTime(2026, time.December, 9, 3, 0), 110.2, 110.5, 107.0, 107.5, true), // bentuk LTF SH = 111.6
		mkCandle(nyTime(2026, time.December, 9, 4, 0), 107.5, 111.8, 107.2, 111.0, true), // sapu wick LTF SH 111.6
		mkCandle(nyTime(2026, time.December, 9, 5, 0), 111.0, 111.1, 106.0, 106.5, true), // -CISD confirm!
	}

	ev := NewEvaluator()
	ready := ev.EvaluateILA3(htf, ltf, "D1", "H1", "XAUUSD")
	if ready.Status != StatusReady || ready.Bias != DirBearish {
		t.Fatalf("saat HTF masih running & LTF CISD terkonfirmasi wajib langsung READY_TO_ENTRY, dapat %s (%s)", ready.Status, ready.Summary)
	}
}

// TestEvaluatorPostCISDRequiresReenterHTFKeyLevelAndNewSSMT menguji aturan updatefile-2
// (alur-entry.md & quarterly-theory.md §5.2):
//   - Key level bullish (HTF Daily BISI [95..100]), SSMT Q1-Q2, +CISD #1 di Q2 -> READY_TO_ENTRY.
//   - Setelah +CISD #1 selesai, +CISD #2 di Q4 TANPA kembali masuk HTF KL -> ditolak (WAIT_HTF_KEY_LEVEL).
//   - Kembali masuk HTF KL tapi belum ada SSMT baru -> WAIT_SSMT (CISD baru tetap ditolak).
//   - Kembali masuk HTF KL + SSMT baru (Q3-Q4) -> WAIT_LTF_CISD -> +CISD #2 -> READY_TO_ENTRY.
func TestEvaluatorPostCISDRequiresReenterHTFKeyLevelAndNewSSMT(t *testing.T) {
	// HTF Daily membentuk BISI [95..100]: c0.High=95 < c2.Low=100 (terbentuk 5 Des 18:00 NY).
	htf := []indicators.Candle{
		mkCandle(nyTime(2026, time.December, 2, 18, 0), 90, 95, 89, 94, true),     // c1 BISI (high=95)
		mkCandle(nyTime(2026, time.December, 3, 18, 0), 94, 104, 93, 103, true),   // c2 BISI
		mkCandle(nyTime(2026, time.December, 4, 18, 0), 103, 106, 100, 105, true), // c3 BISI (low=100) -> zona [95..100]
		mkCandle(nyTime(2026, time.December, 5, 18, 0), 105, 107, 101, 104, true),
		mkCandle(nyTime(2026, time.December, 6, 18, 0), 104, 105, 97, 103, true), // Senin Q1 touch BISI (low=97 <= 100, close > 95)
		mkCandle(nyTime(2026, time.December, 7, 18, 0), 103, 108, 96, 106, true), // Selasa Q2 touch BISI
		mkCandle(nyTime(2026, time.December, 8, 18, 0), 106, 109, 97, 105, true), // Rabu Q3
		mkCandle(nyTime(2026, time.December, 9, 18, 0), 105, 110, 96, 108, true), // Kamis Q4
	}

	// Wave 1 (Weekly Cycle, LTF H1):
	// Q1 Senin (6 Des 18:00 - 7 Des 18:00): SWL = 99.0 (touch BISI <= 100)
	// Q2 Selasa (7 Des 18:00 - 8 Des 18:00): Low = 97.5 (< 99.0 -> SSMT Q1-Q2 + touch BISI),
	//   lalu +CISD #1 Model 1 terkonfirmasi di bar index 6!
	wave1 := []indicators.Candle{
		// Q1 Senin: SWL = 99.0 di idx 1
		mkCandle(nyTime(2026, time.December, 7, 1, 0), 103, 104, 100.5, 101, true),
		mkCandle(nyTime(2026, time.December, 7, 2, 0), 101, 101.5, 99.0, 100.5, true), // Q1 SWL=99.0 + touch BISI
		mkCandle(nyTime(2026, time.December, 7, 3, 0), 100.5, 102, 100.0, 101.5, true),
		// Q2 Selasa: SWL LTF 98.5 lalu sapu wick 97.5 (< Q1 99.0 -> SSMT Q1-Q2!) dan +CISD #1
		mkCandle(nyTime(2026, time.December, 8, 1, 0), 101.5, 102, 98.5, 100.2, true),   // Q2 SWL=98.5 (< 99.0 -> SSMT Q1-Q2)
		mkCandle(nyTime(2026, time.December, 8, 2, 0), 100.2, 101.8, 99.2, 101.2, true), // bullish (kanan SWL 98.5)
		mkCandle(nyTime(2026, time.December, 8, 3, 0), 101.2, 101.4, 98.0, 99.0, true),  // bearish runStart open=101.2, wick 98.0 < SWL 98.5 (Model 1)
		mkCandle(nyTime(2026, time.December, 8, 4, 0), 99.0, 103.0, 98.8, 102.5, true),  // +CISD #1 confirm (idx 6)!
	}

	ev := NewEvaluator()
	ready1 := ev.EvaluateILA3(htf, wave1, "D1", "H1", "XAUUSD")
	if ready1.Status != StatusReady || ready1.Bias != DirBullish {
		t.Fatalf("wave 1 wajib READY_TO_ENTRY BULLISH, dapat %s %s (%s)", ready1.Status, ready1.Bias, ready1.Summary)
	}

	// Kasus A: Di Q4 (Kamis) terbentuk +CISD #2 di atas zona BISI (semua low > 100, TIDAK kembali ke HTF KL).
	// Wajib ditolak dan status turun ke WAIT_HTF_KEY_LEVEL!
	noReenter := append([]indicators.Candle(nil), wave1...)
	noReenter = append(noReenter,
		// Q4 Kamis (low selalu >= 101 > 100 -> tidak menyentuh BISI)
		mkCandle(nyTime(2026, time.December, 10, 1, 0), 103.5, 104, 102.5, 103, true),
		mkCandle(nyTime(2026, time.December, 10, 2, 0), 103, 103.5, 101.5, 102.5, true),   // LTF SWL=101.5
		mkCandle(nyTime(2026, time.December, 10, 3, 0), 102.5, 104, 102.0, 103.8, true),   // bullish
		mkCandle(nyTime(2026, time.December, 10, 4, 0), 103.8, 104.0, 101.2, 102.0, true), // sapu wick SWL 101.5 (open=103.8)
		mkCandle(nyTime(2026, time.December, 10, 5, 0), 102.0, 105.5, 101.8, 105.0, true), // +CISD #2 tanpa re-enter KL!
	)
	resNoReenter := ev.EvaluateILA3(htf, noReenter, "D1", "H1", "XAUUSD")
	if resNoReenter.Status != StatusWaitHTFKeyLevel {
		t.Fatalf("+CISD #2 tanpa kembali ke HTF KL wajib ditolak & status WAIT_HTF_KEY_LEVEL, dapat %s (%s)", resNoReenter.Status, resNoReenter.Summary)
	}

	// Kasus B: Di Q3 (Rabu) harga kembali masuk area BISI (low=99.0 <= 100), tapi BELUM menembus SWL Q2 (98.0) -> belum ada SSMT baru.
	// Status wajib WAIT_SSMT (bukan WAIT_LTF_CISD dan bukan READY_TO_ENTRY).
	reenterNoSSMT := append([]indicators.Candle(nil), wave1...)
	reenterNoSSMT = append(reenterNoSSMT,
		mkCandle(nyTime(2026, time.December, 9, 1, 0), 102.5, 103, 100.5, 101.2, true),
		mkCandle(nyTime(2026, time.December, 9, 2, 0), 101.2, 101.5, 99.0, 100.4, true), // Q3 touch BISI (99.0 <= 100), > Q2 SWL 98.0 -> belum SSMT!
		mkCandle(nyTime(2026, time.December, 9, 3, 0), 100.4, 102.0, 99.5, 101.6, true), // Q3 SWL=99.0 terkonfirmasi
	)
	resWaitSSMT := ev.EvaluateILA3(htf, reenterNoSSMT, "D1", "H1", "XAUUSD")
	if resWaitSSMT.Status != StatusWaitSSMT {
		t.Fatalf("kembali masuk HTF KL tanpa SSMT baru wajib WAIT_SSMT, dapat %s (%s)", resWaitSSMT.Status, resWaitSSMT.Summary)
	}

	// Kasus C: Di Q4 (Kamis) harga menembus Q3 SWL 99.0 (low=98.2 < 99.0 -> SSMT Q3-Q4 baru! sekaligus touch BISI),
	// lalu belum +CISD -> WAIT_LTF_CISD; lalu +CISD #2 terkonfirmasi -> READY_TO_ENTRY!
	reenterWithSSMT := append([]indicators.Candle(nil), reenterNoSSMT...)
	reenterWithSSMT = append(reenterWithSSMT,
		// idx 10: Q4 menembus Q3 SWL (99.0) dengan low=98.2 -> SSMT Q3-Q4 baru sah!
		mkCandle(nyTime(2026, time.December, 10, 1, 0), 101.6, 101.8, 98.2, 100.8, true),
		// idx 11: kanan SWL 98.2
		mkCandle(nyTime(2026, time.December, 10, 2, 0), 100.8, 102.0, 99.5, 101.5, true),
	)
	resWaitCISD2 := ev.EvaluateILA3(htf, reenterWithSSMT, "D1", "H1", "XAUUSD")
	if resWaitCISD2.Status != StatusWaitLTFCISD || resWaitCISD2.SSMT == nil || resWaitCISD2.SSMT.Pair != SSMTPairQ3Q4 {
		t.Fatalf("setelah re-enter HTF KL + SSMT Q3-Q4 wajib WAIT_LTF_CISD (Q3-Q4), dapat %s %+v (%s)",
			resWaitCISD2.Status, resWaitCISD2.SSMT, resWaitCISD2.Summary)
	}

	// Tambahkan +CISD #2 Model 1 (sapu wick LTF SWL 98.2 -> close body > open bearish pertama 101.5)
	readyWave2 := append([]indicators.Candle(nil), reenterWithSSMT...)
	readyWave2 = append(readyWave2,
		mkCandle(nyTime(2026, time.December, 10, 3, 0), 101.5, 101.6, 97.9, 99.2, true), // bearish runStart open=101.5, wick 97.9 < SWL 98.2
		mkCandle(nyTime(2026, time.December, 10, 4, 0), 99.2, 103.5, 99.0, 102.8, true), // +CISD #2 confirm!
	)
	resReady2 := ev.EvaluateILA3(htf, readyWave2, "D1", "H1", "XAUUSD")
	if resReady2.Status != StatusReady || resReady2.Bias != DirBullish || resReady2.SSMT == nil || resReady2.SSMT.Pair != SSMTPairQ3Q4 {
		t.Fatalf("wave 2 setelah re-enter KL + SSMT Q3-Q4 + +CISD #2 wajib READY_TO_ENTRY BULLISH, dapat %s %s %+v (%s)",
			resReady2.Status, resReady2.Bias, resReady2.SSMT, resReady2.Summary)
	}
}
