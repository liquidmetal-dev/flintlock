// Quint formal specification for flintlock's Local Snapshot Store
// crash-consistency and startup recovery protocol (Tier 3).
//
// Models target safety invariants for infrastructure/snapshot/local/store.go:
//   - Create (Mkdir -> populate -> writeRecord last)
//   - Update, NextGeneration, AddRef, ReleaseRef, RemoveFiles
//   - Delete (writeRecord(Deleted=true) -> removePath / removeUnretained)
//   - New / scan() recovery (recoveryNone, recoveryRemove, recoveryPrune)

module local_store {
  type SnapId = str
  type VMId = str

  type DirState =
    | DirAbsent
    | DirPartialNoRecord
    | DirLive
    | DirDeletedPendingRemove
    | DirDeletedPendingPrune
    | DirDeletedRetained

  type Phase =
    | PhasePending
    | PhaseCapturing
    | PhaseReady
    | PhaseFailed

  type StoreEntry = {
    dirState: DirState,
    phase: Phase,
    deleted: bool,
    gen: int,
    refs: Set[VMId],
    retainedFiles: bool,
    unretainedFiles: bool,
  }

  type ActionLog =
    | ActInit
    | ActCreateBegin(SnapId)
    | ActCreateFinish(SnapId)
    | ActUpdatePhase((SnapId, Phase))
    | ActWriteCaptureFiles(SnapId)
    | ActNextGeneration(SnapId)
    | ActAddRef((SnapId, VMId))
    | ActReleaseRef((SnapId, VMId))
    | ActRemoveFiles(SnapId)
    | ActDeleteBegin(SnapId)
    | ActDeleteFinish(SnapId)
    | ActCrashAndScan

  pure val SNAP_IDS: Set[SnapId] = Set("s1", "s2")
  pure val VM_IDS: Set[VMId] = Set("vm1", "vm2")

  pure val absentEntry: StoreEntry = {
    dirState: DirAbsent,
    phase: PhasePending,
    deleted: false,
    gen: 0,
    refs: Set(),
    retainedFiles: false,
    unretainedFiles: false,
  }

  pure def isVisible(e: StoreEntry): bool =
    e.dirState == DirLive and not(e.deleted)

  var store: SnapId -> StoreEntry
  var justScanned: bool
  var lastAction: ActionLog

  action init = all {
    store' = SNAP_IDS.mapBy(_ => absentEntry),
    justScanned' = false,
    lastAction' = ActInit,
  }

  // First half of Store.Create: directory, refs/, and .lock exist without record.json.
  action createBegin(s: SnapId): bool = {
    val e = store.get(s)
    all {
      e.dirState == DirAbsent,
      store' = store.set(s, { ...absentEntry, dirState: DirPartialNoRecord }),
      justScanned' = false,
      lastAction' = ActCreateBegin(s),
    }
  }

  // Second half of Store.Create: atomic writeRecord makes the snapshot live.
  action createFinish(s: SnapId): bool = {
    val e = store.get(s)
    all {
      e.dirState == DirPartialNoRecord,
      store' = store.set(s, { ...e, dirState: DirLive, phase: PhasePending }),
      justScanned' = false,
      lastAction' = ActCreateFinish(s),
    }
  }

  // Store.Update: updates phase on a live (non-deleted) snapshot.
  action updatePhase(s: SnapId, p: Phase): bool = {
    val e = store.get(s)
    all {
      e.dirState == DirLive,
      e.phase != p,
      store' = store.set(s, { ...e, phase: p }),
      justScanned' = false,
      lastAction' = ActUpdatePhase((s, p)),
    }
  }

  // Capture writes retained (vmstate, memory) and unretained (root.rw, root.base,
  // descriptor.json, spec.json) files into a live snapshot directory.
  action writeCaptureFiles(s: SnapId): bool = {
    val e = store.get(s)
    all {
      e.dirState == DirLive,
      not(e.retainedFiles and e.unretainedFiles),
      store' = store.set(s, { ...e, retainedFiles: true, unretainedFiles: true }),
      justScanned' = false,
      lastAction' = ActWriteCaptureFiles(s),
    }
  }

  // Store.NextGeneration: increments restore generation under per-snapshot lock.
  action nextGeneration(s: SnapId): bool = {
    val e = store.get(s)
    all {
      e.dirState == DirLive,
      e.gen < 10,
      store' = store.set(s, { ...e, gen: e.gen + 1 }),
      justScanned' = false,
      lastAction' = ActNextGeneration(s),
    }
  }

  // Store.AddRef: records refs/<vm> on a live (non-deleted) snapshot.
  action addRef(s: SnapId, vm: VMId): bool = {
    val e = store.get(s)
    all {
      e.dirState == DirLive,
      not(e.refs.contains(vm)),
      store' = store.set(s, { ...e, refs: e.refs.union(Set(vm)) }),
      justScanned' = false,
      lastAction' = ActAddRef((s, vm)),
    }
  }

  // Store.ReleaseRef: removes refs/<vm>; if the snapshot is deleted and no refs
  // remain, removes the entire directory.
  action releaseRef(s: SnapId, vm: VMId): bool = {
    val e = store.get(s)
    val remaining = e.refs.exclude(Set(vm))
    all {
      e.dirState != DirAbsent,
      e.dirState != DirPartialNoRecord,
      e.refs.contains(vm),
      store' = if (e.deleted and remaining == Set()) {
        store.set(s, absentEntry)
      } else {
        store.set(s, { ...e, refs: remaining })
      },
      justScanned' = false,
      lastAction' = ActReleaseRef((s, vm)),
    }
  }

  // Store.RemoveFiles: removes capture files while keeping record, refs, and lock.
  action removeFiles(s: SnapId): bool = {
    val e = store.get(s)
    all {
      e.dirState == DirLive,
      e.retainedFiles or e.unretainedFiles,
      e.refs == Set(),
      store' = store.set(s, { ...e, retainedFiles: false, unretainedFiles: false }),
      justScanned' = false,
      lastAction' = ActRemoveFiles(s),
    }
  }

  // First half of Store.Delete: atomically persists rec.Deleted = true before
  // removing either the directory (0 refs) or unretained files (>0 refs).
  action deleteBegin(s: SnapId): bool = {
    val e = store.get(s)
    all {
      e.dirState == DirLive,
      store' = if (e.refs == Set()) {
        store.set(s, { ...e, deleted: true, dirState: DirDeletedPendingRemove })
      } else {
        store.set(s, { ...e, deleted: true, dirState: DirDeletedPendingPrune })
      },
      justScanned' = false,
      lastAction' = ActDeleteBegin(s),
    }
  }

  // Second half of Store.Delete: removes directory or prunes unretained files.
  action deleteFinish(s: SnapId): bool = {
    val e = store.get(s)
    any {
      all {
        e.dirState == DirDeletedPendingRemove,
        store' = store.set(s, absentEntry),
        justScanned' = false,
        lastAction' = ActDeleteFinish(s),
      },
      all {
        e.dirState == DirDeletedPendingPrune,
        store' = if (e.refs == Set()) {
          store.set(s, absentEntry)
        } else {
          store.set(s, { ...e, dirState: DirDeletedRetained, unretainedFiles: false })
        },
        justScanned' = false,
        lastAction' = ActDeleteFinish(s),
      },
    }
  }

  // Restart recovery: local.New -> store.scan() classifies each directory into
  // recoveryNone, recoveryRemove, or recoveryPrune.
  action crashAndScan: bool = {
    val hasWork = SNAP_IDS.exists(s =>
      val d = store.get(s).dirState
      d == DirPartialNoRecord or d == DirDeletedPendingRemove or d == DirDeletedPendingPrune
    )
    all {
      hasWork,
      store' = SNAP_IDS.mapBy(s =>
        val e = store.get(s)
        if (e.dirState == DirPartialNoRecord) {
          // recoveryRemove: interrupted create left no record.json.
          absentEntry
        } else if (e.deleted and e.refs == Set()) {
          // recoveryRemove: deleted snapshot with no references.
          absentEntry
        } else if (e.deleted and e.refs != Set()) {
          // recoveryPrune: deleted snapshot with references -> prune unretained files.
          { ...e, dirState: DirDeletedRetained, unretainedFiles: false }
        } else {
          // recoveryNone.
          e
        }
      ),
      justScanned' = true,
      lastAction' = ActCrashAndScan,
    }
  }

  action step = any {
    nondet s = SNAP_IDS.oneOf()
    any {
      createBegin(s),
      createFinish(s),
      writeCaptureFiles(s),
      nextGeneration(s),
      removeFiles(s),
      deleteBegin(s),
      deleteFinish(s),
      updatePhase(s, PhaseCapturing),
      updatePhase(s, PhaseReady),
      updatePhase(s, PhaseFailed),
    },
    nondet s = SNAP_IDS.oneOf()
    nondet vm = VM_IDS.oneOf()
    any {
      addRef(s, vm),
      releaseRef(s, vm),
    },
    crashAndScan,
  }

  // --- Target Safety Invariants ---

  // 1. Immediately after startup scan(), no partial create or unfinished delete remains.
  val invScanRestoresCleanState: bool =
    justScanned implies SNAP_IDS.forall(s =>
      val e = store.get(s)
      all {
        e.dirState != DirPartialNoRecord,
        e.dirState != DirDeletedPendingRemove,
        e.dirState != DirDeletedPendingPrune,
        e.deleted implies (e.dirState == DirDeletedRetained and e.refs != Set()),
      }
    )

  // 2. Deleted snapshots that are retained on disk hold refs and have pruned unretained files.
  val invDeletedRetainedClean: bool =
    SNAP_IDS.forall(s =>
      val e = store.get(s)
      e.dirState == DirDeletedRetained implies (
        e.deleted and e.refs != Set() and not(e.unretainedFiles)
      )
    )

  // 3. Partial creates without record.json are never visible to Get/List.
  val invPartialCreateInvisible: bool =
    SNAP_IDS.forall(s =>
      val e = store.get(s)
      e.dirState == DirPartialNoRecord implies not(isVisible(e))
    )

  // 4. Generation counter is always non-negative.
  val invGenNonNegative: bool =
    SNAP_IDS.forall(s => store.get(s).gen >= 0)

  // 5. Absent directory holds no metadata, refs, or files.
  val invAbsentIsEmpty: bool =
    SNAP_IDS.forall(s =>
      val e = store.get(s)
      e.dirState == DirAbsent implies (
        not(e.deleted) and e.refs == Set() and not(e.retainedFiles) and not(e.unretainedFiles)
      )
    )

  val allInvariants: bool = all {
    invScanRestoresCleanState,
    invDeletedRetainedClean,
    invPartialCreateInvisible,
    invGenNonNegative,
    invAbsentIsEmpty,
  }

  // --- Deterministic Quint Unit Tests ---

  run interruptedCreateRecoveredByScanTest = {
    init
      .then(createBegin("s1"))
      .then(crashAndScan)
      .expect(allInvariants and store.get("s1").dirState == DirAbsent)
  }

  run interruptedDeletePrunesRetainedSnapshotTest = {
    init
      .then(createBegin("s1"))
      .then(createFinish("s1"))
      .then(writeCaptureFiles("s1"))
      .then(updatePhase("s1", PhaseReady))
      .then(addRef("s1", "vm1"))
      .then(deleteBegin("s1"))
      .then(crashAndScan)
      .expect(all {
        allInvariants,
        store.get("s1").dirState == DirDeletedRetained,
        store.get("s1").retainedFiles,
        not(store.get("s1").unretainedFiles),
      })
      .then(releaseRef("s1", "vm1"))
      .expect(allInvariants and store.get("s1").dirState == DirAbsent)
  }

  run interruptedDeleteWithNoRefsRemovedByScanTest = {
    init
      .then(createBegin("s1"))
      .then(createFinish("s1"))
      .then(writeCaptureFiles("s1"))
      .then(deleteBegin("s1"))
      .then(crashAndScan)
      .expect(allInvariants and store.get("s1").dirState == DirAbsent)
  }
}
