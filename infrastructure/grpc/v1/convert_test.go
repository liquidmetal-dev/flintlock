package v1

import (
	"testing"
	"time"

	g "github.com/onsi/gomega"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/pkg/ptr"
)

func TestConvert_AllowGuestAgentRoundTrip(t *testing.T) {
	g.RegisterTestingT(t)

	spec := &flintlockv1.MicroVMSpec{
		Id:              "test",
		Namespace:       "ns",
		AllowGuestAgent: true,
	}

	model, err := convertMicroVMToModel(spec)
	g.Expect(err).NotTo(g.HaveOccurred())
	g.Expect(model.Spec.AllowGuestAgent).To(g.BeTrue())

	back := convertModelToMicroVMSpec(model)
	g.Expect(back.AllowGuestAgent).To(g.BeTrue())
}

func TestConvert_CPUConfigAndBalloonRoundTrip(t *testing.T) {
	g.RegisterTestingT(t)

	spec := &flintlockv1.MicroVMSpec{
		Id:        "test",
		Namespace: "ns",
		CpuConfig: &flintlockv1.CPUConfig{
			FeaturesToEnable:         []string{"amx"},
			KvmCapabilitiesToDisable: []string{"56"},
		},
		Balloon: &flintlockv1.Balloon{FreePageReporting: true},
	}

	model, err := convertMicroVMToModel(spec)
	g.Expect(err).NotTo(g.HaveOccurred())
	g.Expect(model.Spec.CPUConfig).To(g.Equal(&models.CPUConfig{
		FeaturesToEnable:         []string{"amx"},
		KVMCapabilitiesToDisable: []string{"56"},
	}))
	g.Expect(model.Spec.Balloon).To(g.Equal(&models.Balloon{FreePageReporting: true}))

	back := convertModelToMicroVMSpec(model)
	g.Expect(back.CpuConfig.GetFeaturesToEnable()).To(g.ConsistOf("amx"))
	g.Expect(back.CpuConfig.GetKvmCapabilitiesToDisable()).To(g.ConsistOf("56"))
	g.Expect(back.Balloon.GetFreePageReporting()).To(g.BeTrue())
}

func TestConvert_NetworkInterfaceType(t *testing.T) {
	tt := []struct {
		name      string
		protoType flintlockv1.NetworkInterfaceType
		wantModel models.IfaceType
	}{
		{
			name:      "unspecified maps to empty so validation rejects it",
			protoType: flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_UNSPECIFIED,
			wantModel: "",
		},
		{
			name:      "tap",
			protoType: flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_TAP,
			wantModel: models.IfaceTypeTap,
		},
		{
			name:      "macvtap",
			protoType: flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_MACVTAP,
			wantModel: models.IfaceTypeMacvtap,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g.RegisterTestingT(t)

			netInt := &flintlockv1.NetworkInterface{
				DeviceId:  "eth1",
				Type:      tc.protoType,
				Overrides: &flintlockv1.NetworkOverrides{}, // nil BridgeName must not panic
			}

			model := convertNetworkInterfaceToModel(netInt)
			g.Expect(model.Type).To(g.Equal(tc.wantModel))
			g.Expect(model.BridgeName).To(g.BeEmpty())
		})
	}
}

func TestConvert_VolumeMode(t *testing.T) {
	tt := []struct {
		name      string
		spec      *flintlockv1.Volume
		wantModel models.VolumeMode
		wantProto flintlockv1.VolumeMode
	}{
		{
			name:      "unspecified mode is full",
			spec:      &flintlockv1.Volume{Id: "root"},
			wantModel: models.VolumeModeFull,
			wantProto: flintlockv1.VolumeMode_VOLUME_MODE_FULL,
		},
		{
			name:      "full mode",
			spec:      &flintlockv1.Volume{Id: "root", Mode: flintlockv1.VolumeMode_VOLUME_MODE_FULL},
			wantModel: models.VolumeModeFull,
			wantProto: flintlockv1.VolumeMode_VOLUME_MODE_FULL,
		},
		{
			name:      "overlay mode",
			spec:      &flintlockv1.Volume{Id: "root", Mode: flintlockv1.VolumeMode_VOLUME_MODE_OVERLAY},
			wantModel: models.VolumeModeOverlay,
			wantProto: flintlockv1.VolumeMode_VOLUME_MODE_OVERLAY,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			g.RegisterTestingT(t)

			model := convertVolumeToModel(tc.spec)
			g.Expect(model.Mode).To(g.Equal(tc.wantModel))

			back := convertModelToVolume(model)
			g.Expect(back.Mode).To(g.Equal(tc.wantProto))
		})
	}
}

func TestConvert_StatusAndConditions(t *testing.T) {
	g.RegisterTestingT(t)

	ts := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	mvm := &models.MicroVM{
		Status: models.MicroVMStatus{
			State:     models.PausedState,
			VSockPath: "/var/lib/flintlock/vm/guest-agent.vsock",
			Volumes: models.VolumeStatuses{
				"root": {
					Mount:      models.Mount{Type: models.MountTypeFile, Source: "volumes/root.rw"},
					BaseMount:  &models.Mount{Type: models.MountTypeFile, Source: "volumes/root.base"},
					BaseDigest: "sha256:abc",
				},
			},
			Conditions: models.Conditions{
				{Type: models.ConditionVMMRunning, Status: models.ConditionTrue, Reason: "Running", LastTransition: ts},
				{Type: models.ConditionGuestAgentReady, Status: models.ConditionFalse, Reason: "Stopped", LastTransition: ts},
				{Type: "Custom", Status: models.ConditionUnknown, LastTransition: ts},
			},
		},
	}

	status := convertModelToMicroVMStatus(mvm)
	g.Expect(status.GetState()).To(g.Equal(flintlockv1.MicroVMState_MICRO_VM_STATE_PAUSED))
	g.Expect(status.GetVsockPath()).To(g.Equal("/var/lib/flintlock/vm/guest-agent.vsock"))
	g.Expect(status.GetVolumes()["root"].GetMount().GetType()).To(g.Equal(flintlockv1.MountType_MOUNT_TYPE_FILE))
	g.Expect(status.GetVolumes()["root"].GetBaseDigest()).To(g.Equal("sha256:abc"))
	g.Expect(status.GetConditions()).To(g.HaveLen(3))
	g.Expect(status.GetConditions()[0].GetStatus()).To(g.Equal(flintlockv1.ConditionStatus_CONDITION_STATUS_TRUE))
	g.Expect(status.GetConditions()[1].GetStatus()).To(g.Equal(flintlockv1.ConditionStatus_CONDITION_STATUS_FALSE))
	g.Expect(status.GetConditions()[2].GetStatus()).To(g.Equal(flintlockv1.ConditionStatus_CONDITION_STATUS_UNKNOWN))
}

func TestConvert_SnapshotAndSource(t *testing.T) {
	g.RegisterTestingT(t)

	createdAt := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	modelSnap := &models.Snapshot{
		UID:       "snap-uid",
		Name:      "nightly",
		Namespace: "ns1",
		Source:    *models.NewVMIDForce("vm1", "ns1", "vm-uid"),
		Labels:    map[string]string{"env": "prod"},
		Status: models.SnapshotStatus{
			Phase:     models.SnapshotPhaseReady,
			LocalPath: "/var/lib/flintlock/snapshots/snap-uid",
		},
		CreatedAt: createdAt,
	}

	protoSnap := convertModelToSnapshot(modelSnap)
	g.Expect(protoSnap.GetUid()).To(g.Equal("snap-uid"))
	g.Expect(protoSnap.GetName()).To(g.Equal("nightly"))
	g.Expect(protoSnap.GetSource().GetUid()).To(g.Equal("vm-uid"))
	g.Expect(protoSnap.GetStatus().GetPhase()).To(g.Equal(flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_READY))
	g.Expect(protoSnap.GetCreatedAt().AsTime()).To(g.Equal(createdAt))

	src := &flintlockv1.SnapshotSource{
		Snapshot: &flintlockv1.SnapshotRef{
			Ref: &flintlockv1.SnapshotRef_Named{
				Named: &flintlockv1.NamedRef{Name: "nightly", Namespace: "ns1"},
			},
		},
		Name:       "clone1",
		Namespace:  ptr.String("ns2"),
		Uid:        ptr.String("clone-uid"),
		Labels:     map[string]string{"k": "v"},
		Metadata:   map[string]string{"m": "1"},
		MemoryMode: flintlockv1.MemoryMode_MEMORY_MODE_COPY,
		Force:      true,
		NetworkOverrides: []*flintlockv1.HostNetworkOverride{
			{GuestDeviceName: "eth1", HostDeviceName: "tap1"},
		},
	}

	modelSrc := convertSnapshotSourceToModel(src)
	g.Expect(modelSrc.Snapshot).To(g.Equal(models.SnapshotRef{Name: "nightly", Namespace: "ns1"}))
	g.Expect(modelSrc.MemoryMode).To(g.Equal(models.MemoryModeCopy))
	g.Expect(modelSrc.Force).To(g.BeTrue())
	g.Expect(modelSrc.NetworkOverrides).To(g.Equal([]models.HostNetworkOverride{
		{GuestDeviceName: "eth1", HostDeviceName: "tap1"},
	}))
}
