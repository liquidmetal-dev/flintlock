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
	// ErrNoGroup is returned for a policy with shared addresses and no group.
	ErrNoGroup = errors.New("tapguard: policy has shared addresses but no group")
	// ErrInvalidPrefix is returned for a routed prefix that is not valid or
	// has bits set after the prefix length.
	ErrInvalidPrefix = errors.New("tapguard: invalid routed prefix")
)

// Store holds the bindings that the eBPF program enforces.
type Store interface {
	Bind(ifindex int, addr netip.Addr) error
	Unbind(ifindex int, addr netip.Addr) error
	BindPrefix(ifindex int, prefix netip.Prefix) error
	UnbindPrefix(ifindex int, prefix netip.Prefix) error
}

// Prober asks the guest behind an interface if it owns an address.
type Prober interface {
	Probe(ifindex int, addr netip.Addr) error
}

// Policy is the address policy of one interface.
//
// A policy with Static addresses and no Prefixes turns learning off: the guest
// can use only the static addresses, and they pass from the first packet.
// Use this when flintlock or the layer above it assigns the addresses, for
// example for short-lived sandboxes, where the delay of learning on first
// contact matters.
//
// Shared addresses are for a virtual IP that moves between the microVMs of
// one cluster, such as the endpoint of a Kubernetes control plane. Every
// interface of the group that lists the address can send from it at once, so
// a failover needs no new binding. An interface outside the group cannot
// claim it.
//
// Segments are for tenants with their own address space, such as a VRF or a
// bridge for each tenant. The checks for addresses that are in use apply only
// within a segment, so two tenants can use the same addresses on one host.
//
// Routed prefixes are for a guest that is a router, such as a Kubernetes node
// whose pods or load balancer addresses are routed to it by the host. The
// guest sends from any address in them without claiming each one. Use the
// prefixes that the host routes to the guest, for example the prefixes that
// it accepts from the guest over BGP, so that the guest can send only from
// what the host routes back to it.
type Policy struct {
	// MAC is the MAC address assigned to the guest.
	MAC net.HardwareAddr
	// Prefixes are the prefixes in which the guest can claim addresses. With
	// no prefixes the guest cannot claim any address.
	// Include fe80::/64 to let the guest use IPv6 link-local addresses.
	Prefixes []netip.Prefix
	// MaxPerFamily is the maximum number of learned and static addresses for
	// each address family. Zero means DefaultMaxPerFamily.
	MaxPerFamily int
	// Static are addresses that are bound when the interface is added. They
	// are not probed and do not expire.
	Static []netip.Addr
	// Shared are addresses that are bound when the interface is added, like
	// static addresses, and that other interfaces of the same Group can hold
	// at the same time. They do not count towards MaxPerFamily.
	Shared []netip.Addr
	// Routed are prefixes that the guest routes. They are bound when the
	// interface is added. A routed prefix cannot overlap with a routed
	// prefix or an address of an interface outside the Group.
	// An IPv6 router sends neighbour discovery from its link-local address,
	// so bind that address too, as a static address or by including
	// fe80::/64 in Prefixes.
	//
	// A routed prefix must not cover the on-link subnet of the interface or
	// its gateway: the guest could then send, and answer ARP and neighbour
	// solicitations, as any address in it.
	Routed []netip.Prefix
	// Group names the interfaces that can share addresses and overlapping
	// routed prefixes, for example the cluster of the microVM. It is needed
	// when Shared is set.
	Group string
	// Segment names the address space of the interface, for example the VRF
	// or bridge of a tenant. Addresses and routed prefixes are unique within
	// a segment: interfaces in different segments can use the same addresses
	// without conflict. The empty segment is one address space for the
	// host.
	Segment string
}

// Binding is an address that is bound to an interface.
type Binding struct {
	Addr      netip.Addr
	Static    bool
	Shared    bool
	LastClaim time.Time
}

// Stats counts the decisions of the Binder for one interface.
type Stats struct {
	// ClaimsAccepted counts claims that bound a new address.
	ClaimsAccepted uint64
	// ClaimsRefreshed counts claims for an address that was already bound.
	ClaimsRefreshed uint64
	// RejectedMACMismatch, RejectedOutsidePrefixes, RejectedAddressInUse and
	// RejectedTooManyAddresses count claims and unknown sources that the
	// Binder rejected, by reason.
	RejectedMACMismatch      uint64
	RejectedOutsidePrefixes  uint64
	RejectedAddressInUse     uint64
	RejectedTooManyAddresses uint64
	// StoreErrors counts bindings that the store failed to write or remove.
	StoreErrors uint64
	// Probes counts probes sent for unknown sources and for refreshes.
	Probes uint64
	// ProbeErrors counts probes that could not be sent.
	ProbeErrors uint64
	// Expired counts learned bindings that were removed because the guest
	// stopped claiming them.
	Expired uint64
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
	shared    bool
	lastClaim time.Time
	lastProbe time.Time
}

type ifaceState struct {
	policy   Policy
	routed   []netip.Prefix
	bindings map[netip.Addr]*binding
	probes   map[netip.Addr]time.Time
	paused   bool
	stats    Stats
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
	// owners has the interface of each address that is not shared, in each
	// segment.
	owners map[segmentAddr]int
	// shared has the group and the interfaces of each shared address, in
	// each segment.
	shared map[segmentAddr]*sharedAddress
}

// segmentAddr is an address in the address space of a segment.
type segmentAddr struct {
	segment string
	addr    netip.Addr
}

func at(state *ifaceState, addr netip.Addr) segmentAddr {
	return segmentAddr{segment: state.policy.Segment, addr: addr}
}

type sharedAddress struct {
	group  string
	ifaces map[int]bool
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
		owners: map[segmentAddr]int{},
		shared: map[segmentAddr]*sharedAddress{},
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

	if len(policy.Shared) > 0 && policy.Group == "" {
		return ErrNoGroup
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
		if err := b.bindAssigned(ifindex, state, addr.Unmap(), false); err != nil {
			return errors.Join(err, b.unbindAll(ifindex, state))
		}
	}

	for _, addr := range policy.Shared {
		if err := b.bindAssigned(ifindex, state, addr.Unmap(), true); err != nil {
			return errors.Join(err, b.unbindAll(ifindex, state))
		}
	}

	for _, prefix := range policy.Routed {
		if err := b.bindRouted(ifindex, state, prefix); err != nil {
			return errors.Join(err, b.unbindAll(ifindex, state))
		}
	}

	b.ifaces[ifindex] = state

	return nil
}

// bindRouted binds a routed prefix of a new interface.
func (b *Binder) bindRouted(ifindex int, state *ifaceState, prefix netip.Prefix) error {
	if err := b.checkRouted(ifindex, state, prefix); err != nil {
		return err
	}

	if err := b.store.BindPrefix(ifindex, prefix); err != nil {
		return fmt.Errorf("binding routed prefix %s: %w", prefix, err)
	}

	state.routed = append(state.routed, prefix)

	return nil
}

// checkRouted checks that an interface can route a prefix.
func (b *Binder) checkRouted(ifindex int, state *ifaceState, prefix netip.Prefix) error {
	if !prefix.IsValid() || prefix != prefix.Masked() || prefix.Addr().Is4In6() {
		return fmt.Errorf("%w: %s", ErrInvalidPrefix, prefix)
	}

	for other, otherState := range b.ifaces {
		if other == ifindex || !sameSegment(state, otherState) || b.sameGroup(state, otherState) {
			continue
		}

		for _, routed := range otherState.routed {
			if routed.Overlaps(prefix) {
				return fmt.Errorf("%w: %s overlaps %s of %d", ErrAddressInUse, prefix, routed, other)
			}
		}
	}

	for key, owner := range b.owners {
		if key.segment == state.policy.Segment && owner != ifindex && prefix.Contains(key.addr) &&
			!b.sameGroup(state, b.ifaces[owner]) {
			return fmt.Errorf("%w: %s contains %s of %d", ErrAddressInUse, prefix, key.addr, owner)
		}
	}

	for key, holders := range b.shared {
		if key.segment == state.policy.Segment && prefix.Contains(key.addr) &&
			(state.policy.Group == "" || holders.group != state.policy.Group) {
			return fmt.Errorf("%w: %s contains %s of group %q", ErrAddressInUse, prefix, key.addr, holders.group)
		}
	}

	return nil
}

// sameSegment reports if two interfaces share an address space.
func sameSegment(a, b *ifaceState) bool {
	return a != nil && b != nil && a.policy.Segment == b.policy.Segment
}

// sameGroup reports if two interfaces are in the same, named group.
func (*Binder) sameGroup(a, b *ifaceState) bool {
	return a != nil && b != nil && a.policy.Group != "" && a.policy.Group == b.policy.Group
}

// routedElsewhere returns the interface outside the group of state that
// routes a prefix with the address, if there is one.
func (b *Binder) routedElsewhere(ifindex int, state *ifaceState, addr netip.Addr) (int, bool) {
	for other, otherState := range b.ifaces {
		if other == ifindex || !sameSegment(state, otherState) || b.sameGroup(state, otherState) {
			continue
		}

		for _, routed := range otherState.routed {
			if routed.Contains(addr) {
				return other, true
			}
		}
	}

	return 0, false
}

// bindAssigned binds a static or shared address of a new interface.
func (b *Binder) bindAssigned(ifindex int, state *ifaceState, addr netip.Addr, shared bool) error {
	if _, ok := state.bindings[addr]; ok {
		return nil
	}

	if err := b.checkAssigned(ifindex, state, addr, shared); err != nil {
		return err
	}

	holders, isShared := b.shared[at(state, addr)]

	if err := b.store.Bind(ifindex, addr); err != nil {
		return fmt.Errorf("binding address %s: %w", addr, err)
	}

	state.bindings[addr] = &binding{static: true, shared: shared}

	if !shared {
		b.owners[at(state, addr)] = ifindex

		return nil
	}

	if !isShared {
		holders = &sharedAddress{group: state.policy.Group, ifaces: map[int]bool{}}
		b.shared[at(state, addr)] = holders
	}

	holders.ifaces[ifindex] = true

	return nil
}

// checkAssigned checks that a static or shared address can be bound to an
// interface.
func (b *Binder) checkAssigned(ifindex int, state *ifaceState, addr netip.Addr, shared bool) error {
	if owner, ok := b.owners[at(state, addr)]; ok && owner != ifindex {
		return fmt.Errorf("%w: %s is bound to %d", ErrAddressInUse, addr, owner)
	}

	if other, ok := b.routedElsewhere(ifindex, state, addr); ok {
		return fmt.Errorf("%w: %s is routed to %d", ErrAddressInUse, addr, other)
	}

	holders, isShared := b.shared[at(state, addr)]
	if isShared && (!shared || holders.group != state.policy.Group) {
		return fmt.Errorf("%w: %s is shared by group %q", ErrAddressInUse, addr, holders.group)
	}

	return nil
}

// SetRouted replaces the routed prefixes of an interface, for example when
// the host accepts other prefixes from the guest over BGP. All new prefixes
// are checked before any change, so a conflict leaves the prefixes as they
// were. New prefixes are bound before old ones are removed.
func (b *Binder) SetRouted(ifindex int, prefixes []netip.Prefix) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.ifaces[ifindex]
	if !ok {
		return fmt.Errorf("%w: %d", ErrUnknownInterface, ifindex)
	}

	current := make(map[netip.Prefix]bool, len(state.routed))
	for _, prefix := range state.routed {
		current[prefix] = true
	}

	wanted := make(map[netip.Prefix]bool, len(prefixes))
	routed := make([]netip.Prefix, 0, len(prefixes))

	for _, prefix := range prefixes {
		if wanted[prefix] {
			continue
		}

		if !current[prefix] {
			if err := b.checkRouted(ifindex, state, prefix); err != nil {
				return err
			}
		}

		wanted[prefix] = true
		routed = append(routed, prefix)
	}

	var errs []error

	for _, prefix := range routed {
		if current[prefix] {
			continue
		}

		if err := b.store.BindPrefix(ifindex, prefix); err != nil {
			state.stats.StoreErrors++

			errs = append(errs, fmt.Errorf("binding routed prefix %s: %w", prefix, err))
		}
	}

	for _, prefix := range state.routed {
		if wanted[prefix] {
			continue
		}

		if err := b.store.UnbindPrefix(ifindex, prefix); err != nil {
			state.stats.StoreErrors++

			errs = append(errs, fmt.Errorf("unbinding routed prefix %s: %w", prefix, err))
		}
	}

	state.routed = routed
	state.policy.Routed = routed

	return errors.Join(errs...)
}

// SetShared replaces the shared addresses of an interface, for example when
// a virtual IP is added to a cluster. All new addresses are checked before
// any change, so a conflict leaves the addresses as they were.
func (b *Binder) SetShared(ifindex int, addrs []netip.Addr) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.ifaces[ifindex]
	if !ok {
		return fmt.Errorf("%w: %d", ErrUnknownInterface, ifindex)
	}

	if len(addrs) > 0 && state.policy.Group == "" {
		return ErrNoGroup
	}

	wanted := make(map[netip.Addr]bool, len(addrs))
	shared := make([]netip.Addr, 0, len(addrs))

	for _, addr := range addrs {
		addr = addr.Unmap()
		if wanted[addr] {
			continue
		}

		if bound, ok := state.bindings[addr]; ok {
			if !bound.shared {
				return fmt.Errorf("%w: %s is bound to %d as an exclusive address", ErrAddressInUse, addr, ifindex)
			}
		} else if err := b.checkAssigned(ifindex, state, addr, true); err != nil {
			return err
		}

		wanted[addr] = true
		shared = append(shared, addr)
	}

	var errs []error

	for _, addr := range shared {
		if err := b.bindAssigned(ifindex, state, addr, true); err != nil {
			state.stats.StoreErrors++

			errs = append(errs, err)
		}
	}

	for addr, bound := range state.bindings {
		if bound.shared && !wanted[addr] {
			errs = append(errs, b.unbind(ifindex, state, addr))
		}
	}

	state.policy.Shared = shared

	return errors.Join(errs...)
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

// Pause stops probes and expiry for an interface, for example while its
// microVM is paused or is being snapshotted. A paused guest cannot answer
// probes, so its learned addresses would otherwise expire.
func (b *Binder) Pause(ifindex int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.ifaces[ifindex]
	if !ok {
		return fmt.Errorf("%w: %d", ErrUnknownInterface, ifindex)
	}

	state.paused = true

	return nil
}

// Resume restarts probes and expiry for an interface. The learned addresses
// count as claimed at the time of the resume, so the guest has a full TTL to
// answer the next probe.
func (b *Binder) Resume(ifindex int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.ifaces[ifindex]
	if !ok {
		return fmt.Errorf("%w: %d", ErrUnknownInterface, ifindex)
	}

	if !state.paused {
		return nil
	}

	state.paused = false

	now := b.config.Now()
	for _, bound := range state.bindings {
		if !bound.static {
			bound.lastClaim = now
		}
	}

	return nil
}

// Stats returns the decision counters of an interface.
func (b *Binder) Stats(ifindex int) (Stats, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.ifaces[ifindex]
	if !ok {
		return Stats{}, fmt.Errorf("%w: %d", ErrUnknownInterface, ifindex)
	}

	return state.stats, nil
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
		if state.paused {
			continue
		}

		for addr, bound := range state.bindings {
			if bound.static {
				continue
			}

			age := now.Sub(bound.lastClaim)

			switch {
			case age >= b.config.TTL:
				state.stats.Expired++

				if err := b.unbind(ifindex, state, addr); err != nil {
					errs = append(errs, err)
				}
			case age >= b.config.RefreshAfter && now.Sub(bound.lastProbe) >= b.config.ProbeGap:
				bound.lastProbe = now

				if err := b.probe(ifindex, state, addr); err != nil {
					errs = append(errs, err)
				}
			}
		}
	}

	return errors.Join(errs...)
}

// Adopt takes over addresses that are already bound in the store for an
// interface, for example in pinned maps after a restart. An address that the
// policy of the interface allows becomes a learned binding, claimed now, so
// that it expires if the guest no longer claims it. Other addresses are
// removed from the store.
func (b *Binder) Adopt(ifindex int, addrs []netip.Addr) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.ifaces[ifindex]
	if !ok {
		return fmt.Errorf("%w: %d", ErrUnknownInterface, ifindex)
	}

	now := b.config.Now()

	var errs []error

	for _, addr := range addrs {
		addr = addr.Unmap()
		if _, ok := state.bindings[addr]; ok {
			continue
		}

		if b.checkAddress(ifindex, state, addr) != nil {
			if err := b.store.Unbind(ifindex, addr); err != nil {
				state.stats.StoreErrors++

				errs = append(errs, fmt.Errorf("unbinding %s from %d: %w", addr, ifindex, err))
			}

			continue
		}

		state.bindings[addr] = &binding{lastClaim: now}
		b.owners[at(state, addr)] = ifindex
	}

	return errors.Join(errs...)
}

// Routed returns the routed prefixes of an interface.
func (b *Binder) Routed(ifindex int) []netip.Prefix {
	b.mu.Lock()
	defer b.mu.Unlock()

	state, ok := b.ifaces[ifindex]
	if !ok {
		return nil
	}

	return append([]netip.Prefix(nil), state.routed...)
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
		result = append(result, Binding{
			Addr: addr, Static: bound.static, Shared: bound.shared, LastClaim: bound.lastClaim,
		})
	}

	sort.Slice(result, func(i, j int) bool { return result[i].Addr.Less(result[j].Addr) })

	return result
}

func (b *Binder) claim(ifindex int, state *ifaceState, mac net.HardwareAddr, addr netip.Addr) error {
	if !bytes.Equal(mac, state.policy.MAC) {
		state.stats.RejectedMACMismatch++

		return fmt.Errorf("%w: %s on %d", ErrMACMismatch, mac, ifindex)
	}

	if err := b.checkAddress(ifindex, state, addr); err != nil {
		return err
	}

	now := b.config.Now()

	if bound, ok := state.bindings[addr]; ok {
		bound.lastClaim = now
		state.stats.ClaimsRefreshed++

		return nil
	}

	if err := b.store.Bind(ifindex, addr); err != nil {
		state.stats.StoreErrors++

		return fmt.Errorf("binding %s to %d: %w", addr, ifindex, err)
	}

	state.stats.ClaimsAccepted++
	state.bindings[addr] = &binding{lastClaim: now}
	b.owners[at(state, addr)] = ifindex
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

	return b.probe(ifindex, state, addr)
}

func (b *Binder) probe(ifindex int, state *ifaceState, addr netip.Addr) error {
	state.stats.Probes++

	if err := b.prober.Probe(ifindex, addr); err != nil {
		state.stats.ProbeErrors++

		return fmt.Errorf("probing %s on %d: %w", addr, ifindex, err)
	}

	return nil
}

// checkAddress checks that an address that is not yet bound to the interface
// can be bound to it.
func (b *Binder) checkAddress(ifindex int, state *ifaceState, addr netip.Addr) error {
	if owner, ok := b.owners[at(state, addr)]; ok {
		if owner != ifindex {
			state.stats.RejectedAddressInUse++

			return fmt.Errorf("%w: %s is bound to %d", ErrAddressInUse, addr, owner)
		}

		return nil
	}

	// Only the interfaces that list a shared address hold it.
	if holders, ok := b.shared[at(state, addr)]; ok {
		if !holders.ifaces[ifindex] {
			state.stats.RejectedAddressInUse++

			return fmt.Errorf("%w: %s is shared by group %q", ErrAddressInUse, addr, holders.group)
		}

		return nil
	}

	if other, ok := b.routedElsewhere(ifindex, state, addr); ok {
		state.stats.RejectedAddressInUse++

		return fmt.Errorf("%w: %s is routed to %d", ErrAddressInUse, addr, other)
	}

	if !inPrefixes(addr, state.policy.Prefixes) {
		state.stats.RejectedOutsidePrefixes++

		return fmt.Errorf("%w: %s on %d", ErrOutsidePrefixes, addr, ifindex)
	}

	if countFamily(state, addr.Is4()) >= state.policy.MaxPerFamily {
		state.stats.RejectedTooManyAddresses++

		return fmt.Errorf("%w: %d", ErrTooManyAddresses, ifindex)
	}

	return nil
}

func (b *Binder) unbind(ifindex int, state *ifaceState, addr netip.Addr) error {
	if bound, ok := state.bindings[addr]; ok && bound.shared {
		if holders, ok := b.shared[at(state, addr)]; ok {
			delete(holders.ifaces, ifindex)

			if len(holders.ifaces) == 0 {
				delete(b.shared, at(state, addr))
			}
		}
	} else if b.owners[at(state, addr)] == ifindex {
		delete(b.owners, at(state, addr))
	}

	delete(state.bindings, addr)

	if err := b.store.Unbind(ifindex, addr); err != nil {
		state.stats.StoreErrors++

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

	for _, prefix := range state.routed {
		if err := b.store.UnbindPrefix(ifindex, prefix); err != nil {
			state.stats.StoreErrors++

			errs = append(errs, fmt.Errorf("unbinding routed prefix %s from %d: %w", prefix, ifindex, err))
		}
	}

	state.routed = nil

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

	for addr, bound := range state.bindings {
		if !bound.shared && addr.Is4() == ipv4 {
			count++
		}
	}

	return count
}
