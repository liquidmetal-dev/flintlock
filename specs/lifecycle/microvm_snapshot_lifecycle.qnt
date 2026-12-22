// Quint formal specification for flintlock's MicroVM, Snapshot, Power-State,
// and Crash-Recovery lifecycle (Tier 1).
//
// Models target safety invariants across:
//   - core/application/ (commands, power_commands, reconcile, restore, snapshot_*)
//   - core/steps/snapshot/ (capture, pause budget, uncertain pause abort)
//   - infrastructure/controllers/ (microvm_controller, snapshot_controller)
//
// Known discrepancies between these target invariants and the current Go
// implementation are tracked in specs/KNOWN_GAPS.md.

module microvm_snapshot_lifecycle {
  type VMId = str
  type SnapId = str

  type VMState =
    | VMAbsent
    | VMPending
    | VMCreated
    | VMPaused
    | VMDeleting
    | VMFailed

  type VMMState =
    | VMMNone
    | VMMRunning
    | VMMPaused

  type SnapPhase =
    | SnapAbsent
    | SnapPending
    | SnapCapturing
    | SnapReady
    | SnapFailed

  type CaptureStage =
    | CapIdle
    | CapPaused
    | CapUncertainPause

  type LockOwner =
    | LockFree
    | LockCapture(SnapId)

  type VMRecord = {
    state: VMState,
    deleted: bool,
    wantsPaused: bool,
    restoredFrom: str,
    restorePending: bool,
    restoreFailed: bool,
    everDeleted: bool,
    version: int,
  }

  type SnapRecord = {
    phase: SnapPhase,
    sourceVM: str,
    deleted: bool,
    refs: Set[VMId],
    filesPresent: bool,
    createdBeforeRestart: bool,
  }

  type ActionLog =
    | ActInit
    | ActCreateVM(VMId)
    | ActReconcileVM(VMId)
    | ActFailRestoreVM(VMId)
    | ActPauseVM(VMId)
    | ActResumeVM(VMId)
    | ActDeleteVM(VMId)
    | ActCreateSnapshot((SnapId, VMId))
    | ActCaptureBegin(SnapId)
    | ActCaptureComplete(SnapId)
    | ActCaptureAbort((SnapId, bool))
    | ActRestoreVM((VMId, SnapId))
    | ActDeleteSnapshot(SnapId)
    | ActDaemonCrashAndRecover

  pure val VM_IDS: Set[VMId] = Set("vm1", "vm2")
  pure val SNAP_IDS: Set[SnapId] = Set("s1", "s2")

  pure val emptyVM: VMRecord = {
    state: VMAbsent,
    deleted: false,
    wantsPaused: false,
    restoredFrom: "",
    restorePending: false,
    restoreFailed: false,
    everDeleted: false,
    version: 0,
  }

  pure val emptySnap: SnapRecord = {
    phase: SnapAbsent,
    sourceVM: "",
    deleted: false,
    refs: Set(),
    filesPresent: false,
    createdBeforeRestart: false,
  }

  pure def isInProgress(phase: SnapPhase): bool =
    phase == SnapPending or phase == SnapCapturing

  pure def isLiveVM(rec: VMRecord): bool =
    rec.state != VMAbsent

  pure def isLiveSnap(rec: SnapRecord): bool =
    rec.phase != SnapAbsent and not(rec.deleted)

  var vms: VMId -> VMRecord
  var vmm: VMId -> VMMState
  var snaps: SnapId -> SnapRecord
  var vmLocks: VMId -> LockOwner
  var snapLocks: SnapId -> bool
  var captureStage: SnapId -> CaptureStage
  var lastAction: ActionLog

  def hasInProgressSnap(vm: VMId): bool =
    SNAP_IDS.exists(s =>
      val rec = snaps.get(s)
      isLiveSnap(rec) and rec.sourceVM == vm and isInProgress(rec.phase)
    )

  def inProgressSnapsFor(vm: VMId): Set[SnapId] =
    SNAP_IDS.filter(s =>
      val rec = snaps.get(s)
      isLiveSnap(rec) and rec.sourceVM == vm and isInProgress(rec.phase)
    )

  def snapReferencedByLiveVM(s: SnapId): bool =
    VM_IDS.exists(vm =>
      val rec = vms.get(vm)
      isLiveVM(rec) and rec.restoredFrom == s and rec.state != VMFailed
    )

  action init = all {
    vms' = VM_IDS.mapBy(_ => emptyVM),
    vmm' = VM_IDS.mapBy(_ => VMMNone),
    snaps' = SNAP_IDS.mapBy(_ => emptySnap),
    vmLocks' = VM_IDS.mapBy(_ => LockFree),
    snapLocks' = SNAP_IDS.mapBy(_ => false),
    captureStage' = SNAP_IDS.mapBy(_ => CapIdle),
    lastAction' = ActInit,
  }

  // Create a brand new MicroVM in PendingState.
  action createVM(vm: VMId): bool = {
    val rec = vms.get(vm)
    all {
      rec.state == VMAbsent,
      vmLocks.get(vm) == LockFree,
      vms' = vms.set(vm, {
        state: VMPending,
        deleted: false,
        wantsPaused: false,
        restoredFrom: "",
        restorePending: false,
        restoreFailed: false,
        everDeleted: false,
        version: 1,
      }),
      vmm' = vmm,
      snaps' = snaps,
      vmLocks' = vmLocks,
      snapLocks' = snapLocks,
      captureStage' = captureStage,
      lastAction' = ActCreateVM(vm),
    }
  }

  // Reconcile a MicroVM (create, restore, or delete plan) under vmLocks[vm].
  action reconcileVM(vm: VMId): bool = {
    val rec = vms.get(vm)
    all {
      isLiveVM(rec),
      vmLocks.get(vm) == LockFree,
      not(rec.restorePending and rec.state == VMFailed),
      any {
        // MicroVMDeletePlan: stop VMM, release snapshot ref, delete spec.
        all {
          rec.deleted,
          val updatedSnaps = if (rec.restoredFrom != "") {
            val s = rec.restoredFrom
            val srec = snaps.get(s)
            val remaining = srec.refs.exclude(Set(vm))
            if (srec.deleted and remaining == Set()) {
              snaps.set(s, emptySnap)
            } else if (srec.phase != SnapAbsent) {
              snaps.set(s, { ...srec, refs: remaining })
            } else {
              snaps
            }
          } else {
            snaps
          }
          all {
            vms' = vms.set(vm, emptyVM),
            vmm' = vmm.set(vm, VMMNone),
            snaps' = updatedSnaps,
            vmLocks' = vmLocks,
            snapLocks' = snapLocks,
            captureStage' = captureStage,
            lastAction' = ActReconcileVM(vm),
          }
        },
        // Restore plan succeeds: VMM runs, snapshot source marked restored.
        all {
          not(rec.deleted),
          rec.restorePending,
          val s = rec.restoredFrom
          val srec = snaps.get(s)
          all {
            srec.phase == SnapReady,
            srec.filesPresent,
            srec.refs.contains(vm),
            vms' = vms.set(vm, {
              ...rec,
              state: if (rec.wantsPaused) VMPaused else VMCreated,
              restorePending: false,
              version: rec.version + 1,
            }),
            vmm' = vmm.set(vm, if (rec.wantsPaused) VMMPaused else VMMRunning),
            snaps' = snaps,
            vmLocks' = vmLocks,
            snapLocks' = snapLocks,
            captureStage' = captureStage,
            lastAction' = ActReconcileVM(vm),
          }
        },
        // Create plan succeeds: boot VMM and transition to Created (or Paused).
        all {
          not(rec.deleted),
          not(rec.restorePending),
          rec.state == VMPending,
          vms' = vms.set(vm, {
            ...rec,
            state: if (rec.wantsPaused) VMPaused else VMCreated,
            version: rec.version + 1,
          }),
          vmm' = vmm.set(vm, if (rec.wantsPaused) VMMPaused else VMMRunning),
          snaps' = snaps,
          vmLocks' = vmLocks,
          snapLocks' = snapLocks,
          captureStage' = captureStage,
          lastAction' = ActReconcileVM(vm),
        },
      }
    }
  }

  // Restore plan fails: cleanup removes VMM & snapshot ref, marks VM Failed.
  // A failed restore is not retried until deleted.
  action failRestoreVM(vm: VMId): bool = {
    val rec = vms.get(vm)
    val s = rec.restoredFrom
    val srec = snaps.get(s)
    val remaining = srec.refs.exclude(Set(vm))
    val updatedSnaps = if (srec.deleted and remaining == Set()) {
      snaps.set(s, emptySnap)
    } else if (srec.phase != SnapAbsent) {
      snaps.set(s, { ...srec, refs: remaining })
    } else {
      snaps
    }
    all {
      isLiveVM(rec),
      not(rec.deleted),
      rec.restorePending,
      rec.state == VMPending,
      vmLocks.get(vm) == LockFree,
      vms' = vms.set(vm, {
        ...rec,
        state: VMFailed,
        restoreFailed: true,
        version: rec.version + 1,
      }),
      vmm' = vmm.set(vm, VMMNone),
      snaps' = updatedSnaps,
      vmLocks' = vmLocks,
      snapLocks' = snapLocks,
      captureStage' = captureStage,
      lastAction' = ActFailRestoreVM(vm),
    }
  }

  // PauseMicroVM: serialized against capture & reconcile; changePowerState holds vmLocks[vm].
  action pauseVM(vm: VMId): bool = {
    val rec = vms.get(vm)
    all {
      rec.state == VMCreated,
      not(rec.deleted),
      vmm.get(vm) == VMMRunning,
      vmLocks.get(vm) == LockFree,
      not(hasInProgressSnap(vm)),
      vms' = vms.set(vm, {
        ...rec,
        state: VMPaused,
        wantsPaused: true,
        version: rec.version + 1,
      }),
      vmm' = vmm.set(vm, VMMPaused),
      snaps' = snaps,
      vmLocks' = vmLocks,
      snapLocks' = snapLocks,
      captureStage' = captureStage,
      lastAction' = ActPauseVM(vm),
    }
  }

  // ResumeMicroVM: serialized against capture & reconcile; changePowerState holds vmLocks[vm].
  action resumeVM(vm: VMId): bool = {
    val rec = vms.get(vm)
    all {
      rec.state == VMPaused,
      not(rec.deleted),
      vmm.get(vm) == VMMPaused,
      vmLocks.get(vm) == LockFree,
      not(hasInProgressSnap(vm)),
      vms' = vms.set(vm, {
        ...rec,
        state: VMCreated,
        wantsPaused: false,
        version: rec.version + 1,
      }),
      vmm' = vmm.set(vm, VMMRunning),
      snaps' = snaps,
      vmLocks' = vmLocks,
      snapLocks' = snapLocks,
      captureStage' = captureStage,
      lastAction' = ActResumeVM(vm),
    }
  }

  // DeleteMicroVM holds vmLocks while it marks the VM deleted, so a
  // ReconcileVM cannot overwrite DeletedAt with a stale spec.
  action deleteVM(vm: VMId): bool = {
    val rec = vms.get(vm)
    all {
      isLiveVM(rec),
      not(rec.deleted),
      vmLocks.get(vm) == LockFree,
      vms' = vms.set(vm, {
        ...rec,
        state: VMDeleting,
        deleted: true,
        everDeleted: true,
        version: rec.version + 1,
      }),
      vmm' = vmm,
      snaps' = snaps,
      vmLocks' = vmLocks,
      snapLocks' = snapLocks,
      captureStage' = captureStage,
      lastAction' = ActDeleteVM(vm),
    }
  }

  // CreateSnapshot: requires a live Created/Running VM with no snapshot in progress.
  action createSnapshot(s: SnapId, vm: VMId): bool = {
    val vmRec = vms.get(vm)
    val sRec = snaps.get(s)
    all {
      sRec.phase == SnapAbsent,
      vmRec.state == VMCreated,
      not(vmRec.deleted),
      not(vmRec.wantsPaused),
      vmm.get(vm) == VMMRunning,
      vmLocks.get(vm) == LockFree,
      not(hasInProgressSnap(vm)),
      snaps' = snaps.set(s, {
        phase: SnapPending,
        sourceVM: vm,
        deleted: false,
        refs: Set(),
        filesPresent: false,
        createdBeforeRestart: false,
      }),
      vms' = vms,
      vmm' = vmm,
      vmLocks' = vmLocks,
      snapLocks' = snapLocks,
      captureStage' = captureStage,
      lastAction' = ActCreateSnapshot((s, vm)),
    }
  }

  // ReconcileSnapshot begins: acquires snapshotLocks[s], sets Capturing,
  // acquires vmLocks[source], re-checks VM, and pauses VMM.
  action captureBegin(s: SnapId): bool = {
    val sRec = snaps.get(s)
    val vm = sRec.sourceVM
    val vmRec = vms.get(vm)
    all {
      isLiveSnap(sRec),
      sRec.phase == SnapPending,
      not(snapLocks.get(s)),
      vmLocks.get(vm) == LockFree,
      vmRec.state == VMCreated,
      not(vmRec.deleted),
      vmm.get(vm) == VMMRunning,
      snaps' = snaps.set(s, { ...sRec, phase: SnapCapturing }),
      vmm' = vmm.set(vm, VMMPaused),
      vmLocks' = vmLocks.set(vm, LockCapture(s)),
      snapLocks' = snapLocks.set(s, true),
      captureStage' = captureStage.set(s, CapPaused),
      vms' = vms,
      lastAction' = ActCaptureBegin(s),
    }
  }

  // Capture succeeds: writes snapshot files, resumes VMM, unlocks vmLocks &
  // snapLocks, and transitions snapshot to Ready.
  action captureComplete(s: SnapId): bool = {
    val sRec = snaps.get(s)
    val vm = sRec.sourceVM
    all {
      isLiveSnap(sRec),
      sRec.phase == SnapCapturing,
      snapLocks.get(s),
      vmLocks.get(vm) == LockCapture(s),
      captureStage.get(s) == CapPaused,
      snaps' = snaps.set(s, { ...sRec, phase: SnapReady, filesPresent: true }),
      vmm' = vmm.set(vm, VMMRunning),
      vmLocks' = vmLocks.set(vm, LockFree),
      snapLocks' = snapLocks.set(s, false),
      captureStage' = captureStage.set(s, CapIdle),
      vms' = vms,
      lastAction' = ActCaptureComplete(s),
    }
  }

  // Capture aborts (pause failure, VMM/disk snapshot error, or pause budget
  // exceeded): reconciles uncertain pause, resumes source VMM, removes partial
  // files, unlocks vmLocks & snapLocks, and marks snapshot Failed.
  action captureAbort(s: SnapId, uncertainPause: bool): bool = {
    val sRec = snaps.get(s)
    val vm = sRec.sourceVM
    val vmRec = vms.get(vm)
    all {
      isLiveSnap(sRec),
      sRec.phase == SnapCapturing,
      snapLocks.get(s),
      vmLocks.get(vm) == LockCapture(s),
      captureStage.get(s) == CapPaused,
      snaps' = snaps.set(s, { ...sRec, phase: SnapFailed, filesPresent: false }),
      vmm' = vmm.set(vm, if (vmRec.wantsPaused) VMMPaused else VMMRunning),
      vmLocks' = vmLocks.set(vm, LockFree),
      snapLocks' = snapLocks.set(s, false),
      captureStage' = captureStage.set(s, CapIdle),
      vms' = vms,
      lastAction' = ActCaptureAbort((s, uncertainPause)),
    }
  }

  // RestoreMicroVM: creates a new Pending VM from a Ready non-deleted snapshot.
  // Target guard: acquires snapshot reference atomically at restore creation
  // time so a concurrent DeleteSnapshot cannot remove files before restore runs.
  action restoreVM(vm: VMId, s: SnapId): bool = {
    val vmRec = vms.get(vm)
    val sRec = snaps.get(s)
    all {
      vmRec.state == VMAbsent,
      vmLocks.get(vm) == LockFree,
      isLiveSnap(sRec),
      sRec.phase == SnapReady,
      sRec.filesPresent,
      vms' = vms.set(vm, {
        state: VMPending,
        deleted: false,
        wantsPaused: false,
        restoredFrom: s,
        restorePending: true,
        restoreFailed: false,
        everDeleted: false,
        version: 1,
      }),
      snaps' = snaps.set(s, { ...sRec, refs: sRec.refs.union(Set(vm)) }),
      vmm' = vmm,
      vmLocks' = vmLocks,
      snapLocks' = snapLocks,
      captureStage' = captureStage,
      lastAction' = ActRestoreVM((vm, s)),
    }
  }

  // DeleteSnapshot: refuses InProgress snapshots; removes dir immediately when
  // unreferenced, or marks deleted while retaining files for live restored VMs.
  action deleteSnapshot(s: SnapId): bool = {
    val sRec = snaps.get(s)
    all {
      isLiveSnap(sRec),
      not(isInProgress(sRec.phase)),
      not(snapLocks.get(s)),
      snaps' = if (sRec.refs == Set()) {
        snaps.set(s, emptySnap)
      } else {
        snaps.set(s, { ...sRec, deleted: true })
      },
      vms' = vms,
      vmm' = vmm,
      vmLocks' = vmLocks,
      snapLocks' = snapLocks,
      captureStage' = captureStage,
      lastAction' = ActDeleteSnapshot(s),
    }
  }

  // Daemon crashes and restarts, running RecoverSnapshots on startup:
  // - All in-memory locks are lost.
  // - Every in-progress snapshot from before the restart is marked Failed with
  //   its partial files removed, and its source VMM is resumed if !wantsPaused.
  action daemonCrashAndRecover: bool = {
    val inProgSnaps = SNAP_IDS.filter(s =>
      val r = snaps.get(s)
      isLiveSnap(r) and isInProgress(r.phase)
    )
    val sourcesToResume = inProgSnaps.map(s => snaps.get(s).sourceVM)
    all {
      // Only fire when there is something interesting to recover (in-progress
      // snapshot or live VM) to avoid degenerate empty crash loops in traces.
      inProgSnaps != Set(),
      snaps' = SNAP_IDS.mapBy(s =>
        val r = snaps.get(s)
        if (inProgSnaps.contains(s)) {
          {
            ...r,
            phase: SnapFailed,
            filesPresent: false,
            createdBeforeRestart: true,
          }
        } else {
          r
        }
      ),
      vmm' = VM_IDS.mapBy(vm =>
        val rec = vms.get(vm)
        if (sourcesToResume.contains(vm) and isLiveVM(rec) and not(rec.wantsPaused) and vmm.get(vm) == VMMPaused) {
          VMMRunning
        } else {
          vmm.get(vm)
        }
      ),
      vmLocks' = VM_IDS.mapBy(_ => LockFree),
      snapLocks' = SNAP_IDS.mapBy(_ => false),
      captureStage' = SNAP_IDS.mapBy(_ => CapIdle),
      vms' = vms,
      lastAction' = ActDaemonCrashAndRecover,
    }
  }

  action step = any {
    nondet vm = VM_IDS.oneOf()
    any {
      createVM(vm),
      reconcileVM(vm),
      failRestoreVM(vm),
      pauseVM(vm),
      resumeVM(vm),
      deleteVM(vm),
    },
    nondet s = SNAP_IDS.oneOf()
    nondet vm = VM_IDS.oneOf()
    any {
      createSnapshot(s, vm),
      restoreVM(vm, s),
    },
    nondet s = SNAP_IDS.oneOf()
    any {
      captureBegin(s),
      captureComplete(s),
      captureAbort(s, false),
      captureAbort(s, true),
      deleteSnapshot(s),
    },
    daemonCrashAndRecover,
  }

  // --- Target Safety Invariants ---

  // 1. Once marked deleted, a VM never reverts to Pending, Created, or Paused.
  val invNoDeletedVMResurrection: bool =
    VM_IDS.forall(vm =>
      val rec = vms.get(vm)
      rec.everDeleted implies (rec.deleted and rec.state == VMDeleting)
    )

  // 2. At most one InProgress snapshot exists per source MicroVM.
  val invSingleInProgressSnapshotPerVM: bool =
    VM_IDS.forall(vm => inProgressSnapsFor(vm).size() <= 1)

  // 3. When no capture holds vmLocks[vm], a Created VM with !wantsPaused is
  //    Running and a Paused VM with wantsPaused is Paused.
  val invSourceNotLeftPaused: bool =
    VM_IDS.forall(vm =>
      val rec = vms.get(vm)
      vmLocks.get(vm) == LockFree implies all {
        (rec.state == VMCreated and not(rec.wantsPaused)) implies vmm.get(vm) == VMMRunning,
        (rec.state == VMPaused and rec.wantsPaused) implies vmm.get(vm) == VMMPaused,
      }
    )

  // 4. Snapshot files required by any live restored (or pending-restore) VM
  //    remain present and referenced until that VM is deleted or fails restore.
  val invSnapshotFilesProtectedWhileReferenced: bool =
    VM_IDS.forall(vm =>
      val rec = vms.get(vm)
      (isLiveVM(rec) and rec.restoredFrom != "" and not(rec.restoreFailed)) implies {
        val sRec = snaps.get(rec.restoredFrom)
        sRec.phase == SnapReady and sRec.filesPresent and sRec.refs.contains(vm)
      }
    )

  // 5. An in-progress snapshot is never marked deleted.
  val invInProgressSnapshotNotDeleted: bool =
    SNAP_IDS.forall(s =>
      val rec = snaps.get(s)
      isInProgress(rec.phase) implies not(rec.deleted)
    )

  // 6. Active capture stage matches lock ownership and Capturing phase.
  val invCaptureLockConsistency: bool =
    SNAP_IDS.forall(s =>
      val rec = snaps.get(s)
      (captureStage.get(s) == CapPaused) iff (
        rec.phase == SnapCapturing and
        snapLocks.get(s) and
        vmLocks.get(rec.sourceVM) == LockCapture(s)
      )
    )

  val allInvariants: bool = all {
    invNoDeletedVMResurrection,
    invSingleInProgressSnapshotPerVM,
    invSourceNotLeftPaused,
    invSnapshotFilesProtectedWhileReferenced,
    invInProgressSnapshotNotDeleted,
    invCaptureLockConsistency,
  }

  // --- Deterministic Quint Unit Tests ---

  run happyPathCaptureAndRestoreTest = {
    init
      .then(createVM("vm1"))
      .then(reconcileVM("vm1"))
      .then(createSnapshot("s1", "vm1"))
      .then(captureBegin("s1"))
      .then(captureComplete("s1"))
      .then(restoreVM("vm2", "s1"))
      .then(reconcileVM("vm2"))
      .then(deleteSnapshot("s1"))
      .expect(all {
        allInvariants,
        snaps.get("s1").deleted,
        snaps.get("s1").filesPresent,
      })
      .then(deleteVM("vm2"))
      .then(reconcileVM("vm2"))
      .expect(allInvariants and snaps.get("s1").phase == SnapAbsent)
  }

  run uncertainPauseAbortResumesSourceTest = {
    init
      .then(createVM("vm1"))
      .then(reconcileVM("vm1"))
      .then(createSnapshot("s1", "vm1"))
      .then(captureBegin("s1"))
      .then(captureAbort("s1", true))
      .expect(all {
        allInvariants,
        vmm.get("vm1") == VMMRunning,
        snaps.get("s1").phase == SnapFailed,
        not(snaps.get("s1").filesPresent),
      })
  }

  run crashDuringCaptureRecoversSourceTest = {
    init
      .then(createVM("vm1"))
      .then(reconcileVM("vm1"))
      .then(createSnapshot("s1", "vm1"))
      .then(captureBegin("s1"))
      .then(daemonCrashAndRecover)
      .expect(all {
        allInvariants,
        vmm.get("vm1") == VMMRunning,
        snaps.get("s1").phase == SnapFailed,
        vmLocks.get("vm1") == LockFree,
      })
  }

  run failedRestoreReleasesRefTest = {
    init
      .then(createVM("vm1"))
      .then(reconcileVM("vm1"))
      .then(createSnapshot("s1", "vm1"))
      .then(captureBegin("s1"))
      .then(captureComplete("s1"))
      .then(restoreVM("vm2", "s1"))
      .then(failRestoreVM("vm2"))
      .then(deleteSnapshot("s1"))
      .expect(all {
        allInvariants,
        vms.get("vm2").state == VMFailed,
        snaps.get("s1").phase == SnapAbsent,
      })
  }
}
