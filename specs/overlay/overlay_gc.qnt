// Quint formal specification for flintlock's Overlay Volume Base Cache,
// Reflinking, Snapshot Capture/Restore, and Concurrent GC (Tier 2).
//
// Models target safety invariants for infrastructure/volume/overlay/:
//   - Builder.Build & fsIndex (builder.go, index.go)
//   - Service.Create & Service.Release (service.go)
//   - Service.Capture & Service.Restore (capture.go)
//   - Service.Sweep & ClearScratch (sweep.go)
//
// Known discrepancies between these target invariants and the current Go
// implementation are tracked in specs/KNOWN_GAPS.md.

module overlay_gc {
  type VMId = str
  type SnapId = str
  type BaseKey = str
  type BaseDigest = str

  type BaseFile = {
    present: bool,
    modTime: int,
  }

  type IndexEntry = {
    present: bool,
    digest: str,
    lastUse: int,
  }

  type ActionLog =
    | ActInit
    | ActCreateVolume((VMId, BaseKey))
    | ActReleaseVolume(VMId)
    | ActCaptureVolume((SnapId, VMId))
    | ActRestoreVolume((VMId, SnapId))
    | ActRemoveSnapshot(SnapId)
    | ActTickClock
    | ActSweep
    | ActInterruptedBuild(BaseKey)
    | ActClearScratch

  pure val VM_IDS: Set[VMId] = Set("vm1", "vm2")
  pure val SNAP_IDS: Set[SnapId] = Set("s1", "s2")
  // imgA and imgA_alias share digest "dA" to exercise content-addressed base sharing.
  pure val BASE_KEYS: Set[BaseKey] = Set("imgA", "imgA_alias", "imgB")
  pure val BASE_DIGESTS: Set[BaseDigest] = Set("dA", "dB")
  pure val RETENTION: int = 2

  pure def digestOf(key: BaseKey): BaseDigest =
    if (key == "imgB") "dB" else "dA"

  pure val absentBase: BaseFile = { present: false, modTime: 0 }
  pure val absentIndex: IndexEntry = { present: false, digest: "", lastUse: 0 }

  var bases: BaseDigest -> BaseFile
  var index: BaseKey -> IndexEntry
  var vmBase: VMId -> str
  var vmRW: VMId -> str
  var snapBase: SnapId -> str
  var snapRW: SnapId -> str
  var scratchFiles: Set[str]
  var clock: int
  var lastAction: ActionLog

  def isReferenced(d: BaseDigest): bool =
    VM_IDS.exists(vm => vmBase.get(vm) == d) or
    SNAP_IDS.exists(s => snapBase.get(s) == d)

  def keyStillProtected(k: BaseKey, cutoff: int): bool =
    val e = index.get(k)
    e.present and (isReferenced(e.digest) or e.lastUse > cutoff)

  action init = all {
    bases' = BASE_DIGESTS.mapBy(_ => absentBase),
    index' = BASE_KEYS.mapBy(_ => absentIndex),
    vmBase' = VM_IDS.mapBy(_ => ""),
    vmRW' = VM_IDS.mapBy(_ => ""),
    snapBase' = SNAP_IDS.mapBy(_ => ""),
    snapRW' = SNAP_IDS.mapBy(_ => ""),
    scratchFiles' = Set(),
    clock' = 0,
    lastAction' = ActInit,
  }

  // Service.Create: builds or touches base for key, links root.base, reflinks
  // root.rw (keeping an existing root.rw over the same base).
  action createVolume(vm: VMId, key: BaseKey): bool = {
    val d = digestOf(key)
    val b = bases.get(d)
    all {
      // Only create when VM has no volume yet, or idempotently on the same base.
      vmRW.get(vm) == "" or vmRW.get(vm) == d,
      bases' = if (b.present) bases else bases.set(d, { present: true, modTime: clock }),
      index' = index.set(key, { present: true, digest: d, lastUse: clock }),
      vmBase' = vmBase.set(vm, d),
      vmRW' = vmRW.set(vm, d),
      snapBase' = snapBase,
      snapRW' = snapRW,
      scratchFiles' = scratchFiles,
      clock' = clock,
      lastAction' = ActCreateVolume((vm, key)),
    }
  }

  pure def computeSweep(
    curBases: BaseDigest -> BaseFile,
    curIndex: BaseKey -> IndexEntry,
    curVMBase: VMId -> str,
    curSnapBase: SnapId -> str,
    curClock: int
  ): { bases: BaseDigest -> BaseFile, index: BaseKey -> IndexEntry } = {
    val cutoff = curClock - RETENTION
    val nextIndex = BASE_KEYS.mapBy(k =>
      val e = curIndex.get(k)
      val ref = VM_IDS.exists(vm => curVMBase.get(vm) == e.digest) or
                SNAP_IDS.exists(s => curSnapBase.get(s) == e.digest)
      if (e.present and not(ref) and e.lastUse <= cutoff) {
        absentIndex
      } else {
        e
      }
    )
    val nextBases = BASE_DIGESTS.mapBy(d =>
      val b = curBases.get(d)
      val ref = VM_IDS.exists(vm => curVMBase.get(vm) == d) or
                SNAP_IDS.exists(s => curSnapBase.get(s) == d)
      val stillIndexed = BASE_KEYS.exists(k =>
        val e = nextIndex.get(k)
        e.present and e.digest == d
      )
      val anyLiveRef = ref or stillIndexed
      val expired = b.modTime <= cutoff or not(stillIndexed)
      if (b.present and not(anyLiveRef) and expired) {
        absentBase
      } else {
        b
      }
    )
    { bases: nextBases, index: nextIndex }
  }

  // Service.Release: removes root.rw and root.base of vm, then runs Sweep
  // (matching infrastructure/volume/overlay/service.go:172).
  action releaseVolume(vm: VMId): bool = {
    val nextVMBase = vmBase.set(vm, "")
    val swept = computeSweep(bases, index, nextVMBase, snapBase, clock)
    all {
      vmBase.get(vm) != "" or vmRW.get(vm) != "",
      vmBase' = nextVMBase,
      vmRW' = vmRW.set(vm, ""),
      bases' = swept.bases,
      index' = swept.index,
      snapBase' = snapBase,
      snapRW' = snapRW,
      scratchFiles' = scratchFiles,
      clock' = clock,
      lastAction' = ActReleaseVolume(vm),
    }
  }

  // Service.Capture: links snap/root.base before cloning vm/root.rw to snap/root.rw.
  action captureVolume(s: SnapId, vm: VMId): bool = {
    val d = vmBase.get(vm)
    all {
      d != "",
      vmRW.get(vm) == d,
      bases.get(d).present,
      snapBase.get(s) == "",
      snapBase' = snapBase.set(s, d),
      snapRW' = snapRW.set(s, d),
      bases' = bases,
      index' = index,
      vmBase' = vmBase,
      vmRW' = vmRW,
      scratchFiles' = scratchFiles,
      clock' = clock,
      lastAction' = ActCaptureVolume((s, vm)),
    }
  }

  // Service.Restore: checks snap/root.base & base exist, touches matching
  // index entries, verifies existing vm/root.rw matches base, links & clones.
  action restoreVolume(vm: VMId, s: SnapId): bool = {
    val d = snapBase.get(s)
    all {
      d != "",
      snapRW.get(s) == d,
      bases.get(d).present,
      vmRW.get(vm) == "" or vmRW.get(vm) == d,
      index' = BASE_KEYS.mapBy(k =>
        val e = index.get(k)
        if (e.present and e.digest == d) { ...e, lastUse: clock } else e
      ),
      vmBase' = vmBase.set(vm, d),
      vmRW' = vmRW.set(vm, d),
      bases' = bases,
      snapBase' = snapBase,
      snapRW' = snapRW,
      scratchFiles' = scratchFiles,
      clock' = clock,
      lastAction' = ActRestoreVolume((vm, s)),
    }
  }

  // Removes a snapshot's captured volume files (e.g. DeleteSnapshot or Abort).
  action removeSnapshot(s: SnapId): bool = all {
    snapBase.get(s) != "" or snapRW.get(s) != "",
    snapBase' = snapBase.set(s, ""),
    snapRW' = snapRW.set(s, ""),
    bases' = bases,
    index' = index,
    vmBase' = vmBase,
    vmRW' = vmRW,
    scratchFiles' = scratchFiles,
    clock' = clock,
    lastAction' = ActRemoveSnapshot(s),
  }

  // Advances logical time so unreferenced bases age past RETENTION.
  action tickClock: bool = all {
    clock < 20,
    clock' = clock + 1,
    bases' = bases,
    index' = index,
    vmBase' = vmBase,
    vmRW' = vmRW,
    snapBase' = snapBase,
    snapRW' = snapRW,
    scratchFiles' = scratchFiles,
    lastAction' = ActTickClock,
  }

  // Target Service.Sweep: removes expired unreferenced index entries, and
  // removes a content-addressed base file ONLY when no VM, no snapshot, and no
  // surviving index entry references its digest (and orphan base is past cutoff).
  action sweep: bool = {
    val swept = computeSweep(bases, index, vmBase, snapBase, clock)
    all {
      swept.index != index or swept.bases != bases,
      index' = swept.index,
      bases' = swept.bases,
      vmBase' = vmBase,
      vmRW' = vmRW,
      snapBase' = snapBase,
      snapRW' = snapRW,
      scratchFiles' = scratchFiles,
      clock' = clock,
      lastAction' = ActSweep,
    }
  }

  // Simulates a crash mid-build leaving only scratch files (never partial bases).
  action interruptedBuild(key: BaseKey): bool = all {
    not(scratchFiles.contains(key)),
    scratchFiles' = scratchFiles.union(Set(key)),
    bases' = bases,
    index' = index,
    vmBase' = vmBase,
    vmRW' = vmRW,
    snapBase' = snapBase,
    snapRW' = snapRW,
    clock' = clock,
    lastAction' = ActInterruptedBuild(key),
  }

  // Startup ClearScratch removes abandoned scratch entries without affecting live files.
  action clearScratch: bool = all {
    scratchFiles != Set(),
    scratchFiles' = Set(),
    bases' = bases,
    index' = index,
    vmBase' = vmBase,
    vmRW' = vmRW,
    snapBase' = snapBase,
    snapRW' = snapRW,
    clock' = clock,
    lastAction' = ActClearScratch,
  }

  action step = any {
    nondet vm = VM_IDS.oneOf()
    nondet key = BASE_KEYS.oneOf()
    createVolume(vm, key),
    nondet vm = VM_IDS.oneOf()
    releaseVolume(vm),
    nondet s = SNAP_IDS.oneOf()
    nondet vm = VM_IDS.oneOf()
    any {
      captureVolume(s, vm),
      restoreVolume(vm, s),
    },
    nondet s = SNAP_IDS.oneOf()
    removeSnapshot(s),
    tickClock,
    sweep,
    nondet key = BASE_KEYS.oneOf()
    interruptedBuild(key),
    clearScratch,
  }

  // --- Target Safety Invariants ---

  // 1. No live VM root.base symlink ever dangles.
  val invNoDanglingVMLink: bool =
    VM_IDS.forall(vm => vmBase.get(vm) != "" implies bases.get(vmBase.get(vm)).present)

  // 2. No live snapshot root.base symlink ever dangles.
  val invNoDanglingSnapLink: bool =
    SNAP_IDS.forall(s => snapBase.get(s) != "" implies bases.get(snapBase.get(s)).present)

  // 3. Every VM root.rw matches its root.base digest.
  val invVMRWMatchesBase: bool =
    VM_IDS.forall(vm => vmRW.get(vm) != "" implies vmBase.get(vm) == vmRW.get(vm))

  // 4. Every snapshot root.rw matches its root.base digest.
  val invSnapRWMatchesBase: bool =
    SNAP_IDS.forall(s => snapRW.get(s) != "" implies snapBase.get(s) == snapRW.get(s))

  // 5. Every live by-source index entry points to an existing base file.
  val invIndexTargetExists: bool =
    BASE_KEYS.forall(k =>
      val e = index.get(k)
      e.present implies bases.get(e.digest).present
    )

  val allInvariants: bool = all {
    invNoDanglingVMLink,
    invNoDanglingSnapLink,
    invVMRWMatchesBase,
    invSnapRWMatchesBase,
    invIndexTargetExists,
  }

  // --- Deterministic Quint Unit Tests ---

  // Two keys ("imgA" and "imgA_alias") share digest "dA". Even after "imgA"
  // expires, sweeping "imgA" must NOT delete "dA" while "imgA_alias" is fresh.
  run sharedDigestProtectedBySecondKeyTest = {
    init
      .then(createVolume("vm1", "imgA"))
      .then(releaseVolume("vm1"))
      .then(tickClock)
      .then(createVolume("vm2", "imgA_alias"))
      .then(releaseVolume("vm2"))
      .then(tickClock)
      .then(sweep)
      .expect(all {
        allInvariants,
        not(index.get("imgA").present),
        index.get("imgA_alias").present,
        bases.get("dA").present,
      })
  }

  // A snapshot protects a base from sweep even after the source VM is released
  // and retention elapses, allowing a later restore to succeed.
  run snapshotProtectsBaseFromSweepTest = {
    init
      .then(createVolume("vm1", "imgB"))
      .then(captureVolume("s1", "vm1"))
      .then(releaseVolume("vm1"))
      .then(tickClock)
      .then(tickClock)
      .then(tickClock)
      .then(restoreVolume("vm2", "s1"))
      .then(removeSnapshot("s1"))
      .expect(all {
        allInvariants,
        bases.get("dB").present,
        vmBase.get("vm2") == "dB",
      })
  }

  run clearScratchPreservesLiveVolumesTest = {
    init
      .then(createVolume("vm1", "imgA"))
      .then(interruptedBuild("imgB"))
      .then(clearScratch)
      .expect(all {
        allInvariants,
        scratchFiles == Set(),
        bases.get("dA").present,
        vmBase.get("vm1") == "dA",
      })
  }
}
