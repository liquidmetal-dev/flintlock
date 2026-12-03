package tapguard

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
)

// EgressMode is the egress mode of a microVM.
type EgressMode uint8

const (
	// EgressNone drops everything that the guest sends.
	EgressNone EgressMode = iota + 1
	// EgressInternet passes traffic to public destinations and drops
	// traffic to private, shared, link-local, multicast and reserved
	// ranges. Other microVMs and the host are dropped only when their
	// addresses are in those ranges: put public addresses of the host in
	// EgressPolicy.Deny. The metadata addresses of cloud providers are
	// blocked.
	EgressInternet
	// EgressAllowList passes traffic only to the destinations of the allow
	// rules.
	EgressAllowList
)

// Protocols of a port range.
const (
	ProtocolTCP uint8 = 6
	ProtocolUDP uint8 = 17
)

// MaxPortRanges is the maximum number of port ranges of a rule, after the
// port ranges of the less specific allow rules that cover it are added.
const MaxPortRanges = 8

// MaxEgressRules is the maximum number of rules for one interface, counting
// the rules that a mode adds.
const MaxEgressRules = 1024

var (
	errEgressMode        = errors.New("tapguard: unknown egress mode")
	errInvalidPrefix     = errors.New("tapguard: invalid prefix")
	errInvalidPortRange  = errors.New("tapguard: invalid port range")
	errTooManyPortRanges = errors.New("tapguard: too many port ranges for a prefix")
	errTooManyRules      = errors.New("tapguard: too many rules")
	errConflictingRules  = errors.New("tapguard: prefix is both allowed and denied")
	errInboundNeedsPorts = errors.New("tapguard: an inbound rule needs port ranges")
)

// PortRange is a range of TCP or UDP ports, First to Last inclusive.
type PortRange struct {
	Protocol uint8
	First    uint16
	Last     uint16
}

// EgressRule is a prefix and the port ranges that a rule applies to. A rule
// with no port ranges applies to all traffic to the prefix.
type EgressRule struct {
	Prefix netip.Prefix
	Ports  []PortRange
}

// EgressPolicy is the egress policy of one interface.
//
// The most specific prefix decides, as in a routing table. An allow rule
// also passes the port ranges of the less specific allow rules that cover
// it, unless a deny lies between them. A denied packet still passes when it
// is a reply from a service of the guest to an inbound peer. A blocked
// packet never passes.
type EgressPolicy struct {
	Mode EgressMode
	// Allow are destinations that the guest can reach. In EgressAllowList
	// mode they are the only destinations. In EgressInternet mode they are
	// exceptions to the ranges that the mode denies, for example a DNS
	// resolver or a DHCP server on the bridge.
	Allow []EgressRule
	// Deny are destinations that are blocked, also for replies to inbound
	// peers. A more specific allow rule still passes its own prefix.
	Deny []netip.Prefix
	// Inbound are peers that can connect to services of the guest. The port
	// ranges are the ports of the services. Packets from these ports to
	// these peers pass, even when the destination is denied, except a TCP
	// SYN. The check is stateless: from a service port the guest can send
	// to any port of the peer.
	Inbound []EgressRule
	// GatewayMAC, when set, is the only unicast destination MAC that the
	// guest can send to. Set it to the MAC of the bridge or router, so that
	// the guest cannot send frames to its neighbours on the bridge.
	GatewayMAC net.HardwareAddr
}

// NonPublicPrefixes returns the ranges that EgressInternet mode denies: the
// IANA special-purpose ranges that are not globally reachable.
func NonPublicPrefixes() []netip.Prefix {
	return mustParsePrefixes(
		"0.0.0.0/8",
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"192.168.0.0/16",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"224.0.0.0/4",
		"240.0.0.0/4",
		"::/128",
		"::1/128",
		"::ffff:0:0/96",
		"64:ff9b:1::/48",
		"100::/64",
		"2001::/23",
		"2001:db8::/32",
		"fc00::/7",
		"fe80::/10",
		"ff00::/8",
	)
}

// MetadataPrefixes returns the addresses of cloud provider services that
// trust the host they are reached from, which EgressInternet mode blocks: the
// metadata service (also inside a range that the mode denies), the IPv6
// metadata service of AWS, and the Azure WireServer, which is a public
// address.
func MetadataPrefixes() []netip.Prefix {
	return mustParsePrefixes("169.254.169.254/32", "fd00:ec2::254/128", "168.63.129.16/32")
}

func mustParsePrefixes(prefixes ...string) []netip.Prefix {
	parsed := make([]netip.Prefix, len(prefixes))
	for i, prefix := range prefixes {
		parsed[i] = netip.MustParsePrefix(prefix)
	}

	return parsed
}

type ruleAction uint8

// The values match enum egress_action of the program.
const (
	actionDeny  ruleAction = 0
	actionAllow ruleAction = 1
	actionBlock ruleAction = 2
)

// compiledRule is one entry of a rule trie.
type compiledRule struct {
	prefix netip.Prefix
	action ruleAction
	// all is true when the rule applies to all traffic, and ports is empty.
	all   bool
	ports []PortRange
	// user is true for a rule from the policy, false for a rule of the mode.
	user bool
}

// compiledPolicy is what the program needs for one interface.
type compiledPolicy struct {
	filter  bool
	gateway net.HardwareAddr
	rules   []compiledRule
	inbound []compiledRule
}

// Validate checks the policy without writing it anywhere.
func (p EgressPolicy) Validate() error {
	_, err := p.compile()

	return err
}

// compile validates the policy and turns it into trie entries.
func (p EgressPolicy) compile() (compiledPolicy, error) {
	if len(p.GatewayMAC) != 0 && len(p.GatewayMAC) != 6 {
		return compiledPolicy{}, errInvalidMAC
	}

	compiled := compiledPolicy{gateway: p.GatewayMAC}

	rules := ruleSet{}

	switch p.Mode {
	case EgressNone:
		return compiled, nil
	case EgressInternet:
		rules.add(netip.MustParsePrefix("0.0.0.0/0"), actionAllow, nil, false)
		rules.add(netip.MustParsePrefix("::/0"), actionAllow, nil, false)

		for _, prefix := range NonPublicPrefixes() {
			rules.add(prefix, actionDeny, nil, false)
		}

		for _, prefix := range MetadataPrefixes() {
			rules.add(prefix, actionBlock, nil, false)
		}
	case EgressAllowList:
		rules.add(netip.MustParsePrefix("0.0.0.0/0"), actionDeny, nil, false)
		rules.add(netip.MustParsePrefix("::/0"), actionDeny, nil, false)
	default:
		return compiledPolicy{}, fmt.Errorf("%w: %d", errEgressMode, p.Mode)
	}

	compiled.filter = true

	for _, prefix := range p.Deny {
		if err := rules.addUser(prefix, actionBlock, nil); err != nil {
			return compiledPolicy{}, err
		}
	}

	for _, rule := range p.Allow {
		if err := rules.addUser(rule.Prefix, actionAllow, rule.Ports); err != nil {
			return compiledPolicy{}, err
		}
	}

	inbound := ruleSet{}

	for _, rule := range p.Inbound {
		if len(rule.Ports) == 0 {
			return compiledPolicy{}, fmt.Errorf("%w: %s", errInboundNeedsPorts, rule.Prefix)
		}

		if err := inbound.addUser(rule.Prefix, actionAllow, rule.Ports); err != nil {
			return compiledPolicy{}, err
		}
	}

	var err error

	if compiled.rules, err = rules.flatten(); err != nil {
		return compiledPolicy{}, err
	}

	if compiled.inbound, err = inbound.flatten(); err != nil {
		return compiledPolicy{}, err
	}

	if len(compiled.rules)+len(compiled.inbound) > MaxEgressRules {
		return compiledPolicy{}, fmt.Errorf("%w: %d", errTooManyRules, len(compiled.rules)+len(compiled.inbound))
	}

	return compiled, nil
}

// ruleSet holds one rule for each prefix.
type ruleSet map[netip.Prefix]*compiledRule

// add sets the rule of a prefix. A rule of the mode replaces an earlier rule
// of the mode.
func (s ruleSet) add(prefix netip.Prefix, action ruleAction, ports []PortRange, user bool) {
	s[prefix] = &compiledRule{
		prefix: prefix,
		action: action,
		all:    len(ports) == 0,
		ports:  slices.Clone(ports),
		user:   user,
	}
}

// addUser adds a rule of the policy. It replaces a rule of the mode for the
// same prefix, merges with an allow rule of the policy, and conflicts with a
// different action of the policy.
func (s ruleSet) addUser(prefix netip.Prefix, action ruleAction, ports []PortRange) error {
	if !prefix.IsValid() || prefix != prefix.Masked() {
		return fmt.Errorf("%w: %s", errInvalidPrefix, prefix)
	}

	for _, port := range ports {
		if (port.Protocol != ProtocolTCP && port.Protocol != ProtocolUDP) || port.First > port.Last {
			return fmt.Errorf("%w: %+v", errInvalidPortRange, port)
		}
	}

	existing, ok := s[prefix]
	if !ok || !existing.user {
		s.add(prefix, action, ports, true)

		return nil
	}

	if existing.action != action {
		return fmt.Errorf("%w: %s", errConflictingRules, prefix)
	}

	if action == actionAllow {
		existing.merge(len(ports) == 0, ports)
	}

	return nil
}

// merge adds port ranges to an allow rule.
func (r *compiledRule) merge(all bool, ports []PortRange) {
	if r.all || all {
		r.all = true
		r.ports = nil

		return
	}

	for _, port := range ports {
		if !slices.Contains(r.ports, port) {
			r.ports = append(r.ports, port)
		}
	}
}

// flatten returns the rules in a stable order. Each allow rule gets the port
// ranges of the allow rules that cover it, back to the nearest deny or block,
// because the trie returns only the most specific prefix.
func (s ruleSet) flatten() ([]compiledRule, error) {
	prefixes := make([]netip.Prefix, 0, len(s))
	for prefix := range s {
		prefixes = append(prefixes, prefix)
	}

	slices.SortFunc(prefixes, func(a, b netip.Prefix) int {
		if a.Bits() != b.Bits() {
			return a.Bits() - b.Bits()
		}

		return a.Addr().Compare(b.Addr())
	})

	rules := make([]compiledRule, 0, len(prefixes))

	for _, prefix := range prefixes {
		rule := *s[prefix]

		if rule.action == actionAllow {
			// Shorter prefixes come first, so the chain runs from the least
			// specific rule to this one.
			effective := compiledRule{}

			for _, cover := range prefixes {
				if cover.Bits() > prefix.Bits() || !cover.Contains(prefix.Addr()) ||
					cover.Addr().Is4() != prefix.Addr().Is4() {
					continue
				}

				coverRule := s[cover]
				if coverRule.action != actionAllow {
					effective = compiledRule{}

					continue
				}

				effective.merge(coverRule.all, coverRule.ports)
			}

			rule.all = effective.all
			rule.ports = effective.ports
		}

		if len(rule.ports) > MaxPortRanges {
			return nil, fmt.Errorf("%w: %s has %d", errTooManyPortRanges, prefix, len(rule.ports))
		}

		rules = append(rules, rule)
	}

	return rules, nil
}
