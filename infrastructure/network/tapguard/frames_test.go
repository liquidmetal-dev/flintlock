package tapguard

import (
	"encoding/binary"
	"net"
	"net/netip"
)

// Frame builders for tests. They build what a guest sends into its tap.

var broadcastMAC = net.HardwareAddr{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}

func ethFrame(dst, src net.HardwareAddr, etherType uint16, payload []byte) []byte {
	frame := make([]byte, ethHeaderLen, ethHeaderLen+len(payload))
	copy(frame[0:6], dst)
	copy(frame[6:12], src)
	binary.BigEndian.PutUint16(frame[12:14], etherType)

	return append(frame, payload...)
}

func vlanFrame(dst, src net.HardwareAddr, vid uint16, etherType uint16, payload []byte) []byte {
	tag := make([]byte, 4)
	binary.BigEndian.PutUint16(tag[0:2], vid)
	binary.BigEndian.PutUint16(tag[2:4], etherType)

	return ethFrame(dst, src, 0x8100, append(tag, payload...))
}

func arpFrame(src net.HardwareAddr, oper uint16, sha net.HardwareAddr, spa, tpa string) []byte {
	arp := make([]byte, arpLen)
	binary.BigEndian.PutUint16(arp[0:2], 1)
	binary.BigEndian.PutUint16(arp[2:4], 0x0800)
	arp[4] = 6
	arp[5] = 4
	binary.BigEndian.PutUint16(arp[6:8], oper)
	copy(arp[8:14], sha)
	sender := netip.MustParseAddr(spa).As4()
	copy(arp[14:18], sender[:])
	target := netip.MustParseAddr(tpa).As4()
	copy(arp[24:28], target[:])

	return ethFrame(broadcastMAC, src, etherTypeARP, arp)
}

func udpPayload(srcPort, dstPort uint16) []byte {
	udp := make([]byte, 8)
	binary.BigEndian.PutUint16(udp[0:2], srcPort)
	binary.BigEndian.PutUint16(udp[2:4], dstPort)
	binary.BigEndian.PutUint16(udp[4:6], 8)

	return udp
}

func ipv4Frame(src net.HardwareAddr, saddr, daddr string, proto byte, payload []byte) []byte {
	ip := make([]byte, 20, 20+len(payload))
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:4], uint16(20+len(payload)))
	ip[8] = 64
	ip[9] = proto
	source := netip.MustParseAddr(saddr).As4()
	copy(ip[12:16], source[:])
	destination := netip.MustParseAddr(daddr).As4()
	copy(ip[16:20], destination[:])

	return ethFrame(broadcastMAC, src, 0x0800, append(ip, payload...))
}

func ipv6Frame(src net.HardwareAddr, saddr, daddr string, next byte, payload []byte) []byte {
	ip6 := make([]byte, ipv6HeaderLen, ipv6HeaderLen+len(payload))
	ip6[0] = 0x60
	binary.BigEndian.PutUint16(ip6[4:6], uint16(len(payload)))
	ip6[6] = next
	ip6[7] = ndpHopLimit
	source := netip.MustParseAddr(saddr).As16()
	copy(ip6[8:24], source[:])
	destination := netip.MustParseAddr(daddr).As16()
	copy(ip6[24:40], destination[:])

	return ethFrame(net.HardwareAddr{0x33, 0x33, 0, 0, 0, 1}, src, etherTypeIPv6, append(ip6, payload...))
}

func icmpv6(typ byte, body []byte) []byte {
	return append([]byte{typ, 0, 0, 0}, body...)
}

// neighbourAdvert returns the ICMPv6 part of a neighbour advertisement. A nil
// tlla leaves out the target link-layer address option.
func neighbourAdvert(target string, tlla net.HardwareAddr) []byte {
	body := make([]byte, 4, 28)
	addr := netip.MustParseAddr(target).As16()
	body = append(body, addr[:]...)

	if tlla != nil {
		body = append(body, 2, 1)
		body = append(body, tlla...)
	}

	return icmpv6(136, body)
}

// hopByHop wraps a payload in a hop-by-hop options header with a router alert
// option, as MLD reports use.
func hopByHop(next byte, payload []byte) []byte {
	header := []byte{next, 0, 0x05, 0x02, 0, 0, 0x01, 0x00}

	return append(header, payload...)
}

// destOpts wraps a payload in an empty destination options header.
func destOpts(next byte, payload []byte) []byte {
	header := []byte{next, 0, 0x01, 0x04, 0, 0, 0, 0}

	return append(header, payload...)
}
