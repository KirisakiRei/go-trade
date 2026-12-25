// Adapter New ILA 3.0: memanggil evaluator mandiri pkg/ila3.
//
// Tidak ada aturan trading di file ini. Semua keputusan key level, quarter,
// SSMT, CISD, entry/SL/TP tetap milik pkg/ila3. Adapter hanya mengambil candle
// HTF/LTF dan menerjemahkan hasilnya ke kontrak netral engine.Result.
package engine

import (
	"context"
	"fmt"
	"strings"

	"ila-engine/pkg/ila"
	"ila-engine/pkg/ila3"
	"ila-engine/pkg/marketfeed"
)

const (
	ila3HTFCandleLimit = 100
	// Minimal 300 candle LTF agar seluruh Q1-Q4 pada Monthly (W->H4, ~168 bar),
	// Weekly (D1->H1, ~120 bar), Daily (H4->M15, 96 bar), 90M (72 bar), dan
	// Micro (90 bar) tercakup penuh beserta riwayat swing sebelumnya.
	ila3LTFCandleLimit = 300
)

// ILA3Pairs adalah 5 pasangan timeframe aktif New ILA 3.0 (Monthly s.d. Micro).
// Didefinisikan terpisah dari ILA2Pairs agar ILA 3.0 dapat dikustomisasi
// secara mandiri tanpa menyentuh ILA 2.0.
var ILA3Pairs = []Pair{
	{HTF: "W", LTF: "H4"},
	{HTF: "D1", LTF: "H1"},
	{HTF: "H4", LTF: "M15"},
	{HTF: "H1", LTF: "M5"},
	{HTF: "M15", LTF: "M1"},
}

// normTF membakukan penulisan timeframe agar toleran terhadap berbagai format (mis. H4 vs 4H, M15 vs 15m).
func normTF(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	switch s {
	case "H4", "4H":
		return "4H"
	case "H1", "1H":
		return "1H"
	case "M15", "15M":
		return "15M"
	case "M5", "5M":
		return "5M"
	case "M1", "1M":
		return "1M"
	case "D1", "1D", "D":
		return "D"
	case "W1", "1W", "W":
		return "W"
	default:
		return s
	}
}

// ila3Evaluator membungkus evaluator New ILA 3.0 (pkg/ila3).
type ila3Evaluator struct {
	feed   marketfeed.Provider
	eval   *ila3.Evaluator
	pairs  []Pair
	pairOf map[string]Pair
}

// NewILA3Evaluator merangkai adapter New ILA 3.0.
func NewILA3Evaluator(feed marketfeed.Provider) Evaluator {
	e := &ila3Evaluator{
		feed:   feed,
		eval:   ila3.NewEvaluator(),
		pairs:  append([]Pair(nil), ILA3Pairs...),
		pairOf: make(map[string]Pair, len(ILA3Pairs)*2),
	}
	for _, p := range ILA3Pairs {
		e.pairOf[p.HTF+"|"+p.LTF] = p
		e.pairOf[normTF(p.HTF)+"|"+normTF(p.LTF)] = p
	}
	return e
}

func (e *ila3Evaluator) StrategyVersion() string { return "ila-3.0" }

func (e *ila3Evaluator) Pairs() []Pair { return e.pairs }

func (e *ila3Evaluator) Evaluate(symbol, htf, ltf string) (*Result, error) {
	canon, ok := e.pairOf[htf+"|"+ltf]
	if !ok {
		canon, ok = e.pairOf[normTF(htf)+"|"+normTF(ltf)]
	}
	if !ok {
		return nil, fmt.Errorf("pasangan timeframe ILA 3.0 tidak dikenal: %s->%s", htf, ltf)
	}

	ctx := context.Background()
	hCandles, err := e.feed.FetchCandles(ctx, symbol, canon.HTF, ila3HTFCandleLimit)
	if err != nil {
		return nil, fmt.Errorf("candle HTF %s: %w", canon.HTF, err)
	}
	lCandles, err := e.feed.FetchCandles(ctx, symbol, canon.LTF, ila3LTFCandleLimit)
	if err != nil {
		return nil, fmt.Errorf("candle LTF %s: %w", canon.LTF, err)
	}

	baseSym, _ := marketfeed.SplitTarget(symbol)
	if baseSym == "" {
		baseSym = symbol
	}

	setup := e.eval.EvaluateILA3(hCandles, lCandles, canon.HTF, canon.LTF, baseSym)
	if setup == nil {
		return nil, nil
	}

	status := setup.Status
	summary := setup.Summary
	nextAction := setup.NextAction

	// Penjagaan freshness khusus live engine: entry New ILA 3.0 terjadi tepat di
	// close candle konfirmasi CISD. Bila candle konfirmasi sudah berlalu di bar
	// sebelumnya (mis. setelah restart engine), jangan terbitkan ulang sebagai
	// READY_TO_ENTRY basi.
	if status == ila3.StatusReady && setup.CISD != nil && setup.CISD.ConfirmIndex < setup.LastClosedLTFIndex {
		status = ila3.StatusWaitLTFCISD
		nextAction = fmt.Sprintf("⏳ CISD sebelumnya sudah lewat (candle close lalu), tetap memantau %s selama HTF key level valid.", canon.LTF)
		summary = fmt.Sprintf("%s | %s", setup.QuarterInfo, nextAction)
	}

	res := &Result{
		Status:        status,
		Direction:     directionOf(setup.Bias),
		Entry:         setup.EntryPrice,
		StopLoss:      setup.StopLoss,
		TakeProfit:    setup.TakeProfit,
		RiskReward:    setup.RiskReward,
		PassedMinRR:   setup.PassedMinRR,
		Summary:       summary,
		NextAction:    nextAction,
		SequenceState: status,
		QuarterInfo:   setup.QuarterInfo,
		SSMTResult:    setup.SSMTResult,
		HTFSweep:      ila3HTFToTransport(setup),
		CISD:          ila3CISDToTransport(setup.CISD),
	}
	return res, nil
}

// ila3HTFToTransport memetakan konteks HTF New ILA 3.0 ke struct transport gRPC
// agar dashboard/chart dapat menggambar zona key level tanpa membuat pkg/ila3
// bergantung pada pkg/ila.
func ila3HTFToTransport(setup *ila3.ILA3Setup) *ila.HTFSweep {
	if setup == nil || setup.HTFContext == nil {
		return nil
	}
	ctx := setup.HTFContext
	out := &ila.HTFSweep{
		Detected:        ctx.Detected,
		Direction:       ctx.Direction,
		SweepCandle:     ctx.EnterCandle,
		SweepTime:       ctx.EnterTime,
		StopLoss:        setup.StopLoss,
		TargetDOL:       setup.TakeProfit,
		Details:         ctx.Details,
	}
	if ctx.FVG != nil {
		out.FVG = &ila.FVG{
			Type:        ila.FVGType(ctx.FVG.Type),
			Top:         ctx.FVG.Top,
			Bottom:      ctx.FVG.Bottom,
			Candle3Time: ctx.FVG.Candle3Time,
		}
	}
	return out
}

func ila3CISDToTransport(c *ila3.CISD) *ila.CISD {
	if c == nil {
		return nil
	}
	return &ila.CISD{
		Detected:    c.Detected,
		Direction:   c.Direction,
		RefCandle:   c.RefCandle,
		BreakCandle: c.ConfirmCandle,
		BreakTime:   c.ConfirmTime,
		CISDLevel:   c.Level,
		ExtremeSL:   c.ExtremeSL,
		EntryPrice:  c.EntryPrice,
		Details:     c.Details,
	}
}
