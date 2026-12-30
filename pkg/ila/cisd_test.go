package ila

import (
	"strings"
	"testing"
	"time"

	"ila-engine/pkg/indicators"
)

// Rujukan: New ILA 2.0/cisd.md (Kasus 1-5, -CISD dan +CISD).
// LTF M15 mulai 09:30 NY; C3 = 10:00-14:00 NY.

var (
	cisdBase  = time.Date(2025, 6, 10, 9, 30, 0, 0, nyLocation)
	cisdC3    = cisdBase.Add(30 * time.Minute)
	cisdC3End = cisdC3.Add(4 * time.Hour)
)

func cisdSeries(cs ...C) []indicators.Candle { return series(cisdBase, 15*time.Minute, cs...) }

// Kerangka: swing high 103 (idx1), rangkaian bullish mulai idx4 (level CISD = open idx4 = 99.5).
var cisdHead = []C{
	{101, 102, 99.5, 100}, {100, 103, 99.8, 102}, {102, 102.5, 100.5, 101},
	{101, 101.5, 99, 99.5}, {99.5, 100.5, 99.2, 100.3},
}

func with(tail ...C) []C { return append(append([]C{}, cisdHead...), tail...) }

func detectBoth(t *testing.T, cs []indicators.Candle) (*CISD, *CISD) {
	return DetectCISD(cs, DirBearish, cisdC3, cisdC3End), DetectCISD(mirror200(cs), DirBullish, cisdC3, cisdC3End)
}

func TestCISD_Kondisi1_ValidTerkenaWick(t *testing.T) {
	cs := cisdSeries(with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})...)
	bear, bull := detectBoth(t, cs)
	if !bear.Detected || bear.Condition != CISDKondisi1 || bear.EntryPrice != 99.2 || bear.ExtremeSL != 103.5 || bear.CISDLevel != 99.5 {
		t.Fatalf("-CISD: %+v", bear)
	}
	if !bull.Detected || bull.Condition != CISDKondisi1 || bull.EntryPrice != 100.8 || bull.ExtremeSL != 96.5 || bull.CISDLevel != 100.5 {
		t.Fatalf("+CISD (cermin): %+v", bull)
	}
}

func TestCISD_Kasus4_HanyaWickMenembusLevel(t *testing.T) {
	cs := cisdSeries(with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.6})...)
	bear, bull := detectBoth(t, cs)
	if bear != nil && bear.Detected || bull != nil && bull.Detected {
		t.Fatal("close di atas level CISD tidak boleh terkonfirmasi")
	}
}

func TestCISD_Kondisi2_FTMDenganiFVG(t *testing.T) {
	cs := cisdSeries(with(
		C{100.3, 102, 100.2, 101.8}, C{101.8, 104, 101.2, 103.5}, // BISI (idx4-6), close 103.5 > 103 = swing high FTM
		C{103.5, 104, 99, 99.3})...) // close 99.3 < bawah BISI (iFVG) dan < level CISD
	bear, bull := detectBoth(t, cs)
	if !bear.Detected || bear.Condition != CISDKondisi2 || bear.EntryPrice != 99.3 || bear.ExtremeSL != 104 {
		t.Fatalf("-CISD: %+v", bear)
	}
	if !bull.Detected || bull.Condition != CISDKondisi2 {
		t.Fatalf("+CISD: %+v", bull)
	}
}

func TestCISD_Kondisi3_FTMTanpaiFVG_WajibSWLFTM(t *testing.T) {
	head := []C{{101, 102, 99.5, 100}, {100, 103, 99.8, 102}, {102, 102.5, 100.5, 101}, {101, 101.5, 99, 99.5}, {99.5, 100.5, 99.2, 100.3}}
	ok := cisdSeries(append(append([]C{}, head...), C{100.3, 104, 100.2, 103.5}, C{103.5, 103.8, 98.5, 98.8})...)
	bear, bull := detectBoth(t, ok)
	if !bear.Detected || bear.Condition != CISDKondisi3 || bear.EntryPrice != 98.8 || bear.CISDLevel != 99.5 {
		t.Fatalf("-CISD Model 3 (level harus open candle pertama 99.5): %+v", bear)
	}
	if !bull.Detected || bull.Condition != CISDKondisi3 || bull.CISDLevel != 100.5 {
		t.Fatalf("+CISD Model 3 (level harus open candle pertama 100.5): %+v", bull)
	}
	// -CISD terjadi tetapi swing low (99) belum di-close body di bawahnya: belum terkonfirmasi.
	no := cisdSeries(append(append([]C{}, head...), C{100.3, 104, 100.2, 103.5}, C{103.5, 103.8, 98.5, 99.2})...)
	bear, _ = detectBoth(t, no)
	if bear.Detected || !strings.Contains(bear.Details, "SWL") {
		t.Fatalf("tanpa SWL FTM tidak boleh terkonfirmasi: %+v", bear)
	}
}

func TestCISD_KonfirmasiHarusDiDalamC3(t *testing.T) {
	cs := cisdSeries(with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})...)
	if c := DetectCISD(cs, DirBearish, cisdC3.Add(4*time.Hour), cisdC3End.Add(4*time.Hour)); c != nil && c.Detected {
		t.Fatal("break di luar jendela C3 tidak berlaku")
	}
}

func TestCISD_KausalTidakMelihatCandleSesudahnya(t *testing.T) {
	// Candle sesudah konfirmasi (membentuk swing/FVG baru) tidak boleh mengubah hasil.
	base := with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})
	a := DetectCISD(cisdSeries(base...), DirBearish, cisdC3, cisdC3End)
	b := DetectCISD(cisdSeries(append(base, C{99.2, 99.5, 98, 98.5}, C{98.5, 101, 98.4, 100.9})...), DirBearish, cisdC3, cisdC3End)
	if !a.Detected || !b.Detected || a.EntryPrice != b.EntryPrice || a.Condition != b.Condition {
		t.Fatalf("hasil berubah karena candle masa depan: %+v vs %+v", a, b)
	}
}

func TestCISD_SwingHighLamaYangDigantikanTidakDipakai(t *testing.T) {
	// Swing high 103 digantikan swing high 101 yang lebih baru (idx3, kanan idx4).
	cs := cisdSeries(
		C{101, 102, 99.5, 100}, C{100, 103, 99.8, 102}, C{102, 102.5, 100.5, 101},
		C{100.9, 101.5, 100, 100.5}, C{100.5, 100.9, 99.9, 100.2}, // swing high 101.5 (idx3) menggantikan 103
		C{99.9, 100.1, 99.5, 99.6}, C{99.6, 101.0, 99.4, 100.8}, C{100.8, 101.2, 100.6, 101.1}, C{101.1, 101.15, 99.0, 99.2})
	bear := DetectCISD(cs, DirBearish, cisdC3, cisdC3End)
	if bear != nil && bear.Detected && bear.KeySwing != nil && bear.KeySwing.Level == 103 {
		t.Fatal("swing high lama yang digantikan tidak boleh jadi key level")
	}
}

func TestCISD_Kondisi2_RangkaianDuaCandleDanBreakWajibBearish(t *testing.T) {
	// Rangkaian bullish 2 candle (idx4-5) membentuk BISI (c1=idx3 high 101.5 < c3=idx5 low 102.0) + FTM swing high 103.
	twoBar := cisdSeries(
		C{101, 102, 99.5, 100}, C{100, 103, 99.8, 102}, C{102, 102.5, 100.5, 101},
		C{101, 101.5, 99, 99.5},
		C{99.5, 102.5, 99.4, 102.2}, // c2 BISI (candle bullish pertama rangkaian)
		C{102.2, 104, 102.0, 103.5}, // c3 BISI & close > 103 (FTM)
		C{103.5, 103.8, 99, 99.2},   // bearish close < 101.5 (iFVG) & < 99.5 (level CISD)
	)
	bear, bull := detectBoth(t, twoBar)
	if !bear.Detected || bear.Condition != CISDKondisi2 || !bull.Detected || bull.Condition != CISDKondisi2 {
		t.Fatalf("rangkaian 2 candle BISI harus Kondisi 2: %+v | %+v", bear, bull)
	}
	// Gap-down candle BULLISH yang close di bawah level bukan body bearish -> tidak konfirmasi.
	gapBull := cisdSeries(with(C{100.3, 103.5, 100, 102.8}, C{98.5, 99.4, 98.4, 99.2})...)
	if c := DetectCISD(gapBull, DirBearish, cisdC3, cisdC3End); c != nil && c.Detected {
		t.Fatalf("candle bullish gap-down tidak boleh jadi konfirmasi -CISD: %+v", c)
	}
}

func TestCISD_Kondisi3_RetraceMinorSebelumSWLFTM(t *testing.T) {
	// -CISD di idx6 (close 99.2 < open 99.5), retrace minor di idx7 (close 99.6 tanpa tembus SL 104), lalu SWL FTM di idx8 (close 98.5 < 99).
	cs := cisdSeries(with(
		C{100.3, 104, 100.2, 103.5},
		C{103.5, 103.8, 99.1, 99.2},
		C{99.2, 99.8, 99.1, 99.6},
		C{99.6, 99.7, 98.4, 98.5},
	)...)
	bear, bull := detectBoth(t, cs)
	if !bear.Detected || bear.Condition != CISDKondisi3 || bear.EntryPrice != 98.5 || bear.CISDLevel != 99.5 || !bull.Detected || bull.Condition != CISDKondisi3 || bull.CISDLevel != 100.5 {
		t.Fatalf("Model 3 setelah retrace minor harus terkonfirmasi dengan level open: %+v | %+v", bear, bull)
	}
}

func TestCISD_Model3_LevelTetapOpenCandlePertama(t *testing.T) {
	// Sesuai cisd.md: Level CISD selalu open candle pertama rangkaian (termasuk Model 3).
	// idx4: bullish #1 open=99.5, low=98.4.
	// idx6: bentuk SWL terbaru 100.0; idx7: FTM SWH 103 tanpa BISI/iFVG.
	// idx8: close 98.9 < open 99.5 DAN < SWL 100.0 (SWL FTM) -> langsung konfirmasi Model 3 di 98.9!
	cs := cisdSeries(
		C{101, 102, 99.5, 100},      // idx0
		C{100, 103, 99.8, 102},      // idx1: Swing High 103
		C{102, 102.5, 100.5, 101},   // idx2
		C{101, 101.5, 99.3, 99.5},   // idx3
		C{99.5, 101.2, 98.4, 101},   // idx4: bullish #1 (open=99.5, low=98.4)
		C{101, 102.2, 100.5, 102},   // idx5: bullish
		C{102, 102.8, 100.0, 102.5}, // idx6: bullish, bentuk SWL terbaru 100.0
		C{102.5, 104, 100.3, 103.5}, // idx7: bullish, FTM swing high 103 tanpa BISI
		C{103.5, 103.6, 98.6, 98.9}, // idx8: close 98.9 < open 99.5 & < SWL 100.0
	)
	bear, bull := detectBoth(t, cs)
	if !bear.Detected || bear.Condition != CISDKondisi3 || bear.CISDLevel != 99.5 || bear.EntryPrice != 98.9 {
		t.Fatalf("-CISD Model 3 harus konfirmasi saat tembus open 99.5 + SWL FTM: %+v", bear)
	}
	if !bull.Detected || bull.Condition != CISDKondisi3 || bull.CISDLevel != 100.5 || bull.EntryPrice != 101.1 {
		t.Fatalf("+CISD Model 3 harus konfirmasi saat tembus open 100.5 + SWH FTM: %+v", bull)
	}
}

func TestCISD_PuncakDiLuarC3TidakBerlaku(t *testing.T) {
	// Rangkaian & puncak sapuan (idx5, 10:45) terjadi SEBELUM c3Start (idx6, 11:00),
	// lalu candle break (idx6) jatuh di dalam C3: tidak boleh terkonfirmasi.
	cs := cisdSeries(with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})...)
	c3StartAtBreak := cs[6].Timestamp
	if c := DetectCISD(cs, DirBearish, c3StartAtBreak, c3StartAtBreak.Add(4*time.Hour)); c != nil && c.Detected {
		t.Fatalf("puncak sapuan yang lahir sebelum C3 tidak boleh terkonfirmasi: %+v", c)
	}
}

func TestCISD_Kondisi2_RetraceBullishMinorSebelumBreakTetapValid(t *testing.T) {
	// Reproduksi kasus nyata XAUUSD D1->H1 (24 Nov 2026):
	// Rangkaian bullish FTM swing high 103 + bentuk BISI, turun dan membentuk iFVG,
	// lalu muncul 1 candle jeda bullish kecil di bawah SL (membentuk minor lower swing high),
	// sebelum candle bearish berikutnya close menembus open candle pertama rangkaian -> wajib KONDISI_2!
	cs := cisdSeries(
		C{101, 102, 99.5, 100},        // idx0
		C{100, 103, 99.8, 102},        // idx1: Swing High 103
		C{102, 102.5, 100.5, 101},     // idx2
		C{101, 101.5, 99.0, 99.5},     // idx3: c1 BISI (high 101.5)
		C{99.5, 104.0, 99.4, 103.8},   // idx4: bullish #1 (open=99.5), FTM swing high 103, c2 BISI
		C{103.8, 104.5, 102.5, 103.0}, // idx5: peak=104.5, c3 BISI (low 102.5 > 101.5)
		C{103.0, 103.2, 100.5, 100.8}, // idx6: close 100.8 < 101.5 -> iFVG! (belum tembus open 99.5)
		C{100.8, 101.0, 99.6, 99.7},   // idx7: bearish hampir tembus open 99.5
		C{99.7, 101.8, 99.6, 100.1},   // idx8: jeda bullish kecil di bawah SL (juga minor lower swing high)
		C{100.1, 100.2, 98.5, 98.8},   // idx9: bearish close 98.8 < open 99.5 -> KONDISI_2!
	)
	bear, bull := detectBoth(t, cs)
	if !bear.Detected || bear.Condition != CISDKondisi2 || bear.CISDLevel != 99.5 || bear.ExtremeSL != 104.5 || bear.EntryPrice != 98.8 {
		t.Fatalf("-CISD Kondisi 2 setelah jeda bullish minor harus terkonfirmasi: %+v", bear)
	}
	if !bull.Detected || bull.Condition != CISDKondisi2 || bull.CISDLevel != 100.5 || bull.ExtremeSL != 95.5 || bull.EntryPrice != 101.2 {
		t.Fatalf("+CISD Kondisi 2 setelah jeda bearish minor harus terkonfirmasi: %+v", bull)
	}
}

func TestCISD_RetraceMenembusPuncakMenggugurkanStrukturLama(t *testing.T) {
	// Bila candle jeda bullish menembus puncak (SL) rangkaian lama sebelum break,
	// struktur lama wajib gugur (SL invalidation).
	cs := cisdSeries(
		C{101, 102, 99.5, 100},
		C{100, 103, 99.8, 102},
		C{102, 102.5, 100.5, 101},
		C{101, 101.5, 99.0, 99.5},
		C{99.5, 103.5, 99.4, 102.8},   // idx4: peak=103.5 (sentuh swing 103)
		C{102.8, 103.0, 100.0, 100.5}, // idx5: bearish tanpa tembus open 99.5
		C{100.5, 104.2, 100.4, 103.8}, // idx6: bullish baru tembus peak 103.5 -> rangkaian idx4 gugur, open baru 100.5
		C{103.8, 103.9, 99.8, 100.0},  // idx7: close 100.0 < open baru 100.5 (belum tembus open lama 99.5)
	)
	bear := DetectCISD(cs, DirBearish, cisdC3, cisdC3End)
	if bear != nil && bear.Detected && bear.CISDLevel == 99.5 {
		t.Fatalf("rangkaian lama yang puncak SL-nya sudah tertembus tidak boleh hidup lagi: %+v", bear)
	}
}

func TestCISD_SwingHighBaruDiPeakMinSatuMenggugurkan(t *testing.T) {
	// Swing high lama (idx1, 103) di-FTM idx3, lalu idx4 (bearish outside bar, high 104.2) menjadi tengah
	// swing high baru yang terkonfirmasi tepat pada idx5 (bullish runStart=peak=5, high 101.5 < 103).
	// Key level lama 103 sudah digantikan swing high 104.2 (MidIndex = peak-1) dan peak tidak menyentuh 103.
	cs := cisdSeries(
		C{101, 102, 99.5, 100},        // idx0
		C{100, 103, 99.8, 102},        // idx1: Swing High lama 103
		C{102, 102.5, 99.0, 99.5},     // idx2: Swing Low 99.0
		C{99.5, 104.0, 99.4, 103.5},   // idx3: FTM swing high 103
		C{103.5, 104.2, 100.0, 100.2}, // idx4: bearish outside bar -> tengah swing high baru 104.2
		C{100.2, 101.5, 100.1, 101.2}, // idx5: kanan swing 104.2 sekaligus bullish run (peak=5, high 101.5 < 103)
		C{101.2, 101.3, 98.4, 98.6},   // idx6: bearish tembus low 100.1 & SWL 99.0
	)
	// Uji mulai C3 di idx5 (idx3-idx4 terjadi sebelum C3), sehingga hanya rangkaian idx5 yang berada di dalam C3.
	c3AtIdx5 := cs[5].Timestamp
	bear := DetectCISD(cs, DirBearish, c3AtIdx5, c3AtIdx5.Add(4*time.Hour))
	bull := DetectCISD(mirror200(cs), DirBullish, c3AtIdx5, c3AtIdx5.Add(4*time.Hour))
	if (bear != nil && bear.Detected) || (bull != nil && bull.Detected) {
		t.Fatalf("swing high lama yang sudah digantikan di peak-1 tidak boleh dipakai: %+v | %+v", bear, bull)
	}
}

func TestCISD_BullishPendingReasonUnmirrored(t *testing.T) {
	// Swing low terbentuk di 3716.01, lalu rangkaian bearish turun hanya sampai 3717.31 (belum menyentuh swing low).
	cs := cisdSeries(
		C{3725, 3726, 3720, 3721},       // idx0
		C{3721, 3722, 3716.01, 3719},    // idx1: swing low 3716.01
		C{3719, 3723, 3718.5, 3722.5},   // idx2: bullish (konfirmasi swing low)
		C{3721.53, 3722, 3717.31, 3718}, // idx3: bearish run, low 3717.31 > swing low 3716.01
	)
	bull := DetectCISD(cs, DirBullish, cisdC3, cisdC3End)
	if bull == nil || bull.Detected {
		t.Fatalf("harus pending +CISD, dapat: %+v", bull)
	}
	wantSubstr := "dasar sapuan 3717.31 belum menyentuh swing low 3716.01"
	if !strings.Contains(bull.Details, wantSubstr) {
		t.Fatalf("details = %q, ingin mengandung %q", bull.Details, wantSubstr)
	}
	if strings.Contains(bull.Details, "-3717") || strings.Contains(bull.Details, "swing high") {
		t.Fatalf("details masih bocor ruang mirror: %q", bull.Details)
	}
}

func TestCISD_AcuanSL_SwingLebihRendahTidakMemindahkanSLDanLevel(t *testing.T) {
	// Contoh persis dari cisd.md ("Sapuan, Level CISD, dan Stop Loss"):
	// - Swing high awal 101.5 (idx1).
	// - Rangkaian naik dibuka di 96 (idx4), wick menyapu ke 102 (idx5) -> Acuan SL = 102, Level CISD = 96.
	// - Terbentuk swing high 100 (idx7), lalu rangkaian baru open 97.5 naik ke 101 (idx9, menyapu 100 tapi tidak melewati 102).
	// - idx10 bearish close 97.0 (< 97.5, tapi masih > 96): TIDAK boleh terkonfirmasi, pending tetap SL=102 & Level=96.
	// - idx11 bearish close 95.5 (< 96): baru terkonfirmasi Model 1 dengan SL=102 & Level=96!
	beforeBreak := []C{
		{99, 100, 97, 98},          // idx0
		{98, 101.5, 97.5, 100},     // idx1: Swing High 101.5
		{100, 100.5, 96.5, 97},     // idx2: kanan Swing High 101.5
		{97, 97.5, 95.8, 96},       // idx3: bearish
		{96, 99.5, 95.9, 99},       // idx4: bullish #1 (open=96)
		{99, 102, 98.5, 101},       // idx5: wick 102 >= 101.5 (close 101 < 101.5 -> valid) -> Acuan SL=102, Level=96
		{101, 101.2, 97.5, 98},     // idx6: bearish (konfirmasi idx5 sebagai swing high 102)
		{98, 100, 97.8, 99.5},      // idx7: bullish minor (calon swing high 100)
		{99.5, 99.6, 97.2, 97.5},   // idx8: bearish (konfirmasi swing high 100)
		{97.5, 101, 97.4, 100.2},   // idx9: bullish baru open 97.5 menyapu 100 (high 101 <= 102 -> TIDAK pindah SL!)
		{100.2, 100.4, 96.8, 97.0}, // idx10: bearish close 97.0 (< 97.5, masih > 96) -> BELUM konfirmasi!
	}
	bearPend, bullPend := detectBoth(t, cisdSeries(beforeBreak...))
	if bearPend == nil || bearPend.Detected || bearPend.ExtremeSL != 102 || bearPend.CISDLevel != 96 {
		t.Fatalf("swing 100/101 tidak boleh memindahkan acuan SL 102 atau level 96: %+v", bearPend)
	}
	if bullPend == nil || bullPend.Detected || bullPend.ExtremeSL != 98 || bullPend.CISDLevel != 104 {
		t.Fatalf("+CISD mirror swing lebih tinggi tidak boleh memindahkan SL 98 / level 104: %+v", bullPend)
	}

	confirmed := append(beforeBreak, C{97.0, 97.2, 95.0, 95.5}) // idx11: close 95.5 < 96
	bear, bull := detectBoth(t, cisdSeries(confirmed...))
	if !bear.Detected || bear.Condition != CISDKondisi1 || bear.ExtremeSL != 102 || bear.CISDLevel != 96 || bear.EntryPrice != 95.5 {
		t.Fatalf("-CISD harus konfirmasi Model 1 dengan SL=102, Level=96, Entry=95.5: %+v", bear)
	}
	if !bull.Detected || bull.Condition != CISDKondisi1 || bull.ExtremeSL != 98 || bull.CISDLevel != 104 || bull.EntryPrice != 104.5 {
		t.Fatalf("+CISD harus konfirmasi Model 1 dengan SL=98, Level=104, Entry=104.5: %+v", bull)
	}
}

func TestCISD_AcuanSL_TerlewatiPindahKeRangkaianBaruDanNilaiUlangModel(t *testing.T) {
	// Lanjutan contoh cisd.md:
	// - Acuan awal: SL=102, Level=96 (sapuan wick di idx5).
	// - Swing minor 100 (idx7) & 101 (idx9) tidak melewati 102 -> acuan tetap 102/96.
	// - idx11..idx12: rangkaian naik baru dibuka di 99, menembus ke 105 (FTM terhadap swing 101, membentuk BISI idx10-12: high idx10=100.4 < low idx12=101.2).
	// - Acuan SL pindah ke 105, Level CISD pindah ke 99, model dinilai ulang menjadi Model 2 (FTM + iFVG)!
	// - idx13: bearish close 98.5 (< 99 & < bottom BISI 100.4 -> iFVG) -> konfirmasi Model 2 dengan SL=105, Level=99!
	cs := cisdSeries(
		C{99, 100, 97, 98},        // idx0
		C{98, 101.5, 97.5, 100},   // idx1: Swing High 101.5
		C{100, 100.5, 96.5, 97},   // idx2
		C{97, 97.5, 95.8, 96},     // idx3
		C{96, 99.5, 95.9, 99},     // idx4: bullish #1 (open=96)
		C{99, 102, 98.5, 101},     // idx5: Acuan SL=102, Level=96
		C{101, 101.2, 97.5, 98},   // idx6: bearish (swing high 102 terbentuk)
		C{98, 100, 97.8, 99.5},    // idx7: bullish minor (swing high 100)
		C{99.5, 99.6, 97.2, 97.5}, // idx8: bearish
		C{97.5, 101, 97.4, 100.2}, // idx9: bullish minor (high 101 <= 102)
		C{100.2, 100.4, 98.8, 99}, // idx10: bearish (c1 BISI: high=100.4; konfirmasi swing high 101)
		C{99, 103, 98.9, 102.5},   // idx11: bullish baru open=99, tembus 102 & FTM swing 101 (c2 BISI)
		C{102.5, 105, 101.2, 104}, // idx12: puncak baru 105 (c3 BISI: low=101.2 > 100.4 -> BISI!)
		C{104, 104.2, 98.2, 98.5}, // idx13: bearish close 98.5 (< 99 & < 100.4 iFVG)
	)
	bear, bull := detectBoth(t, cs)
	if !bear.Detected || bear.Condition != CISDKondisi2 || bear.ExtremeSL != 105 || bear.CISDLevel != 99 || bear.EntryPrice != 98.5 {
		t.Fatalf("-CISD setelah acuan SL 102 terlewati harus pindah ke SL=105, Level=99, Model 2: %+v", bear)
	}
	if !bull.Detected || bull.Condition != CISDKondisi2 || bull.ExtremeSL != 95 || bull.CISDLevel != 101 || bull.EntryPrice != 101.5 {
		t.Fatalf("+CISD setelah acuan SL terlewati harus pindah ke SL=95, Level=101, Model 2: %+v", bull)
	}
}

func TestCISD_RollbackLegacyModeToggle(t *testing.T) {
	defer SetLegacyCISD(false)
	// Pada mode legacy v2.3.0, Model 3 masih memakai low candle pertama (99.2),
	// sedangkan mode default terbaru memakai open (99.5).
	head := []C{{101, 102, 99.5, 100}, {100, 103, 99.8, 102}, {102, 102.5, 100.5, 101}, {101, 101.5, 99, 99.5}, {99.5, 100.5, 99.2, 100.3}}
	cs := cisdSeries(append(append([]C{}, head...), C{100.3, 104, 100.2, 103.5}, C{103.5, 103.8, 98.5, 98.8})...)

	SetLegacyCISD(true)
	legacy := DetectCISD(cs, DirBearish, cisdC3, cisdC3End)
	if !legacy.Detected || legacy.CISDLevel != 99.2 {
		t.Fatalf("mode rollback legacy harus memakai level low 99.2: %+v", legacy)
	}

	SetLegacyCISD(false)
	current := DetectCISD(cs, DirBearish, cisdC3, cisdC3End)
	if !current.Detected || current.CISDLevel != 99.5 {
		t.Fatalf("mode default terbaru harus memakai level open 99.5: %+v", current)
	}
}
