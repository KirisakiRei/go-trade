package ila3

// CISD di LTF. Sumber aturan: "New ILA 3.0/cisd.md" dan "alur-entry.md" §4-§5.
//
// Logika ditulis sekali untuk -CISD (bearish). +CISD (bullish) memakai logika
// yang sama pada candle yang dicerminkan (harga dinegasikan, high<->low ditukar).
//
// Aturan baku cisd.md:
//   - Key level LTF wajib ERL (swing sejenis paling baru sebelum puncak/dasar).
//   - Level CISD = open candle pertama dalam rangkaian (berlaku untuk Model 1, 2, dan 3).
//   - Model 1: swing ERL terbaru VALID dan terkena wick puncak/dasar rangkaian.
//   - Model 2: swing ERL terbaru FTM + ada iFVG terbaru di dalam rangkaian candle.
//   - Model 3: swing ERL terbaru FTM + tanpa iFVG + swing berlawanan terbaru FTM.
//              CISD dan swing berlawanan FTM wajib terpenuhi keduanya.
//   - Konfirmasi wajib close body menembus level CISD (wick tidak dihitung).
//   - Pada New ILA 3.0, CISD harus terkonfirmasi setelah (atau tepat pada close)
//     langkah 2 (SSMT + masuk HTF key level), dan tidak dibatasi quarter/cycle.
//   - Bila HTF key level invalid sebelum CISD terkonfirmasi, pencarian CISD batal.

import (
	"fmt"
	"time"

	"ila-engine/pkg/indicators"
)

// DetectCISDAfter mencari -CISD (DirBearish) atau +CISD (DirBullish) yang
// terkonfirmasi pada index >= readyIdx (dan sebelum validUntil jika non-zero).
// Hanya candle closed yang dievaluasi secara kausal.
func DetectCISDAfter(ltf []indicators.Candle, ltfK, dir string, readyIdx int, validUntil time.Time) *CISD {
	return detectCISDAfter(ltf, ltfK, dir, readyIdx, 1, validUntil, false)
}

// detectFirstCISDAfter mencari CISD pertama (paling awal terkonfirmasi) pada
// index >= readyIdx dengan rangkaian dimulai >= minRunStart. Dipakai evaluator
// agar setiap gelombang (masuk KL -> SSMT -> CISD) berakhir tepat pada CISD
// pertama yang terkonfirmasi.
func detectFirstCISDAfter(ltf []indicators.Candle, ltfK, dir string, readyIdx, minRunStart int, validUntil time.Time) *CISD {
	if minRunStart < 1 {
		minRunStart = 1
	}
	return detectCISDAfter(ltf, ltfK, dir, readyIdx, minRunStart, validUntil, true)
}

func detectCISDAfter(ltf []indicators.Candle, ltfK, dir string, readyIdx, minRunStart int, validUntil time.Time, pickEarliest bool) *CISD {
	bull := dir == DirBullish
	cs := ltf
	if bull {
		cs = mirrorCandles(ltf)
	}
	o := detectBearishCISDAfter(cs, ltf, ltfK, readyIdx, minRunStart, validUntil, pickEarliest)
	if o == nil {
		return nil
	}
	return o.toCISD(ltf, ltfK, dir)
}

type cisdPendingKind uint8

const (
	pendingNone cisdPendingKind = iota
	pendingNoKey
	pendingNotSwept
	pendingWaitIFVG
	pendingWaitModel3
)

type cisdOutcome struct {
	runStart, peak, breakIdx, confirm int
	level                             float64
	model                             CISDModel
	key                               *SwingERL
	pendingKind                       cisdPendingKind
	waitBreak                         bool
}

func detectBearishCISDAfter(cs, orig []indicators.Candle, ltfK string, readyIdx, minRunStart int, validUntil time.Time, pickEarliest bool) *cisdOutcome {
	last := lastClosedIndex(cs)
	if last < 1 || readyIdx < 0 || readyIdx > last {
		return nil
	}
	if minRunStart < 1 {
		minRunStart = 1
	}
	bullish := func(i int) bool { return cs[i].Close > cs[i].Open }

	withinValidity := func(i int) bool {
		if validUntil.IsZero() {
			return true
		}
		return candleEnd(orig[i].Timestamp, ltfK).Before(validUntil)
	}

	var best, pending *cisdOutcome
	for rs := minRunStart; rs <= last; rs++ {
		if !bullish(rs) || bullish(rs-1) {
			continue
		}
		level := cs[rs].Open
		o := &cisdOutcome{
			runStart: rs,
			peak:     rs,
			breakIdx: -1,
			confirm:  -1,
			level:    level,
		}
		alive, inRun, retracing := true, true, false

		for k := rs + 1; k <= last && alive; k++ {
			c := cs[k]
			if o.breakIdx < 0 {
				inRun = inRun && bullish(k)
				if !inRun && bullish(k) {
					retracing = true
				}
				if retracing {
					if c.High > cs[o.peak].High {
						alive = false
						break
					}
				} else if c.High > cs[o.peak].High {
					o.peak = k
				}
				// Konfirmasi break wajib body candle bearish close < open candle bullish pertama.
				if c.Close >= level || c.Close >= c.Open {
					continue
				}
				o.breakIdx = k
			} else {
				// SL tersentuh sebelum konfirmasi -> struktur gugur.
				if c.High > cs[o.peak].High {
					alive = false
					break
				}
				// Retrace di atas level hanya menunda konfirmasi sampai body bearish close di bawah level lagi.
				if c.Close >= level || c.Close >= c.Open {
					continue
				}
			}

			// Evaluasi syarat key level ERL secara kausal hanya pada candle 0..k.
			model, key, pend := evalBearishKeyLevel(cs[:k+1], rs, o.peak)
			if model != "" {
				// Bila terkonfirmasi SEBELUM langkah 2 (readyIdx), CISD ini sudah terjadi
				// sebelum SSMT & masuk key level sehingga tidak boleh dipakai (§5.2).
				if k < readyIdx {
					alive = false
					break
				}
				if !withinValidity(k) {
					alive = false
					break
				}
				o.model, o.key, o.confirm = model, key, k
				if best == nil || (pickEarliest && o.confirm < best.confirm) || (!pickEarliest && o.confirm > best.confirm) {
					cp := *o
					best = &cp
				}
				break
			}
			if k >= readyIdx && withinValidity(k) && pend != pendingNone {
				o.key, o.pendingKind = key, pend
				cp := *o
				pending = &cp
			}
		}

		// Bila rangkaian masih hidup (puncak belum ditembus SL) namun belum ada break body < level,
		// catat sebagai pending menunggu close body bila posisinya sudah >= readyIdx.
		if alive && o.breakIdx < 0 && o.peak >= readyIdx && withinValidity(last) {
			if _, key, pend := evalBearishKeyLevel(cs[:last+1], rs, o.peak); key != nil {
				o.key, o.pendingKind, o.waitBreak = key, pend, true
				cp := *o
				pending = &cp
			}
		}
	}

	if best != nil {
		return best
	}
	return pending
}

// evalBearishKeyLevel mengevaluasi 3 model key level ERL pada cisd.md A1 (kausal: hanya cs[0..k]):
//   - Model 1: swing high terbaru (sebelum puncak) VALID dan terkena wick puncak rangkaian.
//   - Model 2: swing high terbaru FTM + ada iFVG terbaru di rangkaian candle bullish.
//   - Model 3: swing high terbaru FTM + tanpa iFVG + swing low terbaru FTM.
func evalBearishKeyLevel(cs []indicators.Candle, runStart, peak int) (CISDModel, *SwingERL, cisdPendingKind) {
	// Ambil swing high terbaru yang sudah terbentuk pada atau sebelum puncak (RightIndex <= peak).
	// Swing baru yang terbentuk oleh puncak sapuan itu sendiri (RightIndex == peak+1)
	// tidak boleh menghapus status key level yang baru saja disapu.
	key := LatestERL(FindERL(cs[:peak+1]), ERLSwingHigh)
	if key == nil {
		return "", nil, pendingNoKey
	}

	ftm := false
	for j := key.RightIndex + 1; j < len(cs); j++ {
		if cs[j].Close > key.Level {
			ftm = true
			key.Status = StatusFTM
			key.InvalidIndex = j
			key.InvalidTime = cs[j].Timestamp
			break
		}
	}

	if !ftm {
		if cs[peak].High >= key.Level {
			return CISDModel1, key, pendingNone
		}
		return "", key, pendingNotSwept
	}

	// Model 2: ada iFVG terbaru (BISI yang sudah di-close di bawah bottom-nya) di rangkaian bullish.
	fvgs := FindIRL(cs)
	if hasLatestIFVGInRun(fvgs, FVGBISI, runStart, peak) {
		return CISDModel2, key, pendingNone
	}

	// Model 3: tidak ada iFVG di rangkaian, wajib SWL terbaru FTM (close body di bawah SWL).
	swingsAll := FindERL(cs)
	if swl := LatestERL(swingsAll, ERLSwingLow); swl != nil && swl.Status == StatusFTM && swl.InvalidIndex >= peak {
		return CISDModel3, key, pendingNone
	}
	return "", key, pendingWaitModel3
}

// hasLatestIFVGInRun memeriksa apakah BISI terbaru (untuk -CISD) terbentuk di dalam
// rangkaian bullish [runStart..peak] dan sudah menjadi iFVG.
func hasLatestIFVGInRun(fvgs []FVG, typ FVGType, runStart, peak int) bool {
	latest := LatestIRL(fvgs, typ)
	if latest == nil || latest.Status != StatusIFVG {
		return false
	}
	return latest.Candle2Index >= runStart && latest.Candle2Index <= peak
}

func (o *cisdOutcome) toCISD(orig []indicators.Candle, ltfK, dir string) *CISD {
	sign := 1.0
	tag := "-CISD"
	if dir == DirBullish {
		sign = -1.0
		tag = "+CISD"
	}
	level := sign * o.level
	sl := orig[o.peak].High
	if dir == DirBullish {
		sl = orig[o.peak].Low
	}

	out := &CISD{
		Direction: dir,
		Model:     o.model,
		Level:     level,
		RefCandle: orig[o.runStart],
		ExtremeSL: sl,
	}
	if o.key != nil {
		k := *o.key
		k.Level = sign * k.Level
		if dir == DirBullish {
			if k.Type == ERLSwingHigh {
				k.Type = ERLSwingLow
			} else {
				k.Type = ERLSwingHigh
			}
		}
		out.KeyLevel = &k
	}
	if o.breakIdx >= 0 {
		out.BreakCandle = orig[o.breakIdx]
	}

	if o.confirm >= 0 {
		out.Detected = true
		out.ConfirmIndex = o.confirm
		out.ConfirmCandle = orig[o.confirm]
		out.ConfirmTime = candleEnd(orig[o.confirm].Timestamp, ltfK)
		out.EntryPrice = orig[o.confirm].Close
		out.Details = fmt.Sprintf("%s terkonfirmasi (%s), level %s, entry %s (%s)",
			tag, cisdModelLabel(o.model), formatVal(level), formatVal(out.EntryPrice),
			formatNYTime(orig[o.confirm].Timestamp))
		return out
	}

	if o.waitBreak {
		out.Details = fmt.Sprintf("Menunggu close body %s menembus level CISD %s.", tag, formatVal(level))
		return out
	}

	switch o.pendingKind {
	case pendingNotSwept:
		out.Details = fmt.Sprintf("Swing ERL LTF belum tersapu wick, menunggu sapuan untuk %s.", tag)
	case pendingWaitModel3:
		out.Details = fmt.Sprintf("Swing ERL LTF FTM tanpa iFVG, menunggu swing berlawanan FTM (CISD model 3) untuk %s.", tag)
	default:
		out.Details = fmt.Sprintf("Menunggu syarat key level ERL LTF untuk %s.", tag)
	}
	return out
}

func cisdModelLabel(m CISDModel) string {
	switch m {
	case CISDModel1:
		return "CISD model 1"
	case CISDModel2:
		return "CISD model 2"
	case CISDModel3:
		return "CISD model 3"
	default:
		return string(m)
	}
}

func mirrorCandles(cs []indicators.Candle) []indicators.Candle {
	out := make([]indicators.Candle, len(cs))
	for i, c := range cs {
		out[i] = indicators.Candle{
			Timestamp: c.Timestamp,
			Open:      -c.Open,
			High:      -c.Low,
			Low:       -c.High,
			Close:     -c.Close,
			Volume:    c.Volume,
			IsClosed:  c.IsClosed,
		}
	}
	return out
}

func lastClosedIndex(cs []indicators.Candle) int {
	for i := len(cs) - 1; i >= 0; i-- {
		if cs[i].IsClosed {
			return i
		}
	}
	return -1
}
