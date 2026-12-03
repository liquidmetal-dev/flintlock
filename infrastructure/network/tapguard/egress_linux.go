package tapguard

import (
	"errors"
	"fmt"
	"net/netip"
	"sync"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/rlimit"
)

// Values of enum egress_mode in the program.
const (
	egressModeNone   = 1
	egressModeFilter = 2
)

// ruleKeyFixedBits is RULE_KEY_FIXED_BITS of the program: the bits of the
// ifindex, family and padding in front of the address.
const ruleKeyFixedBits = 64

// EgressCounters are the packet counters of the egress program for one
// interface.
type EgressCounters struct {
	// Pass counts packets that an allow rule passed.
	Pass uint64
	// PassControl counts ARP, neighbour discovery, MLD and DHCP client
	// packets.
	PassControl uint64
	// PassReply counts replies to inbound peers that a rule would drop.
	PassReply uint64
	// DropNone counts packets dropped in mode none.
	DropNone uint64
	// DropGateway counts unicast frames to a MAC other than the gateway.
	DropGateway uint64
	// DropDenied counts packets to denied destinations.
	DropDenied uint64
	// DropBlocked counts packets to blocked destinations.
	DropBlocked uint64
	// DropPort counts packets to an allowed prefix on a port that is not
	// allowed.
	DropPort uint64
	// DropFragment counts later fragments to a prefix with port ranges.
	DropFragment uint64
	// DropProtocol counts frames that are not ARP, IPv4 or IPv6.
	DropProtocol uint64
	// DropMalformed counts frames that could not be parsed.
	DropMalformed uint64
}

// egressState is what was written for one interface.
type egressState struct {
	rules   []egressEgressRuleKey
	inbound []egressEgressRuleKey
}

// Egress owns the eBPF objects and the tcx links of the egress program.
type Egress struct {
	mu     sync.Mutex
	objs   egressObjects
	links  map[int]link.Link
	states map[int]*egressState
}

// LoadEgress loads one instance of the egress program and maps for the whole
// host.
func LoadEgress() (*Egress, error) {
	return LoadEgressWithOptions(EgressLoadOptions{})
}

// EgressLoadOptions configures an instance of the egress program. The zero
// value loads one instance for the whole host.
type EgressLoadOptions struct {
	// Interfaces is the maximum number of interfaces of the instance. Zero
	// means the size of the program, 4096.
	Interfaces uint32
	// Rules is the maximum number of rules in each trie. Zero means the size
	// of the program, 65536.
	Rules uint32
}

// LoadEgressWithOptions loads an instance of the egress program and its own
// maps. Instances do not share state.
func LoadEgressWithOptions(opts EgressLoadOptions) (*Egress, error) {
	if err := rlimit.RemoveMemlock(); err != nil {
		return nil, fmt.Errorf("removing memlock limit: %w", err)
	}

	spec, err := loadEgress()
	if err != nil {
		return nil, fmt.Errorf("loading egress spec: %w", err)
	}

	if opts.Interfaces > 0 {
		spec.Maps["egress_ifaces"].MaxEntries = opts.Interfaces
		spec.Maps["egress_counters"].MaxEntries = opts.Interfaces
	}

	if opts.Rules > 0 {
		spec.Maps["egress_rules"].MaxEntries = opts.Rules
		spec.Maps["inbound_rules"].MaxEntries = opts.Rules
	}

	egress := &Egress{links: map[int]link.Link{}, states: map[int]*egressState{}}
	if err := spec.LoadAndAssign(&egress.objs, nil); err != nil {
		return nil, fmt.Errorf("loading egress objects: %w", err)
	}

	return egress, nil
}

// Attach writes the policy of an interface and attaches the program to the
// tcx hook that sees the frames of the guest (see Device), after the programs
// that are already attached. Attach the Guard first, with the same device, so
// that the guard checks the source of a packet before the policy checks its
// destination.
func (e *Egress) Attach(ifindex int, device Device, policy EgressPolicy) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.links[ifindex]; ok {
		return fmt.Errorf("%w: %d", ErrAlreadyAttached, ifindex)
	}

	if err := e.configure(ifindex, policy); err != nil {
		return err
	}

	tcx, err := link.AttachTCX(link.TCXOptions{
		Interface: ifindex,
		Program:   e.objs.TapEgress,
		Attach:    device.attachType(),
		Anchor:    link.Tail(),
	})
	if err != nil {
		return errors.Join(
			fmt.Errorf("attaching tcx to %d: %w", ifindex, err),
			e.deleteState(ifindex),
		)
	}

	e.links[ifindex] = tcx

	return nil
}

// Update replaces the policy of an attached interface. Each rule changes
// atomically, the policy as a whole does not. Rules are written from the
// most specific prefix to the default, so a default that changes to allow
// is written after the denies under it. Stale rules are removed after that,
// and the mode changes last. If Update fails, the interface can have a mix
// of the old and the new policy; call Update again or Detach.
func (e *Egress) Update(ifindex int, policy EgressPolicy) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.links[ifindex]; !ok {
		return fmt.Errorf("%w: %d", ErrNotAttached, ifindex)
	}

	return e.configure(ifindex, policy)
}

// Detach detaches the program from an interface and removes its policy and
// counters.
func (e *Egress) Detach(ifindex int) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	tcx, ok := e.links[ifindex]
	if !ok {
		return fmt.Errorf("%w: %d", ErrNotAttached, ifindex)
	}

	delete(e.links, ifindex)

	var errs []error
	if err := tcx.Close(); err != nil {
		errs = append(errs, fmt.Errorf("detaching from %d: %w", ifindex, err))
	}

	errs = append(errs, e.deleteState(ifindex))

	return errors.Join(errs...)
}

// Counters returns the packet counters of an interface, summed over all CPUs.
func (e *Egress) Counters(ifindex int) (EgressCounters, error) {
	var perCPU []egressEgressCounterValues

	if err := e.objs.EgressCounters.Lookup(uint32(ifindex), &perCPU); err != nil {
		return EgressCounters{}, fmt.Errorf("reading counters of %d: %w", ifindex, err)
	}

	var total [11]uint64

	for _, cpu := range perCPU {
		for i, value := range cpu.Values {
			total[i] += value
		}
	}

	return EgressCounters{
		Pass:          total[0],
		PassControl:   total[1],
		PassReply:     total[2],
		DropNone:      total[3],
		DropGateway:   total[4],
		DropDenied:    total[5],
		DropBlocked:   total[6],
		DropPort:      total[7],
		DropFragment:  total[8],
		DropProtocol:  total[9],
		DropMalformed: total[10],
	}, nil
}

// Close detaches the program from all interfaces and releases the eBPF
// objects.
func (e *Egress) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	var errs []error

	for ifindex, tcx := range e.links {
		if err := tcx.Close(); err != nil {
			errs = append(errs, fmt.Errorf("detaching from %d: %w", ifindex, err))
		}

		delete(e.links, ifindex)
	}

	if err := e.objs.Close(); err != nil {
		errs = append(errs, fmt.Errorf("closing egress objects: %w", err))
	}

	return errors.Join(errs...)
}

// configure writes the policy of an interface. A new interface gets zero
// counters. The interface entry is written last, so that the mode changes
// after the rules.
func (e *Egress) configure(ifindex int, policy EgressPolicy) error {
	compiled, err := policy.compile()
	if err != nil {
		return err
	}

	key := uint32(ifindex)

	state, ok := e.states[ifindex]
	if !ok {
		counters := make([]egressEgressCounterValues, ebpf.MustPossibleCPU())
		if err := e.objs.EgressCounters.Update(key, counters, ebpf.UpdateAny); err != nil {
			return fmt.Errorf("creating counters for %d: %w", ifindex, err)
		}

		state = &egressState{}
		e.states[ifindex] = state
	}

	rules, err := writeRules(e.objs.EgressRules, ifindex, compiled.rules, state.rules)
	state.rules = rules

	if err != nil {
		return fmt.Errorf("writing rules of %d: %w", ifindex, err)
	}

	inbound, err := writeRules(e.objs.InboundRules, ifindex, compiled.inbound, state.inbound)
	state.inbound = inbound

	if err != nil {
		return fmt.Errorf("writing inbound rules of %d: %w", ifindex, err)
	}

	iface := egressEgressIface{Mode: egressModeNone}
	if compiled.filter {
		iface.Mode = egressModeFilter
	}

	if len(compiled.gateway) == 6 {
		iface.HasGateway = 1
		copy(iface.GatewayMac[:], compiled.gateway)
	}

	if err := e.objs.EgressIfaces.Update(key, iface, ebpf.UpdateAny); err != nil {
		return fmt.Errorf("configuring interface %d: %w", ifindex, err)
	}

	return nil
}

// writeRules writes rules to a trie and removes the stale keys of the
// previous rules. It returns the keys that are in the trie afterwards.
func writeRules(
	trie *ebpf.Map, ifindex int, rules []compiledRule, previous []egressEgressRuleKey,
) ([]egressEgressRuleKey, error) {
	written := make([]egressEgressRuleKey, 0, len(rules))
	current := make(map[egressEgressRuleKey]bool, len(rules))

	// The rules are sorted from the least specific prefix. Write the most
	// specific first, so that a default allow is written last.
	for i := len(rules) - 1; i >= 0; i-- {
		rule := rules[i]
		key := ruleKey(ifindex, rule.prefix)

		value := egressEgressRule{Action: uint8(rule.action), Nports: uint8(len(rule.ports))}
		for i, port := range rule.ports {
			value.Ports[i].Protocol = port.Protocol
			value.Ports[i].First = port.First
			value.Ports[i].Last = port.Last
		}

		if err := trie.Update(key, value, ebpf.UpdateAny); err != nil {
			// Keep track of the stale keys too, so that a later write or
			// delete removes them.
			return append(written, previous...), fmt.Errorf("writing rule for %s: %w", rule.prefix, err)
		}

		written = append(written, key)
		current[key] = true
	}

	var errs []error

	for _, key := range previous {
		if current[key] {
			continue
		}

		if err := trie.Delete(key); err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
			errs = append(errs, err)
			written = append(written, key)
		}
	}

	return written, errors.Join(errs...)
}

func (e *Egress) deleteState(ifindex int) error {
	key := uint32(ifindex)

	var errs []error

	for _, m := range []*ebpf.Map{e.objs.EgressIfaces, e.objs.EgressCounters} {
		if err := m.Delete(key); err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
			errs = append(errs, fmt.Errorf("deleting state of %d: %w", ifindex, err))
		}
	}

	if state, ok := e.states[ifindex]; ok {
		for _, trie := range []struct {
			m    *ebpf.Map
			keys []egressEgressRuleKey
		}{{e.objs.EgressRules, state.rules}, {e.objs.InboundRules, state.inbound}} {
			for _, ruleKey := range trie.keys {
				if err := trie.m.Delete(ruleKey); err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
					errs = append(errs, fmt.Errorf("deleting rule of %d: %w", ifindex, err))
				}
			}
		}

		delete(e.states, ifindex)
	}

	return errors.Join(errs...)
}

func ruleKey(ifindex int, prefix netip.Prefix) egressEgressRuleKey {
	key := egressEgressRuleKey{
		Prefixlen: uint32(ruleKeyFixedBits + prefix.Bits()),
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
