package main

import (
	"testing"
	"time"
)

func TestNextScanDelayAlignsToMinuteCloseBuffer(t *testing.T) {
	buf := 1500 * time.Millisecond
	interval := 5 * time.Second

	cases := []struct {
		name string
		now  time.Time
		want time.Duration
	}{
		{
			name: "before buffer in current minute hits exact buffer",
			now:  time.Date(2026, 12, 15, 16, 7, 0, 200*int(time.Millisecond), time.UTC),
			want: 1300 * time.Millisecond,
		},
		{
			name: "near end of minute wakes right after next minute close plus buffer",
			now:  time.Date(2026, 12, 15, 16, 6, 58, 500*int(time.Millisecond), time.UTC),
			want: 3000 * time.Millisecond,
		},
		{
			name: "mid minute respects fallback interval",
			now:  time.Date(2026, 12, 15, 16, 7, 10, 0, time.UTC),
			want: 5 * time.Second,
		},
		{
			name: "exact buffer timestamp targets next minute capped by interval",
			now:  time.Date(2026, 12, 15, 16, 7, 1, 500*int(time.Millisecond), time.UTC),
			want: 5 * time.Second,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := nextScanDelay(tc.now, buf, interval)
			if got != tc.want {
				t.Fatalf("nextScanDelay(%s) = %v, want %v", tc.now.Format(time.RFC3339Nano), got, tc.want)
			}
		})
	}
}
