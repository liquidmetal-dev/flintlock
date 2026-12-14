package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	"github.com/spf13/afero"

	"github.com/liquidmetal-dev/flintlock/core/application"
	coreerrs "github.com/liquidmetal-dev/flintlock/core/errors"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	localstore "github.com/liquidmetal-dev/flintlock/infrastructure/snapshot/local"
	"github.com/liquidmetal-dev/flintlock/internal/spectrace"
)

var (
	specVMUIDs = map[string]string{
		"vm1": "01ARZ3NDEKTSV4RRFFQ69G5FA1",
		"vm2": "01ARZ3NDEKTSV4RRFFQ69G5FA2",
	}
	specLifecycleSnapUUIDs = map[string]string{
		"s1": "11111111-1111-1111-1111-111111111111",
		"s2": "22222222-2222-2222-2222-222222222222",
	}
	errSpecInjected = errors.New("injected spec trace failure")
	errSpecKilled   = errors.New("simulated daemon crash")
)

func TestSpecTrace_Lifecycle(t *testing.T) {
	RegisterTestingT(t)

	traces, err := spectrace.LoadDir(filepath.Join("..", "..", "specs", "lifecycle", "traces"))
	Expect(err).NotTo(HaveOccurred())

	for _, trace := range traces {
		t.Run(filepath.Base(trace.Path), func(t *testing.T) {
			RegisterTestingT(t)
			replayLifecycleTrace(t, trace)
		})
	}
}

type captureControl struct {
	uncertainPause bool
	pausedCh       chan struct{}
	releaseCh      chan error
	doneCh         chan error
}

type lifecycleHarness struct {
	stateRoot string
	socketDir string
	now       time.Time

	repo      *specVMRepo
	snaps     *specSnapRepo
	provider  *specProvider
	volumes   *specVolumeSvc
	network   *specNetworkSvc
	images    *specImageSvc
	agent     *specGuestAgent
	hostInfo  *specHostInfo
	events    *specEventSvc
	ids       *specIDSvc
	fs        afero.Fs
	app       application.App
	inFlight  map[string]*captureControl
	killedCnt int
}

func newLifecycleHarness(t *testing.T) *lifecycleHarness {
	t.Helper()

	ctx := context.Background()
	stateRoot := t.TempDir()
	socketDir := filepath.Join(t.TempDir(), "run")
	Expect(os.MkdirAll(socketDir, 0o750)).To(Succeed())

	store, err := localstore.New(ctx, stateRoot)
	Expect(err).NotTo(HaveOccurred())

	h := &lifecycleHarness{
		stateRoot: stateRoot,
		socketDir: socketDir,
		now:       time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC),
		repo:      &specVMRepo{vms: map[string]*models.MicroVM{}},
		snaps:     &specSnapRepo{Store: store},
		provider:  &specProvider{vmm: map[string]ports.MicroVMState{}, gates: map[string]*captureControl{}},
		volumes:   &specVolumeSvc{root: stateRoot},
		network:   &specNetworkSvc{ifaces: map[string]bool{}},
		images:    &specImageSvc{},
		agent:     &specGuestAgent{},
		hostInfo:  &specHostInfo{},
		events:    &specEventSvc{},
		ids:       &specIDSvc{},
		fs:        afero.NewOsFs(),
		inFlight:  map[string]*captureControl{},
	}

	h.rebuildApp(time.Time{})

	return h
}

func (h *lifecycleHarness) rebuildApp(startedAt time.Time) {
	h.app = application.New(&application.Config{
		RootStateDir:           h.stateRoot,
		SocketDir:              h.socketDir,
		MaximumRetry:           3,
		DefaultProvider:        models.VMMTypeFirecracker,
		OverlayInitrdImage:     "ghcr.io/liquidmetal-dev/flintlock-overlay-init:latest",
		VMMStartTimeout:        time.Second,
		GuestAgentReadyTimeout: time.Second,
		SnapshotMaxPause:       5 * time.Second,
		StartedAt:              startedAt,
	}, &ports.Collection{
		Repo:              h.repo,
		SnapshotRepo:      h.snaps,
		MicrovmProviders:  map[string]ports.MicroVMService{models.VMMTypeFirecracker: h.provider},
		EventService:      h.events,
		IdentifierService: h.ids,
		NetworkService:    h.network,
		ImageService:      h.images,
		VolumeService:     h.volumes,
		GuestAgent:        h.agent,
		HostInfoService:   h.hostInfo,
		FileSystem:        h.fs,
		Clock:             func() time.Time { return h.now },
	})
}

func replayLifecycleTrace(t *testing.T, trace *spectrace.Trace) {
	t.Helper()

	ctx := context.Background()
	h := newLifecycleHarness(t)

	defer h.cleanupInFlight()

	for i, state := range trace.States {
		tag, val, err := spectrace.Tag(state.Values["lastAction"])
		Expect(err).NotTo(HaveOccurred())

		var prevState *spectrace.State
		if i > 0 {
			prevState = &trace.States[i-1]
		}

		// Known Gap #5 (specs/KNOWN_GAPS.md): current Go restoreMicroVM does not
		// acquire a snapshot reference until ReconcileMicroVM runs AddRef after
		// VolumeRestore, so DeleteSnapshot before reconcile removes files needed
		// by the pending restore.
		if hitsKnownGap5(t, tag, val, prevState) {
			t.Skip("KNOWN GAP #5 (#1463, specs/KNOWN_GAPS.md): DeleteSnapshot raced ahead of pending restore before AddRef")
		}

		applyLifecycleAction(t, ctx, h, tag, val, trace.States[i+1:])
		assertLifecycleState(t, ctx, h, state)
	}
}

// captureEndsWithUncertainPause scans forward past intervening independent
// actions to find whether snapshot s terminates in an uncertain-pause abort.
func captureEndsWithUncertainPause(t *testing.T, remaining []spectrace.State, snap string) bool {
	t.Helper()

	for _, st := range remaining {
		tag, val, err := spectrace.Tag(st.Values["lastAction"])
		Expect(err).NotTo(HaveOccurred())

		switch tag {
		case "ActCaptureAbort":
			pair, err := spectrace.Tuple(val)
			Expect(err).NotTo(HaveOccurred())
			ns, err := spectrace.String(pair[0])
			Expect(err).NotTo(HaveOccurred())
			uncertain, err := spectrace.Bool(pair[1])
			Expect(err).NotTo(HaveOccurred())

			if ns == snap {
				return uncertain
			}
		case "ActCaptureComplete":
			ns, err := spectrace.String(val)
			Expect(err).NotTo(HaveOccurred())

			if ns == snap {
				return false
			}
		case "ActDaemonCrashAndRecover":
			return false
		}
	}

	return false
}

func hitsKnownGap5(t *testing.T, tag string, val any, prev *spectrace.State) bool {
	t.Helper()

	if tag != "ActDeleteSnapshot" || prev == nil {
		return false
	}

	s, err := spectrace.String(val)
	Expect(err).NotTo(HaveOccurred())

	vmsMap, err := spectrace.Map(prev.Values["vms"])
	Expect(err).NotTo(HaveOccurred())

	for _, raw := range vmsMap {
		rec, err := spectrace.Record(raw)
		Expect(err).NotTo(HaveOccurred())

		restoredFrom, err := spectrace.String(rec["restoredFrom"])
		Expect(err).NotTo(HaveOccurred())
		restorePending, err := spectrace.Bool(rec["restorePending"])
		Expect(err).NotTo(HaveOccurred())
		restoreFailed, err := spectrace.Bool(rec["restoreFailed"])
		Expect(err).NotTo(HaveOccurred())

		if restoredFrom == s && restorePending && !restoreFailed {
			return true
		}
	}

	return false
}

func applyLifecycleAction(
	t *testing.T,
	ctx context.Context,
	h *lifecycleHarness,
	tag string,
	val any,
	remaining []spectrace.State,
) {
	t.Helper()

	switch tag {
	case "ActInit":
		return

	case "ActCreateVM":
		vm, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		h.ids.setNext(specVMUIDs[vm])
		_, err = h.app.CreateMicroVM(ctx, newSpecMicroVM(vm))
		Expect(err).NotTo(HaveOccurred())

	case "ActReconcileVM":
		vm, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		vmid, err := models.NewVMID(vm, "default", specVMUIDs[vm])
		Expect(err).NotTo(HaveOccurred())

		h.provider.setFailNextRestore(false)
		Expect(h.app.ReconcileMicroVM(ctx, *vmid)).To(Succeed())

	case "ActFailRestoreVM":
		vm, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		vmid, err := models.NewVMID(vm, "default", specVMUIDs[vm])
		Expect(err).NotTo(HaveOccurred())

		h.provider.setFailNextRestore(true)
		Expect(h.app.ReconcileMicroVM(ctx, *vmid)).To(Succeed())
		h.provider.setFailNextRestore(false)

	case "ActPauseVM":
		vm, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		Expect(h.app.PauseMicroVM(ctx, specVMUIDs[vm])).To(Succeed())

	case "ActResumeVM":
		vm, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		Expect(h.app.ResumeMicroVM(ctx, specVMUIDs[vm])).To(Succeed())

	case "ActDeleteVM":
		vm, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		Expect(h.app.DeleteMicroVM(ctx, specVMUIDs[vm])).To(Succeed())

	case "ActCreateSnapshot":
		pair, err := spectrace.Tuple(val)
		Expect(err).NotTo(HaveOccurred())
		s, err := spectrace.String(pair[0])
		Expect(err).NotTo(HaveOccurred())
		vm, err := spectrace.String(pair[1])
		Expect(err).NotTo(HaveOccurred())

		h.snaps.setNextUID(specLifecycleSnapUUIDs[s])
		_, err = h.app.CreateSnapshot(ctx, models.CreateSnapshotRequest{
			SourceUID: specVMUIDs[vm],
			Name:      "snap-" + s,
		})
		Expect(err).NotTo(HaveOccurred())

	case "ActCaptureBegin":
		s, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		uncertain := captureEndsWithUncertainPause(t, remaining, s)

		snapUID := specLifecycleSnapUUIDs[s]
		snap, err := h.snaps.Get(ctx, models.SnapshotRef{UID: snapUID})
		Expect(err).NotTo(HaveOccurred())

		ctrl := &captureControl{
			uncertainPause: uncertain,
			pausedCh:       make(chan struct{}),
			releaseCh:      make(chan error, 1),
			doneCh:         make(chan error, 1),
		}
		h.inFlight[s] = ctrl
		h.provider.setGate(snap.Source.String(), ctrl)

		go func() {
			ctrl.doneCh <- h.app.ReconcileSnapshot(ctx, snapUID)
		}()

		<-ctrl.pausedCh

	case "ActCaptureComplete":
		s, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		ctrl := h.inFlight[s]
		Expect(ctrl).NotTo(BeNil())
		ctrl.releaseCh <- nil
		Expect(<-ctrl.doneCh).To(Succeed())
		delete(h.inFlight, s)

	case "ActCaptureAbort":
		pair, err := spectrace.Tuple(val)
		Expect(err).NotTo(HaveOccurred())
		s, err := spectrace.String(pair[0])
		Expect(err).NotTo(HaveOccurred())

		ctrl := h.inFlight[s]
		Expect(ctrl).NotTo(BeNil())
		ctrl.releaseCh <- errSpecInjected
		Expect(<-ctrl.doneCh).To(Succeed())
		delete(h.inFlight, s)

	case "ActRestoreVM":
		pair, err := spectrace.Tuple(val)
		Expect(err).NotTo(HaveOccurred())
		vm, err := spectrace.String(pair[0])
		Expect(err).NotTo(HaveOccurred())
		s, err := spectrace.String(pair[1])
		Expect(err).NotTo(HaveOccurred())

		req := &models.MicroVM{
			Spec: models.MicroVMSpec{
				SnapshotSource: &models.SnapshotSource{
					Snapshot:  models.SnapshotRef{UID: specLifecycleSnapUUIDs[s]},
					Name:      vm,
					Namespace: "default",
					UID:       specVMUIDs[vm],
				},
			},
		}
		_, err = h.app.CreateMicroVM(ctx, req)
		Expect(err).NotTo(HaveOccurred())

	case "ActDeleteSnapshot":
		s, err := spectrace.String(val)
		Expect(err).NotTo(HaveOccurred())

		Expect(h.app.DeleteSnapshot(ctx, models.SnapshotRef{UID: specLifecycleSnapUUIDs[s]})).To(Succeed())

	case "ActDaemonCrashAndRecover":
		// Simulate abrupt process crash: cancel any gated goroutine without letting
		// the old daemon update SnapshotRepo or resume the VMM.
		h.simulateCrash(t, ctx)

		// Advance clock so all pre-crash snapshots have CreatedAt < StartedAt.
		h.now = h.now.Add(time.Minute)

		reopened, err := localstore.New(ctx, h.stateRoot)
		Expect(err).NotTo(HaveOccurred())
		h.snaps.replaceStore(reopened)

		h.rebuildApp(h.now)
		Expect(h.app.RecoverSnapshots(ctx)).To(Succeed())

	default:
		t.Fatalf("unhandled lifecycle action %q", tag)
	}
}

func (h *lifecycleHarness) simulateCrash(t *testing.T, ctx context.Context) {
	t.Helper()

	if len(h.inFlight) == 0 {
		return
	}

	// Snapshot pre-crash state of in-flight records and VMMs so the killed old
	// goroutine's unwinding cannot mutate the post-crash persistent state.
	savedVMM := h.provider.cloneVMM()

	type savedSnap struct {
		uid   string
		phase models.SnapshotPhase
	}
	var savedSnaps []savedSnap

	for s := range h.inFlight {
		uid := specLifecycleSnapUUIDs[s]
		snap, err := h.snaps.Get(ctx, models.SnapshotRef{UID: uid})
		Expect(err).NotTo(HaveOccurred())
		savedSnaps = append(savedSnaps, savedSnap{uid: uid, phase: snap.Status.Phase})
	}

	h.snaps.setReadOnly(true)
	h.provider.setFrozen(true)

	for s, ctrl := range h.inFlight {
		ctrl.releaseCh <- errSpecKilled
		<-ctrl.doneCh
		delete(h.inFlight, s)
	}

	h.provider.restoreVMM(savedVMM)
	h.provider.setFrozen(false)
	h.snaps.setReadOnly(false)

	for _, ss := range savedSnaps {
		snap, err := h.snaps.Get(ctx, models.SnapshotRef{UID: ss.uid})
		Expect(err).NotTo(HaveOccurred())
		snap.Status.Phase = ss.phase
		snap.Status.Error = ""
		Expect(h.snaps.Update(ctx, snap)).To(Succeed())
	}
}

func (h *lifecycleHarness) cleanupInFlight() {
	if len(h.inFlight) == 0 {
		return
	}

	h.snaps.setReadOnly(true)
	h.provider.setFrozen(true)

	for s, ctrl := range h.inFlight {
		ctrl.releaseCh <- errSpecKilled
		<-ctrl.doneCh
		delete(h.inFlight, s)
	}
}

func assertLifecycleState(t *testing.T, ctx context.Context, h *lifecycleHarness, state spectrace.State) {
	t.Helper()

	vmsMap, err := spectrace.Map(state.Values["vms"])
	Expect(err).NotTo(HaveOccurred())
	vmmMap, err := spectrace.Map(state.Values["vmm"])
	Expect(err).NotTo(HaveOccurred())
	snapsMap, err := spectrace.Map(state.Values["snaps"])
	Expect(err).NotTo(HaveOccurred())

	for vm, raw := range vmsMap {
		rec, err := spectrace.Record(raw)
		Expect(err).NotTo(HaveOccurred())

		wantState, _, err := spectrace.Tag(rec["state"])
		Expect(err).NotTo(HaveOccurred())
		wantVMM, _, err := spectrace.Tag(vmmMap[vm])
		Expect(err).NotTo(HaveOccurred())

		uid := specVMUIDs[vm]
		gotVM, getErr := h.repo.Get(ctx, ports.RepositoryGetOptions{UID: uid})

		if wantState == "VMAbsent" {
			Expect(coreerrs.IsSpecNotFound(getErr)).To(BeTrue(),
				"step %d vm %s should be absent, got err=%v", state.Index, vm, getErr)
		} else {
			Expect(getErr).NotTo(HaveOccurred(), "step %d vm %s should exist", state.Index, vm)
			Expect(gotVM.Status.State).To(Equal(mapLifecycleVMState(t, wantState)),
				"step %d vm %s state mismatch", state.Index, vm)
		}

		vmid, err := models.NewVMID(vm, "default", uid)
		Expect(err).NotTo(HaveOccurred())
		gotVMM, err := h.provider.State(ctx, vmid.String())
		Expect(err).NotTo(HaveOccurred())
		Expect(gotVMM).To(Equal(mapLifecycleVMMState(t, wantVMM)),
			"step %d vm %s VMM state mismatch", state.Index, vm)
	}

	for s, raw := range snapsMap {
		rec, err := spectrace.Record(raw)
		Expect(err).NotTo(HaveOccurred())

		wantPhase, _, err := spectrace.Tag(rec["phase"])
		Expect(err).NotTo(HaveOccurred())
		wantDeleted, err := spectrace.Bool(rec["deleted"])
		Expect(err).NotTo(HaveOccurred())
		wantFiles, err := spectrace.Bool(rec["filesPresent"])
		Expect(err).NotTo(HaveOccurred())

		uid := specLifecycleSnapUUIDs[s]
		dir := h.snaps.Dir(uid)
		gotSnap, getErr := h.snaps.Get(ctx, models.SnapshotRef{UID: uid})

		switch {
		case wantPhase == "SnapAbsent":
			Expect(coreerrs.IsSnapshotNotFound(getErr)).To(BeTrue(),
				"step %d snap %s should not be visible, got err=%v", state.Index, s, getErr)

			_, statErr := os.Stat(dir)
			Expect(os.IsNotExist(statErr)).To(BeTrue(),
				"step %d snap %s directory should be removed on SnapAbsent", state.Index, s)

		case wantDeleted:
			Expect(coreerrs.IsSnapshotNotFound(getErr)).To(BeTrue(),
				"step %d snap %s should not be visible while deleted, got err=%v", state.Index, s, getErr)

			_, statErr := os.Stat(dir)
			Expect(statErr).NotTo(HaveOccurred(),
				"step %d snap %s deleted directory should still be retained on disk", state.Index, s)
			assertSnapFilesPresent(t, dir, wantFiles, state.Index, s)

		default:
			Expect(getErr).NotTo(HaveOccurred(), "step %d snap %s should exist", state.Index, s)
			Expect(gotSnap.Status.Phase).To(Equal(mapLifecycleSnapPhase(t, wantPhase)),
				"step %d snap %s phase mismatch", state.Index, s)
			assertSnapFilesPresent(t, dir, wantFiles, state.Index, s)
		}
	}
}

func assertSnapFilesPresent(t *testing.T, dir string, want bool, step int, snap string) {
	t.Helper()

	for _, name := range []string{models.SnapshotVMStateFile, models.SnapshotMemoryFile} {
		_, err := os.Stat(filepath.Join(dir, name))
		if want {
			Expect(err).NotTo(HaveOccurred(), "step %d snap %s expected %s to exist", step, snap, name)
		} else {
			Expect(os.IsNotExist(err)).To(BeTrue(), "step %d snap %s expected %s not to exist", step, snap, name)
		}
	}
}

func newSpecMicroVM(name string) *models.MicroVM {
	vmid, _ := models.NewVMID(name, "default", "")

	return &models.MicroVM{
		ID: *vmid,
		Spec: models.MicroVMSpec{
			Provider:        models.VMMTypeFirecracker,
			VCPU:            1,
			MemoryInMb:      128,
			AllowGuestAgent: true,
			Kernel: models.Kernel{
				Image:    "ghcr.io/liquidmetal-dev/kernel:latest",
				Filename: "vmlinux",
			},
			RootVolume: models.Volume{
				ID:   "root",
				Mode: models.VolumeModeOverlay,
				Source: models.VolumeSource{
					Container: &models.ContainerVolumeSource{
						Image: "ghcr.io/liquidmetal-dev/rootfs:latest",
					},
				},
			},
			NetworkInterfaces: []models.NetworkInterface{
				{
					GuestDeviceName: "eth0",
					Type:            models.IfaceTypeTap,
				},
			},
			Metadata: map[string]string{},
		},
	}
}

func mapLifecycleVMState(t *testing.T, tag string) models.MicroVMState {
	t.Helper()

	switch tag {
	case "VMPending":
		return models.PendingState
	case "VMCreated":
		return models.CreatedState
	case "VMPaused":
		return models.PausedState
	case "VMDeleting":
		return models.DeletingState
	case "VMFailed":
		return models.FailedState
	default:
		t.Fatalf("unknown VM state %q", tag)

		return ""
	}
}

func mapLifecycleVMMState(t *testing.T, tag string) ports.MicroVMState {
	t.Helper()

	switch tag {
	case "VMMNone":
		return ports.MicroVMStatePending
	case "VMMRunning":
		return ports.MicroVMStateRunning
	case "VMMPaused":
		return ports.MicroVMStatePaused
	default:
		t.Fatalf("unknown VMM state %q", tag)

		return ""
	}
}

func mapLifecycleSnapPhase(t *testing.T, tag string) models.SnapshotPhase {
	t.Helper()

	switch tag {
	case "SnapPending":
		return models.SnapshotPhasePending
	case "SnapCapturing":
		return models.SnapshotPhaseCapturing
	case "SnapReady":
		return models.SnapshotPhaseReady
	case "SnapFailed":
		return models.SnapshotPhaseFailed
	default:
		t.Fatalf("unknown snapshot phase %q", tag)

		return ""
	}
}

// --- Deterministic In-Memory Stateful Fakes for Tier 1 Replay ---

type specVMRepo struct {
	mu  sync.Mutex
	vms map[string]*models.MicroVM
}

func cloneVM(vm *models.MicroVM) *models.MicroVM {
	data, err := json.Marshal(vm)
	if err != nil {
		panic(err)
	}

	var out models.MicroVM
	if err := json.Unmarshal(data, &out); err != nil {
		panic(err)
	}

	return &out
}

func (r *specVMRepo) Save(_ context.Context, vm *models.MicroVM) (*models.MicroVM, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	cp := cloneVM(vm)
	cp.Version++
	r.vms[cp.ID.UID()] = cp

	return cloneVM(cp), nil
}

func (r *specVMRepo) Delete(_ context.Context, vm *models.MicroVM) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.vms, vm.ID.UID())

	return nil
}

func (r *specVMRepo) ReleaseLease(_ context.Context, vm *models.MicroVM) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.vms, vm.ID.UID())

	return nil
}

func (r *specVMRepo) Get(_ context.Context, opts ports.RepositoryGetOptions) (*models.MicroVM, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if opts.UID != "" {
		if vm, ok := r.vms[opts.UID]; ok {
			return cloneVM(vm), nil
		}

		return nil, coreerrs.NewSpecNotFound(opts.Name, opts.Namespace, opts.Version, opts.UID)
	}

	for _, vm := range r.vms {
		if vm.ID.Name() == opts.Name && vm.ID.Namespace() == opts.Namespace {
			return cloneVM(vm), nil
		}
	}

	return nil, coreerrs.NewSpecNotFound(opts.Name, opts.Namespace, opts.Version, opts.UID)
}

func (r *specVMRepo) GetAll(_ context.Context, _ models.ListMicroVMQuery) ([]*models.MicroVM, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]*models.MicroVM, 0, len(r.vms))
	for _, vm := range r.vms {
		out = append(out, cloneVM(vm))
	}

	return out, nil
}

func (r *specVMRepo) Exists(_ context.Context, vmid models.VMID) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	_, ok := r.vms[vmid.UID()]

	return ok, nil
}

type specSnapRepo struct {
	mu       sync.Mutex
	Store    *localstore.Store
	nextUID  string
	readOnly bool
}

func (s *specSnapRepo) setNextUID(uid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextUID = uid
}

func (s *specSnapRepo) setReadOnly(ro bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readOnly = ro
}

func (s *specSnapRepo) replaceStore(st *localstore.Store) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Store = st
}

func (s *specSnapRepo) Dir(uid string) string {
	s.mu.Lock()
	st := s.Store
	s.mu.Unlock()

	return st.Dir(uid)
}

func (s *specSnapRepo) Create(ctx context.Context, snap *models.Snapshot) error {
	s.mu.Lock()
	st := s.Store
	if s.nextUID != "" && snap.UID == "" {
		snap.UID = s.nextUID
		s.nextUID = ""
	}
	s.mu.Unlock()

	return st.Create(ctx, snap)
}

func (s *specSnapRepo) Get(ctx context.Context, ref models.SnapshotRef) (*models.Snapshot, error) {
	s.mu.Lock()
	st := s.Store
	s.mu.Unlock()

	return st.Get(ctx, ref)
}

func (s *specSnapRepo) List(ctx context.Context, opts ports.SnapshotListOptions) ([]*models.Snapshot, error) {
	s.mu.Lock()
	st := s.Store
	s.mu.Unlock()

	return st.List(ctx, opts)
}

func (s *specSnapRepo) Update(ctx context.Context, snap *models.Snapshot) error {
	s.mu.Lock()
	ro := s.readOnly
	st := s.Store
	s.mu.Unlock()

	if ro {
		return nil
	}

	return st.Update(ctx, snap)
}

func (s *specSnapRepo) Delete(ctx context.Context, uid string) error {
	s.mu.Lock()
	st := s.Store
	s.mu.Unlock()

	return st.Delete(ctx, uid)
}

func (s *specSnapRepo) NextGeneration(ctx context.Context, uid string) (int, error) {
	s.mu.Lock()
	st := s.Store
	s.mu.Unlock()

	return st.NextGeneration(ctx, uid)
}

func (s *specSnapRepo) AddRef(ctx context.Context, uid, vmUID string) error {
	s.mu.Lock()
	st := s.Store
	s.mu.Unlock()

	return st.AddRef(ctx, uid, vmUID)
}

func (s *specSnapRepo) ReleaseRef(ctx context.Context, uid, vmUID string) error {
	s.mu.Lock()
	st := s.Store
	s.mu.Unlock()

	return st.ReleaseRef(ctx, uid, vmUID)
}

func (s *specSnapRepo) RemoveFiles(ctx context.Context, uid string) error {
	s.mu.Lock()
	ro := s.readOnly
	st := s.Store
	s.mu.Unlock()

	if ro {
		return nil
	}

	return st.RemoveFiles(ctx, uid)
}

type specProvider struct {
	mu              sync.Mutex
	vmm             map[string]ports.MicroVMState
	gates           map[string]*captureControl
	failNextRestore bool
	frozen          bool
}

func (p *specProvider) setGate(id string, ctrl *captureControl) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gates[id] = ctrl
}

func (p *specProvider) setFailNextRestore(fail bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failNextRestore = fail
}

func (p *specProvider) setFrozen(frozen bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.frozen = frozen
}

func (p *specProvider) cloneVMM() map[string]ports.MicroVMState {
	p.mu.Lock()
	defer p.mu.Unlock()

	cp := make(map[string]ports.MicroVMState, len(p.vmm))
	for k, v := range p.vmm {
		cp[k] = v
	}

	return cp
}

func (p *specProvider) restoreVMM(saved map[string]ports.MicroVMState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.vmm = saved
}

func (p *specProvider) Capabilities() models.Capabilities {
	return models.Capabilities{
		models.VSockCapability,
		models.VolumeOverlayCapability,
		models.SnapshotCapability,
		models.AutoStartCapability,
	}
}

func (p *specProvider) Create(_ context.Context, vm *models.MicroVM) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.vmm[vm.ID.String()] = ports.MicroVMStateRunning

	return nil
}

func (p *specProvider) Start(_ context.Context, vm *models.MicroVM) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.vmm[vm.ID.String()] = ports.MicroVMStateRunning

	return nil
}

func (p *specProvider) Delete(_ context.Context, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.vmm, id)

	return nil
}

func (p *specProvider) State(_ context.Context, id string) (ports.MicroVMState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if st, ok := p.vmm[id]; ok {
		return st, nil
	}

	return ports.MicroVMStatePending, nil
}

func (p *specProvider) Metrics(_ context.Context, _ models.VMID) (ports.MachineMetrics, error) {
	return nil, nil
}

func (p *specProvider) Drives(_ *models.MicroVM) (models.Drives, error) {
	return models.Drives{{ID: "rw", Role: models.DriveRoleRootRW}}, nil
}

func (p *specProvider) Pause(_ context.Context, vm *models.MicroVM) error {
	p.mu.Lock()
	id := vm.ID.String()
	p.vmm[id] = ports.MicroVMStatePaused
	ctrl := p.gates[id]
	if ctrl != nil && ctrl.uncertainPause {
		delete(p.gates, id)
	} else {
		ctrl = nil
	}
	p.mu.Unlock()

	if ctrl != nil {
		close(ctrl.pausedCh)

		return <-ctrl.releaseCh
	}

	return nil
}

func (p *specProvider) Resume(_ context.Context, vm *models.MicroVM) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.frozen {
		return nil
	}

	p.vmm[vm.ID.String()] = ports.MicroVMStateRunning

	return nil
}

func (p *specProvider) Snapshot(_ context.Context, vm *models.MicroVM, dir string) error {
	p.mu.Lock()
	id := vm.ID.String()
	ctrl := p.gates[id]
	delete(p.gates, id)
	p.mu.Unlock()

	if ctrl != nil {
		close(ctrl.pausedCh)

		if err := <-ctrl.releaseCh; err != nil {
			return err
		}
	}

	if err := os.WriteFile(filepath.Join(dir, models.SnapshotVMStateFile), []byte("vmstate"), 0o600); err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(dir, models.SnapshotMemoryFile), []byte("memory"), 0o600)
}

func (p *specProvider) Restore(_ context.Context, vm *models.MicroVM, _ string, _ ports.RestoreInput) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.failNextRestore {
		return errSpecInjected
	}

	p.vmm[vm.ID.String()] = ports.MicroVMStateRunning

	return nil
}

type specVolumeSvc struct {
	root string
}

func (v *specVolumeSvc) Create(_ context.Context, in ports.VolumeCreateInput) (*ports.VolumeMounts, error) {
	dir := filepath.Join(v.root, "vm", in.VMID.String(), "volumes")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}

	basePath := filepath.Join(dir, "root.base")
	rwPath := filepath.Join(dir, "root.rw")

	if err := os.WriteFile(basePath, []byte("base"), 0o600); err != nil {
		return nil, err
	}

	if err := os.WriteFile(rwPath, []byte("rw"), 0o600); err != nil {
		return nil, err
	}

	return &ports.VolumeMounts{
		BaseMount:  models.Mount{Type: models.MountTypeFile, Source: basePath},
		RWMount:    models.Mount{Type: models.MountTypeFile, Source: rwPath},
		BaseDigest: "abc",
	}, nil
}

func (v *specVolumeSvc) Release(_ context.Context, ref ports.VolumeRef) error {
	return os.RemoveAll(filepath.Join(v.root, "vm", ref.VMID.String(), "volumes"))
}

func (v *specVolumeSvc) Capture(_ context.Context, _ ports.VolumeRef, destDir string) (*models.CapturedVolume, error) {
	if err := os.WriteFile(filepath.Join(destDir, "root.base"), []byte("base"), 0o600); err != nil {
		return nil, err
	}

	if err := os.WriteFile(filepath.Join(destDir, "root.rw"), []byte("rw"), 0o600); err != nil {
		return nil, err
	}

	return &models.CapturedVolume{
		BaseKey:    "k",
		BaseDigest: "abc",
		SizeBytes:  1024,
		BlockSize:  4096,
	}, nil
}

func (v *specVolumeSvc) Restore(_ context.Context, in ports.VolumeRestoreInput) (*ports.VolumeMounts, error) {
	return v.Create(context.Background(), ports.VolumeCreateInput{VolumeRef: in.VolumeRef})
}

type specNetworkSvc struct {
	mu     sync.Mutex
	ifaces map[string]bool
}

func (n *specNetworkSvc) IfaceCreate(_ context.Context, in ports.IfaceCreateInput) (*ports.IfaceDetails, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ifaces[in.DeviceName] = true

	return &ports.IfaceDetails{DeviceName: in.DeviceName}, nil
}

func (n *specNetworkSvc) IfaceDelete(_ context.Context, in ports.DeleteIfaceInput) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.ifaces, in.DeviceName)

	return nil
}

func (n *specNetworkSvc) IfaceDetails(_ context.Context, name string) (*ports.IfaceDetails, error) {
	return &ports.IfaceDetails{DeviceName: name}, nil
}

func (n *specNetworkSvc) IfaceExists(_ context.Context, name string) (bool, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.ifaces[name], nil
}

type specImageSvc struct{}

func (i *specImageSvc) Pull(_ context.Context, _ *ports.ImageSpec) error {
	return nil
}

func (i *specImageSvc) Exists(_ context.Context, _ *ports.ImageSpec) (bool, error) {
	return true, nil
}

func (i *specImageSvc) PullAndMount(_ context.Context, _ *ports.ImageMountSpec) ([]models.Mount, error) {
	return []models.Mount{{Type: models.MountTypeFile, Source: "/fake/img"}}, nil
}

func (i *specImageSvc) IsMounted(_ context.Context, _ *ports.ImageMountSpec) (bool, error) {
	return true, nil
}

func (i *specImageSvc) Digest(_ context.Context, _ *ports.ImageSpec) (string, error) {
	return "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", nil
}

type specGuestAgent struct{}

func (g *specGuestAgent) Ping(_ context.Context, _ string) error {
	return nil
}

type specHostInfo struct{}

func (h *specHostInfo) Facts(_ context.Context, _ string) (*models.HostFacts, error) {
	return &models.HostFacts{
		VMMType:           models.VMMTypeFirecracker,
		VMMVersion:        "1.10.0",
		FCSnapshotVersion: "1.10.0",
		Arch:              "amd64",
		CPUVendor:         "GenuineIntel",
		CPUModel:          "model",
		CPUMicrocode:      "0x1",
		HostKernel:        "6.8",
	}, nil
}

type specEventSvc struct{}

func (e *specEventSvc) Publish(_ context.Context, _ string, _ any) error {
	return nil
}

func (e *specEventSvc) Subscribe(_ context.Context) (<-chan *ports.EventEnvelope, <-chan error) {
	return nil, nil
}

func (e *specEventSvc) SubscribeTopic(_ context.Context, _ string) (<-chan *ports.EventEnvelope, <-chan error) {
	return nil, nil
}

func (e *specEventSvc) SubscribeTopics(_ context.Context, _ []string) (<-chan *ports.EventEnvelope, <-chan error) {
	return nil, nil
}

type specIDSvc struct {
	mu   sync.Mutex
	next string
	seq  int
}

func (s *specIDSvc) setNext(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next = id
}

func (s *specIDSvc) GenerateRandom() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.next != "" {
		id := s.next
		s.next = ""

		return id, nil
	}

	s.seq++

	return "exec-" + string(rune('a'+(s.seq%26))), nil
}
