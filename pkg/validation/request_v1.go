package validation

import (
	flintlockv1 "github.com/liquidmetal-dev/flintlock/api/flintlock/v1"
)

// ValidateCreateMicroVMRequestV1 checks that a flintlock.v1 create request has either a
// microvm spec or a snapshot source, and that a snapshot source is complete. The microvm
// spec itself is validated after it is converted to the model.
func ValidateCreateMicroVMRequestV1(req *flintlockv1.CreateMicroVMRequest) error {
	if req == nil {
		return ErrCreateRequestRequired
	}

	switch s := req.GetSource().(type) {
	case *flintlockv1.CreateMicroVMRequest_Microvm:
		if s.Microvm == nil {
			return ErrMicroVMOrSnapshotSource
		}

		return nil
	case *flintlockv1.CreateMicroVMRequest_SnapshotSource:
		if s.SnapshotSource == nil {
			return ErrMicroVMOrSnapshotSource
		}

		return validateSnapshotSourceV1(s.SnapshotSource)
	default:
		return ErrMicroVMOrSnapshotSource
	}
}

func validateSnapshotSourceV1(source *flintlockv1.SnapshotSource) error {
	if source.GetName() == "" {
		return ErrSnapshotSourceNameRequired
	}

	if source.GetSnapshot() == nil {
		return ErrSnapshotSourceRefRequired
	}

	if err := ValidateSnapshotRefV1(source.GetSnapshot()); err != nil {
		return err
	}

	if source.GetUid() != "" {
		if err := ValidateMicroVMUID(source.GetUid()); err != nil {
			return err
		}
	}

	if _, ok := flintlockv1.MemoryMode_name[int32(source.GetMemoryMode())]; !ok {
		return ErrSnapshotMemoryModeUnknown
	}

	for _, override := range source.GetNetworkOverrides() {
		if override.GetGuestDeviceName() == "" || override.GetHostDeviceName() == "" {
			return ErrSnapshotNetworkOverrideName
		}

		if err := ValidateHostDeviceName(override.GetHostDeviceName()); err != nil {
			return err
		}
	}

	return nil
}

// ValidateSnapshotRefV1 checks that a flintlock.v1 snapshot reference has a uid,
// or a name and a namespace.
func ValidateSnapshotRefV1(ref *flintlockv1.SnapshotRef) error {
	switch r := ref.GetRef().(type) {
	case *flintlockv1.SnapshotRef_Uid:
		if r.Uid != "" {
			return nil
		}
	case *flintlockv1.SnapshotRef_Named:
		if r.Named.GetName() != "" && r.Named.GetNamespace() != "" {
			return nil
		}
	}

	return ErrSnapshotRefInvalid
}

// ValidateCreateSnapshotRequestV1 checks that a flintlock.v1 create snapshot request
// names its source microvm. When name is set, it must not be empty.
func ValidateCreateSnapshotRequestV1(req *flintlockv1.CreateSnapshotRequest) error {
	if req == nil {
		return ErrCreateSnapshotRequired
	}

	if req.GetSourceUid() == "" {
		return ErrSnapshotSourceUIDRequired
	}

	if req.Name != nil && req.GetName() == "" {
		return ErrSnapshotNameEmpty
	}

	if _, ok := flintlockv1.SnapshotAfter_name[int32(req.GetAfter())]; !ok {
		return ErrSnapshotAfterUnknown
	}

	return nil
}
