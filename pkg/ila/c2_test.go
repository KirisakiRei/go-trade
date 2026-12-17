package ila

import (
	"testing"
	"time"

	"ila-engine/pkg/indicators"
)

// Rujukan: New ILA 2.0/c2-closure-irl.md (Kasus A-K) dan c2-closure-erl.md (Kasus A-I).
// Gambar IRL: img/Desktop - 1..7.png dipetakan di komentar tiap kasus.

type c2Case struct {
	name    string
	extra   []C
	status  C2Status
	c2Index int
	invalid int // -1 bila tidak invalid
}

// SIBI: Top U=108, Bottom L=104 (high candle 3 = 104); candle 3 = idx2, extra mulai idx3.
var irlCases = []c2Case{
	{"A C2 langsung (Desktop 2 kiri)", []C{{102, 106, 101, 103}}, C2Active, 3, -1},
	// B: idx3 high=103 tidak masuk zona FVG (diabaikan, acuan berikutnya = 103);
	// idx4 high=106 masuk zona & melewati 103, close=102.5 < 103 -> C2.
	{"B tidak masuk zona lalu C2 (Desktop 7)", []C{{101, 103, 100.5, 102}, {102, 106, 101, 102.5}}, C2Active, 4, -1},
	{"B close keluar FVG tapi tidak di bawah acuan prev bukan C2", []C{{101, 103, 100.5, 102}, {102, 106, 101, 103.5}}, C2None, -1, -1},
	{"C acuan mengikuti candle sebelumnya lalu C2 (Desktop 1, 2 kanan)", []C{{103, 106, 102.5, 105}, {105, 107, 104.5, 105.5}}, C2Active, 4, -1},
	{"D close di atas batas atas = iFVG (Desktop 6 kiri)", []C{{103, 110, 102, 109}}, C2Invalid, -1, 3},
	{"E invalid lalu turun kembali tetap bukan C2 (Desktop 6 kanan)", []C{{103, 110, 102, 109}, {109, 109, 102, 103}}, C2Invalid, -1, 3},
	{"F wick tembus batas atas tetap C2", []C{{102, 110, 101, 103}}, C2Active, 3, -1},
	{"G C2 berpindah (Desktop 3)", []C{{102, 106, 101, 103}, {103, 107, 102, 104}}, C2Active, 4, -1},
	{"H C2 gugur lalu C2 baru (Desktop 5)", []C{{102, 106, 101, 103}, {103, 107, 102.5, 106.5}, {106, 108, 105, 106}}, C2Active, 5, -1},
	// J: idx3 C2 (high=106 > c3.high=104), idx4 high=105 < 106 -> idx3 jadi swing high 106 (handoff ERL);
	// idx5 high=105.5 (masuk FVG tapi < 106) -> diabaikan, C2 tetap di idx3.
	{"J C2 menjadi swing high lalu candle tak sentuh 106 diabaikan", []C{{102, 106, 101, 103}, {103, 105, 101, 102}, {102, 105.5, 101, 105}}, C2Active, 3, -1},
	// K: lanjutan J; idx6 high=107 >= 106 & >= prev(105.5), close=104 < 105.5 -> C2 berpindah ke idx6.
	{"K lanjutan J, C2 berpindah pada swing high baru", []C{{102, 106, 101, 103}, {103, 105, 101, 102}, {102, 105.5, 101, 105}, {105, 107, 103, 104}}, C2Active, 6, -1},
	{"close tepat di acuan bukan C2", []C{{102, 106, 101, 104}}, C2None, -1, -1},
}

func TestC2IRL_KasusAsampaiK_SIBIdanBISI(t *testing.T) {
	for _, tc := range irlCases {
		base := series(testBase, time.Hour, append(append([]C{}, sibiBase...), tc.extra...)...)
		for _, cs := range [][]indicators.Candle{base, mirror200(base)} {
			f := FindIRL(cs)[0]
			r := EvaluateC2IRL(f, cs)
			if r.Status != tc.status || r.C2Index != tc.c2Index || r.InvalidIndex != tc.invalid {
				t.Errorf("%s (%s): got %+v", tc.name, f.Type, r)
			}
		}
	}
}

func TestC2IRL_KasusJdanK_HandoffKeERL(t *testing.T) {
	// Verifikasi metadata handoff IRL -> ERL (Kasus J & K) untuk SIBI dan BISI.
	extra := []C{{102, 106, 101, 103}, {103, 105, 101, 102}, {102, 105.5, 101, 105}}
	base := series(testBase, time.Hour, append(append([]C{}, sibiBase...), extra...)...)
	for idx, cs := range [][]indicators.Candle{base, mirror200(base)} {
		r := EvaluateC2IRL(FindIRL(cs)[0], cs)
		if !r.SwitchedToERL || r.SwitchedFromC2Index != 3 || r.EffectiveSwing == nil || r.EffectiveSwing.MidIndex != 3 {
			t.Fatalf("kasus J (%d) harus handoff ke ERL di mid=3: %+v", idx, r)
		}
		if idx == 0 && (r.EffectiveSwing.Type != ERLSwingHigh || r.EffectiveSwing.Level != 106) {
			t.Fatalf("SIBI harus handoff ke Swing High 106: %+v", r.EffectiveSwing)
		}
		if idx == 1 && (r.EffectiveSwing.Type != ERLSwingLow || r.EffectiveSwing.Level != 94) {
			t.Fatalf("BISI harus handoff ke Swing Low 94: %+v", r.EffectiveSwing)
		}
	}
}

func TestC2IRL_KasusI_DigantikanFVGBaru_Desktop4(t *testing.T) {
	cs := series(testBase, time.Hour, append(append([]C{}, sibiBase...),
		C{103, 104, 102.5, 103}, C{102, 102.5, 95, 96}, C{96, 98, 94, 95})...)
	fvgs := FindIRL(cs)
	r := EvaluateC2IRL(fvgs[0], cs)
	if r.Status != C2Invalid || r.InvalidIndex != 5 {
		t.Fatalf("SIBI lama harus invalid saat SIBI baru terbentuk: %+v", r)
	}
	// Urutan 1 mendahului 2: close menembus pada candle penggantian tetap dihitung digantikan.
	if fvgs[0].Status != StatusReplaced {
		t.Fatalf("status harus REPLACED: %v", fvgs[0].Status)
	}
}

func TestC2IRL_CandleBerjalanBelumFinal(t *testing.T) {
	cs := series(testBase, time.Hour, append(append([]C{}, sibiBase...), C{102, 106, 101, 103})...)
	cs[3].IsClosed = false
	r := EvaluateC2IRL(FindIRL(cs)[0], cs)
	if r.Status != C2None || !r.RunningTouch {
		t.Fatalf("candle berjalan menyentuh FVG & acuan harus ditandai belum final: %+v", r)
	}
	// Masuk FVG (high 105 >= 104) tapi belum menyentuh acuan prev (high idx3 = 106) -> RunningTouch false.
	cs2 := series(testBase, time.Hour, append(append([]C{}, sibiBase...), C{103, 106, 102.5, 105}, C{104, 105, 103, 104})...)
	cs2[4].IsClosed = false
	r2 := EvaluateC2IRL(FindIRL(cs2)[0], cs2)
	if r2.RunningTouch {
		t.Fatalf("candle berjalan tidak menyentuh acuan prev tidak boleh RunningTouch: %+v", r2)
	}
}

// Swing Low S=8, candle kanan = idx2 (low=9), extra mulai idx3.
var erlCases = []c2Case{
	{"A C2 langsung", []C{{10, 11, 7.5, 9.5}}, C2Active, 3, -1},
	{"B tidak menyentuh level lalu C2", []C{{10, 11, 8.5, 10}, {10, 11, 7.5, 9.5}}, C2Active, 4, -1},
	{"C invalid FTM", []C{{9, 10, 7.5, 7.8}}, C2Invalid, -1, 3},
	{"D invalid lalu naik kembali bukan C2", []C{{9, 10, 7.5, 7.8}, {9, 10, 8, 9}}, C2Invalid, -1, 3},
	// E: low=7.5 menyentuh S=8 & prev(9), close=8.5 tidak > 9 dan tidak < 8 -> bukan C2, swing tetap valid.
	{"E menyentuh S & acuan tapi close tidak di atas acuan: bukan C2", []C{{10, 11, 7.5, 8.5}}, C2None, -1, -1},
	{"E lalu candle berikut menyentuh S & acuan baru (7.5) dan close > 7.5: C2", []C{{10, 11, 7.5, 8.5}, {8.5, 10, 7.0, 8.2}}, C2Active, 4, -1},
	// F: C2 berpindah (idx3 C2 low=7.5 close=9.5; idx4 low=7.0 close=9.0 > prev=7.5).
	{"F C2 berpindah", []C{{10, 11, 7.5, 9.5}, {10, 11, 7, 9}}, C2Active, 4, -1},
	// G: C2 di idx3 (low=7.5, close=9.5), idx4 low=8.5 > 7.5 -> idx3 jadi swing low baru 7.5 (C2 tetap di idx3);
	// idx5 low=8.0 > 7.5 (tidak menyentuh swing baru) -> diabaikan, C2 tetap di idx3.
	{"G C2 menjadi swing low baru, evaluasi beralih dan C2 tetap", []C{{10, 11, 7.5, 9.5}, {10, 11, 8.5, 10}, {10, 11, 8.0, 9.5}}, C2Active, 3, -1},
	// G lanjutan: setelah menjadi swing baru 7.5, candle idx5 menyentuh 7.5 & prev(8.5) dan close > 8.5 -> C2 berpindah ke idx5.
	{"G lanjutan C2 berpindah di swing baru", []C{{10, 11, 7.5, 9.5}, {10, 11, 8.5, 10}, {10, 11, 7.2, 9.2}}, C2Active, 5, -1},
	// G lanjutan Urutan 5: sudah ada C2 aktif di idx3 (swing baru 7.5), idx5 sentuh 7.5 & prev(8.5) tapi close=8.0 <= 8.5 (dan >= 7.5) -> C2 tetap di idx3!
	{"G lanjutan Urutan 5 bukan C2 tapi C2 aktif tetap", []C{{10, 11, 7.5, 9.5}, {10, 11, 8.5, 10}, {10, 11, 7.2, 8.0}}, C2Active, 3, -1},
	{"H C2 gugur karena FTM", []C{{10, 11, 7.5, 9.5}, {9, 10, 7, 7.5}}, C2Invalid, -1, 4},
	{"I digantikan swing baru bukan C2", []C{{10, 11, 9.5, 10}, {9.5, 10, 8.5, 9}, {9.5, 11, 9.2, 10}}, C2Invalid, -1, 5},
}

func TestC2ERL_KasusAsampaiI_SwingLowdanSwingHigh(t *testing.T) {
	for _, tc := range erlCases {
		base := series(testBase, time.Hour, append(append([]C{}, swingLowBase...), tc.extra...)...)
		for _, cs := range [][]indicators.Candle{base, mirror200(base)} {
			sw := FindERL(cs)[0]
			r := EvaluateC2ERL(sw, cs)
			if r.Status != tc.status || r.C2Index != tc.c2Index || r.InvalidIndex != tc.invalid {
				t.Errorf("%s (%s): got %+v", tc.name, sw.Type, r)
			}
		}
	}
}

func TestC2ERL_CandleBerjalanSyaratGanda(t *testing.T) {
	// Swing Low S=8, right_candle low=9; idx3 running low=7.5 (<= 8 dan <= 9) -> RunningTouch true.
	cs := series(testBase, time.Hour, append(append([]C{}, swingLowBase...), C{10, 11, 7.5, 9.5})...)
	cs[3].IsClosed = false
	if r := EvaluateC2ERL(FindERL(cs)[0], cs); !r.RunningTouch {
		t.Fatalf("candle berjalan menyentuh S & prev harus RunningTouch: %+v", r)
	}
	// idx3 low=8.5 (tidak menyentuh S=8, walau <= prev=9) -> RunningTouch false.
	cs2 := series(testBase, time.Hour, append(append([]C{}, swingLowBase...), C{10, 11, 8.5, 9.5})...)
	cs2[3].IsClosed = false
	if r := EvaluateC2ERL(FindERL(cs2)[0], cs2); r.RunningTouch {
		t.Fatalf("candle berjalan tidak menyentuh level swing tidak boleh RunningTouch: %+v", r)
	}
}
