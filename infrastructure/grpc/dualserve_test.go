package grpc_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	. "github.com/onsi/gomega"
	gogrpc "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/reflection"
	reflectionv1 "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	mvmv1alpha1 "github.com/liquidmetal-dev/flintlock/api/services/microvm/v1alpha1"
	execv1alpha1 "github.com/liquidmetal-dev/flintlock/api/services/microvmexec/v1alpha1"
	sshv1alpha1 "github.com/liquidmetal-dev/flintlock/api/services/microvmsshproxy/v1alpha1"
	snapv1alpha1 "github.com/liquidmetal-dev/flintlock/api/services/snapshot/v1alpha1"
	"github.com/liquidmetal-dev/flintlock/api/types"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/core/ports"
	grpccommon "github.com/liquidmetal-dev/flintlock/infrastructure/grpc"
	grpcv1 "github.com/liquidmetal-dev/flintlock/infrastructure/grpc/v1"
	grpcv1alpha1 "github.com/liquidmetal-dev/flintlock/infrastructure/grpc/v1alpha1"
	"github.com/liquidmetal-dev/flintlock/infrastructure/mock"
	"github.com/liquidmetal-dev/flintlock/pkg/ptr"
)

func TestDualServe_V1AndV1Alpha1OnSameServer(t *testing.T) {
	RegisterTestingT(t)

	mockCtrl := gomock.NewController(t)
	mvmCmd := mock.NewMockMicroVMCommandUseCases(mockCtrl)
	mvmQuery := mock.NewMockMicroVMQueryUseCases(mockCtrl)
	snapCmd := mock.NewMockSnapshotCommandUseCases(mockCtrl)
	snapQuery := mock.NewMockSnapshotQueryUseCases(mockCtrl)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	Expect(err).NotTo(HaveOccurred())
	defer ln.Close()

	info := grpccommon.InfoConfig{
		StartTime:       time.Now().Add(-2 * time.Second),
		ExecEnabled:     true,
		SSHProxyEnabled: true,
		GRPCAPIEndpoint: ln.Addr().String(),
	}

	srv := gogrpc.NewServer()
	flintlockv1.RegisterMicroVMServiceServer(srv, grpcv1.NewServer(mvmCmd, mvmQuery, info))
	flintlockv1.RegisterSnapshotServiceServer(srv, grpcv1.NewSnapshotServer(snapCmd, snapQuery))
	flintlockv1.RegisterMicroVMExecServiceServer(srv, grpcv1.NewExecServer(mvmQuery))
	flintlockv1.RegisterMicroVMSSHProxyServiceServer(srv, grpcv1.NewSSHProxyServer(mvmQuery))

	mvmv1alpha1.RegisterMicroVMServer(srv, grpcv1alpha1.NewServer(mvmCmd, mvmQuery, info))
	snapv1alpha1.RegisterSnapshotServiceServer(srv, grpcv1alpha1.NewSnapshotServer(snapCmd, snapQuery))
	execv1alpha1.RegisterMicroVMExecServer(srv, grpcv1alpha1.NewExecServer(mvmQuery))
	sshv1alpha1.RegisterMicroVMSSHProxyServer(srv, grpcv1alpha1.NewSSHProxyServer(mvmQuery))

	reflection.Register(srv)

	go func() { _ = srv.Serve(ln) }()
	defer srv.Stop()

	conn, err := gogrpc.NewClient(ln.Addr().String(), gogrpc.WithTransportCredentials(insecure.NewCredentials()))
	Expect(err).NotTo(HaveOccurred())
	defer conn.Close()

	ctx := context.Background()

	// 1. Verify reflection advertises both flintlock.v1 and legacy v1alpha1 services.
	reflClient := reflectionv1.NewServerReflectionClient(conn)
	reflStream, err := reflClient.ServerReflectionInfo(ctx)
	Expect(err).NotTo(HaveOccurred())
	Expect(reflStream.Send(&reflectionv1.ServerReflectionRequest{
		MessageRequest: &reflectionv1.ServerReflectionRequest_ListServices{ListServices: "*"},
	})).To(Succeed())
	reflResp, err := reflStream.Recv()
	Expect(err).NotTo(HaveOccurred())

	var serviceNames []string
	for _, svc := range reflResp.GetListServicesResponse().GetService() {
		serviceNames = append(serviceNames, svc.GetName())
	}
	Expect(serviceNames).To(ContainElements(
		"flintlock.v1.MicroVMService",
		"flintlock.v1.SnapshotService",
		"flintlock.v1.MicroVMExecService",
		"flintlock.v1.MicroVMSSHProxyService",
		"microvm.services.api.v1alpha1.MicroVM",
		"snapshot.services.api.v1alpha1.SnapshotService",
		"microvmexec.services.api.v1alpha1.MicroVMExec",
		"microvmsshproxy.services.api.v1alpha1.MicroVMSSHProxy",
	))

	// 2. Verify MicroVM RPCs through both v1 and v1alpha1 against the same use cases.
	vmid, err := models.NewVMID("vm1", "default", "uid-1")
	Expect(err).NotTo(HaveOccurred())
	mvm := &models.MicroVM{
		ID:     *vmid,
		Spec:   models.MicroVMSpec{VCPU: 2, MemoryInMb: 1024},
		Status: models.MicroVMStatus{State: models.CreatedState},
	}

	mvmCmd.EXPECT().CreateMicroVM(gomock.Any(), gomock.Any()).Return(mvm, nil).Times(2)
	mvmQuery.EXPECT().GetMicroVM(gomock.Any(), "uid-1").Return(mvm, nil).Times(2)
	mvmQuery.EXPECT().GetAllMicroVM(gomock.Any(), models.ListMicroVMQuery{"namespace": "default"}).
		Return([]*models.MicroVM{mvm}, nil).Times(2)
	mvmCmd.EXPECT().PauseMicroVM(gomock.Any(), "uid-1").Return(nil).Times(2)
	mvmCmd.EXPECT().ResumeMicroVM(gomock.Any(), "uid-1").Return(nil).Times(2)
	mvmCmd.EXPECT().DeleteMicroVM(gomock.Any(), "uid-1").Return(nil).Times(2)

	v1Client := flintlockv1.NewMicroVMServiceClient(conn)
	v1a1Client := mvmv1alpha1.NewMicroVMClient(conn)

	v1Info, err := v1Client.ServerInfo(ctx, &flintlockv1.ServerInfoRequest{})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1Info.GetExec().GetEnabled()).To(BeTrue())
	Expect(v1Info.GetSshProxy().GetAddress()).To(Equal(ln.Addr().String()))

	v1a1Info, err := v1a1Client.ServerInfo(ctx, &emptypb.Empty{})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1a1Info.GetExec().GetEnabled()).To(BeTrue())
	Expect(v1a1Info.GetSshProxy().GetAddress()).To(Equal(ln.Addr().String()))

	v1Created, err := v1Client.CreateMicroVM(ctx, &flintlockv1.CreateMicroVMRequest{
		Source: &flintlockv1.CreateMicroVMRequest_Microvm{
			Microvm: &flintlockv1.MicroVMSpec{
				Id: "vm1", Namespace: "default", Vcpu: 2, MemoryInMb: 1024,
				Kernel:     &flintlockv1.Kernel{Image: "docker.io/test/kernel:v1"},
				RootVolume: &flintlockv1.Volume{Id: "root", Source: &flintlockv1.VolumeSource{ContainerSource: ptr.String("docker.io/test/root:v1")}},
				Interfaces: []*flintlockv1.NetworkInterface{{DeviceId: "eth1", Type: flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_TAP}},
			},
		},
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1Created.GetMicrovm().GetStatus().GetState()).To(Equal(flintlockv1.MicroVMState_MICRO_VM_STATE_CREATED))

	v1a1Created, err := v1a1Client.CreateMicroVM(ctx, &mvmv1alpha1.CreateMicroVMRequest{
		Microvm: &types.MicroVMSpec{
			Id: "vm1", Namespace: "default", Vcpu: 2, MemoryInMb: 1024,
			Kernel:     &types.Kernel{Image: "docker.io/test/kernel:v1"},
			RootVolume: &types.Volume{Id: "root", Source: &types.VolumeSource{ContainerSource: ptr.String("docker.io/test/root:v1")}},
			Interfaces: []*types.NetworkInterface{{DeviceId: "eth1", Type: types.NetworkInterface_TAP}},
		},
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1a1Created.GetMicrovm().GetStatus().GetState()).To(Equal(types.MicroVMStatus_CREATED))

	v1Got, err := v1Client.GetMicroVM(ctx, &flintlockv1.GetMicroVMRequest{Uid: "uid-1"})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1Got.GetMicrovm().GetSpec().GetId()).To(Equal("vm1"))

	v1a1Got, err := v1a1Client.GetMicroVM(ctx, &mvmv1alpha1.GetMicroVMRequest{Uid: "uid-1"})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1a1Got.GetMicrovm().GetSpec().GetId()).To(Equal("vm1"))

	v1Listed, err := v1Client.ListMicroVMs(ctx, &flintlockv1.ListMicroVMsRequest{Namespace: "default"})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1Listed.GetMicrovms()).To(HaveLen(1))

	v1a1Listed, err := v1a1Client.ListMicroVMs(ctx, &mvmv1alpha1.ListMicroVMsRequest{Namespace: "default"})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1a1Listed.GetMicrovm()).To(HaveLen(1))

	_, err = v1Client.PauseMicroVM(ctx, &flintlockv1.PauseMicroVMRequest{Uid: "uid-1"})
	Expect(err).NotTo(HaveOccurred())
	_, err = v1a1Client.PauseMicroVM(ctx, &mvmv1alpha1.PauseMicroVMRequest{Uid: "uid-1"})
	Expect(err).NotTo(HaveOccurred())

	_, err = v1Client.ResumeMicroVM(ctx, &flintlockv1.ResumeMicroVMRequest{Uid: "uid-1"})
	Expect(err).NotTo(HaveOccurred())
	_, err = v1a1Client.ResumeMicroVM(ctx, &mvmv1alpha1.ResumeMicroVMRequest{Uid: "uid-1"})
	Expect(err).NotTo(HaveOccurred())

	_, err = v1Client.DeleteMicroVM(ctx, &flintlockv1.DeleteMicroVMRequest{Uid: "uid-1"})
	Expect(err).NotTo(HaveOccurred())
	_, err = v1a1Client.DeleteMicroVM(ctx, &mvmv1alpha1.DeleteMicroVMRequest{Uid: "uid-1"})
	Expect(err).NotTo(HaveOccurred())

	// 3. Verify Snapshot RPCs through both v1 and v1alpha1 on the same listener.
	snap := &models.Snapshot{
		UID:       "snap-1",
		Name:      "nightly",
		Namespace: "default",
		Source:    *vmid,
		Status:    models.SnapshotStatus{Phase: models.SnapshotPhaseReady},
	}

	snapCmd.EXPECT().CreateSnapshot(gomock.Any(), gomock.Any()).Return(snap, nil).Times(2)
	snapQuery.EXPECT().GetSnapshot(gomock.Any(), models.SnapshotRef{UID: "snap-1"}).Return(snap, nil).Times(2)
	snapQuery.EXPECT().GetAllSnapshots(gomock.Any(), ports.SnapshotListOptions{Namespace: "default"}).
		Return([]*models.Snapshot{snap}, nil).Times(2)
	snapCmd.EXPECT().DeleteSnapshot(gomock.Any(), models.SnapshotRef{UID: "snap-1"}).Return(nil).Times(2)

	v1SnapClient := flintlockv1.NewSnapshotServiceClient(conn)
	v1a1SnapClient := snapv1alpha1.NewSnapshotServiceClient(conn)

	v1Snap, err := v1SnapClient.CreateSnapshot(ctx, &flintlockv1.CreateSnapshotRequest{SourceUid: "uid-1"})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1Snap.GetSnapshot().GetStatus().GetPhase()).To(Equal(flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_READY))

	v1a1Snap, err := v1a1SnapClient.CreateSnapshot(ctx, &snapv1alpha1.CreateSnapshotRequest{SourceUid: "uid-1"})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1a1Snap.GetSnapshot().GetStatus().GetPhase()).To(Equal(types.SnapshotStatus_READY))

	_, err = v1SnapClient.GetSnapshot(ctx, &flintlockv1.GetSnapshotRequest{
		Ref: &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Uid{Uid: "snap-1"}},
	})
	Expect(err).NotTo(HaveOccurred())

	_, err = v1a1SnapClient.GetSnapshot(ctx, &snapv1alpha1.GetSnapshotRequest{
		Ref: &types.SnapshotRef{Ref: &types.SnapshotRef_Uid{Uid: "snap-1"}},
	})
	Expect(err).NotTo(HaveOccurred())

	v1Snaps, err := v1SnapClient.ListSnapshots(ctx, &flintlockv1.ListSnapshotsRequest{Namespace: "default"})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1Snaps.GetSnapshots()).To(HaveLen(1))

	v1a1Snaps, err := v1a1SnapClient.ListSnapshots(ctx, &snapv1alpha1.ListSnapshotsRequest{Namespace: "default"})
	Expect(err).NotTo(HaveOccurred())
	Expect(v1a1Snaps.GetSnapshots()).To(HaveLen(1))

	_, err = v1SnapClient.DeleteSnapshot(ctx, &flintlockv1.DeleteSnapshotRequest{
		Ref: &flintlockv1.SnapshotRef{Ref: &flintlockv1.SnapshotRef_Uid{Uid: "snap-1"}},
	})
	Expect(err).NotTo(HaveOccurred())

	_, err = v1a1SnapClient.DeleteSnapshot(ctx, &snapv1alpha1.DeleteSnapshotRequest{
		Ref: &types.SnapshotRef{Ref: &types.SnapshotRef_Uid{Uid: "snap-1"}},
	})
	Expect(err).NotTo(HaveOccurred())

	// 4. Verify Exec and SSHProxy streams route cleanly on both v1 and v1alpha1.
	v1ExecStream, err := flintlockv1.NewMicroVMExecServiceClient(conn).ExecCommand(ctx)
	Expect(err).NotTo(HaveOccurred())
	Expect(v1ExecStream.Send(&flintlockv1.ExecCommandRequest{})).To(Succeed())
	_, err = v1ExecStream.Recv()
	Expect(status.Code(err)).To(Equal(codes.InvalidArgument))

	v1a1ExecStream, err := execv1alpha1.NewMicroVMExecClient(conn).ExecCommand(ctx)
	Expect(err).NotTo(HaveOccurred())
	Expect(v1a1ExecStream.Send(&execv1alpha1.ExecCommandRequest{})).To(Succeed())
	_, err = v1a1ExecStream.Recv()
	Expect(status.Code(err)).To(Equal(codes.InvalidArgument))

	v1SSHStream, err := flintlockv1.NewMicroVMSSHProxyServiceClient(conn).SSHProxy(ctx)
	Expect(err).NotTo(HaveOccurred())
	Expect(v1SSHStream.Send(&flintlockv1.SSHProxyRequest{})).To(Succeed())
	_, err = v1SSHStream.Recv()
	Expect(status.Code(err)).To(Equal(codes.InvalidArgument))

	v1a1SSHStream, err := sshv1alpha1.NewMicroVMSSHProxyClient(conn).SSHProxy(ctx)
	Expect(err).NotTo(HaveOccurred())
	Expect(v1a1SSHStream.Send(&sshv1alpha1.SSHProxyRequest{})).To(Succeed())
	_, err = v1a1SSHStream.Recv()
	Expect(status.Code(err)).To(Equal(codes.InvalidArgument))
}
