package tapguard

import (
	"encoding/binary"
	"net"
	"net/netip"
	"testing"

	g "github.com/onsi/gomega"
)

func rawEvent(ifindex uint32, family, kind byte, mac net.HardwareAddr, addr []byte) []byte {
	raw := make([]byte, eventSize)
	binary.NativeEndian.PutUint32(raw[0:4], ifindex)
	raw[4] = family
	raw[5] = kind
	copy(raw[6:12], mac)
	copy(raw[12:28], addr)

	return raw
}

func TestParseEvent(t *testing.T) {
	mac := net.HardwareAddr{0x02, 0, 0, 0, 0, 0x01}
	v4 := netip.MustParseAddr("10.0.0.5")
	v6 := netip.MustParseAddr("2001:db8::5")
	v4raw := v4.As4()
	v6raw := v6.As16()

	tests := []struct {
		name    string
		raw     []byte
		want    Event
		wantErr error
	}{
		{
			name: "IPv4 claim",
			raw:  rawEvent(7, familyIPv4, byte(EventClaim), mac, v4raw[:]),
			want: Event{Ifindex: 7, Kind: EventClaim, MAC: mac, Addr: v4},
		},
		{
			name: "IPv6 unknown source",
			raw:  rawEvent(9, familyIPv6, byte(EventUnknownSource), mac, v6raw[:]),
			want: Event{Ifindex: 9, Kind: EventUnknownSource, MAC: mac, Addr: v6},
		},
		{
			name:    "short",
			raw:     make([]byte, eventSize-1),
			wantErr: errShortEvent,
		},
		{
			name:    "unknown family",
			raw:     rawEvent(1, 5, byte(EventClaim), mac, v4raw[:]),
			wantErr: errEventFamily,
		},
		{
			name:    "unknown kind",
			raw:     rawEvent(1, familyIPv4, 9, mac, v4raw[:]),
			wantErr: errEventKind,
		},
		{
			name:    "unspecified address",
			raw:     rawEvent(1, familyIPv4, byte(EventClaim), mac, []byte{0, 0, 0, 0}),
			wantErr: errEventAddress,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gt := g.NewWithT(t)

			event, err := ParseEvent(tc.raw)
			if tc.wantErr != nil {
				gt.Expect(err).To(g.MatchError(tc.wantErr))

				return
			}

			gt.Expect(err).NotTo(g.HaveOccurred())
			gt.Expect(event).To(g.Equal(tc.want))
		})
	}
}
