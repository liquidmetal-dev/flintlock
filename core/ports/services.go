package ports

import (
	"context"
	"time"

	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
	mvmv1 "github.com/liquidmetal-dev/flintlock/api/services/microvm/v1alpha1"
	mvmexecv1 "github.com/liquidmetal-dev/flintlock/api/services/microvmexec/v1alpha1"
	mvmsshproxyv1 "github.com/liquidmetal-dev/flintlock/api/services/microvmsshproxy/v1alpha1"
	snapv1 "github.com/liquidmetal-dev/flintlock/api/services/snapshot/v1alpha1"
	"github.com/liquidmetal-dev/flintlock/core/models"
)

// MicroVMService is the port definition for a microvm service.
type MicroVMService interface {
	// Capabilities returns a list of the capabilities the provider supports.
	Capabilities() models.Capabilities
	// Drives returns the drives the provider presents to a microvm, in the
	// order the guest sees them. The path of a drive is empty until its
	// volume has been mounted.
	Drives(vm *models.MicroVM) (models.Drives, error)

	// Create will create a new microvm.
	Create(ctx context.Context, vm *models.MicroVM) error
	// Delete will delete a VM and its runtime state.
	Delete(ctx context.Context, id string) error
	// Start will start a created microvm.
	Start(ctx context.Context, vm *models.MicroVM) error
	// Pause will pause a running microvm.
	Pause(ctx context.Context, vm *models.MicroVM) error
	// Resume will resume a paused microvm.
	Resume(ctx context.Context, vm *models.MicroVM) error
	// Snapshot writes the state and the memory of a microvm under dest. The
	// layout under dest depends on the provider: Firecracker writes the files
	// vmstate and memory, Cloud Hypervisor writes the directory vmstate. The
	// caller has paused the microvm.
	Snapshot(ctx context.Context, vm *models.MicroVM, dest string) error
	// Restore starts the VMM of a microvm from the snapshot in src and leaves
	// it running. The caller has created the network interfaces and the
	// volumes of the microvm.
	Restore(ctx context.Context, vm *models.MicroVM, src string, in RestoreInput) error
	// State returns the state of a microvm.
	State(ctx context.Context, id string) (MicroVMState, error)
	// Metrics returns with the metrics of a microvm.
	Metrics(ctx context.Context, id models.VMID) (MachineMetrics, error)
}

// RestoreInput holds the options of a restore from a snapshot.
type RestoreInput struct {
	// MemoryMode selects how the guest memory is restored.
	MemoryMode models.MemoryMode
}

// This state represents the state of the Firecracker MVM process itself
// The state for the entire Flintlock MVM is represented in models.MicroVMState.
type MicroVMState string

// MachineMetrics is a metrics interface for providers.
type MachineMetrics interface {
	ToPrometheus() []byte
}

const (
	MicroVMStateUnknown    MicroVMState = "unknown"
	MicroVMStatePending    MicroVMState = "pending"
	MicroVMStateConfigured MicroVMState = "configured"
	MicroVMStateRunning    MicroVMState = "running"
	MicroVMStatePaused     MicroVMState = "paused"
)

// MicroVMV1GRPCService is a port for the flintlock.v1 MicroVMService gRPC service.
type MicroVMV1GRPCService interface {
	flintlockv1.MicroVMServiceServer
}

// MicroVMExecV1GRPCService is a port for the flintlock.v1 MicroVMExecService gRPC service.
type MicroVMExecV1GRPCService interface {
	flintlockv1.MicroVMExecServiceServer
}

// MicroVMSSHProxyV1GRPCService is a port for the flintlock.v1 MicroVMSSHProxyService gRPC service.
type MicroVMSSHProxyV1GRPCService interface {
	flintlockv1.MicroVMSSHProxyServiceServer
}

// SnapshotV1GRPCService is a port for the flintlock.v1 SnapshotService gRPC service.
type SnapshotV1GRPCService interface {
	flintlockv1.SnapshotServiceServer
}

// MicroVMGRPCService is a port for the deprecated v1alpha1 microvm grpc service (#1468).
type MicroVMGRPCService interface {
	mvmv1.MicroVMServer
}

// MicroVMExecGRPCService is a port for the deprecated v1alpha1 microvm exec grpc service (#1468).
type MicroVMExecGRPCService interface {
	mvmexecv1.MicroVMExecServer
}

// MicroVMSSHProxyGRPCService is a port for the deprecated v1alpha1 microvm ssh-proxy grpc service (#1468).
type MicroVMSSHProxyGRPCService interface {
	mvmsshproxyv1.MicroVMSSHProxyServer
}

// SnapshotGRPCService is a port for the deprecated v1alpha1 snapshot grpc service (#1468).
type SnapshotGRPCService interface {
	snapv1.SnapshotServiceServer
}

// IDService is a port for a service for working with identifiers.
type IDService interface {
	// GenerateRandom will create a random identifier.
	GenerateRandom() (string, error)
}

// EventService is a port for a service that acts as a event bus.
type EventService interface {
	// Publish will publish an event to a specific topic.
	Publish(ctx context.Context, topic string, eventToPublish interface{}) error
	// SubscribeTopic will subscribe to events on a named topic..
	SubscribeTopic(ctx context.Context, topic string) (ch <-chan *EventEnvelope, errs <-chan error)
	// SubscribeTopics will subscribe to events on a set of named topics.
	SubscribeTopics(ctx context.Context, topics []string) (ch <-chan *EventEnvelope, errs <-chan error)
	// Subscribe will subscribe to events on all topics
	Subscribe(ctx context.Context) (ch <-chan *EventEnvelope, errs <-chan error)
}

type EventEnvelope struct {
	Timestamp time.Time
	Namespace string
	Topic     string
	Event     interface{}
}

// ImageService is a port for a service that interacts with OCI images.
type ImageService interface {
	// Pull will get (i.e. pull) the image for a specific owner.
	Pull(ctx context.Context, input *ImageSpec) error
	// PullAndMount will get (i.e. pull) the image for a specific owner and then
	// make it available via a mount point.
	PullAndMount(ctx context.Context, input *ImageMountSpec) ([]models.Mount, error)
	// Exists checks if the image already exists on the machine.
	Exists(ctx context.Context, input *ImageSpec) (bool, error)
	// IsMounted checks if the image is pulled and mounted.
	IsMounted(ctx context.Context, input *ImageMountSpec) (bool, error)
	// Digest returns the digest, as sha256:<hex>, of the image that the name
	// resolves to on the host. It does not pull: an image that is not on the
	// host is an error.
	Digest(ctx context.Context, input *ImageSpec) (string, error)
}

type ImageSpec struct {
	// ImageName is the name of the image to get.
	ImageName string
	// Owner is the name of the owner of the image.
	Owner string
}

// ImageMountSpec is the declaration of an image that needs to be pulled and mounted.
type ImageMountSpec struct {
	// ImageName is the name of the image to get.
	ImageName string
	// Owner is the name of the owner of the image.
	Owner string
	// Use is an indicator of what the image will be used for.
	Use models.ImageUse
	// OwnerUsageID is an identifier from the owner.
	OwnerUsageID string
}

// NetworkService is a port for a service that interacts with the network
// stack on the host machine.
type NetworkService interface {
	// IfaceCreate will create the network interface.
	IfaceCreate(ctx context.Context, input IfaceCreateInput) (*IfaceDetails, error)
	// IfaceDelete is used to delete a network interface
	IfaceDelete(ctx context.Context, input DeleteIfaceInput) error
	// IfaceExists will check if an interface with the given name exists
	IfaceExists(ctx context.Context, name string) (bool, error)
	// IfaceDetails will get the details of the supplied network interface.
	IfaceDetails(ctx context.Context, name string) (*IfaceDetails, error)
}

type IfaceCreateInput struct {
	// DeviceName is the name of the network interface to create on the host.
	DeviceName string
	// Type is the type of network interface to create.
	Type models.IfaceType
	// MAC allows the specifying of a specific MAC address to use for the interface. If
	// not supplied a autogenerated MAC address will be used.
	MAC string
	// Attach indicates if this device should be attached to the parent bridge. Only applicable to TAP devices.
	Attach bool
	// BridgeName is the name of the bridge to attach to. Only if this is a tap device and attach is true.
	BridgeName string
}

type IfaceDetails struct {
	// DeviceName is the name of the network interface created on the host.
	DeviceName string
	// Type is the type of network interface created.
	Type models.IfaceType
	// MAC is the MAC address of the created interface.
	MAC string
	// Index is the network interface index on the host.
	Index int
}

type DeleteIfaceInput struct {
	// DeviceName is the name of the network interface to delete from the host.
	DeviceName string
}

// DiskService is a port for a service that creates disk images.
type DiskService interface {
	// Create will create a new disk.
	Create(ctx context.Context, input DiskCreateInput) error
}

// DiskType represents the type of disk.
type DiskType int

const (
	// DiskTypeFat32 is a FAT32 compatible filesystem.
	DiskTypeFat32 DiskType = iota
	// DiskTypeISO9660 is an iso filesystem.
	DiskTypeISO9660
)

// DiskCreateInput are the input options for creating a disk.
type DiskCreateInput struct {
	// Path is the filesystem path of where to create the disk.
	Path string
	// Size is how big the disk should be. It uses human readable formats
	// such as 8Mb, 10Kb.
	Size string
	// VolumeName is the name to give to the volume.
	VolumeName string
	// Type is the type of disk to create.
	Type DiskType
	// Files are the files to create in the new disk.
	Files []DiskFile
	// Overwrite specifies if the image file already exists whether
	// we should overwrite it or return an error.
	Overwrite bool
}

// DiskFile represents a file to create in a disk.
type DiskFile struct {
	// Path is the path in the disk image for the file.
	Path string
	// ContentBase64 is the content of the file encoded as base64.
	ContentBase64 string
}

// Create VirtioFSInput are the input options for creating a disk.
type VirtioFSCreateInput struct {
	Path string
}

type VirtioFSDeleteInput struct {
	Path string
}

// VirtiofsService is the port definition for a VirtioFS service.
type VirtioFSService interface {
	// Create will create a new virtiofs share.
	Create(ctx context.Context, vmid *models.VMID, input VirtioFSCreateInput) (*models.Mount, error)
	Delete(ctx context.Context, vmid *models.VMID) error
	HasVirtioFSDProcess(ctx context.Context, vmid *models.VMID) (bool, error)
}

// VolumeService provisions the drives of a volume in VolumeModeOverlay: a
// link to the shared read-only base and a writable disk for the microvm.
type VolumeService interface {
	// Create provisions the drives of an overlay volume for a microvm. It is
	// idempotent: a writable disk that exists is kept, and a base link that
	// resolves to the base of the image is kept.
	Create(ctx context.Context, input VolumeCreateInput) (*VolumeMounts, error)
	// Release removes the writable disk and the base link of a microvm. It is
	// idempotent: files that are already gone are a success. It also removes
	// bases that no microvm or snapshot links to and whose last use is older
	// than the retention period.
	Release(ctx context.Context, ref VolumeRef) error
	// Capture copies the writable disk of a microvm to root.rw in destDir
	// and links root.base in destDir to the base of the microvm. The VMM
	// must be paused, so that the copy is of one point in time. It is
	// idempotent: a root.rw that exists in destDir is kept.
	Capture(ctx context.Context, ref VolumeRef, destDir string) (*models.CapturedVolume, error)
	// Restore gives a microvm a writable disk copied from a captured one
	// and links it to the base the capture names. It is idempotent like
	// Create. A base that is not on the host is an error.
	Restore(ctx context.Context, input VolumeRestoreInput) (*VolumeMounts, error)
}

// VolumeRestoreInput is the input of VolumeService.Restore.
type VolumeRestoreInput struct {
	VolumeRef
	// SnapshotDir is the directory that Capture wrote the volume to.
	SnapshotDir string
	// Owner is the owner of the restored microvm's volume.
	Owner string
}

// VolumeRef names one volume of one microvm.
type VolumeRef struct {
	// VMID is the identifier of the microvm.
	VMID models.VMID
	// VolumeID is the identifier of the volume in the spec.
	VolumeID string
}

// VolumeCreateInput is the input of VolumeService.Create.
type VolumeCreateInput struct {
	VolumeRef
	// ImageRef is the OCI image the base is built from.
	ImageRef string
	// SizeMB is the size of the writable disk in megabytes. Zero selects the
	// daemon default.
	SizeMB int32
	// Owner is the owner of the image content, used for the containerd lease.
	Owner string
}

// VolumeMounts is the output of VolumeService.Create.
type VolumeMounts struct {
	// BaseMount is the mount of the read-only base. Its type is MountTypeFile.
	BaseMount models.Mount
	// RWMount is the mount of the writable disk. Its type is MountTypeFile.
	RWMount models.Mount
	// BaseDigest is the sha256 of the base file in hex.
	BaseDigest string
}

// HostInfoService is the port definition for the service that collects the
// facts of the host that decide if it can restore a snapshot.
type HostInfoService interface {
	// Facts returns the host facts for the named microvm provider.
	Facts(ctx context.Context, provider string) (*models.HostFacts, error)
}

// GuestAgentService is the port definition for the guest-agent of a microvm.
type GuestAgentService interface {
	// Ping sends one ping to the guest-agent behind the vsock socket at
	// vsockPath. It returns nil only when the guest-agent answers with exit code 0.
	Ping(ctx context.Context, vsockPath string) error
}
