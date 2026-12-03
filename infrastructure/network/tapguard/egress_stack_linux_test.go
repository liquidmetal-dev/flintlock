package tapguard

import (
	"context"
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
)

// egressStack is a guest with a real network stack behind a veth pair, with
// the guard and the egress program on the host side.
type egressStack struct {
	host, guest int // network namespaces
	ifindex     int
	hostMAC     net.HardwareAddr
	guard       *Guard
	egress      *Egress
}

// Addresses of the stack. The host also has public addresses, which stand
// for the internet.
const (
	stackHost4   = "10.0.0.1"
	stackGuest4  = "10.0.0.5"
	stackPublic4 = "8.8.8.8"
	stackHost6   = "2001:db8::1"
	stackGuest6  = "2001:db8::5"
	stackPublic6 = "2606:4700::1111"
)

func newEgressStack(t *testing.T) *egressStack {
	t.Helper()

	guard := loadGuard(t)
	egress := loadEgressProgram(t)
	gt := g.NewWithT(t)

	stack := &egressStack{host: newNetns(t), guest: newNetns(t), guard: guard, egress: egress}

	// tcx resolves the ifindex in the namespace of the calling thread.
	enterNetns(t, stack.host)

	var guestMAC net.HardwareAddr

	gt.Expect(inNetns(stack.host, func() error {
		if err := netlink.LinkAdd(&netlink.Veth{
			LinkAttrs: netlink.LinkAttrs{Name: "eg-host"},
			PeerName:  "eg-guest",
		}); err != nil {
			return err
		}

		host, err := netlink.LinkByName("eg-host")
		if err != nil {
			return err
		}

		peer, err := netlink.LinkByName("eg-guest")
		if err != nil {
			return err
		}

		if err := netlink.LinkSetNsFd(peer, stack.guest); err != nil {
			return err
		}

		for _, cidr := range []string{
			stackHost4 + "/24", stackPublic4 + "/32", stackHost6 + "/64", stackPublic6 + "/128",
		} {
			if err := addAddress(host, cidr); err != nil {
				return err
			}
		}

		stack.ifindex = host.Attrs().Index
		stack.hostMAC = host.Attrs().HardwareAddr

		return netlink.LinkSetUp(host)
	})).To(g.Succeed())

	gt.Expect(inNetns(stack.guest, func() error {
		link, err := netlink.LinkByName("eg-guest")
		if err != nil {
			return err
		}

		for _, cidr := range []string{stackGuest4 + "/24", stackGuest6 + "/64"} {
			if err := addAddress(link, cidr); err != nil {
				return err
			}
		}

		guestMAC = link.Attrs().HardwareAddr

		if err := netlink.LinkSetUp(link); err != nil {
			return err
		}

		for _, gateway := range []string{stackHost4, stackHost6} {
			gw := net.ParseIP(gateway)
			if err := netlink.RouteAdd(&netlink.Route{LinkIndex: link.Attrs().Index, Gw: gw}); err != nil {
				return err
			}
		}

		return nil
	})).To(g.Succeed())

	gt.Expect(guard.Attach(stack.ifindex, InterfaceConfig{MAC: guestMAC})).To(g.Succeed())
	gt.Expect(egress.Attach(stack.ifindex, DeviceTap, EgressPolicy{Mode: EgressNone})).To(g.Succeed())

	binder := NewBinder(guard, &nsProber{netns: stack.host, prober: NewRawProber()}, BinderConfig{})
	gt.Expect(binder.AddInterface(stack.ifindex, Policy{
		MAC:      guestMAC,
		Prefixes: prefixes("10.0.0.0/24", "2001:db8::/64"),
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

	return stack
}

// update sets the policy, with the MAC of the host as the gateway.
func (s *egressStack) update(t *testing.T, policy EgressPolicy) {
	t.Helper()

	policy.GatewayMAC = s.hostMAC
	g.NewWithT(t).Expect(s.egress.Update(s.ifindex, policy)).To(g.Succeed())
}

// expectCounted checks that the egress program counted a verdict, so that a
// datagram that did not arrive was dropped by the policy.
func (s *egressStack) expectCounted(t *testing.T, counter func(EgressCounters) uint64) {
	t.Helper()

	counters, err := s.egress.Counters(s.ifindex)
	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
	g.NewWithT(t).Expect(counter(counters)).NotTo(g.BeZero())
}

// listen opens a UDP socket in a namespace.
func listen(t *testing.T, netns int, addr string) net.PacketConn {
	t.Helper()

	var conn net.PacketConn

	g.NewWithT(t).Expect(inNetns(netns, func() error {
		var err error
		conn, err = net.ListenPacket("udp", addr)

		return err
	})).To(g.Succeed())

	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

// guestSends sends a datagram from the guest to a host address and reports if
// it arrived within the timeout.
func (s *egressStack) guestSends(t *testing.T, addr string, timeout time.Duration) bool {
	t.Helper()

	listener := listen(t, s.host, addr)

	g.NewWithT(t).Expect(inNetns(s.guest, func() error {
		conn, err := net.Dial("udp", addr)
		if err != nil {
			return err
		}
		defer conn.Close()

		_, err = conn.Write([]byte("hello"))

		return err
	})).To(g.Succeed())

	return received(t, listener, timeout)
}

func received(t *testing.T, conn net.PacketConn, timeout time.Duration) bool {
	t.Helper()

	g.NewWithT(t).Expect(conn.SetReadDeadline(time.Now().Add(timeout))).To(g.Succeed())

	buf := make([]byte, 16)

	_, _, err := conn.ReadFrom(buf)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return false
	}

	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())

	return true
}

const (
	// arrives is long enough for address discovery on first contact.
	arrives = 5 * time.Second
	// staysAway is how long to wait for a datagram that must not arrive.
	staysAway = 1500 * time.Millisecond
)

// TestEgressStack checks the egress modes against a real network stack, with
// the guard before the egress program on the same hook. The datagram that is
// expected to arrive is sent first, so that address discovery has finished
// before the datagram that is expected to be dropped.
func TestEgressStack(t *testing.T) {
	stack := newEgressStack(t)

	t.Run("guard runs first", func(t *testing.T) {
		gt := g.NewWithT(t)

		// A subtest runs on its own goroutine, so query from the host
		// namespace explicitly.
		var result *link.QueryResult

		gt.Expect(inNetns(stack.host, func() error {
			var err error
			result, err = link.QueryPrograms(link.QueryOptions{
				Target: stack.ifindex,
				Attach: ebpf.AttachTCXIngress,
			})

			return err
		})).To(g.Succeed())
		gt.Expect(result.Programs).To(g.HaveLen(2))

		guardInfo, err := stack.guard.objs.TapGuard.Info()
		gt.Expect(err).NotTo(g.HaveOccurred())
		egressInfo, err := stack.egress.objs.TapEgress.Info()
		gt.Expect(err).NotTo(g.HaveOccurred())

		guardID, _ := guardInfo.ID()
		egressID, _ := egressInfo.ID()
		gt.Expect(result.Programs[0].ID).To(g.Equal(guardID))
		gt.Expect(result.Programs[1].ID).To(g.Equal(egressID))
	})

	t.Run("internet", func(t *testing.T) {
		gt := g.NewWithT(t)

		stack.update(t, EgressPolicy{
			Mode:  EgressInternet,
			Allow: []EgressRule{{Prefix: netip.MustParsePrefix(stackHost4 + "/32"), Ports: []PortRange{udp(53, 53)}}},
		})

		gt.Expect(stack.guestSends(t, stackPublic4+":9999", arrives)).To(g.BeTrue(), "public IPv4")
		gt.Expect(stack.guestSends(t, "["+stackPublic6+"]:9999", arrives)).To(g.BeTrue(), "public IPv6")
		gt.Expect(stack.guestSends(t, stackHost4+":53", arrives)).To(g.BeTrue(), "resolver")
		gt.Expect(stack.guestSends(t, stackHost4+":9999", staysAway)).To(g.BeFalse(), "host IPv4")
		gt.Expect(stack.guestSends(t, "["+stackHost6+"]:9999", staysAway)).To(g.BeFalse(), "host IPv6")
		stack.expectCounted(t, func(c EgressCounters) uint64 { return c.DropDenied })
	})

	t.Run("allow list", func(t *testing.T) {
		gt := g.NewWithT(t)

		stack.update(t, EgressPolicy{
			Mode:  EgressAllowList,
			Allow: []EgressRule{{Prefix: netip.MustParsePrefix(stackPublic4 + "/32"), Ports: []PortRange{udp(9999, 9999)}}},
		})

		gt.Expect(stack.guestSends(t, stackPublic4+":9999", arrives)).To(g.BeTrue(), "allowed port")
		gt.Expect(stack.guestSends(t, stackPublic4+":9998", staysAway)).To(g.BeFalse(), "other port")
		stack.expectCounted(t, func(c EgressCounters) uint64 { return c.DropPort })
		gt.Expect(stack.guestSends(t, "["+stackPublic6+"]:9999", staysAway)).To(g.BeFalse(), "not allowed")
	})

	t.Run("inbound", func(t *testing.T) {
		gt := g.NewWithT(t)

		stack.update(t, EgressPolicy{
			Mode:    EgressAllowList,
			Inbound: []EgressRule{{Prefix: netip.MustParsePrefix("10.0.0.0/24"), Ports: []PortRange{udp(7, 7)}}},
		})

		// An echo service in the guest.
		echo := listen(t, stack.guest, stackGuest4+":7")

		go func() {
			buf := make([]byte, 16)
			for {
				n, from, err := echo.ReadFrom(buf)
				if err != nil {
					return
				}

				_, _ = echo.WriteTo(buf[:n], from)
			}
		}()

		client := listen(t, stack.host, stackHost4+":0")
		_, err := client.WriteTo([]byte("ping"), &net.UDPAddr{IP: net.ParseIP(stackGuest4), Port: 7})
		gt.Expect(err).NotTo(g.HaveOccurred())
		gt.Expect(received(t, client, arrives)).To(g.BeTrue(), "reply of the service")
		stack.expectCounted(t, func(c EgressCounters) uint64 { return c.PassReply })

		gt.Expect(stack.guestSends(t, stackHost4+":9999", staysAway)).To(g.BeFalse(), "new connection")
	})

	t.Run("none", func(t *testing.T) {
		gt := g.NewWithT(t)

		stack.update(t, EgressPolicy{Mode: EgressNone})

		gt.Expect(stack.guestSends(t, stackPublic4+":9999", staysAway)).To(g.BeFalse())

		counters, err := stack.egress.Counters(stack.ifindex)
		gt.Expect(err).NotTo(g.HaveOccurred())
		gt.Expect(counters.DropNone).NotTo(g.BeZero())
	})
}
