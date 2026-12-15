package v1_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	. "github.com/onsi/gomega"
	grpcPkg "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	coreerrs "github.com/liquidmetal-dev/flintlock/core/errors"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/infrastructure/grpc"
	grpcv1 "github.com/liquidmetal-dev/flintlock/infrastructure/grpc/v1"
	"github.com/liquidmetal-dev/flintlock/infrastructure/mock"
	"github.com/liquidmetal-dev/flintlock/internal/version"
	"github.com/liquidmetal-dev/flintlock/pkg/ptr"
)

func createTestSpec(name, ns string) *flintlockv1.MicroVMSpec {
	return &flintlockv1.MicroVMSpec{
		Id:         name,
		Namespace:  ns,
		Vcpu:       2,
		MemoryInMb: 1024,
		Kernel:     &flintlockv1.Kernel{Image: "docker.io/test/kernel:v1"},
		RootVolume: &flintlockv1.Volume{
			Id:     "root",
			Source: &flintlockv1.VolumeSource{ContainerSource: ptr.String("docker.io/test/root:v1")},
		},
		Interfaces: []*flintlockv1.NetworkInterface{
			{DeviceId: "eth1", Type: flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_TAP},
		},
	}
}

func TestServer_CreateMicroVM(t *testing.T) {
	RegisterTestingT(t)

	mockCtrl := gomock.NewController(t)
	cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
	qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

	vmid, err := models.NewVMID("mvm1", "default", "uid-1")
	Expect(err).NotTo(HaveOccurred())

	cm.EXPECT().CreateMicroVM(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, mvm *models.MicroVM) (*models.MicroVM, error) {
			Expect(string(mvm.Spec.Kernel.Image)).To(Equal("docker.io/test/kernel:v1"))
			Expect(mvm.Spec.NetworkInterfaces).To(HaveLen(1))
			Expect(mvm.Spec.NetworkInterfaces[0].Type).To(Equal(models.IfaceTypeTap))

			return &models.MicroVM{
				ID:     *vmid,
				Spec:   mvm.Spec,
				Status: models.MicroVMStatus{State: models.PendingState},
			}, nil
		})

	spec := createTestSpec("mvm1", "default")
	spec.Kernel.Image = "  docker.io/test/kernel:v1\n"

	svr := grpcv1.NewServer(cm, qm, grpc.InfoConfig{})
	resp, err := svr.CreateMicroVM(context.Background(), &flintlockv1.CreateMicroVMRequest{
		Source: &flintlockv1.CreateMicroVMRequest_Microvm{Microvm: spec},
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(resp.GetMicrovm().GetSpec().GetId()).To(Equal("mvm1"))
	Expect(resp.GetMicrovm().GetSpec().GetUid()).To(Equal("uid-1"))
	Expect(resp.GetMicrovm().GetStatus().GetState()).To(Equal(flintlockv1.MicroVMState_MICRO_VM_STATE_PENDING))
}

func TestServer_CreateMicroVM_ValidationErrors(t *testing.T) {
	RegisterTestingT(t)

	mockCtrl := gomock.NewController(t)
	svr := grpcv1.NewServer(
		mock.NewMockMicroVMCommandUseCases(mockCtrl),
		mock.NewMockMicroVMQueryUseCases(mockCtrl),
		grpc.InfoConfig{},
	)

	for _, req := range []*flintlockv1.CreateMicroVMRequest{nil, {}} {
		_, err := svr.CreateMicroVM(context.Background(), req)
		Expect(status.Code(err)).To(Equal(codes.InvalidArgument))
	}
}

func TestServer_CreateMicroVM_Restore(t *testing.T) {
	RegisterTestingT(t)

	mockCtrl := gomock.NewController(t)
	cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
	qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

	cm.EXPECT().CreateMicroVM(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, mvm *models.MicroVM) (*models.MicroVM, error) {
			Expect(mvm.ID.IsEmpty()).To(BeTrue())
			Expect(mvm.Spec.SnapshotSource).To(Equal(&models.SnapshotSource{
				Snapshot:   models.SnapshotRef{UID: "snap-uid"},
				Name:       "clone1",
				Namespace:  "ns1",
				MemoryMode: models.MemoryModeFile,
				NetworkOverrides: []models.HostNetworkOverride{
					{GuestDeviceName: "eth1", HostDeviceName: "tap1"},
				},
			}))

			vmid, _ := models.NewVMID("clone1", "ns1", "uid1")

			return &models.MicroVM{
				ID:     *vmid,
				Spec:   models.MicroVMSpec{VCPU: 2, MemoryInMb: 2048},
				Status: models.MicroVMStatus{State: models.PendingState},
			}, nil
		})

	svr := grpcv1.NewServer(cm, qm, grpc.InfoConfig{})
	resp, err := svr.CreateMicroVM(context.Background(), &flintlockv1.CreateMicroVMRequest{
		Source: &flintlockv1.CreateMicroVMRequest_SnapshotSource{
			SnapshotSource: &flintlockv1.SnapshotSource{
				Snapshot:   &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Uid{Uid: "snap-uid"}},
				Name:       "clone1",
				Namespace:  ptr.String("ns1"),
				MemoryMode: flintlockv1.MemoryMode_MEMORY_MODE_FILE,
				NetworkOverrides: []*flintlockv1.HostNetworkOverride{
					{GuestDeviceName: "eth1", HostDeviceName: "tap1"},
				},
			},
		},
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(resp.GetMicrovm().GetSpec().GetId()).To(Equal("clone1"))
	Expect(resp.GetMicrovm().GetSpec().GetUid()).To(Equal("uid1"))
}

func TestServer_PauseResumeDeleteGetList(t *testing.T) {
	RegisterTestingT(t)

	mockCtrl := gomock.NewController(t)
	cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
	qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

	vmid, _ := models.NewVMID("vm1", "ns1", "uid1")
	mvm := &models.MicroVM{
		ID:     *vmid,
		Spec:   models.MicroVMSpec{VCPU: 2, MemoryInMb: 1024},
		Status: models.MicroVMStatus{State: models.CreatedState},
	}

	cm.EXPECT().PauseMicroVM(gomock.Any(), "uid1").Return(nil)
	cm.EXPECT().PauseMicroVM(gomock.Any(), "missing").Return(coreerrs.NewSpecNotFound("", "", "", "missing"))
	cm.EXPECT().ResumeMicroVM(gomock.Any(), "uid1").Return(nil)
	cm.EXPECT().DeleteMicroVM(gomock.Any(), "uid1").Return(nil)
	qm.EXPECT().GetMicroVM(gomock.Any(), "uid1").Return(mvm, nil)
	qm.EXPECT().GetAllMicroVM(gomock.Any(), models.ListMicroVMQuery{"namespace": "ns1", "name": "vm1"}).Return([]*models.MicroVM{mvm}, nil)

	svr := grpcv1.NewServer(cm, qm, grpc.InfoConfig{})
	ctx := context.Background()

	_, err := svr.PauseMicroVM(ctx, &flintlockv1.PauseMicroVMRequest{Uid: "uid1"})
	Expect(err).NotTo(HaveOccurred())

	_, err = svr.PauseMicroVM(ctx, &flintlockv1.PauseMicroVMRequest{Uid: "missing"})
	Expect(status.Code(err)).To(Equal(codes.NotFound))

	_, err = svr.PauseMicroVM(ctx, nil)
	Expect(status.Code(err)).To(Equal(codes.InvalidArgument))

	_, err = svr.ResumeMicroVM(ctx, &flintlockv1.ResumeMicroVMRequest{Uid: "uid1"})
	Expect(err).NotTo(HaveOccurred())

	_, err = svr.ResumeMicroVM(ctx, nil)
	Expect(status.Code(err)).To(Equal(codes.InvalidArgument))

	_, err = svr.DeleteMicroVM(ctx, &flintlockv1.DeleteMicroVMRequest{Uid: "uid1"})
	Expect(err).NotTo(HaveOccurred())

	_, err = svr.DeleteMicroVM(ctx, nil)
	Expect(status.Code(err)).To(Equal(codes.InvalidArgument))

	got, err := svr.GetMicroVM(ctx, &flintlockv1.GetMicroVMRequest{Uid: "uid1"})
	Expect(err).NotTo(HaveOccurred())
	Expect(got.GetMicrovm().GetSpec().GetId()).To(Equal("vm1"))

	list, err := svr.ListMicroVMs(ctx, &flintlockv1.ListMicroVMsRequest{Namespace: "ns1", Name: ptr.String("vm1")})
	Expect(err).NotTo(HaveOccurred())
	Expect(list.GetMicrovms()).To(HaveLen(1))
	Expect(list.GetMicrovms()[0].GetSpec().GetId()).To(Equal("vm1"))
}

type fakeListMicroVMsStream struct {
	grpcPkg.ServerStream
	ctx  context.Context
	sent []*flintlockv1.ListMicroVMsStreamResponse
}

func (f *fakeListMicroVMsStream) Context() context.Context { return f.ctx }

func (f *fakeListMicroVMsStream) Send(resp *flintlockv1.ListMicroVMsStreamResponse) error {
	f.sent = append(f.sent, resp)

	return nil
}

func TestServer_ListMicroVMsStream(t *testing.T) {
	RegisterTestingT(t)

	mockCtrl := gomock.NewController(t)
	cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
	qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

	vmid, _ := models.NewVMID("vm1", "ns1", "uid1")
	mvm := &models.MicroVM{ID: *vmid, Status: models.MicroVMStatus{State: models.CreatedState}}

	qm.EXPECT().GetAllMicroVM(gomock.Any(), models.ListMicroVMQuery{"namespace": "ns1", "name": "vm1"}).
		Return([]*models.MicroVM{mvm}, nil)

	svr := grpcv1.NewServer(cm, qm, grpc.InfoConfig{})
	stream := &fakeListMicroVMsStream{ctx: context.Background()}

	err := svr.ListMicroVMsStream(&flintlockv1.ListMicroVMsStreamRequest{Namespace: "ns1", Name: ptr.String("vm1")}, stream)
	Expect(err).NotTo(HaveOccurred())
	Expect(stream.sent).To(HaveLen(1))
	Expect(stream.sent[0].GetMicrovm().GetSpec().GetId()).To(Equal("vm1"))

	err = svr.ListMicroVMsStream(&flintlockv1.ListMicroVMsStreamRequest{}, stream)
	Expect(status.Code(err)).To(Equal(codes.InvalidArgument))
}

func TestServer_ServerInfo(t *testing.T) {
	RegisterTestingT(t)

	mockCtrl := gomock.NewController(t)
	svr := grpcv1.NewServer(
		mock.NewMockMicroVMCommandUseCases(mockCtrl),
		mock.NewMockMicroVMQueryUseCases(mockCtrl),
		grpc.InfoConfig{
			StartTime:       time.Now().Add(-5 * time.Second),
			ExecEnabled:     true,
			SSHProxyEnabled: false,
			GRPCAPIEndpoint: "127.0.0.1:9090",
		},
	)

	resp, err := svr.ServerInfo(context.Background(), &flintlockv1.ServerInfoRequest{})
	Expect(err).NotTo(HaveOccurred())
	Expect(resp.GetVersion().GetVersion()).To(Equal(version.Version))
	Expect(resp.GetUptime().AsDuration()).To(BeNumerically(">=", 5*time.Second))
	Expect(resp.GetExec().GetEnabled()).To(BeTrue())
	Expect(resp.GetExec().GetAddress()).To(Equal("127.0.0.1:9090"))
	Expect(resp.GetSshProxy().GetEnabled()).To(BeFalse())
	Expect(resp.GetSshProxy().GetAddress()).To(BeEmpty())

	// Also verify error passthrough on use case failure.
	cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
	cm.EXPECT().DeleteMicroVM(gomock.Any(), "boom").Return(errors.New("boom"))
	svr2 := grpcv1.NewServer(cm, mock.NewMockMicroVMQueryUseCases(mockCtrl), grpc.InfoConfig{})
	_, err = svr2.DeleteMicroVM(context.Background(), &flintlockv1.DeleteMicroVMRequest{Uid: "boom"})
	Expect(err).To(HaveOccurred())
}
