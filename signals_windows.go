//go:build windows

package snappy

import (
	"context"
	"os"
	"os/signal"
)

// newSignalContext returns a context cancelled on SIGINT (Ctrl+C).
// Windows has no SIGTERM delivery to console processes in the usual
// sense, so it is intentionally omitted here.
func newSignalContext(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, os.Interrupt)
}
