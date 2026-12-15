package run

import (
	"fmt"

	"github.com/liquidmetal-dev/flintlock/core/application"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/infrastructure/microvm"
	"github.com/liquidmetal-dev/flintlock/internal/config"
	"github.com/liquidmetal-dev/flintlock/internal/inject"
)

// SharedApp must be the only app in the daemon: its microvm and snapshot locks
// coordinate only the work that goes through it.
type SharedApp struct {
	Ports *ports.Collection
	App   application.App
}

type Wiring struct {
	InitPorts func(*config.Config, microvm.VolumeCapabilities) (*ports.Collection, error)
	InitApp   func(*config.Config, *ports.Collection) application.App
}

func DefaultWiring() Wiring {
	return Wiring{
		InitPorts: inject.InitializePorts,
		InitApp:   inject.InitializeApp,
	}
}

func (w Wiring) Build(cfg *config.Config, volumeCaps microvm.VolumeCapabilities) (*SharedApp, error) {
	collection, err := w.InitPorts(cfg, volumeCaps)
	if err != nil {
		return nil, fmt.Errorf("initialising ports: %w", err)
	}

	return &SharedApp{Ports: collection, App: w.InitApp(cfg, collection)}, nil
}

func NeedsApp(cfg *config.Config) bool {
	return !cfg.DisableAPI || !cfg.DisableReconcile
}
