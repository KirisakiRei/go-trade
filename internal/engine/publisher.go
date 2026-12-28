package engine

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"ila-engine/internal/market"
	"ila-engine/internal/signal"
	"ila-engine/pkg/ila"
	"ila-engine/pkg/marketfeed"
)

// Publisher menerbitkan sinyal untuk satu strategi.
//
// Ia memegang satu slot per (symbol, htf, ltf): satu setup hanya boleh punya
// satu sinyal aktif. Slot inilah yang membuat engine bisa mengirim CANCELLED,
// EXPIRED, dan SUPERSEDED tanpa menyimpan posisi atau hasil trading.
type Publisher struct {
	eval    Evaluator
	reg     *Registry
	version Version
	log     *slog.Logger
	now     func() time.Time

	mu          sync.Mutex
	broadcastMu sync.Mutex
	seq         int64
	slots       map[string]*slotState
	// gagalPada mencatat kapan slot terakhir gagal, untuk membatasi log.
	gagalPada map[string]time.Time

	pakaiJadwalLilin bool
	bufferLilin      time.Duration

	// evaluasiTerakhir mencatat kapan tabel evaluasi terakhir dicatat, supaya
	// log denyut tetap ringkas (satu baris per menit) walau scan jalan tiap
	// beberapa detik. Tanpa denyut, engine yang diam tidak bisa dibedakan
	// antara "tidak ada setup" dan "tidak dievaluasi sama sekali".
	evaluasiTerakhir time.Time
	evaluasiMenit    int

	// dimatikanSemua mencatat simbol yang seluruh pasangannya dimatikan agar
	// peringatan hanya muncul sekali, bukan tiap menit.
	dimatikanSemua map[string]struct{}

	// feed memilih sumber candle per simbol. Nil berarti engine memakai
	// pemetaan bawaan penyedia data (perilaku lama).
	feed FeedRouter

	// scanWorkers menentukan jumlah goroutine paralel saat mengevaluasi slot
	// yang due dalam satu siklus scan (default 8).
	scanWorkers int
}

// FeedRouter menetapkan dan melaporkan feed candle per simbol.
//
// Dipenuhi marketfeed.MultiFeedProvider. Antarmuka kecil ini menjaga package
// engine tetap tidak bergantung pada detail penyedia data.
type FeedRouter interface {
	SetSymbolFeed(symbol, feed string)
	FeedFor(symbol string) string
}

// slotState mencatat slot sinyal beserta identitas simbolnya, supaya sinyal
// kedaluwarsa bisa dikirim lengkap ke Runner.
type slotState struct {
	slot            signal.Slot
	sym             string
	htf             string
	ltf             string
	feed            string
	lastStatus      signal.Status
	lastEvaluatedAt time.Time
	lastReadyBreak  time.Time
	lastReadyDir    string
}

// NewPublisher merangkai evaluator dengan registry pelanggan.
func NewPublisher(eval Evaluator, reg *Registry, version Version, log *slog.Logger) *Publisher {
	return &Publisher{
		eval:      eval,
		reg:       reg,
		version:   version,
		log:       log,
		now:       func() time.Time { return time.Now().UTC() },
		slots:     make(map[string]*slotState),
		gagalPada: make(map[string]time.Time),
	}
}

// DenganJadwalLilin menyalakan evaluasi berbasis penutupan lilin.
func (p *Publisher) DenganJadwalLilin(buffer time.Duration) *Publisher {
	p.pakaiJadwalLilin = true
	p.bufferLilin = buffer
	return p
}

// DenganFeedRouter menyuntikkan pemilih feed candle per simbol.
func (p *Publisher) DenganFeedRouter(fr FeedRouter) *Publisher {
	p.feed = fr
	return p
}

// DenganScanWorkers mengatur jumlah pekerja paralel scan (clamp 1..16).
func (p *Publisher) DenganScanWorkers(n int) *Publisher {
	if n < 1 {
		n = 1
	}
	if n > 16 {
		n = 16
	}
	p.scanWorkers = n
	return p
}

// terapkanFeed menyelaraskan feed penyedia data dengan permintaan Runner lalu
// mengembalikan feed efektif untuk simbol tersebut.
//
// Nilai kosong ikut diterapkan: bila admin mengosongkan feed sebuah pair, engine
// harus kembali ke pemetaan bawaannya, bukan memakai pilihan lama selamanya.
func (p *Publisher) terapkanFeed(symbol string) string {
	if _, inlineFeed := marketfeed.SplitTarget(symbol); inlineFeed != "" {
		return inlineFeed
	}
	if p.feed == nil {
		return ""
	}
	p.feed.SetSymbolFeed(symbol, p.reg.WantedFeed(symbol))
	return p.feed.FeedFor(symbol)
}

func cleanSymbol(target string) string {
	sym, _ := marketfeed.SplitTarget(target)
	if sym != "" {
		return sym
	}
	return target
}

// WithClock memakai jam buatan pada pengujian.
func (p *Publisher) WithClock(now func() time.Time) *Publisher {
	p.now = now
	return p
}

// Scan mengevaluasi semua simbol yang diminta pelanggan lalu menerbitkan
// perubahan sinyal. Aman dipanggil berulang.
func (p *Publisher) Scan(ctx context.Context) {
	now := p.now()

	symbols := p.reg.Symbols()
	if len(symbols) == 0 {
		// Tidak ada permintaan berarti tidak ada yang perlu dievaluasi.
		return
	}

	type evalJob struct {
		symbol string
		pair   Pair
	}
	marketOpen := market.StateOf(now.Weekday(), now.Hour()) == market.Open
	evaluated := make([]string, 0, len(symbols))
	jobs := make([]evalJob, 0, len(symbols)*2)
	for _, symbol := range symbols {
		is24x7 := p.isSymbol24x7(symbol)
		if !marketOpen && !is24x7 {
			continue
		}
		evaluated = append(evaluated, symbol)
		for _, pair := range p.pairsFor(symbol) {
			key := signal.Key(symbol, pair.HTF, pair.LTF)
			p.mu.Lock()
			st := p.slots[key]
			due := p.slotDue(st, pair, now, is24x7)
			p.mu.Unlock()
			if due {
				jobs = append(jobs, evalJob{symbol: symbol, pair: pair})
			}
		}
	}
	if len(jobs) == 1 {
		p.evaluateSlot(ctx, jobs[0].symbol, jobs[0].pair, now)
	} else if len(jobs) > 1 {
		// Prioritaskan LTF tercepat (M1 -> M5 -> M15 -> H1 -> H4) agar sinyal
		// timeframe kecil tidak mengantre di belakang timeframe besar saat
		// beberapa timeframe tutup bersamaan.
		sort.SliceStable(jobs, func(i, j int) bool {
			return marketfeed.ParseTimeframeDuration(jobs[i].pair.LTF) < marketfeed.ParseTimeframeDuration(jobs[j].pair.LTF)
		})
		workers := p.scanWorkers
		if workers <= 0 {
			workers = 8
		}
		if len(jobs) < workers {
			workers = len(jobs)
		}
		ch := make(chan evalJob, len(jobs))
		for _, j := range jobs {
			ch <- j
		}
		close(ch)
		var wg sync.WaitGroup
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func() {
				defer wg.Done()
				for j := range ch {
					if ctx.Err() != nil {
						return
					}
					p.evaluateSlot(ctx, j.symbol, j.pair, now)
				}
			}()
		}
		wg.Wait()
	}

	if len(evaluated) == 0 {
		// Pasar tutup dan tidak ada simbol 24/7: tidak ada evaluasi baru.
		// Sinyal yang sudah terbit dibiarkan sampai TTL-nya habis.
		p.expireAll(now)
		return
	}

	p.catatDenyut(now, evaluated)
	p.expireAll(now)
}

// isSymbol24x7 mengembalikan true untuk simbol kripto yang pasarnya buka 24/7,
// baik melalui penetapan feed bursa kripto dari admin maupun nama simbolnya.
func (p *Publisher) isSymbol24x7(symbol string) bool {
	baseSym, inlineFeed := marketfeed.SplitTarget(symbol)
	if marketfeed.IsCryptoFeed(inlineFeed) || marketfeed.IsCryptoFeed(p.reg.WantedFeed(symbol)) {
		return true
	}
	if p.feed != nil && marketfeed.IsCryptoFeed(p.feed.FeedFor(symbol)) {
		return true
	}
	return marketfeed.IsCryptoSymbol(baseSym)
}

// catatDenyut menulis satu baris ringkasan per menit: simbol yang dipantau,
// pasangan timeframe yang benar-benar dievaluasi, dan jumlah slot jatuh tempo.
//
// Ini satu-satunya cara membedakan "radar tidak ada setup" dari "radar tidak
// dievaluasi". Isinya sengaja ringkas agar tidak menenggelamkan log sinyal.
func (p *Publisher) catatDenyut(now time.Time, symbols []string) {
	menit := int(now.Unix() / 60)
	p.mu.Lock()
	if p.evaluasiMenit == menit {
		p.mu.Unlock()
		return
	}
	p.evaluasiMenit = menit
	p.mu.Unlock()

	total := 0
	rinci := make([]string, 0, len(symbols))
	for _, symbol := range symbols {
		pairs := p.pairsFor(symbol)
		total += len(pairs)
		label := fmt.Sprintf("%s:%d", symbol, len(pairs))
		if len(pairs) == 0 {
			// Nol pasangan berarti tidak ada slot yang akan dihitung: bisa
			// karena seluruh switch dimatikan, atau karena permintaan
			// pelanggan semuanya di luar aturan evaluator.
			label += "(mati)"
		}
		rinci = append(rinci, label)
	}

	p.log.Info("radar dievaluasi",
		"symbols", len(symbols), "slots", total, "rinci", strings.Join(rinci, " "))
}

// pairsFor menentukan pasangan timeframe yang dihitung untuk satu simbol.
//
// Aturan trading tetap pakai: pasangan yang boleh dievaluasi hanya yang ada di
// daftar evaluator. Permintaan pelanggan HANYA menyaring, tidak pernah
// menambah. Runner yang meminta pasangan di luar aturan ILA tidak akan membuat
// engine mengarang setup yang tidak sah.
func (p *Publisher) pairsFor(symbol string) []Pair {
	semua := p.eval.Pairs()
	diminta, dibatasi := p.reg.WantedPairs(symbol)
	if !dibatasi {
		return semua
	}

	sah := make(map[Pair]struct{}, len(semua))
	normSah := make(map[string]Pair, len(semua))
	for _, pair := range semua {
		sah[pair] = struct{}{}
		normSah[normTF(pair.HTF)+"|"+normTF(pair.LTF)] = pair
	}

	out := make([]Pair, 0, len(diminta))
	seen := make(map[Pair]struct{}, len(diminta))
	for _, pair := range diminta {
		if _, ok := sah[pair]; ok {
			if _, dup := seen[pair]; !dup {
				seen[pair] = struct{}{}
				out = append(out, pair)
			}
			continue
		}
		key := normTF(pair.HTF) + "|" + normTF(pair.LTF)
		if canon, ok := normSah[key]; ok {
			if _, dup := seen[canon]; !dup {
				seen[canon] = struct{}{}
				out = append(out, canon)
			}
		}
	}
	if len(out) == 0 {
		// Semua permintaan di luar aturan: jangan mengevaluasi apa pun,
		// tetapi juga jangan diam-diam kembali ke empat pasangan — itu
		// membuat pemfilteran tampak tidak berfungsi.
		//
		// Kasus ini juga menangkap simbol yang seluruh switch-nya dimatikan
		// (Opsi A): simbol tidak dievaluasi, dan dicatat sekali agar
		// operator tahu ini disengaja, bukan bug.
		p.catatDimatikanSemua(symbol)
		return nil
	}
	return out
}

// catatDimatikanSemua menulis satu peringatan saat seluruh pasangan satu
// simbol dimatikan, bukan satu baris tiap evaluasi.
func (p *Publisher) catatDimatikanSemua(symbol string) {
	p.mu.Lock()
	if p.dimatikanSemua == nil {
		p.dimatikanSemua = make(map[string]struct{})
	}
	_, sudah := p.dimatikanSemua[symbol]
	p.dimatikanSemua[symbol] = struct{}{}
	p.mu.Unlock()

	if sudah {
		return
	}
	p.log.Warn("seluruh pasangan simbol dimatikan",
		"evt", "pairs.semua.mati", "symbol", symbol,
		"akibat", "simbol tidak dievaluasi sampai switch dinyalakan lagi")
}

// evaluateSlot mengevaluasi satu slot lalu menerbitkan hasilnya.
func (p *Publisher) evaluateSlot(ctx context.Context, symbol string, pair Pair, now time.Time) {
	// Feed diselaraskan lebih dulu: evaluator harus membaca lilin dari broker
	// yang dipilih admin, bukan dari pemetaan bawaan.
	feed := p.terapkanFeed(symbol)

	res, err := p.eval.Evaluate(symbol, pair.HTF, pair.LTF)
	if err != nil {
		// Gagal mengambil data bukan sinyal. Dicatat paling sering sekali per
		// menit per slot: simbol yang salah ketik akan gagal terus dan tanpa
		// batas ini log engine tenggelam.
		p.logGagal(symbol, pair, err)
		return
	}
	if res == nil {
		return
	}

	status := mapStatus(p.eval.StrategyVersion(), res.Status)
	key := signal.Key(symbol, pair.HTF, pair.LTF)

	p.mu.Lock()
	st := p.slots[key]
	if st == nil {
		st = &slotState{sym: symbol, htf: pair.HTF, ltf: pair.LTF, feed: feed}
		p.slots[key] = st
	} else if feed != "" {
		st.feed = feed
	}
	st.lastEvaluatedAt = now
	st.lastStatus = status

	// Struktur batal: tarik sinyal yang sudah terbit.
	if status == signal.Invalidated {
		if id, pulled := st.slot.Invalidate(); pulled {
			p.mu.Unlock()
			p.broadcast(cancelled(id, st, now, "struktur setup batal"))
			return
		}
		p.mu.Unlock()
		return
	}

	// Status menunggu hanya untuk tampilan: dikirim sebagai status agar
	// dashboard bisa menunjukkan kemajuan, tetap tanpa harga dan tanpa izin
	// eksekusi (plans/04 §5).
	if status != signal.Ready {
		if !p.reg.WantsStatus(symbol) {
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()
		p.broadcastStatus(symbol, pair, status, now, res, feed)
		return
	}

	// Arah wajib jelas: tanpa BUY/SELL, Runner menolak sinyal dan menyisakan
	// baris mati di database.
	if res.Direction != "BUY" && res.Direction != "SELL" {
		p.log.Warn("setup siap tanpa arah jelas, dilewati",
			"symbol", symbol, "ltf", pair.LTF, "bias", res.Direction)
		p.mu.Unlock()
		return
	}

	if res.Entry <= 0 || res.StopLoss <= 0 || res.TakeProfit <= 0 {
		// Angka tidak lengkap tidak boleh terbit: Runner akan menolaknya.
		p.log.Warn("setup siap tanpa harga lengkap, dilewati",
			"symbol", symbol, "ltf", pair.LTF)
		p.mu.Unlock()
		return
	}

	// Cegah penerbitan ulang untuk candle konfirmasi CISD yang sama persis.
	if res.CISD != nil && !res.CISD.BreakTime.IsZero() {
		if st.lastReadyBreak.Equal(res.CISD.BreakTime) && st.lastReadyDir == res.Direction {
			p.mu.Unlock()
			return
		}
		st.lastReadyBreak = res.CISD.BreakTime
		st.lastReadyDir = res.Direction
	}

	pubNow := p.now()
	sig := signal.Signal{
		ID:          p.nextID(symbol, pair, pubNow),
		Symbol:      symbol,
		HTF:         pair.HTF,
		LTF:         pair.LTF,
		Status:      signal.Ready,
		Direction:   res.Direction,
		Entry:       res.Entry,
		StopLoss:    res.StopLoss,
		TakeProfit:  res.TakeProfit,
		RiskReward:  res.RiskReward,
		Summary:     res.Summary,
		NextAction:  res.NextAction,
		PublishedAt: pubNow,
		ExpiresAt:   pubNow.Add(signal.TTLUntuk(pair.LTF)),
	}
	action, previous := st.slot.Publish(sig)
	p.mu.Unlock()
	if previous != "" {
		p.broadcast(superseded(previous, st, pubNow))
	}
	p.broadcast(p.toOut(sig, action, res, feed))
}

// expireAll menarik sinyal yang lewat masa berlaku.
func (p *Publisher) expireAll(now time.Time) {
	p.mu.Lock()
	type expired struct {
		id string
		st *slotState
	}
	var list []expired
	for _, st := range p.slots {
		if id, ok := st.slot.Expire(now); ok {
			list = append(list, expired{id: id, st: st})
		}
	}
	p.mu.Unlock()

	for _, e := range list {
		p.broadcast(withAction(cancelled(e.id, e.st, now, "masa berlaku habis"), signal.ActionExpire))
	}
}

// Snapshot mengembalikan sinyal yang masih berlaku untuk simbol tertentu.
// Dipakai Runner yang baru terhubung agar tidak buta (plans/04 §8).
func (p *Publisher) Snapshot(symbols []string) []Signal {
	now := p.now()
	wanted := make(map[string]struct{}, len(symbols))
	for _, s := range symbols {
		wanted[s] = struct{}{}
	}
	all := len(wanted) == 0

	p.mu.Lock()
	defer p.mu.Unlock()

	out := make([]Signal, 0, len(p.slots))
	for _, st := range p.slots {
		active := st.slot.Active()
		if active == nil || !st.slot.Ready(now) {
			continue
		}
		if !all {
			baseSym := cleanSymbol(active.Symbol)
			_, okTarget := wanted[st.sym]
			_, okBase := wanted[baseSym]
			okQual := st.feed != "" && func() bool { _, ok := wanted[st.feed+":"+baseSym]; return ok }()
			if !okTarget && !okBase && !okQual {
				continue
			}
		}
		feed := st.feed
		if feed == "" {
			feed = p.terapkanFeed(active.Symbol)
		}
		out = append(out, p.toOut(*active, signal.ActionPublish, nil, feed))
	}
	return out
}

// ActiveCount menghitung sinyal yang masih hidup.
func (p *Publisher) ActiveCount() int {
	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, st := range p.slots {
		if st.slot.Ready(now) {
			n++
		}
	}
	return n
}

// logGagal mencatat kegagalan evaluasi dengan jeda agar tidak membanjiri log.
func (p *Publisher) logGagal(symbol string, pair Pair, err error) {
	key := signal.Key(symbol, pair.HTF, pair.LTF)
	now := p.now()

	p.mu.Lock()
	terakhir, ada := p.gagalPada[key]
	if ada && now.Sub(terakhir) < time.Minute {
		p.mu.Unlock()
		return
	}
	p.gagalPada[key] = now
	p.mu.Unlock()

	p.log.Warn("evaluasi gagal",
		"symbol", symbol, "htf", pair.HTF, "ltf", pair.LTF, "error", err.Error())
}

// broadcastStatus mengirim status menunggu dengan data struktur pendukung.
func (p *Publisher) broadcastStatus(symbol string, pair Pair, status signal.Status, now time.Time, res *Result, feed string) {
	dir := "NEUTRAL"
	var summary, nextAction, sequenceState, quarterInfo, ssmtResult string
	var htfSweep *ila.HTFSweep
	var cisd *ila.CISD

	if res != nil {
		if res.Direction != "" {
			dir = res.Direction
		}
		summary = res.Summary
		nextAction = res.NextAction
		htfSweep = res.HTFSweep
		cisd = res.CISD
		sequenceState = res.SequenceState
		quarterInfo = res.QuarterInfo
		ssmtResult = res.SSMTResult
	}

	p.broadcastMu.Lock()
	defer p.broadcastMu.Unlock()
	p.reg.Broadcast(Signal{
		ID:            statusID(p.eval.StrategyVersion(), symbol, pair),
		Symbol:        cleanSymbol(symbol),
		HTF:           pair.HTF,
		LTF:           pair.LTF,
		Status:        status,
		Action:        signal.ActionPublish,
		Direction:     dir,
		Summary:       summary,
		NextAction:    nextAction,
		HTFSweep:      htfSweep,
		CISD:          cisd,
		SequenceState: sequenceState,
		QuarterInfo:   quarterInfo,
		SSMTResult:    ssmtResult,
		FeedSource:    feed,
		PublishedAt:   now,
		ExpiresAt:     now.Add(signal.TTLUntuk(pair.LTF)),
	})
}

func (p *Publisher) slotDue(st *slotState, pair Pair, now time.Time, is24x7 bool) bool {
	if !p.pakaiJadwalLilin {
		return true
	}
	if st == nil || st.lastEvaluatedAt.IsZero() {
		return true
	}

	// ILA 3.0 mengevaluasi sentuhan HTF key level, quarter swing, SSMT, dan CISD
	// pada setiap penutupan candle LTF. Status READY_TO_ENTRY maupun INVALIDATED
	// tidak boleh menjatuhkan jadwal ke HTF agar bar LTF berikutnya tidak terlewat.
	tf := pair.HTF
	if p.eval.StrategyVersion() == "ila-3.0" || menungguLTF(st.lastStatus) {
		tf = pair.LTF
	}

	return isCandleClosedSince(tf, st.lastEvaluatedAt, now, p.bufferLilin, is24x7)
}

func isCandleClosedSince(tf string, lastEval, now time.Time, buffer time.Duration, is24x7 bool) bool {
	tClose := latestCandleCloseFor(tf, now.Add(-buffer), is24x7)
	if tClose.IsZero() {
		return true
	}
	tReady := tClose.Add(buffer)
	if now.Before(tReady) {
		return false
	}
	return lastEval.Before(tReady)
}

var nyLocation *time.Location

func init() {
	var err error
	nyLocation, err = time.LoadLocation("America/New_York")
	if err != nil {
		nyLocation = time.FixedZone("EST", -5*3600)
	}
}

func latestCandleClose(tf string, t time.Time) time.Time {
	return latestCandleCloseFor(tf, t, false)
}

func latestCandleCloseFor(tf string, t time.Time, is24x7 bool) time.Time {
	t = t.UTC()
	switch tf {
	case "M1", "1m", "1M":
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
	case "M5", "5m":
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), (t.Minute()/5)*5, 0, 0, time.UTC)
	case "M15", "15m":
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), (t.Minute()/15)*15, 0, 0, time.UTC)
	case "H1", "1H", "1h":
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, time.UTC)
	case "H4", "4H", "4h":
		if is24x7 {
			return time.Date(t.Year(), t.Month(), t.Day(), (t.Hour()/4)*4, 0, 0, 0, time.UTC)
		}
		// Forex tutup di 17/21/01/05/09/13 NY, sedangkan Gold/Index di 18/22/02/06/10/14 NY.
		// Ambil penutupan terbaru dari kedua jangkar agar tidak telat 3 jam di XAUUSD/USTEC.
		tInNY := t.In(nyLocation)
		nyHour := tInNY.Hour()
		closeFX := nyHour - ((nyHour - 1 + 24) % 4)
		closeMetal := nyHour - ((nyHour - 2 + 24) % 4)
		closeHour := closeFX
		if closeMetal > closeHour {
			closeHour = closeMetal
		}
		tCloseNY := time.Date(tInNY.Year(), tInNY.Month(), tInNY.Day(), closeHour, 0, 0, 0, nyLocation)
		return tCloseNY.UTC()
	case "D", "D1", "1D", "1d":
		if is24x7 {
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		}
		// Forex tutup 17:00 NY, Gold/Index (dan cycle New ILA 2.0) tutup 18:00 NY.
		tInNY := t.In(nyLocation)
		switch {
		case tInNY.Hour() >= 18:
			return time.Date(tInNY.Year(), tInNY.Month(), tInNY.Day(), 18, 0, 0, 0, nyLocation).UTC()
		case tInNY.Hour() >= 17:
			return time.Date(tInNY.Year(), tInNY.Month(), tInNY.Day(), 17, 0, 0, 0, nyLocation).UTC()
		default:
			prev := tInNY.AddDate(0, 0, -1)
			return time.Date(prev.Year(), prev.Month(), prev.Day(), 18, 0, 0, 0, nyLocation).UTC()
		}
	case "W", "W1", "1W", "1w":
		if is24x7 {
			days := (int(t.Weekday()) + 6) % 7
			return time.Date(t.Year(), t.Month(), t.Day()-days, 0, 0, 0, 0, time.UTC)
		}
		// Forex buka/rollover Minggu 17:00 NY, Gold/Index dan New ILA 2.0 Minggu 18:00 NY.
		tInNY := t.In(nyLocation)
		sun := tInNY.AddDate(0, 0, -int(tInNY.Weekday()))
		if tInNY.Weekday() == time.Sunday {
			switch {
			case tInNY.Hour() >= 18:
				return time.Date(sun.Year(), sun.Month(), sun.Day(), 18, 0, 0, 0, nyLocation).UTC()
			case tInNY.Hour() >= 17:
				return time.Date(sun.Year(), sun.Month(), sun.Day(), 17, 0, 0, 0, nyLocation).UTC()
			default:
				prevSun := sun.AddDate(0, 0, -7)
				return time.Date(prevSun.Year(), prevSun.Month(), prevSun.Day(), 18, 0, 0, 0, nyLocation).UTC()
			}
		}
		return time.Date(sun.Year(), sun.Month(), sun.Day(), 18, 0, 0, 0, nyLocation).UTC()
	default:
		return time.Time{}
	}
}

// statusID membentuk identitas tetap untuk status menunggu satu slot.
// ILA 2.0 mempertahankan format lama agar baris radar eksisting tetap utuh,
// sedangkan ILA 3.0 diberi awalan strategi agar kedua engine tidak saling timpa.
func statusID(strategy, symbol string, pair Pair) string {
	if strategy == "ila-3.0" {
		return "status-ila-3.0-" + symbol + "-" + pair.HTF + "-" + pair.LTF
	}
	return "status-" + symbol + "-" + pair.HTF + "-" + pair.LTF
}

func (p *Publisher) broadcast(sig Signal) {
	if sig.ID == "" {
		return
	}
	p.broadcastMu.Lock()
	defer p.broadcastMu.Unlock()
	p.reg.Broadcast(sig)
}

// nextID menambahkan nomor urut karena dua scan bisa terjadi pada nanodetik
// yang sama saat jam dipalsukan atau sistem sangat cepat.
func (p *Publisher) nextID(symbol string, pair Pair, now time.Time) string {
	p.seq++
	prefix := "sig"
	if p.eval != nil && p.eval.StrategyVersion() == "ila-3.0" {
		prefix = "sig-ila3"
	}
	baseSym, inlineFeed := marketfeed.SplitTarget(symbol)
	if inlineFeed != "" {
		tag := shortFeedTag(inlineFeed)
		return fmt.Sprintf("%s-%s-%s-%s-%s-%d-%d", prefix, tag, baseSym, pair.HTF, pair.LTF, now.UnixMilli(), p.seq)
	}
	return fmt.Sprintf("%s-%s-%s-%s-%d-%d", prefix, symbol, pair.HTF, pair.LTF, now.UnixNano(), p.seq)
}

func shortFeedTag(feed string) string {
	switch feed {
	case "BINANCE_FUTURES":
		return "BNF"
	case "BINANCE":
		return "BN"
	case "FOREXCOM":
		return "FXC"
	case "ICMARKETS":
		return "ICM"
	case "PEPPERSTONE":
		return "PEP"
	default:
		if len(feed) > 6 {
			return feed[:6]
		}
		return feed
	}
}

func withAction(sig Signal, action signal.Action) Signal {
	sig.Action = action
	return sig
}

func cancelled(id string, st *slotState, now time.Time, reason string) Signal {
	return Signal{
		ID: id, Symbol: cleanSymbol(st.sym), HTF: st.htf, LTF: st.ltf,
		FeedSource: st.feed,
		Action:     signal.ActionCancel, Reason: reason, PublishedAt: now,
	}
}

func superseded(id string, st *slotState, now time.Time) Signal {
	return Signal{
		ID: id, Symbol: cleanSymbol(st.sym), HTF: st.htf, LTF: st.ltf,
		FeedSource: st.feed,
		Action:     signal.ActionSupersede, Reason: "digantikan sinyal baru", PublishedAt: now,
	}
}

func (p *Publisher) toOut(sig signal.Signal, action signal.Action, res *Result, feed string) Signal {
	out := Signal{
		ID: sig.ID, Symbol: cleanSymbol(sig.Symbol), HTF: sig.HTF, LTF: sig.LTF,
		Status: sig.Status, Action: action, Direction: sig.Direction,
		Entry: sig.Entry, StopLoss: sig.StopLoss, TakeProfit: sig.TakeProfit,
		RiskReward: sig.RiskReward, Summary: sig.Summary, NextAction: sig.NextAction,
		PublishedAt: sig.PublishedAt, ExpiresAt: sig.ExpiresAt,
		FeedSource: feed,
	}
	if res != nil {
		out.PassedMinRR = res.PassedMinRR
		out.SetupType = res.SetupType
		out.SequenceState = res.SequenceState
		out.CriticalZoneTP = res.CriticalZoneTP
		out.FinalZoneTP = res.FinalZoneTP
		out.QuarterInfo = res.QuarterInfo
		out.SSMTResult = res.SSMTResult
		out.HTFSweep = res.HTFSweep
		out.CISD = res.CISD
	}
	return out
}
