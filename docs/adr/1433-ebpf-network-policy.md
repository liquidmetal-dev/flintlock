# 1433. Enforce the network policy of a microVM with eBPF on netkit

- Status: proposed
- Date: 2026-12-04
- Authors: @fire-ant
- Deciders: to be agreed in the ADR Discussion
- ADR Discussion: https://github.com/liquidmetal-dev/flintlock/discussions/1433

## Context

The decision of 2026-10-14 in #1329 is to apply the egress policy of a microVM with nftables rules inside the network namespace of the microVM, which #206 creates. ADR 0205 records that consequence for the `jailer` isolation profile.

Two needs of #1329 are hard to meet with nftables:

- **The policy depends on the source of a packet.** "A microVM cannot reach another microVM" holds only if a guest cannot send from the address of another microVM. A guest that uses DHCP or SLAAC has addresses that flintlock does not know in advance, so the allowed sources must be learned while the microVM runs. nftables has no structured way to report what a guest claims, so the set of allowed sources would need another source and a rebuild of the rule set.
- **State and counters for each microVM.** Each microVM needs its own rules, its own counters for each drop reason (for audit of sandboxes and for support), and changes that do not reload the rules of other microVMs.

#1430, #1431 and #1432 are spikes of an eBPF implementation: an anti-spoofing guard with address learning, an egress program, an instance of the programs for each guest, state pinned in bpffs that survives a restart of the process, and a chained CNI plugin. The review of the spikes raised trade-offs that this ADR decides.

Kernel support of the hypervisors that flintlock runs:

| Hypervisor | Supported host kernels |
| ---------- | ---------------------- |
| Cloud Hypervisor | 6.8 or newer (its README) |
| Firecracker | 5.10, 6.1 and 6.18 (its kernel support policy; 6.18 since v1.16.1) |

netkit (ADR 1434, #1434) is the device that connects the network namespace of a microVM to the host on Linux 6.8 and later. Its eBPF attach points let several programs share a hook in a defined order, with links that a process owns and can pin, and only the host namespace can manage them. A netkit pair can drop all traffic while no program is attached. The e2e tests of flintlock run Firecracker v1.16.1 and Cloud Hypervisor v54.1 on Ubuntu runners.

Common distribution kernels: Ubuntu 24.04 has 6.8 (newer with HWE), Debian 13 and RHEL 10 have 6.12. Ubuntu 22.04 GA (5.15), Debian 12 (6.1) and RHEL 9 (5.14) are older than 6.8.

## Decision

1. **The network policy of a microVM is enforced by eBPF programs attached as `peer` programs to the netkit pair of the microVM** (ADR 1434, #1434). They run on what the microVM sends, before the frame enters the host. The guard, which checks the source of each packet, and the egress policy, which checks its destination, run in one program (ADR 1439, #1439). The policy is not attached to taps, veth pairs or macvtap devices.
2. **The minimum host kernel for the policy is 6.8, the minimum for netkit.** On an older host the policy is not available:
   - flintlockd reports whether the host supports it, as a capability, so that a placement layer such as CAPMVM can choose a host that does;
   - creating a microVM that asks for a policy on a host without support fails. flintlock never runs a microVM without the policy it asked for;
   - microVMs that ask for no policy are not affected.

   There is no fallback to nftables, tcx or tc clsact. One mechanism keeps the behaviour, the tests and the review in one place.
3. **The policy values refine those of #1329, as ADR 1441 (#1441) records.** `none`, `egress` and `egress-allow-list` become the modes `NONE`, `INTERNET` and `ALLOW` of a structured egress policy on the interface, with `NETWORK` for the policy of its network, deny rules, and rules by name. This ADR changes the mechanism.
4. **Replies are stateful before the egress program is enabled.** A reply to a connection that a peer opened passes only if the connection exists, through the conntrack kfuncs of the kernel or a flow table that the `primary` program of the netkit pair fills (ADR to follow). The stateless inbound rules of the spike are not shipped.
5. **The eBPF programs are built in a pinned container** with clang and bpf2go. The generated Go bindings and objects are committed, and `make check-generated` rebuilds them in CI and fails on a difference, as for the other generated code.
6. **License of the eBPF C sources:** `GPL-2.0-only OR MPL-2.0`, so that the kernel accepts the programs as GPL compatible and they can use helpers that are GPL only. The Go code stays MPL-2.0. (Open question for the maintainers: MPL-2.0 only is possible while the programs use no helper that is GPL only.)

## Consequences

- ADR 0205 is amended: the egress policy of #1329 is enforced by eBPF on the netkit pair of the microVM, not by nftables rules in its network namespace. The `jailer` profile still creates the network namespace for each microVM.
- The decision of #1329 is superseded by this ADR.
- Hosts for policy-enforced microVMs need Linux 6.8 or later. With Firecracker that is a 6.18 host; every Cloud Hypervisor host qualifies, because Cloud Hypervisor needs 6.8.
- The e2e tests get a run with a policy for each provider on a host with 6.8 or later. Firecracker is validated on 6.18, which GitHub-hosted runners do not offer, so that run needs a runner or a nested VM with 6.18.
- New issues: the capability report, conntrack for replies, generation in `make generate` and `check-generated`, and the e2e run.
- Where the code lives is decided once the code is accepted, not by this ADR.
