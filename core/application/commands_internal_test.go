package application

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	g "github.com/onsi/gomega"

	"github.com/liquidmetal-dev/flintlock/api/events"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/infrastructure/mock"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
)

func TestCheckProviderCapabilities_KVMCapabilitiesToDisable(t *testing.T) {
	testCases := []struct {
		name         string
		cpuConfig    *models.CPUConfig
		providerCaps models.Capabilities
		expectErr    error
	}{
		{
			name:         "no cpu config is always allowed",
			cpuConfig:    nil,
			providerCaps: models.Capabilities{},
			expectErr:    nil,
		},
		{
			name:         "kvm_capabilities_to_disable allowed when provider supports it",
			cpuConfig:    &models.CPUConfig{KVMCapabilitiesToDisable: []string{"56"}},
			providerCaps: models.Capabilities{models.KVMCapabilitiesDisableCapability},
			expectErr:    nil,
		},
		{
			name:         "kvm_capabilities_to_disable rejected when provider does not support it",
			cpuConfig:    &models.CPUConfig{KVMCapabilitiesToDisable: []string{"56"}},
			providerCaps: models.Capabilities{},
			expectErr:    errKVMCapabilitiesDisableNotSupported,
		},
		{
			name:         "features_to_enable is never gated",
			cpuConfig:    &models.CPUConfig{FeaturesToEnable: []string{"amx"}},
			providerCaps: models.Capabilities{},
			expectErr:    nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			g.RegisterTestingT(t)

			mockCtrl := gomock.NewController(t)
			defer mockCtrl.Finish()

			provider := mock.NewMockMicroVMService(mockCtrl)
			provider.EXPECT().Capabilities().Return(tc.providerCaps)

			mvm := &models.MicroVM{Spec: models.MicroVMSpec{CPUConfig: tc.cpuConfig}}

			err := checkProviderCapabilities(mvm, provider)
			if tc.expectErr == nil {
				g.Expect(err).NotTo(g.HaveOccurred())
			} else {
				g.Expect(err).To(g.MatchError(tc.expectErr))
			}
		})
	}
}

func TestCheckProviderCapabilities_VolumeMode(t *testing.T) {
	container := func(mode models.VolumeMode) models.Volume {
		return models.Volume{
			ID:   "vol",
			Mode: mode,
			Source: models.VolumeSource{
				Container: &models.ContainerVolumeSource{Image: "docker.io/library/ubuntu:latest"},
			},
		}
	}
	virtioFS := models.Volume{
		ID:     "shared",
		Source: models.VolumeSource{VirtioFS: &models.VirtioFSVolumeSource{Path: "/shared"}},
	}

	both := models.Capabilities{
		models.VirtioFSCapability,
		models.VolumeFullCapability,
		models.VolumeOverlayCapability,
	}
	fullOnly := models.Capabilities{models.VirtioFSCapability, models.VolumeFullCapability}
	overlayOnly := models.Capabilities{models.VirtioFSCapability, models.VolumeOverlayCapability}
	neither := models.Capabilities{models.VirtioFSCapability}

	testCases := []struct {
		name         string
		root         models.Volume
		additional   models.Volumes
		providerCaps models.Capabilities
		expectErr    error
	}{
		{
			name:         "full root needs volume-full",
			root:         container(models.VolumeModeFull),
			providerCaps: fullOnly,
		},
		{
			name:         "unset mode is full and needs volume-full",
			root:         container(""),
			providerCaps: fullOnly,
		},
		{
			name:         "full root without volume-full is rejected",
			root:         container(models.VolumeModeFull),
			providerCaps: overlayOnly,
			expectErr:    errVolumeFullNotSupported,
		},
		{
			name:         "unset mode without volume-full is rejected",
			root:         container(""),
			providerCaps: neither,
			expectErr:    errVolumeFullNotSupported,
		},
		{
			name:         "overlay root needs volume-overlay",
			root:         container(models.VolumeModeOverlay),
			providerCaps: overlayOnly,
		},
		{
			name:         "overlay root without volume-overlay is rejected",
			root:         container(models.VolumeModeOverlay),
			providerCaps: fullOnly,
			expectErr:    errVolumeOverlayNotSupported,
		},
		{
			name:         "overlay root with a full additional volume needs both",
			root:         container(models.VolumeModeOverlay),
			additional:   models.Volumes{container(models.VolumeModeFull)},
			providerCaps: both,
		},
		{
			name:         "overlay root with a full additional volume and no volume-full is rejected",
			root:         container(models.VolumeModeOverlay),
			additional:   models.Volumes{container(models.VolumeModeFull)},
			providerCaps: overlayOnly,
			expectErr:    errVolumeFullNotSupported,
		},
		{
			name:         "overlay root with a virtiofs additional volume needs only volume-overlay",
			root:         container(models.VolumeModeOverlay),
			additional:   models.Volumes{virtioFS},
			providerCaps: overlayOnly,
		},
		{
			name:         "root with no container source needs no volume capability",
			root:         models.Volume{ID: "root"},
			providerCaps: neither,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			g.RegisterTestingT(t)

			mockCtrl := gomock.NewController(t)
			defer mockCtrl.Finish()

			provider := mock.NewMockMicroVMService(mockCtrl)
			provider.EXPECT().Capabilities().Return(tc.providerCaps)

			mvm := &models.MicroVM{Spec: models.MicroVMSpec{
				RootVolume:        tc.root,
				AdditionalVolumes: tc.additional,
			}}

			err := checkProviderCapabilities(mvm, provider)
			if tc.expectErr == nil {
				g.Expect(err).NotTo(g.HaveOccurred())
			} else {
				g.Expect(err).To(g.MatchError(tc.expectErr))
			}
		})
	}
}

type memRepo struct {
	mu     sync.Mutex
	stored models.MicroVM
}

func (r *memRepo) get() *models.MicroVM {
	r.mu.Lock()
	defer r.mu.Unlock()

	mvm := r.stored

	return &mvm
}

func (r *memRepo) save(_ context.Context, mvm *models.MicroVM) (*models.MicroVM, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.stored = *mvm

	saved := *mvm

	return &saved, nil
}

func newDeleteTestApp(t *testing.T, cfg *Config) (*app, *mock.MockMicroVMRepository, *mock.MockEventService, *memRepo) {
	t.Helper()

	ctrl := gomock.NewController(t)
	repo := mock.NewMockMicroVMRepository(ctrl)
	eventSvc := mock.NewMockEventService(ctrl)
	now := time.Now()

	a, _ := New(cfg, &ports.Collection{
		Repo:         repo,
		EventService: eventSvc,
		Clock:        func() time.Time { return now },
	}).(*app)

	vmid, _ := models.NewVMID("vm1", "ns1", lockTestUID)
	mem := &memRepo{stored: models.MicroVM{
		ID:     *vmid,
		Status: models.MicroVMStatus{State: models.CreatedState, Retry: 1},
	}}

	repo.EXPECT().Save(gomock.Any(), gomock.Any()).DoAndReturn(mem.save).AnyTimes()

	return a, repo, eventSvc, mem
}

func lockUsers(l *VMLocks, uid string) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	lock, ok := l.locks[uid]
	if !ok {
		return 0
	}

	return lock.users
}

func expectDeleteEvent(eventSvc *mock.MockEventService) *gomock.Call {
	return eventSvc.EXPECT().Publish(gomock.Any(), defaults.TopicMicroVMEvents, &events.MicroVMSpecUpdated{
		ID: "vm1", Namespace: "ns1", UID: lockTestUID,
	})
}

func TestDeleteMicroVM_WaitsForAReconcileThatHoldsTheLock(t *testing.T) {
	g.RegisterTestingT(t)

	a, repo, eventSvc, mem := newDeleteTestApp(t, &Config{MaximumRetry: 0})
	vmid, _ := models.NewVMID("vm1", "ns1", lockTestUID)

	reconcileHasSpec := make(chan struct{})
	release := make(chan struct{})
	deleteRead := make(chan struct{})

	repo.EXPECT().Get(gomock.Any(), ports.RepositoryGetOptions{Name: "vm1", Namespace: "ns1", UID: lockTestUID}).
		DoAndReturn(func(context.Context, ports.RepositoryGetOptions) (*models.MicroVM, error) {
			mvm := mem.get()
			close(reconcileHasSpec)
			<-release

			return mvm, nil
		})
	repo.EXPECT().Get(gomock.Any(), ports.RepositoryGetOptions{UID: lockTestUID}).
		DoAndReturn(func(context.Context, ports.RepositoryGetOptions) (*models.MicroVM, error) {
			close(deleteRead)

			return mem.get(), nil
		})
	expectDeleteEvent(eventSvc).Return(nil)

	reconcileErr := make(chan error, 1)
	go func() { reconcileErr <- a.ReconcileMicroVM(context.Background(), *vmid) }()

	g.Eventually(reconcileHasSpec).Should(g.BeClosed())

	deleteErr := make(chan error, 1)
	go func() { deleteErr <- a.DeleteMicroVM(context.Background(), lockTestUID) }()

	g.Eventually(func() int { return lockUsers(a.vmLocks, lockTestUID) }).Should(g.Equal(2), "the delete waits for the lock")
	g.Expect(deleteRead).NotTo(g.BeClosed(), "the delete did not read the spec while the reconcile held the lock")

	close(release)

	g.Eventually(reconcileErr).Should(g.Receive(g.BeNil()))
	g.Eventually(deleteErr).Should(g.Receive(g.BeNil()))

	stored := mem.get()
	g.Expect(stored.Spec.DeletedAt).NotTo(g.BeZero())
	g.Expect(stored.Status.State).To(g.BeEquivalentTo(models.DeletingState))
}

func TestDeleteMicroVM_PublishesAfterUnlock(t *testing.T) {
	g.RegisterTestingT(t)

	a, repo, eventSvc, mem := newDeleteTestApp(t, &Config{})

	repo.EXPECT().Get(gomock.Any(), ports.RepositoryGetOptions{UID: lockTestUID}).Return(mem.get(), nil)
	expectDeleteEvent(eventSvc).DoAndReturn(func(context.Context, string, interface{}) error {
		g.Expect(a.vmLocks.TryLock(lockTestUID)).To(g.BeTrue(), "the delete released the lock")
		a.vmLocks.Unlock(lockTestUID)

		return nil
	})

	g.Expect(a.DeleteMicroVM(context.Background(), lockTestUID)).To(g.Succeed())
}

func TestDeleteMicroVM_ReleasesTheLockWhenNotFound(t *testing.T) {
	g.RegisterTestingT(t)

	a, repo, _, _ := newDeleteTestApp(t, &Config{})

	repo.EXPECT().Get(gomock.Any(), ports.RepositoryGetOptions{UID: lockTestUID}).Return(nil, nil)

	g.Expect(a.DeleteMicroVM(context.Background(), lockTestUID)).NotTo(g.Succeed())

	g.Expect(a.vmLocks.TryLock(lockTestUID)).To(g.BeTrue(), "the delete released the lock")
	a.vmLocks.Unlock(lockTestUID)
}

func TestDeleteMicroVM_KeepsTheMarkWhenPublishFails(t *testing.T) {
	g.RegisterTestingT(t)

	a, repo, eventSvc, mem := newDeleteTestApp(t, &Config{})

	repo.EXPECT().Get(gomock.Any(), ports.RepositoryGetOptions{UID: lockTestUID}).Return(mem.get(), nil)
	expectDeleteEvent(eventSvc).Return(errLockTest)

	g.Expect(a.DeleteMicroVM(context.Background(), lockTestUID)).To(g.MatchError(errLockTest))

	stored := mem.get()
	g.Expect(stored.Spec.DeletedAt).NotTo(g.BeZero())
	g.Expect(stored.Status.State).To(g.BeEquivalentTo(models.DeletingState))

	g.Expect(a.vmLocks.TryLock(lockTestUID)).To(g.BeTrue(), "the delete released the lock")
	a.vmLocks.Unlock(lockTestUID)
}
