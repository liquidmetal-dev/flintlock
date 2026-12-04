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
- **netkit pair:** a device pair for crossing network namespaces, in Linux 6.7 and later, built for this purpose (Cilium uses it for pods). Its eBPF programs run as part of transmit, so a program that redirects can send a packet straight to the physical interface without the backlog queue that veth uses. In plain pass-through it behaves much like veth. It has an L2 mode, which keeps Ethernet headers.
- **macvtap or ipvlan moved into the namespace:** traffic leaves through the physical interface and skips the host, its routing and its policy. It does not suit hosts that route or filter for tenants.

Inside the namespace, the tap and the end of the pair are joined with tc redirects in both directions, as the tc-redirect-tap CNI plugin does for firecracker-containerd and Kata Containers. The namespace has no IP address, so a compromised VMM has no network of its own if it also runs without `CAP_NET_RAW`.

Host kernels: Cloud Hypervisor supports 6.8 or newer. Firecracker validates 5.10, 6.1 and 6.18. The eBPF network policy needs 6.6 or later (see ADR 1433, #1433).

## Decision

1. **On hosts with Linux 6.7 or later, the network namespace of a microVM is connected to the host with a netkit pair in L2 mode.** The peer is in the namespace of the microVM and is joined to its tap with tc redirects. The primary is on the host, where the host network (bridge, VRF or routing) connects it.
2. **On older hosts, a veth pair is used the same way.**
3. **flintlockd detects support for netkit when it starts** (by creating a netkit pair in a temporary namespace) and reports it with its capabilities. The device does not change the API or the guest.
4. **The eBPF network policy attaches to the host end of the pair**, the netkit primary or the host end of the veth. It does not need to know the namespace of the microVM.

Together with ADR 1433 (#1433):

| Host kernel | Link to the host | eBPF network policy |
| ----------- | ---------------- | ------------------- |
| 6.7 or later | netkit | available |
| 6.6 | veth | available |
| older than 6.6 | veth | not available |

For Firecracker this means netkit and the policy on 6.18 hosts, and veth without the policy on 5.10 and 6.1 hosts. Every Cloud Hypervisor host gets netkit and the policy.

## Consequences

- #206 creates, for each microVM: the namespace, the tap in it, the pair (netkit or veth) and the tc redirects, and attaches the primary or the host end to the host network.
- Before this is accepted, a spike checks three points on a 6.7+ host with Firecracker and with Cloud Hypervisor: a frame from the tap reaches the ingress hook of the netkit primary, the tc redirects work with a netkit peer in L2 mode, and the anti-spoofing guard learns and probes through it. The same layout with a veth pair is tested in #1432.
- The e2e tests run the `jailer` profile with netkit where the runner supports it, and with veth otherwise.
- With CNI (#14), the same layout is the chain of a microVM: a pair, tc-redirect-tap and, optionally, the policy plugin.
- Later, the tc redirects inside the namespace can be replaced by an eBPF program on the netkit peer. That is not part of this decision.
