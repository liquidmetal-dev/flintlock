package tapguard

import (
	"bytes"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	g "github.com/onsi/gomega"
)

type fakeStore struct {
	bound   map[int]map[netip.Addr]bool
	routed  map[int]map[netip.Prefix]bool
	bindErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{bound: map[int]map[netip.Addr]bool{}}
}

func (s *fakeStore) Bind(ifindex int, addr netip.Addr) error {
	if s.bindErr != nil {
		return s.bindErr
	}

	if s.bound[ifindex] == nil {
		s.bound[ifindex] = map[netip.Addr]bool{}
	}

	s.bound[ifindex][addr] = true

	return nil
}

func (s *fakeStore) Unbind(ifindex int, addr netip.Addr) error {
	delete(s.bound[ifindex], addr)

	return nil
}

func (s *fakeStore) BindPrefix(ifindex int, prefix netip.Prefix) error {
	if s.bindErr != nil {
		return s.bindErr
	}

	if s.routed == nil {
		s.routed = map[int]map[netip.Prefix]bool{}
	}

	if s.routed[ifindex] == nil {
		s.routed[ifindex] = map[netip.Prefix]bool{}
	}

	s.routed[ifindex][prefix] = true

	return nil
}

func (s *fakeStore) UnbindPrefix(ifindex int, prefix netip.Prefix) error {
	delete(s.routed[ifindex], prefix)

	return nil
}

func (s *fakeStore) hasPrefix(ifindex int, prefix string) bool {
	return s.routed[ifindex][netip.MustParsePrefix(prefix)]
}

func (s *fakeStore) has(ifindex int, addr string) bool {
	return s.bound[ifindex][netip.MustParseAddr(addr)]
}

type probe struct {
	ifindex int
	addr    netip.Addr
}

type fakeProber struct {
	probes []probe
}

func (p *fakeProber) Probe(ifindex int, addr netip.Addr) error {
	p.probes = append(p.probes, probe{ifindex: ifindex, addr: addr})

	return nil
}

type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

var (
	macA = net.HardwareAddr{0x02, 0, 0, 0, 0, 0x0a}
	macB = net.HardwareAddr{0x02, 0, 0, 0, 0, 0x0b}
)

const (
	ifA = 10
	ifB = 11
)

type binderFixture struct {
	binder *Binder
	store  *fakeStore
	prober *fakeProber
	clock  *fakeClock
}

func newBinderFixture(t *testing.T) *binderFixture {
	t.Helper()

	fixture := &binderFixture{
		store:  newFakeStore(),
		prober: &fakeProber{},
		clock:  &fakeClock{now: time.Unix(1_700_000_000, 0)},
	}
	fixture.binder = NewBinder(fixture.store, fixture.prober, BinderConfig{
		RefreshAfter: 10 * time.Second,
		TTL:          30 * time.Second,
		ProbeGap:     time.Second,
		Now:          fixture.clock.Now,
	})

	return fixture
}

func policy(mac net.HardwareAddr, prefixes ...string) Policy {
	result := Policy{MAC: mac, MaxPerFamily: 2}
	for _, prefix := range prefixes {
		result.Prefixes = append(result.Prefixes, netip.MustParsePrefix(prefix))
	}

	return result
}

func claim(ifindex int, mac net.HardwareAddr, addr string) Event {
	return Event{Ifindex: ifindex, Kind: EventClaim, MAC: mac, Addr: netip.MustParseAddr(addr)}
}

func unknown(ifindex int, mac net.HardwareAddr, addr string) Event {
	return Event{Ifindex: ifindex, Kind: EventUnknownSource, MAC: mac, Addr: netip.MustParseAddr(addr)}
}

func TestBinder_claimInsidePrefixIsBound(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	gt.Expect(f.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24", "fe80::/64"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.5"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "fe80::5"))).To(g.Succeed())

	gt.Expect(f.store.has(ifA, "10.0.0.5")).To(g.BeTrue())
	gt.Expect(f.store.has(ifA, "fe80::5")).To(g.BeTrue())
	gt.Expect(f.binder.Bindings(ifA)).To(g.HaveLen(2))
}

func TestBinder_claimIsRejected(t *testing.T) {
	tests := []struct {
		name    string
		event   Event
		wantErr error
	}{
		{name: "outside prefixes", event: claim(ifA, macA, "192.168.1.5"), wantErr: ErrOutsidePrefixes},
		{name: "other MAC", event: claim(ifA, macB, "10.0.0.6"), wantErr: ErrMACMismatch},
		{name: "unknown interface", event: claim(99, macA, "10.0.0.6"), wantErr: ErrUnknownInterface},
		{name: "bound to another interface", event: claim(ifA, macA, "10.0.0.20"), wantErr: ErrAddressInUse},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gt := g.NewWithT(t)
			f := newBinderFixture(t)

			gt.Expect(f.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24"))).To(g.Succeed())
			gt.Expect(f.binder.AddInterface(ifB, policy(macB, "10.0.0.0/24"))).To(g.Succeed())
			gt.Expect(f.binder.HandleEvent(claim(ifB, macB, "10.0.0.20"))).To(g.Succeed())

			gt.Expect(f.binder.HandleEvent(tc.event)).To(g.MatchError(tc.wantErr))
			gt.Expect(f.store.bound[ifA]).To(g.BeEmpty())
		})
	}
}

func TestBinder_limitsAddressesPerFamily(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	gt.Expect(f.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24", "2001:db8::/64"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.1"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.2"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.3"))).To(g.MatchError(ErrTooManyAddresses))

	// The limit is per family.
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "2001:db8::1"))).To(g.Succeed())

	// A claim for an address that is already bound only refreshes it.
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.2"))).To(g.Succeed())
}

func TestBinder_staticAddresses(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	static := policy(macA, "10.0.0.0/24")
	static.Static = []netip.Addr{netip.MustParseAddr("10.0.0.9")}

	gt.Expect(f.binder.AddInterface(ifA, static)).To(g.Succeed())
	gt.Expect(f.store.has(ifA, "10.0.0.9")).To(g.BeTrue())

	// Static addresses are not probed and do not expire.
	f.clock.Advance(time.Hour)
	gt.Expect(f.binder.Refresh()).To(g.Succeed())
	gt.Expect(f.store.has(ifA, "10.0.0.9")).To(g.BeTrue())
	gt.Expect(f.prober.probes).To(g.BeEmpty())

	// Another interface cannot use the address, as static or learned.
	conflict := policy(macB, "10.0.0.0/24")
	conflict.Static = []netip.Addr{netip.MustParseAddr("10.0.0.9")}
	gt.Expect(f.binder.AddInterface(ifB, conflict)).To(g.MatchError(ErrAddressInUse))
	gt.Expect(f.binder.AddInterface(ifB, policy(macB, "10.0.0.0/24"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(claim(ifB, macB, "10.0.0.9"))).To(g.MatchError(ErrAddressInUse))
}

func TestBinder_unknownSourceIsProbedOnce(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	gt.Expect(f.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24"))).To(g.Succeed())

	gt.Expect(f.binder.HandleEvent(unknown(ifA, macA, "10.0.0.7"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(unknown(ifA, macA, "10.0.0.7"))).To(g.Succeed())
	gt.Expect(f.prober.probes).To(g.Equal([]probe{{ifindex: ifA, addr: netip.MustParseAddr("10.0.0.7")}}))

	// After the probe gap the address is probed again.
	f.clock.Advance(time.Second)
	gt.Expect(f.binder.HandleEvent(unknown(ifA, macA, "10.0.0.7"))).To(g.Succeed())
	gt.Expect(f.prober.probes).To(g.HaveLen(2))

	// Sources outside the prefixes are not probed.
	gt.Expect(f.binder.HandleEvent(unknown(ifA, macA, "172.16.0.1"))).To(g.MatchError(ErrOutsidePrefixes))
	gt.Expect(f.prober.probes).To(g.HaveLen(2))

	// The reply to the probe is a claim, which binds the address.
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.7"))).To(g.Succeed())
	gt.Expect(f.store.has(ifA, "10.0.0.7")).To(g.BeTrue())
}

func TestBinder_refreshProbesThenExpires(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	gt.Expect(f.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.5"))).To(g.Succeed())

	f.clock.Advance(5 * time.Second)
	gt.Expect(f.binder.Refresh()).To(g.Succeed())
	gt.Expect(f.prober.probes).To(g.BeEmpty())

	f.clock.Advance(5 * time.Second)
	gt.Expect(f.binder.Refresh()).To(g.Succeed())
	gt.Expect(f.prober.probes).To(g.HaveLen(1))

	// A reply keeps the binding.
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.5"))).To(g.Succeed())
	f.clock.Advance(29 * time.Second)
	gt.Expect(f.binder.Refresh()).To(g.Succeed())
	gt.Expect(f.store.has(ifA, "10.0.0.5")).To(g.BeTrue())

	// Without a reply the binding expires, and the address is free again.
	f.clock.Advance(time.Second)
	gt.Expect(f.binder.Refresh()).To(g.Succeed())
	gt.Expect(f.store.has(ifA, "10.0.0.5")).To(g.BeFalse())
	gt.Expect(f.binder.Bindings(ifA)).To(g.BeEmpty())
}

func TestBinder_removeInterfaceFreesAddresses(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	gt.Expect(f.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24"))).To(g.Succeed())
	gt.Expect(f.binder.AddInterface(ifB, policy(macB, "10.0.0.0/24"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.5"))).To(g.Succeed())

	gt.Expect(f.binder.RemoveInterface(ifA)).To(g.Succeed())
	gt.Expect(f.store.bound[ifA]).To(g.BeEmpty())
	gt.Expect(f.binder.HandleEvent(claim(ifB, macB, "10.0.0.5"))).To(g.Succeed())

	gt.Expect(f.binder.RemoveInterface(ifA)).To(g.MatchError(ErrUnknownInterface))
	gt.Expect(f.binder.AddInterface(ifB, policy(macB))).To(g.MatchError(ErrInterfaceExists))
}

func TestBinder_storeErrorDoesNotBind(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	gt.Expect(f.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24"))).To(g.Succeed())

	f.store.bindErr = errors.New("map is full")
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.5"))).To(g.HaveOccurred())
	gt.Expect(f.binder.Bindings(ifA)).To(g.BeEmpty())

	f.store.bindErr = nil
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.5"))).To(g.Succeed())
}

func TestBinder_policyNeedsMAC(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	gt.Expect(f.binder.AddInterface(ifA, Policy{})).To(g.MatchError(ErrNoMAC))
}

func TestBinder_staticOnlyPolicyLearnsNothing(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	gt.Expect(f.binder.AddInterface(ifA, Policy{
		MAC:    macA,
		Static: []netip.Addr{netip.MustParseAddr("10.0.0.9")},
	})).To(g.Succeed())

	// A claim for the static address only refreshes it.
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.9"))).To(g.Succeed())

	// Any other address is rejected and is not probed.
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.10"))).To(g.MatchError(ErrOutsidePrefixes))
	gt.Expect(f.binder.HandleEvent(unknown(ifA, macA, "10.0.0.11"))).To(g.MatchError(ErrOutsidePrefixes))
	gt.Expect(f.prober.probes).To(g.BeEmpty())
	gt.Expect(f.binder.Bindings(ifA)).To(g.ConsistOf(g.HaveField("Addr", netip.MustParseAddr("10.0.0.9"))))
}

func TestBinder_pauseStopsProbesAndExpiry(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	gt.Expect(f.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(claim(ifA, macA, "10.0.0.5"))).To(g.Succeed())

	gt.Expect(f.binder.Pause(ifA)).To(g.Succeed())

	// A paused guest cannot answer, so nothing is probed or expired.
	f.clock.Advance(time.Hour)
	gt.Expect(f.binder.Refresh()).To(g.Succeed())
	gt.Expect(f.prober.probes).To(g.BeEmpty())
	gt.Expect(f.store.has(ifA, "10.0.0.5")).To(g.BeTrue())

	// After the resume the guest has a full refresh interval and TTL again.
	gt.Expect(f.binder.Resume(ifA)).To(g.Succeed())
	f.clock.Advance(9 * time.Second)
	gt.Expect(f.binder.Refresh()).To(g.Succeed())
	gt.Expect(f.prober.probes).To(g.BeEmpty())

	f.clock.Advance(time.Second)
	gt.Expect(f.binder.Refresh()).To(g.Succeed())
	gt.Expect(f.prober.probes).To(g.HaveLen(1))

	f.clock.Advance(20 * time.Second)
	gt.Expect(f.binder.Refresh()).To(g.Succeed())
	gt.Expect(f.store.has(ifA, "10.0.0.5")).To(g.BeFalse())

	gt.Expect(f.binder.Pause(99)).To(g.MatchError(ErrUnknownInterface))
	gt.Expect(f.binder.Resume(99)).To(g.MatchError(ErrUnknownInterface))
}

func TestBinder_stats(t *testing.T) {
	gt := g.NewWithT(t)
	f := newBinderFixture(t)

	gt.Expect(f.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24"))).To(g.Succeed())
	gt.Expect(f.binder.AddInterface(ifB, policy(macB, "10.0.0.0/24"))).To(g.Succeed())
	gt.Expect(f.binder.HandleEvent(claim(ifB, macB, "10.0.0.20"))).To(g.Succeed())

	_ = f.binder.HandleEvent(claim(ifA, macA, "10.0.0.1"))    // accepted
	_ = f.binder.HandleEvent(claim(ifA, macA, "10.0.0.1"))    // refreshed
	_ = f.binder.HandleEvent(claim(ifA, macA, "10.0.0.2"))    // accepted
	_ = f.binder.HandleEvent(claim(ifA, macA, "10.0.0.3"))    // too many
	_ = f.binder.HandleEvent(claim(ifA, macB, "10.0.0.4"))    // wrong MAC
	_ = f.binder.HandleEvent(claim(ifA, macA, "10.0.0.20"))   // in use
	_ = f.binder.HandleEvent(claim(ifA, macA, "192.0.2.1"))   // outside
	_ = f.binder.HandleEvent(unknown(ifA, macA, "192.0.2.2")) // outside

	gt.Expect(f.binder.RemoveInterface(ifB)).To(g.Succeed())
	_ = f.binder.HandleEvent(unknown(ifA, macA, "2001:db8::1")) // outside

	f.clock.Advance(10 * time.Second)
	gt.Expect(f.binder.Refresh()).To(g.Succeed()) // probes 10.0.0.1 and 10.0.0.2
	f.clock.Advance(20 * time.Second)
	gt.Expect(f.binder.Refresh()).To(g.Succeed()) // expires both

	stats, err := f.binder.Stats(ifA)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(stats).To(g.Equal(Stats{
		ClaimsAccepted:           2,
		ClaimsRefreshed:          1,
		RejectedMACMismatch:      1,
		RejectedOutsidePrefixes:  3,
		RejectedAddressInUse:     1,
		RejectedTooManyAddresses: 1,
		Probes:                   2,
		Expired:                  2,
	}))

	_, err = f.binder.Stats(ifB)
	gt.Expect(err).To(g.MatchError(ErrUnknownInterface))
}

func TestBinder_sharedAddressWithinGroup(t *testing.T) {
	fixture := newBinderFixture(t)
	gt := g.NewWithT(t)

	vip := netip.MustParseAddr("10.0.0.100")
	shared := func(mac net.HardwareAddr) Policy {
		result := policy(mac, "10.0.0.0/24")
		result.Static = []netip.Addr{netip.MustParseAddr("10.0.0.5")}
		result.Shared = []netip.Addr{vip}
		result.Group = "cluster-a"

		if bytes.Equal(mac, macB) {
			result.Static = []netip.Addr{netip.MustParseAddr("10.0.0.6")}
		}

		return result
	}

	gt.Expect(fixture.binder.AddInterface(ifA, shared(macA))).To(g.Succeed())
	gt.Expect(fixture.binder.AddInterface(ifB, shared(macB))).To(g.Succeed())

	// Both interfaces can send from the VIP at once, so a failover needs no
	// new binding.
	gt.Expect(fixture.store.has(ifA, "10.0.0.100")).To(g.BeTrue())
	gt.Expect(fixture.store.has(ifB, "10.0.0.100")).To(g.BeTrue())
	gt.Expect(fixture.binder.HandleEvent(Event{Ifindex: ifB, Kind: EventClaim, MAC: macB, Addr: vip})).To(g.Succeed())
	gt.Expect(fixture.binder.Bindings(ifB)).To(g.ContainElement(g.And(
		g.HaveField("Addr", vip), g.HaveField("Static", true), g.HaveField("Shared", true),
	)))

	// Shared addresses do not expire and are not probed.
	fixture.clock.Advance(time.Hour)
	gt.Expect(fixture.binder.Refresh()).To(g.Succeed())
	gt.Expect(fixture.store.has(ifB, "10.0.0.100")).To(g.BeTrue())
	gt.Expect(fixture.prober.probes).To(g.BeEmpty())

	// A shared address does not count towards the limit of addresses.
	gt.Expect(fixture.binder.HandleEvent(Event{
		Ifindex: ifA, Kind: EventClaim, MAC: macA, Addr: netip.MustParseAddr("10.0.0.7"),
	})).To(g.Succeed())

	// The address stays bound to B when A goes, and is free when both go.
	gt.Expect(fixture.binder.RemoveInterface(ifA)).To(g.Succeed())
	gt.Expect(fixture.store.has(ifA, "10.0.0.100")).To(g.BeFalse())
	gt.Expect(fixture.store.has(ifB, "10.0.0.100")).To(g.BeTrue())

	gt.Expect(fixture.binder.RemoveInterface(ifB)).To(g.Succeed())
	gt.Expect(fixture.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24"))).To(g.Succeed())
	gt.Expect(fixture.binder.HandleEvent(Event{Ifindex: ifA, Kind: EventClaim, MAC: macA, Addr: vip})).To(g.Succeed())
	gt.Expect(fixture.store.has(ifA, "10.0.0.100")).To(g.BeTrue())
}

func TestBinder_sharedAddressOutsideGroup(t *testing.T) {
	fixture := newBinderFixture(t)
	gt := g.NewWithT(t)

	vip := netip.MustParseAddr("10.0.0.100")
	const ifC = 12

	owner := policy(macA, "10.0.0.0/24")
	owner.Shared = []netip.Addr{vip}
	owner.Group = "cluster-a"
	gt.Expect(fixture.binder.AddInterface(ifA, owner)).To(g.Succeed())

	// Another group cannot share the address.
	other := policy(macB, "10.0.0.0/24")
	other.Shared = []netip.Addr{vip}
	other.Group = "cluster-b"
	gt.Expect(fixture.binder.AddInterface(ifB, other)).To(g.MatchError(ErrAddressInUse))
	gt.Expect(fixture.store.has(ifB, "10.0.0.100")).To(g.BeFalse())

	// An interface that does not list the address cannot claim it, even
	// inside its prefixes and in the same group.
	sameGroup := policy(macB, "10.0.0.0/24")
	sameGroup.Group = "cluster-a"
	gt.Expect(fixture.binder.AddInterface(ifB, sameGroup)).To(g.Succeed())
	gt.Expect(fixture.binder.HandleEvent(Event{Ifindex: ifB, Kind: EventClaim, MAC: macB, Addr: vip})).
		To(g.MatchError(ErrAddressInUse))

	// Nor can it be a static address of another interface.
	static := policy(net.HardwareAddr{0x02, 0, 0, 0, 0, 0x0c})
	static.Static = []netip.Addr{vip}
	gt.Expect(fixture.binder.AddInterface(ifC, static)).To(g.MatchError(ErrAddressInUse))

	stats, err := fixture.binder.Stats(ifB)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(stats.RejectedAddressInUse).To(g.Equal(uint64(1)))
}

func TestBinder_sharedAddressNeedsGroup(t *testing.T) {
	fixture := newBinderFixture(t)

	withoutGroup := policy(macA)
	withoutGroup.Shared = []netip.Addr{netip.MustParseAddr("10.0.0.100")}

	g.NewWithT(t).Expect(fixture.binder.AddInterface(ifA, withoutGroup)).To(g.MatchError(ErrNoGroup))
}

func TestBinder_sharedAddressCannotTakeExclusiveAddress(t *testing.T) {
	fixture := newBinderFixture(t)
	gt := g.NewWithT(t)

	exclusive := policy(macA)
	exclusive.Static = []netip.Addr{netip.MustParseAddr("10.0.0.100")}
	gt.Expect(fixture.binder.AddInterface(ifA, exclusive)).To(g.Succeed())

	shared := policy(macB)
	shared.Shared = []netip.Addr{netip.MustParseAddr("10.0.0.100")}
	shared.Group = "cluster-a"
	gt.Expect(fixture.binder.AddInterface(ifB, shared)).To(g.MatchError(ErrAddressInUse))
}

func routedPolicy(mac net.HardwareAddr, group string, routed ...string) Policy {
	result := policy(mac, "10.0.0.0/24")
	result.Group = group
	result.Routed = prefixes(routed...)

	return result
}

func TestBinder_routedPrefixes(t *testing.T) {
	fixture := newBinderFixture(t)
	gt := g.NewWithT(t)

	const ifC = 12

	macC := net.HardwareAddr{0x02, 0, 0, 0, 0, 0x0c}

	gt.Expect(fixture.binder.AddInterface(ifA, routedPolicy(macA, "cluster-a", "10.244.1.0/24", "fd00:10:244:1::/64"))).
		To(g.Succeed())
	gt.Expect(fixture.store.hasPrefix(ifA, "10.244.1.0/24")).To(g.BeTrue())
	gt.Expect(fixture.store.hasPrefix(ifA, "fd00:10:244:1::/64")).To(g.BeTrue())
	gt.Expect(fixture.binder.Routed(ifA)).To(g.HaveLen(2))

	// Another group cannot route an overlapping prefix.
	gt.Expect(fixture.binder.AddInterface(ifB, routedPolicy(macB, "cluster-b", "10.244.0.0/16"))).
		To(g.MatchError(ErrAddressInUse))
	gt.Expect(fixture.store.hasPrefix(ifB, "10.244.0.0/16")).To(g.BeFalse())

	// The same group can, for example for a load balancer address that
	// several nodes announce.
	gt.Expect(fixture.binder.AddInterface(ifB, routedPolicy(macB, "cluster-a", "10.244.1.0/24"))).To(g.Succeed())

	// An interface of another group cannot claim or be given an address in a
	// routed prefix.
	other := policy(macC, "10.244.0.0/16")
	other.Group = "cluster-b"
	gt.Expect(fixture.binder.AddInterface(ifC, other)).To(g.Succeed())
	gt.Expect(fixture.binder.HandleEvent(Event{
		Ifindex: ifC, Kind: EventClaim, MAC: macC, Addr: netip.MustParseAddr("10.244.1.9"),
	})).To(g.MatchError(ErrAddressInUse))
	gt.Expect(fixture.binder.RemoveInterface(ifC)).To(g.Succeed())

	static := policy(macC)
	static.Static = []netip.Addr{netip.MustParseAddr("10.244.1.9")}
	gt.Expect(fixture.binder.AddInterface(ifC, static)).To(g.MatchError(ErrAddressInUse))

	// Removing the interfaces frees the prefix.
	gt.Expect(fixture.binder.RemoveInterface(ifA)).To(g.Succeed())
	gt.Expect(fixture.binder.RemoveInterface(ifB)).To(g.Succeed())
	gt.Expect(fixture.store.hasPrefix(ifA, "10.244.1.0/24")).To(g.BeFalse())
	gt.Expect(fixture.binder.AddInterface(ifC, routedPolicy(macC, "cluster-b", "10.244.0.0/16"))).To(g.Succeed())
}

func TestBinder_routedPrefixCannotCoverAnotherAddress(t *testing.T) {
	fixture := newBinderFixture(t)
	gt := g.NewWithT(t)

	static := policy(macA)
	static.Static = []netip.Addr{netip.MustParseAddr("10.244.1.9")}
	gt.Expect(fixture.binder.AddInterface(ifA, static)).To(g.Succeed())

	gt.Expect(fixture.binder.AddInterface(ifB, routedPolicy(macB, "cluster-b", "10.244.1.0/24"))).
		To(g.MatchError(ErrAddressInUse))
}

func TestBinder_routedPrefixMustBeMasked(t *testing.T) {
	fixture := newBinderFixture(t)

	g.NewWithT(t).Expect(fixture.binder.AddInterface(ifA, routedPolicy(macA, "", "10.244.1.1/24"))).
		To(g.MatchError(ErrInvalidPrefix))
}

func TestBinder_segmentsAreSeparateAddressSpaces(t *testing.T) {
	fixture := newBinderFixture(t)
	gt := g.NewWithT(t)

	const ifC = 12

	macC := net.HardwareAddr{0x02, 0, 0, 0, 0, 0x0c}

	tenant := func(mac net.HardwareAddr, segment, group string) Policy {
		result := routedPolicy(mac, group, "10.244.0.0/16")
		result.Static = []netip.Addr{netip.MustParseAddr("10.0.0.5")}
		result.Shared = []netip.Addr{netip.MustParseAddr("10.0.0.100")}
		result.Segment = segment

		return result
	}

	// Two tenants with the same node address, VIP and pod network, each in
	// its own VRF.
	gt.Expect(fixture.binder.AddInterface(ifA, tenant(macA, "vrf-a", "cluster-a"))).To(g.Succeed())
	gt.Expect(fixture.binder.AddInterface(ifB, tenant(macB, "vrf-b", "cluster-b"))).To(g.Succeed())
	gt.Expect(fixture.store.has(ifA, "10.0.0.5")).To(g.BeTrue())
	gt.Expect(fixture.store.has(ifB, "10.0.0.5")).To(g.BeTrue())
	gt.Expect(fixture.store.hasPrefix(ifB, "10.244.0.0/16")).To(g.BeTrue())

	// Both can learn the same address.
	claim := netip.MustParseAddr("10.0.0.6")
	gt.Expect(fixture.binder.HandleEvent(Event{Ifindex: ifA, Kind: EventClaim, MAC: macA, Addr: claim})).To(g.Succeed())
	gt.Expect(fixture.binder.HandleEvent(Event{Ifindex: ifB, Kind: EventClaim, MAC: macB, Addr: claim})).To(g.Succeed())

	// Within a segment the checks still apply.
	same := tenant(macC, "vrf-a", "cluster-c")
	gt.Expect(fixture.binder.AddInterface(ifC, same)).To(g.MatchError(ErrAddressInUse))

	inVRFA := policy(macC, "10.0.0.0/8")
	inVRFA.Segment = "vrf-a"
	gt.Expect(fixture.binder.AddInterface(ifC, inVRFA)).To(g.Succeed())
	gt.Expect(fixture.binder.HandleEvent(Event{Ifindex: ifC, Kind: EventClaim, MAC: macC, Addr: claim})).
		To(g.MatchError(ErrAddressInUse))
	gt.Expect(fixture.binder.HandleEvent(Event{
		Ifindex: ifC, Kind: EventClaim, MAC: macC, Addr: netip.MustParseAddr("10.244.3.3"),
	})).To(g.MatchError(ErrAddressInUse))

	// Removing one tenant leaves the other untouched.
	gt.Expect(fixture.binder.RemoveInterface(ifA)).To(g.Succeed())
	gt.Expect(fixture.store.has(ifB, "10.0.0.5")).To(g.BeTrue())
	gt.Expect(fixture.store.has(ifB, "10.0.0.6")).To(g.BeTrue())
	gt.Expect(fixture.binder.HandleEvent(Event{Ifindex: ifB, Kind: EventClaim, MAC: macB, Addr: claim})).To(g.Succeed())

	stats, err := fixture.binder.Stats(ifB)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(stats.RejectedAddressInUse).To(g.BeZero())
}

func TestBinder_adopt(t *testing.T) {
	fixture := newBinderFixture(t)
	gt := g.NewWithT(t)

	gt.Expect(fixture.binder.AddInterface(ifA, policy(macA, "10.0.0.0/24"))).To(g.Succeed())

	// The store already holds bindings from a previous process.
	kept := netip.MustParseAddr("10.0.0.7")
	stale := netip.MustParseAddr("192.168.9.9")
	gt.Expect(fixture.store.Bind(ifA, kept)).To(g.Succeed())
	gt.Expect(fixture.store.Bind(ifA, stale)).To(g.Succeed())

	gt.Expect(fixture.binder.Adopt(ifA, []netip.Addr{kept, stale})).To(g.Succeed())
	gt.Expect(fixture.binder.Bindings(ifA)).To(g.ConsistOf(g.SatisfyAll(
		g.HaveField("Addr", kept), g.HaveField("Static", false),
	)))
	gt.Expect(fixture.store.has(ifA, "192.168.9.9")).To(g.BeFalse())

	// An adopted address expires like a learned one.
	fixture.clock.Advance(time.Minute)
	gt.Expect(fixture.binder.Refresh()).To(g.Succeed())
	gt.Expect(fixture.store.has(ifA, "10.0.0.7")).To(g.BeFalse())

	gt.Expect(fixture.binder.Adopt(ifB, nil)).To(g.MatchError(ErrUnknownInterface))
}

func TestBinder_setRouted(t *testing.T) {
	fixture := newBinderFixture(t)
	gt := g.NewWithT(t)

	gt.Expect(fixture.binder.AddInterface(ifA, routedPolicy(macA, "", "10.244.1.0/24"))).To(g.Succeed())
	gt.Expect(fixture.binder.AddInterface(ifB, routedPolicy(macB, "", "10.244.2.0/24"))).To(g.Succeed())

	// Replace a prefix with a wider one that contains it.
	gt.Expect(fixture.binder.SetRouted(ifA, prefixes("10.244.0.0/23", "fd00:10:244:1::/64"))).To(g.Succeed())
	gt.Expect(fixture.binder.Routed(ifA)).To(g.ConsistOf(prefixes("10.244.0.0/23", "fd00:10:244:1::/64")))
	gt.Expect(fixture.store.hasPrefix(ifA, "10.244.0.0/23")).To(g.BeTrue())
	gt.Expect(fixture.store.hasPrefix(ifA, "10.244.1.0/24")).To(g.BeFalse())

	// A prefix that overlaps another interface is refused, and nothing
	// changes.
	gt.Expect(fixture.binder.SetRouted(ifA, prefixes("10.244.0.0/16"))).To(g.MatchError(ErrAddressInUse))
	gt.Expect(fixture.binder.Routed(ifA)).To(g.ConsistOf(prefixes("10.244.0.0/23", "fd00:10:244:1::/64")))
	gt.Expect(fixture.store.hasPrefix(ifA, "10.244.0.0/23")).To(g.BeTrue())

	// An empty list removes all routed prefixes.
	gt.Expect(fixture.binder.SetRouted(ifA, nil)).To(g.Succeed())
	gt.Expect(fixture.binder.Routed(ifA)).To(g.BeEmpty())
	gt.Expect(fixture.store.hasPrefix(ifA, "10.244.0.0/23")).To(g.BeFalse())

	gt.Expect(fixture.binder.SetRouted(99, nil)).To(g.MatchError(ErrUnknownInterface))
}

func TestBinder_setShared(t *testing.T) {
	fixture := newBinderFixture(t)
	gt := g.NewWithT(t)

	vip := netip.MustParseAddr("10.0.0.100")
	egressIP := netip.MustParseAddr("10.0.0.101")

	a := policy(macA, "10.0.0.0/24")
	a.Group = "cluster-a"
	gt.Expect(fixture.binder.AddInterface(ifA, a)).To(g.Succeed())

	b := policy(macB, "10.0.0.0/24")
	b.Group = "cluster-b"
	b.Shared = []netip.Addr{egressIP}
	gt.Expect(fixture.binder.AddInterface(ifB, b)).To(g.Succeed())

	gt.Expect(fixture.binder.SetShared(ifA, []netip.Addr{vip})).To(g.Succeed())
	gt.Expect(fixture.store.has(ifA, "10.0.0.100")).To(g.BeTrue())

	// An address that another group shares is refused, and nothing changes.
	gt.Expect(fixture.binder.SetShared(ifA, []netip.Addr{vip, egressIP})).To(g.MatchError(ErrAddressInUse))
	gt.Expect(fixture.store.has(ifA, "10.0.0.100")).To(g.BeTrue())
	gt.Expect(fixture.store.has(ifA, "10.0.0.101")).To(g.BeFalse())

	// Removing the address unbinds it.
	gt.Expect(fixture.binder.SetShared(ifA, nil)).To(g.Succeed())
	gt.Expect(fixture.store.has(ifA, "10.0.0.100")).To(g.BeFalse())

	noGroup := policy(net.HardwareAddr{0x02, 0, 0, 0, 0, 0x0c})
	gt.Expect(fixture.binder.AddInterface(12, noGroup)).To(g.Succeed())
	gt.Expect(fixture.binder.SetShared(12, []netip.Addr{vip})).To(g.MatchError(ErrNoGroup))
}
