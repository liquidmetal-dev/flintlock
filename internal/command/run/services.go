package run

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/liquidmetal-dev/flintlock/infrastructure/microvm"
	"github.com/liquidmetal-dev/flintlock/internal/config"
	"github.com/liquidmetal-dev/flintlock/pkg/log"
)

type Services struct {
	Wiring         Wiring
	ServeAPI       func(context.Context, *config.Config, *SharedApp, time.Time) error
	RunControllers func(context.Context, *config.Config, *SharedApp)
}

func DefaultServices() Services {
	return Services{
		Wiring:         DefaultWiring(),
		ServeAPI:       serveAPI,
		RunControllers: runControllers,
	}
}

// Start returns an error before it starts a goroutine, so that a failed start
// leaves nothing in wg.
func (s Services) Start(
	ctx context.Context,
	cancel context.CancelFunc,
	wg *sync.WaitGroup,
	cfg *config.Config,
	volumeCaps microvm.VolumeCapabilities,
	startTime time.Time,
) error {
	logger := log.GetLogger(ctx)

	if !cfg.DisableAPI {
		if err := cfg.TLS.Validate(); err != nil {
			return fmt.Errorf("validating tls config: %w", err)
		}
	}

	if !NeedsApp(cfg) {
		return nil
	}

	shared, err := s.Wiring.Build(cfg, volumeCaps)
	if err != nil {
		return fmt.Errorf("building application: %w", err)
	}

	if !cfg.DisableAPI {
		wg.Add(1)

		go func() {
			defer wg.Done()

			if err := s.ServeAPI(ctx, cfg, shared, startTime); err != nil {
				logger.Errorf("failed serving api: %v", err)
				// Cancel all processes if at least one fails.
				cancel()
			}
		}()
	}

	if !cfg.DisableReconcile {
		wg.Add(1)

		go func() {
			defer wg.Done()

			s.RunControllers(ctx, cfg, shared)
		}()
	}

	return nil
}
