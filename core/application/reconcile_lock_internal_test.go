package application

import (
	"context"
	"errors"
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

const lockTestUID = "0d4b8f0e-6a4c-4e4b-9a8e-2f6d5c1b7a90"

var errLockTest = errors.New("store unavailable")

func newLockTestApp(t *testing.T) (*app, *mock.MockMicroVMRepository, *mock.MockEventService) {
	t.Helper()

	ctrl := gomock.NewController(t)
	repo := mock.NewMockMicroVMRepository(ctrl)
	eventSvc := mock.NewMockEventService(ctrl)

	a, _ := New(&Config{}, &ports.Collection{Repo: repo, EventService: eventSvc}).(*app)
	a.lockedRequeueDelay = 10 * time.Millisecond

	return a, repo, eventSvc
}

func TestReconcileMicroVM_RequeuesWhileLocked(t *testing.T) {
	g.RegisterTestingT(t)

	a, _, eventSvc := newLockTestApp(t)
	vmid, _ := models.NewVMID("vm1", "ns1", lockTestUID)

	published := make(chan struct{})
	eventSvc.EXPECT().
		Publish(gomock.Any(), defaults.TopicMicroVMEvents, &events.MicroVMSpecUpdated{
			ID: "vm1", Namespace: "ns1", UID: lockTestUID,
		}).
		DoAndReturn(func(context.Context, string, interface{}) error {
			close(published)

			return nil
		})

	a.vmLocks.Lock(lockTestUID)
	defer a.vmLocks.Unlock(lockTestUID)

	start := time.Now()

	g.Expect(a.ReconcileMicroVM(context.Background(), *vmid)).To(g.Succeed())
	g.Eventually(published).Should(g.BeClosed())
	g.Expect(time.Since(start)).To(g.BeNumerically(">=", a.lockedRequeueDelay))
}

func TestReconcileMicroVM_HoldsTheLock(t *testing.T) {
	g.RegisterTestingT(t)

	a, repo, _ := newLockTestApp(t)
	vmid, _ := models.NewVMID("vm1", "ns1", lockTestUID)

	repo.EXPECT().Get(gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, ports.RepositoryGetOptions) (*models.MicroVM, error) {
			g.Expect(a.vmLocks.TryLock(lockTestUID)).To(g.BeFalse(), "the reconcile holds the lock")

			return nil, errLockTest
		})

	g.Expect(a.ReconcileMicroVM(context.Background(), *vmid)).To(g.MatchError(errLockTest))

	g.Expect(a.vmLocks.TryLock(lockTestUID)).To(g.BeTrue(), "the reconcile released the lock")
	a.vmLocks.Unlock(lockTestUID)
}

func TestDefaultLockedRequeueDelay(t *testing.T) {
	g.RegisterTestingT(t)

	a, _ := New(&Config{}, &ports.Collection{}).(*app)

	g.Expect(a.lockedRequeueDelay).To(g.Equal(5 * time.Second))
}

func TestRecoverSnapshots_ReadsTheSourceUnderTheLock(t *testing.T) {
	g.RegisterTestingT(t)

	ctrl := gomock.NewController(t)
	repo := mock.NewMockMicroVMRepository(ctrl)
	snapshots := mock.NewMockSnapshotRepository(ctrl)
	eventSvc := mock.NewMockEventService(ctrl)
	a, _ := New(&Config{}, &ports.Collection{
		Repo: repo, SnapshotRepo: snapshots, EventService: eventSvc,
	}).(*app)

	vmid, _ := models.NewVMID("vm1", "ns1", lockTestUID)
	snapshots.EXPECT().List(gomock.Any(), gomock.Any()).Return([]*models.Snapshot{{
		UID: "snap1", Source: *vmid, Status: models.SnapshotStatus{Phase: models.SnapshotPhaseCapturing},
	}}, nil)
	repo.EXPECT().Get(gomock.Any(), ports.RepositoryGetOptions{UID: lockTestUID}).
		DoAndReturn(func(context.Context, ports.RepositoryGetOptions) (*models.MicroVM, error) {
			g.Expect(a.vmLocks.TryLock(lockTestUID)).To(g.BeFalse(), "recovery holds the lock")

			return nil, nil
		})
	snapshots.EXPECT().Update(gomock.Any(), gomock.Any()).Return(nil)
	eventSvc.EXPECT().Publish(gomock.Any(), defaults.TopicSnapshotEvents, gomock.Any()).Return(nil)
	snapshots.EXPECT().RemoveFiles(gomock.Any(), "snap1").Return(nil)

	g.Expect(a.RecoverSnapshots(context.Background())).To(g.Succeed())

	g.Expect(a.vmLocks.TryLock(lockTestUID)).To(g.BeTrue(), "recovery released the lock")
	a.vmLocks.Unlock(lockTestUID)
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
