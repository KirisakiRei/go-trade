package ila

// CISD di LTF. Sumber aturan: "New ILA 2.0/cisd.md", "New ILA 2.0/alur-entry.md" §4-5.
//
// Logika ditulis sekali untuk -CISD. +CISD memakai logika yang sama pada candle
// yang dicerminkan (harga dinegasikan, high<->low ditukar): rangkaian bearish
// menjadi bullish, swing low menjadi swing high, BISI menjadi SIBI.
//
// -CISD (bearish):
//   rangkaian  = candle bullish berurutan;
//                level CISD = open candle pertama (Kondisi 1 & 2),
//                             atau low candle pertama (Kondisi 3).
//   puncak     = high tertinggi sejak awal rangkaian sampai candle break (Stop Loss).
//   break      = candle pertama setelah rangkaian yang close < level CISD (close body).
//   key level  = swing high LTF terbaru sebelum puncak (ERL):
//     Kondisi 1: valid dan terkena wick puncak (level = open)
//     Kondisi 2: FTM + BISI terbaru di rangkaian sudah iFVG (level = open)
//     Kondisi 3: FTM + tanpa iFVG + swing low terbaru FTM setelah puncak (level = low)
//   konfirmasi = candle (break atau sesudahnya, di dalam C3, close masih < level)
//                saat key level dan break sama-sama terpenuhi. Entry = close-nya.
//   Struktur gugur bila sebelum konfirmasi ada high > puncak (SL tersentuh).

import (
	"fmt"
	"time"

	"ila-engine/pkg/indicators"
)

// DetectCISD mencari -CISD (dir BEARISH) atau +CISD (dir BULLISH) yang
// candle konfirmasinya berada di dalam C3 [c3Start, c3End). Hanya candle
// closed yang dievaluasi; setiap key level di candle k hanya membaca candle 0..k.
// Hasil nil berarti belum ada rangkaian yang relevan.
func DetectCISD(ltf []indicators.Candle, dir string, c3Start, c3End time.Time) *CISD {
	bull := dir == DirBullish
	cs := ltf
	if bull {
		cs = mirrorCandles(ltf)
	}
	o := detectBearishCISD(cs, c3Start, c3End)
	if o == nil {
		return nil
	}
	return o.toCISD(ltf, dir)
}

type cisdPendingKind uint8

const (
	pendingNone cisdPendingKind = iota
	pendingNoKey
	pendingNotSwept
	pendingWaitIFVG
	pendingWaitKondisi3
	pendingKondisi3NeedBreak
)

type cisdOutcome struct {
	runStart, peak, breakIdx, confirm int
	level                             float64
	useExtreme                        bool
	cond                              CISDCondition
	key                               *SwingERL
	pendingKind                       cisdPendingKind
	waitBreak                         bool
}

func detectBearishCISD(cs []indicators.Candle, c3Start, c3End time.Time) *cisdOutcome {
	inC3 := func(i int) bool {
		t := cs[i].Timestamp
		return !t.Before(c3Start) && t.Before(c3End)
	}
	last := len(cs) - 1
	for last >= 0 && !cs[last].IsClosed {
		last--
	}
	bullish := func(i int) bool { return cs[i].Close > cs[i].Open }

	var best, pending *cisdOutcome
	for rs := 1; rs <= last; rs++ {
		if !cs[rs].Timestamp.Before(c3End) {
			break
		}
		if !bullish(rs) || bullish(rs-1) {
			continue
		}
		openLevel, lowLevel := cs[rs].Open, cs[rs].Low
		o := &cisdOutcome{runStart: rs, peak: rs, breakIdx: -1, confirm: -1, level: openLevel}
		breakLowIdx := -1
		alive, inRun, retracing := true, true, false
		for k := rs + 1; k <= last && alive; k++ {
			c := cs[k]
			if o.breakIdx < 0 {
				inRun = inRun && bullish(k)
				if !inRun && bullish(k) {
					// Candle bullish jeda/retrace setelah penurunan mulai: rangkaian tetap
					// hidup selama tidak menembus puncak (SL), sesuai draft cisd.md.
					retracing = true
					if !inC3(o.peak) {
						alive = false
						break
					}
				}
				if retracing {
					if c.High > cs[o.peak].High {
						alive = false
						break
					}
				} else if c.High > cs[o.peak].High {
					o.peak = k
				}
				if c.Close >= openLevel || c.Close >= c.Open {
					if !c.Timestamp.Before(c3End) {
						break
					}
					continue
				}
				o.breakIdx = k
				if c.Close < lowLevel {
					breakLowIdx = k
				}
			} else {
				// Sesudah break: SL tersentuh -> gugur. Retrace di atas level hanya menunda konfirmasi.
				if c.High > cs[o.peak].High {
					alive = false
					break
				}
				if breakLowIdx < 0 && c.Close < lowLevel && c.Close < c.Open {
					breakLowIdx = k
				}
				if c.Close >= openLevel || c.Close >= c.Open {
					if !c.Timestamp.Before(c3End) {
						break
					}
					continue
				}
			}
			// Puncak sapuan & break awal wajib berada di dalam C3; bila di luar C3,
			// rangkaian ini tidak pernah bisa terkonfirmasi (hindari evaluasi key level historis).
			if !inC3(o.peak) || !inC3(o.breakIdx) {
				alive = false
				break
			}
			cond, key, pkind := bearishKeyCondition(cs, o.runStart, o.peak, k)
			o.key, o.pendingKind, o.waitBreak = key, pkind, false
			if cond == CISDKondisi1 || cond == CISDKondisi2 {
				if !inC3(o.peak) || !inC3(k) || !inC3(o.breakIdx) {
					if !inC3(o.peak) || k == o.breakIdx || !c.Timestamp.Before(c3End) {
						if !inC3(o.peak) || k == o.breakIdx {
							alive = false // sapuan/break di luar C3 tidak berlaku
						}
						break
					}
					continue
				}
				o.level, o.useExtreme, o.cond, o.confirm = openLevel, false, cond, k
				break
			}
			if cond == CISDKondisi3 {
				o.level, o.useExtreme = lowLevel, true
				if c.Close >= lowLevel {
					o.pendingKind = pendingKondisi3NeedBreak
					if !c.Timestamp.Before(c3End) {
						break
					}
					continue
				}
				if !inC3(o.peak) || !inC3(o.breakIdx) || !inC3(k) || !inC3(breakLowIdx) {
					if !inC3(o.peak) || !inC3(o.breakIdx) || k == breakLowIdx || !inC3(breakLowIdx) {
						alive = false // sapuan/break di luar C3 tidak berlaku
					}
					break
				}
				o.cond, o.confirm = CISDKondisi3, k
				break
			}
			if key != nil && pkind == pendingWaitKondisi3 {
				o.level, o.useExtreme = lowLevel, true
				if breakLowIdx >= 0 && !inC3(breakLowIdx) {
					alive = false
					break
				}
			}
			if !c.Timestamp.Before(c3End) {
				if k == o.breakIdx {
					alive = false
				}
				break
			}
			if !inC3(k) && breakLowIdx >= 0 && k == breakLowIdx {
				alive = false
				break
			}
		}
		if o.confirm >= 0 {
			if best == nil || o.confirm < best.confirm {
				best = o
			}
			continue
		}
		if alive && o.breakIdx < 0 && o.pendingKind == pendingNone && !o.waitBreak && inC3(o.peak) {
			cond, key, pkind := bearishKeyCondition(cs, o.runStart, o.peak, last)
			if cond == CISDKondisi3 || (key != nil && pkind == pendingWaitKondisi3) {
				o.level, o.useExtreme = lowLevel, true
			}
			o.key, o.pendingKind, o.waitBreak = key, pkind, true
		}
		if alive && inC3(o.peak) {
			pending = o
		}
	}
	if best != nil {
		return best
	}
	return pending
}

// bearishKeyCondition mengevaluasi syarat key level -CISD pada candle k (kausal: hanya cs[0..k]).
func bearishKeyCondition(cs []indicators.Candle, runStart, peak, k int) (CISDCondition, *SwingERL, cisdPendingKind) {
	// Swing high terbaru yang sudah terbentuk sebelum puncak (MidIndex < peak, termasuk RightIndex == peak).
	key := LatestERL(FindERL(cs[:peak+1]), ERLSwingHigh)
	if key == nil {
		return "", nil, pendingNoKey
	}
	// Status key level dinilai sampai candle k; swing baru sesudah puncak sengaja tidak dihitung
	// karena swing itu terbentuk oleh puncak sapuan atau retrace minor di bawah SL.
	ftm := false
	for j := key.RightIndex + 1; j <= k; j++ {
		if cs[j].Close > key.Level {
			ftm = true
			break
		}
	}
	if cs[peak].High < key.Level {
		return "", key, pendingNotSwept
	}
	if !ftm {
		return CISDKondisi1, key, pendingNone
	}
	upToK := cs[:k+1]
	var latestBISI *FVG
	for _, f := range FindIRL(upToK) {
		if f.Type == FVGBISI && f.Candle2Index >= runStart && f.Candle2Index <= peak {
			ff := f
			latestBISI = &ff
		}
	}
	if latestBISI != nil && latestBISI.Status == StatusIFVG {
		return CISDKondisi2, key, pendingNone
	}
	if swl := LatestERL(FindERL(upToK), ERLSwingLow); swl != nil && swl.Status == StatusFTM && swl.InvalidIndex > peak &&
		cs[swl.InvalidIndex].Close < cs[swl.InvalidIndex].Open {
		return CISDKondisi3, key, pendingNone
	}
	if latestBISI != nil && latestBISI.Status == StatusValid {
		return "", key, pendingWaitIFVG
	}
	return "", key, pendingWaitKondisi3
}

func mirrorCandles(cs []indicators.Candle) []indicators.Candle {
	out := make([]indicators.Candle, len(cs))
	for i, c := range cs {
		out[i] = indicators.Candle{Timestamp: c.Timestamp, Open: -c.Open, High: -c.Low, Low: -c.High,
			Close: -c.Close, Volume: c.Volume, IsClosed: c.IsClosed}
	}
	return out
}

// toCISD menerjemahkan hasil (ruang -CISD) kembali ke harga asli.
func (o *cisdOutcome) toCISD(ltf []indicators.Candle, dir string) *CISD {
	sign := 1.0
	name, runName, keyName := "-CISD", "bullish", "swing high"
	if dir == DirBullish {
		sign = -1
		name, runName, keyName = "+CISD", "bearish", "swing low"
	}
	out := &CISD{
		Direction: dir,
		RefCandle: ltf[o.runStart],
		CISDLevel: o.level * sign,
		ExtremeSL: extremeOf(ltf[o.peak], dir),
	}
	if o.key != nil {
		k := *o.key
		k.Level *= sign
		if dir == DirBullish {
			k.Type = ERLSwingLow
		}
		out.KeySwing = &k
	}
	levelLabel := "open"
	if o.useExtreme {
		if dir == DirBullish {
			levelLabel = "high"
		} else {
			levelLabel = "low"
		}
	}
	if o.confirm < 0 {
		reason := formatPendingReason(o.pendingKind, o.waitBreak, dir, out.ExtremeSL, out.KeySwing)
		out.Details = fmt.Sprintf("%s belum terkonfirmasi: level CISD %s (%s candle %s pertama %s), SL %s. %s",
			name, formatILAVal(out.CISDLevel), levelLabel, runName, formatCandleDateTime(ltf[o.runStart].Timestamp),
			formatILAVal(out.ExtremeSL), reason)
		return out
	}
	bc := ltf[o.confirm]
	out.Detected, out.Condition = true, o.cond
	out.BreakCandle, out.BreakTime, out.EntryPrice = bc, bc.Timestamp, bc.Close
	out.Details = fmt.Sprintf("%s terkonfirmasi (%s): close %s menembus level CISD (%s) %s pada %s; key level %s %s; SL %s",
		name, cisdModelLabel(o.cond), formatILAVal(bc.Close), levelLabel, formatILAVal(out.CISDLevel), formatCandleDateTime(bc.Timestamp),
		keyName, formatILAVal(out.KeySwing.Level), formatILAVal(out.ExtremeSL))
	return out
}

func cisdModelLabel(cond CISDCondition) string {
	switch cond {
	case CISDKondisi1:
		return "CISD model 1"
	case CISDKondisi2:
		return "CISD model 2"
	case CISDKondisi3:
		return "CISD model 3"
	default:
		return string(cond)
	}
}

func formatPendingReason(kind cisdPendingKind, waitBreak bool, dir string, extremeSL float64, key *SwingERL) string {
	keyName, fvgName, sweepLabel, oppSwing := "swing high", "BISI", "puncak sapuan", "SWL"
	if dir == DirBullish {
		keyName, fvgName, sweepLabel, oppSwing = "swing low", "SIBI", "dasar sapuan", "SWH"
	}
	var detail string
	switch kind {
	case pendingNoKey:
		detail = fmt.Sprintf("belum ada %s LTF sebagai key level", keyName)
	case pendingNotSwept:
		if key != nil {
			detail = fmt.Sprintf("%s %s belum menyentuh %s %s", sweepLabel, formatILAVal(extremeSL), keyName, formatILAVal(key.Level))
		}
	case pendingWaitIFVG:
		detail = fmt.Sprintf("%s FTM, %s terbaru di rangkaian belum iFVG", keyName, fvgName)
	case pendingWaitKondisi3:
		detail = fmt.Sprintf("%s FTM tanpa iFVG, menunggu %s FTM", keyName, oppSwing)
	case pendingKondisi3NeedBreak:
		detail = fmt.Sprintf("tanpa iFVG, %s FTM terpenuhi, menunggu close body menembus level CISD", oppSwing)
	}
	if waitBreak {
		if detail != "" {
			return "menunggu close body menembus level CISD; " + detail
		}
		return "menunggu close body menembus level CISD"
	}
	return detail
}

func extremeOf(c indicators.Candle, dir string) float64 {
	if dir == DirBullish {
		return c.Low
	}
	return c.High
}
