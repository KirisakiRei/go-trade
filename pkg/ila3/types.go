package ila3

// Paket ila3 mengimplementasikan metode New ILA 3.0 secara mandiri.
// Sumber aturan: "New ILA 3.0/*.md" (key-level-irl, key-level-erl, time-cycle,
// quarterly-theory, cisd, alur-entry, diagram).
//
// Paket ini sengaja berdiri sendiri tanpa meng-import pkg/ila agar pembaruan
// dan kustomisasi ILA 3.0 tidak pernah menyentuh ILA 2.0.

import (
	"time"

	"ila-engine/pkg/indicators"
)

// Arah setup.
const (
	DirBullish = "BULLISH"
	DirBearish = "BEARISH"
	DirNeutral = "NEUTRAL"
)

// Jenis key level.
type KeyLevelKind string

const (
	KeyLevelIRL KeyLevelKind = "IRL"
	KeyLevelERL KeyLevelKind = "ERL"
)

// Status key level (permanen jika invalid).
type KeyLevelStatus string

const (
	StatusValid    KeyLevelStatus = "VALID"
	StatusIFVG     KeyLevelStatus = "IFVG"
	StatusFTM      KeyLevelStatus = "FTM"
	StatusReplaced KeyLevelStatus = "REPLACED"
)

// Status evaluasi setup ILA 3.0.
const (
	StatusWaitHTFKeyLevel = "WAIT_HTF_KEY_LEVEL"
	StatusWaitSSMT        = "WAIT_SSMT"
	StatusWaitLTFCISD     = "WAIT_LTF_CISD"
	StatusReady           = "READY_TO_ENTRY"
	StatusInvalid         = "INVALIDATED"
)

// TimeCycle adalah nama cycle baku.
type TimeCycle string

const (
	CycleYearly    TimeCycle = "YEARLY"
	CycleQuarterly TimeCycle = "QUARTERLY"
	CycleMonthly   TimeCycle = "MONTHLY"
	CycleWeekly    TimeCycle = "WEEKLY"
	CycleDaily     TimeCycle = "DAILY"
	Cycle90M       TimeCycle = "90M"   // durasi 6 jam
	CycleMicro     TimeCycle = "MICRO" // durasi 90 menit
)

// Timeframe kanonik.
const (
	TFQuarterly = "Q"
	TFMonthly   = "MN"
	TFWeekly    = "W"
	TFDaily     = "D"
	TFH4        = "H4"
	TFH1        = "H1"
	TFM15       = "M15"
	TFM5        = "M5"
	TFM1        = "M1"
)

// Quarter adalah salah satu dari 4 pembagian cycle pada Quarterly Theory.
type Quarter string

const (
	QuarterQ1 Quarter = "Q1"
	QuarterQ2 Quarter = "Q2"
	QuarterQ3 Quarter = "Q3"
	QuarterQ4 Quarter = "Q4"
)

// QuarterWindow mendefinisikan rentang [Start, End) sebuah quarter dalam NY time.
type QuarterWindow struct {
	Cycle      TimeCycle `json:"cycle"`
	Quarter    Quarter   `json:"quarter"`
	CycleStart time.Time `json:"cycle_start"`
	CycleEnd   time.Time `json:"cycle_end"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
}

// FVGType adalah tipe key level IRL (key-level-irl.md).
type FVGType string

const (
	FVGSIBI FVGType = "SIBI" // Bearish FVG: c1.Low > c3.High
	FVGBISI FVGType = "BISI" // Bullish FVG: c1.High < c3.Low
)

// FVG adalah key level IRL 3-candle closed.
type FVG struct {
	Type         FVGType        `json:"type"`
	Top          float64        `json:"top"`
	Bottom       float64        `json:"bottom"`
	Candle1Index int            `json:"candle1_index"`
	Candle2Index int            `json:"candle2_index"`
	Candle3Index int            `json:"candle3_index"`
	Candle1Time  time.Time      `json:"candle1_time"`
	Candle2Time  time.Time      `json:"candle2_time"`
	Candle3Time  time.Time      `json:"candle3_time"`
	Status       KeyLevelStatus `json:"status"`
	InvalidIndex int            `json:"invalid_index"`
	InvalidTime  time.Time      `json:"invalid_time,omitempty"`
}

// ERLType adalah tipe key level ERL (key-level-erl.md).
type ERLType string

const (
	ERLSwingHigh ERLType = "SWING_HIGH"
	ERLSwingLow  ERLType = "SWING_LOW"
)

// SwingERL adalah key level ERL 3-candle closed (wick saja).
type SwingERL struct {
	Type         ERLType        `json:"type"`
	Level        float64        `json:"level"`
	LeftIndex    int            `json:"left_index"`
	MidIndex     int            `json:"mid_index"`
	RightIndex   int            `json:"right_index"`
	MidTime      time.Time      `json:"mid_time"`
	RightTime    time.Time      `json:"right_time"`
	Status       KeyLevelStatus `json:"status"`
	InvalidIndex int            `json:"invalid_index"`
	InvalidTime  time.Time      `json:"invalid_time,omitempty"`
}

// SSMTPair adalah pasangan quarter berurutan yang sah untuk SSMT.
type SSMTPair string

const (
	SSMTPairQ1Q2 SSMTPair = "Q1-Q2"
	SSMTPairQ2Q3 SSMTPair = "Q2-Q3"
	SSMTPairQ3Q4 SSMTPair = "Q3-Q4"
)

// SSMT mencatat peristiwa harga pada quarter baru menembus level swing quarter sebelumnya (RnD 1A).
type SSMT struct {
	Cycle        TimeCycle `json:"cycle"`
	CycleStart   time.Time `json:"cycle_start"`
	Pair         SSMTPair  `json:"pair"`
	Direction    string    `json:"direction"`
	PrevQuarter  Quarter   `json:"prev_quarter"`
	CurrQuarter  Quarter   `json:"curr_quarter"`
	PrevSwing    SwingERL  `json:"prev_swing"`
	CurrSwing    SwingERL  `json:"curr_swing"`
	ConfirmIndex int       `json:"confirm_index"` // Index candle LTF pertama yang menembus level prev quarter
	ConfirmTime  time.Time `json:"confirm_time"`  // Waktu konfirmasi/tembus candle LTF
	Label        string    `json:"label"`
}

// CISDModel adalah tiga model pemenuhan syarat key level ERL di LTF (cisd.md).
type CISDModel string

const (
	CISDModel1 CISDModel = "MODEL_1"
	CISDModel2 CISDModel = "MODEL_2"
	CISDModel3 CISDModel = "MODEL_3"
)

// CISD adalah hasil deteksi -CISD / +CISD pada LTF.
type CISD struct {
	Detected      bool              `json:"detected"`
	Direction     string            `json:"direction"`
	Model         CISDModel         `json:"model,omitempty"`
	Level         float64           `json:"level"`
	RefCandle     indicators.Candle `json:"ref_candle"`
	BreakCandle   indicators.Candle `json:"break_candle"`
	ConfirmCandle indicators.Candle `json:"confirm_candle"`
	ConfirmIndex  int               `json:"confirm_index"`
	ConfirmTime   time.Time         `json:"confirm_time"`
	ExtremeSL     float64           `json:"extreme_sl"`
	EntryPrice    float64           `json:"entry_price"`
	KeyLevel      *SwingERL         `json:"key_level,omitempty"`
	Details       string            `json:"details"`
}

// HTFKeyLevelContext merangkum konteks key level HTF terpilih untuk transport & UI.
type HTFKeyLevelContext struct {
	Detected     bool              `json:"detected"`
	Kind         KeyLevelKind      `json:"kind"`
	Name         string            `json:"name"`
	Direction    string            `json:"direction"`
	FVG          *FVG              `json:"fvg,omitempty"`
	Swing        *SwingERL         `json:"swing,omitempty"`
	EnterQuarter Quarter           `json:"enter_quarter,omitempty"`
	EnterTime    time.Time         `json:"enter_time,omitempty"`
	EnterCandle  indicators.Candle `json:"enter_candle,omitempty"`
	Details      string            `json:"details"`
}

// ILA3Setup adalah hasil evaluasi lengkap satu pasangan HTF -> LTF New ILA 3.0.
type ILA3Setup struct {
	Symbol             string              `json:"symbol"`
	HTF                string              `json:"htf"`
	LTF                string              `json:"ltf"`
	Cycle              string              `json:"cycle"`
	Bias               string              `json:"bias"`
	Status             string              `json:"status"`
	EntryPrice         float64             `json:"entry_price,omitempty"`
	StopLoss           float64             `json:"stop_loss,omitempty"`
	TakeProfit         float64             `json:"take_profit,omitempty"`
	RiskReward         float64             `json:"risk_reward,omitempty"`
	PassedMinRR        bool                `json:"passed_min_rr"`
	HTFContext         *HTFKeyLevelContext `json:"htf_context,omitempty"`
	QuarterInfo        string              `json:"quarter_info,omitempty"`
	SSMT               *SSMT               `json:"ssmt,omitempty"`
	SSMTResult         string              `json:"ssmt_result,omitempty"`
	CISD               *CISD               `json:"cisd,omitempty"`
	LastClosedLTFIndex int                 `json:"last_closed_ltf_index"`
	Summary            string              `json:"summary"`
	NextAction         string              `json:"next_action"`
	EvaluatedAt        time.Time           `json:"evaluated_at"`
}
