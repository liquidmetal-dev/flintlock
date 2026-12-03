package tapguard

import (
	"encoding/binary"
	"net"
	"net/netip"
)

const (
	ethHeaderLen  = 14
	arpLen        = 28
	ipv6HeaderLen = 40
	nsLen         = 24

	etherTypeARP  = 0x0806
	etherTypeIPv6 = 0x86dd

	protoICMPv6      = 58
	icmpv6NeighSolic = 135
	ndpHopLimit      = 255
)

// arpProbe returns an ARP request for target with sender address 0.0.0.0
// (RFC 5227). The host side of a tap has no IPv4 address, and a guest that
// owns target answers a probe with an ARP reply.
func arpProbe(source net.HardwareAddr, target netip.Addr) []byte {
	frame := make([]byte, ethHeaderLen+arpLen)

	copy(frame[0:6], net.HardwareAddr{0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	copy(frame[6:12], source)
	binary.BigEndian.PutUint16(frame[12:14], etherTypeARP)

	arp := frame[ethHeaderLen:]
	binary.BigEndian.PutUint16(arp[0:2], 1)      // Ethernet
	binary.BigEndian.PutUint16(arp[2:4], 0x0800) // IPv4
	arp[4] = 6
	arp[5] = 4
	binary.BigEndian.PutUint16(arp[6:8], 1) // request
	copy(arp[8:14], source)
	// The sender and target hardware addresses and the sender protocol
	// address stay zero.
	addr := target.As4()
	copy(arp[24:28], addr[:])

	return frame
}

// neighbourSolicitation returns a neighbour solicitation for target from the
// unspecified address, sent to the solicited-node multicast address of
// target. A guest that owns target answers with a neighbour advertisement to
// all nodes that carries its link-layer address (RFC 4861 and RFC 4862).
func neighbourSolicitation(source net.HardwareAddr, target netip.Addr) []byte {
	frame := make([]byte, ethHeaderLen+ipv6HeaderLen+nsLen)
	addr := target.As16()

	group := [16]byte{0xff, 0x02, 10: 0, 11: 0x01, 12: 0xff, 13: addr[13], 14: addr[14], 15: addr[15]}

	copy(frame[0:6], net.HardwareAddr{0x33, 0x33, 0xff, addr[13], addr[14], addr[15]})
	copy(frame[6:12], source)
	binary.BigEndian.PutUint16(frame[12:14], etherTypeIPv6)

	ip6 := frame[ethHeaderLen:]
	ip6[0] = 0x60
	binary.BigEndian.PutUint16(ip6[4:6], nsLen)
	ip6[6] = protoICMPv6
	ip6[7] = ndpHopLimit
	// The source address stays unspecified.
	copy(ip6[24:40], group[:])

	icmp := ip6[ipv6HeaderLen:]
	icmp[0] = icmpv6NeighSolic
	copy(icmp[8:24], addr[:])
	binary.BigEndian.PutUint16(icmp[2:4], icmpv6Checksum(ip6[8:24], ip6[24:40], icmp))

	return frame
}

func icmpv6Checksum(source, destination, message []byte) uint16 {
	var sum uint32

	add := func(data []byte) {
		for i := 0; i+1 < len(data); i += 2 {
			sum += uint32(binary.BigEndian.Uint16(data[i : i+2]))
		}

		if len(data)%2 == 1 {
			sum += uint32(data[len(data)-1]) << 8
		}
	}

	add(source)
	add(destination)

	var lengths [8]byte
	binary.BigEndian.PutUint32(lengths[0:4], uint32(len(message)))
	lengths[7] = protoICMPv6
	add(lengths[:])
	add(message)

	for sum > 0xffff {
		sum = (sum >> 16) + (sum & 0xffff)
	}

	return ^uint16(sum)
}
