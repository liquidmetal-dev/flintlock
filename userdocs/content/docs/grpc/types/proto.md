---
title: flintlock.types
editURL: https://github.com/liquidmetal-dev/flintlock/edit/main/api/types/microvm.proto
---
<a name="top"></a>

## Table of Contents

- [types/microvm.proto](#types_microvm-proto)
    - [Balloon](#flintlock-types-Balloon)
    - [CPUConfig](#flintlock-types-CPUConfig)
    - [ContainerVolumeSource](#flintlock-types-ContainerVolumeSource)
    - [Initrd](#flintlock-types-Initrd)
    - [Kernel](#flintlock-types-Kernel)
    - [Kernel.CmdlineEntry](#flintlock-types-Kernel-CmdlineEntry)
    - [MicroVM](#flintlock-types-MicroVM)
    - [MicroVMCondition](#flintlock-types-MicroVMCondition)
    - [MicroVMSpec](#flintlock-types-MicroVMSpec)
    - [MicroVMSpec.LabelsEntry](#flintlock-types-MicroVMSpec-LabelsEntry)
    - [MicroVMSpec.MetadataEntry](#flintlock-types-MicroVMSpec-MetadataEntry)
    - [MicroVMStatus](#flintlock-types-MicroVMStatus)
    - [MicroVMStatus.NetworkInterfacesEntry](#flintlock-types-MicroVMStatus-NetworkInterfacesEntry)
    - [MicroVMStatus.VolumesEntry](#flintlock-types-MicroVMStatus-VolumesEntry)
    - [Mount](#flintlock-types-Mount)
    - [NetworkInterface](#flintlock-types-NetworkInterface)
    - [NetworkInterfaceStatus](#flintlock-types-NetworkInterfaceStatus)
    - [NetworkOverrides](#flintlock-types-NetworkOverrides)
    - [StaticAddress](#flintlock-types-StaticAddress)
    - [VirtioFSVolumeSource](#flintlock-types-VirtioFSVolumeSource)
    - [Volume](#flintlock-types-Volume)
    - [VolumeSource](#flintlock-types-VolumeSource)
    - [VolumeStatus](#flintlock-types-VolumeStatus)
  
    - [MicroVMCondition.Status](#flintlock-types-MicroVMCondition-Status)
    - [MicroVMStatus.MicroVMState](#flintlock-types-MicroVMStatus-MicroVMState)
    - [Mount.MountType](#flintlock-types-Mount-MountType)
    - [NetworkInterface.IfaceType](#flintlock-types-NetworkInterface-IfaceType)
    - [VolumeMode](#flintlock-types-VolumeMode)
  
- [types/snapshot.proto](#types_snapshot-proto)
    - [HostNetworkOverride](#flintlock-types-HostNetworkOverride)
    - [NamedRef](#flintlock-types-NamedRef)
    - [Snapshot](#flintlock-types-Snapshot)
    - [Snapshot.LabelsEntry](#flintlock-types-Snapshot-LabelsEntry)
    - [SnapshotRef](#flintlock-types-SnapshotRef)
    - [SnapshotSource](#flintlock-types-SnapshotSource)
    - [SnapshotSource.LabelsEntry](#flintlock-types-SnapshotSource-LabelsEntry)
    - [SnapshotSource.MetadataEntry](#flintlock-types-SnapshotSource-MetadataEntry)
    - [SnapshotStatus](#flintlock-types-SnapshotStatus)
    - [SourceMicroVM](#flintlock-types-SourceMicroVM)
  
    - [MemoryMode](#flintlock-types-MemoryMode)
    - [SnapshotStatus.Phase](#flintlock-types-SnapshotStatus-Phase)
  
- [Scalar Value Types](#scalar-value-types)



<a name="types_microvm-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## types/microvm.proto
Deprecated: Use flintlock.v1 (api/flintlock/v1/microvm.proto) instead.
This unversioned types package is frozen and will be removed in v1.0.0 (#1468).


<a name="flintlock-types-Balloon"></a>

### Balloon
Balloon represents the configuration of a microvm's memory balloon device.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| free_page_reporting | [bool](#bool) |  | FreePageReporting, when true, makes the guest report the memory it frees, and the VMM returns that memory to the host. The guest kernel needs CONFIG_PAGE_REPORTING. |






<a name="flintlock-types-CPUConfig"></a>

### CPUConfig
CPUConfig represents CPU feature configuration for a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| features_to_enable | [string](#string) | repeated | FeaturesToEnable is a list of optional CPU features to enable. Supported by all providers, but the accepted values are provider specific (e.g. named features such as "amx" for Cloud Hypervisor, or numeric KVM capability IDs for Firecracker). The "!" prefix is reserved for KVMCapabilitiesToDisable and is not allowed here. |
| kvm_capabilities_to_disable | [string](#string) | repeated | KVMCapabilitiesToDisable is a list of KVM capability IDs to disable. Only supported by providers that declare the KVMCapabilitiesDisable capability (currently Firecracker only). |






<a name="flintlock-types-ContainerVolumeSource"></a>

### ContainerVolumeSource
ContainerVolumeSource represents the details of a volume coming from a OCI image.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| image | [string](#string) |  | Image specifies the conatiner image to use for the volume. |






<a name="flintlock-types-Initrd"></a>

### Initrd
Initrd represents the configuration for the initial ramdisk.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| image | [string](#string) |  | Image is the container image to use. |
| filename | [string](#string) | optional | Filename is used to specify the name of the kernel file in the Image. Defaults to initrd |






<a name="flintlock-types-Kernel"></a>

### Kernel
Kernel represents the configuration for a kernel.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| image | [string](#string) |  | Image is the container image to use. |
| cmdline | [Kernel.CmdlineEntry](#flintlock-types-Kernel-CmdlineEntry) | repeated | Cmdline is the additional kernel command line args. Each provider has its own recommended list, they will be used automatically. This field is for additional values. |
| filename | [string](#string) | optional | Filename is used to specify the name of the kernel file in the Image. |
| add_network_config | [bool](#bool) |  | AddNetworkConfig if set to true indicates that the network-config kernel argument should be generated. |






<a name="flintlock-types-Kernel-CmdlineEntry"></a>

### Kernel.CmdlineEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-types-MicroVM"></a>

### MicroVM
MicroVM represents a microvm machine that is created via a provider.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| version | [int32](#int32) |  |  |
| spec | [MicroVMSpec](#flintlock-types-MicroVMSpec) |  | Spec is the specification of the microvm. |
| status | [MicroVMStatus](#flintlock-types-MicroVMStatus) |  | Status is the runtime status of the microvm. |






<a name="flintlock-types-MicroVMCondition"></a>

### MicroVMCondition
MicroVMCondition is one observed fact about a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [string](#string) |  | Type is the condition type, for example VMMRunning or GuestAgentReady. |
| status | [MicroVMCondition.Status](#flintlock-types-MicroVMCondition-Status) |  | Status is the status of the condition. |
| reason | [string](#string) |  | Reason is a machine-readable reason for the status. |
| message | [string](#string) |  | Message is a human-readable detail. |
| last_transition | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | LastTransition is when the status last changed. |






<a name="flintlock-types-MicroVMSpec"></a>

### MicroVMSpec
MicroVMSpec represents the specification for a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  | ID is the identifier of the microvm. If this empty at creation time a ID will be automatically generated. |
| namespace | [string](#string) |  | Namespace is the name of the namespace the microvm belongs to. |
| labels | [MicroVMSpec.LabelsEntry](#flintlock-types-MicroVMSpec-LabelsEntry) | repeated | Labels allows you to include extra data for the microvms. |
| vcpu | [int32](#int32) |  | VCPU specifies how many vcpu the machine will be allocated. |
| memory_in_mb | [int32](#int32) |  | MemoryInMb is the amount of memory in megabytes that the machine will be allocated. |
| kernel | [Kernel](#flintlock-types-Kernel) |  | Kernel is the details of the kernel to use . |
| initrd | [Initrd](#flintlock-types-Initrd) | optional | Initrd is the optional details of the initial ramdisk. |
| root_volume | [Volume](#flintlock-types-Volume) |  | RootVolume specifies the root volume mount for the MicroVM. |
| additional_volumes | [Volume](#flintlock-types-Volume) | repeated | AdditionalVolumes specifies the volumes to be attached to the microvm. |
| interfaces | [NetworkInterface](#flintlock-types-NetworkInterface) | repeated | Interfaces specifies the network interfaces to be attached to the microvm. Device names on the guest machine are determined by the order defined in the list starting from eth1, eth2, ..., ethN. |
| metadata | [MicroVMSpec.MetadataEntry](#flintlock-types-MicroVMSpec-MetadataEntry) | repeated | Metadata allows you to specify data to be added to the metadata service. The key is the name of the metadata item and the value is the base64 encoded contents of the metadata. |
| created_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | CreatedAt indicates the time the microvm was created at. |
| updated_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | UpdatedAt indicates the time the microvm was last updated. |
| deleted_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | DeletedAt indicates the time the microvm was marked as deleted. |
| uid | [string](#string) | optional | UID is a globally unique identifier of the microvm. |
| provider | [string](#string) | optional | Provider allows you to specify the name of the microvm provider to use. If this isn't supplied then the default provider will be used. |
| allow_guest_agent | [bool](#bool) |  | AllowGuestAgent, when true, attaches a vsock device to the microvm so the in-guest guest-agent (https://github.com/liquidmetal-dev/guest-agent) can communicate with the host. |
| cpu_config | [CPUConfig](#flintlock-types-CPUConfig) | optional | CPUConfig allows you to customise the CPU features presented to the guest. Support and semantics vary by provider. |
| balloon | [Balloon](#flintlock-types-Balloon) | optional | Balloon, when set, attaches a memory balloon device to the microvm. The balloon starts empty and deflates when the guest runs out of memory. |






<a name="flintlock-types-MicroVMSpec-LabelsEntry"></a>

### MicroVMSpec.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-types-MicroVMSpec-MetadataEntry"></a>

### MicroVMSpec.MetadataEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-types-MicroVMStatus"></a>

### MicroVMStatus
MicroVMStatus contains the runtime status of the microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| state | [MicroVMStatus.MicroVMState](#flintlock-types-MicroVMStatus-MicroVMState) |  | State stores information about the last known state of the vm and the spec. |
| volumes | [MicroVMStatus.VolumesEntry](#flintlock-types-MicroVMStatus-VolumesEntry) | repeated | Volumes holds the status of the volumes. |
| kernel_mount | [Mount](#flintlock-types-Mount) |  | KernelMount holds the status of the kernel mount point. |
| initrd_mount | [Mount](#flintlock-types-Mount) |  | InitrdMount holds the status of the initrd mount point. |
| network_interfaces | [MicroVMStatus.NetworkInterfacesEntry](#flintlock-types-MicroVMStatus-NetworkInterfacesEntry) | repeated | NetworkInterfaces holds the status of the network interfaces. |
| retry | [int32](#int32) |  | Retry is a counter about how many times we retried to reconcile. |
| vsock_path | [string](#string) |  | VsockPath is the host unix-domain socket path for the guest-agent vsock device. Empty unless allow_guest_agent is set on the spec. Use with the vsock-connect host helper. |
| conditions | [MicroVMCondition](#flintlock-types-MicroVMCondition) | repeated | Conditions are observed facts about the microvm, for example VMMRunning and GuestAgentReady. |






<a name="flintlock-types-MicroVMStatus-NetworkInterfacesEntry"></a>

### MicroVMStatus.NetworkInterfacesEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [NetworkInterfaceStatus](#flintlock-types-NetworkInterfaceStatus) |  |  |






<a name="flintlock-types-MicroVMStatus-VolumesEntry"></a>

### MicroVMStatus.VolumesEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [VolumeStatus](#flintlock-types-VolumeStatus) |  |  |






<a name="flintlock-types-Mount"></a>

### Mount
Mount represents a volume mount point.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [Mount.MountType](#flintlock-types-Mount-MountType) |  | Type specifies the type of the mount (e.g. device or directory). |
| source | [string](#string) |  | Source is the location of the mounted volume. |






<a name="flintlock-types-NetworkInterface"></a>

### NetworkInterface



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| device_id | [string](#string) |  | DeviceID is the ID of the interface. If guest_mac is not set, this value is also used to match the interface by name inside the guest, so it effectively becomes the guest interface name. Do not set this to `eth0`: Firecracker reserves that name for its own use, which causes a misleading network-interfaces error when creating the microvm. Use a different device_id (e.g. `eth1`) or set guest_mac to match by MAC address instead. |
| type | [NetworkInterface.IfaceType](#flintlock-types-NetworkInterface-IfaceType) |  | IfaceType specifies the type of network interface to create for use by the guest. |
| guest_mac | [string](#string) | optional | GuestMAC allows the specifying of a specifi MAC address to use for the interface. If not supplied a autogenerated MAC address will be used. The MAC address AA:FF:00:00:00:01 is reserved for the metadata interface (eth0) and must not be used. |
| address | [StaticAddress](#flintlock-types-StaticAddress) | optional | Address is an optional static IP address to manually assign to this interface. If not supplied then DHCP will be used. |
| overrides | [NetworkOverrides](#flintlock-types-NetworkOverrides) | optional | Overrides is optional overrides applicable for network configuration. |






<a name="flintlock-types-NetworkInterfaceStatus"></a>

### NetworkInterfaceStatus



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| host_device_name | [string](#string) |  | HostDeviceName is the name of the network interface used from the host. This will be a tuntap or macvtap interface. |
| index | [int32](#int32) |  | Index is the index of the network interface on the host. |
| mac_address | [string](#string) |  | MACAddress is the MAC address of the host interface. |






<a name="flintlock-types-NetworkOverrides"></a>

### NetworkOverrides
NetworkOverrides represents override values for a network interface.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| bridge_name | [string](#string) | optional | BridgeName is the name of the Linux bridge to attach TAP devices to. This overrides any value set at the overall flintlock level. |






<a name="flintlock-types-StaticAddress"></a>

### StaticAddress
StaticAddress represents a static IPv4 or IPv6 address.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| address | [string](#string) |  | Address is the static IP address (IPv4 or IPv6) to assign to this interface. Must be CIDR notation. |
| gateway | [string](#string) | optional | Gateway is used to optionaly set the default gateway for IPv4 or IPv6. |
| nameservers | [string](#string) | repeated | Nameservers allows you to optionaly specify nameservers for the interface. |






<a name="flintlock-types-VirtioFSVolumeSource"></a>

### VirtioFSVolumeSource
VirtioFSVolumeSource represents the details of a volume which is a directory of the
host, shared with virtiofs.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| path | [string](#string) |  | Path on the host machine to pass through. |






<a name="flintlock-types-Volume"></a>

### Volume
Volume represents the configuration for a volume to be attached to a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  | ID is the uinique identifier of the volume. |
| is_read_only | [bool](#bool) |  | IsReadOnly specifies that the volume is to be mounted readonly. It is not supported for a virtiofs volume, and a spec that sets it for one is rejected. |
| mount_point | [string](#string) | optional | MountPoint allows you to optionally specify a mount point for the volume. This only applies to additional volumes and it will use cloud-init to mount the volumes. A virtiofs volume is mounted by its tag with the virtiofs filesystem type, which the guest kernel has to support. |
| source | [VolumeSource](#flintlock-types-VolumeSource) |  | Source is where the volume will be sourced from. |
| partition_id | [string](#string) | optional | PartitionID is the uuid of the boot partition. |
| size_in_mb | [int32](#int32) | optional | Size is the size to resize this volume to. In overlay mode it is the size of the writable disk, and the minimum is 64 MB. |
| mode | [VolumeMode](#flintlock-types-VolumeMode) |  | Mode selects how the volume is provisioned. The default is FULL. Only the root volume can use OVERLAY, and a read-only root cannot use it.

TODO: add rate limiting |






<a name="flintlock-types-VolumeSource"></a>

### VolumeSource
VolumeSource is the source of a volume. Based loosely on the volumes in Kubernetes Pod specs.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| container_source | [string](#string) | optional | Container is used to specify a source of a volume as a OCI container. |
| virtiofs_source | [string](#string) | optional | Used for the virtiofs source path |






<a name="flintlock-types-VolumeStatus"></a>

### VolumeStatus



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| mount | [Mount](#flintlock-types-Mount) |  | Mount represents a volume mount point. In overlay mode it is the writable disk. |
| base_mount | [Mount](#flintlock-types-Mount) |  | BaseMount represents the mount point of the read-only base in overlay mode. It is unset in full mode. |
| base_digest | [string](#string) |  | BaseDigest is the sha256 digest of the base in overlay mode. It is empty in full mode. |





 <!-- end messages -->


<a name="flintlock-types-MicroVMCondition-Status"></a>

### MicroVMCondition.Status


| Name | Number | Description |
| ---- | ------ | ----------- |
| UNKNOWN | 0 |  |
| TRUE | 1 |  |
| FALSE | 2 |  |



<a name="flintlock-types-MicroVMStatus-MicroVMState"></a>

### MicroVMStatus.MicroVMState


| Name | Number | Description |
| ---- | ------ | ----------- |
| PENDING | 0 |  |
| CREATED | 1 |  |
| FAILED | 2 |  |
| DELETING | 3 |  |
| PAUSED | 4 | PAUSED is a microvm whose vCPUs PauseMicroVM paused. |



<a name="flintlock-types-Mount-MountType"></a>

### Mount.MountType


| Name | Number | Description |
| ---- | ------ | ----------- |
| DEV | 0 | DEV is a block device. |
| HOSTPATH | 1 | HOSTPATH is a directory on the host. |
| FILE | 2 | FILE is a file on the host, such as a disk image. |



<a name="flintlock-types-NetworkInterface-IfaceType"></a>

### NetworkInterface.IfaceType


| Name | Number | Description |
| ---- | ------ | ----------- |
| MACVTAP | 0 | MACVTAP represents a network interface that is macvtap. |
| TAP | 1 | TAP represents a network interface that is a tap. |



<a name="flintlock-types-VolumeMode"></a>

### VolumeMode
VolumeMode selects how a volume is provisioned.

| Name | Number | Description |
| ---- | ------ | ----------- |
| FULL | 0 | FULL provisions the volume as a full copy of the image in a containerd snapshot. |
| OVERLAY | 1 | OVERLAY provisions the volume as a shared read-only base built from the image, plus a writable disk for the microvm. The guest's init joins them with overlayfs. |


 <!-- end enums -->

 <!-- end HasExtensions -->

 <!-- end services -->



<a name="types_snapshot-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## types/snapshot.proto
Deprecated: Use flintlock.v1 (api/flintlock/v1/snapshot.proto) instead.
This unversioned types package is frozen and will be removed in v1.0.0 (#1468).


<a name="flintlock-types-HostNetworkOverride"></a>

### HostNetworkOverride
HostNetworkOverride replaces the host device of a restored microvm's network interface.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| guest_device_name | [string](#string) |  | GuestDeviceName is the name of the network interface in the guest. |
| host_device_name | [string](#string) |  | HostDeviceName is the name of the host device to use for the network interface. |






<a name="flintlock-types-NamedRef"></a>

### NamedRef
NamedRef references a resource by its name and namespace.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  | Name is the name of the resource. |
| namespace | [string](#string) |  | Namespace is the namespace of the resource. |






<a name="flintlock-types-Snapshot"></a>

### Snapshot
Snapshot represents a snapshot of a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  | UID is the server generated unique identifier of the snapshot. |
| name | [string](#string) |  | Name is the optional name of the snapshot. It is unique in its namespace. |
| namespace | [string](#string) |  | Namespace is the namespace of the snapshot. It is the namespace of the source microvm. |
| source | [SourceMicroVM](#flintlock-types-SourceMicroVM) |  | Source is the microvm the snapshot was taken from. |
| labels | [Snapshot.LabelsEntry](#flintlock-types-Snapshot-LabelsEntry) | repeated | Labels allows you to include extra data for the snapshot. |
| status | [SnapshotStatus](#flintlock-types-SnapshotStatus) |  | Status is the status of the snapshot. |
| created_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | CreatedAt indicates the time the snapshot was created at. |






<a name="flintlock-types-Snapshot-LabelsEntry"></a>

### Snapshot.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-types-SnapshotRef"></a>

### SnapshotRef
SnapshotRef references a snapshot by its UID, or by its name and namespace.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  | UID is the unique identifier of the snapshot. |
| named | [NamedRef](#flintlock-types-NamedRef) |  | Named references the snapshot by its name and namespace. |






<a name="flintlock-types-SnapshotSource"></a>

### SnapshotSource
SnapshotSource is the source of a microvm that is restored from a snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| snapshot | [SnapshotRef](#flintlock-types-SnapshotRef) |  | Snapshot is the snapshot to restore from. |
| name | [string](#string) |  | Name is the name of the restored microvm. It is required. |
| namespace | [string](#string) | optional | Namespace is the namespace of the restored microvm. It defaults to the namespace of the source microvm. |
| uid | [string](#string) | optional | UID is the unique identifier of the restored microvm. If it is not set, one is generated. |
| labels | [SnapshotSource.LabelsEntry](#flintlock-types-SnapshotSource-LabelsEntry) | repeated | Labels are the labels of the restored microvm. If empty, the labels of the source microvm are used. |
| metadata | [SnapshotSource.MetadataEntry](#flintlock-types-SnapshotSource-MetadataEntry) | repeated | Metadata is the metadata of the restored microvm. If empty, the metadata of the source microvm is used. |
| network_overrides | [HostNetworkOverride](#flintlock-types-HostNetworkOverride) | repeated | NetworkOverrides replace the host devices of the restored microvm's network interfaces. |
| memory_mode | [MemoryMode](#flintlock-types-MemoryMode) |  | MemoryMode selects how the guest memory is restored. |
| force | [bool](#bool) |  | Force skips the compatibility checks that can be skipped. The checks for the VMM type, CPU architecture and guest-visible CPU configuration are never skipped. |






<a name="flintlock-types-SnapshotSource-LabelsEntry"></a>

### SnapshotSource.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-types-SnapshotSource-MetadataEntry"></a>

### SnapshotSource.MetadataEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-types-SnapshotStatus"></a>

### SnapshotStatus
SnapshotStatus contains the status of a snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| phase | [SnapshotStatus.Phase](#flintlock-types-SnapshotStatus-Phase) |  | Phase is the phase of the snapshot. |
| error | [string](#string) |  | Error is the error message when the phase is FAILED. |
| local_path | [string](#string) |  | LocalPath is the directory of the snapshot on the host when the phase is READY. |






<a name="flintlock-types-SourceMicroVM"></a>

### SourceMicroVM
SourceMicroVM identifies the microvm a snapshot was taken from.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  | UID is the unique identifier of the microvm. |
| name | [string](#string) |  | Name is the name of the microvm. |
| namespace | [string](#string) |  | Namespace is the namespace of the microvm. |





 <!-- end messages -->


<a name="flintlock-types-MemoryMode"></a>

### MemoryMode
MemoryMode selects how the guest memory of a microvm is restored from a snapshot.

| Name | Number | Description |
| ---- | ------ | ----------- |
| MEMORY_MODE_UNSPECIFIED | 0 | MEMORY_MODE_UNSPECIFIED uses the default of the provider: FILE for Firecracker and COPY for Cloud Hypervisor. |
| FILE | 1 | FILE maps the snapshot memory file into the guest. |
| COPY | 2 | COPY copies the snapshot memory file into the guest memory. |



<a name="flintlock-types-SnapshotStatus-Phase"></a>

### SnapshotStatus.Phase


| Name | Number | Description |
| ---- | ------ | ----------- |
| PENDING | 0 | PENDING is a snapshot that has been accepted but not yet started. |
| QUIESCING | 1 | QUIESCING is a snapshot whose source microvm is being quiesced. |
| CAPTURING | 2 | CAPTURING is a snapshot whose memory, device and volume state is being captured. |
| PACKAGING | 3 | PACKAGING is a snapshot whose captured state is being packaged. |
| PUSHING | 4 | PUSHING is a snapshot whose package is being pushed to a registry. |
| READY | 5 | READY is a snapshot that is complete and can be restored. |
| FAILED | 6 | FAILED is a snapshot that has failed. Error contains the reason. |


 <!-- end enums -->

 <!-- end HasExtensions -->

 <!-- end services -->



## Scalar Value Types

| .proto Type | Notes | C++ | Java | Python | Go | C# | PHP | Ruby |
| ----------- | ----- | --- | ---- | ------ | -- | -- | --- | ---- |
| <a name="double" /> double |  | double | double | float | float64 | double | float | Float |
| <a name="float" /> float |  | float | float | float | float32 | float | float | Float |
| <a name="int32" /> int32 | Uses variable-length encoding. Inefficient for encoding negative numbers – if your field is likely to have negative values, use sint32 instead. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="int64" /> int64 | Uses variable-length encoding. Inefficient for encoding negative numbers – if your field is likely to have negative values, use sint64 instead. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="uint32" /> uint32 | Uses variable-length encoding. | uint32 | int | int/long | uint32 | uint | integer | Bignum or Fixnum (as required) |
| <a name="uint64" /> uint64 | Uses variable-length encoding. | uint64 | long | int/long | uint64 | ulong | integer/string | Bignum or Fixnum (as required) |
| <a name="sint32" /> sint32 | Uses variable-length encoding. Signed int value. These more efficiently encode negative numbers than regular int32s. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="sint64" /> sint64 | Uses variable-length encoding. Signed int value. These more efficiently encode negative numbers than regular int64s. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="fixed32" /> fixed32 | Always four bytes. More efficient than uint32 if values are often greater than 2^28. | uint32 | int | int | uint32 | uint | integer | Bignum or Fixnum (as required) |
| <a name="fixed64" /> fixed64 | Always eight bytes. More efficient than uint64 if values are often greater than 2^56. | uint64 | long | int/long | uint64 | ulong | integer/string | Bignum |
| <a name="sfixed32" /> sfixed32 | Always four bytes. | int32 | int | int | int32 | int | integer | Bignum or Fixnum (as required) |
| <a name="sfixed64" /> sfixed64 | Always eight bytes. | int64 | long | int/long | int64 | long | integer/string | Bignum |
| <a name="bool" /> bool |  | bool | boolean | boolean | bool | bool | boolean | TrueClass/FalseClass |
| <a name="string" /> string | A string must always contain UTF-8 encoded or 7-bit ASCII text. | string | String | str/unicode | string | string | string | String (UTF-8) |
| <a name="bytes" /> bytes | May contain any arbitrary sequence of bytes. | string | ByteString | str | []byte | ByteString | string | String (ASCII-8BIT) |

