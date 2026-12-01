//go:build !darwin

package main

import (
	"context"
	"log/slog"
)

func startPowerGuard(_ context.Context, _ string, _ *slog.Logger) func() {
	return func() {}
}
