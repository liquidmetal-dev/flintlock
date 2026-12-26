# 1441. The network API of a microVM

- Status: proposed (draft)
- Date: 2026-12-06
- Authors: @fire-ant
- Deciders: to be agreed in the ADR Discussion
- ADR Discussion: https://github.com/liquidmetal-dev/flintlock/discussions/1441

## Context

The API describes a network interface of a microVM by its device ID, its type (`TAP` or `MACVTAP`), its MAC, an optional static address, and overrides such as the name of a bridge. It says nothing about which network the interface joins or what the guest may do on it.

ADRs 1433, 1434 and 1436 to 1440 propose that the host defines named networks (ADR 1440), that a guest's traffic is policed by eBPF programs on its link (ADRs 1433 and 1434), that microVMs of one group may share addresses (ADR 1436), and that a guest on a bridged network may learn addresses (ADR 1438). The spike of those ADRs, on the branch `fire-ant:feat/netkit-spike`, needed the API to express them, and added fields and RPCs to `v1alpha1`. They are what brigade, battery, controller-pkg and fl would adopt, so this ADR records their shape on its own.

Two earlier decisions bear on it:

- **ADR 0234 decided that flintlock supports no in-place updates**, because Firecracker can change little of a microVM after it boots. The policy and rate limit of a link are not state of the VMM: they are entries in the maps of eBPF programs on the host, which flintlockd changes while the guest runs, with no call to Firecracker or Cloud Hypervisor.
- **#1329 decided the values of an egress policy** as `none`, `egress` and `egress-allow-list`, and ADR 1433 (decision 3) keeps them. The spike found that `egress` alone does not say what it denies, and that sandboxes need to deny ranges and allow names as well as prefixes.

## Decision

1. **The network of an interface and what its guest may do there are optional fields of `NetworkInterface`.** All of them need `network`, and an interface without `network` behaves as it does today.

   | Field | Number | Needs | Changes while running |
   | --- | --- | --- | --- |
   | `network`: a network that the host defines (ADR 1440) | 7 | a `TAP` interface without a bridge | no |
   | `group`: the group of microVMs that may share addresses (ADR 1436) | 8 | | no |
   | `shared_addresses`: virtual IPs that the group shares (ADR 1436) | 9 | `group` | no |
   | `routed_prefixes`: prefixes that the guest routes, such as a pod network (ADR 1436) | 10 | | no |
   | `egress`: the egress policy of the guest, in place of the network's (point 2) | 11 | | yes |
   | `rate_limit`: limits of the guest's traffic (point 3) | 12 | | yes |
   | `port_forwards`: ports of the masquerade of the network forwarded to the guest | 13 | a network with a masquerade, and an IPv4 address | no |
   | `learn_prefixes`: prefixes that the guest may learn addresses of, at most 16 (ADR 1438) | 14 | a bridged network | no |

   flintlockd checks them when it creates the microVM, before it builds anything. It refuses a port that another microVM forwards, a shared address of another group, and a static address or MAC that another microVM has on the same network.

   A network that allocates gives an interface without a static address an IPv4 address, and a network with an IPv6 prefix gives each new guest without a static IPv6 address an IPv6 address. Both stay for the life of the microVM, and its status shows them: `NetworkInterfaceStatus.address` (field 4), the IPv4 address with the prefix of the network, and `address6` (field 5), the IPv6 address as a /128.

2. **An egress policy is a structured message with a mode, refining #1329.**

   | #1329 | `EgressPolicy.Mode` | Meaning |
   | --- | --- | --- |
   | | `NETWORK` (the default) | the policy of the network, which the host configures |
   | `none` | `NONE` | the guest sends nothing |
   | `egress` | `INTERNET` | public destinations; ranges that are not globally reachable are dropped, but those that `allow` names |
   | `egress-allow-list` | `ALLOW` | only the destinations of `allow` |

   With every mode but `NONE`, the DNS servers of the guest stay reachable on port 53. The metadata services of cloud providers are blocked: an allow that covers one does not open it, only an allow of its exact prefix with named ports does. Two additions go beyond #1329:
   - `deny`: prefixes that the guest may not reach, replies included.
   - `EgressRule.fqdn`: a destination by name, or `*.` and a domain for the names under it. The guest reaches the addresses that it resolves the name to through the DNS proxy of its network, until their time to live runs out. A rule by name needs a network with a DNS proxy.

   `allow` rules take a prefix or a name, and optionally TCP or UDP port ranges. Among prefixes, the most specific decides, as in a routing table, and an allow and a deny of the same prefix are refused. An address learned from a name never passes a deny. `egress` is renamed `INTERNET` because the mode is defined by what it drops. Decision 3 of ADR 1433 points here for the values.

3. **A rate limit is a message of four limits, where zero is no limit.**
   - `egress_bits_per_second` and `ingress_bits_per_second` pace the guest's traffic, at least 262144 bits a second each. A packet leaves at the earliest time that the bandwidth allows, and one that would leave more than two seconds ahead is dropped.
   - `egress_packets_per_second` and `new_connections_per_second` are token buckets that hold a second of tokens and drop what finds none.

4. **The egress policy and rate limit of an interface change in place, with `UpdateNetworkPolicy`.** This amends ADR 0234 for these two fields only: they change maps on the host, not the VMM, so the limits of Firecracker that ADR 0234 rests on do not apply.
   - The request names a microVM and an interface, and carries `egress`, `rate_limit` or both. A field that it leaves out stays as it is, and `NETWORK` goes back to the policy of the network.
   - flintlockd saves the change to the microVM's spec, then the reconcile of the microVM applies it to the link, as for a create. The response is the microVM.
   - Every change is logged with the caller, and the policy before and after.
   - REST: `PUT /v1alpha1/microvm/{uid}/interface/{device_id}/policy`.

   The other fields stay fixed for the life of the microVM. Changing them would mean checking conflicts with other microVMs, or changing the guest's configuration.

5. **What a link sees is read-only API, separate from the spec.**
   - `GetNetworkState` returns, for each interface on a network:
     - the counters of its link, such as drops by reason and bytes in each direction;
     - the connections that the link and the masquerade track, with their idle time, and the capacities of their tables;
     - the addresses that the guest learned.

     REST: `GET /v1alpha1/microvm/{uid}/network`.
   - `WatchNetworkEvents` streams the packets that the links of a microVM drop, as they drop them, with their reason, direction, protocol and addresses. A link sends at most a few hundred events a second, and its counters count the rest. It is gRPC only, as `ListMicroVMsStream` is.

   Metrics for Prometheus come from flintlock-metrics, which reads the same state from the pins of the links (ADR 1439), and are not part of the API.

6. **`ServerInfo` lists the networks of the host.** For each network, `ServerInfoResponse.networks` (field 5) gives:
   - its name and its mode, `ROUTED` or `BRIDGED`;
   - its gateway with its prefix, which a routed network needs for IPv4 guests;
   - whether it allocates addresses, and its IPv6 prefix;
   - whether it has a masquerade, which port forwards need, and a DNS proxy, which rules by name need;
   - the egress policy that mode `NETWORK` gives, and whether it takes replies only.

   A client checks that a network is listed before it names it, and before it relies on its policy.

7. **The changes stay in `v1alpha1` and only add.** They add new field numbers and new RPCs, and renumber nothing. An empty field keeps today's behaviour, so existing clients work unchanged.

## Consequences

- **An older flintlockd ignores the new fields.** A client that sends `network` and `egress` to it gets a plain tap with no policy, and no error. Such a flintlockd lists no networks in `ServerInfo` (point 6), so a client that checks the list first never relies on a policy that is not there.
- Anyone who may call the API may change the policy of any microVM, as they may already create or delete one. The log of each change records the caller.
- ADR 0234 is amended for the egress policy and rate limit, and gets a note that points here on acceptance.
- Issues for brigade, battery, controller-pkg and fl, as AGENTS.md asks, at the time of the upstream PR:
  - the new fields, for the callers that create microVMs;
  - `UpdateNetworkPolicy`, for the callers that change a policy;
  - `ServerInfo.networks`, for the callers that pick a host or a network;
  - `GetNetworkState` and `WatchNetworkEvents`, for fl.
- The values of #1329 change before anything ships with them, so no caller has to migrate.
