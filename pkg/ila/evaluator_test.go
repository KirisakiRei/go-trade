package ila

import (
	"math"
	"strings"
	"testing"
	"time"

	"ila-engine/pkg/indicators"
)

// Rujukan: New ILA 2.0/alur-entry.md. Cycle Daily (HTF H4 -> LTF M15), hari trading 9 Jun 18:00 - 10 Jun 18:00 NY.

func htfH4(running bool, cs ...C) []indicators.Candle {
	out := series(testBase, 4*time.Hour, cs...)
	if running {
		out[len(out)-1].IsClosed = false
	}
	return out
}

// Swing High 106 (idx1, kanan idx2). C2 = idx3 (06:00 NY, wick 106.5, close 102.5). C3 = idx4 (10:00 NY).
var htfSwingHighC2 = []C{
	{100, 102, 99, 101}, {101, 106, 100.5, 104}, {104, 105, 102, 103},
	{103, 106.5, 102, 102.5}, {102.5, 103, 101.5, 102},
}

func ltfCISD(cs ...C) []indicators.Candle { return cisdSeries(cs...) }

func TestEvaluate_HTFERL_C3Berjalan_CISD_Ready_RR2(t *testing.T) {
	s := NewEvaluator().EvaluateILA(htfH4(true, htfSwingHighC2...),
		ltfCISD(with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})...), "H4", "M15", "XAUUSD")
	if s.Status != StatusReady || s.Bias != DirBearish || s.Cycle != string(CycleDaily) {
		t.Fatalf("status/bias/cycle: %s %s %s | %s", s.Status, s.Bias, s.Cycle, s.Summary)
	}
	if s.EntryPrice != 99.2 || s.StopLoss != 103.5 || math.Abs(s.TakeProfit-90.6) > 1e-9 || s.RiskReward != 2 || !s.PassedMinRR {
		t.Fatalf("posisi: entry %v sl %v tp %v rr %v", s.EntryPrice, s.StopLoss, s.TakeProfit, s.RiskReward)
	}
	h := s.HTFSweep
	if h == nil || h.KeyLevelKind != KeyLevelERL || !h.Detected || h.SweepInProgress || h.TargetDOL != 0 || h.SweepCandleIndex != 3 {
		t.Fatalf("htf sweep: %+v", h)
	}
	if s.CISD == nil || !s.CISD.Detected || s.CISD.Condition != CISDKondisi1 {
		t.Fatalf("cisd: %+v", s.CISD)
	}
}

func TestEvaluate_C3Berjalan_BelumCISD_Menunggu(t *testing.T) {
	s := NewEvaluator().EvaluateILA(htfH4(true, htfSwingHighC2...), ltfCISD(with()...), "H4", "M15", "XAUUSD")
	if s.Status != StatusWaitCISD || s.EntryPrice != 0 {
		t.Fatalf("harus menunggu CISD: %s", s.Status)
	}
}

func TestEvaluate_C2DiLuarCycle_TidakBerlaku(t *testing.T) {
	// Pakai cycle Weekly (HTF D1) dengan C2 Kamis & C3 Jumat 18:00 NY: C3 di luar cycle.
	htf := series(ny(2025, time.June, 9, 18, 0), 24*time.Hour,
		C{100, 102, 99, 101}, C{101, 106, 100.5, 104}, C{104, 105, 102, 103},
		C{103, 106.5, 102, 102.5}, C{102.5, 103, 101.5, 102})
	htf[4].IsClosed = false // C3 = Jumat 13 Jun 18:00 (running)
	s := NewEvaluator().EvaluateILA(htf, ltfCISD(with()...), "D1", "H1", "XAUUSD")
	if s.Status == StatusReady || s.Status == StatusWaitCISD {
		t.Fatalf("C2/C3 di luar cycle tidak boleh jadi setup: %s", s.Status)
	}
}

func TestEvaluate_HTFIRL_C3Closed_TanpaSetup_Invalid(t *testing.T) {
	htf := htfH4(false, C{110, 112, 108, 109}, C{101, 109, 100, 108}, C{101, 104, 99, 100}, // SIBI 108/104
		C{102, 106, 101, 103},   // C2: wick 106 >= 104, close 103 < 104
		C{103, 104, 102, 103.5}) // C3 sudah close
	flat := make([]C, 12)
	for i := range flat {
		flat[i] = C{100, 100.5, 99.5, 100}
	}
	s := NewEvaluator().EvaluateILA(htf, series(ny(2025, time.June, 10, 10, 0), 15*time.Minute, flat...), "H4", "M15", "XAUUSD")
	if s.Status != StatusInvalid || s.Bias != DirBearish || s.HTFSweep.KeyLevelKind != KeyLevelIRL {
		t.Fatalf("C3 close tanpa setup harus INVALIDATED: %s | %s", s.Status, s.Summary)
	}
}

func TestEvaluate_C4TidakMembukaEntry(t *testing.T) {
	htf := htfH4(false, C{110, 112, 108, 109}, C{101, 109, 100, 108}, C{101, 104, 99, 100},
		C{102, 106, 101, 103}, C{103, 104, 102, 103.5}, C{103.5, 104, 102.5, 103})
	htf[5].IsClosed = false // C4 berjalan
	s := NewEvaluator().EvaluateILA(htf, ltfCISD(with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})...), "H4", "M15", "XAUUSD")
	if s.Status == StatusReady || s.Status == StatusWaitCISD {
		t.Fatalf("C4 tidak boleh membuka entry: %s", s.Status)
	}
}

func TestEvaluate_PasanganTidakDikenal(t *testing.T) {
	e := NewEvaluator()
	if s := e.EvaluateILA(nil, nil, "H2", "M15", "X"); s.Status != StatusWaitC2 {
		t.Fatalf("HTF di luar tabel: %s", s.Status)
	}
	if s := e.EvaluateILA(htfH4(true, htfSwingHighC2...), nil, "H4", "M5", "X"); s.Status != StatusWaitC2 {
		t.Fatalf("LTF tidak sesuai pasangan: %s", s.Status)
	}
}

func TestEvaluate_KonflikOutsideBar_Neutral(t *testing.T) {
	// Swing High 106 (idx1) dan Swing Low 98 (idx2), lalu outside bar idx4 menyapu keduanya dan close di tengah -> konflik.
	htf := htfH4(true,
		C{100, 102, 99, 101},    // idx0
		C{101, 106, 100, 104},   // idx1: Swing High 106
		C{104, 105, 98, 100},    // idx2: Swing Low 98
		C{100, 104, 99, 102},    // idx3: candle kanan Swing Low 98
		C{102, 107, 97, 102},    // idx4: C2 bearish (high 107 >= 106, close < 106) & C2 bullish (low 97 <= 98, close > 98)
		C{102, 103, 101, 102.5}, // idx5: C3 running
	)
	// C2 = idx4 (10:00 NY), C3 = idx5 (14:00 NY): masih satu Daily cycle (9 Jun 18:00 - 10 Jun 18:00 NY).
	s := NewEvaluator().EvaluateILA(htf, ltfCISD(with()...), "H4", "M15", "XAUUSD")
	if s.Status != StatusWaitC2 || s.Bias != DirNeutral {
		t.Fatalf("konflik outside bar harus NEUTRAL / WAIT_HTF_SWEEP, got %s %s", s.Status, s.Bias)
	}
}

func TestEvaluate_CandlePenutupC3TetapReadyLaluBerhentiDiC4(t *testing.T) {
	// HTF SIBI (idx0-2), C2 = idx3 (06:00 NY), C3 = idx4 (10:00-14:00 NY) baru saja close bersamaan
	// dengan candle M15 penutup C3 (13:45-14:00 NY).
	htfClosed := htfH4(false,
		C{110, 112, 108, 109}, C{101, 109, 100, 108}, C{101, 104, 99, 100},
		C{102, 106, 101, 103}, C{103, 104, 102, 103.5})
	ltfBase := ny(2025, time.June, 10, 12, 15) // idx 6 = 13:45 NY (penutup C3!)
	ltf := series(ltfBase, 15*time.Minute, with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})...)
	s := NewEvaluator().EvaluateILA(htfClosed, ltf, "H4", "M15", "XAUUSD")
	if s.Status != StatusReady || s.EntryPrice != 99.2 {
		t.Fatalf("candle penutup C3 harus READY: %s | %s", s.Status, s.Summary)
	}
	// Begitu candle M15 berikutnya (14:00 NY, di dalam C4) sudah close, tidak boleh terbit ulang.
	ltfNext := append(ltf, indicators.Candle{Timestamp: ny(2025, time.June, 10, 14, 0), Open: 99.2, High: 99.5, Low: 98.8, Close: 99.0, IsClosed: true})
	s2 := NewEvaluator().EvaluateILA(htfClosed, ltfNext, "H4", "M15", "XAUUSD")
	if s2.Status == StatusReady {
		t.Fatalf("sesudah C3 lewat tidak boleh terbit READY ulang: %s", s2.Status)
	}
}

func TestEvaluate_C3Berjalan_SetupStaleTidakTerbitUlang(t *testing.T) {
	// CISD terkonfirmasi pada candle M15 idx6 di tengah C3 (running).
	// Begitu candle M15 berikutnya (idx7) selesai tutup (bahkan bila harga sudah berbalik jauh),
	// EvaluateILA tidak boleh menerbitkan StatusReady ulang untuk break lama idx6.
	base := with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})
	fresh := NewEvaluator().EvaluateILA(htfH4(true, htfSwingHighC2...), ltfCISD(base...), "H4", "M15", "XAUUSD")
	if fresh.Status != StatusReady {
		t.Fatalf("pada candle break terbaru harus READY, got %s", fresh.Status)
	}
	stale := NewEvaluator().EvaluateILA(
		htfH4(true, htfSwingHighC2...),
		ltfCISD(append(base, C{99.2, 104.2, 99.0, 103.9})...), // candle sesudahnya bahkan sudah tembus SL 103.5
		"H4", "M15", "XAUUSD",
	)
	if stale.Status == StatusReady {
		t.Fatalf("setup stale di C3 tidak boleh diterbitkan ulang sebagai READY: %s | %s", stale.Status, stale.Summary)
	}
}

func TestEvaluate_HTFERL_C2JadiSwingBaruSaatC3Close_TetapReady(t *testing.T) {
	// C2 di idx3 (high 106.5 > idx2=105 & idx4=103) membentuk swing high baru tepat saat C3 (idx4) close.
	// Sesuai c2-closure-erl.md B4, C2 tetap aktif dan candle penutup C3 (13:45 NY) tetap READY.
	htfClosed := htfH4(false, htfSwingHighC2...)
	ltfBase := ny(2025, time.June, 10, 12, 15) // idx6 = 13:45 NY (penutup C3 10:00-14:00 NY)
	ltf := series(ltfBase, 15*time.Minute, with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})...)
	s := NewEvaluator().EvaluateILA(htfClosed, ltf, "H4", "M15", "XAUUSD")
	if s.Status != StatusReady || s.Bias != DirBearish || s.HTFSweep == nil || s.HTFSweep.KeyLevelKind != KeyLevelERL {
		t.Fatalf("C2 ERL yang jadi swing baru saat C3 close harus tetap READY: %s | %s", s.Status, s.Summary)
	}
	if s.HTFSweep.Swing == nil || s.HTFSweep.Swing.Level != 106.5 {
		t.Fatalf("swing efektif harus beralih ke swing baru C2 (106.5): %+v", s.HTFSweep.Swing)
	}
}

func TestEvaluate_HTFIRL_HandoffKeSwingLaluC2Berpindah_Ready(t *testing.T) {
	// SIBI (idx0-2, top=108 bottom=104).
	// idx3 (06:00 NY): C2 SIBI (high=106, close=103).
	// idx4 (10:00 NY): high=105 < 106 -> idx3 jadi swing high 106 (handoff IRL->ERL).
	// idx5 (14:00 NY): high=107 >= 106 & >= prev(105), close=104 < 105 -> C2 berpindah ke idx5 pada swing high 106!
	// idx6 (18:00 NY, hari baru): tunggu -> pakai H1 (90M cycle 6 jam: 06:00-12:00 NY) agar semua C2 & C3 di satu cycle!
	base := ny(2025, time.June, 10, 3, 0)
	htf := series(base, time.Hour,
		C{110, 112, 108, 109},   // idx0 03:00
		C{101, 109, 100, 108},   // idx1 04:00
		C{101, 104, 99, 100},    // idx2 05:00 (c3 SIBI)
		C{102, 106, 101, 103},   // idx3 06:00 (C2 SIBI, jadi swing high 106 saat idx4 close)
		C{103, 105, 101, 102},   // idx4 07:00 (candle kanan swing 106)
		C{102, 107, 101, 104},   // idx5 08:00 (C2 berpindah di swing high 106)
		C{104, 104.5, 101, 102}, // idx6 09:00 (C3 running, masih di blok 90M 06:00-12:00 NY)
	)
	htf[6].IsClosed = false
	ltfBase := ny(2025, time.June, 10, 8, 45) // idx6 = 09:15 NY (di dalam C3 09:00-10:00 NY)
	ltf := series(ltfBase, 5*time.Minute, with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})...)
	s := NewEvaluator().EvaluateILA(htf, ltf, "H1", "M5", "XAUUSD")
	if s.Status != StatusReady || s.Bias != DirBearish || s.HTFSweep == nil {
		t.Fatalf("C2 berpindah pasca handoff IRL->ERL harus READY: %s | %s", s.Status, s.Summary)
	}
	if s.HTFSweep.KeyLevelKind != KeyLevelERL || s.HTFSweep.SweepCandleIndex != 5 {
		t.Fatalf("setelah C2 berpindah pada swing handoff, key level harus ERL dengan C2=idx5: %+v", s.HTFSweep)
	}
}

func TestEvaluate_HTFERL_C2Stale_RunningTouchCalonC2Baru(t *testing.T) {
	// C2 lama di idx3 (jadi swing baru 106.5), C3 idx4 & C4 idx5 sudah close (stale),
	// lalu idx6 running menyentuh level swing 106.5 & prev(105) -> harus WAIT_HTF_CANDLE_CLOSE.
	htf := htfH4(true,
		C{100, 102, 99, 101},
		C{101, 106, 100.5, 104},
		C{104, 105, 102, 103},
		C{103, 106.5, 102, 102.5}, // C2 lama -> jadi swing 106.5 saat idx4 close
		C{102.5, 104, 101.5, 102}, // C3 closed
		C{102, 105, 101, 103},     // C4 closed (tidak menyentuh 106.5)
		C{103, 107, 102, 104},     // C5 running menyentuh 106.5 & prev(105)
	)
	s := NewEvaluator().EvaluateILA(htf, ltfCISD(with()...), "H4", "M15", "XAUUSD")
	if s.Status != StatusC2Running || s.HTFSweep == nil || !s.HTFSweep.SweepInProgress {
		t.Fatalf("calon C2 baru yang sedang berjalan di atas C2 stale harus WAIT_HTF_CANDLE_CLOSE, got %s", s.Status)
	}
}

func TestEvaluate_C3SentuhHighLowC2_LangsungBatalTanpaTungguClose(t *testing.T) {
	// Bearish: C2 di idx3 memiliki High = 106.5. C3 berjalan (idx4) menyentuh tepat 106.5 -> langsung INVALIDATED.
	htfBear := htfH4(true,
		C{100, 102, 99, 101},
		C{101, 106, 100.5, 104},
		C{104, 105, 102, 103},
		C{103, 106.5, 102, 102.5},
		C{102.5, 106.5, 101.5, 102}, // C3 running menyentuh High C2 (106.5)
	)
	sBear := NewEvaluator().EvaluateILA(htfBear, ltfCISD(with()...), "H4", "M15", "XAUUSD")
	if sBear.Status != StatusInvalid || !strings.Contains(sBear.Summary, "High C2") {
		t.Fatalf("C3 bearish sentuh High C2 harus langsung INVALIDATED, got %s | %s", sBear.Status, sBear.Summary)
	}

	// Bullish: Swing Low 94 (idx1), C2 di idx3 memiliki Low = 93.5. C3 berjalan menyentuh 93.5 -> langsung INVALIDATED.
	htfBull := htfH4(true,
		C{100, 101, 98, 99},
		C{99, 99.5, 94, 96},
		C{96, 98, 95, 97},
		C{97, 98, 93.5, 97.5},
		C{97.5, 98.5, 93.5, 98}, // C3 running menyentuh Low C2 (93.5)
	)
	sBull := NewEvaluator().EvaluateILA(htfBull, ltfCISD(with()...), "H4", "M15", "XAUUSD")
	if sBull.Status != StatusInvalid || !strings.Contains(sBull.Summary, "Low C2") {
		t.Fatalf("C3 bullish sentuh Low C2 harus langsung INVALIDATED, got %s | %s", sBull.Status, sBull.Summary)
	}
}

func TestEvaluate_C3SentuhHighC2LaluCISDSesudahnya_Ditolak(t *testing.T) {
	// C2 di idx3 memiliki High = 106.5. Selama C3, candle LTF pertama menyapu 106.6 (>= 106.5),
	// lalu candle berikutnya membentuk -CISD. Sesuai alur-entry.md, CISD sesudahnya tidak dipakai.
	htf := htfH4(true,
		C{100, 102, 99, 101},
		C{101, 106, 100.5, 104},
		C{104, 105, 102, 103},
		C{103, 106.5, 102, 102.5},
		C{102.5, 106.6, 101.5, 102},
	)
	ltf := ltfCISD(with(
		C{100.3, 106.6, 100, 102.8}, // menyentuh High C2 (106.5) di dalam C3
		C{102.8, 103, 99, 99.2},     // break -CISD setelah sentuhan
	)...)
	s := NewEvaluator().EvaluateILA(htf, ltf, "H4", "M15", "XAUUSD")
	if s.Status != StatusInvalid {
		t.Fatalf("CISD setelah High C2 tersentuh harus ditolak (INVALIDATED), got %s | %s", s.Status, s.Summary)
	}
}

func TestEvaluate_C3SentuhHighC2LaluCloseJadiC2Baru_C3BaruAktif(t *testing.T) {
	// C2 lama di idx3 (High=106.5). idx4 (C3 lama) menyapu 107.0 (>= 106.5) lalu close 104 (< 106.5) -> C2 berpindah ke idx4.
	// idx5 sekarang menjadi C3 baru (High=105 < 107.0) dan -CISD di C3 baru harus READY dengan label "CISD model 1".
	base := ny(2025, time.June, 10, 2, 0) // 02:00 NY
	htf := series(base, time.Hour,
		C{100, 102, 99, 101},        // idx0 02:00
		C{101, 106, 100.5, 104},     // idx1 03:00 Swing High 106
		C{104, 105, 102, 103},       // idx2 04:00 candle kanan
		C{103, 106.5, 102, 102.5},   // idx3 05:00 C2 pertama
		C{102.5, 107.0, 102, 104.0}, // idx4 06:00 C2 berpindah (di dalam 90M cycle 06:00-12:00 NY)
		C{104.0, 105.0, 101.5, 102}, // idx5 07:00 C3 baru running, tidak menyentuh 107.0
	)
	htf[5].IsClosed = false
	ltfBase := ny(2025, time.June, 10, 6, 45) // idx6 = 07:15 NY (di dalam C3 baru 07:00-08:00 NY)
	ltf := series(ltfBase, 5*time.Minute, with(C{100.3, 103.5, 100, 102.8}, C{102.8, 103, 99, 99.2})...)
	s := NewEvaluator().EvaluateILA(htf, ltf, "H1", "M5", "XAUUSD")
	if s.Status != StatusReady || s.HTFSweep == nil || s.HTFSweep.SweepCandleIndex != 4 {
		t.Fatalf("C3 baru setelah C2 berpindah harus READY, got %s | %s", s.Status, s.Summary)
	}
	if s.CISD == nil || !strings.Contains(s.CISD.Details, "CISD model 1") {
		t.Fatalf("Details CISD harus memakai label CISD model 1, got %+v", s.CISD)
	}
}

func TestEvaluate_C2Aktif_C3BelumMulai_TetapTungguLTF(t *testing.T) {
	// C2 baru saja close di indeks terakhir (n-1) dan candle C3 belum muncul dari feed.
	// Status harus WAIT_HTF_CANDLE_CLOSE (StatusC2Running) agar penjadwal tetap retry di LTF,
	// bukan WAIT_HTF_SWEEP yang membuat engine tidur satu bar HTF penuh.
	htf := htfH4(false,
		C{100, 102, 99, 101},
		C{101, 106, 100.5, 104},
		C{104, 105, 102, 103},
		C{103, 106.5, 102, 102.5}, // C2 closed, belum ada C3
	)
	s := NewEvaluator().EvaluateILA(htf, ltfCISD(with()...), "H4", "M15", "BTCUSDT")
	if s.Status != StatusC2Running {
		t.Fatalf("C2 aktif tanpa C3 harus %s agar retry LTF, got %s | %s", StatusC2Running, s.Status, s.Summary)
	}
	if s.EntryPrice != 0 || s.HTFSweep == nil || s.HTFSweep.SweepInProgress {
		t.Fatalf("harus belum siap entry dan bukan SweepInProgress: entry=%v sweep=%+v", s.EntryPrice, s.HTFSweep)
	}
}
