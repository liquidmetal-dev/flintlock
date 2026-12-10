# 1437. Routed (L3) links for microVMs

- Status: proposed (draft)
- Date: 2026-12-04
- Authors: @fire-ant
- Deciders: to be agreed in the ADR Discussion
- ADR Discussion: https://github.com/liquidmetal-dev/flintlock/discussions/1437

## Context

ADR 1434 (#1434) connects the network namespace of a microVM to the host with a netkit pair in L2 mode: the pair carries Ethernet frames, and its host end joins a bridge or a VRF of the host. The microVMs on a bridge then share a broadcast domain. The review of the spikes #1430 to #1432 found several ways a guest can use that domain: broadcast and multicast frames that bypass a check of the gateway MAC, a rogue MLD querier, ARP and neighbour discovery towards other guests, and DHCP traffic. The anti-spoofing guard checks MAC addresses, ARP, neighbour advertisements, DHCP servers and VLAN tags for this reason, and learns addresses from ARP and neighbour discovery.

Virtual IPs in L2 mode move by gratuitous ARP, for example with kube-vip in ARP mode. That works only within one L2 domain. ADR 1436 (#1436) therefore adds shared addresses, which several microVMs of a group may send from.

A netkit pair also has an L3 mode. It carries IP packets with no Ethernet header and no ARP, and the host reaches the microVM through a route to its netkit primary. Hosts that serve tenants across racks usually route: a VRF for each tenant on each host, and a fabric with BGP and EVPN between hosts.

## Decision

1. **A segment is either bridged (L2) or routed (L3)**, set where the segment is configured. Bridged segments keep ADR 1434 as it is. This ADR defines routed segments.
2. **In a routed segment, the netkit pair of a microVM is in L3 mode.** The microVM is a point-to-point routed link, and the host is its only neighbour. The guest still sees an Ethernet interface (virtio-net), so an eBPF program on the tap adapts between the two:
   - netkit carries Ethernet frames in L3 mode too, so nothing is removed or added: the program sets the destination MAC of a frame from the guest to the address of the primary, which is all zero in L3 mode, and redirects it to the netkit peer. On the way back, a `primary` program on the pair writes the MAC of the guest and of the gateway and redirects the frame to the tap;
   - it answers ARP and neighbour solicitation for the gateway address of the link, a link-local address that is the same for every microVM;
   - it drops every other frame that is not IP: broadcast, multicast other than what neighbour discovery needs, and DHCP to anyone but the link.

   The gateway of a segment is an IPv4 address in the prefix of its guests, such as 10.100.1.1/24, where the segment is configured. The guest has its address (see ADR 1438, #1438) with that prefix, an ordinary default route through the gateway, and the MTU of the segment, such as the MTU of the overlay between hosts, on its interface: a configuration that the network tool of every distribution handles. The program answers ARP for every address of the prefix but the sources of the guest with the MAC of the gateway, so the guest sends all its traffic to the host, also for other guests of the prefix, and never sees another host at L2; a probe of the guest for a conflict on its own address goes unanswered. The program also answers DHCP of its guest, and only its guest, with that address, prefix, gateway, DNS servers and MTU, so a guest can configure itself. flintlockd also writes the configuration in the network-config of cloud-init (ADR 1440). An IPv4 guest needs the gateway: flintlockd refuses one on a segment configured without it, so a segment without a gateway takes IPv6 guests only. IPv6 uses `fe80::1`, which is on the link without a prefix, and no DHCP.

   The network namespace of the microVM holds no IP configuration, so a compromised VMM still has no network of its own.
3. **The addresses of a microVM are host routes.** flintlock adds a route in the VRF of the segment, through the netkit primary, for each static address, shared address and routed prefix of the microVM, and removes it with the microVM. A routing agent on the host announces these routes to the fabric.
4. **Virtual IPs are routes.** A virtual IP of a group is a route to the primary of the active microVM, or a route with several next hops to all of them. It moves by a change of the route, which the guest announces over BGP (for example kube-vip in BGP mode), or which the layer above flintlock sets through an update of the policy. kube-vip in ARP mode is not supported in a routed segment.
5. **Anti-spoofing follows the same list as the routes.** The guard on the netkit pair passes a packet only from the allowed sources of the microVM: its static addresses, its shared addresses and its routed prefixes, which are the list from which flintlock installs its routes (point 3). A lookup in the routing table is not used: a virtual IP held by several microVMs routes to only one of them, so a strict reverse-path check drops the others. The checks of MAC addresses, ARP, neighbour advertisements, DHCP servers and VLAN tags are not needed, because no frame of the guest reaches another guest at L2. There are no bindings to learn.
6. **The egress policy (ADR 1433) is unchanged.** It runs after the guard on the same hook.
7. **The `peer` program marks every packet it passes with the tenant ID of the microVM**, in a range of bits of `skb->mark` that flintlock reserves and documents. netkit clears the mark before the program runs when the peer is in another network namespace, so a microVM cannot set or forge it. The host can use the mark: routing can select the table of the segment by mark, and conntrack, tc and a program on the uplink of the fabric can match on it. The other bits of the mark stay free for other tools.

## Consequences

- Routed segments remove, by design, the findings of the review that come from a shared broadcast domain. The guard of a routed segment is smaller than that of a bridged one.
- Virtual IPs work across racks, because the fabric carries the routes.
- Clusters that mix microVMs and bare-metal machines work when the bare-metal machines are on the routed fabric, for example announcing their own routes over BGP. A bare-metal machine on a flat L2 network with the microVMs needs a bridged segment, or a host that routes for it.
- flintlock manages host routes in the VRF of a segment. The VRF itself, and the routing agent that announces routes, stay outside flintlock (see ADR 1436, #1436).
- ADR 1438 (#1438) applies to bridged segments. In a routed segment, the addresses of a microVM are exactly its routes, and nothing is learned.
- The spike on the branch `fire-ant:feat/netkit-spike` builds this ADR as the Go package `chaindrive`, and its tests cover: a netkit pair in L3 mode, the adapter on the tap, the source check of point 5 against the list of the microVM, a virtual IP that moves between two microVMs by a route change, and the tenant mark reaching the routing of the host. Through the routed provider of flintlockd (ADR 1440), Firecracker and Cloud Hypervisor microVMs boot on routed links on Linux 7.2, take their address and route from cloud-init, and answer from the VRF of their segment; across two hosts, FRR announces their routes over EVPN.
- A link-local IPv4 gateway outside the prefix of the guest, as the spike first used, needs an on-link route in the guest, which not every network tool configures: with cloud-init 26.2, systemd-networkd, ifupdown and ifupdown-ng install no default route, and NetworkManager from sysconfig files loses its MTU. The configuration with the gateway in the prefix of the guest is configured by netplan, systemd-networkd, ifupdown, NetworkManager, NetworkManager from sysconfig files and ifupdown-ng, as the renderer matrix of the spike shows. flintlockd refuses that configuration for a new IPv4 guest, and keeps it only for a link recorded before, which it adopts as it is.
- urunc, a container runtime for unikernels and microVMs, meets the same problem in its work on netkit L3 ([urunc-dev/urunc#365](https://github.com/urunc-dev/urunc/issues/365), open in December 2026). A Cilium pod interface in L3 mode has an all-zero MAC and a /32 address. The approach proposed there synthesizes a MAC and a `169.254.1.1` gateway on the tap. It reaches the network with Solo5, QEMU and Firecracker guests, but not with a Linux guest that takes its address from the `ip=` kernel parameter: the kernel reads a /32 netmask as no netmask, and falls back to a classful prefix. A gateway in the prefix of the guest avoids both that and the on-link route.
- The gateway address answers ARP but not pings.
- Tenant identity is visible with the standard tools of the host: the VRF of the netkit primary, its default policy, the netkit links of its programs, and the mark of its packets.
