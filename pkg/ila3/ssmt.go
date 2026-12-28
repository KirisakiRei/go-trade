package ila3

// Deteksi sentuhan area HTF Key Level & SSMT (Quarterly Theory).
// Sumber aturan: "New ILA 3.0/quarterly-theory.md" §3-§5 & "alur-entry.md" §1-§2.
//
// Aturan kunci (termasuk klarifikasi RnD):
//   - High/Low quarter sebelumnya = swing high tertinggi / swing low terendah 3-candle closed di LTF.
//     Quarter swing ditentukan oleh waktu open candle tengah (MidTime).
//   - SSMT langsung sah sejak satu candle LTF pada quarter lebih baru menembus strictly
//     (> high / < low, bukan ==) level swing quarter sebelumnya dengan wick atau body,
//     meskipun candle LTF tersebut masih berjalan (Opsi 1A). Tidak menunggu swing 3-candle
//     terbentuk pada quarter lebih baru.
//   - Hanya pasangan berurutan di cycle yang sama: Q1-Q2, Q2-Q3, Q3-Q4 (Q4->Q1 lintas cycle ditolak).
//   - Quarter masuk area HTF key level (q_masuk) ditentukan dari waktu open candle LTF
//     yang menyentuh area key level dengan wick atau body (Opsi 4A).
//   - Tabel pasangan SSMT menurut q_masuk:
//       Q1 -> [Q1-Q2], Q2 -> [Q1-Q2, Q2-Q3], Q3 -> [Q2-Q3, Q3-Q4], Q4 -> [Q3-Q4].
//   - Urutan masuk key level dan SSMT bebas; syarat terpenuhi di max(enterIdx, ssmtConfirmIdx).
//   - HTF key level harus masih valid saat SSMT terjadi (dan sampai CISD terkonfirmasi).
//   - Bila ada beberapa SSMT sebelum CISD terkonfirmasi, dipakai SSMT terakhir.

import (
	"fmt"
	"sort"
	"time"

	"ila-engine/pkg/indicators"
)

// klTouch mencatat satu candle LTF yang menyentuh area HTF key level.
type klTouch struct {
	idx       int
	openTime  time.Time
	closeTime time.Time
	candle    indicators.Candle
	inCycle   bool
	qw        QuarterWindow
}

// ssmtMatch memasangkan satu SSMT terkonfirmasi dengan sentuhan area HTF KL yang
// mengizinkannya pada cycle yang sama.
type ssmtMatch struct {
	ssmt      SSMT
	touch     klTouch
	readyIdx  int       // max(ssmt.ConfirmIndex, touch.idx)
	readyTime time.Time // waktu close candle LTF di readyIdx
}

// allowedSSMTPairs mengembalikan pasangan SSMT yang diizinkan untuk q_masuk (§4.3).
func allowedSSMTPairs(q Quarter) []SSMTPair {
	switch q {
	case QuarterQ1:
		return []SSMTPair{SSMTPairQ1Q2}
	case QuarterQ2:
		return []SSMTPair{SSMTPairQ1Q2, SSMTPairQ2Q3}
	case QuarterQ3:
		return []SSMTPair{SSMTPairQ2Q3, SSMTPairQ3Q4}
	case QuarterQ4:
		return []SSMTPair{SSMTPairQ3Q4}
	default:
		return nil
	}
}

func pairAllowedForQuarter(q Quarter, pair SSMTPair) bool {
	for _, p := range allowedSSMTPairs(q) {
		if p == pair {
			return true
		}
	}
	return false
}

func prevQuarterOf(q Quarter) (Quarter, SSMTPair, bool) {
	switch q {
	case QuarterQ2:
		return QuarterQ1, SSMTPairQ1Q2, true
	case QuarterQ3:
		return QuarterQ2, SSMTPairQ2Q3, true
	case QuarterQ4:
		return QuarterQ3, SSMTPairQ3Q4, true
	default:
		return "", "", false
	}
}

// collectKLTouches mengumpulkan semua candle LTF (termasuk running terakhir) yang masuk
// area HTF key level (wick atau body) setelah key level HTF terbentuk dan sebelum invalid.
func collectKLTouches(
	ltf []indicators.Candle,
	lastClosed int,
	cycle TimeCycle,
	ltfK string,
	klFormedTime time.Time,
	klInvalidTime time.Time,
	touchesKL func(indicators.Candle) bool,
) []klTouch {
	if lastClosed < 0 || len(ltf) == 0 {
		return nil
	}
	var out []klTouch
	for i := 0; i < len(ltf); i++ {
		c := ltf[i]
		// Hanya izinkan candle closed atau candle running paling akhir (bukan candle unclosed di tengah).
		if !c.IsClosed && i != len(ltf)-1 {
			continue
		}
		if c.Timestamp.Before(klFormedTime) {
			continue
		}
		touchT := c.Timestamp
		if c.IsClosed {
			touchT = candleEnd(c.Timestamp, ltfK)
		}
		if !klInvalidTime.IsZero() && !touchT.Before(klInvalidTime) {
			break
		}
		if !touchesKL(c) {
			continue
		}
		qw, in := QuarterWindowAt(cycle, c.Timestamp)
		out = append(out, klTouch{
			idx:       i,
			openTime:  c.Timestamp,
			closeTime: touchT,
			candle:    c,
			inCycle:   in,
			qw:        qw,
		})
	}
	return out
}

// ssmtPairKey mengidentifikasi pasangan quarter SSMT unik pada satu cycle.
type ssmtPairKey struct {
	cycleUnix int64
	pair      SSMTPair
}

// detectSSMTMatches mencari seluruh pasangan (SSMT + sentuhan HTF KL) yang sah
// secara kausal di LTF menurut RnD Opsi 1A, diurutkan naik menurut ReadyIdx lalu ConfirmIndex.
func detectSSMTMatches(
	ltf []indicators.Candle,
	lastClosed int,
	cycle TimeCycle,
	ltfK string,
	dir string,
	klFormedTime time.Time,
	klInvalidTime time.Time,
	touches []klTouch,
) []ssmtMatch {
	return detectSSMTMatchesFrom(ltf, lastClosed, cycle, ltfK, dir, klFormedTime, klInvalidTime, touches, -1, nil)
}

// detectSSMTMatchesFrom membatasi pencarian SSMT baru hanya pada bar LTF dengan
// index > afterIdx (digunakan untuk mengulang siklus pasca-CISD) dan mengecualikan
// pasangan SSMT yang sudah terpakai pada gelombang CISD sebelumnya.
func detectSSMTMatchesFrom(
	ltf []indicators.Candle,
	lastClosed int,
	cycle TimeCycle,
	ltfK string,
	dir string,
	klFormedTime time.Time,
	klInvalidTime time.Time,
	touches []klTouch,
	afterIdx int,
	usedPairs map[ssmtPairKey]bool,
) []ssmtMatch {
	if lastClosed < 2 || len(touches) == 0 {
		return nil
	}

	wantType := ERLSwingHigh
	if dir == DirBullish {
		wantType = ERLSwingLow
	}

	// High/Low quarter sebelumnya tetap mengacu pada swing 3-candle terkonfirmasi (§3).
	swings := FindERL(ltf[:lastClosed+1])

	type qKey struct {
		cycleUnix int64
		q         Quarter
	}
	swingsByQ := make(map[qKey][]SwingERL)
	for _, sw := range swings {
		if sw.Type != wantType {
			continue
		}
		qw, in := QuarterWindowAt(cycle, sw.MidTime)
		if !in {
			continue
		}
		k := qKey{cycleUnix: qw.CycleStart.Unix(), q: qw.Quarter}
		swingsByQ[k] = append(swingsByQ[k], sw)
	}

	seenPair := make(map[ssmtPairKey]bool)
	var matches []ssmtMatch

	// RnD Opsi 1A: pada quarter lebih baru, SSMT langsung sah sejak satu candle LTF
	// (termasuk running terakhir) menembus strictly (> / <, bukan ==) level swing
	// quarter sebelumnya dengan wick atau body.
	startIdx := 0
	if afterIdx+1 > startIdx {
		startIdx = afterIdx + 1
	}
	for i := startIdx; i < len(ltf); i++ {
		c := ltf[i]
		if !c.IsClosed && i != len(ltf)-1 {
			continue
		}
		qw, in := QuarterWindowAt(cycle, c.Timestamp)
		if !in {
			continue
		}
		prevQ, pair, ok := prevQuarterOf(qw.Quarter)
		if !ok {
			continue
		}
		pk := ssmtPairKey{cycleUnix: qw.CycleStart.Unix(), pair: pair}
		if seenPair[pk] || (usedPairs != nil && usedPairs[pk]) {
			continue
		}

		confirmTime := c.Timestamp
		if c.IsClosed {
			confirmTime = candleEnd(c.Timestamp, ltfK)
		}
		if confirmTime.Before(klFormedTime) {
			continue
		}
		// HTF key level wajib masih valid saat SSMT terjadi (§4.2).
		if !klInvalidTime.IsZero() && !confirmTime.Before(klInvalidTime) {
			continue
		}

		// Cari high/low quarter sebelumnya di cycle yang sama yang sudah terkonfirmasi
		// pada atau sebelum candle penembus quarter baru.
		prevList := swingsByQ[qKey{cycleUnix: qw.CycleStart.Unix(), q: prevQ}]
		var prevExtreme *SwingERL
		for idx := range prevList {
			ps := prevList[idx]
			if ps.RightIndex > i {
				continue
			}
			if prevExtreme == nil {
				cp := ps
				prevExtreme = &cp
				continue
			}
			if dir == DirBearish && ps.Level > prevExtreme.Level {
				cp := ps
				prevExtreme = &cp
			} else if dir == DirBullish && ps.Level < prevExtreme.Level {
				cp := ps
				prevExtreme = &cp
			}
		}
		if prevExtreme == nil {
			continue
		}

		breakLevel := c.High
		broke := false
		if dir == DirBearish {
			broke = c.High > prevExtreme.Level
		} else {
			breakLevel = c.Low
			broke = c.Low < prevExtreme.Level
		}
		if !broke {
			continue
		}

		// Cari sentuhan KL paling awal pada cycle yang sama yang mengizinkan pasangan ini (§4.3).
		// Urutan sentuhan KL dan SSMT bebas (§5.1).
		var matchedTouch *klTouch
		for ti := range touches {
			t := touches[ti]
			if !t.inCycle || !t.qw.CycleStart.Equal(qw.CycleStart) {
				continue
			}
			if !pairAllowedForQuarter(t.qw.Quarter, pair) {
				continue
			}
			cp := t
			matchedTouch = &cp
			break
		}
		if matchedTouch == nil {
			continue
		}

		readyIdx := i
		if matchedTouch.idx > readyIdx {
			readyIdx = matchedTouch.idx
		}
		readyTime := ltf[readyIdx].Timestamp
		if ltf[readyIdx].IsClosed {
			readyTime = candleEnd(ltf[readyIdx].Timestamp, ltfK)
		}
		if !klInvalidTime.IsZero() && !readyTime.Before(klInvalidTime) {
			continue
		}

		seenPair[pk] = true

		sideWord := "High"
		cmpOp := ">"
		if dir == DirBullish {
			sideWord = "Low"
			cmpOp = "<"
		}
		label := fmt.Sprintf("%s Cycle SSMT %s (%s %s %s %s)",
			CycleDisplayLabel(cycle), pair, sideWord, formatVal(breakLevel), cmpOp, formatVal(prevExtreme.Level))

		currBreak := SwingERL{
			Type:         wantType,
			Level:        breakLevel,
			LeftIndex:    i,
			MidIndex:     i,
			RightIndex:   i,
			MidTime:      c.Timestamp,
			RightTime:    c.Timestamp,
			Status:       StatusValid,
			InvalidIndex: -1,
		}

		matches = append(matches, ssmtMatch{
			ssmt: SSMT{
				Cycle:        cycle,
				CycleStart:   qw.CycleStart,
				Pair:         pair,
				Direction:    dir,
				PrevQuarter:  prevQ,
				CurrQuarter:  qw.Quarter,
				PrevSwing:    *prevExtreme,
				CurrSwing:    currBreak,
				ConfirmIndex: i,
				ConfirmTime:  confirmTime,
				Label:        label,
			},
			touch:     *matchedTouch,
			readyIdx:  readyIdx,
			readyTime: readyTime,
		})
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].readyIdx != matches[j].readyIdx {
			return matches[i].readyIdx < matches[j].readyIdx
		}
		return matches[i].ssmt.ConfirmIndex < matches[j].ssmt.ConfirmIndex
	})

	return matches
}
