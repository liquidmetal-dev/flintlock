package v1alpha1

import (
	"fmt"

	"github.com/sirupsen/logrus"

	"github.com/liquidmetal-dev/flintlock/api/types"
	grpccommon "github.com/liquidmetal-dev/flintlock/infrastructure/grpc"
)

func sanitizeMicroVMImageReferences(logger *logrus.Entry, spec *types.MicroVMSpec) {
	if spec == nil {
		return
	}

	if spec.Kernel != nil {
		sanitizedValue, changed := grpccommon.CleanContainerImageReference(spec.Kernel.Image)
		if changed {
			grpccommon.LogSanitizedField(logger, "kernel.image", spec.Kernel.Image, sanitizedValue)
			spec.Kernel.Image = sanitizedValue
		}
	}

	if spec.Initrd != nil {
		sanitizedValue, changed := grpccommon.CleanContainerImageReference(spec.Initrd.Image)
		if changed {
			grpccommon.LogSanitizedField(logger, "initrd.image", spec.Initrd.Image, sanitizedValue)
			spec.Initrd.Image = sanitizedValue
		}
	}

	sanitizeVolumeImage(logger, "rootVolume", spec.RootVolume)

	for index, volume := range spec.AdditionalVolumes {
		fieldName := fmt.Sprintf("additionalVolumes[%d]", index)
		sanitizeVolumeImage(logger, fieldName, volume)
	}
}

func sanitizeVolumeImage(logger *logrus.Entry, fieldName string, volume *types.Volume) {
	if volume == nil || volume.Source == nil || volume.Source.ContainerSource == nil {
		return
	}

	originalValue := *volume.Source.ContainerSource
	sanitizedValue, changed := grpccommon.CleanContainerImageReference(originalValue)
	if !changed {
		return
	}

	grpccommon.LogSanitizedField(logger, fieldName+".containerSource", originalValue, sanitizedValue)
	volume.Source.ContainerSource = &sanitizedValue
}
