package tapguard

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sync"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/ringbuf"
)

// Sizes of the maps of the instances of one guest.
const (
	guestInterfaces = 1
	guestBindings   = 256
	guestRules      = 4096
)

var (
	// ErrInvalidName is returned for a segment or guest name that is not
	// valid.
	ErrInvalidName = errors.New("tapguard: invalid name")

	namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
)

// GuestConfig configures the guard and the egress policy of one guest.
type GuestConfig struct {
	// Device is the kind of the host device.
	Device Device
	// EventBudget is the number of events per second that the guest can
	// cause. Zero means DefaultEventBudget.
	EventBudget uint16
	// Policy is the address policy of the guest. Its Segment is set to the
	// segment of the tenant.
	Policy Policy
	// Egress is the egress policy of the guest. Nil attaches no egress
	// program.
	Egress *EgressPolicy
}

// tenantGuest holds the program instances of one guest.
type tenantGuest struct {
	id     string
	guard  *Guard
	egress *Egress
}

// Tenant owns the eBPF state of the guests of one tenant segment, such as the
// VRF of a tenant. Each guest gets its own instance of the guard program, and
// of the egress program if it has an egress policy, each with its own maps.
// The tenant has one ring buffer for the events of its guests and one Binder.
//
// A bug or a wrong key in the state of one guest cannot change what the
// program of another guest enforces, and the Binder of one tenant holds no
// handle to the maps of another tenant.
//
// The guests of a tenant must be in one network namespace, because events
// and the Binder identify a guest by ifindex.
type Tenant struct {
	segment string
	events  *ebpf.Map
	binder  *Binder

	// mu serialises changes to the guests of the tenant.
	mu sync.Mutex
	// guestsMu protects guests, which the store of the Binder reads while
	// mu is held.
	guestsMu sync.RWMutex
	guests   map[int]*tenantGuest
}

// NewTenant creates the state of a tenant segment. The empty segment is the
// address space of the host.
func NewTenant(segment string, prober Prober, config BinderConfig) (*Tenant, error) {
	if segment != "" && !namePattern.MatchString(segment) {
		return nil, fmt.Errorf("%w: segment %q", ErrInvalidName, segment)
	}

	events, err := NewEventsMap()
	if err != nil {
		return nil, err
	}

	tenant := &Tenant{segment: segment, events: events, guests: map[int]*tenantGuest{}}
	tenant.binder = NewBinder(tenantStore{tenant}, prober, config)

	return tenant, nil
}

// Binder returns the Binder of the tenant.
func (t *Tenant) Binder() *Binder {
	return t.binder
}

// NewEventReader returns a reader for the events of all guests of the tenant.
func (t *Tenant) NewEventReader() (*EventReader, error) {
	reader, err := ringbuf.NewReader(t.events)
	if err != nil {
		return nil, fmt.Errorf("opening event ring buffer: %w", err)
	}

	return &EventReader{reader: reader}, nil
}

// AddGuest loads the program instances of a guest, attaches them to its
// interface, and adds the interface to the Binder of the tenant. The id
// names the guest, for example the UID of its microVM.
func (t *Tenant) AddGuest(id string, ifindex int, config GuestConfig) error {
	if !namePattern.MatchString(id) {
		return fmt.Errorf("%w: guest %q", ErrInvalidName, id)
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.lookup(ifindex) != nil {
		return fmt.Errorf("%w: %d", ErrAlreadyAttached, ifindex)
	}

	guest, err := t.attach(id, ifindex, config)
	if err != nil {
		return err
	}

	t.guestsMu.Lock()
	t.guests[ifindex] = guest
	t.guestsMu.Unlock()

	policy := config.Policy
	policy.Segment = t.segment

	if err := t.binder.AddInterface(ifindex, policy); err != nil {
		return errors.Join(err, t.remove(ifindex, guest))
	}

	return nil
}

// attach loads and attaches the program instances of a guest.
func (t *Tenant) attach(id string, ifindex int, config GuestConfig) (*tenantGuest, error) {
	guard, err := LoadWithOptions(LoadOptions{
		Interfaces: guestInterfaces,
		Bindings:   guestBindings,
		Events:     t.events,
	})
	if err != nil {
		return nil, err
	}

	guest := &tenantGuest{id: id, guard: guard}

	err = guard.Attach(ifindex, InterfaceConfig{
		MAC:         config.Policy.MAC,
		EventBudget: config.EventBudget,
		Device:      config.Device,
	})
	if err != nil {
		return nil, errors.Join(err, guard.Close())
	}

	if config.Egress == nil {
		return guest, nil
	}

	guest.egress, err = LoadEgressWithOptions(EgressLoadOptions{Interfaces: guestInterfaces, Rules: guestRules})
	if err != nil {
		return nil, errors.Join(err, guard.Close())
	}

	if err := guest.egress.Attach(ifindex, config.Device, *config.Egress); err != nil {
		return nil, errors.Join(err, guest.egress.Close(), guard.Close())
	}

	return guest, nil
}

// UpdateEgress replaces the egress policy of a guest that has one.
func (t *Tenant) UpdateEgress(ifindex int, policy EgressPolicy) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	guest := t.lookup(ifindex)
	if guest == nil || guest.egress == nil {
		return fmt.Errorf("%w: %d", ErrNotAttached, ifindex)
	}

	return guest.egress.Update(ifindex, policy)
}

// RemoveGuest detaches the program instances of a guest and removes it from
// the Binder.
func (t *Tenant) RemoveGuest(ifindex int) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	guest := t.lookup(ifindex)
	if guest == nil {
		return fmt.Errorf("%w: %d", ErrNotAttached, ifindex)
	}

	return errors.Join(t.binder.RemoveInterface(ifindex), t.remove(ifindex, guest))
}

func (t *Tenant) remove(ifindex int, guest *tenantGuest) error {
	t.guestsMu.Lock()
	delete(t.guests, ifindex)
	t.guestsMu.Unlock()

	var errs []error

	if guest.egress != nil {
		errs = append(errs, guest.egress.Close())
	}

	errs = append(errs, guest.guard.Close())

	return errors.Join(errs...)
}

// Counters returns the guard counters of a guest.
func (t *Tenant) Counters(ifindex int) (Counters, error) {
	guest := t.lookup(ifindex)
	if guest == nil {
		return Counters{}, fmt.Errorf("%w: %d", ErrNotAttached, ifindex)
	}

	return guest.guard.Counters(ifindex)
}

// EgressCounters returns the egress counters of a guest that has an egress
// policy.
func (t *Tenant) EgressCounters(ifindex int) (EgressCounters, error) {
	guest := t.lookup(ifindex)
	if guest == nil || guest.egress == nil {
		return EgressCounters{}, fmt.Errorf("%w: %d", ErrNotAttached, ifindex)
	}

	return guest.egress.Counters(ifindex)
}

// Close detaches the program instances of all guests and releases the state
// of the tenant.
func (t *Tenant) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.guestsMu.Lock()
	guests := t.guests
	t.guests = map[int]*tenantGuest{}
	t.guestsMu.Unlock()

	errs := make([]error, 0, 2*len(guests)+1)

	for _, guest := range guests {
		if guest.egress != nil {
			errs = append(errs, guest.egress.Close())
		}

		errs = append(errs, guest.guard.Close())
	}

	if err := t.events.Close(); err != nil {
		errs = append(errs, fmt.Errorf("closing events ring buffer: %w", err))
	}

	return errors.Join(errs...)
}

func (t *Tenant) lookup(ifindex int) *tenantGuest {
	t.guestsMu.RLock()
	defer t.guestsMu.RUnlock()

	return t.guests[ifindex]
}

// tenantStore writes the bindings of the Binder of a tenant to the guard
// instance of each guest.
type tenantStore struct {
	tenant *Tenant
}

func (s tenantStore) guard(ifindex int) (*Guard, error) {
	guest := s.tenant.lookup(ifindex)
	if guest == nil {
		return nil, fmt.Errorf("%w: %d", ErrUnknownInterface, ifindex)
	}

	return guest.guard, nil
}

func (s tenantStore) Bind(ifindex int, addr netip.Addr) error {
	guard, err := s.guard(ifindex)
	if err != nil {
		return err
	}

	return guard.Bind(ifindex, addr)
}

func (s tenantStore) Unbind(ifindex int, addr netip.Addr) error {
	guard, err := s.guard(ifindex)
	if err != nil {
		return err
	}

	return guard.Unbind(ifindex, addr)
}

func (s tenantStore) BindPrefix(ifindex int, prefix netip.Prefix) error {
	guard, err := s.guard(ifindex)
	if err != nil {
		return err
	}

	return guard.BindPrefix(ifindex, prefix)
}

func (s tenantStore) UnbindPrefix(ifindex int, prefix netip.Prefix) error {
	guard, err := s.guard(ifindex)
	if err != nil {
		return err
	}

	return guard.UnbindPrefix(ifindex, prefix)
}
