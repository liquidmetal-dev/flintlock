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
)

func TestProgram_routedPrefixes(t *testing.T) {
	guard := loadGuard(t)
	gt := g.NewWithT(t)

	const lo = 1

	gt.Expect(guard.configure(lo, InterfaceConfig{MAC: guestMAC})).To(g.Succeed())
	gt.Expect(guard.Bind(lo, netip.MustParseAddr("10.0.0.5"))).To(g.Succeed())
	gt.Expect(guard.Bind(lo, netip.MustParseAddr("fe80::1"))).To(g.Succeed())
	gt.Expect(guard.BindPrefix(lo, netip.MustParsePrefix("10.244.1.0/24"))).To(g.Succeed())
	gt.Expect(guard.BindPrefix(lo, netip.MustParsePrefix("fd00:10:244:1::/64"))).To(g.Succeed())

	tests := []struct {
		name    string
		frame   []byte
		verdict uint32
	}{
		{"routed IPv4 source", ipv4Frame(guestMAC, "10.244.1.7", "10.0.0.1", 17, udpPayload(1, 2)), verdictNext},
		{"IPv4 source outside", ipv4Frame(guestMAC, "10.244.2.7", "10.0.0.1", 17, udpPayload(1, 2)), verdictDrop},
		{"routed IPv6 source", ipv6Frame(guestMAC, "fd00:10:244:1::7", "2001:db8::1", 17, udpPayload(1, 2)), verdictNext},
		{"IPv6 source outside", ipv6Frame(guestMAC, "fd00:10:244:2::7", "2001:db8::1", 17, udpPayload(1, 2)), verdictDrop},
		{"ARP from a routed address", arpFrame(guestMAC, 1, guestMAC, "10.244.1.7", "10.0.0.1"), verdictNext},
		{"NA for a routed target", ipv6Frame(guestMAC, "fe80::1", "ff02::1", 58, neighbourAdvert("fd00:10:244:1::7", guestMAC)), verdictNext},
		{"NA for a target outside", ipv6Frame(guestMAC, "fe80::1", "ff02::1", 58, neighbourAdvert("fd00:10:244:2::7", guestMAC)), verdictDrop},
		{"routed source, spoofed MAC", ipv4Frame(net.HardwareAddr{0x02, 0, 0, 0, 0, 0x99}, "10.244.1.7", "10.0.0.1", 17, udpPayload(1, 2)), verdictDrop},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			verdict, err := guard.objs.TapGuard.Run(&ebpf.RunOptions{Data: tc.frame})
			g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
			g.NewWithT(t).Expect(verdict).To(g.Equal(tc.verdict))
		})
	}

	// Removing the state of the interface removes its routed prefixes.
	gt.Expect(guard.deleteState(lo)).To(g.Succeed())

	var (
		key   tapguardGuardRoutedKey
		value uint8
	)

	entries := guard.objs.Routed.Iterate()
	gt.Expect(entries.Next(&key, &value)).To(g.BeFalse(), "a routed prefix was left in the trie")
	gt.Expect(entries.Err()).NotTo(g.HaveOccurred())
}

// TestRouted checks a guest that routes a prefix, as a Kubernetes node routes
// its pod network, against a real network stack. The host routes the pod
// prefixes to the guest. The guest sends from a pod address in a routed
// prefix, which arrives, and from one in a prefix that the policy does not
// give it, which the guard drops.
func TestRouted(t *testing.T) {
	guard := loadGuard(t)
	gt := g.NewWithT(t)

	hostNetns := newNetns(t)
	guestNetns := newNetns(t)

	enterNetns(t, hostNetns)

	gt.Expect(netlink.LinkAdd(&netlink.Veth{
		LinkAttrs: netlink.LinkAttrs{Name: "rt-host"},
		PeerName:  "rt-guest",
	})).To(g.Succeed())

	host, err := netlink.LinkByName("rt-host")
	gt.Expect(err).NotTo(g.HaveOccurred())
	peer, err := netlink.LinkByName("rt-guest")
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(netlink.LinkSetNsFd(peer, guestNetns)).To(g.Succeed())

	gt.Expect(addAddress(host, "10.0.0.1/24")).To(g.Succeed())
	gt.Expect(addAddress(host, "2001:db8::1/64")).To(g.Succeed())
	gt.Expect(netlink.LinkSetUp(host)).To(g.Succeed())

	// The host routes both pod prefixes to the guest, so that only the guard
	// decides which source passes.
	for prefix, via := range map[string]string{
		"10.244.1.0/24":      "10.0.0.5",
		"10.244.2.0/24":      "10.0.0.5",
		"fd00:10:244:1::/64": "2001:db8::5",
		"fd00:10:244:2::/64": "2001:db8::5",
	} {
		dst := netip.MustParsePrefix(prefix)
		gt.Expect(netlink.RouteAdd(&netlink.Route{
			LinkIndex: host.Attrs().Index,
			Dst:       &net.IPNet{IP: dst.Addr().AsSlice(), Mask: net.CIDRMask(dst.Bits(), dst.Addr().BitLen())},
			Gw:        net.ParseIP(via),
		})).To(g.Succeed())
	}

	var (
		mac       net.HardwareAddr
		linkLocal netip.Addr
	)

	gt.Expect(inNetns(guestNetns, func() error {
		link, err := netlink.LinkByName("rt-guest")
		if err != nil {
			return err
		}

		for _, cidr := range []string{"10.0.0.5/24", "2001:db8::5/64"} {
			if err := addAddress(link, cidr); err != nil {
				return err
			}
		}

		mac = link.Attrs().HardwareAddr

		// Use the link-local address at once, without duplicate address
		// detection.
		if err := os.WriteFile("/proc/sys/net/ipv6/conf/rt-guest/accept_dad", []byte("0"), 0o644); err != nil {
			return err
		}

		if err := netlink.LinkSetUp(link); err != nil {
			return err
		}

		// The guest sends neighbour solicitations for traffic from a routed
		// address from its link-local address, so it needs that bound too.
		// The kernel adds the address shortly after the link comes up.
		for deadline := time.Now().Add(5 * time.Second); !linkLocal.IsValid() && time.Now().Before(deadline); {
			addrs, err := netlink.AddrList(link, netlink.FAMILY_V6)
			if err != nil {
				return err
			}

			for _, addr := range addrs {
				if ip, ok := netip.AddrFromSlice(addr.IP); ok && ip.IsLinkLocalUnicast() {
					linkLocal = ip
				}
			}

			if !linkLocal.IsValid() {
				time.Sleep(20 * time.Millisecond)
			}
		}

		if !linkLocal.IsValid() {
			return errors.New("the guest has no link-local address")
		}

		// Pod addresses, on loopback as a stand-in for the pods.
		loopback, err := netlink.LinkByName("lo")
		if err != nil {
			return err
		}

		for _, cidr := range []string{"10.244.1.7/32", "10.244.2.7/32", "fd00:10:244:1::7/128", "fd00:10:244:2::7/128"} {
			if err := addAddress(loopback, cidr); err != nil {
				return err
			}
		}

		return netlink.LinkSetUp(loopback)
	})).To(g.Succeed())

	ifindex := host.Attrs().Index
	gt.Expect(guard.Attach(ifindex, InterfaceConfig{MAC: mac})).To(g.Succeed())

	binder := NewBinder(guard, nil, BinderConfig{})
	gt.Expect(binder.AddInterface(ifindex, Policy{
		MAC:    mac,
		Static: []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("2001:db8::5"), linkLocal},
		Routed: []netip.Prefix{netip.MustParsePrefix("10.244.1.0/24"), netip.MustParsePrefix("fd00:10:244:1::/64")},
	})).To(g.Succeed())

	for _, tc := range []struct {
		name   string
		listen string
		source string
		passes bool
	}{
		{"routed IPv4", "10.0.0.1:9999", "10.244.1.7", true},
		{"IPv4 outside", "10.0.0.1:9998", "10.244.2.7", false},
		{"routed IPv6", "[2001:db8::1]:9999", "fd00:10:244:1::7", true},
		{"IPv6 outside", "[2001:db8::1]:9998", "fd00:10:244:2::7", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gt := g.NewWithT(t)

			listener := listen(t, hostNetns, tc.listen)

			before, err := guard.Counters(ifindex)
			gt.Expect(err).NotTo(g.HaveOccurred())

			gt.Expect(inNetns(guestNetns, func() error {
				dialer := net.Dialer{LocalAddr: &net.UDPAddr{IP: net.ParseIP(tc.source)}}

				conn, err := dialer.Dial("udp", tc.listen)
				if err != nil {
					return err
				}
				defer conn.Close()

				_, err = conn.Write([]byte("hello"))

				return err
			})).To(g.Succeed())

			if !tc.passes {
				gt.Expect(received(t, listener, staysAway)).To(g.BeFalse())

				after, err := guard.Counters(ifindex)
				gt.Expect(err).NotTo(g.HaveOccurred())
				gt.Expect(after.DropUnbound).To(g.BeNumerically(">", before.DropUnbound))

				return
			}

			gt.Expect(listener.SetReadDeadline(time.Now().Add(arrives))).To(g.Succeed())

			buf := make([]byte, 16)
			_, from, err := listener.ReadFrom(buf)
			gt.Expect(err).NotTo(g.HaveOccurred(), "the datagram from the routed address did not arrive")
			gt.Expect(netip.MustParseAddrPort(from.String()).Addr()).To(g.Equal(netip.MustParseAddr(tc.source)))
		})
	}
}
