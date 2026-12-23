# 1493. Targeted runtime actions for running microVMs

- Status: accepted
- Date: 2026-12-23
- Authors: @richardcase
- Deciders: @richardcase
- ADR Discussion: https://github.com/liquidmetal-dev/flintlock/issues/1493

## Context

[ADR 0234](0234-update-api.md) decided in 2021 to provide no support for in-place updates to running microVMs. That decision rested on two assumptions that no longer hold:

1. Firecracker at the time could not resize memory or hotplug devices after boot, leaving only narrow `PATCH` operations (rate limiters, unmounted drive swaps, MMDS, and balloon target size).
2. The primary consumer of flintlock was the MicroVM Cluster API (CAPI) provider, which treats machines as immutable and recreates them on spec changes.

Since then, both the underlying VMMs and flintlock's workloads have evolved:

- **VMM runtime capabilities:** Both Firecracker (v1.19.0) and Cloud Hypervisor (v55.0) now support dynamic memory scaling via `virtio-mem` (`PUT`/`PATCH /hotplug/memory` on Firecracker; `PUT /vm.resize` on Cloud Hypervisor), runtime balloon resizing (`PATCH /balloon` and `PUT /vm.resize`), cross-architecture graceful shutdown (`SendCtrlAltDel` on x86_64 and aarch64 via PL061 GPIO in Firecracker v1.19; `PUT /vm.power-button` / `PUT /vm.shutdown` / `PUT /vm.reboot` in Cloud Hypervisor), and PCIe device hotplug. Cloud Hypervisor additionally supports runtime vCPU hotplug (`PUT /vm.resize`) and online raw disk resizing (`PUT /vm.resize-disk`).
- **Workloads and orchestration ([ADR 1325](1325-sandbox-orchestration-layer.md)):** Agent sandboxes and heavy compute workloads need lifecycle and vertical scaling controls (pause, resume, stop, reboot, memory/vCPU resize) without tearing down running state. At the same time, ADR 1325 establishes that every flintlock RPC must remain simple for single-host forwarding by `brigade` and `battery`.

A generic mutable `UpdateMicroVM` RPC (accepting a full `MicroVMSpec` diff) still fits poorly: most spec fields (kernel, initrd, root volume, boot topology, provider) remain immutable at runtime, and diffing arbitrary specs introduces ambiguous partial-failure semantics.

## Decision

flintlock continues to reject a generic mutable `UpdateMicroVM` spec-patch API, and supersedes [ADR 0234](0234-update-api.md) to allow **targeted, single-host, forwardable runtime action RPCs** on the `MicroVM` service.

Each runtime action RPC must follow these rules:

1. **Keyed by microVM UID:** Requests identify one microVM by `uid` with an explicit, narrow payload (for example, `StopMicroVM`, `RebootMicroVM`, and `ResizeMicroVM` with optional `desired_memory_in_mb`, `desired_balloon_in_mb`, and `desired_vcpus`), so `brigade` and `battery` can forward each call directly to the owning host.
2. **Per-VM serialization:** Each action acquires the microVM's lock (`vmLocks`) before mutating VMM or persisted state, preventing races with reconciliation, deletion, power changes, and snapshot capture.
3. **Capability-gated per provider:** Fields supported by only one provider (such as `desired_vcpus` on Cloud Hypervisor) are guarded by explicit provider capabilities and return a clear `FAILED_PRECONDITION` / `UNIMPLEMENTED` error when unsupported.
4. **Desired-state convergence:** Actions that change durable runtime state (such as power state or target memory/vCPU allocation) persist the updated desired state in the microVM record so reconciliation converges to—and never reverts—the requested runtime change across `flintlockd` restarts.

## Consequences

- [ADR 0234](0234-update-api.md) is marked as superseded by this ADR.
- Power and lifecycle actions continue with `PauseMicroVM` / `ResumeMicroVM` / `StopMicroVM` (#1330) and `RebootMicroVM` (#1496).
- Runtime scaling is tracked in #1502 (`ResizeMicroVM` for `virtio-mem`, balloon target sizing, and Cloud Hypervisor vCPU hotplug) and #1183 (Cloud Hypervisor `/vm.resize-disk`).
- Any PR adding a new runtime action RPC under `api/` must open adoption issues in `brigade`, `battery`, `controller-pkg`, and `fl`, and update the Quint formal specifications under `specs/lifecycle/` to cover lock ordering and recovery invariants.
