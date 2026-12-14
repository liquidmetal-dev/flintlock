# Known Gaps Between Target Invariants and Current Implementation

The Quint specifications under `specs/` formalize the **target** safe protocols for `flintlock`. This file records verified discrepancies in the current Go codebase where the implementation does not yet enforce a guard required by the target model.

Each entry should be addressed in a dedicated, focused PR and removed from this file once fixed and covered by tests.

---

## Tier 1 — MicroVM, Snapshot, Power & Recovery Lifecycle

### 1. Unshared `app` instances between gRPC API and Controllers
- **Issue:** #1459
- **Target invariant(s):** `invNoDeletedVMResurrection`, `invSourceNotLeftPaused`, `invCaptureLockConsistency`
- **Code:** `internal/command/run/run.go` (`serveAPI` lines 231–237 vs. `runControllers` lines 296–304)
- **Gap:** `serveAPI` and `runControllers` each call `inject.InitializePorts` and `inject.InitializeApp`, creating two separate `app` instances with independent `vmLocks`, `snapshotMu`, and `snapshotLocks` maps. As a result, gRPC command handlers (`PauseMicroVM`, `ResumeMicroVM`, `DeleteMicroVM`, `CreateSnapshot`, `RestoreMicroVM`) do not synchronize via in-memory locks with controller reconciliation (`ReconcileMicroVM`, `ReconcileSnapshot`, `CaptureSnapshot`, `RecoverSnapshots`).
- **Direction:** Wire a single shared `app` instance (or shared lock coordinator / ports) across `serveAPI` and `runControllers`.

### 2. `DeleteMicroVM` lost-update resurrection against `ReconcileMicroVM`
- **Issue:** #1460
- **Target invariant(s):** `invNoDeletedVMResurrection`
- **Code:** `core/application/commands.go` (`DeleteMicroVM`, lines 254–294) vs. `core/application/reconcile.go` (`reconcile` / `saveState`, lines 124–204)
- **Gap:** `DeleteMicroVM` reads the spec, sets `DeletedAt` and `DeletingState`, and calls `Repo.Save` without holding `vmLocks` and without optimistic concurrency control (compare-and-swap on `Version`). A concurrent `ReconcileMicroVM` finishing a create/update plan can call `saveState` with its pre-delete snapshot (`DeletedAt == 0`, `State = CreatedState`), overwriting the deletion marker and resurrecting the VM.
- **Direction:** Serialize `DeleteMicroVM` via `vmLocks` (on a shared `app`) and/or enforce optimistic version checks in `Repo.Save` so a stale save cannot clear `DeletedAt`.

### 3. `PauseMicroVM` / `ResumeMicroVM` race with `ReconcileMicroVM`
- **Issue:** #1461
- **Target invariant(s):** `invSourceNotLeftPaused`, `invNoDeletedVMResurrection`
- **Code:** `core/application/power_commands.go` (`changePowerState`, lines 71–129)
- **Gap:** `changePowerState` holds `snapshotMu` but does not acquire `vmLocks[uid]`. It can therefore interleave with `ReconcileMicroVM` (racing on VMM `Pause`/`Resume` calls and `Repo.Save`).
- **Direction:** Acquire `vmLocks[uid]` (respecting a consistent lock order with `snapshotMu` on a shared `app`) around power-state mutations.

### 4. Deferred `inFlight` capture goroutine outliving `vmLocks` unlock and `Failed` transition
- **Issue:** #1462
- **Target invariant(s):** `invCaptureLockConsistency`, `invSingleInProgressSnapshotPerVM`
- **Code:** `core/steps/snapshot/capture.go` (`Abort` / `waitInFlight`, lines 92–196), `core/application/snapshot_reconcile.go` (lines 52–56)
- **Gap:** When `Provider.Snapshot` or `Volumes.Capture` exceeds `PauseBudget` and remains blocked past `abortInFlightTimeout` (30s), `Abort` unlocks `vmLocks` and returns while the `inFlight` goroutine is still executing against the source VM's files and will later invoke `RemoveFiles` asynchronously. Meanwhile, `ReconcileSnapshot` marks the snapshot `Failed` and releases `snapshotLocks`, permitting a new snapshot or `DeleteSnapshot` to race with the late-exiting goroutine.
- **Direction:** Track late in-flight work per source VM / snapshot UID so a new snapshot or file deletion cannot race with unfinished I/O, or gate `RemoveFiles` / `DeleteSnapshot` on in-flight completion.

### 5. Restore vs. `DeleteSnapshot` reference acquisition window
- **Issue:** #1463
- **Target invariant(s):** `invSnapshotFilesProtectedWhileReferenced`
- **Code:** `core/application/restore.go` (`restoreMicroVM`, lines 34–142), `core/plans/microvm_create_update.go` (`addRestoreSteps`, lines 194–200), `infrastructure/snapshot/local/store.go` (`Delete`, lines 324–350)
- **Gap:** `restoreMicroVM` checks `SnapshotPhaseReady`, allocates a generation, and persists a `Pending` VM spec without acquiring a snapshot reference. `snapshot.NewAddRef` only runs later inside `ReconcileMicroVM` *after* `VolumeRestore`. A concurrent `DeleteSnapshot` in this window sees zero references and removes the snapshot directory (or, even with an existing ref, `removeUnretained` removes `root.rw` and `root.base` before `VolumeRestore` clones them).
- **Direction:** Acquire a snapshot reference (or restore hold) atomically under the snapshot lock during `restoreMicroVM` before returning, and ensure `DeleteSnapshot` cannot remove `root.rw`/`root.base` while a restore of that snapshot is still pending.

---

## Tier 2 — Overlay Volume Base Cache & Concurrent GC

### 6. Overlay `Create` / `Restore` vs. `Sweep` / `sweepOrphans` lock gaps
- **Issue:** #1464
- **Target invariant(s):** `invNoDanglingVMLink`, `invNoDanglingSnapLink`, `invNoUnreferencedIndexDangling`
- **Code:** `infrastructure/volume/overlay/service.go` (`Create`, lines 114–129), `infrastructure/volume/overlay/sweep.go` (`sweepEntry`, lines 89–124; `sweepOrphans`, lines 128–169), `infrastructure/volume/overlay/capture.go` (`Restore`, lines 94–138)
- **Gap:**
  - `Builder.Build` releases `index.Lock(key)` before `Service.Create` writes the VM's `root.base` symlink, relying on `BaseRetention` to outlast the gap.
  - `sweepEntry` deletes the content-addressed base file `bases/<digest>.img` under a single `entry.Key` lock without verifying that no other `by-source` key points to the same digest.
  - `sweepOrphans` removes base files without acquiring any lock.
  - `Service.Restore` reads `snapshot/root.base` and calls `touchBase`/`linkBase` without synchronizing against a concurrent `DeleteSnapshot` removing `snapshot/root.base`.
- **Direction:** Hold a per-digest or sweep lock across base removal and symlink installation, check all `by-source` entries pointing to a digest before deleting `bases/<digest>.img`, and synchronize `sweepOrphans` with `installBase`/`index.Record`.

---

## Implementation Note (Non-Protocol Adapter Bug)

### 7. Mismatched mutex key in `containerdRepo`
- **Issue:** #1465
- **Code:** `infrastructure/containerd/repo.go` (`Save` line 57 & `Delete` line 211 lock `microvm.ID.String()`, whereas `Get` line 122 locks `options.Name` and `Exists` line 239 locks `vmid.Name()`)
- **Gap:** Concurrent `Get` (especially UID-only lookups where `options.Name == ""`) and `Save`/`Delete` acquire different mutexes in `r.locks`.
- **Direction:** Key `containerdRepo.locks` consistently by UID (or use a single RWMutex / proper per-UID key) in a focused bugfix PR.
