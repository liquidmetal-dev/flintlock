# 1436. The tenancy primitives of flintlock and the scope of the host network

- Status: proposed (draft)
- Date: 2026-12-04
- Authors: @fire-ant
- Deciders: to be agreed in the ADR Discussion
- ADR Discussion: https://github.com/liquidmetal-dev/flintlock/discussions/1436

## Context

flintlock is a host for microVMs of one host (ADR 1325). Its microVMs can belong to different tenants, for example the control planes of Kubernetes clusters of different tenants, with worker nodes of the same clusters on other hosts.

Hosts that serve tenants usually keep each tenant in its own address space, with a VRF or a bridge for each tenant on each host, and connect the hosts with a routed fabric (for example BGP with EVPN). Tenants then use the same addresses, for example clusters built from one template. The nodes of a cluster share virtual IPs, and nodes route prefixes of their own, such as the pod network or load balancer addresses, which the host learns from them over BGP.

The spike #1431 added primitives for this to the network policy (ADR 1433): segments, groups, shared addresses and routed prefixes. The review of the spikes noted that BGP, virtual IPs and VRFs reach past a tool for one host.

## Decision

1. **flintlock provides the primitives of one host, and the network outside the host is not part of flintlock.** The network interface of a microVM gets these optional fields, under the rules of ADR 0241:
   - `segment`: the address space of the tenant. flintlock attaches the netkit primary of the microVM (ADR 1434) to the VRF or the bridge of that name on the host, and checks that addresses are unique only within a segment. The VRF or bridge must exist; flintlock does not create it. A segment is bridged (L2) or routed (L3); see ADR 1437 (#1437).
   - `group`: the microVMs that can share addresses and routed prefixes, for example one cluster.
   - `shared_addresses`: addresses that every microVM of the group can send from at the same time, for virtual IPs. In a bridged segment they move by gratuitous ARP; in a routed segment they are routes that move between the microVMs.
   - `routed_prefixes`: prefixes that the microVM routes and can send from.
2. **These fields can change while the microVM runs**, through an update of the network policy, whose API is decided in a later ADR, so that a node can get its own pod prefix and take over virtual IPs.
3. **Out of scope:** the VRFs, bridges and routing of the host; BGP, EVPN and the fabric between hosts; leaking routes between tenants; and the detection of duplicate addresses across hosts. A routing agent on the host, or the layer above flintlock, owns them. The prefixes that it accepts from a microVM over BGP are the input for `routed_prefixes`, so that routing and the policy agree.
4. **One exception: a network can masquerade its guests.** A routed network whose addresses the outside does not route, such as one for agent sandboxes, can send what its guests send to the outside from an address of an uplink of the host, with source NAT in eBPF. flintlock then owns one program on the tcx ingress of that uplink, which takes the replies back, and its NAT maps. It is opt-in for each network, adds no routes, VRFs or rules, and uses the main table of the host as it is: what the VRF of the guest routes stays in the VRF, and only what the main table sends out of the uplink is masqueraded. The uplink, its addresses and its routes stay outside flintlock.

## Consequences

- The API change needs the issues that AGENTS.md lists in brigade, battery, controller-pkg and fl.
- CAPMVM can set `segment`, `group`, `shared_addresses` (the endpoint of the control plane) and `routed_prefixes` (the pod and load balancer networks of the cluster).
- A host that runs flintlock for tenants needs its VRFs or bridges and its routing set up outside flintlock.
- **A sandbox needs no routing outside the host.** A network with the masquerade reaches the internet through the uplink alone, so single-tenant hosts of agent sandboxes need no fabric, routing agent or NAT of their own. The masquerade is IPv4 only, and does not carry fragments or ICMP errors, so path MTU discovery through it does not work.
- **The program on the uplink is shared.** One masquerade serves every guest of its network on the host, one network can masquerade out of an uplink, and a masquerade goes when its network no longer has one. It is pinned like the links (ADR 1439), so connections live through a restart of flintlockd. It must coexist with other programs on the uplink: it attaches at the head of the tcx chain and passes on everything that is not a reply to it, when its address is one of the host's. A masquerade with an address of its own drops what is not a reply to that address.
- **Clusters that mix microVMs and bare-metal machines keep working.** The netkit pair (ADR 1434) is inside the host; outside it, the frames of a microVM are ordinary Ethernet frames on the host network, and the guest still sees a virtio-net interface. A bare-metal node reaches a microVM node, and its virtual IPs, through the segment of the tenant, which the fabric must also carry to the bare-metal machines, for example as a VLAN or a VNI on the top-of-rack switches.
- **The policy of a microVM in a mixed cluster must allow the bare-metal nodes.** Its egress allow list includes the node networks of the cluster, bare-metal nodes included, for example for the API server, etcd and the kubelets. `egress` mode, which denies private ranges, does not suit nodes whose peers have private addresses.
- **Bare-metal machines have no host-side policy.** Their isolation comes from the fabric, while the microVMs also get the policy on their host.
