# Formal Specifications

This directory holds executable [Quint](https://quint-lang.org/) formal specifications for `flintlock`'s concurrent, stateful, and crash-recoverable protocols.

## What Is Specified Here

| Spec | Governs | Go Conformance Tests |
| :--- | :--- | :--- |
| [`lifecycle/microvm_snapshot_lifecycle.qnt`](lifecycle/microvm_snapshot_lifecycle.qnt) | MicroVM, snapshot capture/restore, power state (`Pause`/`Resume`), locking, and restart recovery (`core/application/`, `core/steps/snapshot/`, `infrastructure/controllers/`) | [`core/application/spec_trace_test.go`](../core/application/spec_trace_test.go) |
| [`overlay/overlay_gc.qnt`](overlay/overlay_gc.qnt) | Overlay rootfs base cache, symlink/reflink lifecycle, concurrent GC (`Sweep`), and `ClearScratch` recovery (`infrastructure/volume/overlay/`) | [`infrastructure/volume/overlay/spec_trace_test.go`](../infrastructure/volume/overlay/spec_trace_test.go) |
| [`snapshot_store/local_store.qnt`](snapshot_store/local_store.qnt) | On-disk snapshot store (`Create`, `Delete`, `AddRef`, `ReleaseRef`, `RemoveFiles`) and startup `scan()` crash recovery (`infrastructure/snapshot/local/`) | [`infrastructure/snapshot/local/spec_trace_test.go`](../infrastructure/snapshot/local/spec_trace_test.go) |

Each specification models **target invariants** (the intended safe system protocol). Known discrepancies between the target invariants and the current Go implementation are tracked in [`KNOWN_GAPS.md`](KNOWN_GAPS.md) for follow-up fix PRs.

## Running Checks

Quint is pinned in [`mise.toml`](../mise.toml). From the repository root:

```bash
# Typecheck, run Quint unit tests, and simulate all invariants
make check-specs

# Regenerate deterministic ITF traces used by Go conformance tests
make generate-spec-traces

# Replay checked-in ITF traces against the Go implementation
go test -v -race -run TestSpecTrace ./core/application ./infrastructure/volume/overlay ./infrastructure/snapshot/local
```

## Keeping Specs in Sync

- Whenever a change alters state transitions, locking, crash recovery, or GC rules in any governed Go package, update the corresponding `.qnt` spec and regenerate its traces with `make generate-spec-traces`.
- When fixing an item in [`KNOWN_GAPS.md`](KNOWN_GAPS.md), remove its entry from that file and add a test proving the previously missing guard is now enforced.
- Do **not** add specs for sequential CRUD validation, protobuf/gRPC plumbing, provisioning scripts, or hypervisor HTTP/config drivers — unit and e2e tests are the right tool there.
