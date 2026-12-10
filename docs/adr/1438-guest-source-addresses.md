# 1438. Which addresses a microVM can send from

- Status: proposed (draft)
- Date: 2026-12-04
- Authors: @fire-ant
- Deciders: to be agreed in the ADR Discussion
- ADR Discussion: https://github.com/liquidmetal-dev/flintlock/discussions/1438

## Context

The guard of the network policy (ADR 1433) passes a frame only from the MAC and the addresses that are bound to the microVM. The spike #1430 binds addresses in two ways: static addresses that flintlock knows, and addresses that it learns while the microVM runs, from gratuitous ARP, ARP replies and IPv6 neighbour advertisements, and from probes of unknown sources. Learning is needed for guests that use DHCP or SLAAC, because the static address is optional in the API of flintlock.

The review of the spike found that learning is not safe between tenants: an unsolicited claim on a shared prefix binds at once, so a guest can take an address that no microVM owns yet, such as the gateway, the DNS server or a peer outside the host, or the address of a microVM that restarts. It also found that special addresses (multicast, loopback, broadcast and the network address of a subnet) were not refused.

## Decision

This ADR applies to bridged (L2) segments. In a routed (L3) segment, the addresses of a microVM are its routes, and nothing is learned (see ADR 1437, #1437).

1. **Static addresses are the default.** The addresses of a microVM come from the API: the static address of the interface, and the shared addresses and routed prefixes of ADR 1436 (#1436). The caller, for example CAPMVM with its IPAM, assigns them.
2. **Learning is opt-in for each interface** and is meant for segments with one tenant, for example a guest that uses DHCP on a network of its own. An interface without learning prefixes learns nothing.
3. **Some addresses are never bound**, statically or by learning: unspecified, loopback, multicast, broadcast, the network and broadcast addresses of a subnet, IPv4-mapped IPv6 addresses, and the infrastructure addresses that flintlock knows for the interface, such as the gateway and the name servers of its static address.
4. **A learned address is bound only after a probe that flintlock sent is answered.** An unsolicited claim starts a probe and does not bind on its own.

## Consequences

- The guard and the Binder of #1430 change: unsolicited claims probe instead of binding, special and infrastructure addresses are refused, and learning needs prefixes on the interface.
- Multi-tenant deployments need IPAM above flintlock. DHCP snooping, which would let learning be used between tenants, is not part of this decision.
- The spike builds this for bridged links (`learn_prefixes` on an interface, `learned_addresses` in `GetNetworkState`). Beyond the decision, it bounds what a guest can make flintlockd do: claims are reported at most 64 a second, at most 4 probes of a guest wait at once, an address is probed again after 5 seconds, and a guest learns at most 16 addresses. The IPv6 probe comes from a link-local address, not from the unspecified address, so that a guest that still checks the address for duplicates does not take the probe for one. The probe shows that the guest holds the address, not that no other host of the segment does. Learned addresses have no lifetime, are kept through a restart of flintlockd, and are learned again after a change of the layout of the pins.
