package validation

import (
	"errors"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/liquidmetal-dev/flintlock/core/models"
	. "github.com/onsi/gomega"
)

func TestValidation_Valid(t *testing.T) {
	RegisterTestingT(t)
	val := NewValidator()

	err := val.ValidateStruct(basicMicroVM)

	Expect(err).NotTo(HaveOccurred())
}

func TestValidation_ReservedMetadataMAC(t *testing.T) {
	tt := []struct {
		name                  string
		deviceName            string
		guestMAC              string
		allowMetadataRequests bool
		valid                 bool
	}{
		{
			name:                  "metadata interface with reserved MAC is valid",
			deviceName:            models.MetadataInterfaceName,
			guestMAC:              models.MetadataInterfaceMAC,
			allowMetadataRequests: true,
			valid:                 true,
		},
		{
			name:                  "caller-supplied eth0 with reserved MAC is rejected",
			deviceName:            models.MetadataInterfaceName,
			guestMAC:              models.MetadataInterfaceMAC,
			allowMetadataRequests: false,
			valid:                 false,
		},
		{
			name:                  "non-eth0 interface with allow metadata and reserved MAC is rejected",
			deviceName:            "eth1",
			guestMAC:              models.MetadataInterfaceMAC,
			allowMetadataRequests: true,
			valid:                 false,
		},
		{
			name:       "lowercase reserved MAC is rejected",
			deviceName: "eth1",
			guestMAC:   "aa:ff:00:00:00:01",
			valid:      false,
		},
		{
			name:       "uppercase reserved MAC is rejected",
			deviceName: "eth1",
			guestMAC:   "AA:FF:00:00:00:01",
			valid:      false,
		},
		{
			name:       "hyphenated reserved MAC is rejected",
			deviceName: "eth1",
			guestMAC:   "aa-ff-00-00-00-01",
			valid:      false,
		},
		{
			name:       "dot-separated reserved MAC is rejected",
			deviceName: "eth1",
			guestMAC:   "aaff.0000.0001",
			valid:      false,
		},
		{
			name:       "non-reserved MAC is valid",
			deviceName: "eth1",
			guestMAC:   "F5:C3:19:56:01:F4",
			valid:      true,
		},
		{
			name:       "empty MAC is valid",
			deviceName: "eth1",
			guestMAC:   "",
			valid:      true,
		},
	}

	val := NewValidator()

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			vm := basicMicroVM
			vm.Spec.NetworkInterfaces = []models.NetworkInterface{
				{
					GuestDeviceName:       tc.deviceName,
					GuestMAC:              tc.guestMAC,
					AllowMetadataRequests: tc.allowMetadataRequests,
					Type:                  models.IfaceTypeTap,
				},
			}

			err := val.ValidateStruct(vm)
			if tc.valid {
				Expect(err).NotTo(HaveOccurred())

				return
			}

			Expect(err).To(HaveOccurred())

			var valErrors validator.ValidationErrors
			Expect(errors.As(err, &valErrors)).To(BeTrue())
			Expect(valErrors).To(HaveLen(1))
			Expect(valErrors[0].Tag()).To(Equal("notReservedMAC"))
		})
	}
}

func TestValidation_MemoryMinimum(t *testing.T) {
	RegisterTestingT(t)
	val := NewValidator()

	vm := basicMicroVM
	vm.Spec.MemoryInMb = 128
	Expect(val.ValidateStruct(vm)).To(Succeed())

	vm.Spec.MemoryInMb = 127
	err := val.ValidateStruct(vm)
	Expect(err).To(HaveOccurred())

	var valErrors validator.ValidationErrors
	Expect(errors.As(err, &valErrors)).To(BeTrue())
	Expect(valErrors).To(HaveLen(1))
	Expect(valErrors[0].Tag()).To(Equal("gte"))
	Expect(valErrors[0].Field()).To(Equal("MemoryInMb"))
}

func TestValidation_Valid_CPUConfig(t *testing.T) {
	RegisterTestingT(t)
	val := NewValidator()

	vm := basicMicroVM
	vm.Spec.CPUConfig = &models.CPUConfig{
		FeaturesToEnable:         []string{"amx"},
		KVMCapabilitiesToDisable: []string{"56"},
	}

	err := val.ValidateStruct(vm)

	Expect(err).NotTo(HaveOccurred())
}

func TestValidation_ImageFilePath(t *testing.T) {
	tt := []struct {
		name     string
		filename string
		valid    bool
	}{
		{name: "plain filename", filename: "vmlinux", valid: true},
		{name: "nested filename", filename: "boot/vmlinux", valid: true},
		{name: "nested with inner parent ref", filename: "boot/../vmlinux", valid: true},
		{name: "empty", filename: "", valid: false},
		{name: "absolute path", filename: "/etc/shadow", valid: false},
		{name: "parent traversal", filename: "../vmlinux", valid: false},
		{name: "deep parent traversal", filename: "../../../../root/target-file", valid: false},
		{name: "nested parent traversal", filename: "boot/../../vmlinux", valid: false},
		{name: "parent dir only", filename: "..", valid: false},
		{name: "nul byte", filename: "vmlinux\x00", valid: false},
	}

	val := NewValidator()

	for _, tc := range tt {
		t.Run("kernel "+tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			vm := basicMicroVM
			vm.Spec.Kernel.Filename = tc.filename

			assertImageFilePathResult(val.ValidateStruct(vm), tc.valid)
		})

		t.Run("initrd "+tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			vm := basicMicroVM
			vm.Spec.Initrd = &models.Initrd{
				Image:    "docker.io/richardcase/ubuntu-bionic-kernel:0.0.11",
				Filename: tc.filename,
			}

			assertImageFilePathResult(val.ValidateStruct(vm), tc.valid)
		})
	}
}

func assertImageFilePathResult(err error, valid bool) {
	if valid {
		Expect(err).NotTo(HaveOccurred())

		return
	}

	Expect(err).To(HaveOccurred())

	var valErrors validator.ValidationErrors

	Expect(errors.As(err, &valErrors)).To(BeTrue())
	Expect(valErrors).To(HaveLen(1))
	Expect(valErrors[0].Field()).To(Equal("Filename"))
}

func TestValidation_Invalid(t *testing.T) {
	invalidImageUri := basicMicroVM
	invalidImageUri.Spec.Kernel.Image = "://invalidImage@"

	invalidUnixTimestamp := basicMicroVM
	invalidUnixTimestamp.Spec.CreatedAt = time.Now().Add(1 * time.Hour).Unix()
	invalidUnixTimestamp.Spec.UpdatedAt = time.Now().Add(1 * time.Hour).Unix()
	invalidUnixTimestamp.Spec.DeletedAt = time.Now().Add(1 * time.Hour).Unix()

	invalidNetworkGuestDeviceName := basicMicroVM
	invalidNetworkGuestDeviceName.Spec.NetworkInterfaces = []models.NetworkInterface{
		{
			GuestDeviceName: "!eth0",
			GuestMAC:        "F5:C3:19:56:01:F4",
			StaticAddress: &models.StaticAddress{
				Address: "192.168.1.1/32",
			},
			Type: "macvtap",
		},
	}

	reservedGuestMAC := basicMicroVM
	reservedGuestMAC.Spec.NetworkInterfaces = []models.NetworkInterface{
		{
			GuestDeviceName: "eth1",
			GuestMAC:        "aa:ff:00:00:00:01",
			Type:            "tap",
		},
	}

	invalidVolumes := basicMicroVM
	invalidVolumes.Spec.RootVolume = models.Volume{}

	invalidKVMCapability := basicMicroVM
	invalidKVMCapability.Spec.CPUConfig = &models.CPUConfig{
		KVMCapabilitiesToDisable: []string{"!56"},
	}

	invalidFeatureToEnable := basicMicroVM
	invalidFeatureToEnable.Spec.CPUConfig = &models.CPUConfig{
		FeaturesToEnable: []string{"!56"},
	}

	tt := []struct {
		name      string
		numErrors int
		vmspec    models.MicroVM
	}{
		{
			name:      "nil spec should fail validation with 4 errors",
			numErrors: 4,
			vmspec:    models.MicroVM{},
		},
		{
			name:      "invalid image URI should fail validation",
			numErrors: 1,
			vmspec:    invalidImageUri,
		},
		{
			name:      "unix timestamps in future should fail validation",
			numErrors: 3,
			vmspec:    invalidUnixTimestamp,
		},
		{
			name:      "invalid guest device name should fail validation",
			numErrors: 1,
			vmspec:    invalidNetworkGuestDeviceName,
		},
		{
			name:      "guest mac reserved for the metadata interface should fail validation",
			numErrors: 1,
			vmspec:    reservedGuestMAC,
		},
		{
			name:      "should fail validation when there is no root volume",
			numErrors: 1,
			vmspec:    invalidVolumes,
		},
		{
			name:      "invalid kvm capability to disable should fail validation",
			numErrors: 1,
			vmspec:    invalidKVMCapability,
		},
		{
			name:      "feature to enable with ! prefix should fail validation",
			numErrors: 1,
			vmspec:    invalidFeatureToEnable,
		},
	}

	val := NewValidator()

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			err := val.ValidateStruct(tc.vmspec)
			Expect(err).To(HaveOccurred())

			var valErrors validator.ValidationErrors

			ok := errors.As(err, &valErrors)
			Expect(ok).Should(Equal(true))
			// validator.ValidationErrors is an alias for an array of validator.FieldError.
			Expect(len(valErrors)).Should(Equal(tc.numErrors))
		})
	}
}

func TestValidation_ReadOnlyVirtioFS(t *testing.T) {
	virtioFS := func(readOnly bool) models.Volume {
		return models.Volume{
			ID:         "shared",
			IsReadOnly: readOnly,
			Source: models.VolumeSource{
				VirtioFS: &models.VirtioFSVolumeSource{Path: "/shared"},
			},
		}
	}
	container := func(readOnly bool) models.Volume {
		return models.Volume{
			ID:         "data",
			IsReadOnly: readOnly,
			Source: models.VolumeSource{
				Container: &models.ContainerVolumeSource{Image: "docker.io/library/ubuntu:latest"},
			},
		}
	}

	tt := []struct {
		name           string
		rootIsReadOnly bool
		volumes        models.Volumes
		valid          bool
	}{
		{name: "read-only virtiofs volume", volumes: models.Volumes{virtioFS(true)}, valid: false},
		{name: "writable virtiofs volume", volumes: models.Volumes{virtioFS(false)}, valid: true},
		{name: "read-only container volume", volumes: models.Volumes{container(true)}, valid: true},
		{
			name:    "writable virtiofs volume and read-only container volume",
			volumes: models.Volumes{virtioFS(false), container(true)},
			valid:   true,
		},
		{name: "read-only root volume and no additional volumes", rootIsReadOnly: true, valid: true},
	}

	val := NewValidator()

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			vm := basicMicroVM
			vm.Spec.RootVolume.IsReadOnly = tc.rootIsReadOnly
			vm.Spec.AdditionalVolumes = tc.volumes

			err := val.ValidateStruct(vm)

			if tc.valid {
				Expect(err).NotTo(HaveOccurred())

				return
			}

			Expect(err).To(HaveOccurred())

			var valErrors validator.ValidationErrors

			Expect(errors.As(err, &valErrors)).To(BeTrue())
			Expect(valErrors).To(HaveLen(1))
			Expect(valErrors[0].Tag()).To(Equal("noReadOnlyVirtioFS"))
		})
	}
}

func TestValidation_DuplicateMountPoint(t *testing.T) {
	RegisterTestingT(t)

	volume := func(id string) models.Volume {
		return models.Volume{
			ID:         id,
			MountPoint: "/data",
			Source: models.VolumeSource{
				Container: &models.ContainerVolumeSource{Image: "docker.io/library/ubuntu:latest"},
			},
		}
	}

	vm := basicMicroVM
	vm.Spec.AdditionalVolumes = models.Volumes{volume("data1"), volume("data2")}

	err := NewValidator().ValidateStruct(vm)
	Expect(err).To(HaveOccurred())

	var valErrors validator.ValidationErrors

	Expect(errors.As(err, &valErrors)).To(BeTrue())
	Expect(valErrors).To(HaveLen(1))
	Expect(valErrors[0].Tag()).To(Equal("uniqueMountPoints"))
}

func TestValidation_RootMountPoint(t *testing.T) {
	RegisterTestingT(t)

	extraVolume := func(mountPoint string) models.Volume {
		return models.Volume{
			ID:         "extra",
			MountPoint: mountPoint,
			Source: models.VolumeSource{
				Container: &models.ContainerVolumeSource{Image: "docker.io/library/ubuntu:latest"},
			},
		}
	}

	tt := []struct {
		name        string
		rootMount   string
		extraMount  string
		valid       bool
		expectedTag string
	}{
		{name: "root without a mount point", valid: true},
		{name: "root mounted at slash", rootMount: "/", valid: true},
		{name: "root mounted elsewhere", rootMount: "/data", valid: false, expectedTag: "rootMountPoint"},
		{name: "additional volume at slash", extraMount: "/", valid: false, expectedTag: "noRootMountPoint"},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			vm := basicMicroVM
			vm.Spec.RootVolume.MountPoint = tc.rootMount
			if tc.extraMount != "" {
				vm.Spec.AdditionalVolumes = models.Volumes{extraVolume(tc.extraMount)}
			}

			err := NewValidator().ValidateStruct(vm)
			if tc.valid {
				Expect(err).ToNot(HaveOccurred())

				return
			}

			Expect(err).To(HaveOccurred())

			var valErrors validator.ValidationErrors

			Expect(errors.As(err, &valErrors)).To(BeTrue())
			Expect(valErrors).To(HaveLen(1))
			Expect(valErrors[0].Tag()).To(Equal(tc.expectedTag))
		})
	}
}

var basicMicroVM = models.MicroVM{
	Spec: models.MicroVMSpec{
		VCPU:       2,
		MemoryInMb: 2048,
		NetworkInterfaces: []models.NetworkInterface{
			{
				GuestDeviceName: "eth0",
				GuestMAC:        "F5:C3:19:56:01:F4",
				StaticAddress: &models.StaticAddress{
					Address: "192.168.1.1/32",
				},
				Type: "macvtap",
			},
		},
		CreatedAt: time.Now().Add(-100 * time.Second).Unix(),
		Kernel: models.Kernel{
			Image:    "docker.io/richardcase/ubuntu-bionic-kernel:0.0.11",
			Filename: "vmlinux",
		},
		RootVolume: models.Volume{
			ID: "my_root",
		},
		AdditionalVolumes: models.Volumes{
			{
				ID: "my-extra",
			},
		},
	},
}

func TestValidation_OverlayMode(t *testing.T) {
	tt := []struct {
		name              string
		rootMode          models.VolumeMode
		rootIsReadOnly    bool
		rootSize          int32
		additionalMode    models.VolumeMode
		kernelCmdLine     map[string]string
		valid             bool
		expectedTag       string
		expectedNumErrors int
	}{
		{name: "overlay root", rootMode: models.VolumeModeOverlay, valid: true},
		{name: "overlay root with the minimum size", rootMode: models.VolumeModeOverlay, rootSize: 64, valid: true},
		{name: "overlay root with a larger size", rootMode: models.VolumeModeOverlay, rootSize: 2048, valid: true},
		{name: "full root", rootMode: models.VolumeModeFull, valid: true},
		{name: "unset mode is full", rootMode: "", valid: true},
		{
			name:           "overlay root that is read-only",
			rootMode:       models.VolumeModeOverlay,
			rootIsReadOnly: true,
			valid:          false,
			expectedTag:    "noReadOnlyOverlay",
		},
		{
			name:           "full root that is read-only",
			rootMode:       models.VolumeModeFull,
			rootIsReadOnly: true,
			valid:          true,
		},
		{
			name:        "overlay root with a writable disk below the minimum",
			rootMode:    models.VolumeModeOverlay,
			rootSize:    63,
			valid:       false,
			expectedTag: "overlayMinSize",
		},
		{
			name:        "overlay root with a negative writable disk size",
			rootMode:    models.VolumeModeOverlay,
			rootSize:    -1,
			valid:       false,
			expectedTag: "overlayMinSize",
		},
		{name: "full root with a small size", rootMode: models.VolumeModeFull, rootSize: 10, valid: true},
		{
			name:           "overlay additional volume",
			additionalMode: models.VolumeModeOverlay,
			valid:          false,
			expectedTag:    "noOverlayVolumes",
		},
		{name: "full additional volume", additionalMode: models.VolumeModeFull, valid: true},
		{
			name:          "overlay root with rdinit in the kernel command line",
			rootMode:      models.VolumeModeOverlay,
			kernelCmdLine: map[string]string{"rdinit": "/bin/sh"},
			valid:         false,
			expectedTag:   "noRdinitInOverlay",
		},
		{
			name:          "overlay root with other kernel parameters",
			rootMode:      models.VolumeModeOverlay,
			kernelCmdLine: map[string]string{"init": "/sbin/init", "console": "ttyS0"},
			valid:         true,
		},
		{
			name:          "full root with rdinit in the kernel command line",
			rootMode:      models.VolumeModeFull,
			kernelCmdLine: map[string]string{"rdinit": "/bin/sh"},
			valid:         true,
		},
		{name: "unknown root mode", rootMode: "bogus", valid: false, expectedTag: "oneof"},
		{name: "unknown additional volume mode", additionalMode: "bogus", valid: false, expectedTag: "oneof"},
		{
			// The validator reports the first failing tag of a field, so the root volume
			// gives one error and the kernel command line gives the other.
			name:              "overlay root that is read-only with rdinit",
			rootMode:          models.VolumeModeOverlay,
			rootIsReadOnly:    true,
			kernelCmdLine:     map[string]string{"rdinit": "/bin/sh"},
			valid:             false,
			expectedNumErrors: 2,
		},
	}

	val := NewValidator()

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			vm := basicMicroVM
			vm.Spec.Kernel.CmdLine = tc.kernelCmdLine
			vm.Spec.RootVolume = models.Volume{
				ID:         "my_root",
				IsReadOnly: tc.rootIsReadOnly,
				Size:       tc.rootSize,
				Mode:       tc.rootMode,
				Source: models.VolumeSource{
					Container: &models.ContainerVolumeSource{Image: "docker.io/library/ubuntu:latest"},
				},
			}
			vm.Spec.AdditionalVolumes = models.Volumes{
				{
					ID:   "my-extra",
					Mode: tc.additionalMode,
					Source: models.VolumeSource{
						Container: &models.ContainerVolumeSource{Image: "docker.io/library/ubuntu:latest"},
					},
				},
			}

			err := val.ValidateStruct(vm)

			if tc.valid {
				Expect(err).NotTo(HaveOccurred())

				return
			}

			Expect(err).To(HaveOccurred())

			var valErrors validator.ValidationErrors

			Expect(errors.As(err, &valErrors)).To(BeTrue())

			if tc.expectedNumErrors > 0 {
				Expect(valErrors).To(HaveLen(tc.expectedNumErrors))

				return
			}

			Expect(valErrors).To(HaveLen(1))
			Expect(valErrors[0].Tag()).To(Equal(tc.expectedTag))
		})
	}
}
