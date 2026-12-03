package tapguard

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	g "github.com/onsi/gomega"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// nsProber sends probes from a network namespace.
type nsProber struct {
	netns  int
	prober *RawProber
}

func (p *nsProber) Probe(ifindex int, addr netip.Addr) error {
	return inNetns(p.netns, func() error { return p.prober.Probe(ifindex, addr) })
}

// addAddress adds an address without duplicate address detection, so that
// the address is usable at once.
func addAddress(link netlink.Link, cidr string) error {
	addr, err := netlink.ParseAddr(cidr)
	if err != nil {
		return err
	}

	addr.Flags = unix.IFA_F_NODAD

	return netlink.AddrAdd(link, addr)
}

// TestDiscovery checks address discovery against a real network stack. The
// guest is the peer of a veth pair in its own network namespace, with static
// IPv4 and IPv6 addresses. The guard runs on the host side of the pair, where
// the frames of the guest arrive on ingress as they do on a tap.
//
// The guest sends a datagram to the host. Its first neighbour request comes
// from an address that is not bound, so the guard drops it and reports the
// source. The Binder probes, the kernel of the guest replies, and the reply
// binds the address. The datagram arrives after the guest retransmits its
// neighbour request.
func TestDiscovery(t *testing.T) {
	guard := loadGuard(t)
	gt := g.NewWithT(t)

	hostNetns := newNetns(t)
	guestNetns := newNetns(t)

	enterNetns(t, hostNetns)

	gt.Expect(netlink.LinkAdd(&netlink.Veth{
		LinkAttrs: netlink.LinkAttrs{Name: "tg-host"},
		PeerName:  "tg-guest",
	})).To(g.Succeed())

	host, err := netlink.LinkByName("tg-host")
	gt.Expect(err).NotTo(g.HaveOccurred())

	peer, err := netlink.LinkByName("tg-guest")
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(netlink.LinkSetNsFd(peer, guestNetns)).To(g.Succeed())

	gt.Expect(addAddress(host, "10.0.0.1/24")).To(g.Succeed())
	gt.Expect(addAddress(host, "2001:db8::1/64")).To(g.Succeed())
	gt.Expect(netlink.LinkSetUp(host)).To(g.Succeed())

	var guest net.HardwareAddr

	gt.Expect(inNetns(guestNetns, func() error {
		link, err := netlink.LinkByName("tg-guest")
		if err != nil {
			return err
		}

		for _, cidr := range []string{"10.0.0.5/24", "2001:db8::5/64"} {
			if err := addAddress(link, cidr); err != nil {
				return err
			}
		}

		guest = link.Attrs().HardwareAddr

		return netlink.LinkSetUp(link)
	})).To(g.Succeed())

	ifindex := host.Attrs().Index
	gt.Expect(guard.Attach(ifindex, InterfaceConfig{MAC: guest})).To(g.Succeed())

	binder := NewBinder(guard, &nsProber{netns: hostNetns, prober: NewRawProber()}, BinderConfig{})
	gt.Expect(binder.AddInterface(ifindex, Policy{
		MAC: guest,
		Prefixes: []netip.Prefix{
			netip.MustParsePrefix("10.0.0.0/24"),
			netip.MustParsePrefix("2001:db8::/64"),
		},
	})).To(g.Succeed())

	reader, err := guard.NewEventReader()
	gt.Expect(err).NotTo(g.HaveOccurred())

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)

	go func() { served <- Serve(ctx, reader, binder, 100*time.Millisecond, nil) }()

	t.Cleanup(func() {
		cancel()
		<-served
	})

	for _, tc := range []struct {
		name   string
		listen string
		guest  string
	}{
		{name: "IPv4", listen: "10.0.0.1:9999", guest: "10.0.0.5"},
		{name: "IPv6", listen: "[2001:db8::1]:9999", guest: "2001:db8::5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gt := g.NewWithT(t)

			// A subtest runs on its own goroutine, so open the socket in the
			// host namespace explicitly.
			var listener net.PacketConn

			gt.Expect(inNetns(hostNetns, func() error {
				var err error
				listener, err = net.ListenPacket("udp", tc.listen)

				return err
			})).To(g.Succeed())

			defer listener.Close()

			start := time.Now()

			gt.Expect(inNetns(guestNetns, func() error {
				conn, err := net.Dial("udp", tc.listen)
				if err != nil {
					return err
				}
				defer conn.Close()

				_, err = conn.Write([]byte("hello"))

				return err
			})).To(g.Succeed())

			gt.Expect(listener.SetReadDeadline(time.Now().Add(10 * time.Second))).To(g.Succeed())

			buf := make([]byte, 16)
			n, from, err := listener.ReadFrom(buf)
			gt.Expect(err).NotTo(g.HaveOccurred(), "the datagram of the guest did not arrive")
			gt.Expect(string(buf[:n])).To(g.Equal("hello"))
			gt.Expect(netip.MustParseAddrPort(from.String()).Addr()).To(g.Equal(netip.MustParseAddr(tc.guest)))

			t.Logf("first datagram from %s arrived after %s", tc.guest, time.Since(start).Round(time.Millisecond))

			gt.Expect(binder.Bindings(ifindex)).To(g.ContainElement(
				g.HaveField("Addr", netip.MustParseAddr(tc.guest)),
			))
		})
	}
}
