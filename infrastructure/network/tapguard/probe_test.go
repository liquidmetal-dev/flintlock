package tapguard

import (
	"encoding/binary"
	"net"
	"net/netip"
	"testing"

	g "github.com/onsi/gomega"
)

var hostMAC = net.HardwareAddr{0x02, 0, 0, 0, 0, 0xfe}

func TestARPProbe(t *testing.T) {
	gt := g.NewWithT(t)

	frame := arpProbe(hostMAC, netip.MustParseAddr("10.0.0.5"))

	gt.Expect(frame).To(g.HaveLen(42))
	gt.Expect(frame[0:6]).To(g.Equal([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}))
	gt.Expect(frame[6:12]).To(g.Equal([]byte(hostMAC)))
	gt.Expect(binary.BigEndian.Uint16(frame[12:14])).To(g.Equal(uint16(etherTypeARP)))
	gt.Expect(binary.BigEndian.Uint16(frame[20:22])).To(g.Equal(uint16(1)), "operation is request")
	gt.Expect(frame[22:28]).To(g.Equal([]byte(hostMAC)), "sender hardware address")
	gt.Expect(frame[28:32]).To(g.Equal([]byte{0, 0, 0, 0}), "sender protocol address is zero")
	gt.Expect(frame[38:42]).To(g.Equal([]byte{10, 0, 0, 5}), "target protocol address")
}

func TestNeighbourSolicitation(t *testing.T) {
	gt := g.NewWithT(t)

	target := netip.MustParseAddr("2001:db8::aa:bbcc:ddee")
	frame := neighbourSolicitation(hostMAC, target)
	ip6 := frame[ethHeaderLen:]
	icmp := ip6[ipv6HeaderLen:]

	gt.Expect(frame).To(g.HaveLen(ethHeaderLen + ipv6HeaderLen + nsLen))
	gt.Expect(frame[0:6]).To(g.Equal([]byte{0x33, 0x33, 0xff, 0xcc, 0xdd, 0xee}))
	gt.Expect(binary.BigEndian.Uint16(frame[12:14])).To(g.Equal(uint16(etherTypeIPv6)))
	gt.Expect(ip6[7]).To(g.Equal(byte(ndpHopLimit)))
	gt.Expect(ip6[8:24]).To(g.Equal(make([]byte, 16)), "source is unspecified")
	gt.Expect(netip.AddrFrom16([16]byte(ip6[24:40]))).To(g.Equal(netip.MustParseAddr("ff02::1:ffcc:ddee")))
	gt.Expect(icmp[0]).To(g.Equal(byte(icmpv6NeighSolic)))

	addr := target.As16()
	gt.Expect(icmp[8:24]).To(g.Equal(addr[:]))

	// A message with a correct checksum sums to zero.
	gt.Expect(icmpv6Checksum(ip6[8:24], ip6[24:40], icmp)).To(g.Equal(uint16(0)))
}
