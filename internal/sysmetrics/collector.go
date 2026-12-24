package sysmetrics

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// EventName harus cocok dengan pengenal pada logingest di platform (VPS 2).
const EventName = "sys.metrics"

// Interval default pengiriman metrik VPS 1: 5 menit agar hemat CPU, bandwidth, dan storage.
const Interval = 5 * time.Minute

// Sample merepresentasikan satu potret kondisi resource host VPS 1.
type Sample struct {
	Event       string    `json:"evt"`
	Node        string    `json:"node"`
	SampledAt   time.Time `json:"sampled_at"`
	CPUPercent  float32   `json:"cpu_percent"`
	RAMUsedMB   uint32    `json:"ram_used_mb"`
	RAMTotalMB  uint32    `json:"ram_total_mb"`
	RAMPercent  float32   `json:"ram_percent"`
	SwapUsedMB  uint32    `json:"swap_used_mb"`
	SwapTotalMB uint32    `json:"swap_total_mb"`
	DiskUsedGB  float32   `json:"disk_used_gb"`
	DiskTotalGB float32   `json:"disk_total_gb"`
	DiskPercent float32   `json:"disk_percent"`
	Load1       float32   `json:"load_1"`
	Load5       float32   `json:"load_5"`
	Load15      float32   `json:"load_15"`
	UptimeSec   uint64    `json:"uptime_sec"`
	CPUCores    uint16    `json:"cpu_cores"`
	Goroutines  uint32    `json:"goroutines"`
}

// Collect mengambil potret pemakaian resource lokal tanpa dependency eksternal.
func Collect(ctx context.Context, node string, diskPath string) Sample {
	if diskPath == "" {
		diskPath = "/"
	}
	s := Sample{
		Event:      EventName,
		Node:       node,
		SampledAt:  time.Now().UTC(),
		CPUCores:   uint16(runtime.NumCPU()),
		Goroutines: uint32(runtime.NumGoroutine()),
	}
	collectPlatform(ctx, &s, diskPath)
	return s
}

// RunLoop mengirim satu sampel setiap interval lewat callback send (mis. pengirim.Kirim).
// Bersifat best-effort dan non-blocking sehingga tidak pernah memengaruhi eksekusi trading.
func RunLoop(ctx context.Context, node string, interval time.Duration, send func(time.Time, []byte)) {
	if send == nil {
		return
	}
	if interval <= 0 {
		interval = Interval
	}

	emit := func() {
		sampleCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		s := Collect(sampleCtx, node, "/")
		raw, err := json.Marshal(s)
		if err != nil {
			return
		}
		send(s.SampledAt, raw)
	}

	// Tunggu sebentar agar koneksi gRPC logsync sempat terbuka lebih dulu.
	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Second):
	}
	emit()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			emit()
		}
	}
}

type cpuTimes struct {
	idle  uint64
	total uint64
}

func parseProcStat(r io.Reader) (cpuTimes, error) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return cpuTimes{}, fmt.Errorf("baris cpu /proc/stat terlalu pendek")
		}
		var vals []uint64
		var total uint64
		for _, f := range fields[1:] {
			v, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				return cpuTimes{}, err
			}
			vals = append(vals, v)
			total += v
		}
		idle := vals[3]
		if len(vals) > 4 {
			idle += vals[4]
		}
		return cpuTimes{idle: idle, total: total}, nil
	}
	if err := sc.Err(); err != nil {
		return cpuTimes{}, err
	}
	return cpuTimes{}, fmt.Errorf("baris cpu tidak ditemukan")
}

func computeCPUPercent(a, b cpuTimes) float32 {
	if b.total <= a.total {
		return 0
	}
	totalDelta := float64(b.total - a.total)
	idleDelta := float64(0)
	if b.idle > a.idle {
		idleDelta = float64(b.idle - a.idle)
	}
	busy := (1 - idleDelta/totalDelta) * 100
	if busy < 0 {
		busy = 0
	}
	if busy > 100 {
		busy = 100
	}
	return round1(busy)
}

type memStats struct {
	ramTotalMB  uint32
	ramUsedMB   uint32
	ramPercent  float32
	swapTotalMB uint32
	swapUsedMB  uint32
}

func parseProcMeminfo(r io.Reader) memStats {
	vals := make(map[string]uint64, 8)
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		switch key {
		case "MemTotal", "MemAvailable", "MemFree", "Buffers", "Cached", "SwapTotal", "SwapFree":
			fields := strings.Fields(line[colon+1:])
			if len(fields) == 0 {
				continue
			}
			if kb, err := strconv.ParseUint(fields[0], 10, 64); err == nil {
				vals[key] = kb
			}
		}
	}

	memTotal := vals["MemTotal"]
	memAvail, hasAvail := vals["MemAvailable"]
	if !hasAvail {
		memAvail = vals["MemFree"] + vals["Buffers"] + vals["Cached"]
	}
	if memAvail > memTotal {
		memAvail = memTotal
	}
	memUsed := memTotal - memAvail

	swapTotal := vals["SwapTotal"]
	swapFree := vals["SwapFree"]
	if swapFree > swapTotal {
		swapFree = swapTotal
	}
	swapUsed := swapTotal - swapFree

	var ramPct float32
	if memTotal > 0 {
		ramPct = round1(float64(memUsed) / float64(memTotal) * 100)
	}

	return memStats{
		ramTotalMB:  uint32(memTotal / 1024),
		ramUsedMB:   uint32(memUsed / 1024),
		ramPercent:  ramPct,
		swapTotalMB: uint32(swapTotal / 1024),
		swapUsedMB:  uint32(swapUsed / 1024),
	}
}

func parseProcLoadavg(r io.Reader) (float32, float32, float32) {
	sc := bufio.NewScanner(r)
	if !sc.Scan() {
		return 0, 0, 0
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 3 {
		return 0, 0, 0
	}
	l1, _ := strconv.ParseFloat(fields[0], 64)
	l5, _ := strconv.ParseFloat(fields[1], 64)
	l15, _ := strconv.ParseFloat(fields[2], 64)
	return round2(l1), round2(l5), round2(l15)
}

func parseProcUptime(r io.Reader) uint64 {
	sc := bufio.NewScanner(r)
	if !sc.Scan() {
		return 0
	}
	fields := strings.Fields(sc.Text())
	if len(fields) == 0 {
		return 0
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || sec < 0 {
		return 0
	}
	return uint64(sec)
}

func round1(v float64) float32 {
	return float32(int64(v*10+0.5)) / 10
}

func round2(v float64) float32 {
	return float32(int64(v*100+0.5)) / 100
}
