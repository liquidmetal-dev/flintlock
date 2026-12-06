# 1440. Networks and network providers in flintlockd

- Status: proposed (draft)
- Date: 2026-12-04
- Authors: @fire-ant
- Deciders: to be agreed in the ADR Discussion
- ADR Discussion: https://github.com/liquidmetal-dev/flintlock/discussions/1440

## Context

flintlockd makes the network interface of a microVM itself, with netlink: a tap, optionally attached to a bridge, or a macvtap. The operator cannot choose how microVMs are networked beyond those two devices. #14 asks to integrate CNI instead, so that the host network of a microVM is configured through CNI plugins and their primitives, such as IPAM, as for containers.

ADRs 1433, 1434 and 1437 connect the namespace of each microVM to the host with a netkit pair, enforce its network policy with eBPF, and make it a routed host address in the VRF of its segment. ADR 1436 leaves the network between hosts to a routing agent outside flintlock. The spike of these ADRs builds them as a Go package, `chaindrive`, with two ways to give a microVM its network:

- `Create` builds a routed link of its own: the netkit pair, the tap, the policy, and a host route in the VRF of the segment.
- `Chain` joins the tap of a microVM to a device that another CNI plugin made in its namespace, and leaves the link and its policy to that plugin.

Three demos of the spike, on Linux 7.2 with Cloud Hypervisor microVMs, show how these parts combine, and the routed provider of point 2 runs in flintlockd on the same branch:

- **Routed links between hosts over EVPN.** Addresses come from the `host-local` IPAM plugin of CNI. FRR on each host announces the routes that flintlock places in the VRF as EVPN routes, and the hosts send to each other over VXLAN. An etcd cluster of three microVMs forms across two hosts. No CNI main plugin and no Kubernetes are involved.
- **Chained to Cilium on Kubernetes.** Cilium makes the device of the microVM, and its overlay, services, policy and identity apply to the guest.
- **Chained to Cilium without Kubernetes.** The agents of Cilium keep their state in etcd, and the controller labels the endpoint of each microVM. Addresses come from Cilium, or from the `static` IPAM plugin of CNI with the address that the caller picked.
- **The routed provider in flintlockd.** An e2e test boots a Firecracker and a Cloud Hypervisor microVM on a routed network through the API of flintlockd, with the link pinned (ADR 1439), and restarts flintlockd under them.

The spike also showed the limits of each part:

- The eBPF programs of a link stay attached only while the process that made the link holds them. A CNI plugin, which exits after `ADD`, cannot hold them without pinning (ADR 1439). flintlockd runs as long as its microVMs.
- With an IPAM plugin of CNI, a host does not publish the range of its microVMs to a CNI main plugin such as Cilium, so routes between hosts must come from a routing agent, as for routed links.
- Cilium has no chaining mode for a netkit device that another plugin made, so in chained mode the other plugin makes the device and flintlock works with it.
- A routed link has no broadcast domain, so no DHCP server on a network reaches its guest; the link answers the DHCP of its guest itself.

Other runtimes that put a VM behind a device made by a CNI plugin take the approach of point 4. urunc, a container runtime for unikernels and microVMs, creates a tap in the namespace of the pod and redirects frames between it and the pod interface with tc filters, as `tc-redirect-tap` does. It works unchanged on a netkit L2 interface made by Cilium, and its support for netkit L3 is still open ([urunc-dev/urunc#365](https://github.com/urunc-dev/urunc/issues/365)). A `chained` network does the same with the adapter of `chaindrive`, which also carries the configuration of the device to the guest and is to be pinned and adopted like a routed link (ADR 1439; not yet in the spike).

## Decision

1. **The host defines named networks, and each interface of a microVM names one.** A network is configured on the host, in the configuration of flintlockd, and has a mode:
   - `routed`: flintlock makes the link (ADR 1437), with its eBPF policy (ADR 1433), in the VRF of a segment;
   - `bridged`: flintlock makes an L2 link on a bridge (ADR 1434), with a guard for what a guest on a segment can claim: its MAC and addresses in ARP and neighbour discovery, and none of the messages of the routers and DHCP servers of the segment. The guests take their static addresses from the API, and may use the DHCP server of the segment for them;
   - `chained`: a CNI main plugin makes the device, and flintlock joins the tap of the microVM to it.

   The `TAP` and `MACVTAP` interface types stay as they are, for hosts without netkit and for microVMs that name no network.

2. **flintlockd runs a network provider for each mode, in its own process.** A provider attaches the network of an interface before the VMM starts, detaches it after the VMM stops, checks it, and adopts it after a restart of flintlockd. The `routed` and `chained` providers use `chaindrive`. Because flintlockd holds the eBPF links of its microVMs, flintlock ships no CNI plugin of its own; pinning and adoption (ADR 1439) make the links outlive a restart of flintlockd.

   A provider puts the tap in the network namespace of the microVM, and the VMM starts in that namespace and opens the tap. The VMM takes no part in the link or its policy, so Firecracker and Cloud Hypervisor get the same enforcement. A Firecracker guest reads its metadata from MMDS through the interface of its network: Firecracker answers those requests before they reach the tap, so no second interface is needed.

3. **Addresses come from the API, from an IPAM plugin of CNI, or from the routed network itself.** An interface either carries its addresses in the API, as today, or its network names an IPAM plugin, such as `host-local`, `static` or whereabouts, which flintlockd calls through libcni with the UID of the microVM as the container ID. A `routed` network can instead allocate addresses from the prefix of its gateway, with no state but the routes of its links in the VRF; each host allocates on its own, so this suits networks whose addresses no other host needs, such as sandboxes behind a masquerade (ADR 1436). A `routed` link answers the DHCP of its guest itself, with the address of the interface (ADR 1437); a DHCP server of the network applies only to networks with a broadcast domain: `bridged`, or `chained` to an L2 device. flintlockd passes the address, the gateway and the MTU to the guest in its cloud-init network configuration. A guest without it, with `add_network_config` off or without cloud-init, configures itself with DHCP, which a routed network allows only with a gateway in the prefix of its guests. The gateway and MTU that a guest gets stay for its life.

4. **A chained network names a CNI configuration list.** flintlockd runs it through libcni with the UID of the microVM as the container ID and the namespace of the microVM, then joins the tap to the device that the main plugin made with the adapter of `chaindrive`, and gives the guest the addresses, routes and MTU of that device. It does not use the `tc-redirect-tap` plugin of the Firecracker SDK: the adapter gives the guest the same configuration as a routed link, has checks, and is to be pinned and adopted like a routed link (not yet in the spike), where tc-redirect-tap needs a CNI chain for each microVM and mirrors frames at L2. A chained network may name a hook for its main plugin, for what the main plugin needs beyond CNI:
   - `generic`, the default, does nothing more;
   - `cilium` labels the endpoint of the microVM through the API of the local Cilium agent, by its attachment ID, with its tenant as the namespace and the cluster of the agent; removes the initial identity; turns on source-IP verification; and, without Kubernetes, writes the policies of the tenant where the agent loads them.

   Other hooks are added only when a main plugin needs one.

5. **Routing between hosts stays outside flintlock** (ADR 1436). flintlock places the routes of its microVMs in the VRF of their segment with its own route protocol (ADR 1437); a routing agent on the host, such as FRR, announces them to the fabric, for example as EVPN routes of the VNI of the segment. flintlock does not configure the routing agent.

6. **Kernel support follows ADRs 1433 and 1434.** The `routed` and `chained` providers need Linux 6.8 or later. flintlockd lists the networks that it provides, with their mode and what they offer, in `ServerInfo` (ADR 1441, #1441), so that a caller can check for a network before it names one.

## Consequences

- The API gets a field that names the network of an interface. It needs the issues that AGENTS.md lists in brigade, battery, controller-pkg and fl. ADR 1441 (#1441) records the fields and RPCs that the spike adds for networks.
- In the spike, a microVM on a routed network has that interface only, with a static or allocated address, since its namespace holds the link of one interface. The status of the microVM shows an allocated address (ADR 1441).
- #14 is resolved by IPAM plugins and chained networks, not by a CNI chain for every microVM.
- CAPMVM keeps passing addresses through the API, or leaves them to the IPAM plugin of the network.
- flintlockd depends on libcni, and on the CNI plugins that a network names.
- A host with Cilium can run chained networks next to routed ones. With Cilium, the tenant mark of ADR 1437 is not available, because Cilium uses the mark for its own identity.
- The demos of the spike become the tests of the providers, with flintlockd in place of the driver of the demos.
- Where `chaindrive` lives is decided once the code is accepted, not by this ADR.
