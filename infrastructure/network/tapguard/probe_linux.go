package tapguard

import (
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"

	"golang.org/x/sys/unix"
)

// RawProber sends probes into a tap device with a packet socket. The probes
// go to the guest. They do not pass the tcx ingress hook of the tap.
type RawProber struct{}

// NewRawProber returns a RawProber.
func NewRawProber() *RawProber {
	return &RawProber{}
}

// Probe sends an ARP probe for an IPv4 address, or a neighbour solicitation
// for an IPv6 address, to the guest behind the interface.
func (p *RawProber) Probe(ifindex int, addr netip.Addr) error {
	iface, err := net.InterfaceByIndex(ifindex)
	if err != nil {
		return fmt.Errorf("looking up interface %d: %w", ifindex, err)
	}

	addr = addr.Unmap()

	var (
		frame     []byte
		etherType uint16
	)

	if addr.Is4() {
		frame = arpProbe(iface.HardwareAddr, addr)
		etherType = etherTypeARP
	} else {
		frame = neighbourSolicitation(iface.HardwareAddr, addr)
		etherType = etherTypeIPv6
	}

	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("opening packet socket: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()

	destination := &unix.SockaddrLinklayer{
		Ifindex:  ifindex,
		Protocol: htons(etherType),
		Halen:    6,
	}
	copy(destination.Addr[:], frame[0:6])

	if err := unix.Sendto(fd, frame, 0, destination); err != nil {
		return fmt.Errorf("sending probe for %s on %d: %w", addr, ifindex, err)
	}

	return nil
}

// htons converts a value to network byte order.
func htons(value uint16) uint16 {
	var raw [2]byte

	binary.BigEndian.PutUint16(raw[:], value)

	return binary.NativeEndian.Uint16(raw[:])
}
