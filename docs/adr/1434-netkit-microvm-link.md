# 1434. Connect the network namespace of a microVM to the host with netkit

- Status: proposed
- Date: 2026-12-04
- Authors: @fire-ant
- Deciders: to be agreed in the ADR Discussion
- ADR Discussion: https://github.com/liquidmetal-dev/flintlock/discussions/1434

## Context

ADR 0205 gives each microVM its own network namespace under the `jailer` isolation profile (#206). The tap of the microVM is in that namespace, because the Firecracker jailer opens the tap by name inside it. Traffic of the microVM must still reach the host and its network, so a device must cross the boundary between the namespace of the microVM and the host. #206 does not say which.

Options:

- **veth pair:** works on every kernel. A packet that crosses it is queued to the backlog of the other side, which adds latency and CPU cost for each packet.
- **netkit pair:** a device pair for crossing network namespaces, first released in Linux 6.7, built for this purpose (Cilium uses it for pods). Its eBPF programs run as part of transmit, so a program that redirects can send a packet straight to the physical interface without the backlog queue that veth uses. In plain pass-through it behaves much like veth. Both of its modes carry Ethernet frames; L3 mode turns ARP off and gives the device no MAC address. Programs attach to the pair only through its host side, with their own attach points: `peer` programs run on what the far end of the pair transmits, and `primary` programs on what goes towards it. Nothing in the other namespace can see or detach them. A pair can be created with a default policy of drop, which applies while no program is attached.
- **macvtap or ipvlan moved into the namespace:** traffic leaves through the physical interface and skips the host, its routing and its policy. It does not suit hosts that route or filter for tenants.

Inside the namespace, the tap and the end of the pair are joined with tc redirects in both directions, as the tc-redirect-tap CNI plugin does for firecracker-containerd and Kata Containers. The namespace has no IP address, so a compromised VMM has no network of its own if it also runs without `CAP_NET_RAW`.

Host kernels: Cloud Hypervisor supports 6.8 or newer. Firecracker validates 5.10, 6.1 and 6.18. The eBPF network policy attaches to netkit, so it needs 6.8 or later too (see ADR 1433, #1433).

netkit was first released in Linux 6.7, a short release without long-term support. No host kernel that Cloud Hypervisor or Firecracker supports is 6.7, so a requirement of 6.8 for netkit excludes no supported host and avoids the first release of the device.

## Decision

1. **On hosts with Linux 6.8 or later, the network namespace of a microVM is connected to the host with a netkit pair.** The peer is in the namespace of the microVM and the primary is on the host, where the host network connects it. The mode of the pair follows the segment (ADR 1437, #1437): L2 in a bridged segment, where the primary joins a bridge; L3 in a routed segment, where the primary is routed in a VRF. In both, an eBPF program on the tap joins it to the peer.
2. **On older hosts, a veth pair is used the same way.**
3. **flintlockd detects support for netkit when it starts** (by creating a netkit pair in a temporary namespace) and reports it with its capabilities. The device does not change the API or the guest.
4. **The eBPF network policy attaches with the attach points of netkit** (ADR 1433, #1433). The guard and the egress program are `peer` programs on the netkit primary, so they run on what the microVM sends before the frame enters the host, and only the host namespace can manage them. The pair of a microVM with a policy is created with a default policy of drop, so the microVM has no traffic while no program is attached: before the policy is attached, or after a crash before its links are pinned. The default policy applies only while no program is attached: if the last program returns "next", the packet passes. So the policy is one program for each direction, which ends every packet with pass or drop (ADR 1439, #1439). The policy does not need to know the namespace of the microVM.
5. **A veth pair carries no policy.** It connects microVMs on older hosts, which cannot have a policy.

Together with ADR 1433 (#1433):

| Host kernel | Link to the host | eBPF network policy |
| ----------- | ---------------- | ------------------- |
| 6.8 or later | netkit | available |
| older than 6.8 | veth | not available |

For Firecracker this means netkit and the policy on 6.18 hosts, and veth without the policy on 5.10 and 6.1 hosts. Every Cloud Hypervisor host gets netkit and the policy.

## Consequences

- #206 creates, for each microVM: the namespace, the tap in it, the pair (netkit or veth) and the tc redirects, and attaches the primary or the host end to the host network.
- A probe on Linux 7.2 confirmed the points above: a `peer` program sees the primary, a `primary` program can redirect to the tap in the namespace of the microVM, and the default policy of drop covers only a pair with no program.
- The spike on the branch `fire-ant:feat/netkit-spike` builds the routed (L3) layout of ADR 1437 and runs it through flintlockd with Firecracker and Cloud Hypervisor on Linux 7.2: the namespace of each microVM holds its tap and the peer, the VMM starts in that namespace, `peer` and `primary` programs enforce the policy, and the default policy of drop holds while no program is attached. It also builds the L2 layout of a bridged segment, with the primary a port of a bridge and a guard for the MAC, ARP, neighbour discovery, MLD, router messages and DHCP of the guest, through flintlockd with both VMMs, and the guard that learns the addresses of the guest (ADR 1438). Still to check: a host with Linux 6.8 itself.
- The netkit link of a `peer` program names the peer, in the namespace of the microVM, and not the primary that it was attached through. A check of a pinned link compares it with the peer (ADR 1439).
- netkit sets the device of a packet to the other end before its programs run: a `peer` program sees the netkit primary, and a `primary` program sees the peer. A redirect from a `primary` program therefore resolves in the namespace of the microVM, so the path towards the microVM needs no program inside that namespace. The programs read their configuration from a fixed key, not from the index of an interface.
- With netkit, the egress program can later redirect an allowed frame straight to the physical interface, which skips the backlog queue. That is an optimisation, not part of this decision.
- The e2e tests run the `jailer` profile with netkit where the runner supports it, and with veth otherwise.
- #14 is answered by ADR 1440 (#1440): flintlockd runs network providers itself, and no CNI chain is run for each microVM.
- Both kinds of segment join the tap with an eBPF program instead of tc redirects.
