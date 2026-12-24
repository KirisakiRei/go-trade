//go:build linux

package sysmetrics

import (
	"context"
	"os"
	"syscall"
	"time"
)

func collectPlatform(ctx context.Context, s *Sample, diskPath string) {
	if t1, err := readProcStat(); err == nil {
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
			if t2, err2 := readProcStat(); err2 == nil {
				s.CPUPercent = computeCPUPercent(t1, t2)
			}
		}
	}

	if f, err := os.Open("/proc/meminfo"); err == nil {
		ms := parseProcMeminfo(f)
		_ = f.Close()
		s.RAMTotalMB = ms.ramTotalMB
		s.RAMUsedMB = ms.ramUsedMB
		s.RAMPercent = ms.ramPercent
		s.SwapTotalMB = ms.swapTotalMB
		s.SwapUsedMB = ms.swapUsedMB
	}

	if f, err := os.Open("/proc/loadavg"); err == nil {
		s.Load1, s.Load5, s.Load15 = parseProcLoadavg(f)
		_ = f.Close()
	}

	if f, err := os.Open("/proc/uptime"); err == nil {
		s.UptimeSec = parseProcUptime(f)
		_ = f.Close()
	}

	var st syscall.Statfs_t
	if err := syscall.Statfs(diskPath, &st); err == nil && st.Blocks > 0 {
		bsize := float64(st.Bsize)
		totalBytes := float64(st.Blocks) * bsize
		availBytes := float64(st.Bavail) * bsize
		usedBytes := totalBytes - availBytes
		if usedBytes < 0 {
			usedBytes = 0
		}
		const gb = 1024 * 1024 * 1024
		s.DiskTotalGB = round2(totalBytes / gb)
		s.DiskUsedGB = round2(usedBytes / gb)
		if totalBytes > 0 {
			s.DiskPercent = round1(usedBytes / totalBytes * 100)
		}
	}
}

func readProcStat() (cpuTimes, error) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return cpuTimes{}, err
	}
	defer func() { _ = f.Close() }()
	return parseProcStat(f)
}
