// Package tapguard stops a microVM guest from using MAC or IP addresses that
// were not assigned to it, and discovers the addresses that a guest uses.
//
// An eBPF program on the tcx ingress hook of the host tap device checks each
// frame that the guest sends:
//
//   - the Ethernet source must be the MAC address assigned to the guest;
//   - the IPv4 or IPv6 source must be bound to the interface;
//   - VLAN tags and server or router traffic (DHCP server, IPv6 router
//     advertisement and redirect) are dropped.
//
// A guest that uses DHCP or SLAAC has addresses that flintlock does not know
// in advance. The program reports the messages in which the guest states that
// it owns an address: gratuitous ARP, ARP replies, and IPv6 neighbour
// advertisements with a target link-layer address. The Binder decides if a
// claim becomes a binding. It accepts a claim only when the address is inside
// the prefixes of the interface, is not bound to another interface, and the
// interface has fewer bindings than its limit.
//
// When the guest sends from a source that is not bound, the program drops the
// packet and reports the source. The Binder then probes the guest for that
// address with an ARP request or a neighbour solicitation. The reply is a
// claim. The Binder probes learned addresses at intervals and removes a
// binding when the guest stops replying.
//
// When flintlock or the layer above it assigns the addresses of a guest, for
// example for short-lived sandboxes, give the Policy static addresses and no
// prefixes. Learning is then off and the static addresses pass from the first
// packet. Pause the Binder for an interface while its microVM is paused, so
// that learned addresses do not expire. The Binder counts its decisions for
// each interface (see Stats), and the program counts its verdicts (see
// Guard.Counters).
//
// A guest that routes, such as a Kubernetes node whose pod network or load
// balancer addresses the host routes to it, sends from addresses it never
// claims. Give its Policy the routed prefixes, the same prefixes that the host
// routes to it, and the guard passes sources in them.
//
// The guard also works on a macvtap device, which Cloud Hypervisor can use
// instead of a tap. The frames of the guest leave a macvtap device through its
// egress hook, so set InterfaceConfig.Device to DeviceMacvtap.
//
// A second program, Egress, applies the egress policy of a microVM on the
// same hook, after the guard. The guard checks the source of a packet and the
// egress program checks its destination: EgressNone drops everything,
// EgressInternet passes public destinations only, and EgressAllowList passes
// only the destinations and ports of its allow rules. Inbound rules let
// replies of services in the guest reach the peers that may connect to them.
// Set EgressPolicy.GatewayMAC so that the guest cannot send unicast frames to
// its neighbours on the bridge. On a macvtap device, attach both programs
// with DeviceMacvtap.
//
// The programs must be built with clang. Run hack/scripts/generate-tapguard.sh to
// regenerate the Go bindings and the object files.
package tapguard

//go:generate go run github.com/cilium/ebpf/cmd/bpf2go@v0.22.0 -go-package tapguard -target bpfel -type guard_iface -type guard_binding_key -type guard_counters -type guard_routed_key -cc clang -cflags "-O2 -g -Wall -Werror -I$BPF_INCLUDE" tapguard bpf/tapguard.c
//go:generate go run github.com/cilium/ebpf/cmd/bpf2go@v0.22.0 -go-package tapguard -target bpfel -type egress_iface -type egress_rule_key -type egress_rule -type egress_counter_values -cc clang -cflags "-O2 -g -Wall -Werror -I$BPF_INCLUDE" egress bpf/egress.c
