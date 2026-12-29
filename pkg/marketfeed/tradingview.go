package marketfeed

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"ila-engine/pkg/indicators"

	"github.com/gorilla/websocket"
)

var (
	tvMsgRegex = regexp.MustCompile(`~m~\d+~m~`)
)

type TradingViewProvider struct {
	wsURL            string
	headers          http.Header
	multiplexEnabled bool
	poolMaxConns     int
	poolMaxSessions  int

	poolMu sync.Mutex
	pool   *tvConnPool
}

func NewTradingViewProvider() *TradingViewProvider {
	headers := http.Header{}
	headers.Set("Origin", "https://www.tradingview.com")
	headers.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")

	return &TradingViewProvider{
		wsURL:            "wss://data.tradingview.com/socket.io/websocket?from=chart%2F",
		headers:          headers,
		multiplexEnabled: envBoolDefault("TV_WS_MULTIPLEX_ENABLED", true),
	}
}

func (p *TradingViewProvider) Name() string {
	return "tradingview_forexcom"
}

func (p *TradingViewProvider) MapSymbol(symbol string) string {
	sym := strings.ToUpper(strings.TrimSpace(symbol))

	// If symbol already has exchange prefix like "FOREXCOM:XAUUSD" or "OANDA:XAUUSD", keep it
	if strings.Contains(sym, ":") {
		return sym
	}

	symClean := strings.ReplaceAll(sym, "/", "")

	switch symClean {
	case "XAUUSD", "GOLD":
		return "FOREXCOM:XAUUSD"
	case "EURUSD":
		return "FOREXCOM:EURUSD"
	case "XAGUSD", "SILVER":
		return "FOREXCOM:XAGUSD"
	case "GBPUSD":
		return "FOREXCOM:GBPUSD"
	case "USDJPY":
		return "FOREXCOM:USDJPY"
	case "AUDUSD":
		return "FOREXCOM:AUDUSD"
	case "USDCAD":
		return "FOREXCOM:USDCAD"
	case "USDCHF":
		return "FOREXCOM:USDCHF"
	case "NZDUSD":
		return "FOREXCOM:NZDUSD"
	case "NAS100", "US100", "USTEC", "NDX":
		return "FOREXCOM:NAS100"
	case "US500", "SPX500", "SPX":
		return "FOREXCOM:SPX500"
	case "BTCUSD", "BTCUSDT":
		return "BINANCE:BTCUSDT"
	case "ETHUSD", "ETHUSDT":
		return "BINANCE:ETHUSDT"
	default:
		// Default to FOREXCOM prefix for currency/metal pairs
		return "FOREXCOM:" + symClean
	}
}

// feedAliases menerjemahkan simbol katalog ke nama yang dipakai feed tersebut.
//
// Pemetaan ini WAJIB sama dengan yang dipakai backend platform
// (internal/market di go-ila-platform). Contoh: katalog memakai USTEC dan
// US500, sedangkan FOREX.com di TradingView menamainya NAS100 dan SPX500 —
// sementara IC Markets memakai USTEC dan US500, tapi menyebut GER40 sebagai
// DE40 dan USOIL sebagai XTIUSD.
//
// Semua pasangan di bawah sudah diuji langsung ke feed TradingView, bukan
// tebakan.
var feedAliases = map[string]map[string]string{
	"FOREXCOM": {
		"USTEC": "NAS100",
		"US100": "NAS100",
		"NDX":   "NAS100",
		"US500": "SPX500",
		"SPX":   "SPX500",
	},
	"ICMARKETS": {
		"GER40":  "DE40",
		"USOIL":  "XTIUSD",
		"WTI":    "XTIUSD",
		"NAS100": "USTEC",
	},
	"OANDA": {
		"NAS100": "NAS100USD",
		"USTEC":  "NAS100USD",
		"US500":  "SPX500USD",
		"US30":   "US30USD",
	},
	"PEPPERSTONE": {
		"USTEC": "NAS100",
	},
	"CAPITALCOM": {
		"USTEC": "NAS100",
		"US500": "SPX500",
	},
}

// MapSymbolWithFeed memetakan simbol ke "<FEED>:<SIMBOL>" sesuai pilihan admin.
//
// Feed kosong berarti pemetaan bawaan (FOREXCOM untuk forex/logam/indeks,
// BINANCE untuk kripto) dipertahankan agar perilaku lama tidak berubah.
func (p *TradingViewProvider) MapSymbolWithFeed(symbol, feed string) string {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if strings.Contains(sym, ":") {
		return sym
	}

	f := strings.ToUpper(strings.TrimSpace(feed))
	if f == "" {
		return p.MapSymbol(sym)
	}

	symClean := strings.ReplaceAll(sym, "/", "")

	// Binance memakai pasangan USDT, sedangkan katalog ILA memakai akhiran USD.
	if f == "BINANCE" && strings.HasSuffix(symClean, "USD") && !strings.HasSuffix(symClean, "USDT") {
		symClean += "T"
	}

	if alias, ok := feedAliases[f][symClean]; ok {
		symClean = alias
	}

	return f + ":" + symClean
}

func (p *TradingViewProvider) MapResolution(timeframe string) string {
	tf := strings.ToUpper(strings.TrimSpace(timeframe))
	switch tf {
	case "1M", "M1", "1":
		return "1"
	case "3M", "M3", "3":
		return "3"
	case "5M", "M5", "5":
		return "5"
	case "15M", "M15", "15":
		return "15"
	case "30M", "M30", "30":
		return "30"
	case "1H", "H1", "60M", "60":
		return "60"
	case "2H", "H2", "120M", "120":
		return "120"
	case "4H", "H4", "240M", "240":
		return "240"
	case "1D", "D1", "D":
		return "1D"
	case "1W", "W1", "W":
		return "1W"
	case "MN", "MN1", "MONTHLY", "1MO":
		return "1M"
	case "Q", "Q1", "QUARTERLY", "3MO":
		return "3M"
	default:
		// Timeframe tak dikenal tidak boleh diam-diam memakai 15 menit:
		// candle dengan resolusi berbeda membuat evaluasi salah tanpa jejak.
		return ""
	}
}

func ParseTimeframeDuration(timeframe string) time.Duration {
	tf := strings.ToUpper(strings.TrimSpace(timeframe))
	switch tf {
	case "1M", "M1", "1":
		return 1 * time.Minute
	case "3M", "M3", "3":
		return 3 * time.Minute
	case "5M", "M5", "5":
		return 5 * time.Minute
	case "15M", "M15", "15":
		return 15 * time.Minute
	case "30M", "M30", "30":
		return 30 * time.Minute
	case "1H", "H1", "60M", "60":
		return 1 * time.Hour
	case "2H", "H2", "120M", "120":
		return 2 * time.Hour
	case "4H", "H4", "240M", "240":
		return 4 * time.Hour
	case "1D", "D1", "D":
		return 24 * time.Hour
	case "1W", "W1", "W":
		return 7 * 24 * time.Hour
	case "MN", "MN1", "MONTHLY", "1MO":
		return 30 * 24 * time.Hour
	case "Q", "Q1", "QUARTERLY", "3MO":
		return 90 * 24 * time.Hour
	default:
		return 15 * time.Minute
	}
}

// isMonthlyTF / isQuarterlyTF mengenali timeframe kalender tanpa bentrok dengan "1M"/"3M" menit.
func isMonthlyTF(timeframe string) bool {
	switch strings.ToUpper(strings.TrimSpace(timeframe)) {
	case "MN", "MN1", "MONTHLY", "1MO":
		return true
	}
	return false
}

func isQuarterlyTF(timeframe string) bool {
	switch strings.ToUpper(strings.TrimSpace(timeframe)) {
	case "Q", "Q1", "QUARTERLY", "3MO":
		return true
	}
	return false
}

// candleCloseTime menghitung waktu tutup candle; bulanan/kuartalan memakai kalender
// agar panjang bulan (28-31 hari) tidak menggeser status IsClosed.
func candleCloseTime(open time.Time, timeframe string) time.Time {
	switch {
	case isMonthlyTF(timeframe):
		return open.AddDate(0, 1, 0)
	case isQuarterlyTF(timeframe):
		return open.AddDate(0, 3, 0)
	default:
		return open.Add(ParseTimeframeDuration(timeframe))
	}
}

func randomTVSessionID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func formatTVMsg(funcName string, params []any) string {
	payload, _ := json.Marshal(map[string]any{
		"m": funcName,
		"p": params,
	})
	return fmt.Sprintf("~m~%d~m~%s", len(payload), payload)
}

func (p *TradingViewProvider) FetchCandles(ctx context.Context, symbol string, timeframe string, limit int) ([]indicators.Candle, error) {
	return p.FetchCandlesWithFeed(ctx, symbol, "", timeframe, limit)
}

// FetchCandlesWithFeed mengambil candle dari feed broker tertentu, mis.
// "ICMARKETS" atau "FOREXCOM". Feed kosong memakai pemetaan bawaan.
func (p *TradingViewProvider) FetchCandlesWithFeed(ctx context.Context, symbol, feed, timeframe string, limit int) ([]indicators.Candle, error) {
	return p.fetch(ctx, p.MapSymbolWithFeed(symbol, feed), timeframe, limit)
}

func (p *TradingViewProvider) fetch(ctx context.Context, tvSymbol, timeframe string, limit int) ([]indicators.Candle, error) {
	resolution := p.MapResolution(timeframe)
	if resolution == "" {
		return nil, fmt.Errorf("timeframe TradingView tidak dikenal: %q", timeframe)
	}

	if limit <= 0 {
		limit = 100
	}

	if p.multiplexEnabled {
		candles, err := p.fetchPooled(ctx, tvSymbol, timeframe, resolution, limit)
		if err == nil {
			return candles, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errTVConnClosed) || errors.Is(err, errTVReadTimeout) {
			return p.fetchEphemeral(ctx, tvSymbol, timeframe, resolution, limit)
		}
		return nil, err
	}
	return p.fetchEphemeral(ctx, tvSymbol, timeframe, resolution, limit)
}

func (p *TradingViewProvider) fetchEphemeral(ctx context.Context, tvSymbol, timeframe, resolution string, limit int) ([]indicators.Candle, error) {
	dialer := websocket.DefaultDialer
	conn, _, err := dialer.DialContext(ctx, p.wsURL, p.headers)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to TradingView websocket: %w", err)
	}
	defer conn.Close()

	chartSession := randomTVSessionID("cs_")

	// 1. Auth token
	_ = conn.WriteMessage(websocket.TextMessage, []byte(formatTVMsg("set_auth_token", []any{"unauthorized_user_token"})))
	// 2. Chart session
	_ = conn.WriteMessage(websocket.TextMessage, []byte(formatTVMsg("chart_create_session", []any{chartSession, ""})))

	// 3. Resolve symbol
	symSpec, _ := json.Marshal(map[string]string{
		"symbol":     tvSymbol,
		"adjustment": "splits",
	})
	_ = conn.WriteMessage(websocket.TextMessage, []byte(formatTVMsg("resolve_symbol", []any{chartSession, "sds_sym_1", "=" + string(symSpec)})))

	// 4. Create series
	_ = conn.WriteMessage(websocket.TextMessage, []byte(formatTVMsg("create_series", []any{chartSession, "sds_1", "s1", "sds_sym_1", resolution, limit, ""})))

	readDeadline := time.Now().Add(8 * time.Second)
	conn.SetReadDeadline(readDeadline)

	var fallbackDU []indicators.Candle

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		_, msgBytes, err := conn.ReadMessage()
		if err != nil {
			return nil, fmt.Errorf("tradingview websocket read error (%s): %w", tvSymbol, err)
		}

		rawStr := string(msgBytes)
		splits := tvMsgRegex.Split(rawStr, -1)
		for _, part := range splits {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}

			if strings.HasPrefix(part, "~h~") {
				// Heartbeat reply
				_ = conn.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf("~m~%d~m~%s", len(part), part)))
				continue
			}

			var rawMap map[string]any
			if err := json.Unmarshal([]byte(part), &rawMap); err != nil {
				continue
			}

			method, _ := rawMap["m"].(string)
			switch method {
			case "symbol_error":
				return nil, fmt.Errorf("tradingview symbol_error (%s): %s", tvSymbol, tvProtocolError(rawMap))
			case "series_error", "critical_error", "protocol_error":
				return nil, fmt.Errorf("tradingview %s (%s): %s", method, tvSymbol, tvProtocolError(rawMap))
			case "series_completed":
				if len(fallbackDU) > 0 {
					return ValidateCandles(fallbackDU)
				}
				continue
			}

			if method == "timescale_update" || method == "du" {
				candles, ok := parseTVCandles(rawMap, timeframe)
				if !ok {
					continue
				}
				if method == "du" && limit > 1 && len(candles) < limit {
					fallbackDU = candles
					continue
				}
				return ValidateCandles(candles)
			}
		}
	}
}
