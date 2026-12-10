# 1439. The lifecycle of the eBPF state of a microVM

- Status: proposed (draft)
- Date: 2026-12-04
- Authors: @fire-ant
- Deciders: to be agreed in the ADR Discussion
- ADR Discussion: https://github.com/liquidmetal-dev/flintlock/discussions/1439

## Context

The network policy of a microVM (ADR 1433) is a set of eBPF programs and maps on its netkit pair (ADR 1434). flintlockd runs them. The state must outlive a restart of flintlockd, because the microVMs keep running, and a restart or an upgrade must never leave a microVM without its policy.

The spikes #1431 and #1432 load one instance of the programs for each microVM, pin its maps and links in bpffs, and adopt them after a restart. The review found gaps: an adopted microVM keeps the old program after an upgrade; a missing map pin next to a present link pin splits the state; a failure while adopting a running microVM removed its policy; and several windows let traffic pass while the programs were changing.

The spike of the netkit ADRs (branch `fire-ant:feat/netkit-spike`) builds this ADR for the routed and bridged links of microVMs, for Firecracker and Cloud Hypervisor alike: pinning, adoption, upgrades, make-before-break replacement and the sweep at start.

## Decision

1. **Each microVM has its own instance of the programs, with its own maps.** The programs read their configuration from a fixed key, not from the index of an interface, so the instances do not depend on the network namespace of the microVM. The configuration that does not change while the microVM runs (its tenant ID, segment, MAC and gateway) is read-only data of the instance, set and frozen when the instance is loaded, so that nothing can change it afterwards and tools can read it.
2. **The policy of a microVM is one program for each direction of its netkit pair, not a chain.** The guard and the egress policy run in one `peer` program that ends every packet with pass or drop. The default policy of a netkit pair applies only while no program is attached, and a chain whose last program returns "next" lets the packet pass, so a chain with a missing program would fail open.
3. **The maps and links of an instance are pinned in bpffs** under the pin root of flintlockd, in a directory for each microVM, named by its UID. The pin directory records the version of the layout of its maps, so that a new flintlockd knows whether it can adopt an instance and replace its programs.

   The package that builds the links owns how they are pinned: what is pinned and under which names, how an instance is adopted and checked, and how its pins are removed with it. flintlockd owns where and when: the pin root and the directory of each microVM, when an instance is adopted or replaced, and the removal of the pins of microVMs that no longer exist.
4. **After a restart, flintlockd adopts each pinned instance as a whole**: its links and its maps together. If a part is missing or incompatible, it builds a new instance, attaches it before the old one, and removes the old one after: make before break. It never removes the instance of a running microVM to recover from an error. Adoption checks that each link is still attached to its device and hook, and that the devices, routes and maps are what the microVM needs. Pins whose devices are gone, such as after an operator deleted them, are removed, and the instance is built again.
5. **An upgrade of flintlockd replaces the programs of adopted instances atomically** on their links, when the layout of the maps is unchanged. A change of the layout uses the make-before-break path of point 4.
6. **Changes fail closed.** The netkit pair of a microVM with a policy drops traffic while no program is attached (ADR 1434). A change of the rules never passes traffic that the old or the new policy drops: rules are written so that a deny exists before the allow above it, and removed in the opposite order.
7. **flintlockd reconciles at start**: instances of microVMs that no longer exist are removed, and every microVM with a policy is checked to have its programs attached first on its hook.

## Consequences

- The spike does:
  - configuration frozen in read-only data and found by a fixed key, and one program for each direction;
  - pinning in a directory for each microVM, with the layout version pinned last, so that it also marks an instance that is completely pinned;
  - adoption with the checks of point 4, which also compares the frozen configuration with the microVM, and refuses an instance that does not match without removing it;
  - upgrades: the programs of the new version take the place of those that differ, each with an atomic update of its link, keeping the maps;
  - make before break for an instance that is not completely pinned or has another layout: the new programs attach at the head of each hook and are pinned beside the old ones, then take the place of their pins; an adoption ends a replacement that a crash stopped;
  - connection state that lives through a replacement: the new instance loads the pinned flow maps of the old one in place of its own, when the layout of the old one has them as the new version does, so the old and the new programs share the flows through the switch, with no copy. The masquerade of a network does the same with its NAT and port forward maps, and attaches its new program in front of the old one before it detaches it;
  - the sweep at start of the links of microVMs that are not in the repository, only from a list that the repository returned without an error;
  - the order of rule changes.
- The spike does not do yet: pinning the adapter of a chained network, which keeps the addresses and routes it moved from the device in memory.
- A replacement that started with empty flow maps cut connections: on a network that takes replies only, the new instance dropped what the peer of a connection sent until the guest sent on it again, and a guest that waits on the peer never does. Across two builds of flintlockd it cut 13 of 30 such connections. With the flow maps shared, replacements by the new build kept all 16 over four runs of the same e2e. A replacement of a newer layout, whose maps this version may not read, still starts with empty flow maps, as does a build from before the fix. The kernel frees a link whose last pin is gone after a grace period, so an adoption detaches the released links of its programs, and waits for those it cannot open, before it checks the instance.
- The e2e of the spike stops flintlockd under a Firecracker and a Cloud Hypervisor microVM, checks that the guest keeps its traffic while flintlockd is stopped, and that the next flintlockd adopts the link. An e2e across two real builds of flintlockd (layout 10 and 11) has the earlier build create the link, the new one adopt it, the earlier one adopt it back and the new one adopt it again. After each change it checks the kernel rather than the log: a replacement gives new maps but for the shared flow maps, the pin directory holds the pins of that build and nothing else, and each hook runs the program of its pin only. Bridged links, the masquerade and a crash during a replacement are tested within the package, with programs of another version.
- The filter of an uplink (`--uplink-filter`, an XDP program of the host rather than of a microVM) follows the same lifecycle in its own pin directory, `_filter-UPLINK`, with its own layout version: it keeps filtering while flintlockd is stopped, the next flintlockd adopts it and replaces its program in place, and a start without the flag for the uplink removes it. Changes to its blocklist add new prefixes before they delete stale ones. It refuses an uplink with an XDP program of another owner rather than take its place.
- Privileges: the e2e suite passes with flintlockd, and the VMMs and virtiofsd that inherit its bounding set, under CAP_SYS_ADMIN, CAP_NET_ADMIN, CAP_NET_RAW, CAP_BPF and CAP_SETGID, plus CAP_SYS_CHROOT, CAP_SETPCAP and the seven default capabilities of virtiofsd on a host with virtiofs volumes, with NoNewPrivileges; flintlock-metrics needs no capability to read the pins as root (since Linux 5.19 unprivileged_bpf_disabled only gates program loads and map creation). Signing the programs is not possible yet: the kernel checks a signature of a light-skeleton loader, which cilium/ebpf cannot load.
