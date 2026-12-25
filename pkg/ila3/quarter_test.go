package ila3

import (
	"testing"
	"time"
)

// TestQuarterDocExample26 memverifikasi seluruh 7 baris tabel contoh §2.6
// di "New ILA 3.0/quarterly-theory.md" pada Jumat 11 Des 2026, 00:00 NY.
func TestQuarterDocExample26(t *testing.T) {
	ref := nyTime(2026, time.December, 11, 0, 0)

	cases := []struct {
		cycle   TimeCycle
		wantIn  bool
		wantQ   Quarter
		startAt time.Time
	}{
		{CycleMicro, true, QuarterQ1, nyTime(2026, time.December, 11, 0, 0)},
		{Cycle90M, true, QuarterQ1, nyTime(2026, time.December, 11, 0, 0)},
		{CycleDaily, true, QuarterQ2, nyTime(2026, time.December, 11, 0, 0)},
		{CycleWeekly, false, "", time.Time{}}, // Weekly berakhir Kamis 10 Des 18:00 NY
		{CycleMonthly, true, QuarterQ1, nyTime(2026, time.December, 6, 18, 0)},
		{CycleQuarterly, true, QuarterQ4, nyTime(2026, time.December, 6, 18, 0)},
		{CycleYearly, true, QuarterQ4, nyTime(2026, time.October, 4, 18, 0)},
	}

	for _, tc := range cases {
		qw, in := QuarterWindowAt(tc.cycle, ref)
		if in != tc.wantIn {
			t.Fatalf("cycle %s: inside=%v, ingin %v (qw=%+v)", tc.cycle, in, tc.wantIn, qw)
		}
		if !tc.wantIn {
			continue
		}
		if qw.Quarter != tc.wantQ {
			t.Fatalf("cycle %s: quarter=%s, ingin %s", tc.cycle, qw.Quarter, tc.wantQ)
		}
		if !qw.Start.Equal(tc.startAt) {
			t.Fatalf("cycle %s: start=%s, ingin %s", tc.cycle, qw.Start.In(nyLocation), tc.startAt)
		}
	}
}

func TestQuarterBoundariesHalfOpen(t *testing.T) {
	// Titik batas masuk ke quarter berikutnya (§2.1).
	// Daily: 00:00 masuk Q2.
	if qw, in := QuarterWindowAt(CycleDaily, nyTime(2026, time.December, 8, 0, 0)); !in || qw.Quarter != QuarterQ2 {
		t.Fatalf("Daily 00:00 wajib Q2, dapat in=%v q=%s", in, qw.Quarter)
	}
	if qw, in := QuarterWindowAt(CycleDaily, nyTime(2026, time.December, 7, 23, 59)); !in || qw.Quarter != QuarterQ1 {
		t.Fatalf("Daily 23:59 wajib Q1, dapat in=%v q=%s", in, qw.Quarter)
	}

	// 90M: 01:30 masuk Q2.
	if qw, in := QuarterWindowAt(Cycle90M, nyTime(2026, time.December, 8, 1, 30)); !in || qw.Quarter != QuarterQ2 {
		t.Fatalf("90M 01:30 wajib Q2, dapat in=%v q=%s", in, qw.Quarter)
	}

	// Micro (putaran 00:00-01:30): Q1 00:00-00:23, Q2 00:23-00:45, Q3 00:45-01:08, Q4 01:08-01:30.
	microCases := []struct {
		hh, mm int
		want   Quarter
	}{
		{0, 22, QuarterQ1},
		{0, 23, QuarterQ2},
		{0, 44, QuarterQ2},
		{0, 45, QuarterQ3},
		{1, 7, QuarterQ3},
		{1, 8, QuarterQ4},
		{1, 29, QuarterQ4},
		{1, 30, QuarterQ1}, // masuk putaran Micro berikutnya
	}
	for _, tc := range microCases {
		qw, in := QuarterWindowAt(CycleMicro, nyTime(2026, time.December, 8, tc.hh, tc.mm))
		if !in || qw.Quarter != tc.want {
			t.Fatalf("Micro %02d:%02d wajib %s, dapat in=%v q=%s", tc.hh, tc.mm, tc.want, in, qw.Quarter)
		}
	}
}

func TestQuarterlyAndYearly2026Schedule(t *testing.T) {
	// Q4 2026: 13 minggu (3+3+3+4), Q1 4 Okt, Q2 25 Okt, Q3 15 Nov, Q4 6 Des, berakhir Jum 1 Jan 2027 18:00.
	q4Checks := []struct {
		at    time.Time
		wantQ Quarter
	}{
		{nyTime(2026, time.October, 4, 18, 0), QuarterQ1},
		{nyTime(2026, time.October, 25, 18, 0), QuarterQ2},
		{nyTime(2026, time.November, 15, 18, 0), QuarterQ3},
		{nyTime(2026, time.December, 6, 18, 0), QuarterQ4},
		{nyTime(2027, time.January, 1, 17, 59), QuarterQ4}, // spillover awal Jan tetap Q4 2026
	}
	for _, tc := range q4Checks {
		qw, in := QuarterWindowAt(CycleQuarterly, tc.at)
		if !in || qw.Quarter != tc.wantQ {
			t.Fatalf("Quarterly %s wajib %s, dapat in=%v q=%s", tc.at, tc.wantQ, in, qw.Quarter)
		}
	}

	// Yearly 2026: 52 minggu (13+13+13+13), Q1 4 Jan, Q2 5 Apr, Q3 5 Jul, Q4 4 Okt.
	yChecks := []struct {
		at    time.Time
		wantQ Quarter
	}{
		{nyTime(2026, time.January, 4, 18, 0), QuarterQ1},
		{nyTime(2026, time.April, 5, 18, 0), QuarterQ2},
		{nyTime(2026, time.July, 5, 18, 0), QuarterQ3},
		{nyTime(2026, time.October, 4, 18, 0), QuarterQ4},
	}
	for _, tc := range yChecks {
		qw, in := QuarterWindowAt(CycleYearly, tc.at)
		if !in || qw.Quarter != tc.wantQ {
			t.Fatalf("Yearly %s wajib %s, dapat in=%v q=%s", tc.at, tc.wantQ, in, qw.Quarter)
		}
	}

	// Weekly Kamis 17:59 masih Q4, Kamis 18:00 sudah di luar Weekly cycle.
	if qw, in := QuarterWindowAt(CycleWeekly, nyTime(2026, time.December, 10, 17, 59)); !in || qw.Quarter != QuarterQ4 {
		t.Fatalf("Weekly Kamis 17:59 wajib Q4, dapat in=%v q=%s", in, qw.Quarter)
	}
	if _, in := QuarterWindowAt(CycleWeekly, nyTime(2026, time.December, 10, 18, 0)); in {
		t.Fatalf("Weekly Kamis 18:00 (awal hari Jumat) wajib di luar cycle")
	}
}
