package tapguard

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// ErrReaderClosed is returned by an EventSource after Close.
var ErrReaderClosed = errors.New("tapguard: event reader is closed")

// EventSource delivers events from the eBPF program.
type EventSource interface {
	// ReadEvent blocks until the next event. It returns ErrReaderClosed after
	// Close.
	ReadEvent() (Event, error)
	// Close unblocks ReadEvent.
	Close() error
}

// Serve feeds events from source into binder and refreshes the bindings at
// the given interval, until ctx is done. It closes source before it returns.
// A nil logger means slog.Default.
func Serve(
	ctx context.Context, source EventSource, binder *Binder, refreshEvery time.Duration, logger *slog.Logger,
) error {
	if logger == nil {
		logger = slog.Default()
	}

	logger = logger.With("component", "tapguard")

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan struct{})

	go func() {
		defer close(done)

		ticker := time.NewTicker(refreshEvery)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				_ = source.Close()

				return
			case <-ticker.C:
				if err := binder.Refresh(); err != nil {
					logger.Warn("refreshing bindings", "error", err)
				}
			}
		}
	}()

	defer func() {
		cancel()
		<-done
	}()

	for {
		event, err := source.ReadEvent()
		if err != nil {
			if errors.Is(err, ErrReaderClosed) {
				return nil
			}

			return fmt.Errorf("reading tapguard events: %w", err)
		}

		if err := binder.HandleEvent(event); err != nil {
			logger.Debug("rejected tapguard event", "ifindex", event.Ifindex, "error", err)
		}
	}
}
