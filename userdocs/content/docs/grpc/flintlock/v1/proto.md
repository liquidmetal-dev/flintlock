---
title: flintlock.v1
editURL: https://github.com/liquidmetal-dev/flintlock/edit/main/api/flintlock/v1/exec.proto
---
<a name="top"></a>

## Table of Contents

- [flintlock/v1/exec.proto](#flintlock_v1_exec-proto)
    - [ExecCommandRequest](#flintlock-v1-ExecCommandRequest)
    - [ExecCommandResponse](#flintlock-v1-ExecCommandResponse)
    - [ExecStart](#flintlock-v1-ExecStart)
    - [ExecStart.EnvEntry](#flintlock-v1-ExecStart-EnvEntry)
  
    - [MicroVMExecService](#flintlock-v1-MicroVMExecService)
  
- [flintlock/v1/snapshot.proto](#flintlock_v1_snapshot-proto)
    - [CreateSnapshotRequest](#flintlock-v1-CreateSnapshotRequest)
    - [CreateSnapshotRequest.LabelsEntry](#flintlock-v1-CreateSnapshotRequest-LabelsEntry)
    - [CreateSnapshotResponse](#flintlock-v1-CreateSnapshotResponse)
    - [DeleteSnapshotRequest](#flintlock-v1-DeleteSnapshotRequest)
    - [DeleteSnapshotResponse](#flintlock-v1-DeleteSnapshotResponse)
    - [GetSnapshotRequest](#flintlock-v1-GetSnapshotRequest)
    - [GetSnapshotResponse](#flintlock-v1-GetSnapshotResponse)
    - [HostNetworkOverride](#flintlock-v1-HostNetworkOverride)
    - [ListSnapshotsRequest](#flintlock-v1-ListSnapshotsRequest)
    - [ListSnapshotsRequest.LabelsEntry](#flintlock-v1-ListSnapshotsRequest-LabelsEntry)
    - [ListSnapshotsResponse](#flintlock-v1-ListSnapshotsResponse)
    - [ListSnapshotsStreamRequest](#flintlock-v1-ListSnapshotsStreamRequest)
    - [ListSnapshotsStreamRequest.LabelsEntry](#flintlock-v1-ListSnapshotsStreamRequest-LabelsEntry)
    - [ListSnapshotsStreamResponse](#flintlock-v1-ListSnapshotsStreamResponse)
    - [NamedRef](#flintlock-v1-NamedRef)
    - [Snapshot](#flintlock-v1-Snapshot)
    - [Snapshot.LabelsEntry](#flintlock-v1-Snapshot-LabelsEntry)
    - [SnapshotRef](#flintlock-v1-SnapshotRef)
    - [SnapshotSource](#flintlock-v1-SnapshotSource)
    - [SnapshotSource.LabelsEntry](#flintlock-v1-SnapshotSource-LabelsEntry)
    - [SnapshotSource.MetadataEntry](#flintlock-v1-SnapshotSource-MetadataEntry)
    - [SnapshotStatus](#flintlock-v1-SnapshotStatus)
    - [SourceMicroVM](#flintlock-v1-SourceMicroVM)
  
    - [MemoryMode](#flintlock-v1-MemoryMode)
    - [SnapshotAfter](#flintlock-v1-SnapshotAfter)
    - [SnapshotPhase](#flintlock-v1-SnapshotPhase)
  
    - [SnapshotService](#flintlock-v1-SnapshotService)
  
- [flintlock/v1/microvm.proto](#flintlock_v1_microvm-proto)
    - [Balloon](#flintlock-v1-Balloon)
    - [CPUConfig](#flintlock-v1-CPUConfig)
    - [CreateMicroVMRequest](#flintlock-v1-CreateMicroVMRequest)
    - [CreateMicroVMResponse](#flintlock-v1-CreateMicroVMResponse)
    - [DeleteMicroVMRequest](#flintlock-v1-DeleteMicroVMRequest)
    - [DeleteMicroVMResponse](#flintlock-v1-DeleteMicroVMResponse)
    - [GetMicroVMRequest](#flintlock-v1-GetMicroVMRequest)
    - [GetMicroVMResponse](#flintlock-v1-GetMicroVMResponse)
    - [GuestAgentServiceInfo](#flintlock-v1-GuestAgentServiceInfo)
    - [Initrd](#flintlock-v1-Initrd)
    - [Kernel](#flintlock-v1-Kernel)
    - [Kernel.CmdlineEntry](#flintlock-v1-Kernel-CmdlineEntry)
    - [ListMicroVMsRequest](#flintlock-v1-ListMicroVMsRequest)
    - [ListMicroVMsResponse](#flintlock-v1-ListMicroVMsResponse)
    - [ListMicroVMsStreamRequest](#flintlock-v1-ListMicroVMsStreamRequest)
    - [ListMicroVMsStreamResponse](#flintlock-v1-ListMicroVMsStreamResponse)
    - [MicroVM](#flintlock-v1-MicroVM)
    - [MicroVMCondition](#flintlock-v1-MicroVMCondition)
    - [MicroVMSpec](#flintlock-v1-MicroVMSpec)
    - [MicroVMSpec.LabelsEntry](#flintlock-v1-MicroVMSpec-LabelsEntry)
    - [MicroVMSpec.MetadataEntry](#flintlock-v1-MicroVMSpec-MetadataEntry)
    - [MicroVMStatus](#flintlock-v1-MicroVMStatus)
    - [MicroVMStatus.NetworkInterfacesEntry](#flintlock-v1-MicroVMStatus-NetworkInterfacesEntry)
    - [MicroVMStatus.VolumesEntry](#flintlock-v1-MicroVMStatus-VolumesEntry)
    - [Mount](#flintlock-v1-Mount)
    - [NetworkInterface](#flintlock-v1-NetworkInterface)
    - [NetworkInterfaceStatus](#flintlock-v1-NetworkInterfaceStatus)
    - [NetworkOverrides](#flintlock-v1-NetworkOverrides)
    - [PauseMicroVMRequest](#flintlock-v1-PauseMicroVMRequest)
    - [PauseMicroVMResponse](#flintlock-v1-PauseMicroVMResponse)
    - [ResumeMicroVMRequest](#flintlock-v1-ResumeMicroVMRequest)
    - [ResumeMicroVMResponse](#flintlock-v1-ResumeMicroVMResponse)
    - [ServerInfoRequest](#flintlock-v1-ServerInfoRequest)
    - [ServerInfoResponse](#flintlock-v1-ServerInfoResponse)
    - [StaticAddress](#flintlock-v1-StaticAddress)
    - [VersionInfo](#flintlock-v1-VersionInfo)
    - [Volume](#flintlock-v1-Volume)
    - [VolumeSource](#flintlock-v1-VolumeSource)
    - [VolumeStatus](#flintlock-v1-VolumeStatus)
  
    - [ConditionStatus](#flintlock-v1-ConditionStatus)
    - [MicroVMState](#flintlock-v1-MicroVMState)
    - [MountType](#flintlock-v1-MountType)
    - [NetworkInterfaceType](#flintlock-v1-NetworkInterfaceType)
    - [VolumeMode](#flintlock-v1-VolumeMode)
  
    - [MicroVMService](#flintlock-v1-MicroVMService)
  
- [flintlock/v1/sshproxy.proto](#flintlock_v1_sshproxy-proto)
    - [SSHProxyRequest](#flintlock-v1-SSHProxyRequest)
    - [SSHProxyResponse](#flintlock-v1-SSHProxyResponse)
  
    - [MicroVMSSHProxyService](#flintlock-v1-MicroVMSSHProxyService)
  
- [Scalar Value Types](#scalar-value-types)



<a name="flintlock_v1_exec-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## flintlock/v1/exec.proto



<a name="flintlock-v1-ExecCommandRequest"></a>

### ExecCommandRequest
ExecCommandRequest is one message in the client->server stream. The first
message on a stream must carry start; all following messages carry stdin
(only meaningful if start.has_stdin was set) or stdin_eof.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| start | [ExecStart](#flintlock-v1-ExecStart) |  |  |
| stdin | [bytes](#bytes) |  |  |
| stdin_eof | [bool](#bool) |  |  |






<a name="flintlock-v1-ExecCommandResponse"></a>

### ExecCommandResponse
ExecCommandResponse is one message in the server->client stream. Only
exit_code terminates the stream; error may be sent (typically followed by
exit_code) without ending the exchange.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| stdout | [bytes](#bytes) |  |  |
| stderr | [bytes](#bytes) |  |  |
| exit_code | [int32](#int32) |  |  |
| error | [string](#string) |  |  |






<a name="flintlock-v1-ExecStart"></a>

### ExecStart
ExecStart describes the microvm to target and the command to run, mirroring
the guest-agent's own exec request fields.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  | uid is the microvm identifier, as used by MicroVMService.GetMicroVM/DeleteMicroVM. |
| cmd | [string](#string) |  |  |
| args | [string](#string) | repeated |  |
| cwd | [string](#string) |  | cwd is the working directory; empty means the guest-agent's cwd. |
| env | [ExecStart.EnvEntry](#flintlock-v1-ExecStart-EnvEntry) | repeated | env entries are added to (and override) the guest-agent's environment. |
| shell | [bool](#bool) |  | shell runs "sh -c <cmd + args joined>" instead of a direct exec. |
| user | [string](#string) |  | user, if set, runs the command as that guest system user. |
| timeout_seconds | [int32](#int32) |  | timeout_seconds bounds the run; 0 means unbounded. |
| has_stdin | [bool](#bool) |  | has_stdin tells the server to expect streamed stdin messages. |






<a name="flintlock-v1-ExecStart-EnvEntry"></a>

### ExecStart.EnvEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |





 <!-- end messages -->

 <!-- end enums -->

 <!-- end HasExtensions -->


<a name="flintlock-v1-MicroVMExecService"></a>

### MicroVMExecService
MicroVMExecService runs commands inside a microvm's guest-agent over vsock,
streaming stdin in and stdout/stderr/exit back out. It requires the target
microvm to have been created with allow_guest_agent set, to be in the
MICRO_VM_STATE_CREATED state, and for the server to have been started with
exec enabled.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| ExecCommand | [ExecCommandRequest](#flintlock-v1-ExecCommandRequest) stream | [ExecCommandResponse](#flintlock-v1-ExecCommandResponse) stream | ExecCommand opens a bidirectional stream to execute a command inside a microvm. |

 <!-- end services -->



<a name="flintlock_v1_snapshot-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## flintlock/v1/snapshot.proto



<a name="flintlock-v1-CreateSnapshotRequest"></a>

### CreateSnapshotRequest
CreateSnapshotRequest requests a snapshot of a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| source_uid | [string](#string) |  | SourceUID is the UID of the microvm to snapshot. |
| name | [string](#string) | optional | Name is the optional name of the snapshot. It must be unique in the namespace of the source microvm. |
| labels | [CreateSnapshotRequest.LabelsEntry](#flintlock-v1-CreateSnapshotRequest-LabelsEntry) | repeated | Labels allows you to include extra data for the snapshot. |
| after | [SnapshotAfter](#flintlock-v1-SnapshotAfter) |  | After selects what happens to the source microvm once the snapshot is taken. The default is SNAPSHOT_AFTER_RESUME. |






<a name="flintlock-v1-CreateSnapshotRequest-LabelsEntry"></a>

### CreateSnapshotRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-v1-CreateSnapshotResponse"></a>

### CreateSnapshotResponse
CreateSnapshotResponse contains the accepted snapshot record.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| snapshot | [Snapshot](#flintlock-v1-Snapshot) |  |  |






<a name="flintlock-v1-DeleteSnapshotRequest"></a>

### DeleteSnapshotRequest
DeleteSnapshotRequest deletes a snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| ref | [SnapshotRef](#flintlock-v1-SnapshotRef) |  |  |






<a name="flintlock-v1-DeleteSnapshotResponse"></a>

### DeleteSnapshotResponse
DeleteSnapshotResponse is returned when a snapshot is deleted.






<a name="flintlock-v1-GetSnapshotRequest"></a>

### GetSnapshotRequest
GetSnapshotRequest fetches a single snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| ref | [SnapshotRef](#flintlock-v1-SnapshotRef) |  |  |






<a name="flintlock-v1-GetSnapshotResponse"></a>

### GetSnapshotResponse
GetSnapshotResponse contains the requested snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| snapshot | [Snapshot](#flintlock-v1-Snapshot) |  |  |






<a name="flintlock-v1-HostNetworkOverride"></a>

### HostNetworkOverride
HostNetworkOverride replaces the host device of a restored microvm's network interface.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| guest_device_name | [string](#string) |  | GuestDeviceName is the name of the network interface in the guest. |
| host_device_name | [string](#string) |  | HostDeviceName is the name of the host device to use for the network interface. |






<a name="flintlock-v1-ListSnapshotsRequest"></a>

### ListSnapshotsRequest
ListSnapshotsRequest filters snapshots to list.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| namespace | [string](#string) |  | Namespace is the namespace of the snapshots to list. |
| source_uid | [string](#string) | optional | SourceUID optionally limits the list to the snapshots of one microvm. |
| labels | [ListSnapshotsRequest.LabelsEntry](#flintlock-v1-ListSnapshotsRequest-LabelsEntry) | repeated | Labels optionally limits the list to the snapshots that have all of these labels. |






<a name="flintlock-v1-ListSnapshotsRequest-LabelsEntry"></a>

### ListSnapshotsRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-v1-ListSnapshotsResponse"></a>

### ListSnapshotsResponse
ListSnapshotsResponse contains the matching snapshots.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| snapshots | [Snapshot](#flintlock-v1-Snapshot) | repeated |  |






<a name="flintlock-v1-ListSnapshotsStreamRequest"></a>

### ListSnapshotsStreamRequest
ListSnapshotsStreamRequest filters snapshots to stream.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| namespace | [string](#string) |  | Namespace is the namespace of the snapshots to list. |
| source_uid | [string](#string) | optional | SourceUID optionally limits the list to the snapshots of one microvm. |
| labels | [ListSnapshotsStreamRequest.LabelsEntry](#flintlock-v1-ListSnapshotsStreamRequest-LabelsEntry) | repeated | Labels optionally limits the list to the snapshots that have all of these labels. |






<a name="flintlock-v1-ListSnapshotsStreamRequest-LabelsEntry"></a>

### ListSnapshotsStreamRequest.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-v1-ListSnapshotsStreamResponse"></a>

### ListSnapshotsStreamResponse
ListSnapshotsStreamResponse carries a single snapshot in a list stream.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| snapshot | [Snapshot](#flintlock-v1-Snapshot) |  |  |






<a name="flintlock-v1-NamedRef"></a>

### NamedRef
NamedRef references a resource by its name and namespace.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| name | [string](#string) |  | Name is the name of the resource. |
| namespace | [string](#string) |  | Namespace is the namespace of the resource. |






<a name="flintlock-v1-Snapshot"></a>

### Snapshot
Snapshot represents a snapshot of a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  | UID is the server generated unique identifier of the snapshot. |
| name | [string](#string) |  | Name is the optional name of the snapshot. It is unique in its namespace. |
| namespace | [string](#string) |  | Namespace is the namespace of the snapshot. It is the namespace of the source microvm. |
| source | [SourceMicroVM](#flintlock-v1-SourceMicroVM) |  | Source is the microvm the snapshot was taken from. |
| labels | [Snapshot.LabelsEntry](#flintlock-v1-Snapshot-LabelsEntry) | repeated | Labels allows you to include extra data for the snapshot. |
| status | [SnapshotStatus](#flintlock-v1-SnapshotStatus) |  | Status is the status of the snapshot. |
| created_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | CreatedAt indicates the time the snapshot was created at. |






<a name="flintlock-v1-Snapshot-LabelsEntry"></a>

### Snapshot.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-v1-SnapshotRef"></a>

### SnapshotRef
SnapshotRef references a snapshot by its UID, or by its name and namespace.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  | UID is the unique identifier of the snapshot. |
| named | [NamedRef](#flintlock-v1-NamedRef) |  | Named references the snapshot by its name and namespace. |






<a name="flintlock-v1-SnapshotSource"></a>

### SnapshotSource
SnapshotSource is the source of a microvm that is restored from a snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| snapshot | [SnapshotRef](#flintlock-v1-SnapshotRef) |  | Snapshot is the snapshot to restore from. |
| name | [string](#string) |  | Name is the name of the restored microvm. It is required. |
| namespace | [string](#string) | optional | Namespace is the namespace of the restored microvm. It defaults to the namespace of the source microvm. |
| uid | [string](#string) | optional | UID is the unique identifier of the restored microvm. If it is not set, one is generated. |
| labels | [SnapshotSource.LabelsEntry](#flintlock-v1-SnapshotSource-LabelsEntry) | repeated | Labels are the labels of the restored microvm. If empty, the labels of the source microvm are used. |
| metadata | [SnapshotSource.MetadataEntry](#flintlock-v1-SnapshotSource-MetadataEntry) | repeated | Metadata is the metadata of the restored microvm. If empty, the metadata of the source microvm are used. |
| network_overrides | [HostNetworkOverride](#flintlock-v1-HostNetworkOverride) | repeated | NetworkOverrides replace the host devices of the restored microvm's network interfaces. |
| memory_mode | [MemoryMode](#flintlock-v1-MemoryMode) |  | MemoryMode selects how the guest memory is restored. |
| force | [bool](#bool) |  | Force skips the compatibility checks that can be skipped. The checks for the VMM type, CPU architecture and guest-visible CPU configuration are never skipped. |






<a name="flintlock-v1-SnapshotSource-LabelsEntry"></a>

### SnapshotSource.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-v1-SnapshotSource-MetadataEntry"></a>

### SnapshotSource.MetadataEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-v1-SnapshotStatus"></a>

### SnapshotStatus
SnapshotStatus contains the status of a snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| phase | [SnapshotPhase](#flintlock-v1-SnapshotPhase) |  | Phase is the phase of the snapshot. |
| error | [string](#string) |  | Error is the error message when the phase is SNAPSHOT_PHASE_FAILED. |
| local_path | [string](#string) |  | LocalPath is the directory of the snapshot on the host when the phase is SNAPSHOT_PHASE_READY. |






<a name="flintlock-v1-SourceMicroVM"></a>

### SourceMicroVM
SourceMicroVM identifies the microvm a snapshot was taken from.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  | UID is the unique identifier of the microvm. |
| name | [string](#string) |  | Name is the name of the microvm. |
| namespace | [string](#string) |  | Namespace is the namespace of the microvm. |





 <!-- end messages -->


<a name="flintlock-v1-MemoryMode"></a>

### MemoryMode
MemoryMode selects how the guest memory of a microvm is restored from a snapshot.

| Name | Number | Description |
| ---- | ------ | ----------- |
| MEMORY_MODE_UNSPECIFIED | 0 | MEMORY_MODE_UNSPECIFIED uses the default of the provider: FILE for Firecracker and COPY for Cloud Hypervisor. |
| MEMORY_MODE_FILE | 1 | MEMORY_MODE_FILE maps the snapshot memory file into the guest. |
| MEMORY_MODE_COPY | 2 | MEMORY_MODE_COPY copies the snapshot memory file into the guest memory. |



<a name="flintlock-v1-SnapshotAfter"></a>

### SnapshotAfter
SnapshotAfter selects what happens to the source microvm once the snapshot is taken.

| Name | Number | Description |
| ---- | ------ | ----------- |
| SNAPSHOT_AFTER_UNSPECIFIED | 0 | SNAPSHOT_AFTER_UNSPECIFIED defaults to SNAPSHOT_AFTER_RESUME. |
| SNAPSHOT_AFTER_RESUME | 1 | SNAPSHOT_AFTER_RESUME resumes the source microvm. |
| SNAPSHOT_AFTER_STOP | 2 | SNAPSHOT_AFTER_STOP stops the source microvm. It is not supported yet. |



<a name="flintlock-v1-SnapshotPhase"></a>

### SnapshotPhase
SnapshotPhase is the lifecycle phase of a snapshot.

| Name | Number | Description |
| ---- | ------ | ----------- |
| SNAPSHOT_PHASE_UNSPECIFIED | 0 | SNAPSHOT_PHASE_UNSPECIFIED indicates the phase is not set. |
| SNAPSHOT_PHASE_PENDING | 1 | SNAPSHOT_PHASE_PENDING is a snapshot that has been accepted but not yet started. |
| SNAPSHOT_PHASE_QUIESCING | 2 | SNAPSHOT_PHASE_QUIESCING is a snapshot whose source microvm is being quiesced. |
| SNAPSHOT_PHASE_CAPTURING | 3 | SNAPSHOT_PHASE_CAPTURING is a snapshot whose memory, device and volume state is being captured. |
| SNAPSHOT_PHASE_PACKAGING | 4 | SNAPSHOT_PHASE_PACKAGING is a snapshot whose captured state is being packaged. |
| SNAPSHOT_PHASE_PUSHING | 5 | SNAPSHOT_PHASE_PUSHING is a snapshot whose package is being pushed to a registry. |
| SNAPSHOT_PHASE_READY | 6 | SNAPSHOT_PHASE_READY is a snapshot that is complete and can be restored. |
| SNAPSHOT_PHASE_FAILED | 7 | SNAPSHOT_PHASE_FAILED is a snapshot that has failed. Error contains the reason. |


 <!-- end enums -->

 <!-- end HasExtensions -->


<a name="flintlock-v1-SnapshotService"></a>

### SnapshotService
SnapshotService provides operations to create and manage snapshots of microvms.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateSnapshot | [CreateSnapshotRequest](#flintlock-v1-CreateSnapshotRequest) | [CreateSnapshotResponse](#flintlock-v1-CreateSnapshotResponse) | CreateSnapshot requests a snapshot of a microvm. |
| GetSnapshot | [GetSnapshotRequest](#flintlock-v1-GetSnapshotRequest) | [GetSnapshotResponse](#flintlock-v1-GetSnapshotResponse) | GetSnapshot returns a snapshot by UID or by namespace and name. |
| ListSnapshots | [ListSnapshotsRequest](#flintlock-v1-ListSnapshotsRequest) | [ListSnapshotsResponse](#flintlock-v1-ListSnapshotsResponse) | ListSnapshots returns all snapshots matching the request filters. |
| ListSnapshotsStream | [ListSnapshotsStreamRequest](#flintlock-v1-ListSnapshotsStreamRequest) | [ListSnapshotsStreamResponse](#flintlock-v1-ListSnapshotsStreamResponse) stream | ListSnapshotsStream streams all snapshots matching the request filters. |
| DeleteSnapshot | [DeleteSnapshotRequest](#flintlock-v1-DeleteSnapshotRequest) | [DeleteSnapshotResponse](#flintlock-v1-DeleteSnapshotResponse) | DeleteSnapshot deletes a snapshot by UID or by namespace and name. |

 <!-- end services -->



<a name="flintlock_v1_microvm-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## flintlock/v1/microvm.proto



<a name="flintlock-v1-Balloon"></a>

### Balloon
Balloon represents the configuration of a microvm's memory balloon device.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| free_page_reporting | [bool](#bool) |  | FreePageReporting, when true, makes the guest report the memory it frees, and the VMM returns that memory to the host. The guest kernel needs CONFIG_PAGE_REPORTING. |






<a name="flintlock-v1-CPUConfig"></a>

### CPUConfig
CPUConfig represents CPU feature configuration for a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| features_to_enable | [string](#string) | repeated | FeaturesToEnable is a list of optional CPU features to enable. Supported by all providers, but the accepted values are provider specific (e.g. named features such as "amx" for Cloud Hypervisor, or numeric KVM capability IDs for Firecracker). The "!" prefix is reserved for KVMCapabilitiesToDisable and is not allowed here. |
| kvm_capabilities_to_disable | [string](#string) | repeated | KVMCapabilitiesToDisable is a list of KVM capability IDs to disable. Only supported by providers that declare the KVMCapabilitiesDisable capability (currently Firecracker only). |






<a name="flintlock-v1-CreateMicroVMRequest"></a>

### CreateMicroVMRequest
CreateMicroVMRequest creates a new microvm or restores one from a snapshot.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| microvm | [MicroVMSpec](#flintlock-v1-MicroVMSpec) |  | Microvm is the specification of the new microvm to create. |
| snapshot_source | [SnapshotSource](#flintlock-v1-SnapshotSource) |  | SnapshotSource restores the microvm from a snapshot. |






<a name="flintlock-v1-CreateMicroVMResponse"></a>

### CreateMicroVMResponse
CreateMicroVMResponse contains the created microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| microvm | [MicroVM](#flintlock-v1-MicroVM) |  |  |






<a name="flintlock-v1-DeleteMicroVMRequest"></a>

### DeleteMicroVMRequest
DeleteMicroVMRequest marks a microvm for deletion.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  |  |






<a name="flintlock-v1-DeleteMicroVMResponse"></a>

### DeleteMicroVMResponse
DeleteMicroVMResponse is returned when a microvm is marked for deletion.






<a name="flintlock-v1-GetMicroVMRequest"></a>

### GetMicroVMRequest
GetMicroVMRequest fetches a microvm by UID.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  |  |






<a name="flintlock-v1-GetMicroVMResponse"></a>

### GetMicroVMResponse
GetMicroVMResponse contains the requested microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| microvm | [MicroVM](#flintlock-v1-MicroVM) |  |  |






<a name="flintlock-v1-GuestAgentServiceInfo"></a>

### GuestAgentServiceInfo
GuestAgentServiceInfo describes an optional gRPC service that shares the
main API listener. address is only populated when enabled is true.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| enabled | [bool](#bool) |  |  |
| address | [string](#string) |  |  |






<a name="flintlock-v1-Initrd"></a>

### Initrd
Initrd represents the configuration for the initial ramdisk.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| image | [string](#string) |  | Image is the container image to use. |
| filename | [string](#string) | optional | Filename is used to specify the name of the initrd file in the Image. Defaults to initrd. |






<a name="flintlock-v1-Kernel"></a>

### Kernel
Kernel represents the configuration for a kernel.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| image | [string](#string) |  | Image is the container image to use. |
| cmdline | [Kernel.CmdlineEntry](#flintlock-v1-Kernel-CmdlineEntry) | repeated | Cmdline is the additional kernel command line args. Each provider has its own recommended list, they will be used automatically. This field is for additional values. |
| filename | [string](#string) | optional | Filename is used to specify the name of the kernel file in the Image. |
| add_network_config | [bool](#bool) |  | AddNetworkConfig if set to true indicates that the network-config kernel argument should be generated. |






<a name="flintlock-v1-Kernel-CmdlineEntry"></a>

### Kernel.CmdlineEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-v1-ListMicroVMsRequest"></a>

### ListMicroVMsRequest
ListMicroVMsRequest filters microvms to list.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| namespace | [string](#string) |  |  |
| name | [string](#string) | optional |  |






<a name="flintlock-v1-ListMicroVMsResponse"></a>

### ListMicroVMsResponse
ListMicroVMsResponse contains the matching microvms.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| microvms | [MicroVM](#flintlock-v1-MicroVM) | repeated |  |






<a name="flintlock-v1-ListMicroVMsStreamRequest"></a>

### ListMicroVMsStreamRequest
ListMicroVMsStreamRequest filters microvms to stream.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| namespace | [string](#string) |  |  |
| name | [string](#string) | optional |  |






<a name="flintlock-v1-ListMicroVMsStreamResponse"></a>

### ListMicroVMsStreamResponse
ListMicroVMsStreamResponse carries a single microvm in a list stream.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| microvm | [MicroVM](#flintlock-v1-MicroVM) |  |  |






<a name="flintlock-v1-MicroVM"></a>

### MicroVM
MicroVM represents a microvm machine that is created via a provider.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| version | [int32](#int32) |  |  |
| spec | [MicroVMSpec](#flintlock-v1-MicroVMSpec) |  | Spec is the specification of the microvm. |
| status | [MicroVMStatus](#flintlock-v1-MicroVMStatus) |  | Status is the runtime status of the microvm. |






<a name="flintlock-v1-MicroVMCondition"></a>

### MicroVMCondition
MicroVMCondition is one observed fact about a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [string](#string) |  | Type is the condition type, for example VMMRunning or GuestAgentReady. |
| status | [ConditionStatus](#flintlock-v1-ConditionStatus) |  | Status is the status of the condition. |
| reason | [string](#string) |  | Reason is a machine-readable reason for the status. |
| message | [string](#string) |  | Message is a human-readable detail. |
| last_transition | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | LastTransition is when the status last changed. |






<a name="flintlock-v1-MicroVMSpec"></a>

### MicroVMSpec
MicroVMSpec represents the specification for a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  | ID is the identifier of the microvm. If empty at creation time, an ID will be automatically generated. |
| namespace | [string](#string) |  | Namespace is the name of the namespace the microvm belongs to. |
| labels | [MicroVMSpec.LabelsEntry](#flintlock-v1-MicroVMSpec-LabelsEntry) | repeated | Labels allows you to include extra data for the microvms. |
| vcpu | [int32](#int32) |  | VCPU specifies how many vcpus the machine will be allocated. |
| memory_in_mb | [int32](#int32) |  | MemoryInMb is the amount of memory in megabytes that the machine will be allocated. |
| kernel | [Kernel](#flintlock-v1-Kernel) |  | Kernel is the details of the kernel to use. |
| initrd | [Initrd](#flintlock-v1-Initrd) | optional | Initrd is the optional details of the initial ramdisk. |
| root_volume | [Volume](#flintlock-v1-Volume) |  | RootVolume specifies the root volume mount for the microvm. |
| additional_volumes | [Volume](#flintlock-v1-Volume) | repeated | AdditionalVolumes specifies the volumes to be attached to the microvm. |
| interfaces | [NetworkInterface](#flintlock-v1-NetworkInterface) | repeated | Interfaces specifies the network interfaces to be attached to the microvm. Device names on the guest machine are determined by the order defined in the list starting from eth1, eth2, ..., ethN. |
| metadata | [MicroVMSpec.MetadataEntry](#flintlock-v1-MicroVMSpec-MetadataEntry) | repeated | Metadata allows you to specify data to be added to the metadata service. The key is the name of the metadata item and the value is the base64 encoded contents of the metadata. |
| created_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | CreatedAt indicates the time the microvm was created at. |
| updated_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | UpdatedAt indicates the time the microvm was last updated. |
| deleted_at | [google.protobuf.Timestamp](#google-protobuf-Timestamp) |  | DeletedAt indicates the time the microvm was marked as deleted. |
| uid | [string](#string) | optional | UID is a globally unique identifier of the microvm. |
| provider | [string](#string) | optional | Provider allows you to specify the name of the microvm provider to use. If this isn't supplied then the default provider will be used. |
| allow_guest_agent | [bool](#bool) |  | AllowGuestAgent, when true, attaches a vsock device to the microvm so the in-guest guest-agent (https://github.com/liquidmetal-dev/guest-agent) can communicate with the host. |
| cpu_config | [CPUConfig](#flintlock-v1-CPUConfig) | optional | CPUConfig allows you to customise the CPU features presented to the guest. Support and semantics vary by provider. |
| balloon | [Balloon](#flintlock-v1-Balloon) | optional | Balloon, when set, attaches a memory balloon device to the microvm. The balloon starts empty and deflates when the guest runs out of memory. |






<a name="flintlock-v1-MicroVMSpec-LabelsEntry"></a>

### MicroVMSpec.LabelsEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-v1-MicroVMSpec-MetadataEntry"></a>

### MicroVMSpec.MetadataEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [string](#string) |  |  |






<a name="flintlock-v1-MicroVMStatus"></a>

### MicroVMStatus
MicroVMStatus contains the runtime status of the microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| state | [MicroVMState](#flintlock-v1-MicroVMState) |  | State stores information about the last known state of the vm and the spec. |
| volumes | [MicroVMStatus.VolumesEntry](#flintlock-v1-MicroVMStatus-VolumesEntry) | repeated | Volumes holds the status of the volumes. |
| kernel_mount | [Mount](#flintlock-v1-Mount) |  | KernelMount holds the status of the kernel mount point. |
| initrd_mount | [Mount](#flintlock-v1-Mount) |  | InitrdMount holds the status of the initrd mount point. |
| network_interfaces | [MicroVMStatus.NetworkInterfacesEntry](#flintlock-v1-MicroVMStatus-NetworkInterfacesEntry) | repeated | NetworkInterfaces holds the status of the network interfaces. |
| retry | [int32](#int32) |  | Retry is a counter of how many times reconciliation was retried. |
| vsock_path | [string](#string) |  | VsockPath is the host unix-domain socket path for the guest-agent vsock device. Empty unless allow_guest_agent is set on the spec. Use with the vsock-connect host helper. |
| conditions | [MicroVMCondition](#flintlock-v1-MicroVMCondition) | repeated | Conditions are observed facts about the microvm, for example VMMRunning and GuestAgentReady. |






<a name="flintlock-v1-MicroVMStatus-NetworkInterfacesEntry"></a>

### MicroVMStatus.NetworkInterfacesEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [NetworkInterfaceStatus](#flintlock-v1-NetworkInterfaceStatus) |  |  |






<a name="flintlock-v1-MicroVMStatus-VolumesEntry"></a>

### MicroVMStatus.VolumesEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [VolumeStatus](#flintlock-v1-VolumeStatus) |  |  |






<a name="flintlock-v1-Mount"></a>

### Mount
Mount represents a volume mount point.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| type | [MountType](#flintlock-v1-MountType) |  | Type specifies the type of the mount (e.g. device or directory). |
| source | [string](#string) |  | Source is the location of the mounted volume. |






<a name="flintlock-v1-NetworkInterface"></a>

### NetworkInterface
NetworkInterface configures a network interface attached to a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| device_id | [string](#string) |  | DeviceID is the ID of the interface. If guest_mac is not set, this value is also used to match the interface by name inside the guest, so it effectively becomes the guest interface name. Do not set this to `eth0`: Firecracker reserves that name for its own use, which causes a misleading network-interfaces error when creating the microvm. Use a different device_id (e.g. `eth1`) or set guest_mac to match by MAC address instead. |
| type | [NetworkInterfaceType](#flintlock-v1-NetworkInterfaceType) |  | Type specifies the type of network interface to create for use by the guest. Must be NETWORK_INTERFACE_TYPE_TAP or NETWORK_INTERFACE_TYPE_MACVTAP; NETWORK_INTERFACE_TYPE_UNSPECIFIED is rejected. |
| guest_mac | [string](#string) | optional | GuestMAC allows specifying a specific MAC address to use for the interface. If not supplied an autogenerated MAC address will be used. The MAC address AA:FF:00:00:00:01 is reserved for the metadata interface (eth0) and must not be used. |
| address | [StaticAddress](#flintlock-v1-StaticAddress) | optional | Address is an optional static IP address to manually assign to this interface. If not supplied then DHCP will be used. |
| overrides | [NetworkOverrides](#flintlock-v1-NetworkOverrides) | optional | Overrides is optional overrides applicable for network configuration. |






<a name="flintlock-v1-NetworkInterfaceStatus"></a>

### NetworkInterfaceStatus
NetworkInterfaceStatus contains the host network interface status for a microvm interface.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| host_device_name | [string](#string) |  | HostDeviceName is the name of the network interface used from the host. This will be a tuntap or macvtap interface. |
| index | [int32](#int32) |  | Index is the index of the network interface on the host. |
| mac_address | [string](#string) |  | MACAddress is the MAC address of the host interface. |






<a name="flintlock-v1-NetworkOverrides"></a>

### NetworkOverrides
NetworkOverrides represents override values for a network interface.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| bridge_name | [string](#string) | optional | BridgeName is the name of the Linux bridge to attach TAP devices to. This overrides any value set at the overall flintlock level. |






<a name="flintlock-v1-PauseMicroVMRequest"></a>

### PauseMicroVMRequest
PauseMicroVMRequest pauses a running microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  |  |






<a name="flintlock-v1-PauseMicroVMResponse"></a>

### PauseMicroVMResponse
PauseMicroVMResponse is returned when a microvm is paused.






<a name="flintlock-v1-ResumeMicroVMRequest"></a>

### ResumeMicroVMRequest
ResumeMicroVMRequest resumes a paused microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  |  |






<a name="flintlock-v1-ResumeMicroVMResponse"></a>

### ResumeMicroVMResponse
ResumeMicroVMResponse is returned when a microvm is resumed.






<a name="flintlock-v1-ServerInfoRequest"></a>

### ServerInfoRequest
ServerInfoRequest requests runtime information from flintlockd.






<a name="flintlock-v1-ServerInfoResponse"></a>

### ServerInfoResponse
ServerInfoResponse contains runtime information about flintlockd.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| version | [VersionInfo](#flintlock-v1-VersionInfo) |  |  |
| uptime | [google.protobuf.Duration](#google-protobuf-Duration) |  |  |
| exec | [GuestAgentServiceInfo](#flintlock-v1-GuestAgentServiceInfo) |  |  |
| ssh_proxy | [GuestAgentServiceInfo](#flintlock-v1-GuestAgentServiceInfo) |  |  |






<a name="flintlock-v1-StaticAddress"></a>

### StaticAddress
StaticAddress represents a static IPv4 or IPv6 address.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| address | [string](#string) |  | Address is the static IP address (IPv4 or IPv6) to assign to this interface. Must be CIDR notation. |
| gateway | [string](#string) | optional | Gateway is used to optionally set the default gateway for IPv4 or IPv6. |
| nameservers | [string](#string) | repeated | Nameservers allows you to optionally specify nameservers for the interface. |






<a name="flintlock-v1-VersionInfo"></a>

### VersionInfo
VersionInfo contains build version details for flintlockd.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| version | [string](#string) |  |  |
| build_date | [string](#string) |  |  |
| commit_hash | [string](#string) |  |  |






<a name="flintlock-v1-Volume"></a>

### Volume
Volume represents the configuration for a volume to be attached to a microvm.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| id | [string](#string) |  | ID is the unique identifier of the volume. |
| is_read_only | [bool](#bool) |  | IsReadOnly specifies that the volume is to be mounted readonly. It is not supported for a virtiofs volume, and a spec that sets it for one is rejected. |
| mount_point | [string](#string) | optional | MountPoint allows you to optionally specify a mount point for the volume. This only applies to additional volumes and it will use cloud-init to mount the volumes. A virtiofs volume is mounted by its tag with the virtiofs filesystem type, which the guest kernel has to support. |
| source | [VolumeSource](#flintlock-v1-VolumeSource) |  | Source is where the volume will be sourced from. |
| partition_id | [string](#string) | optional | PartitionID is the uuid of the boot partition. |
| size_in_mb | [int32](#int32) | optional | SizeInMb is the size to resize this volume to. In overlay mode it is the size of the writable disk, and the minimum is 64 MB. |
| mode | [VolumeMode](#flintlock-v1-VolumeMode) |  | Mode selects how the volume is provisioned. The default is VOLUME_MODE_FULL. Only the root volume can use VOLUME_MODE_OVERLAY, and a read-only root cannot use it. |






<a name="flintlock-v1-VolumeSource"></a>

### VolumeSource
VolumeSource is the source of a volume.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| container_source | [string](#string) | optional | ContainerSource specifies an OCI container image as the source of a volume. |
| virtiofs_source | [string](#string) | optional | VirtiofsSource specifies a host directory path shared via virtiofs. |






<a name="flintlock-v1-VolumeStatus"></a>

### VolumeStatus
VolumeStatus contains the runtime mount status of a volume.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| mount | [Mount](#flintlock-v1-Mount) |  | Mount represents a volume mount point. In overlay mode it is the writable disk. |
| base_mount | [Mount](#flintlock-v1-Mount) |  | BaseMount represents the mount point of the read-only base in overlay mode. It is unset in full mode. |
| base_digest | [string](#string) |  | BaseDigest is the sha256 digest of the base in overlay mode. It is empty in full mode. |





 <!-- end messages -->


<a name="flintlock-v1-ConditionStatus"></a>

### ConditionStatus
ConditionStatus is the truth value of an observed condition on a microvm.

| Name | Number | Description |
| ---- | ------ | ----------- |
| CONDITION_STATUS_UNSPECIFIED | 0 | CONDITION_STATUS_UNSPECIFIED indicates the status is not set. |
| CONDITION_STATUS_UNKNOWN | 1 | CONDITION_STATUS_UNKNOWN indicates the condition could not be determined. |
| CONDITION_STATUS_TRUE | 2 | CONDITION_STATUS_TRUE indicates the condition holds. |
| CONDITION_STATUS_FALSE | 3 | CONDITION_STATUS_FALSE indicates the condition does not hold. |



<a name="flintlock-v1-MicroVMState"></a>

### MicroVMState
MicroVMState is the runtime lifecycle state of a microvm.

| Name | Number | Description |
| ---- | ------ | ----------- |
| MICRO_VM_STATE_UNSPECIFIED | 0 | MICRO_VM_STATE_UNSPECIFIED indicates the state is not set. |
| MICRO_VM_STATE_PENDING | 1 | MICRO_VM_STATE_PENDING is a microvm awaiting creation. |
| MICRO_VM_STATE_CREATED | 2 | MICRO_VM_STATE_CREATED is a created and running microvm. |
| MICRO_VM_STATE_FAILED | 3 | MICRO_VM_STATE_FAILED is a microvm that failed reconciliation. |
| MICRO_VM_STATE_DELETING | 4 | MICRO_VM_STATE_DELETING is a microvm being deleted. |
| MICRO_VM_STATE_PAUSED | 5 | MICRO_VM_STATE_PAUSED is a microvm whose vCPUs PauseMicroVM paused. |



<a name="flintlock-v1-MountType"></a>

### MountType
MountType specifies the type of a host mount point.

| Name | Number | Description |
| ---- | ------ | ----------- |
| MOUNT_TYPE_UNSPECIFIED | 0 | MOUNT_TYPE_UNSPECIFIED indicates the mount type is not set. |
| MOUNT_TYPE_DEV | 1 | MOUNT_TYPE_DEV is a block device. |
| MOUNT_TYPE_HOSTPATH | 2 | MOUNT_TYPE_HOSTPATH is a directory on the host. |
| MOUNT_TYPE_FILE | 3 | MOUNT_TYPE_FILE is a file on the host, such as a disk image. |



<a name="flintlock-v1-NetworkInterfaceType"></a>

### NetworkInterfaceType
NetworkInterfaceType specifies the host network interface type for a microvm interface.

| Name | Number | Description |
| ---- | ------ | ----------- |
| NETWORK_INTERFACE_TYPE_UNSPECIFIED | 0 | NETWORK_INTERFACE_TYPE_UNSPECIFIED indicates the interface type is not set and is rejected. |
| NETWORK_INTERFACE_TYPE_MACVTAP | 1 | NETWORK_INTERFACE_TYPE_MACVTAP represents a macvtap network interface. |
| NETWORK_INTERFACE_TYPE_TAP | 2 | NETWORK_INTERFACE_TYPE_TAP represents a tap network interface. |



<a name="flintlock-v1-VolumeMode"></a>

### VolumeMode
VolumeMode selects how a volume is provisioned.

| Name | Number | Description |
| ---- | ------ | ----------- |
| VOLUME_MODE_UNSPECIFIED | 0 | VOLUME_MODE_UNSPECIFIED defaults to VOLUME_MODE_FULL. |
| VOLUME_MODE_FULL | 1 | VOLUME_MODE_FULL provisions the volume as a full copy of the image in a containerd snapshot. |
| VOLUME_MODE_OVERLAY | 2 | VOLUME_MODE_OVERLAY provisions the volume as a shared read-only base built from the image, plus a writable disk for the microvm. The guest's init joins them with overlayfs. |


 <!-- end enums -->

 <!-- end HasExtensions -->


<a name="flintlock-v1-MicroVMService"></a>

### MicroVMService
MicroVMService provides operations to create and manage the lifecycle of microvms.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateMicroVM | [CreateMicroVMRequest](#flintlock-v1-CreateMicroVMRequest) | [CreateMicroVMResponse](#flintlock-v1-CreateMicroVMResponse) | CreateMicroVM creates a new microvm from a spec or restores one from a snapshot. |
| DeleteMicroVM | [DeleteMicroVMRequest](#flintlock-v1-DeleteMicroVMRequest) | [DeleteMicroVMResponse](#flintlock-v1-DeleteMicroVMResponse) | DeleteMicroVM marks a microvm for deletion. |
| PauseMicroVM | [PauseMicroVMRequest](#flintlock-v1-PauseMicroVMRequest) | [PauseMicroVMResponse](#flintlock-v1-PauseMicroVMResponse) | PauseMicroVM pauses the vCPUs of a running microvm. The microvm keeps its memory and its devices. It stays paused until ResumeMicroVM, also when flintlockd restarts. Pausing a paused microvm succeeds. A microvm in another state fails with FAILED_PRECONDITION. |
| ResumeMicroVM | [ResumeMicroVMRequest](#flintlock-v1-ResumeMicroVMRequest) | [ResumeMicroVMResponse](#flintlock-v1-ResumeMicroVMResponse) | ResumeMicroVM resumes a paused microvm. Resuming a running microvm succeeds. A microvm in another state fails with FAILED_PRECONDITION. |
| GetMicroVM | [GetMicroVMRequest](#flintlock-v1-GetMicroVMRequest) | [GetMicroVMResponse](#flintlock-v1-GetMicroVMResponse) | GetMicroVM returns a microvm by UID. |
| ListMicroVMs | [ListMicroVMsRequest](#flintlock-v1-ListMicroVMsRequest) | [ListMicroVMsResponse](#flintlock-v1-ListMicroVMsResponse) | ListMicroVMs returns all microvms matching the request filters. |
| ListMicroVMsStream | [ListMicroVMsStreamRequest](#flintlock-v1-ListMicroVMsStreamRequest) | [ListMicroVMsStreamResponse](#flintlock-v1-ListMicroVMsStreamResponse) stream | ListMicroVMsStream streams all microvms matching the request filters. |
| ServerInfo | [ServerInfoRequest](#flintlock-v1-ServerInfoRequest) | [ServerInfoResponse](#flintlock-v1-ServerInfoResponse) | ServerInfo returns runtime information about the flintlockd server. |

 <!-- end services -->



<a name="flintlock_v1_sshproxy-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## flintlock/v1/sshproxy.proto



<a name="flintlock-v1-SSHProxyRequest"></a>

### SSHProxyRequest
SSHProxyRequest is one message in the client->server stream. The first
message on a stream must carry uid; all following messages carry data
bytes to forward toward the guest's sshd.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  | uid is the microvm identifier, as used by MicroVMService.GetMicroVM/DeleteMicroVM. |
| data | [bytes](#bytes) |  |  |






<a name="flintlock-v1-SSHProxyResponse"></a>

### SSHProxyResponse
SSHProxyResponse carries raw bytes received from the guest's sshd.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| data | [bytes](#bytes) |  |  |





 <!-- end messages -->

 <!-- end enums -->

 <!-- end HasExtensions -->


<a name="flintlock-v1-MicroVMSSHProxyService"></a>

### MicroVMSSHProxyService
MicroVMSSHProxyService tunnels a raw byte stream to a microvm's guest-agent ssh
port, which itself proxies straight to the guest's local sshd - the agent
performs no authentication of its own; sshd owns auth, PTY and SFTP. It
requires the target microvm to have been created with allow_guest_agent set,
to be in the MICRO_VM_STATE_CREATED state, and for the server to have been
started with ssh proxying enabled.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| SSHProxy | [SSHProxyRequest](#flintlock-v1-SSHProxyRequest) stream | [SSHProxyResponse](#flintlock-v1-SSHProxyResponse) stream | SSHProxy opens a bidirectional raw byte stream to the microvm's guest-agent ssh port. |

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

