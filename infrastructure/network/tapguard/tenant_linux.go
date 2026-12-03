package tapguard

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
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

// hostSegmentDir is the pin directory of the empty segment. Segment names
// cannot start with an underscore, so it cannot clash with a named segment.
const hostSegmentDir = "_host"

// TenantConfig configures a Tenant.
type TenantConfig struct {
	// Segment is the address space of the tenant, such as its VRF. The empty
	// segment is the address space of the host.
	Segment string
	// PinRoot is a directory in a bpffs. When it is set, the ring buffer of
	// the tenant and the maps and links of each guest are pinned under it, so
	// that the guests stay guarded when the process exits, and a new Tenant
	// with the same configuration adopts them.
	PinRoot string
	// Binder configures the Binder of the tenant.
	Binder BinderConfig
}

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
	dir    string // pin directory, empty when not pinned
	device Device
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
	dir     string // pin directory, empty when not pinned
	events  *ebpf.Map
	binder  *Binder

	// mu serialises changes to the guests of the tenant.
	mu sync.Mutex
	// guestsMu protects guests, which the store of the Binder reads while
	// mu is held.
	guestsMu sync.RWMutex
	guests   map[int]*tenantGuest
}

// NewTenant creates the state of a tenant segment, or opens its pinned
// state.
func NewTenant(config TenantConfig, prober Prober) (*Tenant, error) {
	segment := config.Segment
	if segment != "" && !namePattern.MatchString(segment) {
		return nil, fmt.Errorf("%w: segment %q", ErrInvalidName, segment)
	}

	tenant := &Tenant{segment: segment, guests: map[int]*tenantGuest{}}

	if config.PinRoot != "" {
		tenant.dir = segmentDir(config.PinRoot, segment)
		if err := os.MkdirAll(filepath.Join(tenant.dir, "guests"), 0o700); err != nil {
			return nil, fmt.Errorf("creating pin directory: %w", err)
		}
	}

	events, err := tenant.openEvents()
	if err != nil {
		return nil, err
	}

	tenant.events = events
	tenant.binder = NewBinder(tenantStore{tenant}, prober, config.Binder)

	return tenant, nil
}

// segmentDir returns the pin directory of a segment under a pin root.
func segmentDir(pinRoot, segment string) string {
	if segment == "" {
		segment = hostSegmentDir
	}

	return filepath.Join(pinRoot, segment)
}

// RemoveGuestPins removes the pins of a guest without a Tenant, for example
// when the process that owns the tenant is not running. Removing the pin of
// a link detaches it when no process holds it. Missing pins are not an
// error.
func RemoveGuestPins(pinRoot, segment, id string) error {
	if segment != "" && !namePattern.MatchString(segment) {
		return fmt.Errorf("%w: segment %q", ErrInvalidName, segment)
	}

	if !namePattern.MatchString(id) {
		return fmt.Errorf("%w: guest %q", ErrInvalidName, id)
	}

	return removePins(filepath.Join(segmentDir(pinRoot, segment), "guests", id))
}

// openEvents creates the ring buffer of the tenant, or opens the pinned one.
func (t *Tenant) openEvents() (*ebpf.Map, error) {
	if t.dir == "" {
		return NewEventsMap()
	}

	path := filepath.Join(t.dir, "events")

	events, err := ebpf.LoadPinnedMap(path, nil)
	if err == nil {
		return events, nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("opening pinned ring buffer: %w", err)
	}

	events, err = NewEventsMap()
	if err != nil {
		return nil, err
	}

	if err := events.Pin(path); err != nil {
		return nil, errors.Join(fmt.Errorf("pinning ring buffer: %w", err), events.Close())
	}

	return events, nil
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

	// After a restart the pinned maps hold the state of the previous
	// process. Adopt what the policy allows and remove the rest.
	if err := t.reconcile(ifindex, guest, policy); err != nil {
		return errors.Join(err, t.binder.RemoveInterface(ifindex), t.remove(ifindex, guest))
	}

	return nil
}

// reconcile brings the bindings and routed prefixes in the maps of a guest
// in line with the Binder.
func (t *Tenant) reconcile(ifindex int, guest *tenantGuest, policy Policy) error {
	addrs, err := guest.guard.boundAddresses(ifindex)
	if err != nil {
		return err
	}

	if err := t.binder.Adopt(ifindex, addrs); err != nil {
		return err
	}

	prefixes, err := guest.guard.routedPrefixes(ifindex)
	if err != nil {
		return err
	}

	var errs []error

	for _, prefix := range prefixes {
		if !slices.Contains(policy.Routed, prefix) {
			errs = append(errs, guest.guard.UnbindPrefix(ifindex, prefix))
		}
	}

	return errors.Join(errs...)
}

// attach loads and attaches the program instances of a guest, or adopts
// its pinned instances.
func (t *Tenant) attach(id string, ifindex int, config GuestConfig) (*tenantGuest, error) {
	guest := &tenantGuest{id: id, device: config.Device}

	var guardDir, egressDir string

	if t.dir != "" {
		guest.dir = filepath.Join(t.dir, "guests", id)
		guardDir = filepath.Join(guest.dir, "guard")
		egressDir = filepath.Join(guest.dir, "egress")

		for _, dir := range []string{guardDir, egressDir} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, fmt.Errorf("creating pin directory: %w", err)
			}
		}

		// An egress program that is pinned but no longer wanted is removed
		// with its pins.
		if config.Egress == nil {
			if err := removePins(egressDir); err != nil {
				return nil, err
			}
		}
	}

	guard, err := LoadWithOptions(LoadOptions{
		Interfaces: guestInterfaces,
		Bindings:   guestBindings,
		Events:     t.events,
		PinPath:    guardDir,
	})
	if err != nil {
		return nil, err
	}

	guest.guard = guard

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

	guest.egress, err = LoadEgressWithOptions(EgressLoadOptions{
		Interfaces: guestInterfaces,
		Rules:      guestRules,
		PinPath:    egressDir,
	})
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

// RemoveGuest detaches the program instances of a guest, removes their
// pins, and removes the guest from the Binder.
func (t *Tenant) RemoveGuest(ifindex int) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	guest := t.lookup(ifindex)
	if guest == nil {
		return fmt.Errorf("%w: %d", ErrNotAttached, ifindex)
	}

	return errors.Join(t.binder.RemoveInterface(ifindex), t.remove(ifindex, guest))
}

// remove detaches the instances of a guest, which unpins their links, and
// then removes the pinned maps.
func (t *Tenant) remove(ifindex int, guest *tenantGuest) error {
	t.guestsMu.Lock()
	delete(t.guests, ifindex)
	t.guestsMu.Unlock()

	var errs []error

	if guest.egress != nil {
		errs = append(errs, ignoreNotAttached(guest.egress.Detach(ifindex)), guest.egress.Close())
	}

	errs = append(errs, ignoreNotAttached(guest.guard.Detach(ifindex)), guest.guard.Close())

	if guest.dir != "" {
		errs = append(errs, removePins(guest.dir))
	}

	return errors.Join(errs...)
}

func ignoreNotAttached(err error) error {
	if errors.Is(err, ErrNotAttached) {
		return nil
	}

	return err
}

// removePins removes a pin directory. Removing the pin of a link detaches
// it when no process holds it.
func removePins(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("removing pins in %s: %w", dir, err)
	}

	return nil
}

// ErrGuardNotFirst is returned by Check when another program runs before the
// guard on the hook of a guest, which could pass traffic before the guard
// sees it.
var ErrGuardNotFirst = errors.New("tapguard: the guard is not the first program on the hook")

// Check verifies that the guard of a guest is attached and is the first
// program on its hook.
func (t *Tenant) Check(ifindex int) error {
	guest := t.lookup(ifindex)
	if guest == nil {
		return fmt.Errorf("%w: %d", ErrNotAttached, ifindex)
	}

	program, err := guest.guard.linkProgram(ifindex)
	if err != nil {
		return err
	}

	result, err := link.QueryPrograms(link.QueryOptions{Target: ifindex, Attach: guest.device.attachType()})
	if err != nil {
		return fmt.Errorf("listing programs on %d: %w", ifindex, err)
	}

	if len(result.Programs) == 0 || result.Programs[0].ID != program {
		return fmt.Errorf("%w: %d", ErrGuardNotFirst, ifindex)
	}

	return nil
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

// Close releases the state of the tenant in this process. Guests whose
// instances are not pinned are detached. Pinned guests stay guarded, and a
// new Tenant with the same configuration adopts them.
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
