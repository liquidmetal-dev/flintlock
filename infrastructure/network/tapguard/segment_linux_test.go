package tapguard

import (
	"net"
	"net/netip"
	"syscall"
	"testing"
	"time"

	g "github.com/onsi/gomega"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// TestSegments checks two tenants with the same addresses on one host, each
// in its own VRF. Each guest is behind a veth pair whose host end is in the
// VRF of its tenant, with the guard on it. Both guests send from the same
// address to the same gateway address, and each datagram arrives in the VRF
// of its tenant.
//
// On a kernel without VRF support, the host ends are separate interfaces
// with the same address and each listener is bound to its interface. The
// guard sees the same traffic either way.
func TestSegments(t *testing.T) {
	guard := loadGuard(t)
	gt := g.NewWithT(t)

	hostNetns := newNetns(t)
	enterNetns(t, hostNetns)

	binder := NewBinder(guard, nil, BinderConfig{})

	type tenant struct {
		name    string
		vrf     string
		table   uint32
		netns   int
		ifindex int
		device  string // the device that the listener binds to
	}

	tenants := []*tenant{
		{name: "a", vrf: "vrf-a", table: 10},
		{name: "b", vrf: "vrf-b", table: 20},
	}

	for _, tenant := range tenants {
		hostName, guestName := "sg-host-"+tenant.name, "sg-guest-"+tenant.name
		attrs := netlink.LinkAttrs{Name: hostName}
		tenant.device = hostName

		err := netlink.LinkAdd(&netlink.Vrf{LinkAttrs: netlink.LinkAttrs{Name: tenant.vrf}, Table: tenant.table})
		if err == nil {
			vrf, err := netlink.LinkByName(tenant.vrf)
			gt.Expect(err).NotTo(g.HaveOccurred())
			gt.Expect(netlink.LinkSetUp(vrf)).To(g.Succeed())

			attrs.MasterIndex = vrf.Attrs().Index
			tenant.device = tenant.vrf
		} else {
			t.Logf("no VRF support (%v): using separate interfaces", err)
		}

		gt.Expect(netlink.LinkAdd(&netlink.Veth{LinkAttrs: attrs, PeerName: guestName})).To(g.Succeed())

		host, err := netlink.LinkByName(hostName)
		gt.Expect(err).NotTo(g.HaveOccurred())
		peer, err := netlink.LinkByName(guestName)
		gt.Expect(err).NotTo(g.HaveOccurred())

		tenant.netns = newNetns(t)
		gt.Expect(netlink.LinkSetNsFd(peer, tenant.netns)).To(g.Succeed())
		gt.Expect(addAddress(host, "10.0.0.1/24")).To(g.Succeed())
		gt.Expect(netlink.LinkSetUp(host)).To(g.Succeed())

		var mac net.HardwareAddr

		gt.Expect(inNetns(tenant.netns, func() error {
			link, err := netlink.LinkByName(guestName)
			if err != nil {
				return err
			}

			if err := addAddress(link, "10.0.0.5/24"); err != nil {
				return err
			}

			mac = link.Attrs().HardwareAddr

			return netlink.LinkSetUp(link)
		})).To(g.Succeed())

		tenant.ifindex = host.Attrs().Index
		gt.Expect(guard.Attach(tenant.ifindex, InterfaceConfig{MAC: mac})).To(g.Succeed())
		gt.Expect(binder.AddInterface(tenant.ifindex, Policy{
			MAC:     mac,
			Static:  []netip.Addr{netip.MustParseAddr("10.0.0.5")},
			Segment: tenant.vrf,
		})).To(g.Succeed())
	}

	for _, tenant := range tenants {
		t.Run(tenant.name, func(t *testing.T) {
			gt := g.NewWithT(t)

			var listener net.PacketConn

			// A socket in a VRF is bound to the VRF device.
			gt.Expect(inNetns(hostNetns, func() error {
				config := net.ListenConfig{Control: func(_, _ string, conn syscall.RawConn) error {
					var sockErr error

					err := conn.Control(func(fd uintptr) {
						sockErr = unix.BindToDevice(int(fd), tenant.device)
					})
					if err != nil {
						return err
					}

					return sockErr
				}}

				var err error
				listener, err = config.ListenPacket(t.Context(), "udp", "10.0.0.1:9999")

				return err
			})).To(g.Succeed())

			defer listener.Close()

			gt.Expect(inNetns(tenant.netns, func() error {
				conn, err := net.Dial("udp", "10.0.0.1:9999")
				if err != nil {
					return err
				}
				defer conn.Close()

				_, err = conn.Write([]byte(tenant.name))

				return err
			})).To(g.Succeed())

			gt.Expect(listener.SetReadDeadline(time.Now().Add(arrives))).To(g.Succeed())

			buf := make([]byte, 16)
			n, _, err := listener.ReadFrom(buf)
			gt.Expect(err).NotTo(g.HaveOccurred(), "the datagram of the tenant did not arrive")
			gt.Expect(string(buf[:n])).To(g.Equal(tenant.name), "the datagram arrived in the wrong VRF")

			counters, err := guard.Counters(tenant.ifindex)
			gt.Expect(err).NotTo(g.HaveOccurred())
			gt.Expect(counters.DropUnbound).To(g.BeZero())
		})
	}
}
