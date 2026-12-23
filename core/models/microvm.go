package models

// This state represents the state of the entire Flintlock MVM.
// The state for the Firecracker MVM itself is represented in ports.MicroVMState.
type MicroVMState string

const (
	PendingState  = "pending"
	CreatedState  = "created"
	FailedState   = "failed"
	DeletingState = "deleting"
	// PausedState is a created microvm whose vCPUs a client paused.
	PausedState = "paused"
)

// PowerState is the power state that a client wants for a microvm.
type PowerState string

const (
	// PowerStateRunning is a microvm whose vCPUs run. An empty power state means running.
	PowerStateRunning PowerState = "running"
	// PowerStatePaused is a microvm whose vCPUs are paused.
	PowerStatePaused PowerState = "paused"
)

// MicroVM represents a microvm machine that is created via a provider.
type MicroVM struct {
	// ID is the identifier for the microvm.
	ID VMID `json:"id"`
	// Version is the version for the microvm definition.
	Version int `json:"version"`
	// Spec is the specification of the microvm.
	Spec MicroVMSpec `json:"spec"`
	// Status is the runtime status of the microvm.
	Status MicroVMStatus `json:"status"`
}

// MicroVMSpec represents the specification of a microvm machine.
type MicroVMSpec struct {
	// Provider specifies the name of the microvm provider to use.
	Provider string `json:"provider"`
	// Kernel specifies the kernel and its argments to use.
	Kernel Kernel `json:"kernel" validate:"omitempty"`
	// Initrd is an optional initial ramdisk to use.
	Initrd *Initrd `json:"initrd,omitempty"`
	// VCPU specifies how many vcpu the machine will be allocated.
	VCPU int64 `json:"vcpu" validate:"required,gte=1,lte=64"`
	// MemoryInMb is the amount of memory in megabytes that the machine will be allocated.
	// The minimum is 128 MB and the maximum is 32768 MB.
	MemoryInMb int64 `json:"memory_inmb" validate:"required,gte=128,lte=32768"`
	// NetworkInterfaces specifies the network interfaces attached to the machine.
	NetworkInterfaces []NetworkInterface `json:"network_interfaces" validate:"required,dive,required"`
	// RootVolume specified the root volume to be attached to the machine.
	RootVolume Volume `json:"root_volume" validate:"required,novirtiofs,noReadOnlyOverlay,overlayMinSize,rootMountPoint"`
	// AdditionalVolumes specifies the volumes to be attached to the machine. Only the root
	// volume can be in overlay mode.
	AdditionalVolumes Volumes `json:"additional_volumes" validate:"onlyOneVirtioFS,multipleVolSources,noReadOnlyVirtioFS,noOverlayVolumes,uniqueMountPoints,noRootMountPoint,dive"` //nolint: lll // struct tag can't be split
	// Metadata allows you to specify data to be added to the metadata service. The key is the name
	// of the metadata item and the value is the base64 encoded contents of the metadata.
	Metadata map[string]string `json:"metadata"`
	// AllowGuestAgent, when true, attaches a vsock device so the in-guest guest-agent
	// can communicate with the host.
	AllowGuestAgent bool `json:"allow_guest_agent"`
	// CPUConfig allows you to customise the CPU features presented to the guest. Support and
	// semantics vary by provider.
	CPUConfig *CPUConfig `json:"cpu_config,omitempty" validate:"omitempty"`
	// Balloon, when set, attaches a memory balloon device to the machine.
	Balloon *Balloon `json:"balloon,omitempty"`
	// SnapshotSource is the snapshot the microvm is restored from. It is only used when
	// the microvm is first created.
	SnapshotSource *SnapshotSource `json:"snapshot_source,omitempty"`
	// CreatedAt indicates the time the microvm was created at.
	CreatedAt int64 `json:"created_at" validate:"omitempty,datetimeInPast"`
	// UpdatedAt indicates the time the microvm was last updated.
	UpdatedAt int64 `json:"updated_at" validate:"omitempty,datetimeInPast"`
	// DeletedAt indicates the time the microvm was marked as deleted.
	DeletedAt int64 `json:"deleted_at" validate:"omitempty,datetimeInPast"`
	// PowerState is the power state the client wants. PauseMicroVM and ResumeMicroVM set
	// it, and the reconciler keeps the VMM in it. An empty value means running.
	PowerState PowerState `json:"power_state,omitempty"`
}

// CPUConfig represents CPU feature configuration for a microvm.
type CPUConfig struct {
	// FeaturesToEnable is a list of optional CPU features to enable. Supported by all providers,
	// but the accepted values are provider specific (e.g. named features such as "amx" for
	// Cloud Hypervisor, or numeric KVM capability IDs for Firecracker). The "!" prefix is
	// reserved for KVMCapabilitiesToDisable and is not allowed here.
	FeaturesToEnable []string `json:"features_to_enable,omitempty" validate:"omitempty,dive,min=1,excludesall=!"`
	// KVMCapabilitiesToDisable is a list of KVM capability IDs to disable. Only supported by
	// providers that declare the KVMCapabilitiesDisableCapability (currently Firecracker only).
	KVMCapabilitiesToDisable []string `json:"kvm_capabilities_to_disable,omitempty" validate:"omitempty,dive,kvmCapability"` //nolint: lll // struct tag can't be split
}

// Balloon represents the configuration of a microvm's memory balloon device. The balloon
// starts empty and deflates when the guest runs out of memory.
type Balloon struct {
	// FreePageReporting, when true, makes the guest report the memory it frees, and the VMM
	// returns that memory to the host.
	FreePageReporting bool `json:"free_page_reporting"`
}

// MicroVMStatus contains the runtime status of the microvm.
type MicroVMStatus struct {
	// State stores information about the last known state of the vm and the spec.
	State MicroVMState `json:"state"`
	// Volumes holds the status of the volumes.
	Volumes VolumeStatuses `json:"volumes"`
	// KernelMount holds the status of the kernel mount point.
	KernelMount *Mount `json:"kernel_mount"`
	// InitrdMount holds the status of the initrd mount point.
	InitrdMount *Mount `json:"initrd_mount"`
	// NetworkInterfaces holds the status of the network interfaces.
	NetworkInterfaces NetworkInterfaceStatuses `json:"network_interfaces"`
	// Retry is a counter about how many times we retried to reconcile.
	Retry int `json:"retry"`
	// NotBefore tells the system to do not reconcile until given timestamp.
	NotBefore int64 `json:"not_before" validate:"omitempty"`
	// VSockPath is the host unix-domain socket path for the guest-agent vsock device.
	// Empty unless the spec has AllowGuestAgent set.
	VSockPath string `json:"vsock_path"`
	// Conditions are observed facts about the microvm.
	Conditions Conditions `json:"conditions"`
}

type Initrd struct {
	// Image is the container image to use for the initrd.
	Image ContainerImage `json:"image" validate:"imageURI"`
	// Filename is the name of the initrd filename in the container.
	Filename string `validate:"required,imageFilePath"`
}

// ContainerImage represents the address of a OCI image.
type ContainerImage string

// ListMicroVMQuery is a key-value map to query microvms.
type ListMicroVMQuery map[string]string

// WantsPaused reports whether the client wants the microvm paused.
func (s *MicroVMSpec) WantsPaused() bool {
	return s.PowerState == PowerStatePaused
}
