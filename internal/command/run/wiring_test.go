package run

import (
	"errors"
	"testing"

	. "github.com/onsi/gomega"

	"github.com/liquidmetal-dev/flintlock/core/application"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/infrastructure/microvm"
	"github.com/liquidmetal-dev/flintlock/internal/config"
)

type fakeApp struct {
	application.App
}

func TestWiringBuild_SharesOneApp(t *testing.T) {
	g := NewWithT(t)

	builtPorts := &ports.Collection{}
	builtApp := &fakeApp{}
	portsCalls, appCalls := 0, 0

	var appGotPorts *ports.Collection

	w := wiring{
		initPorts: func(_ *config.Config, _ microvm.VolumeCapabilities) (*ports.Collection, error) {
			portsCalls++

			return builtPorts, nil
		},
		initApp: func(_ *config.Config, p *ports.Collection) application.App {
			appCalls++
			appGotPorts = p

			return builtApp
		},
	}

	shared, err := w.build(&config.Config{}, nil)

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(portsCalls).To(Equal(1))
	g.Expect(appCalls).To(Equal(1))
	g.Expect(appGotPorts).To(BeIdenticalTo(builtPorts))
	g.Expect(shared.ports).To(BeIdenticalTo(builtPorts))
	g.Expect(shared.app).To(BeIdenticalTo(builtApp))
}

func TestWiringBuild_PortsError(t *testing.T) {
	g := NewWithT(t)

	errBoom := errors.New("boom")
	appCalls := 0

	w := wiring{
		initPorts: func(_ *config.Config, _ microvm.VolumeCapabilities) (*ports.Collection, error) {
			return nil, errBoom
		},
		initApp: func(_ *config.Config, _ *ports.Collection) application.App {
			appCalls++

			return &fakeApp{}
		},
	}

	shared, err := w.build(&config.Config{}, nil)

	g.Expect(shared).To(BeNil())
	g.Expect(errors.Is(err, errBoom)).To(BeTrue())
	g.Expect(err.Error()).To(ContainSubstring("initialising ports"))
	g.Expect(appCalls).To(Equal(0))
}

func TestNeedsApp(t *testing.T) {
	tests := []struct {
		name             string
		disableAPI       bool
		disableReconcile bool
		expected         bool
	}{
		{name: "api and reconcile enabled", expected: true},
		{name: "only reconcile enabled", disableAPI: true, expected: true},
		{name: "only api enabled", disableReconcile: true, expected: true},
		{name: "both disabled", disableAPI: true, disableReconcile: true, expected: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			cfg := &config.Config{DisableAPI: tc.disableAPI, DisableReconcile: tc.disableReconcile}

			g.Expect(needsApp(cfg)).To(Equal(tc.expected))
		})
	}
}
