package v1

import (
	"fmt"
	"maps"

	"google.golang.org/protobuf/types/known/timestamppb"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	"github.com/liquidmetal-dev/flintlock/client/cloudinit/instance"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
	"github.com/liquidmetal-dev/flintlock/pkg/ptr"
)

func convertModelToMicroVM(mvm *models.MicroVM) *flintlockv1.MicroVM {
	return &flintlockv1.MicroVM{
		Version: int32(mvm.Version),
		Spec:    convertModelToMicroVMSpec(mvm),
		Status:  convertModelToMicroVMStatus(mvm),
	}
}

func convertMicroVMToModel(spec *flintlockv1.MicroVMSpec) (*models.MicroVM, error) {
	uid := ""
	if spec.Uid != nil {
		uid = *spec.Uid
	}

	if spec.Kernel == nil {
		// Add the kernel to the spec if it's missing so we can progress to model validation.
		spec.Kernel = &flintlockv1.Kernel{}
	}

	vmid, err := models.NewVMID(spec.Id, spec.Namespace, uid)
	if err != nil {
		return nil, fmt.Errorf("creating vmid from spec: %w", err)
	}

	convertedModel := &models.MicroVM{
		ID: *vmid,
		Spec: models.MicroVMSpec{
			Kernel: models.Kernel{
				Image:            models.ContainerImage(spec.Kernel.Image),
				CmdLine:          spec.Kernel.Cmdline,
				AddNetworkConfig: spec.Kernel.AddNetworkConfig,
			},
			VCPU:            int64(spec.Vcpu),
			MemoryInMb:      int64(spec.MemoryInMb),
			Metadata:        instance.New(),
			AllowGuestAgent: spec.AllowGuestAgent,
		},
	}

	if convertedModel.Spec.VCPU == 0 {
		convertedModel.Spec.VCPU = defaults.VCPU
	}

	if convertedModel.Spec.MemoryInMb == 0 {
		convertedModel.Spec.MemoryInMb = defaults.MemoryInMb
	}

	if spec.Kernel.Filename != nil {
		convertedModel.Spec.Kernel.Filename = *spec.Kernel.Filename
	}

	if spec.Initrd != nil {
		convertedModel.Spec.Initrd = &models.Initrd{
			Image: models.ContainerImage(spec.Initrd.Image),
		}
		if spec.Initrd.Filename != nil {
			convertedModel.Spec.Initrd.Filename = *spec.Initrd.Filename
		}
	}

	if spec.RootVolume != nil {
		convertedModel.Spec.RootVolume = *convertVolumeToModel(spec.RootVolume)
	}

	for _, volume := range spec.AdditionalVolumes {
		convertedModel.Spec.AdditionalVolumes = append(convertedModel.Spec.AdditionalVolumes, *convertVolumeToModel(volume))
	}

	for _, netInt := range spec.Interfaces {
		convertedNetInt := convertNetworkInterfaceToModel(netInt)
		convertedModel.Spec.NetworkInterfaces = append(convertedModel.Spec.NetworkInterfaces, *convertedNetInt)
	}

	convertedModel.Spec.Metadata = map[string]string{}
	maps.Copy(convertedModel.Spec.Metadata, spec.Metadata)

	if spec.Provider != nil {
		convertedModel.Spec.Provider = *spec.Provider
	}

	if spec.CpuConfig != nil {
		convertedModel.Spec.CPUConfig = &models.CPUConfig{
			FeaturesToEnable:         spec.CpuConfig.FeaturesToEnable,
			KVMCapabilitiesToDisable: spec.CpuConfig.KvmCapabilitiesToDisable,
		}
	}

	if spec.Balloon != nil {
		convertedModel.Spec.Balloon = &models.Balloon{
			FreePageReporting: spec.Balloon.FreePageReporting,
		}
	}

	return convertedModel, nil
}

func convertNetworkInterfaceToModel(netInt *flintlockv1.NetworkInterface) *models.NetworkInterface {
	converted := &models.NetworkInterface{
		GuestDeviceName:       netInt.DeviceId,
		AllowMetadataRequests: false,
	}

	if netInt.GuestMac != nil {
		converted.GuestMAC = *netInt.GuestMac
	}

	if netInt.Address != nil {
		converted.StaticAddress = &models.StaticAddress{
			Address:     models.IPAddressCIDR(netInt.Address.Address),
			Nameservers: []string{},
		}
		if netInt.Address.Gateway != nil {
			converted.StaticAddress.Gateway = (*models.IPAddressCIDR)(netInt.Address.Gateway)
		}

		converted.StaticAddress.Nameservers = append(converted.StaticAddress.Nameservers, netInt.Address.Nameservers...)
	}

	if netInt.Overrides != nil && netInt.Overrides.BridgeName != nil {
		converted.BridgeName = *netInt.Overrides.BridgeName
	}

	switch netInt.Type {
	case flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_MACVTAP:
		converted.Type = models.IfaceTypeMacvtap
	case flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_TAP:
		converted.Type = models.IfaceTypeTap
	case flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_UNSPECIFIED:
		// Left empty so model validation rejects an unspecified interface type.
	}

	return converted
}

func convertVolumeToModel(volume *flintlockv1.Volume) *models.Volume {
	convertedVol := &models.Volume{
		ID:         volume.Id,
		IsReadOnly: volume.IsReadOnly,
		Mode:       convertVolumeModeToModel(volume.Mode),
	}

	if volume.PartitionId != nil {
		convertedVol.PartitionID = *volume.PartitionId
	}

	if volume.SizeInMb != nil {
		convertedVol.Size = *volume.SizeInMb
	}

	if volume.Source != nil {
		if volume.Source.ContainerSource != nil {
			convertedVol.Source.Container = &models.ContainerVolumeSource{
				Image: models.ContainerImage(*volume.Source.ContainerSource),
			}
		}

		if volume.Source.VirtiofsSource != nil {
			convertedVol.Source.VirtioFS = &models.VirtioFSVolumeSource{
				Path: *volume.Source.VirtiofsSource,
			}
		}
	}

	if volume.MountPoint != nil {
		convertedVol.MountPoint = *volume.MountPoint
	}

	return convertedVol
}

func convertVolumeModeToModel(mode flintlockv1.VolumeMode) models.VolumeMode {
	if mode == flintlockv1.VolumeMode_VOLUME_MODE_OVERLAY {
		return models.VolumeModeOverlay
	}

	return models.VolumeModeFull
}

func convertModelToVolumeMode(mode models.VolumeMode) flintlockv1.VolumeMode {
	if mode == models.VolumeModeOverlay {
		return flintlockv1.VolumeMode_VOLUME_MODE_OVERLAY
	}

	return flintlockv1.VolumeMode_VOLUME_MODE_FULL
}

func convertModelToMicroVMSpec(mvm *models.MicroVM) *flintlockv1.MicroVMSpec {
	converted := &flintlockv1.MicroVMSpec{
		Id:              mvm.ID.Name(),
		Namespace:       mvm.ID.Namespace(),
		Uid:             ptr.String(mvm.ID.UID()),
		Vcpu:            int32(mvm.Spec.VCPU),
		MemoryInMb:      int32(mvm.Spec.MemoryInMb),
		AllowGuestAgent: mvm.Spec.AllowGuestAgent,
		Kernel: &flintlockv1.Kernel{
			Image:            string(mvm.Spec.Kernel.Image),
			Cmdline:          mvm.Spec.Kernel.CmdLine,
			Filename:         &mvm.Spec.Kernel.Filename,
			AddNetworkConfig: mvm.Spec.Kernel.AddNetworkConfig,
		},
	}

	if mvm.Spec.Initrd != nil {
		converted.Initrd = &flintlockv1.Initrd{
			Image:    string(mvm.Spec.Initrd.Image),
			Filename: &mvm.Spec.Initrd.Filename,
		}
	}

	for i := range mvm.Spec.NetworkInterfaces {
		converted.Interfaces = append(converted.Interfaces, convertModelToNetworkInterface(&mvm.Spec.NetworkInterfaces[i]))
	}

	if (models.Volume{}) != mvm.Spec.RootVolume {
		converted.RootVolume = convertModelToVolume(&mvm.Spec.RootVolume)
	}

	for i := range mvm.Spec.AdditionalVolumes {
		convertedVol := convertModelToVolume(&mvm.Spec.AdditionalVolumes[i])
		converted.AdditionalVolumes = append(converted.AdditionalVolumes, convertedVol)
	}

	converted.Metadata = map[string]string{}
	maps.Copy(converted.Metadata, mvm.Spec.Metadata)

	if mvm.Spec.CPUConfig != nil {
		converted.CpuConfig = &flintlockv1.CPUConfig{
			FeaturesToEnable:         mvm.Spec.CPUConfig.FeaturesToEnable,
			KvmCapabilitiesToDisable: mvm.Spec.CPUConfig.KVMCapabilitiesToDisable,
		}
	}

	if mvm.Spec.Balloon != nil {
		converted.Balloon = &flintlockv1.Balloon{
			FreePageReporting: mvm.Spec.Balloon.FreePageReporting,
		}
	}

	return converted
}

func convertModelToVolume(modelVolume *models.Volume) *flintlockv1.Volume {
	convertedVol := &flintlockv1.Volume{
		Id:          modelVolume.ID,
		IsReadOnly:  modelVolume.IsReadOnly,
		PartitionId: &modelVolume.PartitionID,
		SizeInMb:    &modelVolume.Size,
		Mode:        convertModelToVolumeMode(modelVolume.Mode),
	}

	if modelVolume.MountPoint != "" {
		convertedVol.MountPoint = &modelVolume.MountPoint
	}

	volumeSource := &flintlockv1.VolumeSource{}
	if modelVolume.Source.Container != nil {
		volumeSource.ContainerSource = (*string)(&modelVolume.Source.Container.Image)
	}

	if modelVolume.Source.VirtioFS != nil {
		volumeSource.VirtiofsSource = &modelVolume.Source.VirtioFS.Path
	}

	convertedVol.Source = volumeSource

	return convertedVol
}

func convertModelToNetworkInterface(modelNetInt *models.NetworkInterface) *flintlockv1.NetworkInterface {
	converted := &flintlockv1.NetworkInterface{
		GuestMac: &modelNetInt.GuestMAC,
		DeviceId: modelNetInt.GuestDeviceName,
	}

	switch modelNetInt.Type {
	case models.IfaceTypeMacvtap:
		converted.Type = flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_MACVTAP
	case models.IfaceTypeTap:
		converted.Type = flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_TAP
	case models.IfaceTypeUnsupported:
		converted.Type = flintlockv1.NetworkInterfaceType_NETWORK_INTERFACE_TYPE_UNSPECIFIED
	}

	if modelNetInt.StaticAddress != nil {
		converted.Address = &flintlockv1.StaticAddress{
			Address:     string(modelNetInt.StaticAddress.Address),
			Nameservers: []string{},
		}

		if modelNetInt.StaticAddress.Gateway != nil {
			converted.Address.Gateway = (*string)(modelNetInt.StaticAddress.Gateway)
		}

		converted.Address.Nameservers = append(converted.Address.Nameservers, modelNetInt.StaticAddress.Nameservers...)
	}

	return converted
}

func convertModelToMicroVMStatus(mvm *models.MicroVM) *flintlockv1.MicroVMStatus {
	converted := &flintlockv1.MicroVMStatus{
		Retry:     int32(mvm.Status.Retry),
		VsockPath: mvm.Status.VSockPath,
	}

	switch mvm.Status.State {
	case models.PendingState:
		converted.State = flintlockv1.MicroVMState_MICRO_VM_STATE_PENDING
	case models.CreatedState:
		converted.State = flintlockv1.MicroVMState_MICRO_VM_STATE_CREATED
	case models.FailedState:
		converted.State = flintlockv1.MicroVMState_MICRO_VM_STATE_FAILED
	case models.DeletingState:
		converted.State = flintlockv1.MicroVMState_MICRO_VM_STATE_DELETING
	case models.PausedState:
		converted.State = flintlockv1.MicroVMState_MICRO_VM_STATE_PAUSED
	}

	converted.Volumes = make(map[string]*flintlockv1.VolumeStatus, len(mvm.Status.Volumes))
	for volName, volStatus := range mvm.Status.Volumes {
		converted.Volumes[volName] = convertModelToVolumeStatus(volStatus)
	}

	if mvm.Status.KernelMount != nil {
		converted.KernelMount = convertModelToVolumeMount(mvm.Status.KernelMount)
	}

	if mvm.Status.InitrdMount != nil {
		converted.InitrdMount = convertModelToVolumeMount(mvm.Status.InitrdMount)
	}

	converted.NetworkInterfaces = make(map[string]*flintlockv1.NetworkInterfaceStatus, len(mvm.Status.NetworkInterfaces))
	for netIfaceName, netIfaceStatus := range mvm.Status.NetworkInterfaces {
		converted.NetworkInterfaces[netIfaceName] = convertModelToNetworkInterfaceStatus(netIfaceStatus)
	}

	for _, cond := range mvm.Status.Conditions {
		converted.Conditions = append(converted.Conditions, convertModelToCondition(cond))
	}

	return converted
}

func convertModelToCondition(cond models.Condition) *flintlockv1.MicroVMCondition {
	converted := &flintlockv1.MicroVMCondition{
		Type:           string(cond.Type),
		Reason:         cond.Reason,
		Message:        cond.Message,
		LastTransition: timestamppb.New(cond.LastTransition),
	}

	switch cond.Status {
	case models.ConditionTrue:
		converted.Status = flintlockv1.ConditionStatus_CONDITION_STATUS_TRUE
	case models.ConditionFalse:
		converted.Status = flintlockv1.ConditionStatus_CONDITION_STATUS_FALSE
	case models.ConditionUnknown:
		converted.Status = flintlockv1.ConditionStatus_CONDITION_STATUS_UNKNOWN
	}

	return converted
}

func convertModelToVolumeStatus(volStatus *models.VolumeStatus) *flintlockv1.VolumeStatus {
	converted := &flintlockv1.VolumeStatus{
		Mount:      convertModelToVolumeMount(&volStatus.Mount),
		BaseDigest: volStatus.BaseDigest,
	}

	if volStatus.BaseMount != nil {
		converted.BaseMount = convertModelToVolumeMount(volStatus.BaseMount)
	}

	return converted
}

func convertModelToVolumeMount(volMount *models.Mount) *flintlockv1.Mount {
	converted := &flintlockv1.Mount{
		Source: volMount.Source,
	}

	switch volMount.Type {
	case models.MountTypeDev:
		converted.Type = flintlockv1.MountType_MOUNT_TYPE_DEV
	case models.MountTypeHostPath:
		converted.Type = flintlockv1.MountType_MOUNT_TYPE_HOSTPATH
	case models.MountTypeFile:
		converted.Type = flintlockv1.MountType_MOUNT_TYPE_FILE
	}

	return converted
}

func convertModelToNetworkInterfaceStatus(
	netStatus *models.NetworkInterfaceStatus,
) *flintlockv1.NetworkInterfaceStatus {
	return &flintlockv1.NetworkInterfaceStatus{
		HostDeviceName: netStatus.HostDeviceName,
		Index:          int32(netStatus.Index),
		MacAddress:     netStatus.MACAddress,
	}
}

func convertModelToSnapshot(snapshot *models.Snapshot) *flintlockv1.Snapshot {
	converted := &flintlockv1.Snapshot{
		Uid:       snapshot.UID,
		Name:      snapshot.Name,
		Namespace: snapshot.Namespace,
		Source: &flintlockv1.SourceMicroVM{
			Uid:       snapshot.Source.UID(),
			Name:      snapshot.Source.Name(),
			Namespace: snapshot.Source.Namespace(),
		},
		Labels: maps.Clone(snapshot.Labels),
		Status: convertModelToSnapshotStatus(&snapshot.Status),
	}

	if !snapshot.CreatedAt.IsZero() {
		converted.CreatedAt = timestamppb.New(snapshot.CreatedAt)
	}

	return converted
}

func convertModelToSnapshotStatus(status *models.SnapshotStatus) *flintlockv1.SnapshotStatus {
	return &flintlockv1.SnapshotStatus{
		Phase:     convertModelToSnapshotPhase(status.Phase),
		Error:     status.Error,
		LocalPath: status.LocalPath,
	}
}

func convertModelToSnapshotPhase(phase models.SnapshotPhase) flintlockv1.SnapshotPhase {
	switch phase {
	case models.SnapshotPhaseQuiescing:
		return flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_QUIESCING
	case models.SnapshotPhaseCapturing:
		return flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_CAPTURING
	case models.SnapshotPhasePackaging:
		return flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_PACKAGING
	case models.SnapshotPhasePushing:
		return flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_PUSHING
	case models.SnapshotPhaseReady:
		return flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_READY
	case models.SnapshotPhaseFailed:
		return flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_FAILED
	case models.SnapshotPhasePending:
		return flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_PENDING
	}

	return flintlockv1.SnapshotPhase_SNAPSHOT_PHASE_UNSPECIFIED
}

func convertSnapshotRefToModel(ref *flintlockv1.SnapshotRef) models.SnapshotRef {
	converted := models.SnapshotRef{
		UID: ref.GetUid(),
	}

	if named := ref.GetNamed(); named != nil {
		converted.Name = named.GetName()
		converted.Namespace = named.GetNamespace()
	}

	return converted
}

func convertSnapshotSourceToModel(source *flintlockv1.SnapshotSource) *models.SnapshotSource {
	converted := &models.SnapshotSource{
		Snapshot:   convertSnapshotRefToModel(source.GetSnapshot()),
		Name:       source.GetName(),
		Namespace:  source.GetNamespace(),
		UID:        source.GetUid(),
		Labels:     maps.Clone(source.GetLabels()),
		Metadata:   maps.Clone(source.GetMetadata()),
		MemoryMode: convertMemoryModeToModel(source.GetMemoryMode()),
		Force:      source.GetForce(),
	}

	for _, override := range source.GetNetworkOverrides() {
		converted.NetworkOverrides = append(converted.NetworkOverrides, models.HostNetworkOverride{
			GuestDeviceName: override.GetGuestDeviceName(),
			HostDeviceName:  override.GetHostDeviceName(),
		})
	}

	return converted
}

func convertMemoryModeToModel(mode flintlockv1.MemoryMode) models.MemoryMode {
	switch mode {
	case flintlockv1.MemoryMode_MEMORY_MODE_FILE:
		return models.MemoryModeFile
	case flintlockv1.MemoryMode_MEMORY_MODE_COPY:
		return models.MemoryModeCopy
	case flintlockv1.MemoryMode_MEMORY_MODE_UNSPECIFIED:
	}

	return models.MemoryModeDefault
}
