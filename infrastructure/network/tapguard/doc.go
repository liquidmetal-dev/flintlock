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
// The program must be built with clang. Run hack/scripts/generate-tapguard.sh to
// regenerate the Go bindings and the object files.
package tapguard

//go:generate go run github.com/cilium/ebpf/cmd/bpf2go@v0.22.0 -go-package tapguard -target bpfel -type guard_iface -type guard_binding_key -type guard_counters -cc clang -cflags "-O2 -g -Wall -Werror -I$BPF_INCLUDE" tapguard bpf/tapguard.c
