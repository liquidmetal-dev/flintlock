package tapguard

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/cilium/ebpf"
	g "github.com/onsi/gomega"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// These tests load the eBPF program, so they need root (or CAP_BPF and
// CAP_NET_ADMIN) and a kernel with tcx (6.6 or later). They skip otherwise.

var guestMAC = net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}

const (
	verdictNext = 0xffffffff // TCX_NEXT (-1)
	verdictDrop = 2          // TCX_DROP
)

func loadGuard(t *testing.T) *Guard {
	t.Helper()

	if os.Geteuid() != 0 {
		t.Skip("loading eBPF programs needs root")
	}

	guard, err := Load()
	if errors.Is(err, ebpf.ErrNotSupported) {
		t.Skipf("kernel does not support the program: %v", err)
	}

	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = guard.Close() })

	return guard
}

// TestProgram runs the program on single frames with BPF_PROG_TEST_RUN. The
// kernel runs a test on the loopback device, so the interface is configured
// with ifindex 1. The program is not attached to loopback.
func TestProgram(t *testing.T) {
	guard := loadGuard(t)
	gt := g.NewWithT(t)

	const lo = 1

	gt.Expect(guard.configure(lo, InterfaceConfig{MAC: guestMAC})).To(g.Succeed())
	gt.Expect(guard.Bind(lo, netip.MustParseAddr("10.0.0.5"))).To(g.Succeed())
	gt.Expect(guard.Bind(lo, netip.MustParseAddr("fe80::1"))).To(g.Succeed())

	otherMAC := net.HardwareAddr{0x02, 0, 0, 0, 0, 0x99}
	mld := hopByHop(58, icmpv6(143, make([]byte, 4)))

	tests := []struct {
		name    string
		frame   []byte
		verdict uint32
	}{
		{"bound IPv4 source", ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.1", 6, nil), verdictNext},
		{"unbound IPv4 source", ipv4Frame(guestMAC, "10.0.0.6", "10.0.0.1", 6, nil), verdictDrop},
		{"spoofed MAC", ipv4Frame(otherMAC, "10.0.0.5", "10.0.0.1", 6, nil), verdictDrop},
		{"DHCP discover", ipv4Frame(guestMAC, "0.0.0.0", "255.255.255.255", 17, udpPayload(68, 67)), verdictNext},
		{"DHCP server reply", ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.9", 17, udpPayload(67, 68)), verdictDrop},
		{"other traffic from 0.0.0.0", ipv4Frame(guestMAC, "0.0.0.0", "10.0.0.1", 6, nil), verdictDrop},
		{"ARP probe", arpFrame(guestMAC, 1, guestMAC, "0.0.0.0", "10.0.0.6"), verdictNext},
		{"ARP request from bound", arpFrame(guestMAC, 1, guestMAC, "10.0.0.5", "10.0.0.1"), verdictNext},
		{"ARP request from unbound", arpFrame(guestMAC, 1, guestMAC, "10.0.0.6", "10.0.0.1"), verdictDrop},
		{"ARP with spoofed sender MAC", arpFrame(guestMAC, 2, otherMAC, "10.0.0.5", "10.0.0.1"), verdictDrop},
		{"VLAN tag", vlanFrame(broadcastMAC, guestMAC, 10, 0x0800, nil), verdictDrop},
		{"unknown EtherType", ethFrame(broadcastMAC, guestMAC, 0x88cc, make([]byte, 46)), verdictDrop},
		{"bound IPv6 source", ipv6Frame(guestMAC, "fe80::1", "fe80::2", 6, nil), verdictNext},
		{"unbound IPv6 source", ipv6Frame(guestMAC, "fe80::2", "fe80::1", 6, nil), verdictDrop},
		{"DAD", ipv6Frame(guestMAC, "::", "ff02::1:ff00:2", 58, icmpv6(135, make([]byte, 20))), verdictNext},
		{"router solicitation", ipv6Frame(guestMAC, "::", "ff02::2", 58, icmpv6(133, make([]byte, 4))), verdictNext},
		{"MLD report from ::", ipv6Frame(guestMAC, "::", "ff02::16", 0, mld), verdictNext},
		{"router advertisement", ipv6Frame(guestMAC, "fe80::1", "ff02::1", 58, icmpv6(134, make([]byte, 12))), verdictDrop},
		{"DHCPv6 server reply", ipv6Frame(guestMAC, "fe80::1", "fe80::2", 17, udpPayload(547, 546)), verdictDrop},
		{"NA with other MAC", ipv6Frame(guestMAC, "fe80::1", "ff02::1", 58, neighbourAdvert("fe80::1", otherMAC)), verdictDrop},
		{"NA for bound target", ipv6Frame(guestMAC, "fe80::1", "ff02::1", 58, neighbourAdvert("fe80::1", guestMAC)), verdictNext},
		{"NA for unbound target", ipv6Frame(guestMAC, "fe80::1", "ff02::1", 58, neighbourAdvert("fe80::9", guestMAC)), verdictDrop},
		{"RA behind extension headers", ipv6Frame(guestMAC, "fe80::1", "ff02::1", 0, hopByHop(60, destOpts(58, icmpv6(134, make([]byte, 12))))), verdictDrop},
		{"truncated IPv4", ethFrame(broadcastMAC, guestMAC, 0x0800, []byte{0x45}), verdictDrop},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			verdict, err := guard.objs.TapGuard.Run(&ebpf.RunOptions{Data: tc.frame})
			g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
			g.NewWithT(t).Expect(verdict).To(g.Equal(uint32(tc.verdict)))
		})
	}

	counters, err := guard.Counters(lo)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(counters.Pass).To(g.Equal(uint64(9)))
	gt.Expect(counters.DropMAC).To(g.Equal(uint64(3)))
	gt.Expect(counters.DropVLAN).To(g.Equal(uint64(1)))
	gt.Expect(counters.DropUnbound).To(g.Equal(uint64(5)))
	gt.Expect(counters.DropProtocol).To(g.Equal(uint64(5)))
	gt.Expect(counters.DropMalformed).To(g.Equal(uint64(1)))
}

func TestProgram_unguardedInterfacePasses(t *testing.T) {
	guard := loadGuard(t)

	verdict, err := guard.objs.TapGuard.Run(&ebpf.RunOptions{
		Data: ipv4Frame(guestMAC, "192.0.2.1", "192.0.2.2", 6, nil),
	})

	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
	g.NewWithT(t).Expect(verdict).To(g.Equal(uint32(verdictNext)))
}

func TestProgram_reportsClaimsAndUnknownSources(t *testing.T) {
	guard := loadGuard(t)
	gt := g.NewWithT(t)

	const lo = 1

	gt.Expect(guard.configure(lo, InterfaceConfig{MAC: guestMAC, EventBudget: 3})).To(g.Succeed())

	reader, err := guard.NewEventReader()
	gt.Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = reader.Close() })

	frames := [][]byte{
		// Gratuitous ARP: a claim.
		arpFrame(guestMAC, 1, guestMAC, "10.0.0.7", "10.0.0.7"),
		// Neighbour advertisement with a target link-layer address: a claim.
		ipv6Frame(guestMAC, "fe80::7", "ff02::1", 58, neighbourAdvert("fe80::7", guestMAC)),
		// Unbound source: an unknown source.
		ipv4Frame(guestMAC, "10.0.0.8", "10.0.0.1", 6, nil),
		// Over the budget of three events: suppressed.
		ipv4Frame(guestMAC, "10.0.0.9", "10.0.0.1", 6, nil),
	}

	for _, frame := range frames {
		_, err := guard.objs.TapGuard.Run(&ebpf.RunOptions{Data: frame})
		gt.Expect(err).NotTo(g.HaveOccurred())
	}

	want := []Event{
		{Ifindex: lo, Kind: EventClaim, MAC: guestMAC, Addr: netip.MustParseAddr("10.0.0.7")},
		{Ifindex: lo, Kind: EventClaim, MAC: guestMAC, Addr: netip.MustParseAddr("fe80::7")},
		{Ifindex: lo, Kind: EventUnknownSource, MAC: guestMAC, Addr: netip.MustParseAddr("10.0.0.8")},
	}

	for _, expected := range want {
		event, err := reader.ReadEvent()
		gt.Expect(err).NotTo(g.HaveOccurred())
		gt.Expect(event).To(g.Equal(expected))
	}

	counters, err := guard.Counters(lo)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(counters.EventsSuppressed).To(g.Equal(uint64(1)))
}

// tapFixture is a tap device in a new network namespace. Frames written to
// fd enter the host side of the tap as if a guest had sent them.
type tapFixture struct {
	ifindex int
	file    *os.File
}

// newTap creates a tap in a new network namespace. The calling goroutine is
// locked to its thread and stays in the namespace until the test ends.
func newTap(t *testing.T) *tapFixture {
	t.Helper()

	gt := g.NewWithT(t)

	enterNetns(t, newNetns(t))

	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("opening /dev/net/tun: %v", err)
	}

	ifr, err := unix.NewIfreq("tg0")
	gt.Expect(err).NotTo(g.HaveOccurred())
	ifr.SetUint16(unix.IFF_TAP | unix.IFF_NO_PI)
	gt.Expect(unix.IoctlIfreq(fd, unix.TUNSETIFF, ifr)).To(g.Succeed())
	gt.Expect(unix.SetNonblock(fd, true)).To(g.Succeed())

	file := os.NewFile(uintptr(fd), "tg0")
	t.Cleanup(func() { _ = file.Close() })

	tap, err := netlink.LinkByName("tg0")
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(netlink.LinkSetUp(tap)).To(g.Succeed())

	return &tapFixture{ifindex: tap.Attrs().Index, file: file}
}

func (f *tapFixture) send(t *testing.T, frame []byte) {
	t.Helper()

	_, err := f.file.Write(frame)
	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
}

// readFrame returns the next frame that the host sent to the guest and that
// matches, or fails the test after the timeout.
func (f *tapFixture) readFrame(t *testing.T, match func([]byte) bool) []byte {
	t.Helper()

	gt := g.NewWithT(t)
	deadline := time.Now().Add(2 * time.Second)
	gt.Expect(f.file.SetReadDeadline(deadline)).To(g.Succeed())

	buf := make([]byte, 2048)

	for {
		n, err := f.file.Read(buf)
		gt.Expect(err).NotTo(g.HaveOccurred(), "no matching frame from the host")

		if match(buf[:n]) {
			return append([]byte(nil), buf[:n]...)
		}
	}
}

func readEvent(t *testing.T, reader *EventReader) Event {
	t.Helper()

	events := make(chan Event, 1)
	errs := make(chan error, 1)

	go func() {
		event, err := reader.ReadEvent()
		if err != nil {
			errs <- err

			return
		}
		events <- event
	}()

	select {
	case event := <-events:
		return event
	case err := <-errs:
		t.Fatalf("reading event: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("no event from the program")
	}

	return Event{}
}

// TestTap attaches the guard to a real tap device and writes frames into the
// tap, which is the path that a VMM uses.
func TestTap(t *testing.T) {
	guard := loadGuard(t)
	tap := newTap(t)
	gt := g.NewWithT(t)

	gt.Expect(guard.Attach(tap.ifindex, InterfaceConfig{MAC: guestMAC})).To(g.Succeed())
	gt.Expect(guard.Attach(tap.ifindex, InterfaceConfig{MAC: guestMAC})).To(g.MatchError(ErrAlreadyAttached))

	reader, err := guard.NewEventReader()
	gt.Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = reader.Close() })

	binder := NewBinder(guard, NewRawProber(), BinderConfig{})
	gt.Expect(binder.AddInterface(tap.ifindex, Policy{
		MAC:      guestMAC,
		Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")},
	})).To(g.Succeed())

	// Before the guest claims an address, traffic from it is dropped and
	// reported as an unknown source.
	tap.send(t, ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.1", 6, nil))

	event := readEvent(t, reader)
	gt.Expect(event.Kind).To(g.Equal(EventUnknownSource))
	gt.Expect(event.Ifindex).To(g.Equal(tap.ifindex))
	gt.Expect(event.Addr).To(g.Equal(netip.MustParseAddr("10.0.0.5")))

	// The Binder probes the guest. The probe leaves the host through the tap.
	gt.Expect(binder.HandleEvent(event)).To(g.Succeed())

	probe := tap.readFrame(t, func(frame []byte) bool {
		return len(frame) >= 42 && frame[12] == 0x08 && frame[13] == 0x06
	})
	gt.Expect(probe[38:42]).To(g.Equal([]byte{10, 0, 0, 5}))

	// The guest replies. The reply is a claim, and the Binder binds the
	// address.
	tap.send(t, arpFrame(guestMAC, 2, guestMAC, "10.0.0.5", "0.0.0.0"))

	event = readEvent(t, reader)
	gt.Expect(event.Kind).To(g.Equal(EventClaim))
	gt.Expect(binder.HandleEvent(event)).To(g.Succeed())
	gt.Expect(binder.Bindings(tap.ifindex)).To(g.HaveLen(1))

	before, err := guard.Counters(tap.ifindex)
	gt.Expect(err).NotTo(g.HaveOccurred())

	// Traffic from the bound address passes. A spoofed source MAC and a VLAN
	// tag are dropped. The kernel moves the VLAN tag of a frame from a tap
	// into packet metadata before tcx runs.
	tap.send(t, ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.1", 6, nil))
	tap.send(t, ipv4Frame(net.HardwareAddr{0x02, 0, 0, 0, 0, 0x99}, "10.0.0.5", "10.0.0.1", 6, nil))
	// The kernel drops a tagged frame that is too short to untag, so the tagged
	// frame carries a full IPv4 header.
	tap.send(t, vlanFrame(broadcastMAC, guestMAC, 10, 0x0800, ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.1", 6, nil)[ethHeaderLen:]))

	gt.Eventually(func() Counters {
		counters, _ := guard.Counters(tap.ifindex)

		return counters
	}).Should(g.SatisfyAll(
		g.HaveField("Pass", before.Pass+1),
		g.HaveField("DropMAC", before.DropMAC+1),
		g.HaveField("DropVLAN", before.DropVLAN+1),
	))

	// After Detach the interface is not guarded and its state is gone.
	gt.Expect(guard.Detach(tap.ifindex)).To(g.Succeed())
	_, err = guard.Counters(tap.ifindex)
	gt.Expect(err).To(g.MatchError(ebpf.ErrKeyNotExist))
	gt.Expect(guard.Detach(tap.ifindex)).To(g.MatchError(ErrNotAttached))
}
