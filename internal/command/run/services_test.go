package run_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	. "github.com/onsi/gomega"

	"github.com/liquidmetal-dev/flintlock/core/application"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/infrastructure/microvm"
	"github.com/liquidmetal-dev/flintlock/internal/command/run"
	"github.com/liquidmetal-dev/flintlock/internal/config"
)

type fakeServices struct {
	mu             sync.Mutex
	initAppCalls   int
	initPortsErr   error
	serveAPIErr    error
	apiGot         []*run.SharedApp
	controllersGot []*run.SharedApp
}

func (f *fakeServices) services() run.Services {
	return run.Services{
		Wiring: run.Wiring{
			InitPorts: func(_ *config.Config, _ microvm.VolumeCapabilities) (*ports.Collection, error) {
				if f.initPortsErr != nil {
					return nil, f.initPortsErr
				}

				return &ports.Collection{}, nil
			},
			InitApp: func(_ *config.Config, _ *ports.Collection) application.App {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.initAppCalls++

				return &fakeApp{}
			},
		},
		ServeAPI: func(_ context.Context, _ *config.Config, shared *run.SharedApp, _ time.Time) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.apiGot = append(f.apiGot, shared)

			return f.serveAPIErr
		},
		RunControllers: func(_ context.Context, _ *config.Config, shared *run.SharedApp) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.controllersGot = append(f.controllersGot, shared)
		},
	}
}

func insecureConfig() *config.Config {
	return &config.Config{TLS: config.TLSConfig{Insecure: true}}
}

func start(f *fakeServices, cfg *config.Config) (context.Context, error) {
	ctx, cancel := context.WithCancel(context.Background())
	wg := &sync.WaitGroup{}

	err := f.services().Start(ctx, cancel, wg, cfg, nil, time.Now())
	wg.Wait()

	return ctx, err
}

func TestServicesStart_APIAndControllersGetTheSameApp(t *testing.T) {
	g := NewWithT(t)
	f := &fakeServices{}

	_, err := start(f, insecureConfig())

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(f.initAppCalls).To(Equal(1))
	g.Expect(f.apiGot).To(HaveLen(1))
	g.Expect(f.controllersGot).To(HaveLen(1))
	g.Expect(f.apiGot[0]).NotTo(BeNil())
	g.Expect(f.apiGot[0]).To(BeIdenticalTo(f.controllersGot[0]))
}

func TestServicesStart_InvalidTLS(t *testing.T) {
	g := NewWithT(t)
	f := &fakeServices{}

	_, err := start(f, &config.Config{})

	g.Expect(err).To(MatchError(ContainSubstring("validating tls config")))
	g.Expect(f.initAppCalls).To(Equal(0))
	g.Expect(f.apiGot).To(BeEmpty())
	g.Expect(f.controllersGot).To(BeEmpty())
}

func TestServicesStart_InvalidTLSIgnoredWhenAPIDisabled(t *testing.T) {
	g := NewWithT(t)
	f := &fakeServices{}

	_, err := start(f, &config.Config{DisableAPI: true})

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(f.apiGot).To(BeEmpty())
	g.Expect(f.controllersGot).To(HaveLen(1))
	g.Expect(f.controllersGot[0]).NotTo(BeNil())
}

func TestServicesStart_BuildError(t *testing.T) {
	g := NewWithT(t)
	errBoom := errors.New("boom")
	f := &fakeServices{initPortsErr: errBoom}

	_, err := start(f, insecureConfig())

	g.Expect(errors.Is(err, errBoom)).To(BeTrue())
	g.Expect(err).To(MatchError(ContainSubstring("building application")))
	g.Expect(f.apiGot).To(BeEmpty())
	g.Expect(f.controllersGot).To(BeEmpty())
}

func TestServicesStart_OnlyAPIEnabled(t *testing.T) {
	g := NewWithT(t)
	f := &fakeServices{}
	cfg := insecureConfig()
	cfg.DisableReconcile = true

	_, err := start(f, cfg)

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(f.apiGot).To(HaveLen(1))
	g.Expect(f.apiGot[0]).NotTo(BeNil())
	g.Expect(f.controllersGot).To(BeEmpty())
}

func TestServicesStart_BothDisabled(t *testing.T) {
	g := NewWithT(t)
	f := &fakeServices{initPortsErr: errors.New("must not build")}

	_, err := start(f, &config.Config{DisableAPI: true, DisableReconcile: true})

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(f.initAppCalls).To(Equal(0))
	g.Expect(f.apiGot).To(BeEmpty())
	g.Expect(f.controllersGot).To(BeEmpty())
}

func TestServicesStart_APIFailureCancelsContext(t *testing.T) {
	g := NewWithT(t)
	f := &fakeServices{serveAPIErr: errors.New("listen failed")}

	ctx, err := start(f, insecureConfig())

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(ctx.Err()).To(MatchError(context.Canceled))
}
