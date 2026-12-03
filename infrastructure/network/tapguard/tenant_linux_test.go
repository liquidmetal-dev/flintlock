package tapguard

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	g "github.com/onsi/gomega"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func skipWithoutRoot(t *testing.T) {
	t.Helper()

	if os.Geteuid() != 0 {
		t.Skip("loading eBPF programs needs root")
	}
}

// createTap creates a tap device in the current network namespace and
// returns it.
func createTap(t *testing.T, name string) *tapFixture {
	t.Helper()

	gt := g.NewWithT(t)

	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("opening /dev/net/tun: %v", err)
	}

	ifr, err := unix.NewIfreq(name)
	gt.Expect(err).NotTo(g.HaveOccurred())
	ifr.SetUint16(unix.IFF_TAP | unix.IFF_NO_PI)
	gt.Expect(unix.IoctlIfreq(fd, unix.TUNSETIFF, ifr)).To(g.Succeed())
	gt.Expect(unix.SetNonblock(fd, true)).To(g.Succeed())

	file := os.NewFile(uintptr(fd), name)
	t.Cleanup(func() { _ = file.Close() })

	tap, err := netlink.LinkByName(name)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(netlink.LinkSetUp(tap)).To(g.Succeed())

	return &tapFixture{ifindex: tap.Attrs().Index, file: file}
}

func newTenant(t *testing.T, segment string) *Tenant {
	t.Helper()

	return openTenant(t, TenantConfig{Segment: segment})
}

func openTenant(t *testing.T, config TenantConfig) *Tenant {
	t.Helper()

	tenant, err := NewTenant(config, nil)
	if errors.Is(err, ebpf.ErrNotSupported) {
		t.Skipf("kernel does not support the program: %v", err)
	}

	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = tenant.Close() })

	return tenant
}

func staticGuest(mac net.HardwareAddr, addrs ...string) GuestConfig {
	config := GuestConfig{Policy: Policy{MAC: mac}}
	for _, addr := range addrs {
		config.Policy.Static = append(config.Policy.Static, netip.MustParseAddr(addr))
	}

	return config
}

func (t *Tenant) guardOf(ifindex int) *Guard {
	return t.lookup(ifindex).guard
}

func attachedPrograms(t *testing.T, ifindex int) int {
	t.Helper()

	result, err := link.QueryPrograms(link.QueryOptions{Target: ifindex, Attach: ebpf.AttachTCXIngress})
	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())

	return len(result.Programs)
}

// TestTenant_guestsAreIsolated checks that the state of one guest cannot
// change what the program of another guest enforces, within a tenant and
// across tenants. A binding for guest a2 is written straight into the maps of
// guest a1 and of guest b1. With maps shared by all guests that would let a2
// send from the address; with an instance for each guest it does not.
func TestTenant_guestsAreIsolated(t *testing.T) {
	skipWithoutRoot(t)
	gt := g.NewWithT(t)

	enterNetns(t, newNetns(t))

	tapA1, tapA2, tapB1 := createTap(t, "tn-a1"), createTap(t, "tn-a2"), createTap(t, "tn-b1")
	macA1 := net.HardwareAddr{0x02, 0, 0, 0, 0xa, 1}
	macA2 := net.HardwareAddr{0x02, 0, 0, 0, 0xa, 2}
	macB1 := net.HardwareAddr{0x02, 0, 0, 0, 0xb, 1}

	tenantA := newTenant(t, "tenant-a")
	tenantB := newTenant(t, "tenant-b")

	gt.Expect(tenantA.AddGuest("a1", tapA1.ifindex, staticGuest(macA1, "10.0.0.5"))).To(g.Succeed())
	gt.Expect(tenantA.AddGuest("a2", tapA2.ifindex, staticGuest(macA2, "10.0.0.6"))).To(g.Succeed())
	// Tenant b uses the same address as guest a1, in its own segment.
	gt.Expect(tenantB.AddGuest("b1", tapB1.ifindex, staticGuest(macB1, "10.0.0.5"))).To(g.Succeed())

	// The Binder of each tenant wrote each binding only to the guest it
	// belongs to.
	var value uint8

	gt.Expect(tenantA.guardOf(tapA1.ifindex).objs.Bindings.Lookup(
		bindingKey(tapA1.ifindex, netip.MustParseAddr("10.0.0.5")), &value)).To(g.Succeed())
	gt.Expect(tenantA.guardOf(tapA2.ifindex).objs.Bindings.Lookup(
		bindingKey(tapA1.ifindex, netip.MustParseAddr("10.0.0.5")), &value)).To(g.MatchError(ebpf.ErrKeyNotExist))

	// Plant a binding of 10.0.0.9 for guest a2 in the maps of a1 and b1.
	planted := netip.MustParseAddr("10.0.0.9")
	gt.Expect(tenantA.guardOf(tapA1.ifindex).Bind(tapA2.ifindex, planted)).To(g.Succeed())
	gt.Expect(tenantB.guardOf(tapB1.ifindex).Bind(tapA2.ifindex, planted)).To(g.Succeed())

	readerA, err := tenantA.NewEventReader()
	gt.Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = readerA.Close() })

	readerB, err := tenantB.NewEventReader()
	gt.Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = readerB.Close() })

	tapA1.send(t, ipv4Frame(macA1, "10.0.0.5", "10.0.0.1", 17, udpPayload(1, 2)))
	tapA2.send(t, ipv4Frame(macA2, "10.0.0.6", "10.0.0.1", 17, udpPayload(1, 2)))
	tapA2.send(t, ipv4Frame(macA2, "10.0.0.9", "10.0.0.1", 17, udpPayload(1, 2)))
	tapB1.send(t, ipv4Frame(macB1, "10.0.0.5", "10.0.0.1", 17, udpPayload(1, 2)))

	gt.Eventually(func() Counters {
		counters, _ := tenantA.Counters(tapA2.ifindex)

		return counters
	}).Should(g.SatisfyAll(g.HaveField("Pass", uint64(1)), g.HaveField("DropUnbound", uint64(1))))

	countersA1, err := tenantA.Counters(tapA1.ifindex)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(countersA1.Pass).To(g.Equal(uint64(1)))

	countersB1, err := tenantB.Counters(tapB1.ifindex)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(countersB1.Pass).To(g.Equal(uint64(1)))

	// The unknown source of a2 is an event of tenant a only.
	event := readEvent(t, readerA)
	gt.Expect(event.Ifindex).To(g.Equal(tapA2.ifindex))
	gt.Expect(event.Addr).To(g.Equal(planted))

	readerB.reader.SetDeadline(time.Now().Add(300 * time.Millisecond))
	_, err = readerB.ReadEvent()
	gt.Expect(err).To(g.MatchError(os.ErrDeadlineExceeded), "tenant b received an event of tenant a")
}

func TestTenant_removeGuest(t *testing.T) {
	skipWithoutRoot(t)
	gt := g.NewWithT(t)

	enterNetns(t, newNetns(t))

	tap := createTap(t, "tn-r1")
	tenant := newTenant(t, "")

	egress := EgressPolicy{Mode: EgressNone}
	config := staticGuest(guestMAC, "10.0.0.5")
	config.Egress = &egress

	gt.Expect(tenant.AddGuest("r1", tap.ifindex, config)).To(g.Succeed())
	gt.Expect(tenant.AddGuest("r1", tap.ifindex, config)).To(g.MatchError(ErrAlreadyAttached))
	gt.Expect(attachedPrograms(t, tap.ifindex)).To(g.Equal(2))

	gt.Expect(tenant.UpdateEgress(tap.ifindex, EgressPolicy{Mode: EgressInternet})).To(g.Succeed())

	gt.Expect(tenant.RemoveGuest(tap.ifindex)).To(g.Succeed())
	gt.Expect(attachedPrograms(t, tap.ifindex)).To(g.BeZero())
	gt.Expect(tenant.Binder().Bindings(tap.ifindex)).To(g.BeEmpty())
	gt.Expect(tenant.RemoveGuest(tap.ifindex)).To(g.MatchError(ErrNotAttached))
}

func TestTenant_invalidNames(t *testing.T) {
	_, err := NewTenant(TenantConfig{Segment: "../etc"}, nil)
	g.NewWithT(t).Expect(err).To(g.MatchError(ErrInvalidName))
}

func TestTenant_check(t *testing.T) {
	skipWithoutRoot(t)
	gt := g.NewWithT(t)

	enterNetns(t, newNetns(t))

	tap := createTap(t, "tn-c1")
	tenant := newTenant(t, "")

	gt.Expect(tenant.Check(tap.ifindex)).To(g.MatchError(ErrNotAttached))
	gt.Expect(tenant.AddGuest("c1", tap.ifindex, staticGuest(guestMAC, "10.0.0.5"))).To(g.Succeed())
	gt.Expect(tenant.Check(tap.ifindex)).To(g.Succeed())

	// Another program at the head of the hook runs before the guard.
	other, err := LoadWithOptions(LoadOptions{Interfaces: 1, Bindings: 1})
	gt.Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = other.Close() })
	gt.Expect(other.Attach(tap.ifindex, InterfaceConfig{MAC: guestMAC})).To(g.Succeed())

	gt.Expect(tenant.Check(tap.ifindex)).To(g.MatchError(ErrGuardNotFirst))
}
