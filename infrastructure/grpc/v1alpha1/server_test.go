package v1alpha1_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	. "github.com/onsi/gomega"
	grpcPkg "google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"

	mvm1 "github.com/liquidmetal-dev/flintlock/api/services/microvm/v1alpha1"
	"github.com/liquidmetal-dev/flintlock/api/types"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/infrastructure/grpc"
	"github.com/liquidmetal-dev/flintlock/infrastructure/grpc/v1alpha1"
	"github.com/liquidmetal-dev/flintlock/infrastructure/mock"
	"github.com/liquidmetal-dev/flintlock/internal/version"
)

func TestServer_CreateMicroVM(t *testing.T) {
	tt := []struct {
		name        string
		createReq   *mvm1.CreateMicroVMRequest
		expectError bool
		expect      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder)
		expectedID  string
		expectedNS  string
	}{
		{
			name:        "nil request should fail with error",
			expectError: true,
			expect:      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {},
		},
		{
			name:        "nil spec should fail with error",
			createReq:   &mvm1.CreateMicroVMRequest{},
			expectError: true,
			expect:      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {},
		},
		{
			name:        "missing id should fail with error",
			createReq:   createTestCreateRequest("", ""),
			expectError: true,
			expect:      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {},
		},
		{
			name:        "error from usecase should fail with error",
			createReq:   createTestCreateRequest("mvm1", "default"),
			expectError: true,
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				cm.CreateMicroVM(
					gomock.AssignableToTypeOf(context.Background()),
					gomock.Any(),
				).Return(
					nil,
					errors.New("a random error occurred"),
				)
			},
		},
		{
			name:        "valid spec should not fail",
			createReq:   createTestCreateRequest("mvm1", "default"),
			expectError: false,
			expectedID:  "mvm1",
			expectedNS:  "default",
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				vmid, _ := models.NewVMID("mvm1", "default", "uid")

				cm.CreateMicroVM(
					gomock.AssignableToTypeOf(context.Background()),
					gomock.Any(),
				).Return(
					&models.MicroVM{
						ID:      *vmid,
						Version: 0,
						Spec:    models.MicroVMSpec{},
						Status: models.MicroVMStatus{
							State: models.CreatedState,
						},
					},
					nil,
				)
			},
		},
		{
			name: "sanitizes control characters before invoking usecase",
			createReq: (func() *mvm1.CreateMicroVMRequest {
				filename := "kernel"
				mac := "AA:FF:00:00:00:01"
				rootSource := "\n ghcr.io/test/root:latest\r"
				additionalSource := "\tghcr.io/test/additional:latest\n"
				initrdImage := "\n ghcr.io/test/initrd:latest\n"

				return &mvm1.CreateMicroVMRequest{
					Microvm: &types.MicroVMSpec{
						Id:         "mvm-sanitize",
						Namespace:  "default",
						Vcpu:       2,
						MemoryInMb: 1024,
						Kernel: &types.Kernel{
							Image:    "\n ghcr.io/test/kernel:latest\t",
							Filename: &filename,
						},
						Initrd: &types.Initrd{
							Image: initrdImage,
						},
						Interfaces: []*types.NetworkInterface{
							{
								DeviceId: "eth0",
								GuestMac: &mac,
								Type:     types.NetworkInterface_MACVTAP,
							},
						},
						RootVolume: &types.Volume{
							Id: "root",
							Source: &types.VolumeSource{
								ContainerSource: &rootSource,
							},
						},
						AdditionalVolumes: []*types.Volume{
							{
								Id: "extra",
								Source: &types.VolumeSource{
									ContainerSource: &additionalSource,
								},
							},
						},
					},
				}
			})(),
			expectError: false,
			expectedID:  "mvm-sanitize",
			expectedNS:  "default",
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				vmid, _ := models.NewVMID("mvm-sanitize", "default", "uid")
				cm.CreateMicroVM(
					gomock.AssignableToTypeOf(context.Background()),
					gomock.AssignableToTypeOf(&models.MicroVM{}),
				).DoAndReturn(func(_ context.Context, mvm *models.MicroVM) (*models.MicroVM, error) {
					Expect(string(mvm.Spec.Kernel.Image)).To(Equal("ghcr.io/test/kernel:latest"))
					Expect(mvm.Spec.Initrd).NotTo(BeNil())
					Expect(string(mvm.Spec.Initrd.Image)).To(Equal("ghcr.io/test/initrd:latest"))
					Expect(mvm.Spec.RootVolume.Source.Container).NotTo(BeNil())
					Expect(string(mvm.Spec.RootVolume.Source.Container.Image)).To(Equal("ghcr.io/test/root:latest"))
					Expect(len(mvm.Spec.AdditionalVolumes)).To(Equal(1))
					Expect(string(mvm.Spec.AdditionalVolumes[0].Source.Container.Image)).To(Equal("ghcr.io/test/additional:latest"))

					return &models.MicroVM{
						ID:      *vmid,
						Version: 0,
						Spec:    mvm.Spec,
						Status: models.MicroVMStatus{
							State: models.CreatedState,
						},
					}, nil
				})
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			mockCtrl := gomock.NewController(t)
			cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
			qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

			tc.expect(cm.EXPECT(), qm.EXPECT())

			ctx := context.Background()
			svr := v1alpha1.NewServer(cm, qm, grpc.InfoConfig{})
			resp, err := svr.CreateMicroVM(ctx, tc.createReq)

			if tc.expectError {
				Expect(err).To(HaveOccurred())
			} else {
				Expect(err).NotTo(HaveOccurred())
				if tc.expectedID != "" {
					Expect(resp.Microvm.Spec.Id).To(Equal(tc.expectedID))
				}
				if tc.expectedNS != "" {
					Expect(resp.Microvm.Spec.Namespace).To(Equal(tc.expectedNS))
				}
			}
		})
	}
}

func TestServer_DeleteMicroVM(t *testing.T) {
	tt := []struct {
		name        string
		deleteReq   *mvm1.DeleteMicroVMRequest
		expectError bool
		expect      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder)
	}{
		{
			name:        "nil request should fail with error",
			expectError: true,
			expect:      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {},
		},
		{
			name:        "missing id should fail with error",
			deleteReq:   &mvm1.DeleteMicroVMRequest{Uid: ""},
			expectError: true,
			expect:      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {},
		},
		{
			name:        "error from usecase should fail with error",
			deleteReq:   &mvm1.DeleteMicroVMRequest{Uid: "testuid"},
			expectError: true,
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				cm.DeleteMicroVM(
					gomock.AssignableToTypeOf(context.Background()),
					gomock.Not(gomock.Eq("")),
				).Return(
					errors.New("a random error occurred"),
				)
			},
		},
		{
			name:        "valid request and no error from delete microvm usecase should success",
			deleteReq:   &mvm1.DeleteMicroVMRequest{Uid: "testuid"},
			expectError: false,
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				cm.DeleteMicroVM(
					gomock.AssignableToTypeOf(context.Background()),
					gomock.Not(gomock.Eq("")),
				).Return(
					nil,
				)
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			mockCtrl := gomock.NewController(t)
			cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
			qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

			tc.expect(cm.EXPECT(), qm.EXPECT())

			ctx := context.Background()
			svr := v1alpha1.NewServer(cm, qm, grpc.InfoConfig{})
			_, err := svr.DeleteMicroVM(ctx, tc.deleteReq)

			if tc.expectError {
				Expect(err).To(HaveOccurred())
			} else {
				Expect(err).NotTo(HaveOccurred())
			}
		})
	}
}

func TestServer_GetMicroVM(t *testing.T) {
	tt := []struct {
		name        string
		getReq      *mvm1.GetMicroVMRequest
		expectError bool
		expect      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder)
	}{
		{
			name:        "nil request should fail with error",
			expectError: true,
			expect:      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {},
		},
		{
			name:        "missing id should fail with error",
			getReq:      &mvm1.GetMicroVMRequest{Uid: ""},
			expectError: true,
			expect:      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {},
		},
		{
			name:        "error from usecase should fail with error",
			getReq:      &mvm1.GetMicroVMRequest{Uid: "testuid"},
			expectError: true,
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				qm.GetMicroVM(
					gomock.AssignableToTypeOf(context.Background()),
					gomock.Not(gomock.Eq("")),
				).Return(
					nil,
					errors.New("a random error occurred"),
				)
			},
		},
		{
			name:        "valid request with no error should succeed",
			getReq:      &mvm1.GetMicroVMRequest{Uid: "testuid"},
			expectError: false,
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				vmid, _ := models.NewVMID("mvm1", "default", "testuid")

				qm.GetMicroVM(
					gomock.AssignableToTypeOf(context.Background()),
					gomock.Not(gomock.Eq("")),
				).Return(
					&models.MicroVM{
						ID:      *vmid,
						Version: 1,
						Spec:    models.MicroVMSpec{},
						Status: models.MicroVMStatus{
							State: models.CreatedState,
						},
					},
					nil,
				)
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			mockCtrl := gomock.NewController(t)
			cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
			qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

			tc.expect(cm.EXPECT(), qm.EXPECT())

			ctx := context.Background()
			svr := v1alpha1.NewServer(cm, qm, grpc.InfoConfig{})
			resp, err := svr.GetMicroVM(ctx, tc.getReq)

			if tc.expectError {
				Expect(err).To(HaveOccurred())
			} else {
				Expect(err).NotTo(HaveOccurred())
				Expect(resp.Microvm.Status.State).To(Equal(types.MicroVMStatus_CREATED))
			}
		})
	}
}

func TestServer_GetMicroVM_Conditions(t *testing.T) {
	RegisterTestingT(t)

	t1 := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	t3 := t2.Add(time.Minute)
	vmid, _ := models.NewVMID("mvm1", "default", "testuid")

	mockCtrl := gomock.NewController(t)
	cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
	qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

	qm.EXPECT().GetMicroVM(gomock.Any(), "testuid").Return(&models.MicroVM{
		ID: *vmid,
		Status: models.MicroVMStatus{
			State: models.CreatedState,
			Conditions: models.Conditions{
				{Type: models.ConditionVMMRunning, Status: models.ConditionTrue, Reason: models.ReasonRunning, Message: "msg", LastTransition: t1},
				{Type: models.ConditionGuestAgentReady, Status: models.ConditionFalse, Reason: models.ReasonPingTimeout, LastTransition: t2},
				{Type: "Other", Status: models.ConditionUnknown, LastTransition: t3},
			},
		},
	}, nil)

	svr := v1alpha1.NewServer(cm, qm, grpc.InfoConfig{})
	resp, err := svr.GetMicroVM(context.Background(), &mvm1.GetMicroVMRequest{Uid: "testuid"})
	Expect(err).NotTo(HaveOccurred())

	conds := resp.Microvm.Status.Conditions
	Expect(conds).To(HaveLen(3))

	Expect(conds[0].Type).To(Equal("VMMRunning"))
	Expect(conds[0].Status).To(Equal(types.MicroVMCondition_TRUE))
	Expect(conds[0].Reason).To(Equal("Running"))
	Expect(conds[0].Message).To(Equal("msg"))
	Expect(conds[0].LastTransition.AsTime().Equal(t1)).To(BeTrue())

	Expect(conds[1].Type).To(Equal("GuestAgentReady"))
	Expect(conds[1].Status).To(Equal(types.MicroVMCondition_FALSE))
	Expect(conds[1].Reason).To(Equal("PingTimeout"))
	Expect(conds[1].LastTransition.AsTime().Equal(t2)).To(BeTrue())

	Expect(conds[2].Status).To(Equal(types.MicroVMCondition_UNKNOWN))
}

func TestServer_ListMicroVMs(t *testing.T) {
	tt := []struct {
		name        string
		listReq     *mvm1.ListMicroVMsRequest
		expectError bool
		expect      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder)
	}{
		{
			name:        "nil request should fail with error",
			expectError: true,
			expect:      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {},
		},
		{
			name:        "missing namespace should not fail with error",
			listReq:     &mvm1.ListMicroVMsRequest{Namespace: ""},
			expectError: false,
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				qm.GetAllMicroVM(gomock.AssignableToTypeOf(
					context.Background()),
					gomock.Not(gomock.Eq("")),
				).Return(
					[]*models.MicroVM{
						{
							Version: 1,
							Status: models.MicroVMStatus{
								State: models.CreatedState,
							},
						},
						{
							Version: 1,
							Status: models.MicroVMStatus{
								State: models.CreatedState,
							},
						},
					},
					nil,
				)
			},
		},
		{
			name:        "error from usecase should fail with error",
			listReq:     &mvm1.ListMicroVMsRequest{Namespace: "default"},
			expectError: true,
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				qm.GetAllMicroVM(gomock.AssignableToTypeOf(
					context.Background()),
					gomock.Not(gomock.Eq("")),
				).Return(
					nil,
					errors.New("a random error occurred"),
				)
			},
		},
		{
			name:        "valid request should succeed and return data",
			listReq:     &mvm1.ListMicroVMsRequest{Namespace: "default"},
			expectError: false,
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				qm.GetAllMicroVM(gomock.AssignableToTypeOf(
					context.Background()),
					gomock.Not(gomock.Eq("")),
				).Return(
					[]*models.MicroVM{
						{
							Version: 1,
							Status: models.MicroVMStatus{
								State: models.CreatedState,
							},
						},
						{
							Version: 1,
							Status: models.MicroVMStatus{
								State: models.CreatedState,
							},
						},
					},
					nil,
				)
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			mockCtrl := gomock.NewController(t)
			cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
			qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

			tc.expect(cm.EXPECT(), qm.EXPECT())

			ctx := context.Background()
			svr := v1alpha1.NewServer(cm, qm, grpc.InfoConfig{})
			resp, err := svr.ListMicroVMs(ctx, tc.listReq)

			if tc.expectError {
				Expect(err).To(HaveOccurred())
			} else {
				Expect(err).NotTo(HaveOccurred())
				for _, mvm := range resp.Microvm {
					Expect(mvm.Version).To(Equal(int32(1)))
					Expect(mvm.Status.State).To(Equal(types.MicroVMStatus_CREATED))
				}
			}
		})
	}
}

func TestServer_ListMicroVMsStream(t *testing.T) {
	tt := []struct {
		name        string
		listReq     *mvm1.ListMicroVMsRequest
		expectError bool
		expect      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder)
	}{
		{
			name:        "nil request should fail with error",
			expectError: true,
			expect:      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {},
		},
		{
			name:        "missing namespace should fail with error",
			listReq:     &mvm1.ListMicroVMsRequest{Namespace: ""},
			expectError: true,
			expect:      func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {},
		},
		{
			name:        "error from usecase should fail with error",
			listReq:     &mvm1.ListMicroVMsRequest{Namespace: "default"},
			expectError: true,
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				qm.GetAllMicroVM(gomock.AssignableToTypeOf(
					context.Background()),
					gomock.Not(gomock.Eq("")),
				).Return(
					nil,
					errors.New("a random error occurred"),
				)
			},
		},
		{
			name:        "valid request should succeed and return data",
			listReq:     &mvm1.ListMicroVMsRequest{Namespace: "default"},
			expectError: false,
			expect: func(cm *mock.MockMicroVMCommandUseCasesMockRecorder, qm *mock.MockMicroVMQueryUseCasesMockRecorder) {
				qm.GetAllMicroVM(gomock.AssignableToTypeOf(
					context.Background()),
					gomock.Not(gomock.Eq("")),
				).Return(
					[]*models.MicroVM{
						{
							Version: 1,
							Status: models.MicroVMStatus{
								State: models.CreatedState,
							},
						},
						{
							Version: 1,
							Status: models.MicroVMStatus{
								State: models.CreatedState,
							},
						},
					},
					nil,
				)
			},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			mockCtrl := gomock.NewController(t)
			cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
			qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

			ctx := context.Background()
			sendChan := make(chan *mvm1.ListMessage, 10)

			tc.expect(cm.EXPECT(), qm.EXPECT())
			mockStreamServer := makeMockListStream(ctx, sendChan)

			svr := v1alpha1.NewServer(cm, qm, grpc.InfoConfig{})
			err := svr.ListMicroVMsStream(tc.listReq, mockStreamServer)

			close(sendChan)

			if tc.expectError {
				Expect(err).To(HaveOccurred())
			} else {
				Expect(err).NotTo(HaveOccurred())
				for msg := range sendChan {
					Expect(msg.Microvm.Version).To(Equal(int32(1)))
					Expect(msg.Microvm.Status.State).To(Equal(types.MicroVMStatus_CREATED))
				}
			}
		})
	}
}

func TestServer_ServerInfo(t *testing.T) {
	tt := []struct {
		name           string
		info           grpc.InfoConfig
		expectExec     *mvm1.GuestAgentServiceInfo
		expectSSHProxy *mvm1.GuestAgentServiceInfo
		minUptime      time.Duration
		wantZeroUptime bool
	}{
		{
			name: "exec and ssh-proxy disabled",
			info: grpc.InfoConfig{
				StartTime:       time.Now().Add(-5 * time.Second),
				ExecEnabled:     false,
				SSHProxyEnabled: false,
				GRPCAPIEndpoint: "127.0.0.1:9090",
			},
			expectExec:     &mvm1.GuestAgentServiceInfo{Enabled: false, Address: ""},
			expectSSHProxy: &mvm1.GuestAgentServiceInfo{Enabled: false, Address: ""},
			minUptime:      5 * time.Second,
		},
		{
			name: "exec and ssh-proxy enabled",
			info: grpc.InfoConfig{
				StartTime:       time.Now().Add(-5 * time.Second),
				ExecEnabled:     true,
				SSHProxyEnabled: true,
				GRPCAPIEndpoint: "127.0.0.1:9090",
			},
			expectExec:     &mvm1.GuestAgentServiceInfo{Enabled: true, Address: "127.0.0.1:9090"},
			expectSSHProxy: &mvm1.GuestAgentServiceInfo{Enabled: true, Address: "127.0.0.1:9090"},
			minUptime:      5 * time.Second,
		},
		{
			name:           "zero StartTime reports zero uptime rather than a bogus value",
			info:           grpc.InfoConfig{},
			expectExec:     &mvm1.GuestAgentServiceInfo{Enabled: false, Address: ""},
			expectSSHProxy: &mvm1.GuestAgentServiceInfo{Enabled: false, Address: ""},
			wantZeroUptime: true,
		},
		{
			name: "StartTime in the future reports zero uptime rather than a negative value",
			info: grpc.InfoConfig{
				StartTime: time.Now().Add(time.Hour),
			},
			expectExec:     &mvm1.GuestAgentServiceInfo{Enabled: false, Address: ""},
			expectSSHProxy: &mvm1.GuestAgentServiceInfo{Enabled: false, Address: ""},
			wantZeroUptime: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			mockCtrl := gomock.NewController(t)
			cm := mock.NewMockMicroVMCommandUseCases(mockCtrl)
			qm := mock.NewMockMicroVMQueryUseCases(mockCtrl)

			svr := v1alpha1.NewServer(cm, qm, tc.info)

			resp, err := svr.ServerInfo(context.Background(), &emptypb.Empty{})
			Expect(err).NotTo(HaveOccurred())

			Expect(resp.GetVersion().GetVersion()).To(Equal(version.Version))
			Expect(resp.GetVersion().GetBuildDate()).To(Equal(version.BuildDate))
			Expect(resp.GetVersion().GetCommitHash()).To(Equal(version.CommitHash))

			if tc.wantZeroUptime {
				Expect(resp.GetUptime().AsDuration()).To(Equal(time.Duration(0)))
			} else {
				Expect(resp.GetUptime().AsDuration()).To(BeNumerically(">=", tc.minUptime))
			}

			Expect(resp.GetExec()).To(Equal(tc.expectExec))
			Expect(resp.GetSshProxy()).To(Equal(tc.expectSSHProxy))
		})
	}
}

func createTestCreateRequest(id, namespace string) *mvm1.CreateMicroVMRequest {
	filename := "kernel"
	mac := "AA:FF:00:00:00:01"
	containerSource := "docker.io/library/ubuntu:groovy"
	rootVolSize := int32(20000)

	return &mvm1.CreateMicroVMRequest{
		Microvm: &types.MicroVMSpec{
			Id:         id,
			Namespace:  namespace,
			Vcpu:       2,
			MemoryInMb: 1024,
			Kernel: &types.Kernel{
				Image:    "docker.io/linuxkit/kernel:5.4.129",
				Filename: &filename,
			},
			Interfaces: []*types.NetworkInterface{
				{
					DeviceId: "eth0",
					GuestMac: &mac,
					Type:     types.NetworkInterface_MACVTAP,
				},
				{
					DeviceId: "eth1",
					Type:     types.NetworkInterface_TAP,
				},
			},
			RootVolume: &types.Volume{
				Id:         "root",
				IsReadOnly: false,
				Source: &types.VolumeSource{
					ContainerSource: &containerSource,
				},
				SizeInMb: &rootVolSize,
			},
		},
	}
}

func makeMockListStream(ctx context.Context, sendChan chan *mvm1.ListMessage) *MockListStream {
	return &MockListStream{
		ctx:        ctx,
		serverSend: sendChan,
	}
}

type MockListStream struct {
	grpcPkg.ServerStream
	ctx        context.Context
	serverSend chan *mvm1.ListMessage
}

func (mls *MockListStream) Context() context.Context {
	return mls.ctx
}

func (mls *MockListStream) Send(resp *mvm1.ListMessage) error {
	mls.serverSend <- resp

	return nil
}
