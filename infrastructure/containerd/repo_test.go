package containerd_test

import (
	"context"
	"io"
	"sync"
	"testing"

	ctr "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/leases"
	"github.com/golang/mock/gomock"
	. "github.com/onsi/gomega"

	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	"github.com/liquidmetal-dev/flintlock/infrastructure/containerd"
	"github.com/liquidmetal-dev/flintlock/infrastructure/mock"
)

const ctrdRepoNS = "flintlock_test_ctr_repo"

func TestMicroVMRepo_Integration(t *testing.T) {
	if !runContainerDTests() {
		t.Skip("skipping containerd microvm repo integration test")
	}

	var (
		repo            ports.MicroVMRepository
		ctx             context.Context
		testVm, testVm2 *models.MicroVM
	)

	t.Cleanup(func() {
		if testVm != nil {
			_ = repo.Delete(ctx, testVm)
		}

		if testVm2 != nil {
			_ = repo.Delete(ctx, testVm2)
		}
	})

	RegisterTestingT(t)

	var client *ctr.Client
	client, ctx = testCreateClient(t)

	repo = containerd.NewMicroVMRepoWithClient(&containerd.Config{
		SnapshotterKernel: testSnapshotter,
		SnapshotterVolume: testSnapshotter,
		Namespace:         ctrdRepoNS,
	}, client)
	exists, err := repo.Exists(ctx, *models.NewVMIDForce(testOwnerName, testOwnerNamespace, testOwnerUID))
	Expect(err).NotTo(HaveOccurred())
	Expect(exists).To(BeFalse())

	testVm = makeSpec(testOwnerName, testOwnerNamespace, "uid")
	savedVM, err := repo.Save(ctx, testVm)
	Expect(err).NotTo(HaveOccurred())
	Expect(savedVM).NotTo(BeNil())
	Expect(savedVM.Version).To(Equal(2))

	testVm.Spec.VCPU = 2
	savedVM, err = repo.Save(ctx, testVm)
	Expect(err).NotTo(HaveOccurred())
	Expect(savedVM).NotTo(BeNil())
	Expect(savedVM.Version).To(Equal(3))

	testVm2 = makeSpec("bar", "foo", "uid2")
	savedVM2, err := repo.Save(ctx, testVm2)
	Expect(err).NotTo(HaveOccurred())
	Expect(savedVM2).NotTo(BeNil())
	Expect(savedVM2.Version).To(Equal(2))

	exists, err = repo.Exists(ctx, *models.NewVMIDForce(testOwnerName, testOwnerNamespace, testOwnerUID))
	Expect(err).NotTo(HaveOccurred())
	Expect(exists).To(BeTrue())

	gotVM, err := repo.Get(ctx, ports.RepositoryGetOptions{
		Name:      testOwnerName,
		Namespace: testOwnerNamespace,
		UID:       "uid",
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(gotVM).NotTo(BeNil())
	Expect(gotVM.Version).To(Equal(3))

	olderVM, err := repo.Get(ctx, ports.RepositoryGetOptions{
		Name:      testOwnerName,
		Namespace: testOwnerNamespace,
		UID:       "uid",
		Version:   "2",
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(olderVM).NotTo(BeNil())
	Expect(olderVM.Version).To(Equal(2))

	all, err := repo.GetAll(ctx, models.ListMicroVMQuery{"namespace": testOwnerNamespace})
	Expect(err).NotTo(HaveOccurred())
	Expect(len(all)).To(Equal(1))

	all2, err := repo.GetAll(ctx, models.ListMicroVMQuery{})
	Expect(err).NotTo(HaveOccurred())
	Expect(len(all2)).To(Equal(2))

	err = repo.Delete(ctx, testVm)
	Expect(err).NotTo(HaveOccurred())

	exists, err = repo.Exists(ctx, *models.NewVMIDForce(testOwnerName, testOwnerNamespace, testOwnerUID))
	Expect(err).NotTo(HaveOccurred())
	Expect(exists).To(BeFalse())

	_, err = repo.Get(ctx, ports.RepositoryGetOptions{
		Name:      testOwnerName,
		Namespace: testOwnerNamespace,
	})
	Expect(err).To(HaveOccurred())
}

func TestMicroVMRepo_Integration_MultipleSave(t *testing.T) {
	if !runContainerDTests() {
		t.Skip("skipping containerd microvm repo integration multipel save test")
	}

	RegisterTestingT(t)

	client, ctx := testCreateClient(t)

	testVm := makeSpec(testOwnerName, testOwnerNamespace, "uid")

	repo := containerd.NewMicroVMRepoWithClient(&containerd.Config{
		SnapshotterKernel: testSnapshotter,
		SnapshotterVolume: testSnapshotter,
		Namespace:         ctrdRepoNS,
	}, client)
	savedVM, err := repo.Save(ctx, testVm)
	Expect(err).NotTo(HaveOccurred())
	Expect(savedVM).NotTo(BeNil())
	Expect(savedVM.Version).To(Equal(2))

	savedVM, err = repo.Save(ctx, testVm)
	Expect(err).NotTo(HaveOccurred())
	Expect(savedVM).NotTo(BeNil())
	Expect(savedVM.Version).To(Equal(2))

	err = repo.Delete(ctx, testVm)
	Expect(err).NotTo(HaveOccurred())
}

// TestMicroVMRepo_LocksByUID holds a save in the content store and makes a second
// call, which must wait only when it is for the same microvm.
func TestMicroVMRepo_LocksByUID(t *testing.T) {
	ctx := context.Background()
	vm := makeSpec("vm", "ns", "uid")

	tt := []struct {
		name  string
		call  func(repo ports.MicroVMRepository)
		waits bool
	}{
		{"get by uid", func(repo ports.MicroVMRepository) {
			_, _ = repo.Get(ctx, ports.RepositoryGetOptions{UID: "uid"})
		}, true},
		{"get by name, namespace and uid", func(repo ports.MicroVMRepository) {
			_, _ = repo.Get(ctx, ports.RepositoryGetOptions{Name: "vm", Namespace: "ns", UID: "uid"})
		}, true},
		{"exists", func(repo ports.MicroVMRepository) { _, _ = repo.Exists(ctx, vm.ID) }, true},
		{"release lease", func(repo ports.MicroVMRepository) { _ = repo.ReleaseLease(ctx, vm) }, true},
		{"delete", func(repo ports.MicroVMRepository) { _ = repo.Delete(ctx, vm) }, true},
		{"get of another uid", func(repo ports.MicroVMRepository) {
			_, _ = repo.Get(ctx, ports.RepositoryGetOptions{Name: "vm", Namespace: "ns", UID: "uid2"})
		}, false},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			ctrl := gomock.NewController(t)

			saving, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock)

			store := mock.NewMockStore(ctrl)
			store.EXPECT().Walk(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			store.EXPECT().Writer(gomock.Any(), gomock.Any()).
				DoAndReturn(func(context.Context, ...content.WriterOpt) (content.Writer, error) {
					close(saving)
					<-release

					return nil, io.ErrClosedPipe
				})

			leaseManager := mock.NewMockManager(ctrl)
			leaseManager.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil)
			leaseManager.EXPECT().Create(gomock.Any(), gomock.Any()).Return(leases.Lease{}, nil)
			leaseManager.EXPECT().Delete(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

			client := mock.NewMockClient(ctrl)
			client.EXPECT().ContentStore().Return(store).AnyTimes()
			client.EXPECT().LeasesService().Return(leaseManager).AnyTimes()

			repo := containerd.NewMicroVMRepoWithClient(&containerd.Config{Namespace: ctrdRepoNS}, client)

			saved, called := make(chan struct{}), make(chan struct{})

			go func() {
				defer close(saved)
				_, _ = repo.Save(ctx, makeSpec("vm", "ns", "uid"))
			}()
			g.Eventually(saving, "5s").Should(BeClosed())

			go func() {
				defer close(called)
				tc.call(repo)
			}()

			if tc.waits {
				g.Consistently(called, "100ms").ShouldNot(BeClosed())
			} else {
				g.Eventually(called, "5s").Should(BeClosed())
			}

			unblock()
			g.Eventually(saved, "5s").Should(BeClosed())
			g.Eventually(called, "5s").Should(BeClosed())
		})
	}
}

func makeSpec(name, ns, uid string) *models.MicroVM {
	vmid, _ := models.NewVMID(name, ns, uid)
	return &models.MicroVM{
		ID:      *vmid,
		Version: 1,
		Spec:    models.MicroVMSpec{},
	}
}
