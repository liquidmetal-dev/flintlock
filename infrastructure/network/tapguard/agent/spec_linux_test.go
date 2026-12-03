package agent

import (
	"net/netip"
	"testing"

	g "github.com/onsi/gomega"

	"github.com/liquidmetal-dev/flintlock/infrastructure/network/tapguard"
)

func validAttachment() Attachment {
	return Attachment{
		Network: "net", ContainerID: "c1", IfName: "eth0",
		HostIfName: "veth0", HostIfindex: 7, MAC: "02:00:00:00:00:01",
		Policy: Policy{Static: []netip.Addr{netip.MustParseAddr("10.0.0.5")}},
	}
}

func TestAttachment_guestConfig(t *testing.T) {
	gt := g.NewWithT(t)

	attachment := validAttachment()
	attachment.Device = "macvtap"
	attachment.Egress = &Egress{
		Mode:  "egress-allow-list",
		Allow: []Rule{{Prefix: netip.MustParsePrefix("10.0.0.1/32"), Ports: []PortRange{{Protocol: "udp", First: 53, Last: 53}}}},
	}

	config, err := attachment.guestConfig()
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(config.Device).To(g.Equal(tapguard.DeviceMacvtap))
	gt.Expect(config.Egress.Mode).To(g.Equal(tapguard.EgressAllowList))
	gt.Expect(config.Egress.Allow[0].Ports[0].Protocol).To(g.Equal(tapguard.ProtocolUDP))
	gt.Expect(attachment.ID()).To(g.HaveLen(32))
}

func TestAttachment_rejectsInvalidInput(t *testing.T) {
	tests := map[string]func(*Attachment){
		"no container":  func(a *Attachment) { a.ContainerID = "" },
		"no host":       func(a *Attachment) { a.HostIfindex = 0 },
		"bad MAC":       func(a *Attachment) { a.MAC = "nonsense" },
		"bad device":    func(a *Attachment) { a.Device = "vhost-user" },
		"bad mode":      func(a *Attachment) { a.Egress = &Egress{Mode: "allow-everything"} },
		"bad protocol":  func(a *Attachment) { a.Egress = &Egress{Mode: "egress", Allow: []Rule{{Ports: []PortRange{{Protocol: "sctp"}}}}} },
		"bad gateway":   func(a *Attachment) { a.Egress = &Egress{Mode: "none", GatewayMAC: "x"} },
		"empty network": func(a *Attachment) { a.Network = "" },
	}

	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			attachment := validAttachment()
			mutate(&attachment)

			_, err := attachment.guestConfig()
			g.NewWithT(t).Expect(err).To(g.MatchError(errInvalidAttachment))
		})
	}
}
