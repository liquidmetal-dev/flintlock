package overlay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	"github.com/opencontainers/go-digest"
	"golang.org/x/sys/unix"

	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/internal/spectrace"
)

// sharedDigestBuilder maps "imgA" and "imgA_alias" to distinct baseKeys that
// resolve to the same content-addressed base digest ("dA"), while "imgB"
// resolves to "dB", mirroring specs/overlay/overlay_gc.qnt.
type sharedDigestBuilder struct {
	root  string
	index baseIndex
}

func (b *sharedDigestBuilder) key(imageRef string) baseKey {
	sum := sha256.Sum256([]byte("spec-chain:" + imageRef))

	return baseKey{
		ChainID: digest.NewDigestFromBytes(digest.SHA256, sum[:]),
		Profile: ProfileNameErofsV1,
	}
}

func specBaseDigest(specDigest string) string {
	sum := sha256.Sum256([]byte("spec-base:" + specDigest))

	return hex.EncodeToString(sum[:])
}

func specImageDigest(imageRef string) string {
	if imageRef == "imgB" {
		return "dB"
	}

	return "dA"
}

func (b *sharedDigestBuilder) Build(ctx context.Context, in LayerInput) (*Base, error) {
	key := b.key(in.ImageRef)

	release, err := b.index.Lock(ctx, key)
	if err != nil {
		return nil, err
	}

	defer func() { _ = release() }()

	if base, err := b.index.Lookup(key); err == nil {
		return base, b.index.Touch(key)
	}

	dName := specImageDigest(in.ImageRef)
	content := []byte("spec-base:" + dName)
	hexSum := specBaseDigest(dName)
	path := filepath.Join(b.root, basesDir, hexSum+baseExt)

	if _, err := os.Lstat(path); os.IsNotExist(err) {
		if err := os.WriteFile(path, content, basePerm); err != nil {
			return nil, err
		}
	}

	if err := b.index.Record(key, path); err != nil {
		return nil, err
	}

	return &Base{
		Digest:  hexSum,
		Path:    path,
		ChainID: key.ChainID,
		Profile: key.Profile,
	}, nil
}

func TestSpecTrace_OverlayGC(t *testing.T) {
	RegisterTestingT(t)

	traces, err := spectrace.LoadDir(filepath.Join("..", "..", "..", "specs", "overlay", "traces"))
	Expect(err).NotTo(HaveOccurred())

	for _, trace := range traces {
		t.Run(filepath.Base(trace.Path), func(t *testing.T) {
			RegisterTestingT(t)
			replayOverlayTrace(t, trace)
		})
	}
}

func replayOverlayTrace(t *testing.T, trace *spectrace.Trace) {
	t.Helper()

	ctx := context.Background()
	root := t.TempDir()
	env := newTestService(t, root)
	builder := &sharedDigestBuilder{root: root, index: env.svc.index}
	env.svc.builder = builder
	// RETENTION=2 ticks where each tick ages timestamps by 1h. Using 1h50m
	// avoids wall-clock boundary flakiness at exactly 2 ticks.
	env.svc.retention = 110 * time.Minute

	for i, state := range trace.States {
		tag, val, err := spectrace.Tag(state.Values["lastAction"])
		Expect(err).NotTo(HaveOccurred())

		var prevState *spectrace.State
		if i > 0 {
			prevState = &trace.States[i-1]
		}

		if hitsKnownGap6(t, tag, prevState, &state) {
			t.Skip("KNOWN GAP #6 (#1464, specs/KNOWN_GAPS.md): sweepEntry removes a shared content-addressed base file " +
				"while another fresh by-source key still references it")
		}

		applyOverlayAction(t, ctx, env, tag, val)
		assertOverlayState(t, env, builder, state)
	}
}

// hitsKnownGap6 detects when a sweep or release expires one by-source key whose
// content-addressed digest is still protected by another surviving key.
// See specs/KNOWN_GAPS.md#6.
func hitsKnownGap6(t *testing.T, tag string, prev, cur *spectrace.State) bool {
	t.Helper()

	if prev == nil || (tag != "ActSweep" && tag != "ActReleaseVolume") {
		return false
	}

	prevIdx, err := spectrace.Map(prev.Values["index"])
	Expect(err).NotTo(HaveOccurred())
	curIdx, err := spectrace.Map(cur.Values["index"])
	Expect(err).NotTo(HaveOccurred())
	curBases, err := spectrace.Map(cur.Values["bases"])
	Expect(err).NotTo(HaveOccurred())

	// Check if any key was removed while its base survived in the target spec.
	for k, rawPrev := range prevIdx {
		pRec, err := spectrace.Record(rawPrev)
		Expect(err).NotTo(HaveOccurred())
		cRec, err := spectrace.Record(curIdx[k])
		Expect(err).NotTo(HaveOccurred())

		wasPresent, err := spectrace.Bool(pRec["present"])
		Expect(err).NotTo(HaveOccurred())
		nowPresent, err := spectrace.Bool(cRec["present"])
		Expect(err).NotTo(HaveOccurred())

		if !wasPresent || nowPresent {
			continue
		}

		dName, err := spectrace.String(pRec["digest"])
		Expect(err).NotTo(HaveOccurred())
		bRec, err := spectrace.Record(curBases[dName])
		Expect(err).NotTo(HaveOccurred())
		baseSurvives, err := spectrace.Bool(bRec["present"])
		Expect(err).NotTo(HaveOccurred())

		if baseSurvives {
			return true
		}
	}

	return false
}

func applyOverlayAction(t *testing.T, ctx context.Context, env *testEnv, tag string, val any) {
	t.Helper()

	switch tag {
	case "ActInit":
		return

	case "ActCreateVolume":
		pair, err := spectrace.Tuple(val)
		Expect(err).NotTo(HaveOccurred())
		vm, err := spectrace.String(pair[0])
		Expect(err).NotTo(HaveOccurred())
		key, err := spectrace.String(pair[1])
		Expect(err).NotTo(HaveOccurred())

		_, err = env.svc.Create(ctx, ports.VolumeCreateInput{
			VolumeRef: vmRef(vm),
			ImageRef:  key,
			SizeMB:    128,
		})
		Expect(err).NotTo(HaveOccurred())

	case "ActReleaseVolume":
		vm, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		Expect(env.svc.Release(ctx, vmRef(vm))).To(Succeed())

	case "ActCaptureVolume":
		pair, err := spectrace.Tuple(val)
		Expect(err).NotTo(HaveOccurred())
		snap, err := spectrace.String(pair[0])
		Expect(err).NotTo(HaveOccurred())
		vm, err := spectrace.String(pair[1])
		Expect(err).NotTo(HaveOccurred())

		snapDir := filepath.Join(env.root, snapshotsDir, snap)
		_, err = env.svc.Capture(ctx, vmRef(vm), snapDir)
		Expect(err).NotTo(HaveOccurred())

	case "ActRestoreVolume":
		pair, err := spectrace.Tuple(val)
		Expect(err).NotTo(HaveOccurred())
		vm, err := spectrace.String(pair[0])
		Expect(err).NotTo(HaveOccurred())
		snap, err := spectrace.String(pair[1])
		Expect(err).NotTo(HaveOccurred())

		snapDir := filepath.Join(env.root, snapshotsDir, snap)
		_, err = env.svc.Restore(ctx, ports.VolumeRestoreInput{
			VolumeRef:   vmRef(vm),
			SnapshotDir: snapDir,
		})
		Expect(err).NotTo(HaveOccurred())

	case "ActRemoveSnapshot":
		snap, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		Expect(os.RemoveAll(filepath.Join(env.root, snapshotsDir, snap))).To(Succeed())

	case "ActTickClock":
		ageOverlayTimestamps(t, env.root, time.Hour)

	case "ActSweep":
		Expect(env.svc.Sweep(ctx)).To(Succeed())

	case "ActInterruptedBuild":
		key, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		scratch := filepath.Join(env.root, scratchDir, "base-"+key)
		Expect(os.MkdirAll(scratch, dirPerm)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(scratch, "partial.erofs"), []byte("partial"), 0o600)).To(Succeed())

	case "ActClearScratch":
		Expect(ClearScratch(env.root)).To(Succeed())

	default:
		t.Fatalf("unhandled overlay action %q", tag)
	}
}

func ageOverlayTimestamps(t *testing.T, root string, delta time.Duration) {
	t.Helper()

	links, err := filepath.Glob(filepath.Join(root, basesDir, bySourceDir, "*", "*"))
	Expect(err).NotTo(HaveOccurred())

	for _, link := range links {
		info, err := os.Lstat(link)
		Expect(err).NotTo(HaveOccurred())

		older := info.ModTime().Add(-delta)
		tv := unix.NsecToTimeval(older.UnixNano())
		Expect(unix.Lutimes(link, []unix.Timeval{tv, tv})).To(Succeed())
	}

	files, err := filepath.Glob(filepath.Join(root, basesDir, "*"+baseExt))
	Expect(err).NotTo(HaveOccurred())

	for _, file := range files {
		info, err := os.Stat(file)
		Expect(err).NotTo(HaveOccurred())

		older := info.ModTime().Add(-delta)
		Expect(os.Chtimes(file, older, older)).To(Succeed())
	}
}

func assertOverlayState(t *testing.T, env *testEnv, builder *sharedDigestBuilder, state spectrace.State) {
	t.Helper()

	basesMap, err := spectrace.Map(state.Values["bases"])
	Expect(err).NotTo(HaveOccurred())

	for dName, raw := range basesMap {
		rec, err := spectrace.Record(raw)
		Expect(err).NotTo(HaveOccurred())
		wantPresent, err := spectrace.Bool(rec["present"])
		Expect(err).NotTo(HaveOccurred())

		basePath := filepath.Join(env.root, basesDir, specBaseDigest(dName)+baseExt)
		_, statErr := os.Stat(basePath)
		if wantPresent {
			Expect(statErr).NotTo(HaveOccurred(), "step %d base %s should exist", state.Index, dName)
		} else {
			Expect(os.IsNotExist(statErr)).To(BeTrue(), "step %d base %s should be absent", state.Index, dName)
		}
	}

	indexMap, err := spectrace.Map(state.Values["index"])
	Expect(err).NotTo(HaveOccurred())

	for keyName, raw := range indexMap {
		rec, err := spectrace.Record(raw)
		Expect(err).NotTo(HaveOccurred())
		wantPresent, err := spectrace.Bool(rec["present"])
		Expect(err).NotTo(HaveOccurred())

		key := builder.key(keyName)
		if wantPresent {
			_, lookupErr := env.svc.index.Lookup(key)
			Expect(lookupErr).NotTo(HaveOccurred(), "step %d index key %s should exist", state.Index, keyName)
		} else {
			linkPath := filepath.Join(env.root, basesDir, bySourceDir, key.ChainID.String(), key.Profile)
			_, lstatErr := os.Lstat(linkPath)
			Expect(os.IsNotExist(lstatErr)).To(BeTrue(),
				"step %d index key %s symlink should be absent (not dangling)", state.Index, keyName)
		}
	}

	vmBaseMap, err := spectrace.Map(state.Values["vmBase"])
	Expect(err).NotTo(HaveOccurred())

	for vm, raw := range vmBaseMap {
		wantDigest, err := spectrace.String(raw)
		Expect(err).NotTo(HaveOccurred())

		linkPath := filepath.Join(env.svc.volumesDir(vmRef(vm).VMID), baseLinkName)
		assertOverlayBaseLink(t, env.svc, linkPath, wantDigest, state.Index, "vm "+vm)
	}

	vmRWMap, err := spectrace.Map(state.Values["vmRW"])
	Expect(err).NotTo(HaveOccurred())

	for vm, raw := range vmRWMap {
		wantDigest, err := spectrace.String(raw)
		Expect(err).NotTo(HaveOccurred())

		rwPath := filepath.Join(env.svc.volumesDir(vmRef(vm).VMID), rwDiskName)
		assertOverlayRWFile(t, rwPath, wantDigest != "", state.Index, "vm "+vm)
	}

	snapBaseMap, err := spectrace.Map(state.Values["snapBase"])
	Expect(err).NotTo(HaveOccurred())

	for snap, raw := range snapBaseMap {
		wantDigest, err := spectrace.String(raw)
		Expect(err).NotTo(HaveOccurred())

		linkPath := filepath.Join(env.root, snapshotsDir, snap, baseLinkName)
		assertOverlayBaseLink(t, env.svc, linkPath, wantDigest, state.Index, "snapshot "+snap)
	}

	snapRWMap, err := spectrace.Map(state.Values["snapRW"])
	Expect(err).NotTo(HaveOccurred())

	for snap, raw := range snapRWMap {
		wantDigest, err := spectrace.String(raw)
		Expect(err).NotTo(HaveOccurred())

		rwPath := filepath.Join(env.root, snapshotsDir, snap, rwDiskName)
		assertOverlayRWFile(t, rwPath, wantDigest != "", state.Index, "snapshot "+snap)
	}

	scratchSet, err := spectrace.StringSet(state.Values["scratchFiles"])
	Expect(err).NotTo(HaveOccurred())

	entries, err := os.ReadDir(filepath.Join(env.root, scratchDir))
	Expect(err).NotTo(HaveOccurred())
	Expect(entries).To(HaveLen(len(scratchSet)), "step %d scratch entries count mismatch", state.Index)
}

func assertOverlayBaseLink(t *testing.T, svc *Service, linkPath, wantDigest string, step int, owner string) {
	t.Helper()

	if wantDigest == "" {
		_, lstatErr := os.Lstat(linkPath)
		Expect(os.IsNotExist(lstatErr)).To(BeTrue(),
			"step %d %s root.base symlink should be absent", step, owner)

		return
	}

	gotDigest, linkErr := svc.linkedBase(linkPath)
	Expect(linkErr).NotTo(HaveOccurred(), "step %d %s root.base symlink should exist", step, owner)
	Expect(gotDigest).To(Equal(specBaseDigest(wantDigest)), "step %d %s root.base target mismatch", step, owner)
}

func assertOverlayRWFile(t *testing.T, rwPath string, wantPresent bool, step int, owner string) {
	t.Helper()

	_, statErr := os.Stat(rwPath)
	if wantPresent {
		Expect(statErr).NotTo(HaveOccurred(), "step %d %s root.rw should exist", step, owner)
	} else {
		Expect(os.IsNotExist(statErr)).To(BeTrue(), "step %d %s root.rw should be absent", step, owner)
	}
}
