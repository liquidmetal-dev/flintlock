package tapguard

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	g "github.com/onsi/gomega"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// macvtapFixture is a macvtap device on one end of a veth pair. The guest
// side is the character device of the macvtap, which a VMM such as Cloud
// Hypervisor opens. Frames that the guest sends leave through the other end
// of the veth pair, the peer.
type macvtapFixture struct {
	ifindex int
	file    *os.File
	peer    int // AF_PACKET socket on the peer
}

func newMacvtap(t *testing.T) *macvtapFixture {
	t.Helper()

	gt := g.NewWithT(t)

	netns := newNetns(t)
	enterNetns(t, netns)

	gt.Expect(netlink.LinkAdd(&netlink.Veth{
		LinkAttrs: netlink.LinkAttrs{Name: "mv-lower"},
		PeerName:  "mv-peer",
	})).To(g.Succeed())

	lower, err := netlink.LinkByName("mv-lower")
	gt.Expect(err).NotTo(g.HaveOccurred())
	peer, err := netlink.LinkByName("mv-peer")
	gt.Expect(err).NotTo(g.HaveOccurred())

	err = netlink.LinkAdd(&netlink.Macvtap{Macvlan: netlink.Macvlan{
		LinkAttrs: netlink.LinkAttrs{Name: "mv-guest", ParentIndex: lower.Attrs().Index, HardwareAddr: guestMAC},
		Mode:      netlink.MACVLAN_MODE_BRIDGE,
	}})
	if err != nil {
		t.Skipf("creating a macvtap device: %v", err)
	}

	macvtap, err := netlink.LinkByName("mv-guest")
	gt.Expect(err).NotTo(g.HaveOccurred())

	// The macvtap device is also a host interface. Keep the host from sending
	// its own IPv6 traffic through it, as a host for microVMs should.
	gt.Expect(os.WriteFile("/proc/sys/net/ipv6/conf/mv-guest/disable_ipv6", []byte("1"), 0o644)).To(g.Succeed())

	for _, link := range []netlink.Link{lower, peer, macvtap} {
		gt.Expect(netlink.LinkSetUp(link)).To(g.Succeed())
	}

	// There is no udev in a test, so create the character device from the
	// numbers in sysfs.
	ifindex := macvtap.Attrs().Index
	numbers, err := readNetnsSysfs(netns, fmt.Sprintf("class/net/mv-guest/macvtap/tap%d/dev", ifindex))
	gt.Expect(err).NotTo(g.HaveOccurred())

	var major, minor uint32

	_, err = fmt.Sscanf(strings.TrimSpace(string(numbers)), "%d:%d", &major, &minor)
	gt.Expect(err).NotTo(g.HaveOccurred())

	node := filepath.Join(t.TempDir(), "tap")
	gt.Expect(unix.Mknod(node, unix.S_IFCHR|0o600, int(unix.Mkdev(major, minor)))).To(g.Succeed())

	file, err := os.OpenFile(node, os.O_RDWR, 0)
	gt.Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = file.Close() })

	// A macvtap device expects a virtio-net header in front of each frame,
	// which a VMM writes. The test writes bare frames, so turn it off.
	ifr, err := unix.NewIfreq("")
	gt.Expect(err).NotTo(g.HaveOccurred())
	ifr.SetUint16(unix.IFF_TAP | unix.IFF_NO_PI)
	gt.Expect(unix.IoctlIfreq(int(file.Fd()), unix.TUNSETIFF, ifr)).To(g.Succeed())

	sock, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, int(htons(unix.ETH_P_ALL)))
	gt.Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = unix.Close(sock) })
	gt.Expect(unix.Bind(sock, &unix.SockaddrLinklayer{
		Protocol: htons(unix.ETH_P_ALL),
		Ifindex:  peer.Attrs().Index,
	})).To(g.Succeed())
	gt.Expect(unix.SetsockoptTimeval(sock, unix.SOL_SOCKET, unix.SO_RCVTIMEO,
		&unix.Timeval{Usec: 300_000})).To(g.Succeed())

	return &macvtapFixture{ifindex: ifindex, file: file, peer: sock}
}

// readNetnsSysfs reads a file from a sysfs that shows the devices of a
// network namespace. sysfs shows the namespace it was mounted in, so the file
// is read from a new mount in a private mount namespace, on a thread that
// ends afterwards.
func readNetnsSysfs(netns int, path string) ([]byte, error) {
	var content []byte

	err := inNetns(netns, func() error {
		if err := unix.Unshare(unix.CLONE_NEWNS); err != nil {
			return fmt.Errorf("unsharing mount namespace: %w", err)
		}

		if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
			return fmt.Errorf("making mounts private: %w", err)
		}

		dir, err := os.MkdirTemp("", "sysfs")
		if err != nil {
			return err
		}
		defer os.Remove(dir)

		if err := unix.Mount("sysfs", dir, "sysfs", 0, ""); err != nil {
			return fmt.Errorf("mounting sysfs: %w", err)
		}
		defer unix.Unmount(dir, 0)

		content, err = os.ReadFile(filepath.Join(dir, path))

		return err
	})

	return content, err
}

func (f *macvtapFixture) send(t *testing.T, frame []byte) {
	t.Helper()

	_, err := f.file.Write(frame)
	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
}

// arrived reports if a frame to the destination address reached the peer.
func (f *macvtapFixture) arrived(t *testing.T, daddr string) bool {
	t.Helper()

	want := netip.MustParseAddr(daddr).As4()
	buf := make([]byte, 2048)
	deadline := time.Now().Add(time.Second)

	for time.Now().Before(deadline) {
		n, _, err := unix.Recvfrom(f.peer, buf, 0)
		if err != nil {
			continue
		}

		if n >= ethHeaderLen+20 && buf[12] == 0x08 && buf[13] == 0x00 &&
			[4]byte(buf[ethHeaderLen+16:ethHeaderLen+20]) == want {
			return true
		}
	}

	return false
}

// TestMacvtap checks the guard on a macvtap device, where the frames of the
// guest pass the egress hook of the device.
func TestMacvtap(t *testing.T) {
	guard := loadGuard(t)
	macvtap := newMacvtap(t)
	gt := g.NewWithT(t)

	gt.Expect(guard.Attach(macvtap.ifindex, InterfaceConfig{MAC: guestMAC, Device: DeviceMacvtap})).To(g.Succeed())

	binder := NewBinder(guard, nil, BinderConfig{})
	gt.Expect(binder.AddInterface(macvtap.ifindex, Policy{
		MAC:    guestMAC,
		Static: []netip.Addr{netip.MustParseAddr("10.0.0.5")},
	})).To(g.Succeed())

	otherMAC := net.HardwareAddr{0x02, 0, 0, 0, 0, 0x99}

	macvtap.send(t, ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.1", 17, udpPayload(1, 2)))
	gt.Expect(macvtap.arrived(t, "10.0.0.1")).To(g.BeTrue(), "frame from the bound address")

	macvtap.send(t, ipv4Frame(guestMAC, "10.0.0.6", "10.0.0.2", 17, udpPayload(1, 2)))
	gt.Expect(macvtap.arrived(t, "10.0.0.2")).To(g.BeFalse(), "frame from an unbound address")

	macvtap.send(t, ipv4Frame(otherMAC, "10.0.0.5", "10.0.0.3", 17, udpPayload(1, 2)))
	gt.Expect(macvtap.arrived(t, "10.0.0.3")).To(g.BeFalse(), "frame with a spoofed MAC")

	macvtap.send(t, vlanFrame(broadcastMAC, guestMAC, 10, 0x0800,
		ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.4", 17, udpPayload(1, 2))[ethHeaderLen:]))

	counters, err := guard.Counters(macvtap.ifindex)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(counters.Pass).To(g.Equal(uint64(1)))
	gt.Expect(counters.DropUnbound).To(g.Equal(uint64(1)))
	gt.Expect(counters.DropMAC).To(g.Equal(uint64(1)))
	gt.Expect(counters.DropVLAN).To(g.Equal(uint64(1)))

	gt.Expect(guard.Detach(macvtap.ifindex)).To(g.Succeed())
}

// TestEgressMacvtap checks the egress policy on a macvtap device, after the
// guard on the egress hook of the device.
func TestEgressMacvtap(t *testing.T) {
	guard := loadGuard(t)
	egress := loadEgressProgram(t)
	macvtap := newMacvtap(t)
	gt := g.NewWithT(t)

	gt.Expect(guard.Attach(macvtap.ifindex, InterfaceConfig{MAC: guestMAC, Device: DeviceMacvtap})).To(g.Succeed())
	gt.Expect(guard.Bind(macvtap.ifindex, netip.MustParseAddr("10.0.0.5"))).To(g.Succeed())
	gt.Expect(egress.Attach(macvtap.ifindex, DeviceMacvtap, EgressPolicy{
		Mode:  EgressAllowList,
		Allow: []EgressRule{{Prefix: netip.MustParsePrefix("10.0.0.1/32"), Ports: []PortRange{udp(53, 53)}}},
	})).To(g.Succeed())

	result, err := link.QueryPrograms(link.QueryOptions{Target: macvtap.ifindex, Attach: ebpf.AttachTCXEgress})
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(result.Programs).To(g.HaveLen(2))

	guardInfo, err := guard.objs.TapGuard.Info()
	gt.Expect(err).NotTo(g.HaveOccurred())
	guardID, _ := guardInfo.ID()
	gt.Expect(result.Programs[0].ID).To(g.Equal(guardID), "the guard runs first")

	macvtap.send(t, ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.1", 17, udpPayload(40000, 53)))
	gt.Expect(macvtap.arrived(t, "10.0.0.1")).To(g.BeTrue(), "allowed destination")

	macvtap.send(t, ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.2", 17, udpPayload(40000, 53)))
	gt.Expect(macvtap.arrived(t, "10.0.0.2")).To(g.BeFalse(), "destination that is not allowed")

	counters, err := egress.Counters(macvtap.ifindex)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(counters.Pass).To(g.Equal(uint64(1)))
	gt.Expect(counters.DropDenied).To(g.Equal(uint64(1)))

	gt.Expect(egress.Detach(macvtap.ifindex)).To(g.Succeed())
}
