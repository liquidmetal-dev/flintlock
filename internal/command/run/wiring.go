package run

import (
	"fmt"

	"github.com/liquidmetal-dev/flintlock/core/application"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/infrastructure/microvm"
	"github.com/liquidmetal-dev/flintlock/internal/config"
	"github.com/liquidmetal-dev/flintlock/internal/inject"
)

// sharedApp is the one app of the daemon. The gRPC API and both controllers
// must use the same app, because its microvm and snapshot locks only
// coordinate work that goes through that app.
type sharedApp struct {
	ports *ports.Collection
	app   application.App
}

type wiring struct {
	initPorts func(*config.Config, microvm.VolumeCapabilities) (*ports.Collection, error)
	initApp   func(*config.Config, *ports.Collection) application.App
}

func defaultWiring() wiring {
	return wiring{
		initPorts: inject.InitializePorts,
		initApp:   inject.InitializeApp,
	}
}

func (w wiring) build(cfg *config.Config, volumeCaps microvm.VolumeCapabilities) (*sharedApp, error) {
	p, err := w.initPorts(cfg, volumeCaps)
	if err != nil {
		return nil, fmt.Errorf("initialising ports: %w", err)
	}

	return &sharedApp{ports: p, app: w.initApp(cfg, p)}, nil
}

func needsApp(cfg *config.Config) bool {
	return !cfg.DisableAPI || !cfg.DisableReconcile
}
