package application

import (
	"context"
	"testing"

	"github.com/golang/mock/gomock"
	g "github.com/onsi/gomega"

	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/infrastructure/mock"
)

type powerLockMocks struct {
	repo      *mock.MockMicroVMRepository
	snapshots *mock.MockSnapshotRepository
	provider  *mock.MockMicroVMService
}

func newPowerLockTestApp(t *testing.T) (*app, powerLockMocks) {
	t.Helper()

	ctrl := gomock.NewController(t)
	mocks := powerLockMocks{
		repo:      mock.NewMockMicroVMRepository(ctrl),
		snapshots: mock.NewMockSnapshotRepository(ctrl),
		provider:  mock.NewMockMicroVMService(ctrl),
	}

	a, _ := New(&Config{DefaultProvider: "mock"}, &ports.Collection{
		Repo:             mocks.repo,
		SnapshotRepo:     mocks.snapshots,
		MicrovmProviders: map[string]ports.MicroVMService{"mock": mocks.provider},
	}).(*app)

	return a, mocks
}

func powerLockTestVM(state models.MicroVMState) *models.MicroVM {
	vmid, _ := models.NewVMID("vm1", "ns1", lockTestUID)

	return &models.MicroVM{
		ID:     *vmid,
		Spec:   models.MicroVMSpec{Provider: "mock"},
		Status: models.MicroVMStatus{State: state},
	}
}

func assertLocksHeld(a *app) {
	g.Expect(a.vmLocks.TryLock(lockTestUID)).To(g.BeFalse(), "the power change holds the microvm lock")
	g.Expect(a.snapshotMu.TryLock()).To(g.BeFalse(), "the power change holds snapshotMu")
}

func assertLocksFree(a *app) {
	g.Expect(a.vmLocks.TryLock(lockTestUID)).To(g.BeTrue(), "the power change released the microvm lock")
	a.vmLocks.Unlock(lockTestUID)

	g.Expect(a.snapshotMu.TryLock()).To(g.BeTrue(), "the power change released snapshotMu")
	a.snapshotMu.Unlock()
}

type powerLockCall func(a *app, ctx context.Context, uid string) error

func pauseLockCall(a *app, ctx context.Context, uid string) error { return a.PauseMicroVM(ctx, uid) }

func resumeLockCall(a *app, ctx context.Context, uid string) error { return a.ResumeMicroVM(ctx, uid) }

var powerLockCalls = []struct {
	name string
	call powerLockCall
}{
	{name: "pause", call: pauseLockCall},
	{name: "resume", call: resumeLockCall},
}

func TestChangePowerState_HoldsTheLocksThroughTheChange(t *testing.T) {
	tt := []struct {
		name     string
		call     powerLockCall
		state    models.MicroVMState
		vmmState ports.MicroVMState
		expect   func(mocks powerLockMocks) *gomock.Call
	}{
		{
			name:     "pause",
			call:     pauseLockCall,
			state:    models.CreatedState,
			vmmState: ports.MicroVMStateRunning,
			expect: func(mocks powerLockMocks) *gomock.Call {
				return mocks.provider.EXPECT().Pause(gomock.Any(), gomock.Any())
			},
		},
		{
			name:     "resume",
			call:     resumeLockCall,
			state:    models.PausedState,
			vmmState: ports.MicroVMStatePaused,
			expect: func(mocks powerLockMocks) *gomock.Call {
				return mocks.provider.EXPECT().Resume(gomock.Any(), gomock.Any())
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g.RegisterTestingT(t)

			a, mocks := newPowerLockTestApp(t)
			vm := powerLockTestVM(tc.state)

			mocks.repo.EXPECT().Get(gomock.Any(), ports.RepositoryGetOptions{UID: lockTestUID}).
				DoAndReturn(func(context.Context, ports.RepositoryGetOptions) (*models.MicroVM, error) {
					assertLocksHeld(a)

					return vm, nil
				})
			mocks.snapshots.EXPECT().List(gomock.Any(), gomock.Any()).
				DoAndReturn(func(context.Context, ports.SnapshotListOptions) ([]*models.Snapshot, error) {
					assertLocksHeld(a)

					return nil, nil
				})
			mocks.provider.EXPECT().State(gomock.Any(), vm.ID.String()).
				DoAndReturn(func(context.Context, string) (ports.MicroVMState, error) {
					assertLocksHeld(a)

					return tc.vmmState, nil
				})
			tc.expect(mocks).DoAndReturn(func(context.Context, *models.MicroVM) error {
				assertLocksHeld(a)

				return nil
			})
			mocks.repo.EXPECT().Save(gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, saved *models.MicroVM) (*models.MicroVM, error) {
					assertLocksHeld(a)

					return saved, nil
				})

			g.Expect(tc.call(a, context.Background(), lockTestUID)).To(g.Succeed())

			assertLocksFree(a)
		})
	}
}

func TestChangePowerState_ReleasesTheLocksOnError(t *testing.T) {
	for _, tc := range powerLockCalls {
		t.Run(tc.name, func(t *testing.T) {
			g.RegisterTestingT(t)

			a, mocks := newPowerLockTestApp(t)

			mocks.repo.EXPECT().Get(gomock.Any(), gomock.Any()).Return(nil, errLockTest)

			g.Expect(tc.call(a, context.Background(), lockTestUID)).To(g.MatchError(errLockTest))

			assertLocksFree(a)
		})
	}
}

func TestChangePowerState_WaitsForTheMicroVMLock(t *testing.T) {
	for _, tc := range powerLockCalls {
		t.Run(tc.name, func(t *testing.T) {
			g.RegisterTestingT(t)

			a, mocks := newPowerLockTestApp(t)

			reached := make(chan struct{})
			mocks.repo.EXPECT().Get(gomock.Any(), gomock.Any()).
				DoAndReturn(func(context.Context, ports.RepositoryGetOptions) (*models.MicroVM, error) {
					close(reached)

					return nil, errLockTest
				})

			a.vmLocks.Lock(lockTestUID)

			done := make(chan error, 1)

			go func() {
				done <- tc.call(a, context.Background(), lockTestUID)
			}()

			g.Eventually(func() int { return lockUsers(a.vmLocks, lockTestUID) }).Should(g.Equal(2))
			g.Expect(reached).NotTo(g.BeClosed())

			g.Expect(a.snapshotMu.TryLock()).To(g.BeTrue(), "a call that waits for the microvm lock does not hold snapshotMu")
			a.snapshotMu.Unlock()

			a.vmLocks.Unlock(lockTestUID)

			g.Eventually(done).Should(g.Receive(g.MatchError(errLockTest)))
		})
	}
}
