package ila3

// Pembagian Quarter (Q1-Q4) untuk Quarterly Theory.
// Sumber aturan: "New ILA 3.0/quarterly-theory.md" §2.
//
// Catatan penting:
//   - Interval quarter selalu [Start, End): titik batas masuk ke quarter berikutnya.
//   - Weekly (khusus Quarterly Theory) berjalan Minggu 18:00 s.d. Kamis 18:00 NY
//     (4 hari trading); Jumat berada di luar Weekly cycle.
//   - Monthly berjalan week 1 s.d. week 4 (week 5 di luar).
//   - Quarterly & Yearly dibagi dalam minggu penuh (Jumat termasuk), dasar = floor(total/4),
//     sisa minggu masuk Q4.

import (
	"fmt"
	"time"
)

var allQuarters = [4]Quarter{QuarterQ1, QuarterQ2, QuarterQ3, QuarterQ4}

// QuarterWindowAt mengembalikan QuarterWindow yang memuat t untuk cycle c,
// serta inside=false bila t berada di luar cycle Quarterly Theory (mis. hari
// Jumat untuk Weekly, week 5 untuk Monthly).
func QuarterWindowAt(c TimeCycle, t time.Time) (QuarterWindow, bool) {
	ny := t.In(nyLocation)
	day := tradingDayStart(ny)

	switch c {
	case CycleMicro:
		cs, ce, in := CycleWindowAt(CycleMicro, ny)
		if !in {
			return QuarterWindow{}, false
		}
		// Q1=23m, Q2=22m, Q3=23m, Q4=22m (batas: +23m, +45m, +68m, ce).
		bounds := [5]time.Time{
			cs,
			cs.Add(23 * time.Minute),
			cs.Add(45 * time.Minute),
			cs.Add(68 * time.Minute),
			ce,
		}
		return pickQuarter(c, cs, ce, bounds, ny)

	case Cycle90M:
		cs, ce, in := CycleWindowAt(Cycle90M, ny)
		if !in {
			return QuarterWindow{}, false
		}
		bounds := [5]time.Time{
			cs,
			cs.Add(90 * time.Minute),
			cs.Add(180 * time.Minute),
			cs.Add(270 * time.Minute),
			ce,
		}
		return pickQuarter(c, cs, ce, bounds, ny)

	case CycleDaily:
		cs := day
		ce := at18(day.Year(), day.Month(), day.Day()+1)
		// Pakai wall-clock NY (18:00, 00:00, 06:00, 12:00, 18:00) agar transisi DST tepat.
		bounds := [5]time.Time{
			cs,
			time.Date(day.Year(), day.Month(), day.Day(), 24, 0, 0, 0, nyLocation),
			time.Date(day.Year(), day.Month(), day.Day(), 30, 0, 0, 0, nyLocation),
			time.Date(day.Year(), day.Month(), day.Day(), 36, 0, 0, 0, nyLocation),
			ce,
		}
		return pickQuarter(c, cs, ce, bounds, ny)

	case CycleWeekly:
		// Minggu 18:00 s.d. Kamis 18:00 NY (4 hari trading; Jumat di luar Weekly cycle).
		sun := at18(day.Year(), day.Month(), day.Day()-int(day.Weekday()))
		thu := at18(sun.Year(), sun.Month(), sun.Day()+4)
		if ny.Before(sun) || !ny.Before(thu) {
			return QuarterWindow{}, false
		}
		bounds := [5]time.Time{
			sun,
			at18(sun.Year(), sun.Month(), sun.Day()+1),
			at18(sun.Year(), sun.Month(), sun.Day()+2),
			at18(sun.Year(), sun.Month(), sun.Day()+3),
			thu,
		}
		return pickQuarter(c, sun, thu, bounds, ny)

	case CycleMonthly:
		cs, ce, in := monthWindow(ny)
		if !in {
			return QuarterWindow{}, false
		}
		bounds := [5]time.Time{
			cs,
			at18(cs.Year(), cs.Month(), cs.Day()+7),
			at18(cs.Year(), cs.Month(), cs.Day()+14),
			at18(cs.Year(), cs.Month(), cs.Day()+21),
			ce,
		}
		return pickQuarter(c, cs, ce, bounds, ny)

	case CycleQuarterly:
		cs, ce, in := multiMonthCycleWindow(ny, 3)
		if !in {
			return QuarterWindow{}, false
		}
		return splitWeeksIntoQuarters(c, cs, ce, ny)

	case CycleYearly:
		cs, ce, in := multiMonthCycleWindow(ny, 12)
		if !in {
			return QuarterWindow{}, false
		}
		return splitWeeksIntoQuarters(c, cs, ce, ny)
	}

	return QuarterWindow{}, false
}

// multiMonthCycleWindow mencari window [start, end) untuk Quarterly (span=3)
// atau Yearly (span=12) termasuk spillover awal Januari / awal bulan kuartal.
func multiMonthCycleWindow(ny time.Time, spanMonths int) (time.Time, time.Time, bool) {
	firstMonth := time.Month(1)
	if spanMonths == 3 {
		firstMonth = time.Month((int(ny.Month())-1)/3*3 + 1)
	}
	prevStartRef := time.Date(ny.Year(), firstMonth-time.Month(spanMonths), 1, 0, 0, 0, 0, nyLocation)
	prevEndMonth := prevStartRef.Month() + time.Month(spanMonths-1)
	ps := Week1Start(prevStartRef.Year(), prevStartRef.Month())
	pe := Week4End(prevStartRef.Year(), prevEndMonth)
	if !ny.Before(ps) && ny.Before(pe) {
		return ps, pe, true
	}

	curEndMonth := firstMonth + time.Month(spanMonths-1)
	cs := Week1Start(ny.Year(), firstMonth)
	ce := Week4End(ny.Year(), curEndMonth)
	if !ny.Before(cs) && ny.Before(ce) {
		return cs, ce, true
	}
	return time.Time{}, time.Time{}, false
}

func splitWeeksIntoQuarters(c TimeCycle, cs, ce, ny time.Time) (QuarterWindow, bool) {
	totalWeeks := 0
	for w := cs; w.Before(ce); w = at18(w.Year(), w.Month(), w.Day()+7) {
		totalWeeks++
	}
	if totalWeeks < 4 {
		return QuarterWindow{}, false
	}
	base := totalWeeks / 4
	bounds := [5]time.Time{
		cs,
		at18(cs.Year(), cs.Month(), cs.Day()+base*7),
		at18(cs.Year(), cs.Month(), cs.Day()+2*base*7),
		at18(cs.Year(), cs.Month(), cs.Day()+3*base*7),
		ce,
	}
	return pickQuarter(c, cs, ce, bounds, ny)
}

func pickQuarter(c TimeCycle, cs, ce time.Time, bounds [5]time.Time, ny time.Time) (QuarterWindow, bool) {
	for i := 0; i < 4; i++ {
		if !ny.Before(bounds[i]) && ny.Before(bounds[i+1]) {
			return QuarterWindow{
				Cycle:      c,
				Quarter:    allQuarters[i],
				CycleStart: cs,
				CycleEnd:   ce,
				Start:      bounds[i],
				End:        bounds[i+1],
			}, true
		}
	}
	return QuarterWindow{}, false
}

// FormatQuarterInfo menyusun ringkasan manusiawi posisi quarter untuk dashboard & log.
func FormatQuarterInfo(c TimeCycle, t time.Time) string {
	qw, in := QuarterWindowAt(c, t)
	label := CycleDisplayLabel(c)
	if !in {
		return fmt.Sprintf("%s Cycle · Di luar cycle (%s)", label, t.In(nyLocation).Format("02 Jan 15:04 NY"))
	}
	switch c {
	case CycleMicro, Cycle90M, CycleDaily:
		return fmt.Sprintf("%s Cycle · %s (%s–%s NY)",
			label, qw.Quarter, qw.Start.In(nyLocation).Format("15:04"), qw.End.In(nyLocation).Format("15:04"))
	default:
		return fmt.Sprintf("%s Cycle · %s (%s–%s NY)",
			label, qw.Quarter, qw.Start.In(nyLocation).Format("02 Jan 15:04"), qw.End.In(nyLocation).Format("02 Jan 15:04"))
	}
}
