package tapguard

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"sync"
	"time"
)

const (
	// DefaultRefreshAfter is the time after the last claim at which the
	// Binder probes a learned address.
	DefaultRefreshAfter = 10 * time.Second
	// DefaultTTL is the time after the last claim at which the Binder removes
	// a learned address.
	DefaultTTL = 45 * time.Second
	// DefaultProbeGap is the minimum time between two probes for one address.
	DefaultProbeGap = time.Second
	// DefaultMaxPerFamily is the default limit of addresses for each address
	// family on one interface.
	DefaultMaxPerFamily = 4
)

var (
	// ErrUnknownInterface is returned for an interface that the Binder does
	// not manage.
	ErrUnknownInterface = errors.New("tapguard: unknown interface")
	// ErrInterfaceExists is returned when an interface is added twice.
	ErrInterfaceExists = errors.New("tapguard: interface is already managed")
	// ErrMACMismatch is returned when a claim has a MAC address other than the
	// MAC address of the interface.
	ErrMACMismatch = errors.New("tapguard: claim MAC does not match the interface")
	// ErrOutsidePrefixes is returned for an address that is not inside the
	// prefixes of the interface.
	ErrOutsidePrefixes = errors.New("tapguard: address is outside the allowed prefixes")
	// ErrAddressInUse is returned for an address that is bound to another
	// interface.
	ErrAddressInUse = errors.New("tapguard: address is bound to another interface")
	// ErrTooManyAddresses is returned when the interface has the maximum
	// number of addresses for the family.
	ErrTooManyAddresses = errors.New("tapguard: too many addresses for the interface")
	// ErrNoMAC is returned for a policy without a MAC address.
	ErrNoMAC = errors.New("tapguard: policy has no MAC address")
)

// Store holds the bindings that the eBPF program enforces.
type Store interface {
	Bind(ifindex int, addr netip.Addr) error
	Unbind(ifindex int, addr netip.Addr) error
}

// Prober asks the guest behind an interface if it owns an address.
type Prober interface {
	Probe(ifindex int, addr netip.Addr) error
}

// Policy is the address policy of one interface.
type Policy struct {
	// MAC is the MAC address assigned to the guest.
	MAC net.HardwareAddr
	// Prefixes are the prefixes in which the guest can claim addresses.
	// Include fe80::/64 to let the guest use IPv6 link-local addresses.
	Prefixes []netip.Prefix
	// MaxPerFamily is the maximum number of learned and static addresses for
	// each address family. Zero means DefaultMaxPerFamily.
	MaxPerFamily int
	// Static are addresses that are bound when the interface is added. They
	// are not probed and do not expire.
	Static []netip.Addr
}

// Binding is an address that is bound to an interface.
type Binding struct {
	Addr      netip.Addr
	Static    bool
	LastClaim time.Time
}

// BinderConfig configures a Binder.
type BinderConfig struct {
	RefreshAfter time.Duration
	TTL          time.Duration
	ProbeGap     time.Duration
	// Now returns the current time. The default is time.Now.
	Now func() time.Time
}

type binding struct {
	static    bool
	lastClaim time.Time
	lastProbe time.Time
}

type ifaceState struct {
	policy   Policy
	bindings map[netip.Addr]*binding
	probes   map[netip.Addr]time.Time
}

// Binder decides which addresses a guest can use. It turns claims into
// bindings, probes unknown sources and learned addresses, and removes learned
// addresses that the guest stops claiming.
type Binder struct {
	mu     sync.Mutex
	store  Store
	prober Prober
	config BinderConfig
	ifaces map[int]*ifaceState
	owners map[netip.Addr]int
}

// NewBinder returns a Binder that writes bindings to store and sends probes
// with prober.
func NewBinder(store Store, prober Prober, config BinderConfig) *Binder {
	if config.RefreshAfter <= 0 {
		config.RefreshAfter = DefaultRefreshAfter
	}

	if config.TTL <= 0 {
		config.TTL = DefaultTTL
	}

	if config.ProbeGap <= 0 {
		config.ProbeGap = DefaultProbeGap
	}

	if config.Now == nil {
		config.Now = time.Now
	}

	return &Binder{
		store:  store,
		prober: prober,
		config: config,
		ifaces: map[int]*ifaceState{},
		owners: map[netip.Addr]int{},
	}
}

// AddInterface starts to manage an interface and binds its static addresses.
func (b *Binder) AddInterface(ifindex int, policy Policy) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.ifaces[ifindex]; ok {
		return fmt.Errorf("%w: %d", ErrInterfaceExists, ifindex)
	}

	if len(policy.MAC) == 0 {
		return ErrNoMAC
	}

	if policy.MaxPerFamily <= 0 {
		policy.MaxPerFamily = DefaultMaxPerFamily
	}

	state := &ifaceState{
		policy:   policy,
		bindings: map[netip.Addr]*binding{},
		probes:   map[netip.Addr]time.Time{},
	}

	for _, addr := range policy.Static {
		addr = addr.Unmap()
		if owner, ok := b.owners[addr]; ok {
			return errors.Join(
				fmt.Errorf("%w: %s is bound to %d", ErrAddressInUse, addr, owner),
				b.unbindAll(ifindex, state),
			)
		}

		if err := b.store.Bind(ifindex, addr); err != nil {
			return errors.Join(
				fmt.Errorf("binding static address %s: %w", addr, err),
				b.unbindAll(ifindex, state),
			)
		}

		state.bindings[addr] = &binding{static: true}
		b.owners[addr] = ifindex
	}

	b.ifaces[ifindex] = state

	return nil
}

// RemoveInterface stops managing an interface and removes its bindings.
func (b *Binder) RemoveInterface(ifindex int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.ifaces[ifindex]
	if !ok {
		return fmt.Errorf("%w: %d", ErrUnknownInterface, ifindex)
	}

	delete(b.ifaces, ifindex)

	return b.unbindAll(ifindex, state)
}

// HandleEvent applies an event from the eBPF program.
func (b *Binder) HandleEvent(event Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.ifaces[event.Ifindex]
	if !ok {
		return fmt.Errorf("%w: %d", ErrUnknownInterface, event.Ifindex)
	}

	addr := event.Addr.Unmap()

	switch event.Kind {
	case EventClaim:
		return b.claim(event.Ifindex, state, event.MAC, addr)
	case EventUnknownSource:
		return b.unknownSource(event.Ifindex, state, addr)
	default:
		return fmt.Errorf("%w: %d", errEventKind, event.Kind)
	}
}

// Refresh probes learned addresses that the guest has not claimed for
// RefreshAfter, and removes learned addresses that the guest has not claimed
// for TTL.
func (b *Binder) Refresh() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.config.Now()

	var errs []error

	for ifindex, state := range b.ifaces {
		for addr, bound := range state.bindings {
			if bound.static {
				continue
			}

			age := now.Sub(bound.lastClaim)

			switch {
			case age >= b.config.TTL:
				if err := b.unbind(ifindex, state, addr); err != nil {
					errs = append(errs, err)
				}
			case age >= b.config.RefreshAfter && now.Sub(bound.lastProbe) >= b.config.ProbeGap:
				bound.lastProbe = now
				if err := b.prober.Probe(ifindex, addr); err != nil {
					errs = append(errs, fmt.Errorf("probing %s on %d: %w", addr, ifindex, err))
				}
			}
		}
	}

	return errors.Join(errs...)
}

// Bindings returns the addresses bound to an interface, sorted by address.
func (b *Binder) Bindings(ifindex int) []Binding {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.ifaces[ifindex]
	if !ok {
		return nil
	}

	result := make([]Binding, 0, len(state.bindings))
	for addr, bound := range state.bindings {
		result = append(result, Binding{Addr: addr, Static: bound.static, LastClaim: bound.lastClaim})
	}

	sort.Slice(result, func(i, j int) bool { return result[i].Addr.Less(result[j].Addr) })

	return result
}

func (b *Binder) claim(ifindex int, state *ifaceState, mac net.HardwareAddr, addr netip.Addr) error {
	if !bytes.Equal(mac, state.policy.MAC) {
		return fmt.Errorf("%w: %s on %d", ErrMACMismatch, mac, ifindex)
	}

	if err := b.checkAddress(ifindex, state, addr); err != nil {
		return err
	}

	now := b.config.Now()

	if bound, ok := state.bindings[addr]; ok {
		bound.lastClaim = now

		return nil
	}

	if err := b.store.Bind(ifindex, addr); err != nil {
		return fmt.Errorf("binding %s to %d: %w", addr, ifindex, err)
	}

	state.bindings[addr] = &binding{lastClaim: now}
	b.owners[addr] = ifindex
	delete(state.probes, addr)

	return nil
}

func (b *Binder) unknownSource(ifindex int, state *ifaceState, addr netip.Addr) error {
	if _, ok := state.bindings[addr]; ok {
		return nil
	}

	if err := b.checkAddress(ifindex, state, addr); err != nil {
		return err
	}

	now := b.config.Now()
	if last, ok := state.probes[addr]; ok && now.Sub(last) < b.config.ProbeGap {
		return nil
	}

	// Forget old probe times so that a guest cannot grow the map without
	// limit by sending from many addresses.
	for probed, last := range state.probes {
		if now.Sub(last) >= b.config.ProbeGap {
			delete(state.probes, probed)
		}
	}

	state.probes[addr] = now

	if err := b.prober.Probe(ifindex, addr); err != nil {
		return fmt.Errorf("probing %s on %d: %w", addr, ifindex, err)
	}

	return nil
}

// checkAddress checks that an address that is not yet bound to the interface
// can be bound to it.
func (b *Binder) checkAddress(ifindex int, state *ifaceState, addr netip.Addr) error {
	if owner, ok := b.owners[addr]; ok {
		if owner != ifindex {
			return fmt.Errorf("%w: %s is bound to %d", ErrAddressInUse, addr, owner)
		}

		return nil
	}

	if !inPrefixes(addr, state.policy.Prefixes) {
		return fmt.Errorf("%w: %s on %d", ErrOutsidePrefixes, addr, ifindex)
	}

	if countFamily(state, addr.Is4()) >= state.policy.MaxPerFamily {
		return fmt.Errorf("%w: %d", ErrTooManyAddresses, ifindex)
	}

	return nil
}

func (b *Binder) unbind(ifindex int, state *ifaceState, addr netip.Addr) error {
	delete(state.bindings, addr)
	delete(b.owners, addr)

	if err := b.store.Unbind(ifindex, addr); err != nil {
		return fmt.Errorf("unbinding %s from %d: %w", addr, ifindex, err)
	}

	return nil
}

func (b *Binder) unbindAll(ifindex int, state *ifaceState) error {
	var errs []error

	for addr := range state.bindings {
		if err := b.unbind(ifindex, state, addr); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func inPrefixes(addr netip.Addr, prefixes []netip.Prefix) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}

	return false
}

func countFamily(state *ifaceState, ipv4 bool) int {
	count := 0

	for addr := range state.bindings {
		if addr.Is4() == ipv4 {
			count++
		}
	}

	return count
}
