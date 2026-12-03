// SPDX-License-Identifier: (GPL-2.0-only OR MPL-2.0)
//
// egress: the egress policy of a microVM, on the host side of its tap device.
//
// The program is attached with tcx to the ingress of a tap device, after the
// tap guard. Ingress on the host side of a tap is traffic that the guest
// sends, and the guard has already checked its source MAC and address. For
// each interface with a policy the program:
//
//   - drops everything in mode none;
//   - drops unicast frames that are not addressed to the gateway MAC, when
//     the policy names one, so that the guest cannot send to its neighbours
//     on the bridge directly;
//   - passes the traffic that a guest needs to keep its addresses: ARP, IPv6
//     neighbour discovery and MLD to link-local and link-scope multicast
//     destinations, and DHCP client messages to the broadcast or DHCPv6
//     multicast address;
//   - looks up the destination in a longest-prefix-match trie of rules for the
//     interface. The most specific prefix decides: allow (optionally for some
//     ports only), deny, or block;
//   - passes a packet that a deny would drop when it comes from the port of
//     a service of the guest and goes to a peer that may connect to that
//     service (inbound rules), unless it opens a TCP connection. A block is
//     not overridden.
//
// User space writes all rules. A packet with no matching rule is dropped.

#include <linux/bpf.h>
#include <linux/if_ether.h>
#include <linux/in.h>
#include <linux/in6.h>
#include <linux/ip.h>
#include <linux/ipv6.h>
#include <linux/pkt_cls.h>

#include <bpf/bpf_endian.h>
#include <bpf/bpf_helpers.h>

#define EGRESS_NEXT TCX_NEXT
#define EGRESS_DROP TCX_DROP

#define MAX_INTERFACES 4096
#define MAX_RULES 65536
#define MAX_PORT_RANGES 8
#define IPV6_MAX_EXT_HEADERS 4

#define ETH_ALEN_ 6

// Bits of the rule key in front of the address: ifindex, family and padding.
#define RULE_KEY_FIXED_BITS 64

#define ICMPV6_MLD_QUERY_ 130
#define ICMPV6_MLD_REPORT_ 131
#define ICMPV6_MLD_DONE_ 132
#define ICMPV6_ROUTER_SOLICIT 133
#define ICMPV6_NEIGH_SOLICIT 135
#define ICMPV6_NEIGH_ADVERT 136
#define ICMPV6_MLD2_REPORT_ 143

#define DHCP4_SERVER_PORT 67
#define DHCP4_CLIENT_PORT 68
#define DHCP6_CLIENT_PORT 546
#define DHCP6_SERVER_PORT 547

#define IP_OFFSET_MASK 0x1fff
#define IPV6_FRAG_OFFSET_MASK 0xfff8

enum egress_family {
	FAMILY_IPV4 = 4,
	FAMILY_IPV6 = 6,
};

enum egress_mode {
	MODE_NONE = 1,
	MODE_FILTER = 2,
};

enum egress_action {
	ACTION_DENY = 0,  // drop, unless the packet is a reply to an inbound peer
	ACTION_ALLOW = 1, // pass, for the port ranges of the rule if it has any
	ACTION_BLOCK = 2, // drop, always
};

enum egress_counter {
	COUNTER_PASS = 0,
	COUNTER_PASS_CONTROL,
	COUNTER_PASS_REPLY,
	COUNTER_DROP_NONE,
	COUNTER_DROP_GATEWAY,
	COUNTER_DROP_DENIED,
	COUNTER_DROP_BLOCKED,
	COUNTER_DROP_PORT,
	COUNTER_DROP_FRAGMENT,
	COUNTER_DROP_PROTOCOL,
	COUNTER_DROP_MALFORMED,
	COUNTER_MAX,
};

struct egress_iface {
	__u8 mode;
	__u8 has_gateway;
	__u8 gateway_mac[ETH_ALEN_];
};

// Key of the rule tries. The prefix length counts the fixed bits in front of
// the address, so a rule for 10.0.0.0/8 has prefixlen 64 + 8.
struct egress_rule_key {
	__u32 prefixlen;
	__u32 ifindex;
	__u8 family;
	__u8 pad[3];
	__u8 addr[16];
};

struct egress_port_range {
	__u8 protocol;
	__u8 pad;
	__u16 first; // host byte order
	__u16 last;
};

// A rule with no port ranges applies to all traffic.
struct egress_rule {
	__u8 action;
	__u8 nports;
	__u8 pad[2];
	struct egress_port_range ports[MAX_PORT_RANGES];
};

struct egress_counter_values {
	__u64 values[COUNTER_MAX];
};

struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, MAX_INTERFACES);
	__type(key, __u32);
	__type(value, struct egress_iface);
} egress_ifaces SEC(".maps");

// Destination rules.
struct {
	__uint(type, BPF_MAP_TYPE_LPM_TRIE);
	__uint(max_entries, MAX_RULES);
	__uint(map_flags, BPF_F_NO_PREALLOC);
	__type(key, struct egress_rule_key);
	__type(value, struct egress_rule);
} egress_rules SEC(".maps");

// Peers that may connect to services of the guest. The port ranges are the
// source ports of the guest.
struct {
	__uint(type, BPF_MAP_TYPE_LPM_TRIE);
	__uint(max_entries, MAX_RULES);
	__uint(map_flags, BPF_F_NO_PREALLOC);
	__type(key, struct egress_rule_key);
	__type(value, struct egress_rule);
} inbound_rules SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_PERCPU_HASH);
	__uint(max_entries, MAX_INTERFACES);
	__type(key, __u32);
	__type(value, struct egress_counter_values);
} egress_counters SEC(".maps");

// What the program needs to know about an IP packet.
struct flow {
	__u8 family;
	__u8 protocol;
	__u8 has_ports;
	__u8 fragment; // a fragment without the upper-layer header
	__u8 syn_only; // a TCP SYN without ACK: the start of a connection
	__u8 pad;
	__u16 source;  // host byte order
	__u16 dest;
	__u8 daddr[16];
};

struct ports {
	__be16 source;
	__be16 dest;
};

#define TCP_FLAGS_OFFSET 13
#define TCP_FLAG_SYN 0x02
#define TCP_FLAG_ACK 0x10

static __always_inline void count(__u32 ifindex, enum egress_counter counter)
{
	struct egress_counter_values *values = bpf_map_lookup_elem(&egress_counters, &ifindex);

	if (values && counter < COUNTER_MAX)
		values->values[counter]++;
}

static __always_inline int drop(__u32 ifindex, enum egress_counter counter)
{
	count(ifindex, counter);

	return EGRESS_DROP;
}

static __always_inline int pass(__u32 ifindex, enum egress_counter counter)
{
	count(ifindex, counter);

	return EGRESS_NEXT;
}

static __always_inline int mac_equal(const __u8 *a, const __u8 *b)
{
	return a[0] == b[0] && a[1] == b[1] && a[2] == b[2] &&
	       a[3] == b[3] && a[4] == b[4] && a[5] == b[5];
}

static __always_inline struct egress_rule *lookup(void *trie, __u32 ifindex, struct flow *flow)
{
	struct egress_rule_key key;

	__builtin_memset(&key, 0, sizeof(key));
	key.ifindex = ifindex;
	key.family = flow->family;
	if (flow->family == FAMILY_IPV4) {
		key.prefixlen = RULE_KEY_FIXED_BITS + 32;
		__builtin_memcpy(key.addr, flow->daddr, 4);
	} else {
		key.prefixlen = RULE_KEY_FIXED_BITS + 128;
		__builtin_memcpy(key.addr, flow->daddr, 16);
	}

	return bpf_map_lookup_elem(trie, &key);
}

static __always_inline int port_allowed(const struct egress_rule *rule, __u8 protocol, __u16 port)
{
	int i;

#pragma unroll
	for (i = 0; i < MAX_PORT_RANGES; i++) {
		if (i >= rule->nports)
			break;
		if (rule->ports[i].protocol == protocol &&
		    port >= rule->ports[i].first && port <= rule->ports[i].last)
			return 1;
	}

	return 0;
}

// Apply the rules of the interface to a packet to flow->daddr.
static __always_inline int decide(__u32 ifindex, struct flow *flow)
{
	enum egress_counter reason = COUNTER_DROP_DENIED;
	struct egress_rule *rule;
	struct egress_rule *inbound;

	rule = lookup(&egress_rules, ifindex, flow);
	if (!rule)
		return drop(ifindex, COUNTER_DROP_DENIED);

	if (rule->action == ACTION_BLOCK)
		return drop(ifindex, COUNTER_DROP_BLOCKED);

	if (rule->action == ACTION_ALLOW) {
		if (rule->nports == 0)
			return pass(ifindex, COUNTER_PASS);
		// The ports of a later fragment are unknown.
		if (flow->fragment)
			return drop(ifindex, COUNTER_DROP_FRAGMENT);
		if (flow->has_ports && port_allowed(rule, flow->protocol, flow->dest))
			return pass(ifindex, COUNTER_PASS);
		reason = COUNTER_DROP_PORT;
	}

	// A reply from a service of the guest to a peer that may connect to it.
	// The peer is the destination and the service port is the source port.
	// A service replies; it does not open a TCP connection.
	if (flow->has_ports && !flow->fragment && !flow->syn_only) {
		inbound = lookup(&inbound_rules, ifindex, flow);
		if (inbound && inbound->action == ACTION_ALLOW &&
		    port_allowed(inbound, flow->protocol, flow->source))
			return pass(ifindex, COUNTER_PASS_REPLY);
	}

	return drop(ifindex, reason);
}

static __always_inline int load_ports(struct __sk_buff *skb, __u32 offset, struct flow *flow)
{
	struct ports ports;
	__u8 flags;

	if (flow->protocol != IPPROTO_TCP && flow->protocol != IPPROTO_UDP)
		return 0;
	if (bpf_skb_load_bytes(skb, offset, &ports, sizeof(ports)) < 0)
		return -1;

	if (flow->protocol == IPPROTO_TCP) {
		if (bpf_skb_load_bytes(skb, offset + TCP_FLAGS_OFFSET, &flags, sizeof(flags)) < 0)
			return -1;
		flow->syn_only = (flags & (TCP_FLAG_SYN | TCP_FLAG_ACK)) == TCP_FLAG_SYN;
	}

	flow->has_ports = 1;
	flow->source = bpf_ntohs(ports.source);
	flow->dest = bpf_ntohs(ports.dest);

	return 0;
}

static __always_inline int handle_ipv4(struct __sk_buff *skb, __u32 ifindex)
{
	struct flow flow;
	struct iphdr ip;

	__builtin_memset(&flow, 0, sizeof(flow));

	if (bpf_skb_load_bytes(skb, sizeof(struct ethhdr), &ip, sizeof(ip)) < 0)
		return drop(ifindex, COUNTER_DROP_MALFORMED);
	if (ip.version != 4 || ip.ihl < 5)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	flow.family = FAMILY_IPV4;
	flow.protocol = ip.protocol;
	__builtin_memcpy(flow.daddr, &ip.daddr, 4);

	if (bpf_ntohs(ip.frag_off) & IP_OFFSET_MASK)
		flow.fragment = 1;
	else if (load_ports(skb, sizeof(struct ethhdr) + ((__u32)ip.ihl & 0xF) * 4, &flow) < 0)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	// DHCP discover, request and rebind go to the broadcast address. A
	// unicast renewal goes to the server, which needs an allow rule.
	if (flow.has_ports && flow.protocol == IPPROTO_UDP &&
	    flow.source == DHCP4_CLIENT_PORT && flow.dest == DHCP4_SERVER_PORT &&
	    ip.daddr == 0xffffffff)
		return pass(ifindex, COUNTER_PASS_CONTROL);

	return decide(ifindex, &flow);
}

// Link-local unicast (fe80::/10) or link-scope multicast (ff02::/16). Packets
// to these destinations are not forwarded by a router.
static __always_inline int ipv6_link_scope(const __u8 *addr)
{
	return (addr[0] == 0xfe && (addr[1] & 0xc0) == 0x80) ||
	       (addr[0] == 0xff && (addr[1] & 0x0f) == 0x02);
}

static __always_inline int ipv6_is_dhcp6_servers(const __u8 *addr)
{
	// ff02::1:2, All_DHCP_Relay_Agents_and_Servers.
	return addr[0] == 0xff && addr[1] == 0x02 &&
	       (addr[2] | addr[3] | addr[4] | addr[5] | addr[6] | addr[7] |
		addr[8] | addr[9] | addr[10] | addr[11] | addr[12] | addr[14]) == 0 &&
	       addr[13] == 0x01 && addr[15] == 0x02;
}

static __always_inline int ipv6_control(__u8 type)
{
	return type == ICMPV6_ROUTER_SOLICIT || type == ICMPV6_NEIGH_SOLICIT ||
	       type == ICMPV6_NEIGH_ADVERT || type == ICMPV6_MLD_QUERY_ ||
	       type == ICMPV6_MLD_REPORT_ || type == ICMPV6_MLD_DONE_ ||
	       type == ICMPV6_MLD2_REPORT_;
}

static __always_inline int handle_ipv6(struct __sk_buff *skb, __u32 ifindex)
{
	__u32 offset = sizeof(struct ethhdr) + sizeof(struct ipv6hdr);
	struct ipv6hdr ip6;
	struct flow flow;
	__u8 ext[4];
	__u8 next;
	__u8 icmp_type;
	int i;

	__builtin_memset(&flow, 0, sizeof(flow));

	if (bpf_skb_load_bytes(skb, sizeof(struct ethhdr), &ip6, sizeof(ip6)) < 0)
		return drop(ifindex, COUNTER_DROP_MALFORMED);
	if (ip6.version != 6)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	flow.family = FAMILY_IPV6;
	__builtin_memcpy(flow.daddr, &ip6.daddr, 16);

	// Walk the extension headers to the upper-layer header. A fragment
	// header with a non-zero offset ends the walk: the upper-layer header
	// is in the first fragment.
	next = ip6.nexthdr;
#pragma unroll
	for (i = 0; i < IPV6_MAX_EXT_HEADERS; i++) {
		if (next != IPPROTO_HOPOPTS && next != IPPROTO_ROUTING &&
		    next != IPPROTO_DSTOPTS && next != IPPROTO_FRAGMENT)
			break;
		if (bpf_skb_load_bytes(skb, offset, ext, sizeof(ext)) < 0)
			return drop(ifindex, COUNTER_DROP_MALFORMED);
		if (next == IPPROTO_FRAGMENT) {
			next = ext[0];
			offset += 8;
			if ((((__u16)ext[2] << 8) | ext[3]) & IPV6_FRAG_OFFSET_MASK) {
				flow.fragment = 1;
				break;
			}
		} else {
			next = ext[0];
			offset += ((__u32)ext[1] + 1) * 8;
		}
	}
	if (!flow.fragment && (next == IPPROTO_HOPOPTS || next == IPPROTO_ROUTING ||
			       next == IPPROTO_DSTOPTS || next == IPPROTO_FRAGMENT))
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	flow.protocol = next;
	if (flow.fragment)
		return decide(ifindex, &flow);

	if (next == IPPROTO_ICMPV6) {
		if (bpf_skb_load_bytes(skb, offset, &icmp_type, sizeof(icmp_type)) < 0)
			return drop(ifindex, COUNTER_DROP_MALFORMED);
		// Neighbour discovery and MLD stay on the link.
		if (ipv6_control(icmp_type) && ipv6_link_scope(flow.daddr))
			return pass(ifindex, COUNTER_PASS_CONTROL);
	}

	if (load_ports(skb, offset, &flow) < 0)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	if (flow.has_ports && flow.protocol == IPPROTO_UDP &&
	    flow.source == DHCP6_CLIENT_PORT && flow.dest == DHCP6_SERVER_PORT &&
	    ipv6_is_dhcp6_servers(flow.daddr))
		return pass(ifindex, COUNTER_PASS_CONTROL);

	return decide(ifindex, &flow);
}

SEC("tcx/ingress")
int tap_egress(struct __sk_buff *skb)
{
	__u32 ifindex = skb->ifindex;
	struct egress_iface *iface;
	struct ethhdr eth;

	iface = bpf_map_lookup_elem(&egress_ifaces, &ifindex);
	if (!iface)
		return EGRESS_NEXT;

	if (iface->mode != MODE_FILTER)
		return drop(ifindex, COUNTER_DROP_NONE);

	if (skb->vlan_present)
		return drop(ifindex, COUNTER_DROP_PROTOCOL);

	if (bpf_skb_load_bytes(skb, 0, &eth, sizeof(eth)) < 0)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	// Unicast frames go to the gateway only. Broadcast and multicast frames
	// have the low bit of the first octet set.
	if (iface->has_gateway && !(eth.h_dest[0] & 1) && !mac_equal(eth.h_dest, iface->gateway_mac))
		return drop(ifindex, COUNTER_DROP_GATEWAY);

	switch (bpf_ntohs(eth.h_proto)) {
	case ETH_P_ARP:
		return pass(ifindex, COUNTER_PASS_CONTROL);
	case ETH_P_IP:
		return handle_ipv4(skb, ifindex);
	case ETH_P_IPV6:
		return handle_ipv6(skb, ifindex);
	default:
		return drop(ifindex, COUNTER_DROP_PROTOCOL);
	}
}

char _license[] SEC("license") = "Dual MPL/GPL";
