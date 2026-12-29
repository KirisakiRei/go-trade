package marketfeed

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestEngineTVPoolMultiplexes30PairsOver3Sockets(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var dialCount atomic.Int32
	var deleteCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		dialCount.Add(1)

		var writeMu sync.Mutex
		sendJSON := func(m string, p []any) {
			writeMu.Lock()
			defer writeMu.Unlock()
			_ = conn.WriteMessage(websocket.TextMessage, []byte(formatTVMsg(m, p)))
		}

		var symMu sync.Mutex
		sessionPrice := make(map[string]float64)

		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			for _, part := range tvMsgRegex.Split(string(msg), -1) {
				part = strings.TrimSpace(part)
				if part == "" || strings.HasPrefix(part, "~h~") {
					continue
				}
				var raw map[string]any
				if err := json.Unmarshal([]byte(part), &raw); err != nil {
					continue
				}
				method, _ := raw["m"].(string)
				params, _ := raw["p"].([]any)
				switch method {
				case "resolve_symbol":
					if len(params) >= 3 {
						csID, _ := params[0].(string)
						spec, _ := params[2].(string)
						px := 100.0
						for i := 0; i < 30; i++ {
							if strings.Contains(spec, fmt.Sprintf("PAIR%02d", i)) {
								px = float64(2000 + i)
								break
							}
						}
						symMu.Lock()
						sessionPrice[csID] = px
						symMu.Unlock()
					}
				case "create_series":
					if len(params) >= 1 {
						csID, _ := params[0].(string)
						symMu.Lock()
						px := sessionPrice[csID]
						symMu.Unlock()
						go func(id string, price float64) {
							time.Sleep(10 * time.Millisecond)
							sendJSON("timescale_update", []any{
								id,
								map[string]any{
									"sds_1": map[string]any{
										"s": []any{
											map[string]any{"v": []any{float64(1700000000), price, price + 2, price - 2, price + 1, 10.0}},
											map[string]any{"v": []any{float64(1700000060), price + 1, price + 3, price - 1, price + 2, 15.0}},
										},
									},
								},
							})
						}(csID, px)
					}
				case "chart_delete_session":
					deleteCount.Add(1)
				}
			}
		}
	}))
	defer srv.Close()

	p := NewTradingViewProvider()
	p.wsURL = "ws" + strings.TrimPrefix(srv.URL, "http")
	p.multiplexEnabled = true
	p.poolMaxConns = 3
	p.poolMaxSessions = 12
	defer p.Close()

	const pairs = 30
	var wg sync.WaitGroup
	errs := make(chan error, pairs)

	for i := 0; i < pairs; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			sym := fmt.Sprintf("PAIR%02d", idx)
			candles, err := p.FetchCandlesWithFeed(ctx, sym, "FOREXCOM", "M1", 2)
			if err != nil {
				errs <- fmt.Errorf("%s: %w", sym, err)
				return
			}
			wantOpen := float64(2000 + idx)
			if len(candles) != 2 || candles[0].Open != wantOpen {
				errs <- fmt.Errorf("%s: got open=%.1f len=%d, want open=%.1f len=2", sym, candles[0].Open, len(candles), wantOpen)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	if got := dialCount.Load(); got > 3 {
		t.Fatalf("dialCount = %d, ingin <= 3 socket untuk 30 pair konkuren", got)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && deleteCount.Load() < pairs {
		time.Sleep(10 * time.Millisecond)
	}
	if got := deleteCount.Load(); got < pairs {
		t.Fatalf("chart_delete_session = %d, ingin %d", got, pairs)
	}
}

func TestEngineTVPoolIgnoresPartialLiveDUBeforeTimescaleUpdate(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			for _, part := range tvMsgRegex.Split(string(msg), -1) {
				part = strings.TrimSpace(part)
				if part == "" || strings.HasPrefix(part, "~h~") {
					continue
				}
				var raw map[string]any
				if err := json.Unmarshal([]byte(part), &raw); err != nil {
					continue
				}
				if method, _ := raw["m"].(string); method == "create_series" {
					params, _ := raw["p"].([]any)
					csID, _ := params[0].(string)
					_ = conn.WriteMessage(websocket.TextMessage, []byte(formatTVMsg("du", []any{
						csID,
						map[string]any{"sds_1": map[string]any{"s": []any{
							map[string]any{"v": []any{float64(1700000120), 2500.0, 2502.0, 2499.0, 2501.0, 1.0}},
						}}},
					})))
					_ = conn.WriteMessage(websocket.TextMessage, []byte(formatTVMsg("timescale_update", []any{
						csID,
						map[string]any{"sds_1": map[string]any{"s": []any{
							map[string]any{"v": []any{float64(1700000000), 2498.0, 2500.0, 2497.0, 2499.0, 1.0}},
							map[string]any{"v": []any{float64(1700000060), 2499.0, 2501.0, 2498.0, 2500.0, 1.0}},
							map[string]any{"v": []any{float64(1700000120), 2500.0, 2502.0, 2499.0, 2501.0, 1.0}},
						}}},
					})))
				}
			}
		}
	}))
	defer srv.Close()

	p := NewTradingViewProvider()
	p.wsURL = "ws" + strings.TrimPrefix(srv.URL, "http")
	p.multiplexEnabled = true
	defer p.Close()

	candles, err := p.FetchCandlesWithFeed(context.Background(), "XAUUSD", "FOREXCOM", "M1", 3)
	if err != nil {
		t.Fatalf("FetchCandlesWithFeed: %v", err)
	}
	if len(candles) != 3 {
		t.Fatalf("len(candles) = %d, ingin 3 (guard partial du wajib menunggu timescale_update)", len(candles))
	}
}
