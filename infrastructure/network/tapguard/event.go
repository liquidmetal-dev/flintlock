package tapguard

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
)

// EventKind is the kind of an event that the eBPF program reports.
type EventKind uint8

const (
	// EventClaim is reported when the guest states that it owns an address: a
	// gratuitous ARP, an ARP reply, or a neighbour advertisement with a target
	// link-layer address.
	EventClaim EventKind = 1
	// EventUnknownSource is reported when the guest sends from a source
	// address that is not bound to the interface.
	EventUnknownSource EventKind = 2
)

const (
	familyIPv4 = 4
	familyIPv6 = 6

	// eventSize is the size of struct guard_event in bpf/tapguard.c.
	eventSize = 28
)

var (
	errShortEvent   = errors.New("tapguard: event is too short")
	errEventFamily  = errors.New("tapguard: unknown address family in event")
	errEventKind    = errors.New("tapguard: unknown event kind")
	errEventAddress = errors.New("tapguard: invalid address in event")
)

// Event is an event that the eBPF program reports to user space.
type Event struct {
	// Ifindex is the index of the tap device.
	Ifindex int
	// Kind is the kind of the event.
	Kind EventKind
	// MAC is the link-layer address in the claim. For EventUnknownSource it is
	// the MAC address of the interface.
	MAC net.HardwareAddr
	// Addr is the claimed address, or the unknown source address.
	Addr netip.Addr
}

// ParseEvent decodes an event from the ring buffer. The layout is struct
// guard_event in bpf/tapguard.c, in host byte order.
func ParseEvent(raw []byte) (Event, error) {
	if len(raw) < eventSize {
		return Event{}, fmt.Errorf("%w: %d bytes", errShortEvent, len(raw))
	}

	event := Event{
		Ifindex: int(binary.NativeEndian.Uint32(raw[0:4])),
		Kind:    EventKind(raw[5]),
		MAC:     net.HardwareAddr(append([]byte(nil), raw[6:12]...)),
	}

	if event.Kind != EventClaim && event.Kind != EventUnknownSource {
		return Event{}, fmt.Errorf("%w: %d", errEventKind, raw[5])
	}

	switch raw[4] {
	case familyIPv4:
		event.Addr = netip.AddrFrom4([4]byte(raw[12:16]))
	case familyIPv6:
		event.Addr = netip.AddrFrom16([16]byte(raw[12:28]))
	default:
		return Event{}, fmt.Errorf("%w: %d", errEventFamily, raw[4])
	}

	if !event.Addr.IsValid() || event.Addr.IsUnspecified() {
		return Event{}, fmt.Errorf("%w: %s", errEventAddress, event.Addr)
	}

	return event, nil
}
