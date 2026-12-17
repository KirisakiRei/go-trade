package ila

// C2 closure pada key level IRL (SIBI / BISI). Sumber aturan: "New ILA 2.0/c2-closure-irl.md" A1-A5, B1-B5.

import (
	"fmt"

	"ila-engine/pkg/indicators"
)

// C2Status adalah status C2 closure pada satu key level.
type C2Status string

const (
	C2None    C2Status = "BELUM_ADA_C2"
	C2Active  C2Status = "C2_AKTIF"
	C2Invalid C2Status = "KEY_LEVEL_INVALID"
)

// C2Result adalah hasil evaluasi C2 closure pada satu key level.
type C2Result struct {
	Status C2Status `json:"status"`
	// C2Index = indeks candle C2 aktif, -1 bila tidak ada.
	C2Index int `json:"c2_index"`
	// Reference = level acuan terakhir (high/low 1 candle sebelumnya).
	Reference float64 `json:"reference"`
	// RunningTouch: candle terakhir masih berjalan dan sudah menyentuh key level & acuan (calon C2, belum final).
	RunningTouch bool `json:"running_touch"`
	// InvalidIndex = indeks candle yang membuat key level invalid, -1 bila tidak.
	InvalidIndex int    `json:"invalid_index"`
	Detail       string `json:"detail"`
	// SwitchedToERL: evaluasi IRL beralih ke swing high/low yang dibentuk C2 aktif (c2-closure-irl.md A4/B4).
	SwitchedToERL bool `json:"switched_to_erl,omitempty"`
	// SwitchedFromC2Index: indeks candle C2 saat transisi IRL -> ERL terjadi, -1 bila tidak beralih.
	SwitchedFromC2Index int `json:"switched_from_c2_index,omitempty"`
	// EffectiveSwing: swing ERL aktif hasil transisi C2 menjadi swing baru (ERL A4/B4 atau IRL A4/B4).
	EffectiveSwing *SwingERL `json:"effective_swing,omitempty"`
}

// EvaluateC2IRL mengevaluasi C2 closure pada FVG hasil FindIRL (dengan candle yang sama).
func EvaluateC2IRL(fvg FVG, candles []indicators.Candle) C2Result {
	replacedAt := -1
	if fvg.Status == StatusReplaced {
		replacedAt = fvg.InvalidIndex
	}
	sibi := fvg.Type == FVGSIBI
	prev := candles[fvg.Candle3Index]
	res := C2Result{
		Status:       C2None,
		C2Index:      -1,
		Reference:    prevExtreme(prev, sibi),
		InvalidIndex: -1,
	}

	for i := fvg.Candle3Index + 1; i < len(candles); i++ {
		c := candles[i]
		ref := prevExtreme(prev, sibi)
		res.Reference = ref

		if !c.IsClosed {
			res.RunningTouch = (sibi && c.High >= fvg.Bottom && c.High >= ref) ||
				(!sibi && c.Low <= fvg.Top && c.Low <= ref)
			break
		}
		// Urutan 1: candle ini = candle 3 FVG sejenis baru.
		if i == replacedAt {
			return c2Invalid(res, i, fmt.Sprintf("%s digantikan %s baru (bukan iFVG)", fvg.Type, fvg.Type))
		}
		// Urutan 2: close di luar batas zona -> iFVG.
		if (sibi && c.Close > fvg.Top) || (!sibi && c.Close < fvg.Bottom) {
			return c2Invalid(res, i, fmt.Sprintf("%s invalid (iFVG): close %s di luar batas zona", fvg.Type, formatILAVal(c.Close)))
		}
		// A4/B4: C2 aktif adalah candle sebelumnya (i-1) dan candle ini menjadikannya swing high/low.
		if res.Status == C2Active && res.C2Index == i-1 && isNewSameSwingAt(candles, i, sibi) {
			sw := SwingERL{
				Type:         ERLSwingLow,
				Level:        candles[i-1].Low,
				LeftIndex:    i - 2,
				MidIndex:     i - 1,
				RightIndex:   i,
				MidTime:      candles[i-1].Timestamp,
				Status:       StatusValid,
				InvalidIndex: -1,
			}
			if sibi {
				sw.Type, sw.Level = ERLSwingHigh, candles[i-1].High
			}
			erlRes := evaluateC2ERLFrom(sw, candles, i-1)
			if erlRes.EffectiveSwing == nil {
				swCopy := sw
				erlRes.EffectiveSwing = &swCopy
			}
			erlRes.SwitchedToERL = true
			erlRes.SwitchedFromC2Index = i - 1
			return erlRes
		}
		// Urutan 3: tidak masuk area FVG atau wick tidak menyentuh acuan -> diabaikan.
		if (sibi && (c.High < fvg.Bottom || c.High < ref)) ||
			(!sibi && (c.Low > fvg.Top || c.Low > ref)) {
			prev = c
			res.Reference = prevExtreme(prev, sibi)
			continue
		}
		// Urutan 4: masuk FVG, menyentuh acuan, close di sisi penolakan -> C2 baru / berpindah.
		if (sibi && c.Close < ref) || (!sibi && c.Close > ref) {
			res.Status, res.C2Index = C2Active, i
		} else {
			// Urutan 5: masuk FVG, menyentuh acuan, close tidak di sisi penolakan (masih di dalam zona) -> C2 gugur.
			res.Status, res.C2Index = C2None, -1
		}
		prev = c
		res.Reference = prevExtreme(prev, sibi)
	}
	res.Detail = c2Detail(string(fvg.Type), res, candles)
	return res
}

func c2Invalid(res C2Result, i int, detail string) C2Result {
	res.Status, res.C2Index, res.InvalidIndex, res.RunningTouch, res.Detail = C2Invalid, -1, i, false, detail
	return res
}

func c2Detail(name string, res C2Result, candles []indicators.Candle) string {
	switch {
	case res.Status == C2Active:
		return fmt.Sprintf("C2 closure aktif pada %s di candle %s (acuan %s)",
			name, formatCandleDateTime(candles[res.C2Index].Timestamp), formatILAVal(res.Reference))
	case res.RunningTouch:
		return fmt.Sprintf("Candle berjalan menyentuh acuan %s pada %s, status C2 belum final", formatILAVal(res.Reference), name)
	default:
		return fmt.Sprintf("Belum ada C2 pada %s (acuan %s)", name, formatILAVal(res.Reference))
	}
}
