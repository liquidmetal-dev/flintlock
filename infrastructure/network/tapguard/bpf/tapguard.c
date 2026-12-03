// SPDX-License-Identifier: (GPL-2.0-only OR MPL-2.0)
//
// tapguard: anti-spoofing and address discovery for the host side of a
// microVM tap device.
//
// The program is attached with tcx to the ingress of a tap device. Ingress on
// the host side of a tap is traffic that the guest sends. For each guarded
// interface the program:
//
//   - drops frames whose Ethernet source is not the MAC assigned to the guest;
//   - drops VLAN-tagged frames, because a guest has no reason to tag;
//   - drops frames that only a server or router sends (DHCP server, IPv6
//     router advertisement and redirect);
//   - passes IPv4 and IPv6 traffic only from source addresses that user space
//     has bound to the interface, or from prefixes that the guest routes, plus
//     the small set of unbound traffic that a guest needs to get an address
//     (DHCP client, ARP probe, DAD, RS, MLD);
//   - reports address claims to user space. A claim is a gratuitous ARP, an
//     ARP reply, or an IPv6 neighbour advertisement with a target link-layer
//     address. These are the messages in which a host states that it owns an
//     address;
//   - reports traffic from an unbound source, so that user space can probe
//     the guest for that address.
//
// User space decides which claims become bindings. The program never writes
// the bindings map.

#include <linux/bpf.h>
#include <linux/if_ether.h>
#include <linux/in.h>
#include <linux/in6.h>
#include <linux/ip.h>
#include <linux/ipv6.h>
#include <linux/pkt_cls.h>
#include <linux/udp.h>

#include <bpf/bpf_endian.h>
#include <bpf/bpf_helpers.h>

// tcx verdicts. TCX_NEXT lets later programs on the same hook run.
#define GUARD_NEXT TCX_NEXT
#define GUARD_DROP TCX_DROP

#define MAX_INTERFACES 4096
#define MAX_BINDINGS 65536
#define MAX_ROUTED 16384

// Bits of the routed key in front of the address: ifindex, family and padding.
#define ROUTED_KEY_FIXED_BITS 64
#define NA_MAX_OPTIONS 4
#define IPV6_MAX_EXT_HEADERS 4
#define EVENT_WINDOW_NS 1000000000ULL

#define ETH_ALEN_ 6
#define ARPHRD_ETHER_ 1
#define ARPOP_REQUEST_ 1
#define ARPOP_REPLY_ 2

#define ICMPV6_MLD2_REPORT_ 143
#define ICMPV6_MLD_REPORT_ 131
#define ICMPV6_ROUTER_SOLICIT 133
#define ICMPV6_ROUTER_ADVERT 134
#define ICMPV6_NEIGH_SOLICIT 135
#define ICMPV6_NEIGH_ADVERT 136
#define ICMPV6_REDIRECT 137
#define ND_OPT_TARGET_LL_ADDR 2

#define DHCP4_SERVER_PORT 67
#define DHCP4_CLIENT_PORT 68
#define DHCP6_SERVER_PORT 547

enum guard_family {
	FAMILY_IPV4 = 4,
	FAMILY_IPV6 = 6,
};

enum guard_event_kind {
	EVENT_CLAIM = 1,
	EVENT_UNKNOWN_SOURCE = 2,
};

enum guard_counter {
	COUNTER_PASS = 0,
	COUNTER_DROP_MAC,
	COUNTER_DROP_VLAN,
	COUNTER_DROP_UNBOUND,
	COUNTER_DROP_PROTOCOL,
	COUNTER_DROP_MALFORMED,
	COUNTER_EVENTS_SUPPRESSED,
	COUNTER_EVENTS_LOST,
	COUNTER_MAX,
};

// Configuration for one guarded interface, keyed by ifindex. User space
// creates the entry. The program updates the event window fields.
struct guard_iface {
	__u8 mac[ETH_ALEN_];
	__u16 event_budget; // events per second that the guest can cause
	__u32 window_count;
	__u64 window_start_ns;
};

struct guard_binding_key {
	__u32 ifindex;
	__u8 family;
	__u8 pad[3];
	__u8 addr[16];
};

// Key of the routed trie. The prefix length counts the fixed bits in front of
// the address, so a routed prefix 10.244.1.0/24 has prefixlen 64 + 24.
struct guard_routed_key {
	__u32 prefixlen;
	__u32 ifindex;
	__u8 family;
	__u8 pad[3];
	__u8 addr[16];
};

struct guard_event {
	__u32 ifindex;
	__u8 family;
	__u8 kind;
	__u8 mac[ETH_ALEN_];
	__u8 addr[16];
};

struct guard_counters {
	__u64 values[COUNTER_MAX];
};

struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, MAX_INTERFACES);
	__type(key, __u32);
	__type(value, struct guard_iface);
} iface_configs SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, MAX_BINDINGS);
	__type(key, struct guard_binding_key);
	__type(value, __u8);
} bindings SEC(".maps");

// Prefixes that the guest routes, for example the pod network of a Kubernetes
// node. The guest sends from addresses in them without claiming each address.
struct {
	__uint(type, BPF_MAP_TYPE_LPM_TRIE);
	__uint(max_entries, MAX_ROUTED);
	__uint(map_flags, BPF_F_NO_PREALLOC);
	__type(key, struct guard_routed_key);
	__type(value, __u8);
} routed SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_PERCPU_HASH);
	__uint(max_entries, MAX_INTERFACES);
	__type(key, __u32);
	__type(value, struct guard_counters);
} counters SEC(".maps");

struct {
	__uint(type, BPF_MAP_TYPE_RINGBUF);
	__uint(max_entries, 1 << 20);
} events SEC(".maps");

struct arp_ipv4 {
	__be16 htype;
	__be16 ptype;
	__u8 hlen;
	__u8 plen;
	__be16 oper;
	__u8 sha[ETH_ALEN_];
	__u8 spa[4];
	__u8 tha[ETH_ALEN_];
	__u8 tpa[4];
} __attribute__((packed));

struct icmp6_head {
	__u8 type;
	__u8 code;
	__be16 checksum;
};

static __always_inline void count(__u32 ifindex, enum guard_counter counter)
{
	struct guard_counters *values = bpf_map_lookup_elem(&counters, &ifindex);

	if (values && counter < COUNTER_MAX)
		values->values[counter]++;
}

static __always_inline int drop(__u32 ifindex, enum guard_counter counter)
{
	count(ifindex, counter);

	return GUARD_DROP;
}

static __always_inline int pass(__u32 ifindex)
{
	count(ifindex, COUNTER_PASS);

	return GUARD_NEXT;
}

static __always_inline int mac_equal(const __u8 *a, const __u8 *b)
{
	return a[0] == b[0] && a[1] == b[1] && a[2] == b[2] &&
	       a[3] == b[3] && a[4] == b[4] && a[5] == b[5];
}

static __always_inline int ipv4_equal(const __u8 *a, const __u8 *b)
{
	return a[0] == b[0] && a[1] == b[1] && a[2] == b[2] && a[3] == b[3];
}

static __always_inline int ipv4_is_zero(const __u8 *a)
{
	return (a[0] | a[1] | a[2] | a[3]) == 0;
}

static __always_inline int ipv6_is_zero(const struct in6_addr *a)
{
	return (a->in6_u.u6_addr32[0] | a->in6_u.u6_addr32[1] |
		a->in6_u.u6_addr32[2] | a->in6_u.u6_addr32[3]) == 0;
}

static __always_inline int is_bound(__u32 ifindex, __u8 family, const __u8 *addr, __u32 len)
{
	struct guard_binding_key key;

	__builtin_memset(&key, 0, sizeof(key));
	key.ifindex = ifindex;
	key.family = family;
	if (len == 4)
		__builtin_memcpy(key.addr, addr, 4);
	else
		__builtin_memcpy(key.addr, addr, 16);

	return bpf_map_lookup_elem(&bindings, &key) != NULL;
}

static __always_inline int is_routed(__u32 ifindex, __u8 family, const __u8 *addr, __u32 len)
{
	struct guard_routed_key key;

	__builtin_memset(&key, 0, sizeof(key));
	key.ifindex = ifindex;
	key.family = family;
	if (len == 4) {
		key.prefixlen = ROUTED_KEY_FIXED_BITS + 32;
		__builtin_memcpy(key.addr, addr, 4);
	} else {
		key.prefixlen = ROUTED_KEY_FIXED_BITS + 128;
		__builtin_memcpy(key.addr, addr, 16);
	}

	return bpf_map_lookup_elem(&routed, &key) != NULL;
}

// Limit the events a guest can cause, so that a guest cannot flood user
// space by sending from many source addresses.
static __always_inline int event_allowed(__u32 ifindex, struct guard_iface *iface)
{
	__u64 now = bpf_ktime_get_ns();

	if (now - iface->window_start_ns > EVENT_WINDOW_NS) {
		iface->window_start_ns = now;
		iface->window_count = 0;
	}
	if (iface->window_count >= iface->event_budget) {
		count(ifindex, COUNTER_EVENTS_SUPPRESSED);
		return 0;
	}
	iface->window_count++;

	return 1;
}

static __always_inline void emit(__u32 ifindex, struct guard_iface *iface, __u8 kind,
				 __u8 family, const __u8 *mac, const __u8 *addr, __u32 len)
{
	struct guard_event *event;

	if (!event_allowed(ifindex, iface))
		return;

	event = bpf_ringbuf_reserve(&events, sizeof(*event), 0);
	if (!event) {
		count(ifindex, COUNTER_EVENTS_LOST);
		return;
	}

	__builtin_memset(event, 0, sizeof(*event));
	event->ifindex = ifindex;
	event->family = family;
	event->kind = kind;
	__builtin_memcpy(event->mac, mac, ETH_ALEN_);
	if (len == 4)
		__builtin_memcpy(event->addr, addr, 4);
	else
		__builtin_memcpy(event->addr, addr, 16);

	bpf_ringbuf_submit(event, 0);
}

static __always_inline int handle_arp(struct __sk_buff *skb, __u32 ifindex, struct guard_iface *iface)
{
	struct arp_ipv4 arp;
	__u16 oper;
	int gratuitous;

	if (bpf_skb_load_bytes(skb, sizeof(struct ethhdr), &arp, sizeof(arp)) < 0)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	if (arp.htype != bpf_htons(ARPHRD_ETHER_) || arp.ptype != bpf_htons(ETH_P_IP) ||
	    arp.hlen != ETH_ALEN_ || arp.plen != 4)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	if (!mac_equal(arp.sha, iface->mac))
		return drop(ifindex, COUNTER_DROP_MAC);

	oper = bpf_ntohs(arp.oper);
	if (oper != ARPOP_REQUEST_ && oper != ARPOP_REPLY_)
		return drop(ifindex, COUNTER_DROP_PROTOCOL);

	// An ARP probe (RFC 5227) has no sender address. It claims nothing.
	if (ipv4_is_zero(arp.spa))
		return pass(ifindex);

	// A gratuitous ARP or an ARP reply states that the sender owns the
	// sender address. An ordinary request states nothing about ownership.
	gratuitous = ipv4_equal(arp.spa, arp.tpa);
	if (gratuitous || oper == ARPOP_REPLY_)
		emit(ifindex, iface, EVENT_CLAIM, FAMILY_IPV4, arp.sha, arp.spa, 4);

	// A routed address is routed to the guest anyway, so an ARP message from
	// it tells the segment nothing false.
	if (is_bound(ifindex, FAMILY_IPV4, arp.spa, 4) || is_routed(ifindex, FAMILY_IPV4, arp.spa, 4))
		return pass(ifindex);

	if (!gratuitous && oper == ARPOP_REQUEST_)
		emit(ifindex, iface, EVENT_UNKNOWN_SOURCE, FAMILY_IPV4, iface->mac, arp.spa, 4);

	return drop(ifindex, COUNTER_DROP_UNBOUND);
}

static __always_inline int handle_ipv4(struct __sk_buff *skb, __u32 ifindex, struct guard_iface *iface)
{
	struct iphdr ip;
	struct udphdr udp;
	__u32 l4_offset;
	int is_udp = 0;

	if (bpf_skb_load_bytes(skb, sizeof(struct ethhdr), &ip, sizeof(ip)) < 0)
		return drop(ifindex, COUNTER_DROP_MALFORMED);
	if (ip.version != 4 || ip.ihl < 5)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	l4_offset = sizeof(struct ethhdr) + ((__u32)ip.ihl & 0xF) * 4;
	if (ip.protocol == IPPROTO_UDP &&
	    bpf_skb_load_bytes(skb, l4_offset, &udp, sizeof(udp)) == 0)
		is_udp = 1;

	// The guest is a DHCP client, never a DHCP server.
	if (is_udp && udp.source == bpf_htons(DHCP4_SERVER_PORT))
		return drop(ifindex, COUNTER_DROP_PROTOCOL);

	if (ip.saddr == 0) {
		if (is_udp && udp.source == bpf_htons(DHCP4_CLIENT_PORT) &&
		    udp.dest == bpf_htons(DHCP4_SERVER_PORT))
			return pass(ifindex);

		return drop(ifindex, COUNTER_DROP_UNBOUND);
	}

	if (is_bound(ifindex, FAMILY_IPV4, (__u8 *)&ip.saddr, 4) ||
	    is_routed(ifindex, FAMILY_IPV4, (__u8 *)&ip.saddr, 4))
		return pass(ifindex);

	emit(ifindex, iface, EVENT_UNKNOWN_SOURCE, FAMILY_IPV4, iface->mac, (__u8 *)&ip.saddr, 4);

	return drop(ifindex, COUNTER_DROP_UNBOUND);
}

// Find the target link-layer address option of a neighbour advertisement.
// Returns 1 and fills mac when the option is present.
static __always_inline int na_target_mac(struct __sk_buff *skb, __u32 offset, __u8 *mac)
{
	__u8 option[8];
	int i;

#pragma unroll
	for (i = 0; i < NA_MAX_OPTIONS; i++) {
		if (bpf_skb_load_bytes(skb, offset, option, sizeof(option)) < 0)
			return 0;
		if (option[1] == 0)
			return 0;
		if (option[0] == ND_OPT_TARGET_LL_ADDR) {
			__builtin_memcpy(mac, &option[2], ETH_ALEN_);
			return 1;
		}
		offset += (__u32)option[1] * 8;
	}

	return 0;
}

static __always_inline int handle_ipv6(struct __sk_buff *skb, __u32 ifindex, struct guard_iface *iface)
{
	struct ipv6hdr ip6;
	struct icmp6_head icmp;
	struct udphdr udp;
	__u32 l4_offset = sizeof(struct ethhdr) + sizeof(struct ipv6hdr);
	__u8 next = 0;
	__u8 ext[2];
	int is_icmp = 0;
	int is_na = 0;
	int i;
	int is_udp = 0;

	if (bpf_skb_load_bytes(skb, sizeof(struct ethhdr), &ip6, sizeof(ip6)) < 0)
		return drop(ifindex, COUNTER_DROP_MALFORMED);
	if (ip6.version != 6)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	// Walk the extension headers to the upper-layer header, so that an
	// ICMPv6 or UDP message behind them is checked. MLD reports carry a
	// hop-by-hop options header. Hosts ignore fragmented neighbour discovery
	// messages (RFC 6980), so the walk stops at a fragment header.
	next = ip6.nexthdr;
#pragma unroll
	for (i = 0; i < IPV6_MAX_EXT_HEADERS; i++) {
		if (next != IPPROTO_HOPOPTS && next != IPPROTO_ROUTING && next != IPPROTO_DSTOPTS)
			break;
		if (bpf_skb_load_bytes(skb, l4_offset, ext, sizeof(ext)) < 0)
			return drop(ifindex, COUNTER_DROP_MALFORMED);
		next = ext[0];
		l4_offset += ((__u32)ext[1] + 1) * 8;
	}
	if (next == IPPROTO_HOPOPTS || next == IPPROTO_ROUTING || next == IPPROTO_DSTOPTS)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	if (next == IPPROTO_ICMPV6 &&
	    bpf_skb_load_bytes(skb, l4_offset, &icmp, sizeof(icmp)) == 0)
		is_icmp = 1;
	if (next == IPPROTO_UDP &&
	    bpf_skb_load_bytes(skb, l4_offset, &udp, sizeof(udp)) == 0)
		is_udp = 1;

	// The guest is not a router and not a DHCPv6 server.
	if (is_icmp && (icmp.type == ICMPV6_ROUTER_ADVERT || icmp.type == ICMPV6_REDIRECT))
		return drop(ifindex, COUNTER_DROP_PROTOCOL);
	if (is_udp && udp.source == bpf_htons(DHCP6_SERVER_PORT))
		return drop(ifindex, COUNTER_DROP_PROTOCOL);

	if (is_icmp && icmp.type == ICMPV6_NEIGH_ADVERT) {
		struct in6_addr target;
		__u8 mac[ETH_ALEN_];

		is_na = 1;
		if (bpf_skb_load_bytes(skb, l4_offset + 8, &target, sizeof(target)) < 0)
			return drop(ifindex, COUNTER_DROP_MALFORMED);
		if (na_target_mac(skb, l4_offset + 24, mac)) {
			if (!mac_equal(mac, iface->mac))
				return drop(ifindex, COUNTER_DROP_MAC);
			emit(ifindex, iface, EVENT_CLAIM, FAMILY_IPV6, mac, (__u8 *)&target, 16);
		}

		// An advertisement states that the guest owns the target. Pass it
		// only when the target is bound or routed to the guest, whatever
		// the source is.
		if (!is_bound(ifindex, FAMILY_IPV6, (__u8 *)&target, 16) &&
		    !is_routed(ifindex, FAMILY_IPV6, (__u8 *)&target, 16))
			return drop(ifindex, COUNTER_DROP_UNBOUND);
	}

	if (ipv6_is_zero(&ip6.saddr)) {
		// Duplicate address detection, router solicitation and MLD use the
		// unspecified address before the guest has an address.
		if (is_icmp && (icmp.type == ICMPV6_NEIGH_SOLICIT || icmp.type == ICMPV6_ROUTER_SOLICIT ||
				icmp.type == ICMPV6_MLD2_REPORT_ || icmp.type == ICMPV6_MLD_REPORT_))
			return pass(ifindex);

		return drop(ifindex, COUNTER_DROP_UNBOUND);
	}

	if (is_bound(ifindex, FAMILY_IPV6, (__u8 *)&ip6.saddr, 16) ||
	    is_routed(ifindex, FAMILY_IPV6, (__u8 *)&ip6.saddr, 16))
		return pass(ifindex);

	if (!is_na)
		emit(ifindex, iface, EVENT_UNKNOWN_SOURCE, FAMILY_IPV6, iface->mac, (__u8 *)&ip6.saddr, 16);

	return drop(ifindex, COUNTER_DROP_UNBOUND);
}

SEC("tcx/ingress")
int tap_guard(struct __sk_buff *skb)
{
	__u32 ifindex = skb->ifindex;
	struct guard_iface *iface;
	struct ethhdr eth;

	iface = bpf_map_lookup_elem(&iface_configs, &ifindex);
	if (!iface)
		return GUARD_NEXT;

	// The kernel can move an outer VLAN tag out of the packet data, so check
	// the metadata as well as the EtherType.
	if (skb->vlan_present)
		return drop(ifindex, COUNTER_DROP_VLAN);

	if (bpf_skb_load_bytes(skb, 0, &eth, sizeof(eth)) < 0)
		return drop(ifindex, COUNTER_DROP_MALFORMED);

	if (!mac_equal(eth.h_source, iface->mac))
		return drop(ifindex, COUNTER_DROP_MAC);

	switch (bpf_ntohs(eth.h_proto)) {
	case ETH_P_ARP:
		return handle_arp(skb, ifindex, iface);
	case ETH_P_IP:
		return handle_ipv4(skb, ifindex, iface);
	case ETH_P_IPV6:
		return handle_ipv6(skb, ifindex, iface);
	case ETH_P_8021Q:
	case ETH_P_8021AD:
		return drop(ifindex, COUNTER_DROP_VLAN);
	default:
		return drop(ifindex, COUNTER_DROP_PROTOCOL);
	}
}

char _license[] SEC("license") = "Dual MPL/GPL";
