package marketfeed

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ila-engine/pkg/indicators"
)

const (
	binanceSpotKlinesURL    = "https://api.binance.com/api/v3/klines"
	binanceFuturesKlinesURL = "https://fapi.binance.com/fapi/v1/klines"
)

type BinanceProvider struct {
	client  *http.Client
	baseURL string
	name    string
}

func NewBinanceProvider() *BinanceProvider {
	return &BinanceProvider{
		client: &http.Client{
			Timeout: 10 * time.Second,
		},
		baseURL: binanceSpotKlinesURL,
		name:    "binance_paxg",
	}
}

// NewBinanceFuturesProvider mengambil klines USD-M Perpetual Futures (/fapi/v1/klines)
// agar level harga sinyal crypto selaras dengan harga eksekusi Futures.
func NewBinanceFuturesProvider() *BinanceProvider {
	return &BinanceProvider{
		client: &http.Client{
			Timeout: 10 * time.Second,
		},
		baseURL: binanceFuturesKlinesURL,
		name:    "binance_futures",
	}
}

func (p *BinanceProvider) Name() string {
	if p.name != "" {
		return p.name
	}
	return "binance_paxg"
}

func (p *BinanceProvider) mapTimeframe(tf string) string {
	tfUpper := strings.ToUpper(strings.TrimSpace(tf))
	switch tfUpper {
	case "M1", "1M":
		return "1m"
	case "M3", "3M":
		return "3m"
	case "M5", "5M", "5m":
		return "5m"
	case "M15", "15M", "15m":
		return "15m"
	case "M30", "30M", "30m":
		return "30m"
	case "H1", "1H", "60M", "1h":
		return "1h"
	case "H4", "4H", "240M", "4h":
		return "4h"
	case "D", "D1", "1D", "1d":
		return "1d"
	case "W", "W1", "1W", "1w":
		return "1w"
	case "MN", "MN1", "MONTHLY", "1MO":
		return "1M"
	default:
		return ""
	}
}

func (p *BinanceProvider) mapSymbol(symbol string) string {
	s := strings.ToUpper(strings.ReplaceAll(symbol, "/", ""))
	if s == "XAUUSD" || s == "GOLD" {
		return "PAXGUSDT"
	}
	if strings.HasSuffix(s, "USDT") {
		return s
	}
	if strings.HasSuffix(s, "USD") {
		return strings.TrimSuffix(s, "USD") + "USDT"
	}
	return s + "USDT"
}

func (p *BinanceProvider) FetchCandles(ctx context.Context, symbol string, timeframe string, limit int) ([]indicators.Candle, error) {
	if limit <= 0 {
		limit = 200
	}
	if isQuarterlyTF(timeframe) {
		fetchLimit := limit*3 + 2
		if fetchLimit > 1000 {
			fetchLimit = 1000
		}
		monthly, err := p.FetchCandles(ctx, symbol, "MN1", fetchLimit)
		if err != nil {
			return nil, err
		}
		return ValidateCandles(aggregateQuarterly(monthly, limit))
	}
	if limit > 1000 {
		limit = 1000
	}

	binanceSymbol := p.mapSymbol(symbol)
	interval := p.mapTimeframe(timeframe)
	if interval == "" {
		return nil, fmt.Errorf("timeframe Binance tidak dikenal: %q", timeframe)
	}

	base := p.baseURL
	if base == "" {
		base = binanceSpotKlinesURL
	}
	url := fmt.Sprintf("%s?symbol=%s&interval=%s&limit=%d", base, binanceSymbol, interval, limit)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("binance api returned status: %d", resp.StatusCode)
	}

	var raw [][]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	nowMs := time.Now().UnixMilli()
	candles := make([]indicators.Candle, 0, len(raw))

	for _, item := range raw {
		if len(item) < 7 {
			continue
		}

		openTimeMs, ok := item[0].(float64)
		if !ok {
			continue
		}
		closeTimeMs, ok := item[6].(float64)
		if !ok {
			continue
		}

		openStr, _ := item[1].(string)
		highStr, _ := item[2].(string)
		lowStr, _ := item[3].(string)
		closeStr, _ := item[4].(string)
		volStr, _ := item[5].(string)

		open, _ := strconv.ParseFloat(openStr, 64)
		high, _ := strconv.ParseFloat(highStr, 64)
		low, _ := strconv.ParseFloat(lowStr, 64)
		closePrice, _ := strconv.ParseFloat(closeStr, 64)
		volume, _ := strconv.ParseFloat(volStr, 64)

		isClosed := int64(closeTimeMs) <= nowMs

		candles = append(candles, indicators.Candle{
			Timestamp: time.UnixMilli(int64(openTimeMs)),
			Open:      open,
			High:      high,
			Low:       low,
			Close:     closePrice,
			Volume:    volume,
			IsClosed:  isClosed,
		})
	}

	return ValidateCandles(candles)
}

// aggregateQuarterly menggabungkan candle bulanan (urut naik) menjadi candle
// kuartal kalender (Jan-Mar, Apr-Jun, Jul-Sep, Okt-Des). Kuartal baru dianggap
// closed bila bulan ketiganya (Mar/Jun/Sep/Des) hadir dan sudah closed.
func aggregateQuarterly(monthly []indicators.Candle, limit int) []indicators.Candle {
	var out []indicators.Candle
	lastYear, lastQ := -1, -1
	for _, c := range monthly {
		u := c.Timestamp.UTC()
		y, q := u.Year(), (int(u.Month())-1)/3
		closed := c.IsClosed && u.Month()%3 == 0
		if y != lastYear || q != lastQ {
			c.IsClosed = closed
			out = append(out, c)
			lastYear, lastQ = y, q
			continue
		}
		cur := &out[len(out)-1]
		if c.High > cur.High {
			cur.High = c.High
		}
		if c.Low < cur.Low {
			cur.Low = c.Low
		}
		cur.Close = c.Close
		cur.Volume += c.Volume
		cur.IsClosed = closed
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
