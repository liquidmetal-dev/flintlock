---
title: microvm.services.api.v1alpha1
editURL: https://github.com/liquidmetal-dev/flintlock/edit/main/api/services/microvm/v1alpha1/microvms.proto
---
<a name="top"></a>

## Table of Contents

- [services/microvm/v1alpha1/microvms.proto](#services_microvm_v1alpha1_microvms-proto)
    - [CreateMicroVMRequest](#microvm-services-api-v1alpha1-CreateMicroVMRequest)
    - [CreateMicroVMRequest.MetadataEntry](#microvm-services-api-v1alpha1-CreateMicroVMRequest-MetadataEntry)
    - [CreateMicroVMResponse](#microvm-services-api-v1alpha1-CreateMicroVMResponse)
    - [DeleteMicroVMRequest](#microvm-services-api-v1alpha1-DeleteMicroVMRequest)
    - [GetMicroVMRequest](#microvm-services-api-v1alpha1-GetMicroVMRequest)
    - [GetMicroVMResponse](#microvm-services-api-v1alpha1-GetMicroVMResponse)
    - [GuestAgentServiceInfo](#microvm-services-api-v1alpha1-GuestAgentServiceInfo)
    - [ListMessage](#microvm-services-api-v1alpha1-ListMessage)
    - [ListMicroVMsRequest](#microvm-services-api-v1alpha1-ListMicroVMsRequest)
    - [ListMicroVMsResponse](#microvm-services-api-v1alpha1-ListMicroVMsResponse)
    - [PauseMicroVMRequest](#microvm-services-api-v1alpha1-PauseMicroVMRequest)
    - [ResumeMicroVMRequest](#microvm-services-api-v1alpha1-ResumeMicroVMRequest)
    - [ServerInfoResponse](#microvm-services-api-v1alpha1-ServerInfoResponse)
    - [VersionInfo](#microvm-services-api-v1alpha1-VersionInfo)
  
    - [MicroVM](#microvm-services-api-v1alpha1-MicroVM)
  
- [Scalar Value Types](#scalar-value-types)



<a name="services_microvm_v1alpha1_microvms-proto"></a>
<p align="right"><a href="#top">Top</a></p>

## services/microvm/v1alpha1/microvms.proto
Deprecated: Use flintlock.v1 (api/flintlock/v1/microvm.proto) instead.
This API is frozen and will be removed in v1.0.0 (#1468).


<a name="microvm-services-api-v1alpha1-CreateMicroVMRequest"></a>

### CreateMicroVMRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| microvm | [flintlock.types.MicroVMSpec](#flintlock-types-MicroVMSpec) |  | Microvm is the specification of the microvm to create. Exactly one of microvm and snapshot_source must be set. |
| metadata | [CreateMicroVMRequest.MetadataEntry](#microvm-services-api-v1alpha1-CreateMicroVMRequest-MetadataEntry) | repeated |  |
| snapshot_source | [flintlock.types.SnapshotSource](#flintlock-types-SnapshotSource) |  | SnapshotSource restores the microvm from a snapshot. Exactly one of microvm and snapshot_source must be set. |






<a name="microvm-services-api-v1alpha1-CreateMicroVMRequest-MetadataEntry"></a>

### CreateMicroVMRequest.MetadataEntry



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| key | [string](#string) |  |  |
| value | [google.protobuf.Any](#google-protobuf-Any) |  |  |






<a name="microvm-services-api-v1alpha1-CreateMicroVMResponse"></a>

### CreateMicroVMResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| microvm | [flintlock.types.MicroVM](#flintlock-types-MicroVM) |  |  |






<a name="microvm-services-api-v1alpha1-DeleteMicroVMRequest"></a>

### DeleteMicroVMRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  |  |






<a name="microvm-services-api-v1alpha1-GetMicroVMRequest"></a>

### GetMicroVMRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  |  |






<a name="microvm-services-api-v1alpha1-GetMicroVMResponse"></a>

### GetMicroVMResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| microvm | [flintlock.types.MicroVM](#flintlock-types-MicroVM) |  |  |






<a name="microvm-services-api-v1alpha1-GuestAgentServiceInfo"></a>

### GuestAgentServiceInfo
GuestAgentServiceInfo describes an optional gRPC service that shares the
main API listener. address is only populated when enabled is true.


| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| enabled | [bool](#bool) |  |  |
| address | [string](#string) |  |  |






<a name="microvm-services-api-v1alpha1-ListMessage"></a>

### ListMessage



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| microvm | [flintlock.types.MicroVM](#flintlock-types-MicroVM) |  |  |






<a name="microvm-services-api-v1alpha1-ListMicroVMsRequest"></a>

### ListMicroVMsRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| namespace | [string](#string) |  |  |
| name | [string](#string) | optional |  |






<a name="microvm-services-api-v1alpha1-ListMicroVMsResponse"></a>

### ListMicroVMsResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| microvm | [flintlock.types.MicroVM](#flintlock-types-MicroVM) | repeated |  |






<a name="microvm-services-api-v1alpha1-PauseMicroVMRequest"></a>

### PauseMicroVMRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  |  |






<a name="microvm-services-api-v1alpha1-ResumeMicroVMRequest"></a>

### ResumeMicroVMRequest



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| uid | [string](#string) |  |  |






<a name="microvm-services-api-v1alpha1-ServerInfoResponse"></a>

### ServerInfoResponse



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| version | [VersionInfo](#microvm-services-api-v1alpha1-VersionInfo) |  |  |
| uptime | [google.protobuf.Duration](#google-protobuf-Duration) |  |  |
| exec | [GuestAgentServiceInfo](#microvm-services-api-v1alpha1-GuestAgentServiceInfo) |  |  |
| ssh_proxy | [GuestAgentServiceInfo](#microvm-services-api-v1alpha1-GuestAgentServiceInfo) |  |  |






<a name="microvm-services-api-v1alpha1-VersionInfo"></a>

### VersionInfo



| Field | Type | Label | Description |
| ----- | ---- | ----- | ----------- |
| version | [string](#string) |  |  |
| build_date | [string](#string) |  |  |
| commit_hash | [string](#string) |  |  |





 <!-- end messages -->

 <!-- end enums -->

 <!-- end HasExtensions -->


<a name="microvm-services-api-v1alpha1-MicroVM"></a>

### MicroVM
MicroVM providers a service to create and manage the lifecycle of microvms.

| Method Name | Request Type | Response Type | Description |
| ----------- | ------------ | ------------- | ------------|
| CreateMicroVM | [CreateMicroVMRequest](#microvm-services-api-v1alpha1-CreateMicroVMRequest) | [CreateMicroVMResponse](#microvm-services-api-v1alpha1-CreateMicroVMResponse) |  |
| DeleteMicroVM | [DeleteMicroVMRequest](#microvm-services-api-v1alpha1-DeleteMicroVMRequest) | [.google.protobuf.Empty](#google-protobuf-Empty) |  |
| PauseMicroVM | [PauseMicroVMRequest](#microvm-services-api-v1alpha1-PauseMicroVMRequest) | [.google.protobuf.Empty](#google-protobuf-Empty) | PauseMicroVM pauses the vCPUs of a running microvm. The microvm keeps its memory and its devices. It stays paused until ResumeMicroVM, also when flintlockd restarts. Pausing a paused microvm succeeds. A microvm in another state fails with FAILED_PRECONDITION. |
| ResumeMicroVM | [ResumeMicroVMRequest](#microvm-services-api-v1alpha1-ResumeMicroVMRequest) | [.google.protobuf.Empty](#google-protobuf-Empty) | ResumeMicroVM resumes a paused microvm. Resuming a running microvm succeeds. A microvm in another state fails with FAILED_PRECONDITION. |
| GetMicroVM | [GetMicroVMRequest](#microvm-services-api-v1alpha1-GetMicroVMRequest) | [GetMicroVMResponse](#microvm-services-api-v1alpha1-GetMicroVMResponse) |  |
| ListMicroVMs | [ListMicroVMsRequest](#microvm-services-api-v1alpha1-ListMicroVMsRequest) | [ListMicroVMsResponse](#microvm-services-api-v1alpha1-ListMicroVMsResponse) |  |
| ListMicroVMsStream | [ListMicroVMsRequest](#microvm-services-api-v1alpha1-ListMicroVMsRequest) | [ListMessage](#microvm-services-api-v1alpha1-ListMessage) stream |  |
| ServerInfo | [.google.protobuf.Empty](#google-protobuf-Empty) | [ServerInfoResponse](#microvm-services-api-v1alpha1-ServerInfoResponse) |  |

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

