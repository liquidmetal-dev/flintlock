# 1439. The lifecycle of the eBPF state of a microVM

- Status: proposed (draft)
- Date: 2026-12-04
- Authors: @fire-ant
- Deciders: to be agreed in the ADR Discussion
- ADR Discussion: https://github.com/liquidmetal-dev/flintlock/discussions/1439

## Context

The network policy of a microVM (ADR 1433) is a set of eBPF programs and maps on its netkit pair (ADR 1434). flintlockd runs them. The state must outlive a restart of flintlockd, because the microVMs keep running, and a restart or an upgrade must never leave a microVM without its policy.

The spikes #1431 and #1432 load one instance of the programs for each microVM, pin its maps and links in bpffs, and adopt them after a restart. The review found gaps: an adopted microVM keeps the old program after an upgrade; a missing map pin next to a present link pin splits the state; a failure while adopting a running microVM removed its policy; and several windows let traffic pass while the programs were changing.

## Decision

1. **Each microVM has its own instance of the programs, with its own maps.** The programs read their configuration from a fixed key, not from the index of an interface, so the instances do not depend on the network namespace of the microVM. The configuration that does not change while the microVM runs (its tenant ID, segment, MAC and gateway) is read-only data of the instance, set and frozen when the instance is loaded, so that nothing can change it afterwards and tools can read it.
2. **The policy of a microVM is one program for each direction of its netkit pair, not a chain.** The guard and the egress policy run in one `peer` program that ends every packet with pass or drop. The default policy of a netkit pair applies only while no program is attached, and a chain whose last program returns "next" lets the packet pass, so a chain with a missing program would fail open.
3. **The maps and links of an instance are pinned in bpffs** under the pin root of flintlockd, in a directory for each microVM, named by its UID.
4. **After a restart, flintlockd adopts each pinned instance as a whole**: its links and its maps together. If a part is missing or incompatible, it builds a new instance, attaches it before the old one, and removes the old one after: make before break. It never removes the instance of a running microVM to recover from an error.
5. **An upgrade of flintlockd replaces the programs of adopted instances atomically** on their links, when the layout of the maps is unchanged. A change of the layout uses the make-before-break path of point 4.
6. **Changes fail closed.** The netkit pair of a microVM with a policy drops traffic while no program is attached (ADR 1434). A change of the rules never passes traffic that the old or the new policy drops: rules are written so that a deny exists before the allow above it, and removed in the opposite order.
7. **flintlockd reconciles at start**: instances of microVMs that no longer exist are removed, and every microVM with a policy is checked to have its programs attached first on its hook.

## Consequences

- The spikes change: configuration by fixed key, make-before-break adoption, program updates on adoption, the order of rule changes, and no removal on a failed adoption.
- The e2e tests restart and upgrade flintlockd while microVMs run, and check that their traffic stays filtered.
