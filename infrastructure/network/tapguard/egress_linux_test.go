package tapguard

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"

	"github.com/cilium/ebpf"
	g "github.com/onsi/gomega"
)

var gatewayMAC = net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0xfe}

func loadEgressProgram(t *testing.T) *Egress {
	t.Helper()

	if os.Geteuid() != 0 {
		t.Skip("loading eBPF programs needs root")
	}

	egress, err := LoadEgress()
	if errors.Is(err, ebpf.ErrNotSupported) {
		t.Skipf("kernel does not support the program: %v", err)
	}

	g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
	t.Cleanup(func() { _ = egress.Close() })

	return egress
}

// to sets the destination MAC of a frame.
func to(dst net.HardwareAddr, frame []byte) []byte {
	copy(frame[0:6], dst)

	return frame
}

// laterFragment marks an IPv4 frame as a fragment at offset 64.
func laterFragment(frame []byte) []byte {
	frame[ethHeaderLen+6] = 0
	frame[ethHeaderLen+7] = 8

	return frame
}

// fragmentHeader wraps a payload in an IPv6 fragment header at an offset in
// 8-byte units.
func fragmentHeader(next byte, offset uint16, payload []byte) []byte {
	header := []byte{next, 0, byte(offset >> 5), byte(offset << 3), 0, 0, 0, 1}

	return append(header, payload...)
}

// tcpPayload returns a TCP header with the ACK flag.
func tcpPayload(srcPort, dstPort uint16) []byte {
	return tcpSegment(srcPort, dstPort, 0x10)
}

func tcpSegment(srcPort, dstPort uint16, flags byte) []byte {
	segment := make([]byte, 20)
	copy(segment, udpPayload(srcPort, dstPort)[:4])
	segment[12] = 5 << 4
	segment[13] = flags

	return segment
}

type egressCase struct {
	name    string
	frame   []byte
	verdict uint32
}

func runEgress(t *testing.T, egress *Egress, tests []egressCase) {
	t.Helper()

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			verdict, err := egress.objs.TapEgress.Run(&ebpf.RunOptions{Data: tc.frame})
			g.NewWithT(t).Expect(err).NotTo(g.HaveOccurred())
			g.NewWithT(t).Expect(verdict).To(g.Equal(tc.verdict))
		})
	}
}

// TestEgressProgram_allowList runs the program on single frames with
// BPF_PROG_TEST_RUN, on loopback as TestProgram does.
func TestEgressProgram_allowList(t *testing.T) {
	egress := loadEgressProgram(t)
	gt := g.NewWithT(t)

	const lo = 1

	gt.Expect(egress.configure(lo, EgressPolicy{
		Mode: EgressAllowList,
		Allow: []EgressRule{
			{Prefix: netip.MustParsePrefix("192.0.2.10/32"), Ports: []PortRange{tcp(443, 443)}},
			{Prefix: netip.MustParsePrefix("198.51.100.0/24")},
			{Prefix: netip.MustParsePrefix("2001:4860::/32"), Ports: []PortRange{tcp(443, 443)}},
		},
		Deny:       prefixes("198.51.100.66/32"),
		Inbound:    []EgressRule{{Prefix: netip.MustParsePrefix("203.0.113.0/24"), Ports: []PortRange{tcp(22, 22)}}},
		GatewayMAC: gatewayMAC,
	})).To(g.Succeed())

	otherMAC := net.HardwareAddr{0x02, 0, 0, 0, 0, 0x02}
	gw := func(frame []byte) []byte { return to(gatewayMAC, frame) }

	runEgress(t, egress, []egressCase{
		{"allowed port", gw(ipv4Frame(guestMAC, "10.0.0.5", "192.0.2.10", 6, tcpPayload(40000, 443))), verdictNext},
		{"other port", gw(ipv4Frame(guestMAC, "10.0.0.5", "192.0.2.10", 6, tcpPayload(40000, 80))), verdictDrop},
		{"allowed prefix, UDP", gw(ipv4Frame(guestMAC, "10.0.0.5", "198.51.100.7", 17, udpPayload(40000, 9))), verdictNext},
		{"allowed prefix, ICMP", gw(ipv4Frame(guestMAC, "10.0.0.5", "198.51.100.7", 1, make([]byte, 8))), verdictNext},
		{"blocked inside allowed", gw(ipv4Frame(guestMAC, "10.0.0.5", "198.51.100.66", 17, udpPayload(1, 2))), verdictDrop},
		{"reply to inbound peer", gw(ipv4Frame(guestMAC, "10.0.0.5", "203.0.113.5", 6, tcpPayload(22, 40000))), verdictNext},
		{"SYN from service port to inbound peer", gw(ipv4Frame(guestMAC, "10.0.0.5", "203.0.113.5", 6, tcpSegment(22, 40000, 0x02))), verdictDrop},
		{"other port to inbound peer", gw(ipv4Frame(guestMAC, "10.0.0.5", "203.0.113.5", 6, tcpPayload(2222, 40000))), verdictDrop},
		{"source port 22 elsewhere", gw(ipv4Frame(guestMAC, "10.0.0.5", "8.8.8.8", 6, tcpPayload(22, 443))), verdictDrop},
		{"not allowed", gw(ipv4Frame(guestMAC, "10.0.0.5", "8.8.8.8", 17, udpPayload(40000, 53))), verdictDrop},
		{"unicast to a neighbour", to(otherMAC, ipv4Frame(guestMAC, "10.0.0.5", "198.51.100.7", 17, udpPayload(1, 2))), verdictDrop},
		{"ARP request", arpFrame(guestMAC, 1, guestMAC, "10.0.0.5", "10.0.0.1"), verdictNext},
		{"DHCP discover", ipv4Frame(guestMAC, "0.0.0.0", "255.255.255.255", 17, udpPayload(68, 67)), verdictNext},
		{"DHCP unicast renewal", gw(ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.1", 17, udpPayload(68, 67))), verdictDrop},
		{"later fragment to port rule", gw(laterFragment(ipv4Frame(guestMAC, "10.0.0.5", "192.0.2.10", 6, make([]byte, 8)))), verdictDrop},
		{"later fragment to allowed prefix", gw(laterFragment(ipv4Frame(guestMAC, "10.0.0.5", "198.51.100.7", 17, make([]byte, 8)))), verdictNext},
		{"neighbour solicitation", ipv6Frame(guestMAC, "2001:db8::5", "ff02::1:ff00:1", 58, icmpv6(135, make([]byte, 20))), verdictNext},
		{"router solicitation", ipv6Frame(guestMAC, "fe80::5", "ff02::2", 58, icmpv6(133, make([]byte, 4))), verdictNext},
		{"MLD report", ipv6Frame(guestMAC, "fe80::5", "ff02::16", 0, hopByHop(58, icmpv6(143, make([]byte, 4)))), verdictNext},
		{"solicitation to a global address", gw(ipv6Frame(guestMAC, "2001:db8::5", "2001:db8::1", 58, icmpv6(135, make([]byte, 20)))), verdictDrop},
		{"DHCPv6 solicit", ipv6Frame(guestMAC, "fe80::5", "ff02::1:2", 17, udpPayload(546, 547)), verdictNext},
		{"DHCPv6 to another address", ipv6Frame(guestMAC, "fe80::5", "ff02::1:3", 17, udpPayload(546, 547)), verdictDrop},
		{"allowed IPv6 port", gw(ipv6Frame(guestMAC, "2001:db8::5", "2001:4860::8888", 6, tcpPayload(40000, 443))), verdictNext},
		{"IPv6 later fragment", gw(ipv6Frame(guestMAC, "2001:db8::5", "2001:4860::8888", 44, fragmentHeader(6, 8, make([]byte, 8)))), verdictDrop},
		{"IPv6 first fragment", gw(ipv6Frame(guestMAC, "2001:db8::5", "2001:4860::8888", 44, fragmentHeader(6, 0, tcpPayload(40000, 443)))), verdictNext},
		{"IPv6 not allowed", gw(ipv6Frame(guestMAC, "2001:db8::5", "2606:4700::1111", 6, tcpPayload(40000, 443))), verdictDrop},
		{"other EtherType", gw(ethFrame(gatewayMAC, guestMAC, 0x88cc, make([]byte, 46))), verdictDrop},
	})

	counters, err := egress.Counters(lo)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(counters).To(g.Equal(EgressCounters{
		Pass:         6,
		PassControl:  6,
		PassReply:    1,
		DropGateway:  1,
		DropDenied:   8,
		DropBlocked:  1,
		DropPort:     1,
		DropFragment: 2,
		DropProtocol: 1,
	}))
}

func TestEgressProgram_internet(t *testing.T) {
	egress := loadEgressProgram(t)

	const lo = 1

	g.NewWithT(t).Expect(egress.configure(lo, EgressPolicy{
		Mode:  EgressInternet,
		Allow: []EgressRule{{Prefix: netip.MustParsePrefix("10.0.0.1/32"), Ports: []PortRange{udp(53, 53)}}},
	})).To(g.Succeed())

	runEgress(t, egress, []egressCase{
		{"public", ipv4Frame(guestMAC, "10.0.0.5", "8.8.8.8", 6, tcpPayload(40000, 443)), verdictNext},
		{"public IPv6", ipv6Frame(guestMAC, "2001:db8::5", "2606:4700::1111", 6, tcpPayload(40000, 443)), verdictNext},
		{"another microVM", ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.6", 6, tcpPayload(40000, 22)), verdictDrop},
		{"unique local", ipv6Frame(guestMAC, "2001:db8::5", "fd00::1", 6, tcpPayload(40000, 22)), verdictDrop},
		{"Azure WireServer", ipv4Frame(guestMAC, "10.0.0.5", "168.63.129.16", 6, tcpPayload(40000, 80)), verdictDrop},
		{"metadata", ipv4Frame(guestMAC, "10.0.0.5", "169.254.169.254", 6, tcpPayload(40000, 80)), verdictDrop},
		{"resolver", ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.1", 17, udpPayload(40000, 53)), verdictNext},
		{"other port on the resolver", ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.1", 6, tcpPayload(40000, 22)), verdictDrop},
		{"broadcast", ipv4Frame(guestMAC, "10.0.0.5", "255.255.255.255", 17, udpPayload(40000, 9)), verdictDrop},
	})
}

func TestEgressProgram_none(t *testing.T) {
	egress := loadEgressProgram(t)
	gt := g.NewWithT(t)

	const lo = 1

	gt.Expect(egress.configure(lo, EgressPolicy{Mode: EgressNone})).To(g.Succeed())

	runEgress(t, egress, []egressCase{
		{"public", ipv4Frame(guestMAC, "10.0.0.5", "8.8.8.8", 6, tcpPayload(40000, 443)), verdictDrop},
		{"ARP", arpFrame(guestMAC, 1, guestMAC, "10.0.0.5", "10.0.0.1"), verdictDrop},
		{"DHCP discover", ipv4Frame(guestMAC, "0.0.0.0", "255.255.255.255", 17, udpPayload(68, 67)), verdictDrop},
	})

	counters, err := egress.Counters(lo)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(counters.DropNone).To(g.Equal(uint64(3)))
}

func TestEgressProgram_interfaceWithoutPolicyPasses(t *testing.T) {
	egress := loadEgressProgram(t)

	runEgress(t, egress, []egressCase{
		{"no policy", ipv4Frame(guestMAC, "10.0.0.5", "10.0.0.6", 6, nil), verdictNext},
	})
}

func TestEgress_updateReplacesRules(t *testing.T) {
	egress := loadEgressProgram(t)
	gt := g.NewWithT(t)

	const lo = 1

	toA := ipv4Frame(guestMAC, "10.0.0.5", "192.0.2.1", 17, udpPayload(40000, 53))
	toB := ipv4Frame(guestMAC, "10.0.0.5", "192.0.2.2", 17, udpPayload(40000, 53))

	gt.Expect(egress.configure(lo, EgressPolicy{
		Mode:  EgressAllowList,
		Allow: []EgressRule{{Prefix: netip.MustParsePrefix("192.0.2.1/32")}},
	})).To(g.Succeed())

	runEgress(t, egress, []egressCase{{"A allowed", toA, verdictNext}, {"B denied", toB, verdictDrop}})

	gt.Expect(egress.configure(lo, EgressPolicy{
		Mode:  EgressAllowList,
		Allow: []EgressRule{{Prefix: netip.MustParsePrefix("192.0.2.2/32")}},
	})).To(g.Succeed())

	runEgress(t, egress, []egressCase{{"A denied", toA, verdictDrop}, {"B allowed", toB, verdictNext}})

	// The counters survive an update.
	counters, err := egress.Counters(lo)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(counters.Pass).To(g.Equal(uint64(2)))

	gt.Expect(egress.deleteState(lo)).To(g.Succeed())

	var (
		key   egressEgressRuleKey
		value egressEgressRule
	)

	entries := egress.objs.EgressRules.Iterate()
	gt.Expect(entries.Next(&key, &value)).To(g.BeFalse(), "a rule was left in the trie")
	gt.Expect(entries.Err()).NotTo(g.HaveOccurred())

	runEgress(t, egress, []egressCase{{"no policy after delete", toA, verdictNext}})
}
