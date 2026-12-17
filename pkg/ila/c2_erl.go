package ila

// C2 closure pada key level ERL (Swing High / Swing Low). Sumber aturan: "New ILA 2.0/c2-closure-erl.md" A1-A5, B1-B5.

import (
	"fmt"

	"ila-engine/pkg/indicators"
)

// isNewSameSwingAt memeriksa apakah candle closed pada indeks i adalah candle kanan
// dari swing sejenis (high=true -> Swing High, high=false -> Swing Low).
func isNewSameSwingAt(candles []indicators.Candle, i int, high bool) bool {
	if i < 2 || i >= len(candles) {
		return false
	}
	kiri, tengah, kanan := candles[i-2], candles[i-1], candles[i]
	if !kiri.IsClosed || !tengah.IsClosed || !kanan.IsClosed {
		return false
	}
	if high {
		return tengah.High > kiri.High && tengah.High > kanan.High
	}
	return tengah.Low < kiri.Low && tengah.Low < kanan.Low
}

func prevExtreme(c indicators.Candle, high bool) float64 {
	if high {
		return c.High
	}
	return c.Low
}

// EvaluateC2ERL mengevaluasi C2 closure pada swing hasil FindERL (dengan candle yang sama).
func EvaluateC2ERL(sw SwingERL, candles []indicators.Candle) C2Result {
	return evaluateC2ERLFrom(sw, candles, -1)
}

// evaluateC2ERLFrom mengevaluasi C2 closure pada swing ERL mulai setelah sw.RightIndex.
// initialC2 >= 0 dipakai saat evaluasi berasal dari handoff C2 aktif pada SIBI/BISI (bagian A4/B4).
func evaluateC2ERLFrom(sw SwingERL, candles []indicators.Candle, initialC2 int) C2Result {
	high := sw.Type == ERLSwingHigh
	name := "Swing Low"
	if high {
		name = "Swing High"
	}
	cur := sw
	prev := candles[sw.RightIndex]
	res := C2Result{
		Status:       C2None,
		C2Index:      -1,
		Reference:    prevExtreme(prev, high),
		InvalidIndex: -1,
	}
	if initialC2 >= 0 {
		res.Status, res.C2Index = C2Active, initialC2
	}

	for i := sw.RightIndex + 1; i < len(candles); i++ {
		c := candles[i]
		ref := prevExtreme(prev, high)
		res.Reference = ref

		if !c.IsClosed {
			res.RunningTouch = (high && c.High >= cur.Level && c.High >= ref) ||
				(!high && c.Low <= cur.Level && c.Low <= ref)
			break
		}
		// Urutan 1: candle ini = candle kanan swing sejenis baru.
		if isNewSameSwingAt(candles, i, high) {
			// Pengecualian A4/B4: jika candle tengah swing baru adalah C2 aktif,
			// C2 aktif tetap dan evaluasi beralih ke swing baru tersebut.
			if res.Status == C2Active && res.C2Index == i-1 {
				next := SwingERL{
					Type:         cur.Type,
					Level:        prevExtreme(candles[i-1], high),
					LeftIndex:    i - 2,
					MidIndex:     i - 1,
					RightIndex:   i,
					MidTime:      candles[i-1].Timestamp,
					Status:       StatusValid,
					InvalidIndex: -1,
				}
				cur = next
				swCopy := cur
				res.EffectiveSwing = &swCopy
				prev = c
				res.Reference = prevExtreme(prev, high)
				continue
			}
			return c2Invalid(res, i, fmt.Sprintf("%s digantikan swing sejenis baru (bukan FTM)", name))
		}
		// Urutan 2: close di luar level swing -> FTM.
		if closeBeyondSwing(cur, c) {
			return c2Invalid(res, i, fmt.Sprintf("%s invalid (FTM): close %s di luar level %s", name, formatILAVal(c.Close), formatILAVal(cur.Level)))
		}
		// Urutan 3: wick tidak menyentuh level swing atau tidak menyentuh acuan -> diabaikan.
		if (high && (c.High < cur.Level || c.High < ref)) ||
			(!high && (c.Low > cur.Level || c.Low > ref)) {
			prev = c
			res.Reference = prevExtreme(prev, high)
			continue
		}
		// Urutan 4: menyentuh level swing & acuan, dan close di sisi penolakan acuan -> C2 baru / berpindah.
		if (high && c.Close < ref) || (!high && c.Close > ref) {
			res.Status, res.C2Index = C2Active, i
		}
		// Urutan 5: menyentuh level swing & acuan, close tidak di sisi penolakan (belum FTM) -> bukan C2, C2 aktif tetap.
		prev = c
		res.Reference = prevExtreme(prev, high)
	}
	res.Detail = c2Detail(name, res, candles)
	return res
}
