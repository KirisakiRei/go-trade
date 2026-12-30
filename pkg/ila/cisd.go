package ila

// CISD di LTF. Sumber aturan: "New ILA 2.0/cisd.md", "New ILA 2.0/alur-entry.md" §4-5.
//
// Logika ditulis sekali untuk -CISD. +CISD memakai logika yang sama pada candle
// yang dicerminkan (harga dinegasikan, high<->low ditukar): rangkaian bearish
// menjadi bullish, swing low menjadi swing high, BISI menjadi SIBI.
//
// -CISD (bearish):
//   rangkaian  = candle bullish berurutan; level CISD = open candle pertama rangkaian
//                yang membentuk acuan SL (berlaku untuk Model 1, 2, dan 3).
//   acuan SL   = high tertinggi sapuan ERL di dalam C3; tidak berpindah karena swing
//                sesudahnya yang tidak melewati acuan SL, dan pindah ke rangkaian baru
//                bila acuan SL terlewati sebelum konfirmasi.
//   break      = candle bearish pertama setelah rangkaian yang close < level CISD (close body).
//   key level  = swing high LTF terbaru sebelum puncak (ERL):
//     Model 1: valid dan terkena wick puncak (tetap berlaku walau puncak jadi swing baru)
//     Model 2: FTM + BISI terbaru di rangkaian sudah iFVG
//     Model 3: FTM + tanpa iFVG + swing low terbaru FTM setelah puncak
//   konfirmasi = candle bearish (break atau sesudahnya, di dalam C3, close < level)
//                saat key level dan break sama-sama terpenuhi. Entry = close-nya.

import (
	"fmt"
	"sync/atomic"
	"time"

	"ila-engine/pkg/indicators"
)

// legacyCISDMode mengaktifkan kembali detektor CISD v2.3.0 untuk rollback cepat
// lewat env ENGINE_ILA2_CISD_LEGACY tanpa perlu rebuild atau revert.
var legacyCISDMode atomic.Bool

// SetLegacyCISD mengatur apakah DetectCISD memakai detektor legacy v2.3.0.
func SetLegacyCISD(enabled bool) { legacyCISDMode.Store(enabled) }

// LegacyCISDEnabled melaporkan status mode rollback CISD legacy.
func LegacyCISDEnabled() bool { return legacyCISDMode.Load() }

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
	var o *cisdOutcome
	if legacyCISDMode.Load() {
		o = detectBearishCISDLegacy(cs, c3Start, c3End)
	} else {
		o = detectBearishCISD(cs, c3Start, c3End)
	}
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

// sweepRun melacak satu rangkaian bullish beserta puncaknya secara kausal.
type sweepRun struct {
	runStart  int
	peak      int
	breakIdx  int
	inRun     bool
	retracing bool
	key       *SwingERL
	pendKind  cisdPendingKind
}

// detectBearishCISD menjalankan evaluasi kausal berbasis Acuan SL sesuai
// "New ILA 2.0/cisd.md" bagian "Sapuan, Level CISD, dan Stop Loss":
//   - Begitu rangkaian bullish di C3 menyapu swing high LTF terbaru, puncak sapuan
//     menjadi acuan SL dan open candle pertama rangkaiannya menjadi level CISD.
//   - Swing/rangkaian sesudahnya yang tidak melewati acuan SL tidak memindahkan
//     acuan SL maupun level CISD.
//   - Jika acuan SL terlewati sebelum konfirmasi, acuan SL & level CISD pindah ke
//     rangkaian baru yang melewatinya dan model CISD dinilai lagi.
func detectBearishCISD(cs []indicators.Candle, c3Start, c3End time.Time) *cisdOutcome {
	inC3 := func(i int) bool {
		t := cs[i].Timestamp
		return !t.Before(c3Start) && t.Before(c3End)
	}
	last := len(cs) - 1
	for last >= 0 && !cs[last].IsClosed {
		last--
	}
	if last < 1 {
		return nil
	}
	bullish := func(i int) bool { return cs[i].Close > cs[i].Open }
	sweptLatestERL := func(peak int) (*SwingERL, bool) {
		key := LatestERL(FindERL(cs[:peak+1]), ERLSwingHigh)
		if key == nil || cs[peak].High < key.Level {
			return key, false
		}
		return key, true
	}

	var anchor *sweepRun     // acuan sapuan ERL aktif di dalam C3
	var curRun *sweepRun     // rangkaian bullish terbaru saat belum ada anchor
	var challenger *sweepRun // rangkaian bullish terbaru saat anchor sudah aktif

	for k := 1; k <= last; k++ {
		c := cs[k]
		if !c.Timestamp.Before(c3End) {
			break
		}
		isBull := bullish(k)

		if anchor == nil {
			if isBull {
				if !bullish(k - 1) {
					curRun = &sweepRun{runStart: k, peak: k, breakIdx: -1, inRun: true}
				} else if curRun != nil && curRun.inRun && c.High > cs[curRun.peak].High {
					curRun.peak = k
				}
			} else if curRun != nil {
				if curRun.inRun {
					curRun.inRun = false
					if c.High > cs[curRun.peak].High {
						curRun.peak = k
					}
				} else if c.High > cs[curRun.peak].High {
					curRun.peak = k
				}
			}

			if curRun != nil && inC3(curRun.peak) {
				if key, ok := sweptLatestERL(curRun.peak); ok {
					curRun.key = key
					anchor = curRun
					curRun = nil
					challenger = nil
				} else {
					continue
				}
			} else {
				continue
			}
		} else {
			// Perbarui pelacak challenger (rangkaian baru di bawah acuan SL) agar
			// siap mengambil alih jika acuan SL terlewati.
			challengerExtendedHere := false
			if isBull {
				if !bullish(k - 1) {
					challenger = &sweepRun{runStart: k, peak: k, breakIdx: -1, inRun: true}
					challengerExtendedHere = true
				} else if challenger != nil && challenger.inRun {
					if c.High > cs[challenger.peak].High {
						challenger.peak = k
						challengerExtendedHere = true
					}
				}
			} else if challenger != nil && challenger.inRun {
				challenger.inRun = false
				if c.High > cs[challenger.peak].High {
					challenger.peak = k
					challengerExtendedHere = true
				}
			}

			if anchor.breakIdx < 0 && !anchor.retracing {
				if anchor.inRun && isBull {
					if c.High > cs[anchor.peak].High {
						anchor.peak = k
					}
					challenger = nil
				} else if anchor.inRun && !isBull {
					anchor.inRun = false
					if c.High > cs[anchor.peak].High {
						anchor.peak = k
					}
					challenger = nil
				} else if !anchor.inRun && isBull {
					anchor.retracing = true
					if c.High > cs[anchor.peak].High {
						anchor = challenger
						challenger = nil
					}
				} else if c.High > cs[anchor.peak].High {
					// Masih penurunan langsung pasca puncak tanpa rangkaian bullish baru.
					anchor.peak = k
				}
			} else {
				// Acuan SL sudah terbentuk (sedang retrace atau sudah break tapi belum konfirmasi).
				// Hanya pindah jika harga melewati ketat (>) acuan SL.
				if c.High > cs[anchor.peak].High {
					if challenger != nil && challengerExtendedHere && inC3(challenger.peak) {
						anchor = challenger
						challenger = nil
					} else {
						anchor = nil
						challenger = nil
						continue
					}
				}
			}
		}

		// Cek break & konfirmasi untuk anchor aktif pada candle k.
		if anchor == nil || k <= anchor.runStart {
			continue
		}
		openLevel := cs[anchor.runStart].Open
		if c.Close >= openLevel || c.Close >= c.Open {
			continue
		}
		if anchor.breakIdx < 0 {
			anchor.breakIdx = k
		}
		if !inC3(anchor.peak) || !inC3(anchor.breakIdx) || !inC3(k) {
			continue
		}
		cond, key, pkind := bearishKeyCondition(cs, anchor.runStart, anchor.peak, k, false)
		anchor.key, anchor.pendKind = key, pkind
		if cond == CISDKondisi1 || cond == CISDKondisi2 || cond == CISDKondisi3 {
			return &cisdOutcome{
				runStart: anchor.runStart,
				peak:     anchor.peak,
				breakIdx: anchor.breakIdx,
				confirm:  k,
				level:    openLevel,
				cond:     cond,
				key:      key,
			}
		}
	}

	// Belum terkonfirmasi: laporkan status pending dari anchor aktif (atau curRun jika belum ada sapuan).
	if anchor != nil && inC3(anchor.peak) {
		openLevel := cs[anchor.runStart].Open
		o := &cisdOutcome{
			runStart: anchor.runStart,
			peak:     anchor.peak,
			breakIdx: anchor.breakIdx,
			confirm:  -1,
			level:    openLevel,
			key:      anchor.key,
		}
		if anchor.breakIdx < 0 {
			_, key, pkind := bearishKeyCondition(cs, anchor.runStart, anchor.peak, last, false)
			o.key, o.pendingKind, o.waitBreak = key, pkind, true
		} else {
			o.pendingKind, o.waitBreak = anchor.pendKind, false
		}
		return o
	}
	if curRun != nil && inC3(curRun.peak) {
		_, key, pkind := bearishKeyCondition(cs, curRun.runStart, curRun.peak, last, false)
		return &cisdOutcome{
			runStart:    curRun.runStart,
			peak:        curRun.peak,
			breakIdx:    -1,
			confirm:     -1,
			level:       cs[curRun.runStart].Open,
			key:         key,
			pendingKind: pkind,
			waitBreak:   true,
		}
	}
	return nil
}

// detectBearishCISDLegacy mempertahankan perilaku CISD v2.3.0 untuk rollback instan.
func detectBearishCISDLegacy(cs []indicators.Candle, c3Start, c3End time.Time) *cisdOutcome {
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
			if !inC3(o.peak) || !inC3(o.breakIdx) {
				alive = false
				break
			}
			cond, key, pkind := bearishKeyCondition(cs, o.runStart, o.peak, k, true)
			o.key, o.pendingKind, o.waitBreak = key, pkind, false
			if cond == CISDKondisi1 || cond == CISDKondisi2 {
				if !inC3(o.peak) || !inC3(k) || !inC3(o.breakIdx) {
					if !inC3(o.peak) || k == o.breakIdx || !c.Timestamp.Before(c3End) {
						if !inC3(o.peak) || k == o.breakIdx {
							alive = false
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
						alive = false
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
			cond, key, pkind := bearishKeyCondition(cs, o.runStart, o.peak, last, true)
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
func bearishKeyCondition(cs []indicators.Candle, runStart, peak, k int, legacyFTM bool) (CISDCondition, *SwingERL, cisdPendingKind) {
	// Swing high terbaru yang sudah terbentuk sebelum puncak (MidIndex < peak, termasuk RightIndex == peak).
	key := LatestERL(FindERL(cs[:peak+1]), ERLSwingHigh)
	if key == nil {
		return "", nil, pendingNoKey
	}
	if cs[peak].High < key.Level {
		return "", key, pendingNotSwept
	}
	upToK := cs[:k+1]
	swingsUpToK := FindERL(upToK)
	ftm := false
	if legacyFTM {
		for j := key.RightIndex + 1; j <= k; j++ {
			if cs[j].Close > key.Level {
				ftm = true
				break
			}
		}
	} else {
		// Status key level mengikuti aturan key-level-erl.md secara persis: jika swing
		// yang disapu wick sudah digantikan oleh swing puncak sapuan sebelum close di atas
		// levelnya, swing itu berstatus REPLACED (bukan FTM) sehingga sapuan wick tetap
		// berlaku (cisd.md: "Sapuan, Level CISD, dan Stop Loss" poin 1).
		for _, sw := range swingsUpToK {
			if sw.Type == ERLSwingHigh && sw.MidIndex == key.MidIndex {
				ftm = sw.Status == StatusFTM
				break
			}
		}
	}
	if !ftm {
		return CISDKondisi1, key, pendingNone
	}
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
	if swl := LatestERL(swingsUpToK, ERLSwingLow); swl != nil && swl.Status == StatusFTM && swl.InvalidIndex > peak &&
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
