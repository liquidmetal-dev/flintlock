package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liquidmetal-dev/flintlock/infrastructure/network/tapguard"
)

// DefaultRefreshEvery is how often the Binder of a tenant refreshes its
// learned bindings.
const DefaultRefreshEvery = time.Second

var (
	// ErrLocked is returned when another agent uses the state directory.
	ErrLocked = errors.New("tapguard agent: the state directory is in use by another agent")
	// ErrExists is returned when an attachment is added twice.
	ErrExists = errors.New("tapguard agent: the attachment exists")
	// ErrNotFound is returned by Check for an attachment that is not known.
	ErrNotFound = errors.New("tapguard agent: the attachment is not known")
)

// Config configures an Agent.
type Config struct {
	// StateDir holds the records of the attachments and the lock of the
	// agent.
	StateDir string
	// PinRoot is a directory in a bpffs for the pinned state of the guests.
	PinRoot string
	// Prober sends probes for address learning. Nil disables probes, which
	// suits attachments with static addresses only.
	Prober tapguard.Prober
	// Binder configures the Binder of each tenant.
	Binder tapguard.BinderConfig
	// RefreshEvery is how often learned bindings are refreshed. Zero means
	// DefaultRefreshEvery.
	RefreshEvery time.Duration
	// Logger is the logger of the agent. Nil means slog.Default.
	Logger *slog.Logger
}

// tenantRun is a tenant with its event loop.
type tenantRun struct {
	tenant *tapguard.Tenant
	cancel context.CancelFunc
	done   chan struct{}
}

// Agent owns the tenants of a host for callers that cannot hold them.
type Agent struct {
	config Config
	lock   *os.File

	mu      sync.Mutex
	tenants map[string]*tenantRun
	records map[string]Attachment
}

// New starts an agent. It takes the lock of the state directory, and adopts
// the pinned state of every recorded attachment whose host interface still
// exists. A record whose interface is gone is removed with its pins.
func New(config Config) (*Agent, error) {
	if config.StateDir == "" || config.PinRoot == "" {
		return nil, errors.New("tapguard agent: StateDir and PinRoot are required")
	}

	if config.RefreshEvery <= 0 {
		config.RefreshEvery = DefaultRefreshEvery
	}

	if config.Logger == nil {
		config.Logger = slog.Default()
	}

	if err := os.MkdirAll(recordsDir(config.StateDir), 0o700); err != nil {
		return nil, fmt.Errorf("creating state directory: %w", err)
	}

	lock, err := os.OpenFile(filepath.Join(config.StateDir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening lock: %w", err)
	}

	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = lock.Close()

		return nil, fmt.Errorf("%w: %s", ErrLocked, config.StateDir)
	}

	agent := &Agent{
		config:  config,
		lock:    lock,
		tenants: map[string]*tenantRun{},
		records: map[string]Attachment{},
	}

	if err := agent.replay(); err != nil {
		return nil, errors.Join(err, agent.Close())
	}

	return agent, nil
}

func recordsDir(stateDir string) string {
	return filepath.Join(stateDir, "attachments")
}

func (a *Agent) recordPath(id string) string {
	return filepath.Join(recordsDir(a.config.StateDir), id+".json")
}

// replay adopts every recorded attachment.
func (a *Agent) replay() error {
	entries, err := os.ReadDir(recordsDir(a.config.StateDir))
	if err != nil {
		return fmt.Errorf("listing records: %w", err)
	}

	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}

		path := filepath.Join(recordsDir(a.config.StateDir), entry.Name())

		var attachment Attachment

		data, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(data, &attachment)
		}

		if err != nil {
			a.config.Logger.Error("skipping unreadable attachment record", "path", path, "error", err)

			continue
		}

		if !hostInterfaceExists(attachment) {
			a.config.Logger.Info("removing attachment whose interface is gone", "attachment", attachment.Key())

			if err := a.forget(attachment); err != nil {
				a.config.Logger.Error("removing attachment", "attachment", attachment.Key(), "error", err)
			}

			continue
		}

		// The record stays when adoption fails, so that a later start can
		// try again. The pinned programs keep filtering meanwhile.
		if err := a.attach(attachment); err != nil {
			a.config.Logger.Error("adopting attachment", "attachment", attachment.Key(), "error", err)

			continue
		}

		a.records[attachment.ID()] = attachment
	}

	return nil
}

func hostInterfaceExists(attachment Attachment) bool {
	iface, err := net.InterfaceByIndex(attachment.HostIfindex)

	return err == nil && iface.Name == attachment.HostIfName
}

// Add guards an attachment and records it.
func (a *Agent) Add(attachment Attachment) error {
	if _, err := attachment.guestConfig(); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	id := attachment.ID()
	if _, ok := a.records[id]; ok {
		return fmt.Errorf("%w: %s", ErrExists, attachment.Key())
	}

	if err := a.attach(attachment); err != nil {
		return err
	}

	if err := a.writeRecord(attachment); err != nil {
		return errors.Join(err, a.detach(attachment))
	}

	a.records[id] = attachment

	return nil
}

// Del removes an attachment. An attachment that is not known, or whose
// state is already gone, is not an error.
func (a *Agent) Del(attachment Attachment) error {
	if err := attachment.validateKey(); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	recorded, ok := a.records[attachment.ID()]
	if !ok {
		// Remove pins that a failed add or an earlier agent may have left.
		return errors.Join(
			tapguard.RemoveGuestPins(a.config.PinRoot, attachment.Segment, attachment.ID()),
			ignoreNotExist(os.Remove(a.recordPath(attachment.ID()))),
		)
	}

	delete(a.records, attachment.ID())

	return errors.Join(a.detach(recorded), a.forget(recorded))
}

// Check verifies that an attachment is guarded: the guard is attached and is
// the first program on its hook.
func (a *Agent) Check(attachment Attachment) error {
	if err := attachment.validateKey(); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	recorded, ok := a.records[attachment.ID()]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, attachment.Key())
	}

	run, ok := a.tenants[recorded.Segment]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, attachment.Key())
	}

	return run.tenant.Check(recorded.HostIfindex)
}

// Close stops the agent. The pinned state of the guests stays, so that the
// guests stay guarded and the next agent adopts them.
func (a *Agent) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()

	errs := make([]error, 0, len(a.tenants)+1)

	for segment, run := range a.tenants {
		run.cancel()
		<-run.done
		errs = append(errs, run.tenant.Close())

		delete(a.tenants, segment)
	}

	errs = append(errs, a.lock.Close())

	return errors.Join(errs...)
}

// attach adds the guest of an attachment to its tenant.
func (a *Agent) attach(attachment Attachment) error {
	config, err := attachment.guestConfig()
	if err != nil {
		return err
	}

	run, err := a.tenant(attachment.Segment)
	if err != nil {
		return err
	}

	return run.tenant.AddGuest(attachment.ID(), attachment.HostIfindex, config)
}

// detach removes the guest of an attachment from its tenant.
func (a *Agent) detach(attachment Attachment) error {
	run, ok := a.tenants[attachment.Segment]
	if !ok {
		return nil
	}

	err := run.tenant.RemoveGuest(attachment.HostIfindex)
	if errors.Is(err, tapguard.ErrNotAttached) {
		return nil
	}

	return err
}

// forget removes the pins and the record of an attachment.
func (a *Agent) forget(attachment Attachment) error {
	return errors.Join(
		tapguard.RemoveGuestPins(a.config.PinRoot, attachment.Segment, attachment.ID()),
		ignoreNotExist(os.Remove(a.recordPath(attachment.ID()))),
	)
}

// tenant returns the tenant of a segment, and starts it if needed.
func (a *Agent) tenant(segment string) (*tenantRun, error) {
	if run, ok := a.tenants[segment]; ok {
		return run, nil
	}

	tenant, err := tapguard.NewTenant(tapguard.TenantConfig{
		Segment: segment,
		PinRoot: a.config.PinRoot,
		Binder:  a.config.Binder,
	}, a.config.Prober)
	if err != nil {
		return nil, err
	}

	reader, err := tenant.NewEventReader()
	if err != nil {
		return nil, errors.Join(err, tenant.Close())
	}

	ctx, cancel := context.WithCancel(context.Background())
	run := &tenantRun{tenant: tenant, cancel: cancel, done: make(chan struct{})}
	logger := a.config.Logger.With("segment", segment)

	go func() {
		defer close(run.done)

		if err := tapguard.Serve(ctx, reader, tenant.Binder(), a.config.RefreshEvery, logger); err != nil {
			logger.Error("serving tenant events", "error", err)
		}
	}()

	a.tenants[segment] = run

	return run, nil
}

// writeRecord writes the record of an attachment atomically.
func (a *Agent) writeRecord(attachment Attachment) error {
	data, err := json.Marshal(attachment)
	if err != nil {
		return fmt.Errorf("encoding record: %w", err)
	}

	path := a.recordPath(attachment.ID())
	temporary := path + ".tmp"

	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return fmt.Errorf("writing record: %w", err)
	}

	if err := os.Rename(temporary, path); err != nil {
		return errors.Join(fmt.Errorf("writing record: %w", err), os.Remove(temporary))
	}

	return nil
}

func ignoreNotExist(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	return err
}
