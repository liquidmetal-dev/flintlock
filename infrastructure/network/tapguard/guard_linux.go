package tapguard

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/ringbuf"
	"github.com/cilium/ebpf/rlimit"
)

// DefaultEventBudget is the default number of events per second that one
// guest can cause.
const DefaultEventBudget = 64

var (
	// ErrAlreadyAttached is returned when the guard is attached to an
	// interface twice.
	ErrAlreadyAttached = errors.New("tapguard: already attached to the interface")
	// ErrNotAttached is returned for an interface that the guard is not
	// attached to.
	ErrNotAttached = errors.New("tapguard: not attached to the interface")
	errInvalidMAC  = errors.New("tapguard: MAC address must have 6 bytes")
)

// Device is the kind of host device behind a guest interface. It decides the
// tcx hook that sees the frames of the guest.
type Device uint8

const (
	// DeviceTap is a tap device. The frames of the guest arrive on its
	// ingress hook.
	DeviceTap Device = iota
	// DeviceMacvtap is a macvtap device, as Cloud Hypervisor can use. The
	// frames of the guest leave through its egress hook.
	//
	// The macvtap device is also a host interface, and what the host sends
	// through it passes the same hook. Disable IPv6 on it, so that the host
	// does not send its own neighbour discovery and MLD as the guest.
	//
	// A probe that the host sends on a macvtap device leaves through the
	// lower device instead of reaching the guest, so RawProber does not
	// work. Give a guest on a macvtap device static addresses.
	DeviceMacvtap
)

func (d Device) attachType() ebpf.AttachType {
	if d == DeviceMacvtap {
		return ebpf.AttachTCXEgress
	}

	return ebpf.AttachTCXIngress
}

// InterfaceConfig configures the guard for one interface.
type InterfaceConfig struct {
	// MAC is the MAC address assigned to the guest.
	MAC net.HardwareAddr
	// EventBudget is the number of events per second that the guest can
	// cause. Zero means DefaultEventBudget.
	EventBudget uint16
	// Device is the kind of the host device. The default is DeviceTap.
	Device Device
}

// Counters are the packet counters of one interface.
type Counters struct {
	Pass             uint64
	DropMAC          uint64
	DropVLAN         uint64
	DropUnbound      uint64
	DropProtocol     uint64
	DropMalformed    uint64
	EventsSuppressed uint64
	EventsLost       uint64
}

// Guard owns the eBPF objects and the tcx links of the tap guard.
type Guard struct {
	mu    sync.Mutex
	objs  tapguardObjects
	links map[int]link.Link
}

// LoadOptions configures an instance of the guard program. The zero value
// loads one instance for the whole host.
type LoadOptions struct {
	// Interfaces is the maximum number of interfaces of the instance. Zero
	// means the size of the program, 4096.
	Interfaces uint32
	// Bindings is the maximum number of bound addresses. Zero means the size
	// of the program, 65536.
	Bindings uint32
	// Events is a ring buffer that the instance uses instead of its own, so
	// that the instances of a tenant share one. See NewEventsMap.
	Events *ebpf.Map
}

// Load loads one instance of the eBPF program and maps for the whole host.
func Load() (*Guard, error) {
	return LoadWithOptions(LoadOptions{})
}

// LoadWithOptions loads an instance of the eBPF program and its own maps.
// Instances do not share state, except a ring buffer given in Events.
func LoadWithOptions(opts LoadOptions) (*Guard, error) {
	if err := rlimit.RemoveMemlock(); err != nil {
		return nil, fmt.Errorf("removing memlock limit: %w", err)
	}

	spec, err := loadTapguard()
	if err != nil {
		return nil, fmt.Errorf("loading tapguard spec: %w", err)
	}

	if opts.Interfaces > 0 {
		spec.Maps["iface_configs"].MaxEntries = opts.Interfaces
		spec.Maps["counters"].MaxEntries = opts.Interfaces
	}

	if opts.Bindings > 0 {
		spec.Maps["bindings"].MaxEntries = opts.Bindings
		spec.Maps["routed"].MaxEntries = opts.Bindings
	}

	collection := &ebpf.CollectionOptions{}
	if opts.Events != nil {
		collection.MapReplacements = map[string]*ebpf.Map{"events": opts.Events}
	}

	guard := &Guard{links: map[int]link.Link{}}
	if err := spec.LoadAndAssign(&guard.objs, collection); err != nil {
		return nil, fmt.Errorf("loading tapguard objects: %w", err)
	}

	return guard, nil
}

// NewEventsMap creates a ring buffer for events that several instances of
// the guard can share.
func NewEventsMap() (*ebpf.Map, error) {
	spec, err := loadTapguard()
	if err != nil {
		return nil, fmt.Errorf("loading tapguard spec: %w", err)
	}

	events, err := ebpf.NewMap(spec.Maps["events"])
	if err != nil {
		return nil, fmt.Errorf("creating events ring buffer: %w", err)
	}

	return events, nil
}

// Attach configures an interface and attaches the program to the tcx hook
// that sees the frames of the guest: ingress for a tap, egress for a macvtap.
// The program runs before other tcx programs on the hook.
//
// The maps of the program are keyed by ifindex, which is unique only within
// a network namespace. Keep all interfaces of one Guard in the same network
// namespace, such as the host namespace.
func (g *Guard) Attach(ifindex int, config InterfaceConfig) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.links[ifindex]; ok {
		return fmt.Errorf("%w: %d", ErrAlreadyAttached, ifindex)
	}

	if err := g.configure(ifindex, config); err != nil {
		return err
	}

	tcx, err := link.AttachTCX(link.TCXOptions{
		Interface: ifindex,
		Program:   g.objs.TapGuard,
		Attach:    config.Device.attachType(),
		Anchor:    link.Head(),
	})
	if err != nil {
		return errors.Join(
			fmt.Errorf("attaching tcx to %d: %w", ifindex, err),
			g.deleteState(ifindex),
		)
	}

	g.links[ifindex] = tcx

	return nil
}

// Detach detaches the program from an interface and removes the
// configuration, counters and bindings of the interface.
func (g *Guard) Detach(ifindex int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	tcx, ok := g.links[ifindex]
	if !ok {
		return fmt.Errorf("%w: %d", ErrNotAttached, ifindex)
	}

	delete(g.links, ifindex)

	var errs []error
	if err := tcx.Close(); err != nil {
		errs = append(errs, fmt.Errorf("detaching from %d: %w", ifindex, err))
	}

	errs = append(errs, g.deleteState(ifindex))

	return errors.Join(errs...)
}

// Bind lets the guest behind an interface send from an address.
func (g *Guard) Bind(ifindex int, addr netip.Addr) error {
	var value uint8 = 1

	if err := g.objs.Bindings.Update(bindingKey(ifindex, addr), value, ebpf.UpdateAny); err != nil {
		return fmt.Errorf("binding %s to %d: %w", addr, ifindex, err)
	}

	return nil
}

// Unbind removes an address from an interface.
func (g *Guard) Unbind(ifindex int, addr netip.Addr) error {
	err := g.objs.Bindings.Delete(bindingKey(ifindex, addr))
	if err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
		return fmt.Errorf("unbinding %s from %d: %w", addr, ifindex, err)
	}

	return nil
}

// BindPrefix lets the guest behind an interface send from every address in a
// prefix that it routes.
func (g *Guard) BindPrefix(ifindex int, prefix netip.Prefix) error {
	var value uint8 = 1

	if err := g.objs.Routed.Update(routedKey(ifindex, prefix), value, ebpf.UpdateAny); err != nil {
		return fmt.Errorf("binding prefix %s to %d: %w", prefix, ifindex, err)
	}

	return nil
}

// UnbindPrefix removes a routed prefix from an interface.
func (g *Guard) UnbindPrefix(ifindex int, prefix netip.Prefix) error {
	err := g.objs.Routed.Delete(routedKey(ifindex, prefix))
	if err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
		return fmt.Errorf("unbinding prefix %s from %d: %w", prefix, ifindex, err)
	}

	return nil
}

// Counters returns the packet counters of an interface, summed over all CPUs.
func (g *Guard) Counters(ifindex int) (Counters, error) {
	var perCPU []tapguardGuardCounters

	if err := g.objs.Counters.Lookup(uint32(ifindex), &perCPU); err != nil {
		return Counters{}, fmt.Errorf("reading counters of %d: %w", ifindex, err)
	}

	var total [8]uint64

	for _, cpu := range perCPU {
		for i, value := range cpu.Values {
			total[i] += value
		}
	}

	return Counters{
		Pass:             total[0],
		DropMAC:          total[1],
		DropVLAN:         total[2],
		DropUnbound:      total[3],
		DropProtocol:     total[4],
		DropMalformed:    total[5],
		EventsSuppressed: total[6],
		EventsLost:       total[7],
	}, nil
}

// NewEventReader returns a reader for the events of the program.
func (g *Guard) NewEventReader() (*EventReader, error) {
	reader, err := ringbuf.NewReader(g.objs.Events)
	if err != nil {
		return nil, fmt.Errorf("opening event ring buffer: %w", err)
	}

	return &EventReader{reader: reader}, nil
}

// Close detaches the program from all interfaces and releases the eBPF
// objects.
func (g *Guard) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var errs []error

	for ifindex, tcx := range g.links {
		if err := tcx.Close(); err != nil {
			errs = append(errs, fmt.Errorf("detaching from %d: %w", ifindex, err))
		}

		delete(g.links, ifindex)
	}

	if err := g.objs.Close(); err != nil {
		errs = append(errs, fmt.Errorf("closing tapguard objects: %w", err))
	}

	return errors.Join(errs...)
}

// configure writes the configuration and zero counters of an interface.
func (g *Guard) configure(ifindex int, config InterfaceConfig) error {
	if len(config.MAC) != 6 {
		return errInvalidMAC
	}

	if config.EventBudget == 0 {
		config.EventBudget = DefaultEventBudget
	}

	key := uint32(ifindex)

	counters := make([]tapguardGuardCounters, ebpf.MustPossibleCPU())
	if err := g.objs.Counters.Update(key, counters, ebpf.UpdateAny); err != nil {
		return fmt.Errorf("creating counters for %d: %w", ifindex, err)
	}

	iface := tapguardGuardIface{EventBudget: config.EventBudget}
	copy(iface.Mac[:], config.MAC)

	if err := g.objs.IfaceConfigs.Update(key, iface, ebpf.UpdateAny); err != nil {
		return errors.Join(
			fmt.Errorf("configuring interface %d: %w", ifindex, err),
			g.deleteState(ifindex),
		)
	}

	return nil
}

func (g *Guard) deleteState(ifindex int) error {
	key := uint32(ifindex)

	var errs []error

	for _, m := range []*ebpf.Map{g.objs.IfaceConfigs, g.objs.Counters} {
		if err := m.Delete(key); err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
			errs = append(errs, fmt.Errorf("deleting state of %d: %w", ifindex, err))
		}
	}

	var (
		cursor   tapguardGuardBindingKey
		value    uint8
		bindings []tapguardGuardBindingKey
	)

	entries := g.objs.Bindings.Iterate()
	for entries.Next(&cursor, &value) {
		if cursor.Ifindex == key {
			bindings = append(bindings, cursor)
		}
	}

	if err := entries.Err(); err != nil {
		errs = append(errs, fmt.Errorf("listing bindings of %d: %w", ifindex, err))
	}

	for _, binding := range bindings {
		if err := g.objs.Bindings.Delete(binding); err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
			errs = append(errs, fmt.Errorf("deleting binding of %d: %w", ifindex, err))
		}
	}

	errs = append(errs, g.deleteRouted(ifindex))

	return errors.Join(errs...)
}

func (g *Guard) deleteRouted(ifindex int) error {
	var (
		cursor tapguardGuardRoutedKey
		value  uint8
		keys   []tapguardGuardRoutedKey
		errs   []error
	)

	entries := g.objs.Routed.Iterate()
	for entries.Next(&cursor, &value) {
		if cursor.Ifindex == uint32(ifindex) {
			keys = append(keys, cursor)
		}
	}

	if err := entries.Err(); err != nil {
		errs = append(errs, fmt.Errorf("listing routed prefixes of %d: %w", ifindex, err))
	}

	for _, key := range keys {
		if err := g.objs.Routed.Delete(key); err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
			errs = append(errs, fmt.Errorf("deleting routed prefix of %d: %w", ifindex, err))
		}
	}

	return errors.Join(errs...)
}

func bindingKey(ifindex int, addr netip.Addr) tapguardGuardBindingKey {
	key := tapguardGuardBindingKey{Ifindex: uint32(ifindex)}

	addr = addr.Unmap()
	if addr.Is4() {
		key.Family = familyIPv4
		raw := addr.As4()
		copy(key.Addr[:], raw[:])
	} else {
		key.Family = familyIPv6
		raw := addr.As16()
		copy(key.Addr[:], raw[:])
	}

	return key
}

// routedKeyFixedBits is ROUTED_KEY_FIXED_BITS of the program.
const routedKeyFixedBits = 64

func routedKey(ifindex int, prefix netip.Prefix) tapguardGuardRoutedKey {
	prefix = prefix.Masked()
	key := tapguardGuardRoutedKey{
		Prefixlen: uint32(routedKeyFixedBits + prefix.Bits()),
		Ifindex:   uint32(ifindex),
	}

	addr := prefix.Addr()
	if addr.Is4() {
		key.Family = familyIPv4
		raw := addr.As4()
		copy(key.Addr[:], raw[:])
	} else {
		key.Family = familyIPv6
		raw := addr.As16()
		copy(key.Addr[:], raw[:])
	}

	return key
}

// EventReader reads events from the ring buffer of the program.
type EventReader struct {
	reader *ringbuf.Reader
}

// ReadEvent blocks until the next event and returns it. It returns
// ErrReaderClosed after Close.
func (r *EventReader) ReadEvent() (Event, error) {
	for {
		record, err := r.reader.Read()
		if err != nil {
			if errors.Is(err, ringbuf.ErrClosed) {
				return Event{}, ErrReaderClosed
			}

			return Event{}, fmt.Errorf("reading event: %w", err)
		}

		event, err := ParseEvent(record.RawSample)
		if err != nil {
			continue
		}

		return event, nil
	}
}

// Close unblocks ReadEvent and releases the reader.
func (r *EventReader) Close() error {
	if err := r.reader.Close(); err != nil {
		return fmt.Errorf("closing event reader: %w", err)
	}

	return nil
}
