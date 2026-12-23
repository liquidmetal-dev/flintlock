package containerd

import (
	"context"
	"io"
	"testing"

	"github.com/golang/mock/gomock"
	. "github.com/onsi/gomega"

	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/infrastructure/mock"
)

func TestMicroVMRepo_RemovesUnusedLocks(t *testing.T) {
	g := NewWithT(t)
	ctx := context.Background()
	ctrl := gomock.NewController(t)

	store := mock.NewMockStore(ctrl)
	store.EXPECT().Walk(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	leaseManager := mock.NewMockManager(ctrl)
	leaseManager.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, io.ErrClosedPipe)
	leaseManager.EXPECT().Delete(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)

	client := mock.NewMockClient(ctrl)
	client.EXPECT().ContentStore().Return(store).AnyTimes()
	client.EXPECT().LeasesService().Return(leaseManager).AnyTimes()

	repo, _ := NewMicroVMRepoWithClient(&Config{Namespace: "ns"}, client).(*containerdRepo)
	vm := &models.MicroVM{ID: *models.NewVMIDForce("vm", "ns", "unknown")}

	_, _ = repo.Get(ctx, ports.RepositoryGetOptions{UID: "unknown"})
	_, _ = repo.Exists(ctx, vm.ID)
	_, _ = repo.Save(ctx, vm)
	_ = repo.ReleaseLease(ctx, vm)
	_ = repo.Delete(ctx, vm)

	g.Expect(repo.locks).To(BeEmpty())
}

func TestMicroVMRepo_KeepsALockInUse(t *testing.T) {
	g := NewWithT(t)
	repo := &containerdRepo{locks: map[string]*microvmLock{}}

	repo.getMutex("uid")
	waiter := repo.getMutex("uid")
	repo.releaseMutex("uid")

	g.Expect(repo.locks).To(HaveKeyWithValue("uid", BeIdenticalTo(waiter)))
}
