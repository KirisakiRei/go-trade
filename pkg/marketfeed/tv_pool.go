package marketfeed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ila-engine/pkg/indicators"

	"github.com/gorilla/websocket"
)

const (
	defaultTVPoolMaxConns          = 6
	defaultTVPoolMaxSessionsPerCon = 4
	tvPoolMinDialGap               = 250 * time.Millisecond
	tvPoolDialTimeout              = 6 * time.Second
	tvPoolWriteTimeout             = 10 * time.Second
	tvPoolReadIdleTimeout          = 90 * time.Second
	tvPoolMaxConsecTimeouts        = 3
	tvPoolSessionBuffer            = 64
)

var (
	errTVConnClosed  = errors.New("tradingview websocket connection closed")
	errTVPoolFull    = errors.New("tradingview websocket pool saturated")
	errTVReadTimeout = errors.New("tradingview websocket read timeout")
)

type tvFrame struct {
	method string
	raw    map[string]any
}

type tvSession struct {
	id       string
	conn     *tvConn
	events   chan tvFrame
	closedMu sync.Mutex
	closed   bool
}

func (s *tvSession) send(funcName string, params []any) error {
	return s.conn.writeText(formatTVMsg(funcName, params))
}

func (s *tvSession) close() {
	s.closedMu.Lock()
	if s.closed {
		s.closedMu.Unlock()
		return
	}
	s.closed = true
	s.closedMu.Unlock()

	s.conn.removeSession(s.id)
	_ = s.conn.writeText(formatTVMsg("chart_delete_session", []any{s.id}))
}

type tvConn struct {
	ws             *websocket.Conn
	pool           *tvConnPool
	writeMu        sync.Mutex
	consecTimeouts atomic.Int32

	sessMu   sync.RWMutex
	sessions map[string]*tvSession
	closed   bool
	done     chan struct{}
	doneOnce sync.Once
}

func (c *tvConn) writeText(msg string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	select {
	case <-c.done:
		return errTVConnClosed
	default:
	}
	_ = c.ws.SetWriteDeadline(time.Now().Add(tvPoolWriteTimeout))
	if err := c.ws.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
		c.fail()
		return err
	}
	return nil
}

func (c *tvConn) tryRegister(csID string, maxSessions int) (*tvSession, bool) {
	c.sessMu.Lock()
	defer c.sessMu.Unlock()
	if c.closed || len(c.sessions) >= maxSessions {
		return nil, false
	}
	sess := &tvSession{
		id:     csID,
		conn:   c,
		events: make(chan tvFrame, tvPoolSessionBuffer),
	}
	c.sessions[csID] = sess
	return sess, true
}

func (c *tvConn) sessionCount() (int, bool) {
	c.sessMu.RLock()
	defer c.sessMu.RUnlock()
	return len(c.sessions), !c.closed
}

func (c *tvConn) removeSession(csID string) {
	c.sessMu.Lock()
	delete(c.sessions, csID)
	c.sessMu.Unlock()
}

func (c *tvConn) fail() {
	c.doneOnce.Do(func() {
		c.sessMu.Lock()
		c.closed = true
		c.sessions = make(map[string]*tvSession)
		c.sessMu.Unlock()
		close(c.done)
		_ = c.ws.Close()
		if c.pool != nil {
			c.pool.removeConn(c)
		}
	})
}

func (c *tvConn) readLoop() {
	defer c.fail()
	for {
		_ = c.ws.SetReadDeadline(time.Now().Add(tvPoolReadIdleTimeout))
		_, msgBytes, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		for _, part := range tvMsgRegex.Split(string(msgBytes), -1) {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if strings.HasPrefix(part, "~h~") {
				_ = c.writeText(fmt.Sprintf("~m~%d~m~%s", len(part), part))
				continue
			}

			var raw map[string]any
			if err := json.Unmarshal([]byte(part), &raw); err != nil {
				continue
			}
			method, _ := raw["m"].(string)
			params, _ := raw["p"].([]any)
			if method == "" {
				continue
			}
			var csID string
			if len(params) > 0 {
				csID, _ = params[0].(string)
			}

			c.sessMu.RLock()
			sess := c.sessions[csID]
			c.sessMu.RUnlock()
			if sess == nil {
				if method == "critical_error" || method == "protocol_error" {
					return
				}
				continue
			}
			if method == "timescale_update" || method == "du" {
				c.consecTimeouts.Store(0)
			}

			frame := tvFrame{method: method, raw: raw}
			select {
			case sess.events <- frame:
			default:
				select {
				case <-sess.events:
				default:
				}
				select {
				case sess.events <- frame:
				default:
				}
			}
		}
	}
}

type tvConnPool struct {
	wsURL              string
	headers            http.Header
	maxConns           int
	maxSessionsPerConn int

	mu         sync.Mutex
	conns      []*tvConn
	dialing    int
	dialNotify chan struct{}
	dialMu     sync.Mutex
	lastDial   time.Time
}

func newTVConnPool(wsURL string, headers http.Header, maxConns, maxSessionsPerConn int) *tvConnPool {
	if maxConns <= 0 {
		maxConns = defaultTVPoolMaxConns
	}
	if maxConns > 8 {
		maxConns = 8
	}
	if maxSessionsPerConn <= 0 {
		maxSessionsPerConn = defaultTVPoolMaxSessionsPerCon
	}
	if maxSessionsPerConn > 20 {
		maxSessionsPerConn = 20
	}
	return &tvConnPool{
		wsURL:              wsURL,
		headers:            headers.Clone(),
		maxConns:           maxConns,
		maxSessionsPerConn: maxSessionsPerConn,
	}
}

func (p *tvConnPool) removeConn(target *tvConn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := p.conns[:0]
	for _, c := range p.conns {
		if c != target {
			kept = append(kept, c)
		}
	}
	p.conns = kept
}

func (p *tvConnPool) acquireSession(ctx context.Context) (*tvSession, error) {
	csID := randomTVSessionID("cs_")
	for {
		if sess := p.tryAcquireExisting(csID); sess != nil {
			return sess, nil
		}

		p.mu.Lock()
		if sess := p.tryAcquireLocked(csID); sess != nil {
			p.mu.Unlock()
			return sess, nil
		}
		if len(p.conns)+p.dialing >= p.maxConns {
			if p.dialing > 0 {
				if p.dialNotify == nil {
					p.dialNotify = make(chan struct{})
				}
				waitCh := p.dialNotify
				p.mu.Unlock()
				select {
				case <-waitCh:
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			p.mu.Unlock()
			return nil, errTVPoolFull
		}
		p.dialing++
		p.mu.Unlock()
		break
	}
	defer func() {
		p.mu.Lock()
		p.dialing--
		if p.dialNotify != nil {
			close(p.dialNotify)
			p.dialNotify = nil
		}
		p.mu.Unlock()
	}()

	if !isLocalWSURL(p.wsURL) {
		p.dialMu.Lock()
		wait := time.Duration(0)
		if !p.lastDial.IsZero() {
			wait = tvPoolMinDialGap - time.Since(p.lastDial)
		}
		if wait > 0 {
			p.lastDial = time.Now().Add(wait)
		} else {
			p.lastDial = time.Now()
		}
		p.dialMu.Unlock()
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
	}

	if sess := p.tryAcquireExisting(csID); sess != nil {
		return sess, nil
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, tvPoolDialTimeout)
	ws, _, err := websocket.DefaultDialer.DialContext(dialCtx, p.wsURL, p.headers)
	dialCancel()
	if err != nil {
		if ctx.Err() == nil {
			if sess := p.tryAcquireExisting(csID); sess != nil {
				return sess, nil
			}
		}
		return nil, fmt.Errorf("failed to connect to TradingView websocket pool: %w", err)
	}

	conn := &tvConn{
		ws:       ws,
		pool:     p,
		sessions: make(map[string]*tvSession),
		done:     make(chan struct{}),
	}
	if err := conn.writeText(formatTVMsg("set_auth_token", []any{"unauthorized_user_token"})); err != nil {
		conn.fail()
		return nil, err
	}
	if err := conn.writeText(formatTVMsg("set_locale", []any{"en", "US"})); err != nil {
		conn.fail()
		return nil, err
	}

	sess, ok := conn.tryRegister(csID, p.maxSessionsPerConn)
	if !ok {
		conn.fail()
		return nil, errTVPoolFull
	}

	p.mu.Lock()
	p.conns = append(p.conns, conn)
	p.mu.Unlock()

	go conn.readLoop()
	return sess, nil
}

func (p *tvConnPool) tryAcquireExisting(csID string) *tvSession {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tryAcquireLocked(csID)
}

func (p *tvConnPool) tryAcquireLocked(csID string) *tvSession {
	var best *tvConn
	bestCount := p.maxSessionsPerConn
	for _, c := range p.conns {
		count, alive := c.sessionCount()
		if !alive || count >= p.maxSessionsPerConn {
			continue
		}
		if best == nil || count < bestCount {
			best = c
			bestCount = count
		}
	}
	if best == nil {
		return nil
	}
	sess, ok := best.tryRegister(csID, p.maxSessionsPerConn)
	if !ok {
		return nil
	}
	return sess
}

func (p *tvConnPool) close() {
	p.mu.Lock()
	conns := append([]*tvConn(nil), p.conns...)
	p.conns = nil
	p.mu.Unlock()
	for _, c := range conns {
		c.fail()
	}
}

func isLocalWSURL(raw string) bool {
	return strings.Contains(raw, "127.0.0.1") || strings.Contains(raw, "localhost")
}

func envBoolDefault(key string, fallback bool) bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if raw == "" {
		return fallback
	}
	switch raw {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envIntDefault(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func (p *TradingViewProvider) getPool() *tvConnPool {
	if !p.multiplexEnabled {
		return nil
	}
	p.poolMu.Lock()
	defer p.poolMu.Unlock()
	if p.pool != nil && p.pool.wsURL == p.wsURL {
		return p.pool
	}
	if p.pool != nil {
		p.pool.close()
	}
	maxConns := p.poolMaxConns
	if maxConns <= 0 {
		maxConns = envIntDefault("TV_WS_POOL_CONNS", defaultTVPoolMaxConns)
	}
	maxSess := p.poolMaxSessions
	if maxSess <= 0 {
		maxSess = envIntDefault("TV_WS_MAX_SESSIONS_PER_CONN", defaultTVPoolMaxSessionsPerCon)
	}
	p.pool = newTVConnPool(p.wsURL, p.headers, maxConns, maxSess)
	return p.pool
}

// Close menutup seluruh koneksi WebSocket persisten pada TradingViewProvider.
func (p *TradingViewProvider) Close() {
	if p == nil {
		return
	}
	p.poolMu.Lock()
	pool := p.pool
	p.pool = nil
	p.poolMu.Unlock()
	if pool != nil {
		pool.close()
	}
}

func parseTVCandles(rawMap map[string]any, timeframe string) ([]indicators.Candle, bool) {
	pSlice, ok := rawMap["p"].([]any)
	if !ok || len(pSlice) < 2 {
		return nil, false
	}
	dataObj, ok := pSlice[1].(map[string]any)
	if !ok {
		return nil, false
	}
	sdsObj, ok := dataObj["sds_1"].(map[string]any)
	if !ok {
		return nil, false
	}
	barsList, ok := sdsObj["s"].([]any)
	if !ok || len(barsList) == 0 {
		return nil, false
	}

	now := time.Now().UTC()
	candles := make([]indicators.Candle, 0, len(barsList))
	for _, b := range barsList {
		barMap, ok := b.(map[string]any)
		if !ok {
			continue
		}
		vList, ok := barMap["v"].([]any)
		if !ok || len(vList) < 5 {
			continue
		}

		tsSec, _ := vList[0].(float64)
		openPrice, _ := vList[1].(float64)
		highPrice, _ := vList[2].(float64)
		lowPrice, _ := vList[3].(float64)
		closePrice, _ := vList[4].(float64)
		vol := 0.0
		if len(vList) >= 6 {
			vol, _ = vList[5].(float64)
		}
		if tsSec <= 0 {
			continue
		}

		candleTime := time.Unix(int64(tsSec), 0).UTC()
		isClosed := !now.Before(candleCloseTime(candleTime, timeframe))

		candles = append(candles, indicators.Candle{
			Timestamp: candleTime,
			Open:      openPrice,
			High:      highPrice,
			Low:       lowPrice,
			Close:     closePrice,
			Volume:    vol,
			IsClosed:  isClosed,
		})
	}
	if len(candles) == 0 {
		return nil, false
	}
	return candles, true
}

func tvProtocolError(raw map[string]any) string {
	params, _ := raw["p"].([]any)
	parts := make([]string, 0, len(params))
	for _, param := range params {
		if text, ok := param.(string); ok && text != "" {
			parts = append(parts, text)
		}
	}
	if len(parts) == 0 {
		return "no detail"
	}
	return strings.Join(parts, " ")
}

func (p *TradingViewProvider) fetchPooled(ctx context.Context, tvSymbol, timeframe, resolution string, limit int) ([]indicators.Candle, error) {
	pool := p.getPool()
	if pool == nil {
		return p.fetchEphemeral(ctx, tvSymbol, timeframe, resolution, limit)
	}

	sess, err := pool.acquireSession(ctx)
	if err != nil {
		if errors.Is(err, errTVPoolFull) {
			return p.fetchEphemeral(ctx, tvSymbol, timeframe, resolution, limit)
		}
		return nil, err
	}
	defer sess.close()

	symSpec, _ := json.Marshal(map[string]string{
		"symbol":     tvSymbol,
		"adjustment": "splits",
	})
	if err := sess.send("chart_create_session", []any{sess.id, ""}); err != nil {
		return nil, err
	}
	if err := sess.send("resolve_symbol", []any{sess.id, "sds_sym_1", "=" + string(symSpec)}); err != nil {
		return nil, err
	}
	if err := sess.send("create_series", []any{sess.id, "sds_1", "s1", "sds_sym_1", resolution, limit, ""}); err != nil {
		return nil, err
	}

	const readTimeout = 6 * time.Second
	timer := time.NewTimer(readTimeout)
	defer timer.Stop()

	var fallbackDU []indicators.Candle

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-sess.conn.done:
			return nil, errTVConnClosed
		case <-timer.C:
			if sess.conn.consecTimeouts.Add(1) >= tvPoolMaxConsecTimeouts {
				sess.conn.fail()
			}
			return nil, fmt.Errorf("%w (%s)", errTVReadTimeout, tvSymbol)
		case frame := <-sess.events:
			switch frame.method {
			case "symbol_error":
				return nil, fmt.Errorf("tradingview symbol_error (%s): %s", tvSymbol, tvProtocolError(frame.raw))
			case "series_error", "critical_error", "protocol_error":
				return nil, fmt.Errorf("tradingview %s (%s): %s", frame.method, tvSymbol, tvProtocolError(frame.raw))
			case "series_completed":
				if len(fallbackDU) > 0 {
					return ValidateCandles(fallbackDU)
				}
				continue
			}

			if frame.method != "timescale_update" && frame.method != "du" {
				continue
			}
			candles, ok := parseTVCandles(frame.raw, timeframe)
			if !ok {
				continue
			}
			// Guard terhadap paket live "du" 1 bar sebelum "timescale_update" penuh tiba.
			if frame.method == "du" && limit > 1 && len(candles) < limit {
				fallbackDU = candles
				continue
			}
			return ValidateCandles(candles)
		}
	}
}
