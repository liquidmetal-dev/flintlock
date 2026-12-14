package local

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"

	coreerrs "github.com/liquidmetal-dev/flintlock/core/errors"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/internal/spectrace"
)

var specSnapUUIDs = map[string]string{
	"s1": "11111111-1111-1111-1111-111111111111",
	"s2": "22222222-2222-2222-2222-222222222222",
}

func TestSpecTrace_LocalStore(t *testing.T) {
	RegisterTestingT(t)

	traces, err := spectrace.LoadDir(filepath.Join("..", "..", "..", "specs", "snapshot_store", "traces"))
	Expect(err).NotTo(HaveOccurred())

	for _, trace := range traces {
		t.Run(filepath.Base(trace.Path), func(t *testing.T) {
			RegisterTestingT(t)
			replayLocalStoreTrace(t, trace)
		})
	}
}

func replayLocalStoreTrace(t *testing.T, trace *spectrace.Trace) {
	t.Helper()

	ctx := context.Background()
	stateRoot := t.TempDir()

	store, err := New(ctx, stateRoot)
	Expect(err).NotTo(HaveOccurred())

	for _, state := range trace.States {
		tag, val, err := spectrace.Tag(state.Values["lastAction"])
		Expect(err).NotTo(HaveOccurred())

		store = applyLocalStoreAction(t, ctx, stateRoot, store, tag, val)
		assertLocalStoreState(t, ctx, store, state)
	}
}

func applyLocalStoreAction(
	t *testing.T,
	ctx context.Context,
	stateRoot string,
	store *Store,
	tag string,
	val any,
) *Store {
	t.Helper()

	switch tag {
	case "ActInit":
		return store

	case "ActCreateBegin":
		s, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		dir := store.Dir(specSnapUUIDs[s])
		Expect(os.MkdirAll(filepath.Join(dir, refsDir), dirPerm)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(dir, lockName), nil, filePerm)).To(Succeed())

	case "ActCreateFinish":
		s, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		uid := specSnapUUIDs[s]
		// Remove the simulated partial directory and invoke real Store.Create.
		Expect(os.RemoveAll(store.Dir(uid))).To(Succeed())

		vmid, err := models.NewVMID("vm1", "default", "vm1-uid")
		Expect(err).NotTo(HaveOccurred())

		snap := &models.Snapshot{
			UID:       uid,
			Name:      "snap-" + s,
			Namespace: "default",
			Source:    *vmid,
		}
		Expect(store.Create(ctx, snap)).To(Succeed())

	case "ActUpdatePhase":
		pair, err := spectrace.Tuple(val)
		Expect(err).NotTo(HaveOccurred())

		s, err := spectrace.String(pair[0])
		Expect(err).NotTo(HaveOccurred())

		phaseTag, _, err := spectrace.Tag(pair[1])
		Expect(err).NotTo(HaveOccurred())

		uid := specSnapUUIDs[s]
		snap, err := store.Get(ctx, models.SnapshotRef{UID: uid})
		Expect(err).NotTo(HaveOccurred())

		snap.Status.Phase = mapSpecPhase(t, phaseTag)
		Expect(store.Update(ctx, snap)).To(Succeed())

	case "ActWriteCaptureFiles":
		s, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		dir := store.Dir(specSnapUUIDs[s])
		for _, name := range []string{vmstateFile, memoryFile, "root.rw", "root.base", "descriptor.json", "spec.json"} {
			Expect(os.WriteFile(filepath.Join(dir, name), []byte("data"), filePerm)).To(Succeed())
		}

	case "ActNextGeneration":
		s, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		_, err = store.NextGeneration(ctx, specSnapUUIDs[s])
		Expect(err).NotTo(HaveOccurred())

	case "ActAddRef":
		pair, err := spectrace.Tuple(val)
		Expect(err).NotTo(HaveOccurred())

		s, err := spectrace.String(pair[0])
		Expect(err).NotTo(HaveOccurred())
		vm, err := spectrace.String(pair[1])
		Expect(err).NotTo(HaveOccurred())

		Expect(store.AddRef(ctx, specSnapUUIDs[s], vm)).To(Succeed())

	case "ActReleaseRef":
		pair, err := spectrace.Tuple(val)
		Expect(err).NotTo(HaveOccurred())

		s, err := spectrace.String(pair[0])
		Expect(err).NotTo(HaveOccurred())
		vm, err := spectrace.String(pair[1])
		Expect(err).NotTo(HaveOccurred())

		Expect(store.ReleaseRef(ctx, specSnapUUIDs[s], vm)).To(Succeed())

	case "ActRemoveFiles":
		s, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		Expect(store.RemoveFiles(ctx, specSnapUUIDs[s])).To(Succeed())

	case "ActDeleteBegin":
		s, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		// Simulate crash right after Store.Delete writes rec.Deleted = true.
		dir := store.Dir(specSnapUUIDs[s])
		rec, err := readRecord(dir)
		Expect(err).NotTo(HaveOccurred())

		rec.Deleted = true
		Expect(writeRecord(dir, rec)).To(Succeed())

	case "ActDeleteFinish":
		s, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		// Restore Deleted=false and run the real Store.Delete path to completion.
		uid := specSnapUUIDs[s]
		dir := store.Dir(uid)
		rec, err := readRecord(dir)
		Expect(err).NotTo(HaveOccurred())

		rec.Deleted = false
		Expect(writeRecord(dir, rec)).To(Succeed())
		Expect(store.Delete(ctx, uid)).To(Succeed())

	case "ActCrashAndScan":
		reopened, err := New(ctx, stateRoot)
		Expect(err).NotTo(HaveOccurred())

		return reopened

	default:
		t.Fatalf("unhandled local_store action %q", tag)
	}

	return store
}

func assertLocalStoreState(t *testing.T, ctx context.Context, store *Store, state spectrace.State) {
	t.Helper()

	entries, err := spectrace.Map(state.Values["store"])
	Expect(err).NotTo(HaveOccurred())

	for s, rawEntry := range entries {
		rec, err := spectrace.Record(rawEntry)
		Expect(err).NotTo(HaveOccurred())

		dirState, _, err := spectrace.Tag(rec["dirState"])
		Expect(err).NotTo(HaveOccurred())
		phaseTag, _, err := spectrace.Tag(rec["phase"])
		Expect(err).NotTo(HaveOccurred())
		wantGen, err := spectrace.Int(rec["gen"])
		Expect(err).NotTo(HaveOccurred())
		wantRefs, err := spectrace.StringSet(rec["refs"])
		Expect(err).NotTo(HaveOccurred())
		wantRetained, err := spectrace.Bool(rec["retainedFiles"])
		Expect(err).NotTo(HaveOccurred())
		wantUnretained, err := spectrace.Bool(rec["unretainedFiles"])
		Expect(err).NotTo(HaveOccurred())

		uid := specSnapUUIDs[s]
		dir := store.Dir(uid)

		gotSnap, getErr := store.Get(ctx, models.SnapshotRef{UID: uid})

		if dirState == "DirLive" {
			Expect(getErr).NotTo(HaveOccurred(), "step %d snap %s should be visible", state.Index, s)
			Expect(gotSnap.Status.Phase).To(Equal(mapSpecPhase(t, phaseTag)))

			diskRec, err := readRecord(dir)
			Expect(err).NotTo(HaveOccurred())
			Expect(diskRec.Generation).To(Equal(wantGen))
		} else {
			Expect(coreerrs.IsSnapshotNotFound(getErr)).To(BeTrue(),
				"step %d snap %s (%s) should not be visible to Get, got err=%v", state.Index, s, dirState, getErr)
		}

		_, statErr := os.Stat(dir)
		if dirState == "DirAbsent" {
			Expect(os.IsNotExist(statErr)).To(BeTrue(), "step %d snap %s dir should be absent", state.Index, s)

			continue
		}

		Expect(statErr).NotTo(HaveOccurred(), "step %d snap %s dir should exist", state.Index, s)

		assertFileExists(t, filepath.Join(dir, vmstateFile), wantRetained, state.Index, s)
		assertFileExists(t, filepath.Join(dir, memoryFile), wantRetained, state.Index, s)
		assertFileExists(t, filepath.Join(dir, "root.rw"), wantUnretained, state.Index, s)
		assertFileExists(t, filepath.Join(dir, "descriptor.json"), wantUnretained, state.Index, s)

		refEntries, err := os.ReadDir(filepath.Join(dir, refsDir))
		Expect(err).NotTo(HaveOccurred())

		gotRefs := make(map[string]bool, len(refEntries))
		for _, entry := range refEntries {
			gotRefs[entry.Name()] = true
		}

		Expect(gotRefs).To(Equal(wantRefs), "step %d snap %s refs mismatch", state.Index, s)
	}
}

func assertFileExists(t *testing.T, path string, want bool, step int, snap string) {
	t.Helper()

	_, err := os.Stat(path)
	if want {
		Expect(err).NotTo(HaveOccurred(), "step %d snap %s expected %s to exist", step, snap, filepath.Base(path))
	} else {
		Expect(os.IsNotExist(err)).To(BeTrue(), "step %d snap %s expected %s not to exist", step, snap, filepath.Base(path))
	}
}

func mapSpecPhase(t *testing.T, tag string) models.SnapshotPhase {
	t.Helper()

	switch tag {
	case "PhasePending":
		return models.SnapshotPhasePending
	case "PhaseCapturing":
		return models.SnapshotPhaseCapturing
	case "PhaseReady":
		return models.SnapshotPhaseReady
	case "PhaseFailed":
		return models.SnapshotPhaseFailed
	default:
		t.Fatalf("unknown spec phase %q", tag)

		return ""
	}
}
