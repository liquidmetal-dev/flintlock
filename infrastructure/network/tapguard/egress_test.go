package tapguard

import (
	"net/netip"
	"testing"

	g "github.com/onsi/gomega"
)

func tcp(first, last uint16) PortRange { return PortRange{Protocol: ProtocolTCP, First: first, Last: last} }
func udp(first, last uint16) PortRange { return PortRange{Protocol: ProtocolUDP, First: first, Last: last} }

func prefixes(values ...string) []netip.Prefix { return mustParsePrefixes(values...) }

func findRule(t *testing.T, rules []compiledRule, prefix string) compiledRule {
	t.Helper()

	for _, rule := range rules {
		if rule.prefix == netip.MustParsePrefix(prefix) {
			return rule
		}
	}

	t.Fatalf("no rule for %s", prefix)

	return compiledRule{}
}

func TestEgressPolicy_none(t *testing.T) {
	gt := g.NewWithT(t)

	compiled, err := EgressPolicy{Mode: EgressNone}.compile()
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(compiled.filter).To(g.BeFalse())
	gt.Expect(compiled.rules).To(g.BeEmpty())
}

func TestEgressPolicy_unknownMode(t *testing.T) {
	_, err := EgressPolicy{}.compile()
	g.NewWithT(t).Expect(err).To(g.MatchError(errEgressMode))
}

func TestEgressPolicy_internet(t *testing.T) {
	gt := g.NewWithT(t)

	compiled, err := EgressPolicy{
		Mode:  EgressInternet,
		Allow: []EgressRule{{Prefix: netip.MustParsePrefix("10.0.0.1/32"), Ports: []PortRange{udp(53, 53)}}},
		Deny:  prefixes("203.0.113.0/24"),
	}.compile()
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(compiled.filter).To(g.BeTrue())

	gt.Expect(findRule(t, compiled.rules, "0.0.0.0/0").action).To(g.Equal(actionAllow))
	gt.Expect(findRule(t, compiled.rules, "::/0").all).To(g.Equal(true))
	gt.Expect(findRule(t, compiled.rules, "10.0.0.0/8").action).To(g.Equal(actionDeny))
	gt.Expect(findRule(t, compiled.rules, "fc00::/7").action).To(g.Equal(actionDeny))
	gt.Expect(findRule(t, compiled.rules, "169.254.169.254/32").action).To(g.Equal(actionBlock))
	// A deny of the policy is a block, so replies to inbound peers do not
	// pass either.
	gt.Expect(findRule(t, compiled.rules, "203.0.113.0/24").action).To(g.Equal(actionBlock))

	// The allow-all of 0.0.0.0/0 does not reach the exception, because
	// 10.0.0.0/8 denies in between.
	dns := findRule(t, compiled.rules, "10.0.0.1/32")
	gt.Expect(dns.all).To(g.BeFalse())
	gt.Expect(dns.ports).To(g.ConsistOf(udp(53, 53)))
}

func TestEgressPolicy_internetAllowReplacesModeRule(t *testing.T) {
	gt := g.NewWithT(t)

	compiled, err := EgressPolicy{
		Mode:  EgressInternet,
		Allow: []EgressRule{{Prefix: netip.MustParsePrefix("10.0.0.0/8")}},
	}.compile()
	gt.Expect(err).NotTo(g.HaveOccurred())
	rule := findRule(t, compiled.rules, "10.0.0.0/8")
	gt.Expect(rule.action).To(g.Equal(actionAllow))
	gt.Expect(rule.all).To(g.BeTrue())
}

func TestEgressPolicy_allowListMergesCoveringPorts(t *testing.T) {
	gt := g.NewWithT(t)

	compiled, err := EgressPolicy{
		Mode: EgressAllowList,
		Allow: []EgressRule{
			{Prefix: netip.MustParsePrefix("10.0.0.0/8"), Ports: []PortRange{tcp(443, 443)}},
			{Prefix: netip.MustParsePrefix("10.1.0.0/16"), Ports: []PortRange{tcp(80, 80)}},
		},
	}.compile()
	gt.Expect(err).NotTo(g.HaveOccurred())

	gt.Expect(findRule(t, compiled.rules, "0.0.0.0/0").action).To(g.Equal(actionDeny))
	gt.Expect(findRule(t, compiled.rules, "10.0.0.0/8").ports).To(g.ConsistOf(tcp(443, 443)))
	// 10.1.2.3:443 is allowed by 10.0.0.0/8, so the more specific rule keeps it.
	gt.Expect(findRule(t, compiled.rules, "10.1.0.0/16").ports).To(g.ConsistOf(tcp(80, 80), tcp(443, 443)))
}

func TestEgressPolicy_denyStopsMerge(t *testing.T) {
	gt := g.NewWithT(t)

	compiled, err := EgressPolicy{
		Mode: EgressAllowList,
		Allow: []EgressRule{
			{Prefix: netip.MustParsePrefix("10.0.0.0/8")},
			{Prefix: netip.MustParsePrefix("10.1.2.0/24"), Ports: []PortRange{tcp(80, 80)}},
		},
		Deny: prefixes("10.1.0.0/16"),
	}.compile()
	gt.Expect(err).NotTo(g.HaveOccurred())

	rule := findRule(t, compiled.rules, "10.1.2.0/24")
	gt.Expect(rule.all).To(g.BeFalse())
	gt.Expect(rule.ports).To(g.ConsistOf(tcp(80, 80)))
}

func TestEgressPolicy_mergesDuplicateAllows(t *testing.T) {
	gt := g.NewWithT(t)

	compiled, err := EgressPolicy{
		Mode: EgressAllowList,
		Allow: []EgressRule{
			{Prefix: netip.MustParsePrefix("192.0.2.1/32"), Ports: []PortRange{tcp(443, 443)}},
			{Prefix: netip.MustParsePrefix("192.0.2.1/32"), Ports: []PortRange{udp(53, 53), tcp(443, 443)}},
		},
	}.compile()
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(findRule(t, compiled.rules, "192.0.2.1/32").ports).To(g.ConsistOf(tcp(443, 443), udp(53, 53)))
}

func TestEgressPolicy_inbound(t *testing.T) {
	gt := g.NewWithT(t)

	compiled, err := EgressPolicy{
		Mode:    EgressAllowList,
		Inbound: []EgressRule{{Prefix: netip.MustParsePrefix("10.0.0.0/24"), Ports: []PortRange{tcp(22, 22)}}},
	}.compile()
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(compiled.inbound).To(g.HaveLen(1))
	gt.Expect(compiled.inbound[0].ports).To(g.ConsistOf(tcp(22, 22)))
}

func TestEgressPolicy_errors(t *testing.T) {
	manyPorts := make([]PortRange, MaxPortRanges+1)
	for i := range manyPorts {
		manyPorts[i] = tcp(uint16(i+1), uint16(i+1))
	}

	tests := []struct {
		name   string
		policy EgressPolicy
		err    error
	}{
		{
			name: "allowed and denied",
			policy: EgressPolicy{
				Mode:  EgressAllowList,
				Allow: []EgressRule{{Prefix: netip.MustParsePrefix("10.0.0.0/8")}},
				Deny:  prefixes("10.0.0.0/8"),
			},
			err: errConflictingRules,
		},
		{
			name:   "prefix with host bits",
			policy: EgressPolicy{Mode: EgressAllowList, Allow: []EgressRule{{Prefix: netip.MustParsePrefix("10.0.0.1/8")}}},
			err:    errInvalidPrefix,
		},
		{
			name: "unknown protocol",
			policy: EgressPolicy{Mode: EgressAllowList, Allow: []EgressRule{{
				Prefix: netip.MustParsePrefix("10.0.0.0/8"), Ports: []PortRange{{Protocol: 1, First: 1, Last: 1}},
			}}},
			err: errInvalidPortRange,
		},
		{
			name: "reversed port range",
			policy: EgressPolicy{Mode: EgressAllowList, Allow: []EgressRule{{
				Prefix: netip.MustParsePrefix("10.0.0.0/8"), Ports: []PortRange{tcp(80, 79)},
			}}},
			err: errInvalidPortRange,
		},
		{
			name: "too many port ranges",
			policy: EgressPolicy{Mode: EgressAllowList, Allow: []EgressRule{{
				Prefix: netip.MustParsePrefix("10.0.0.0/8"), Ports: manyPorts,
			}}},
			err: errTooManyPortRanges,
		},
		{
			name: "inbound without ports",
			policy: EgressPolicy{
				Mode:    EgressAllowList,
				Inbound: []EgressRule{{Prefix: netip.MustParsePrefix("10.0.0.0/24")}},
			},
			err: errInboundNeedsPorts,
		},
		{
			name:   "short gateway MAC",
			policy: EgressPolicy{Mode: EgressAllowList, GatewayMAC: []byte{1, 2, 3}},
			err:    errInvalidMAC,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.policy.compile()
			g.NewWithT(t).Expect(err).To(g.MatchError(tc.err))
		})
	}
}

func TestEgressPolicy_validate(t *testing.T) {
	gt := g.NewWithT(t)

	gt.Expect(EgressPolicy{Mode: EgressInternet}.Validate()).To(g.Succeed())
	gt.Expect(EgressPolicy{Mode: 9}.Validate()).To(g.MatchError(errEgressMode))
}
