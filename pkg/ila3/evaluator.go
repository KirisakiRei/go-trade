package ila3

// Orkestrator alur entry New ILA 3.0 (Quarterly Theory + SSMT + CISD).
// Sumber aturan: "New ILA 3.0/alur-entry.md" dan "New ILA 3.0/quarterly-theory.md".
//
// Alur lengkap:
//   1. Time cycle ditentukan dari pasangan HTF -> LTF.
//   2. HTF key level (ERL atau IRL) yang valid menentukan arah (SIBI/SWH = sell, BISI/SWL = buy).
//   3. Dua syarat dengan urutan bebas:
//      (a) Candle LTF masuk area HTF key level (wick/body) -> q_masuk dari open candle LTF.
//      (b) SSMT di dalam cycle (pasangan berurutan Q1-Q2/Q2-Q3/Q3-Q4 sesuai tabel q_masuk,
//          sah segera saat harga pada quarter baru menembus strictly level swing quarter
//          sebelumnya — Opsi 1A — termasuk saat candle LTF masih berjalan, HTF KL masih valid).
//   4. LTF CISD (cisd.md, wajib ERL, Model 1/2/3, close body tembus open pertama) terbentuk
//      setelah langkah 3. Tidak dibatasi quarter atau cycle.
//      Bila HTF key level invalid (FTM, iFVG, atau digantikan) sebelum CISD terkonfirmasi,
//      pencarian CISD langsung batal.
//   5. Entry = close candle konfirmasi, SL = puncak/dasar rangkaian, Target = RR 1:2.

import (
	"fmt"
	"math"
	"time"

	"ila-engine/pkg/indicators"
)

// Evaluator mengevaluasi satu pasangan HTF -> LTF New ILA 3.0 (stateless).
type Evaluator struct{}

func NewEvaluator() *Evaluator { return &Evaluator{} }

type htfCandidate struct {
	kind         KeyLevelKind
	name         string
	dir          string
	status       KeyLevelStatus
	fvg          *FVG
	sw           *SwingERL
	formedTime   time.Time
	invalidTime  time.Time
	touchesKL    func(indicators.Candle) bool
	levelSummary string
}

type candOutcome struct {
	rank       int
	status     string
	cand       htfCandidate
	firstTouch *klTouch
	ssmt       *SSMT
	cisd       *CISD
	note       string
}

const (
	rankNone = iota
	rankWaitKL
	rankInvalidAfterSSMT
	rankWaitSSMT
	rankWaitCISD
	rankReady
)

// EvaluateILA3 menjalankan evaluasi penuh metode New ILA 3.0.
func (e *Evaluator) EvaluateILA3(htf, ltf []indicators.Candle, htfName, ltfName, symbol string) *ILA3Setup {
	s := &ILA3Setup{
		Symbol:             symbol,
		HTF:                htfName,
		LTF:                ltfName,
		Bias:               DirNeutral,
		Status:             StatusWaitHTFKeyLevel,
		LastClosedLTFIndex: lastClosedIndex(ltf),
		EvaluatedAt:        time.Now().UTC(),
	}
	wait := func(msg string) *ILA3Setup {
		s.NextAction, s.Summary = "⏳ "+msg, msg
		return s
	}

	cycle, ok := CycleForHTF(htfName)
	if !ok {
		return wait(fmt.Sprintf("HTF %s tidak ada di tabel time cycle New ILA 3.0, LTF tidak boleh ditebak.", htfName))
	}
	s.Cycle = string(cycle)
	htfK, _ := ParseTimeframe(htfName)
	ltfK, ok := ParseTimeframe(ltfName)
	if !ok || ltfK != CycleSpec[cycle][1] {
		return wait(fmt.Sprintf("LTF %s tidak sesuai pasangan %s cycle %s (seharusnya %s).", ltfName, htfName, cycle, CycleSpec[cycle][1]))
	}

	if s.LastClosedLTFIndex < 2 {
		return wait(fmt.Sprintf("Data candle LTF %s belum cukup untuk evaluasi New ILA 3.0.", ltfName))
	}
	s.QuarterInfo = FormatQuarterInfo(cycle, ltf[s.LastClosedLTFIndex].Timestamp)

	cands := buildHTFCandidates(htf, htfK)
	if len(cands) == 0 {
		return wait(fmt.Sprintf("Belum ada key level (ERL/IRL) terbentuk di %s.", htfName))
	}

	var best candOutcome
	hasBullActive, hasBearActive := false, false
	for _, c := range cands {
		o := evaluateCandidate(c, ltf, s.LastClosedLTFIndex, cycle, ltfK, htfName, ltfName)
		if o.rank >= rankWaitCISD {
			if c.dir == DirBullish {
				hasBullActive = true
			} else if c.dir == DirBearish {
				hasBearActive = true
			}
		}
		if o.rank > best.rank || (o.rank == best.rank && o.rank == rankReady && o.cisd != nil && best.cisd != nil && o.cisd.ConfirmIndex > best.cisd.ConfirmIndex) {
			best = o
		}
	}

	if best.rank == rankNone {
		return wait(fmt.Sprintf("Belum ada key level valid (ERL/IRL) di %s.", htfName))
	}

	if hasBullActive && hasBearActive && best.rank >= rankWaitCISD {
		return wait(fmt.Sprintf("Konflik arah pada %s (%s): setup bearish dan bullish sama-sama aktif, tidak memaksa entry.", htfName, CycleDisplayLabel(cycle)))
	}

	s.Bias = best.cand.dir
	s.Status = best.status
	s.SSMT = best.ssmt
	if best.ssmt != nil {
		s.SSMTResult = best.ssmt.Label
	}
	s.CISD = best.cisd
	s.HTFContext = &HTFKeyLevelContext{
		Detected:  best.firstTouch != nil,
		Kind:      best.cand.kind,
		Name:      best.cand.name,
		Direction: best.cand.dir,
		FVG:       best.cand.fvg,
		Swing:     best.cand.sw,
		Details:   fmt.Sprintf("%s %s (%s): %s", best.cand.name, htfName, best.cand.status, best.cand.levelSummary),
	}
	if best.firstTouch != nil {
		s.HTFContext.EnterQuarter = best.firstTouch.qw.Quarter
		s.HTFContext.EnterTime = best.firstTouch.openTime
		s.HTFContext.EnterCandle = best.firstTouch.candle
	}

	switch best.status {
	case StatusReady:
		planPosition(s)
		s.NextAction = "🎯 SIAP EKSEKUSI: " + best.cisd.Details
		s.Summary = fmt.Sprintf("💎 SETUP NEW ILA 3.0 (%s ➡️ %s, %s): %s | %s | Entry=%s SL=%s TP=%s (RR 1:%.0f)",
			htfName, ltfName, s.QuarterInfo, s.SSMTResult, best.cisd.Details,
			formatVal(s.EntryPrice), formatVal(s.StopLoss), formatVal(s.TakeProfit), s.RiskReward)

	case StatusWaitLTFCISD:
		s.NextAction = fmt.Sprintf("⏳ %s terkonfirmasi, menunggu CISD di %s.", s.SSMTResult, ltfName)
		if best.cisd != nil && best.cisd.Details != "" {
			s.NextAction += " " + best.cisd.Details
		}
		s.Summary = fmt.Sprintf("%s | %s", s.QuarterInfo, s.NextAction)

	case StatusWaitSSMT:
		s.NextAction = "⏳ " + best.note
		s.Summary = fmt.Sprintf("%s | %s", s.QuarterInfo, best.note)

	case StatusInvalid:
		s.NextAction = "🛑 " + best.note
		s.Summary = fmt.Sprintf("%s | %s", s.QuarterInfo, best.note)

	default:
		s.NextAction = "⏳ " + best.note
		s.Summary = fmt.Sprintf("%s | %s", s.QuarterInfo, best.note)
	}

	return s
}

func buildHTFCandidates(htf []indicators.Candle, htfK string) []htfCandidate {
	var out []htfCandidate
	fvgs, swings := FindIRL(htf), FindERL(htf)

	for _, t := range []FVGType{FVGSIBI, FVGBISI} {
		f := LatestIRL(fvgs, t)
		if f == nil {
			continue
		}
		fCopy := *f
		dir := DirBullish
		touchFn := func(c indicators.Candle) bool { return c.Low <= fCopy.Top }
		if t == FVGSIBI {
			dir = DirBearish
			touchFn = func(c indicators.Candle) bool { return c.High >= fCopy.Bottom }
		}
		var invT time.Time
		if fCopy.InvalidIndex >= 0 && fCopy.InvalidIndex < len(htf) {
			invT = candleEnd(htf[fCopy.InvalidIndex].Timestamp, htfK)
		}
		out = append(out, htfCandidate{
			kind:         KeyLevelIRL,
			name:         string(t),
			dir:          dir,
			status:       fCopy.Status,
			fvg:          &fCopy,
			formedTime:   candleEnd(fCopy.Candle3Time, htfK),
			invalidTime:  invT,
			touchesKL:    touchFn,
			levelSummary: fmt.Sprintf("zona %s–%s", formatVal(fCopy.Bottom), formatVal(fCopy.Top)),
		})
	}

	for _, t := range []ERLType{ERLSwingHigh, ERLSwingLow} {
		sw := LatestERL(swings, t)
		if sw == nil {
			continue
		}
		swCopy := *sw
		dir, name := DirBullish, "Swing Low"
		touchFn := func(c indicators.Candle) bool { return c.Low <= swCopy.Level }
		if t == ERLSwingHigh {
			dir, name = DirBearish, "Swing High"
			touchFn = func(c indicators.Candle) bool { return c.High >= swCopy.Level }
		}
		var invT time.Time
		if swCopy.InvalidIndex >= 0 && swCopy.InvalidIndex < len(htf) {
			invT = candleEnd(htf[swCopy.InvalidIndex].Timestamp, htfK)
		}
		out = append(out, htfCandidate{
			kind:         KeyLevelERL,
			name:         name,
			dir:          dir,
			status:       swCopy.Status,
			sw:           &swCopy,
			formedTime:   candleEnd(htf[swCopy.RightIndex].Timestamp, htfK),
			invalidTime:  invT,
			touchesKL:    touchFn,
			levelSummary: fmt.Sprintf("level %s", formatVal(swCopy.Level)),
		})
	}

	return out
}

func evaluateCandidate(
	c htfCandidate,
	ltf []indicators.Candle,
	lastClosed int,
	cycle TimeCycle,
	ltfK string,
	htfName, ltfName string,
) candOutcome {
	touches := collectKLTouches(ltf, lastClosed, cycle, ltfK, c.formedTime, c.invalidTime, c.touchesKL)

	// Evaluasi bergelombang (alur-entry.md & quarterly-theory.md §5.2):
	// Setiap gelombang mengikuti urutan masuk HTF key level -> SSMT -> CISD.
	// Begitu satu CISD terkonfirmasi di bar k, gelombang itu berakhir dan tidak
	// ada CISD searah berikutnya yang boleh dipakai sampai harga kembali masuk
	// area HTF key level (idx > k) dan terbentuk SSMT baru (ConfirmIndex > k).
	afterIdx := -1
	usedPairs := make(map[ssmtPairKey]bool)
	var validUntil time.Time
	if c.status != StatusValid {
		validUntil = c.invalidTime
	}

	for {
		var waveTouches []klTouch
		for _, t := range touches {
			if t.idx > afterIdx {
				waveTouches = append(waveTouches, t)
			}
		}

		matches := detectSSMTMatchesFrom(
			ltf, lastClosed, cycle, ltfK, c.dir,
			c.formedTime, c.invalidTime, waveTouches,
			afterIdx, usedPairs,
		)

		if len(matches) == 0 {
			// Tidak ada SSMT baru pada gelombang ini.
			if c.status != StatusValid {
				return candOutcome{rank: rankNone}
			}
			if len(waveTouches) > 0 {
				latestTouch := waveTouches[len(waveTouches)-1]
				note := fmt.Sprintf("Harga masuk area %s %s (%s) di %s — asumsi manipulasi, menunggu SSMT %s.",
					c.name, htfName, c.levelSummary, latestTouch.qw.Quarter, formatAllowedPairs(latestTouch.qw.Quarter))
				if afterIdx >= 0 {
					note = fmt.Sprintf("Setelah CISD sebelumnya, harga kembali masuk area %s %s (%s) di %s — menunggu SSMT baru %s.",
						c.name, htfName, c.levelSummary, latestTouch.qw.Quarter, formatAllowedPairs(latestTouch.qw.Quarter))
				}
				if !latestTouch.inCycle {
					note = fmt.Sprintf("Harga masuk area %s %s (%s) di luar cycle Quarterly Theory, menunggu SSMT di dalam cycle.",
						c.name, htfName, c.levelSummary)
				}
				return candOutcome{
					rank:       rankWaitSSMT,
					status:     StatusWaitSSMT,
					cand:       c,
					firstTouch: &latestTouch,
					note:       note,
				}
			}
			note := fmt.Sprintf("Key level %s %s (%s) valid, menunggu harga masuk area key level & SSMT.", c.name, htfName, c.levelSummary)
			if afterIdx >= 0 {
				note = fmt.Sprintf("CISD sebelumnya sudah terkonfirmasi; menunggu harga kembali masuk area %s %s (%s) dan SSMT baru.", c.name, htfName, c.levelSummary)
			}
			return candOutcome{
				rank:   rankWaitKL,
				status: StatusWaitHTFKeyLevel,
				cand:   c,
				note:   note,
			}
		}

		earliestReady := matches[0].readyIdx
		minRunStart := 1
		if afterIdx >= 0 {
			minRunStart = afterIdx + 1
		}
		cisd := detectFirstCISDAfter(ltf, ltfK, c.dir, earliestReady, minRunStart, validUntil)
		if cisd == nil || !cisd.Detected {
			// RnD 2A: HTF key level invalid sebelum CISD gelombang ini terkonfirmasi -> batal.
			if c.status != StatusValid {
				lastMatch := matches[len(matches)-1]
				return candOutcome{
					rank:       rankInvalidAfterSSMT,
					status:     StatusInvalid,
					cand:       c,
					firstTouch: &lastMatch.touch,
					ssmt:       &lastMatch.ssmt,
					note: fmt.Sprintf("HTF %s %s menjadi %s sebelum CISD terkonfirmasi, pencarian CISD batal.",
						c.name, htfName, c.status),
				}
			}
			// Belum ada CISD terkonfirmasi -> pakai SSMT terakhir gelombang ini, tanpa batas waktu (RnD 3A).
			latest := matches[len(matches)-1]
			return candOutcome{
				rank:       rankWaitCISD,
				status:     StatusWaitLTFCISD,
				cand:       c,
				firstTouch: &latest.touch,
				ssmt:       &latest.ssmt,
				cisd:       cisd,
				note:       fmt.Sprintf("%s terpenuhi, menunggu CISD di %s.", latest.ssmt.Label, ltfName),
			}
		}

		// CISD gelombang ini terkonfirmasi pada cisd.ConfirmIndex; kaitkan dengan
		// SSMT terakhir gelombang ini yang readyIdx <= cisd.ConfirmIndex.
		chosen := matches[0]
		for _, m := range matches {
			if m.readyIdx <= cisd.ConfirmIndex {
				chosen = m
				usedPairs[ssmtPairKey{cycleUnix: m.ssmt.CycleStart.Unix(), pair: m.ssmt.Pair}] = true
			}
		}

		// Bila CISD terkonfirmasi tepat pada candle closed terakhir (dan HTF KL masih valid),
		// langsung terbitkan READY_TO_ENTRY.
		if c.status == StatusValid && cisd.ConfirmIndex == lastClosed {
			return candOutcome{
				rank:       rankReady,
				status:     StatusReady,
				cand:       c,
				firstTouch: &chosen.touch,
				ssmt:       &chosen.ssmt,
				cisd:       cisd,
			}
		}

		// CISD gelombang ini sudah berlalu di bar sebelumnya (cisd.ConfirmIndex < lastClosed):
		// tutup gelombang ini dan wajib ulang dari awal (masuk HTF KL baru -> SSMT baru -> CISD).
		if cisd.ConfirmIndex <= afterIdx {
			// Guard defensif agar loop selalu maju monoton.
			break
		}
		afterIdx = cisd.ConfirmIndex
	}

	return candOutcome{rank: rankNone}
}

func planPosition(s *ILA3Setup) {
	if s.CISD == nil || !s.CISD.Detected {
		return
	}
	entry := s.CISD.EntryPrice
	sl := s.CISD.ExtremeSL
	risk := math.Abs(entry - sl)
	if risk <= 0 {
		return
	}
	s.EntryPrice = entry
	s.StopLoss = sl
	if s.Bias == DirBearish {
		s.TakeProfit = entry - 2*risk
	} else {
		s.TakeProfit = entry + 2*risk
	}
	s.RiskReward = 2.0
	s.PassedMinRR = true
}

func formatAllowedPairs(q Quarter) string {
	pairs := allowedSSMTPairs(q)
	if len(pairs) == 0 {
		return ""
	}
	if len(pairs) == 1 {
		return string(pairs[0])
	}
	return fmt.Sprintf("%s atau %s", pairs[0], pairs[1])
}

func formatNYTime(t time.Time) string {
	return t.In(nyLocation).Format("02 Jan 15:04 NY")
}

func formatVal(v float64) string {
	if math.Abs(v) < 50 {
		return fmt.Sprintf("%.5f", v)
	}
	return fmt.Sprintf("%.2f", v)
}
