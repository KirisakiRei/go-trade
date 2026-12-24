//go:build !linux

package sysmetrics

import "context"

func collectPlatform(_ context.Context, _ *Sample, _ string) {}
