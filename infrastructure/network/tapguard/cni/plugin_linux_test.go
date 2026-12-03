package cni

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/containernetworking/cni/pkg/skel"
	"github.com/containernetworking/cni/pkg/types"
	g "github.com/onsi/gomega"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"

	"github.com/liquidmetal-dev/flintlock/infrastructure/network/tapguard"
	"github.com/liquidmetal-dev/flintlock/infrastructure/network/tapguard/agent"
)

const childEnv = "TAPGUARD_CNI_TEST_CHILD"

// inOwnNetns runs the test in a child process in a new network namespace,
// which stands for the host. The agent serves requests on goroutines, which
// run on any thread of the process, so the whole process must be in the
// namespace. It reports true in the child, where the test body runs.
func inOwnNetns(t *testing.T) bool {
	t.Helper()

	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}

	if os.Getenv(childEnv) == "1" {
		return true
	}

	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), childEnv+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}

	output, err := cmd.CombinedOutput()
	if errors.Is(err, syscall.EPERM) {
		t.Skipf("creating a network namespace: %v", err)
	}

	t.Logf("child output:\n%s", output)

	if strings.Contains(string(output), "--- SKIP") {
		t.Skip("the child skipped")
	}

	if err != nil {
		t.Fatalf("the child failed: %v", err)
	}

	return false
}

// newSandbox creates a network namespace and returns its path.
func newSandbox(t *testing.T) string {
	t.Helper()

	var (
		fd  int
		err error
	)

	done := make(chan struct{})

	go func() {
		defer close(done)

		runtime.LockOSThread()

		if err = unix.Unshare(unix.CLONE_NEWNET); err == nil {
			fd, err = unix.Open("/proc/thread-self/ns/net", unix.O_RDONLY|unix.O_CLOEXEC, 0)
		}
	}()
	<-done

	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = unix.Close(fd) })

	return fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), fd)
}

type env struct {
	t        *testing.T
	stateDir string
	pinRoot  string
	socket   string
	sandbox  string
	hostLink netlink.Link
	guestMAC net.HardwareAddr
}

// newEnv mounts a bpffs and creates a veth pair: the host end in the
// process namespace, with 10.0.0.1/24, and eth0 in a sandbox.
func newEnv(t *testing.T) *env {
	t.Helper()

	gt := g.NewWithT(t)

	pinRoot := t.TempDir()
	if err := unix.Mount("bpf", pinRoot, "bpf", 0, ""); err != nil {
		t.Skipf("mounting a bpffs: %v", err)
	}

	t.Cleanup(func() { _ = unix.Unmount(pinRoot, unix.MNT_DETACH) })

	e := &env{
		t:        t,
		stateDir: t.TempDir(),
		pinRoot:  pinRoot,
		socket:   filepath.Join(t.TempDir(), "agent.sock"),
		sandbox:  newSandbox(t),
	}

	loopback, err := netlink.LinkByName("lo")
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(netlink.LinkSetUp(loopback)).To(g.Succeed())

	gt.Expect(netlink.LinkAdd(&netlink.Veth{
		LinkAttrs: netlink.LinkAttrs{Name: "cn-host"},
		PeerName:  "eth0",
	})).To(g.Succeed())

	e.hostLink, err = netlink.LinkByName("cn-host")
	gt.Expect(err).NotTo(g.HaveOccurred())

	peer, err := netlink.LinkByName("eth0")
	gt.Expect(err).NotTo(g.HaveOccurred())

	sandboxFile, err := os.Open(e.sandbox)
	gt.Expect(err).NotTo(g.HaveOccurred())
	defer sandboxFile.Close()

	gt.Expect(netlink.LinkSetNsFd(peer, int(sandboxFile.Fd()))).To(g.Succeed())
	gt.Expect(addAddress(e.hostLink, "10.0.0.1/24")).To(g.Succeed())
	gt.Expect(netlink.LinkSetUp(e.hostLink)).To(g.Succeed())

	gt.Expect(inNetns(e.sandbox, func() error {
		eth0, err := netlink.LinkByName("eth0")
		if err != nil {
			return err
		}

		e.guestMAC = eth0.Attrs().HardwareAddr

		return netlink.LinkSetUp(eth0)
	})).To(g.Succeed())

	return e
}

func addAddress(link netlink.Link, cidr string) error {
	addr, err := netlink.ParseAddr(cidr)
	if err != nil {
		return err
	}

	addr.Flags = unix.IFA_F_NODAD

	return netlink.AddrAdd(link, addr)
}

// startAgent starts an agent on the environment and returns a function that
// stops it, as a crash would: the pins stay.
func (e *env) startAgent() func() {
	e.t.Helper()

	server, err := agent.New(agent.Config{
		StateDir:     e.stateDir,
		PinRoot:      e.pinRoot,
		Prober:       tapguard.NewRawProber(),
		RefreshEvery: 100 * time.Millisecond,
	})
	if errors.Is(err, ebpf.ErrNotSupported) {
		e.t.Skipf("kernel does not support the program: %v", err)
	}

	g.NewWithT(e.t).Expect(err).NotTo(g.HaveOccurred())

	_ = os.Remove(e.socket)
	listener, err := net.Listen("unix", e.socket)
	g.NewWithT(e.t).Expect(err).NotTo(g.HaveOccurred())

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)

	go func() { served <- server.Serve(ctx, listener) }()

	stopped := false
	stop := func() {
		if stopped {
			return
		}

		stopped = true

		cancel()
		<-served
		_ = server.Close()
	}

	e.t.Cleanup(stop)

	return stop
}

// args returns CNI arguments for eth0 of the sandbox, with a previous result
// that has the given IPAM addresses.
func (e *env) args(containerID string, ips []string, extra map[string]any) *skel.CmdArgs {
	e.t.Helper()

	prevIPs := make([]map[string]any, 0, len(ips))
	for _, ip := range ips {
		prevIPs = append(prevIPs, map[string]any{"address": ip, "interface": 1})
	}

	conf := map[string]any{
		"cniVersion": "1.0.0",
		"name":       "tenant-net",
		"type":       "tapguard",
		"socket":     e.socket,
		"stateDir":   e.stateDir,
		"pinRoot":    e.pinRoot,
		"segment":    "vrf-a",
		"prevResult": map[string]any{
			"cniVersion": "1.0.0",
			"interfaces": []map[string]any{
				{"name": "cn-host"},
				{"name": "eth0", "mac": e.guestMAC.String(), "sandbox": e.sandbox},
			},
			"ips": prevIPs,
		},
	}

	for key, value := range extra {
		conf[key] = value
	}

	data, err := json.Marshal(conf)
	g.NewWithT(e.t).Expect(err).NotTo(g.HaveOccurred())

	return &skel.CmdArgs{ContainerID: containerID, Netns: e.sandbox, IfName: "eth0", StdinData: data}
}

func (e *env) programs() int {
	e.t.Helper()

	result, err := link.QueryPrograms(link.QueryOptions{Target: e.hostLink.Attrs().Index, Attach: ebpf.AttachTCXIngress})
	g.NewWithT(e.t).Expect(err).NotTo(g.HaveOccurred())

	return len(result.Programs)
}

// sends reports if a datagram from source in the sandbox reaches the host.
func (e *env) sends(source string) bool {
	e.t.Helper()

	gt := g.NewWithT(e.t)

	listener, err := net.ListenPacket("udp", "10.0.0.1:0")
	gt.Expect(err).NotTo(g.HaveOccurred())
	defer listener.Close()

	gt.Expect(inNetns(e.sandbox, func() error {
		dialer := net.Dialer{LocalAddr: &net.UDPAddr{IP: net.ParseIP(source)}}

		conn, err := dialer.Dial("udp", listener.LocalAddr().String())
		if err != nil {
			return err
		}
		defer conn.Close()

		_, err = conn.Write([]byte("hello"))

		return err
	})).To(g.Succeed())

	gt.Expect(listener.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))).To(g.Succeed())

	_, _, err = listener.ReadFrom(make([]byte, 16))

	return err == nil
}

// TestPlugin checks the plugin and the agent end to end: ADD guards the host
// end of the veth with the IPAM address, the guard keeps filtering while the
// agent is down, a new agent adopts it from its record, and DEL removes it,
// also twice and also without an agent.
func TestPlugin(t *testing.T) {
	if !inOwnNetns(t) {
		return
	}

	gt := g.NewWithT(t)
	e := newEnv(t)

	gt.Expect(inNetns(e.sandbox, func() error {
		eth0, err := netlink.LinkByName("eth0")
		if err != nil {
			return err
		}

		// 10.0.0.5 is the IPAM address. 10.0.0.9 is a spoofed one.
		for _, cidr := range []string{"10.0.0.5/24", "10.0.0.9/24"} {
			if err := addAddress(eth0, cidr); err != nil {
				return err
			}
		}

		return nil
	})).To(g.Succeed())

	stop := e.startAgent()
	args := e.args("container-1", []string{"10.0.0.5/24"}, nil)

	_, err := Add(args)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(e.programs()).To(g.Equal(1))
	gt.Expect(Check(args)).To(g.Succeed())

	gt.Expect(e.sends("10.0.0.5")).To(g.BeTrue(), "the IPAM address")
	gt.Expect(e.sends("10.0.0.9")).To(g.BeFalse(), "a spoofed address")

	// The agent stops. The guard keeps filtering.
	stop()
	gt.Expect(e.programs()).To(g.Equal(1))
	gt.Expect(e.sends("10.0.0.9")).To(g.BeFalse(), "a spoofed address with the agent down")
	gt.Expect(e.sends("10.0.0.5")).To(g.BeTrue(), "the IPAM address with the agent down")

	// ADD fails without an agent rather than leaving the guest unguarded.
	_, err = Add(e.args("container-2", []string{"10.0.0.6/24"}, nil))
	gt.Expect(err).To(g.MatchError(agent.ErrUnreachable))

	// A new agent adopts the attachment from its record.
	stop = e.startAgent()
	gt.Expect(e.programs()).To(g.Equal(1), "the guest was attached twice")
	gt.Expect(Check(args)).To(g.Succeed())
	gt.Expect(e.sends("10.0.0.9")).To(g.BeFalse())

	// DEL removes the guard, and a second DEL succeeds.
	gt.Expect(Del(args)).To(g.Succeed())
	gt.Expect(e.programs()).To(g.BeZero())
	gt.Expect(Del(args)).To(g.Succeed())
	gt.Expect(Check(args)).NotTo(g.Succeed())

	entries, err := os.ReadDir(filepath.Join(e.pinRoot, "vrf-a", "guests"))
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(entries).To(g.BeEmpty(), "pins were left")

	// DEL without an agent removes the pinned state directly.
	_, err = Add(args)
	gt.Expect(err).NotTo(g.HaveOccurred())
	stop()
	gt.Expect(Del(args)).To(g.Succeed())
	// Removing the pin of a link that no process holds frees the link from
	// a kernel work queue, so the detach follows shortly after.
	gt.Eventually(e.programs).Should(g.BeZero())

	// The next agent does not adopt it.
	e.startAgent()
	gt.Expect(e.programs()).To(g.BeZero())
}

// TestPlugin_rejectsUnknownPolicyFields checks that a mistake in a policy is
// an error, not a weaker policy.
func TestPlugin_rejectsUnknownPolicyFields(t *testing.T) {
	if !inOwnNetns(t) {
		return
	}

	e := newEnv(t)
	e.startAgent()

	_, err := Add(e.args("container-1", nil, map[string]any{
		"egress": map[string]any{"mode": "egress-allow-list", "alow": []any{}},
	}))
	g.NewWithT(t).Expect(err).To(g.MatchError(errConfig))

	_, err = Add(e.args("container-1", nil, map[string]any{
		"egress": map[string]any{"mode": "allow-everything"},
	}))
	g.NewWithT(t).Expect(err).To(g.HaveOccurred())
	g.NewWithT(t).Expect(e.programs()).To(g.BeZero())
}

// TestPlugin_tapRedirect checks the tc-redirect-tap layout that virtual
// machine runtimes use: a tap in the sandbox, redirected to and from eth0.
// The test holds the tap as the VMM would. The guest has no IPAM address, so
// the guard learns it: the guard drops the first frame and reports its
// source, the probe of the agent reaches the tap, and the reply binds the
// address.
func TestPlugin_tapRedirect(t *testing.T) {
	if !inOwnNetns(t) {
		return
	}

	gt := g.NewWithT(t)
	e := newEnv(t)

	var tap *os.File

	gt.Expect(inNetns(e.sandbox, func() error {
		var err error

		tap, err = createTap("tap0")
		if err != nil {
			return err
		}

		return redirect("eth0", "tap0")
	})).To(g.Succeed())

	t.Cleanup(func() { _ = tap.Close() })

	e.startAgent()

	args := e.args("vm-1", nil, map[string]any{
		"policy": map[string]any{"prefixes": []string{"10.0.0.0/24"}},
	})

	_, err := Add(args)
	gt.Expect(err).NotTo(g.HaveOccurred())

	counters := func() [8]uint64 {
		return readCounters(t, filepath.Join(e.pinRoot, "vrf-a", "guests", agentID(args), "guard", "counters"),
			e.hostLink.Attrs().Index)
	}

	hostMAC := e.hostLink.Attrs().HardwareAddr

	// The guest sends from an address that is not bound yet.
	_, err = tap.Write(ipv4Frame(hostMAC, e.guestMAC, "10.0.0.5", "10.0.0.1"))
	gt.Expect(err).NotTo(g.HaveOccurred())

	// The probe of the agent arrives on the tap.
	probe := readFrame(t, tap, func(frame []byte) bool {
		return len(frame) >= 42 && binary.BigEndian.Uint16(frame[12:14]) == 0x0806 &&
			netip.AddrFrom4([4]byte(frame[38:42])) == netip.MustParseAddr("10.0.0.5")
	})
	gt.Expect(probe[28:32]).To(g.Equal([]byte{0, 0, 0, 0}), "an ARP probe has no sender address")

	// The guest replies, which binds the address.
	_, err = tap.Write(arpReply(e.guestMAC, "10.0.0.5", probe[6:12]))
	gt.Expect(err).NotTo(g.HaveOccurred())

	gt.Eventually(func() error {
		before := counters()[0]

		if _, err := tap.Write(ipv4Frame(hostMAC, e.guestMAC, "10.0.0.5", "10.0.0.1")); err != nil {
			return err
		}

		if counters()[0] == before {
			return errors.New("the frame did not pass")
		}

		return nil
	}, 5*time.Second, 200*time.Millisecond).Should(g.Succeed())

	gt.Expect(counters()[3]).NotTo(g.BeZero(), "the first frame was not dropped as unbound")
}

// agentID returns the guest id that the agent uses for the attachment of
// args.
func agentID(args *skel.CmdArgs) string {
	conf, _ := parse(args.StdinData)

	return conf.attachment(args).ID()
}

// readCounters sums a pinned per-CPU counters map of the guard.
func readCounters(t *testing.T, path string, ifindex int) [8]uint64 {
	t.Helper()

	m, err := ebpf.LoadPinnedMap(path, nil)
	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
	defer m.Close()

	var (
		perCPU [][8]uint64
		total  [8]uint64
	)

	g.NewWithT(t).Expect(m.Lookup(uint32(ifindex), &perCPU)).To(g.Succeed())

	for _, cpu := range perCPU {
		for i, value := range cpu {
			total[i] += value
		}
	}

	return total
}

func createTap(name string) (*os.File, error) {
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}

	ifr, err := unix.NewIfreq(name)
	if err != nil {
		return nil, err
	}

	ifr.SetUint16(unix.IFF_TAP | unix.IFF_NO_PI)

	if err := unix.IoctlIfreq(fd, unix.TUNSETIFF, ifr); err != nil {
		return nil, err
	}

	if err := unix.SetNonblock(fd, true); err != nil {
		return nil, err
	}

	tap, err := netlink.LinkByName(name)
	if err != nil {
		return nil, err
	}

	if err := netlink.LinkSetUp(tap); err != nil {
		return nil, err
	}

	return os.NewFile(uintptr(fd), name), nil
}

// redirect redirects all traffic between two interfaces in both directions
// with tc, as the tc-redirect-tap plugin does.
func redirect(a, b string) error {
	linkA, err := netlink.LinkByName(a)
	if err != nil {
		return err
	}

	linkB, err := netlink.LinkByName(b)
	if err != nil {
		return err
	}

	for _, pair := range [][2]netlink.Link{{linkA, linkB}, {linkB, linkA}} {
		from, to := pair[0].Attrs().Index, pair[1].Attrs().Index

		if err := netlink.QdiscAdd(&netlink.Ingress{QdiscAttrs: netlink.QdiscAttrs{
			LinkIndex: from, Parent: netlink.HANDLE_INGRESS, Handle: netlink.MakeHandle(0xffff, 0),
		}}); err != nil {
			return fmt.Errorf("adding ingress qdisc: %w", err)
		}

		if err := netlink.FilterAdd(&netlink.U32{
			FilterAttrs: netlink.FilterAttrs{
				LinkIndex: from, Parent: netlink.MakeHandle(0xffff, 0), Priority: 1, Protocol: unix.ETH_P_ALL,
			},
			Actions: []netlink.Action{&netlink.MirredAction{
				ActionAttrs:  netlink.ActionAttrs{Action: netlink.TC_ACT_STOLEN},
				MirredAction: netlink.TCA_EGRESS_REDIR,
				Ifindex:      to,
			}},
		}); err != nil {
			return fmt.Errorf("adding redirect filter: %w", err)
		}
	}

	return nil
}

func readFrame(t *testing.T, file *os.File, match func([]byte) bool) []byte {
	t.Helper()

	g.NewWithT(t).Expect(file.SetReadDeadline(time.Now().Add(5 * time.Second))).To(g.Succeed())

	buf := make([]byte, 2048)

	for {
		n, err := file.Read(buf)
		g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred(), "no matching frame on the tap")

		if match(buf[:n]) {
			return append([]byte(nil), buf[:n]...)
		}
	}
}

func ipv4Frame(dst, src net.HardwareAddr, saddr, daddr string) []byte {
	frame := make([]byte, 14+20+8)
	copy(frame[0:6], dst)
	copy(frame[6:12], src)
	binary.BigEndian.PutUint16(frame[12:14], 0x0800)

	ip := frame[14:34]
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:4], 28)
	ip[8] = 64
	ip[9] = 17
	source := netip.MustParseAddr(saddr).As4()
	copy(ip[12:16], source[:])
	destination := netip.MustParseAddr(daddr).As4()
	copy(ip[16:20], destination[:])

	binary.BigEndian.PutUint16(frame[34:36], 40000)
	binary.BigEndian.PutUint16(frame[36:38], 9)
	binary.BigEndian.PutUint16(frame[38:40], 8)

	return frame
}

func arpReply(mac net.HardwareAddr, addr string, to net.HardwareAddr) []byte {
	frame := make([]byte, 14+28)
	copy(frame[0:6], to)
	copy(frame[6:12], mac)
	binary.BigEndian.PutUint16(frame[12:14], 0x0806)

	arp := frame[14:]
	binary.BigEndian.PutUint16(arp[0:2], 1)
	binary.BigEndian.PutUint16(arp[2:4], 0x0800)
	arp[4] = 6
	arp[5] = 4
	binary.BigEndian.PutUint16(arp[6:8], 2)
	copy(arp[8:14], mac)
	sender := netip.MustParseAddr(addr).As4()
	copy(arp[14:18], sender[:])
	copy(arp[18:24], to)

	return frame
}

// TestPlugin_gcAndStatus checks the CNI 1.1 verbs. STATUS reports the
// plugin as available while the agent runs, and as not available, with the
// CNI error for that, when it does not. GC removes an attachment that the
// runtime no longer lists, keeps one that it lists, and removes pins without
// a record.
func TestPlugin_gcAndStatus(t *testing.T) {
	if !inOwnNetns(t) {
		return
	}

	gt := g.NewWithT(t)
	e := newEnv(t)
	stop := e.startAgent()

	version11 := map[string]any{"cniVersion": "1.1.0"}
	gt.Expect(Status(e.args("", nil, version11))).To(g.Succeed())

	args := e.args("container-1", []string{"10.0.0.5/24"}, version11)
	_, err := Add(args)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(e.programs()).To(g.Equal(1))

	gc := func(valid ...string) error {
		attachments := make([]map[string]string, 0, len(valid))
		for _, containerID := range valid {
			attachments = append(attachments, map[string]string{"containerID": containerID, "ifname": "eth0"})
		}

		return GC(e.args("", nil, map[string]any{
			"cniVersion":                 "1.1.0",
			"cni.dev/valid-attachments": attachments,
		}))
	}

	// A listed attachment stays, and pins without a record go.
	orphan := filepath.Join(e.pinRoot, "vrf-a", "guests", "0123456789abcdef0123456789abcdef")
	gt.Expect(os.MkdirAll(orphan, 0o700)).To(g.Succeed())

	gt.Expect(gc("container-1")).To(g.Succeed())
	gt.Expect(e.programs()).To(g.Equal(1))
	gt.Expect(Check(args)).To(g.Succeed())
	_, err = os.Stat(orphan)
	gt.Expect(err).To(g.MatchError(os.ErrNotExist), "pins without a record were kept")

	// An attachment that is no longer listed goes.
	gt.Expect(gc()).To(g.Succeed())
	gt.Expect(e.programs()).To(g.BeZero())
	gt.Expect(Check(args)).NotTo(g.Succeed())

	// Without the agent the plugin is not available.
	stop()

	var cniErr *types.Error

	err = Status(e.args("", nil, version11))
	gt.Expect(errors.As(err, &cniErr)).To(g.BeTrue())
	gt.Expect(cniErr.Code).To(g.Equal(types.ErrPluginNotAvailable))
}

// TestAgent_update checks that the policy of a live attachment changes
// through the agent: the egress policy, routed prefixes and shared
// addresses take effect on traffic at once, a bad update changes nothing,
// and the agent applies the updated policy again after a restart.
func TestAgent_update(t *testing.T) {
	if !inOwnNetns(t) {
		return
	}

	gt := g.NewWithT(t)
	e := newEnv(t)

	// The guest has its node address, a VIP and a pod address. The host
	// routes the pod prefix to the guest.
	gt.Expect(inNetns(e.sandbox, func() error {
		eth0, err := netlink.LinkByName("eth0")
		if err != nil {
			return err
		}

		for _, cidr := range []string{"10.0.0.5/24", "10.0.0.100/24"} {
			if err := addAddress(eth0, cidr); err != nil {
				return err
			}
		}

		loopback, err := netlink.LinkByName("lo")
		if err != nil {
			return err
		}

		if err := addAddress(loopback, "10.244.1.7/32"); err != nil {
			return err
		}

		return netlink.LinkSetUp(loopback)
	})).To(g.Succeed())

	gt.Expect(netlink.RouteAdd(&netlink.Route{
		LinkIndex: e.hostLink.Attrs().Index,
		Dst:       &net.IPNet{IP: net.IPv4(10, 244, 1, 0), Mask: net.CIDRMask(24, 32)},
		Gw:        net.IPv4(10, 0, 0, 5),
	})).To(g.Succeed())

	stop := e.startAgent()

	args := e.args("node-1", []string{"10.0.0.5/24"}, map[string]any{
		"policy": map[string]any{"group": "cluster-a"},
		"egress": map[string]any{"mode": "none"},
	})
	_, err := Add(args)
	gt.Expect(err).NotTo(g.HaveOccurred())

	conf, err := parse(args.StdinData)
	gt.Expect(err).NotTo(g.HaveOccurred())

	key := conf.attachment(args)
	update := func(change agent.Update) error {
		return agent.Call(e.socket, agent.Request{Op: agent.OpUpdate, Attachment: key, Update: &change})
	}

	state := func() *agent.State {
		response, err := agent.Query(e.socket, agent.Request{Op: agent.OpState, Attachment: key})
		gt.Expect(err).NotTo(g.HaveOccurred())

		return response.State
	}

	// Egress mode none: nothing leaves.
	gt.Expect(e.sends("10.0.0.5")).To(g.BeFalse(), "egress none")

	allowSubnet := &agent.Egress{Mode: "egress-allow-list", Allow: []agent.Rule{{Prefix: netip.MustParsePrefix("10.0.0.0/24")}}}
	gt.Expect(update(agent.Update{Egress: allowSubnet})).To(g.Succeed())
	gt.Expect(e.sends("10.0.0.5")).To(g.BeTrue(), "egress allowed to the subnet")

	// Routed prefixes and shared addresses take effect at once.
	gt.Expect(e.sends("10.244.1.7")).To(g.BeFalse(), "pod address before it is routed")
	gt.Expect(e.sends("10.0.0.100")).To(g.BeFalse(), "VIP before it is shared")

	routed := []netip.Prefix{netip.MustParsePrefix("10.244.1.0/24")}
	shared := []netip.Addr{netip.MustParseAddr("10.0.0.100")}
	gt.Expect(update(agent.Update{Routed: &routed, Shared: &shared})).To(g.Succeed())
	gt.Expect(e.sends("10.244.1.7")).To(g.BeTrue(), "routed pod address")
	gt.Expect(e.sends("10.0.0.100")).To(g.BeTrue(), "shared VIP")

	// A bad update changes nothing, including the parts that were valid.
	badRouted := []netip.Prefix{netip.MustParsePrefix("10.244.2.0/24")}
	gt.Expect(update(agent.Update{Routed: &badRouted, Egress: &agent.Egress{Mode: "allow-everything"}})).
		NotTo(g.Succeed())
	gt.Expect(state().Routed).To(g.ConsistOf(routed))
	gt.Expect(e.sends("10.244.1.7")).To(g.BeTrue())

	// Pause, and read the state.
	paused := true
	gt.Expect(update(agent.Update{Paused: &paused})).To(g.Succeed())

	current := state()
	gt.Expect(current.Attachment.Paused).To(g.BeTrue())
	gt.Expect(current.Routed).To(g.ConsistOf(routed))
	gt.Expect(current.Bindings).To(g.ContainElement(g.SatisfyAll(
		g.HaveField("Addr", netip.MustParseAddr("10.0.0.100")), g.HaveField("Shared", true),
	)))
	gt.Expect(current.Counters.Pass).NotTo(g.BeZero())
	gt.Expect(current.Egress).NotTo(g.BeNil())
	gt.Expect(current.Egress.DropNone).NotTo(g.BeZero())

	// A new agent applies the updated policy, not the one of the ADD.
	stop()
	e.startAgent()

	current = state()
	gt.Expect(current.Attachment.Paused).To(g.BeTrue())
	gt.Expect(current.Routed).To(g.ConsistOf(routed))
	gt.Expect(e.sends("10.244.1.7")).To(g.BeTrue(), "routed pod address after a restart")
	gt.Expect(e.sends("10.0.0.100")).To(g.BeTrue(), "shared VIP after a restart")

	// Unknown attachments and missing updates are errors.
	gt.Expect(agent.Call(e.socket, agent.Request{Op: agent.OpUpdate, Attachment: key})).NotTo(g.Succeed())

	unknown := key
	unknown.ContainerID = "nobody"
	gt.Expect(updateAttachment(e.socket, unknown, agent.Update{Paused: &paused})).To(g.MatchError(g.ContainSubstring("not known")))
}

func updateAttachment(socket string, attachment agent.Attachment, change agent.Update) error {
	return agent.Call(socket, agent.Request{Op: agent.OpUpdate, Attachment: attachment, Update: &change})
}
