package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"

	"github.com/liquidmetal-dev/flintlock/infrastructure/network/tapguard"
)

// errInvalidAttachment is returned for an attachment that is incomplete or
// has a value that is not valid.
var errInvalidAttachment = errors.New("tapguard agent: invalid attachment")

// Attachment is one guest interface to guard. Network, ContainerID and
// IfName identify it, as in CNI.
type Attachment struct {
	Network     string `json:"network"`
	ContainerID string `json:"containerID"`
	IfName      string `json:"ifName"`
	// Segment is the address space of the tenant, such as its VRF.
	Segment string `json:"segment,omitempty"`
	// HostIfName and HostIfindex name the host interface whose hook sees
	// the frames of the guest, such as the host end of a veth pair.
	HostIfName  string `json:"hostIfName,omitempty"`
	HostIfindex int    `json:"hostIfindex,omitempty"`
	// Device is "tap" (the default, for a tap or the host end of a veth) or
	// "macvtap".
	Device string `json:"device,omitempty"`
	// MAC is the MAC address of the guest.
	MAC    string  `json:"mac,omitempty"`
	Policy Policy  `json:"policy"`
	Egress *Egress `json:"egress,omitempty"`
	// Paused stops probes and expiry of learned addresses, while the
	// microVM is paused or snapshotted.
	Paused bool `json:"paused,omitempty"`
}

// Policy is the address policy of an attachment. See tapguard.Policy.
type Policy struct {
	Static       []netip.Addr   `json:"static,omitempty"`
	Prefixes     []netip.Prefix `json:"prefixes,omitempty"`
	MaxPerFamily int            `json:"maxPerFamily,omitempty"`
	Shared       []netip.Addr   `json:"shared,omitempty"`
	Routed       []netip.Prefix `json:"routed,omitempty"`
	Group        string         `json:"group,omitempty"`
	EventBudget  uint16         `json:"eventBudget,omitempty"`
}

// Egress is the egress policy of an attachment. See tapguard.EgressPolicy.
type Egress struct {
	// Mode is "none", "egress" or "egress-allow-list".
	Mode       string         `json:"mode"`
	Allow      []Rule         `json:"allow,omitempty"`
	Deny       []netip.Prefix `json:"deny,omitempty"`
	Inbound    []Rule         `json:"inbound,omitempty"`
	GatewayMAC string         `json:"gatewayMAC,omitempty"`
}

// Rule is a prefix and its port ranges. See tapguard.EgressRule.
type Rule struct {
	Prefix netip.Prefix `json:"prefix"`
	Ports  []PortRange  `json:"ports,omitempty"`
}

// PortRange is a range of ports. Protocol is "tcp" or "udp".
type PortRange struct {
	Protocol string `json:"protocol"`
	First    uint16 `json:"first"`
	Last     uint16 `json:"last"`
}

// Key identifies an attachment.
func (a Attachment) Key() string {
	return a.Network + "/" + a.ContainerID + "/" + a.IfName
}

// ID is a name for an attachment that is short and safe as a path
// component.
func (a Attachment) ID() string {
	sum := sha256.Sum256([]byte(a.Key()))

	return hex.EncodeToString(sum[:16])
}

func (a Attachment) validateKey() error {
	if a.Network == "" || a.ContainerID == "" || a.IfName == "" {
		return fmt.Errorf("%w: network, containerID and ifName are required", errInvalidAttachment)
	}

	return nil
}

// guestConfig validates an attachment for add and converts it.
func (a Attachment) guestConfig() (tapguard.GuestConfig, error) {
	if err := a.validateKey(); err != nil {
		return tapguard.GuestConfig{}, err
	}

	if a.HostIfindex <= 0 || a.HostIfName == "" {
		return tapguard.GuestConfig{}, fmt.Errorf("%w: hostIfindex and hostIfName are required", errInvalidAttachment)
	}

	mac, err := net.ParseMAC(a.MAC)
	if err != nil || len(mac) != 6 {
		return tapguard.GuestConfig{}, fmt.Errorf("%w: mac %q", errInvalidAttachment, a.MAC)
	}

	config := tapguard.GuestConfig{
		EventBudget: a.Policy.EventBudget,
		Policy: tapguard.Policy{
			MAC:          mac,
			Prefixes:     a.Policy.Prefixes,
			MaxPerFamily: a.Policy.MaxPerFamily,
			Static:       a.Policy.Static,
			Shared:       a.Policy.Shared,
			Routed:       a.Policy.Routed,
			Group:        a.Policy.Group,
		},
	}

	switch a.Device {
	case "", "tap":
		config.Device = tapguard.DeviceTap
	case "macvtap":
		config.Device = tapguard.DeviceMacvtap
	default:
		return tapguard.GuestConfig{}, fmt.Errorf("%w: device %q", errInvalidAttachment, a.Device)
	}

	if a.Egress != nil {
		egress, err := a.Egress.policy()
		if err != nil {
			return tapguard.GuestConfig{}, err
		}

		config.Egress = &egress
	}

	return config, nil
}

func (e Egress) policy() (tapguard.EgressPolicy, error) {
	policy := tapguard.EgressPolicy{Deny: e.Deny}

	switch e.Mode {
	case "none":
		policy.Mode = tapguard.EgressNone
	case "egress":
		policy.Mode = tapguard.EgressInternet
	case "egress-allow-list":
		policy.Mode = tapguard.EgressAllowList
	default:
		return tapguard.EgressPolicy{}, fmt.Errorf("%w: egress mode %q", errInvalidAttachment, e.Mode)
	}

	if e.GatewayMAC != "" {
		mac, err := net.ParseMAC(e.GatewayMAC)
		if err != nil || len(mac) != 6 {
			return tapguard.EgressPolicy{}, fmt.Errorf("%w: gatewayMAC %q", errInvalidAttachment, e.GatewayMAC)
		}

		policy.GatewayMAC = mac
	}

	var err error

	if policy.Allow, err = rules(e.Allow); err != nil {
		return tapguard.EgressPolicy{}, err
	}

	if policy.Inbound, err = rules(e.Inbound); err != nil {
		return tapguard.EgressPolicy{}, err
	}

	return policy, nil
}

func rules(specs []Rule) ([]tapguard.EgressRule, error) {
	result := make([]tapguard.EgressRule, 0, len(specs))

	for _, spec := range specs {
		rule := tapguard.EgressRule{Prefix: spec.Prefix}

		for _, port := range spec.Ports {
			var protocol uint8

			switch port.Protocol {
			case "tcp":
				protocol = tapguard.ProtocolTCP
			case "udp":
				protocol = tapguard.ProtocolUDP
			default:
				return nil, fmt.Errorf("%w: protocol %q", errInvalidAttachment, port.Protocol)
			}

			rule.Ports = append(rule.Ports, tapguard.PortRange{Protocol: protocol, First: port.First, Last: port.Last})
		}

		result = append(result, rule)
	}

	return result, nil
}
