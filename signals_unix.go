//go:build !windows

package snappy

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// newSignalContext returns a context cancelled on SIGINT/SIGTERM.
func newSignalContext(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
}
