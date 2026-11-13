package firecracker

import (
	"fmt"
	"net"
	"runtime"

	"github.com/liquidmetal-dev/flintlock/core/errors"
	"github.com/liquidmetal-dev/flintlock/core/models"
	"github.com/liquidmetal-dev/flintlock/infrastructure/microvm/shared"
	"github.com/liquidmetal-dev/flintlock/internal/config"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
)

const (
	cloudInitNetVersion = 2 //nolint: unused // TODO: Remove it looks like is not used
)

type ConfigOption func(cfg *VmmConfig) error

func CreateConfig(opts ...ConfigOption) (*VmmConfig, error) {
	cfg := &VmmConfig{}

	for _, opt := range opts {
		if err := opt(cfg); err != nil {
			return nil, fmt.Errorf("creating firecracker configuration: %w", err)
		}
	}

	return cfg, nil
}

type microVMOptions struct {
	metadataKernelIP bool
}

// MicroVMOption changes how WithMicroVM builds the configuration.
type MicroVMOption func(opts *microVMOptions)

// WithMetadataKernelIP makes the guest kernel configure the metadata interface
// with the ip= parameter, and leaves the interface out of the network-config.
func WithMetadataKernelIP() MicroVMOption {
	return func(opts *microVMOptions) {
		opts.metadataKernelIP = true
	}
}

func WithMicroVM(vm *models.MicroVM, opts ...MicroVMOption) ConfigOption {
	options := microVMOptions{}
	for _, opt := range opts {
		opt(&options)
	}

	return func(cfg *VmmConfig) error {
		if vm == nil {
			return errors.ErrSpecRequired
		}

		cfg.MachineConfig = MachineConfig{
			MemSizeMib: vm.Spec.MemoryInMb,
			VcpuCount:  vm.Spec.VCPU,
			SMT:        runtime.GOARCH == "amd64",
		}

		cfg.CPUConfig = buildCPUConfig(vm.Spec.CPUConfig)
		cfg.Balloon = buildBalloon(vm.Spec.Balloon)

		mmdsNetDevices := []string{}
		cfg.NetDevices = []NetworkInterfaceConfig{}

		for i := range vm.Spec.NetworkInterfaces {
			iface := vm.Spec.NetworkInterfaces[i]

			status, ok := vm.Status.NetworkInterfaces[iface.GuestDeviceName]
			if !ok {
				return errors.NewNetworkInterfaceStatusMissing(iface.GuestDeviceName)
			}

			fcInt := createNetworkIface(&iface, status)
			cfg.NetDevices = append(cfg.NetDevices, *fcInt)
			if iface.AllowMetadataRequests {
				mmdsNetDevices = append(mmdsNetDevices, fcInt.IfaceID)
			}
		}

		cfg.Mmds = &MMDSConfig{
			Version: MMDSVersion1,
		}
		if len(mmdsNetDevices) > 0 {
			cfg.Mmds.NetworkInterfaces = mmdsNetDevices
		}

		drives, err := shared.BuildDrives(vm, shared.DriveOptions{})
		if err != nil {
			return fmt.Errorf("building drives: %w", err)
		}

		blockDevices, err := buildBlockDevices(vm, drives)
		if err != nil {
			return err
		}

		cfg.BlockDevices = blockDevices

		kernelCmdLine := DefaultKernelCmdLine()

		for key, value := range vm.Spec.Kernel.CmdLine {
			kernelCmdLine.Set(key, value)
		}

		// After the spec, so that the init sees the devices this config emits.
		shared.SetOverlayKernelParams(kernelCmdLine, drives)

		if vm.Spec.Kernel.AddNetworkConfig {
			if err := setNetworkConfig(vm, kernelCmdLine, options); err != nil {
				return err
			}
		}

		bootSource, err := buildBootSource(vm, kernelCmdLine.String())
		if err != nil {
			return err
		}

		cfg.BootSource = *bootSource

		return nil
	}
}

// buildBlockDevices returns one block device per drive, in the order the
// guest sees the drives.
//
// The drives of an overlay root get paths relative to the state directory of
// the microvm, which Create makes the working directory of the process.
// Firecracker stores the path string in a snapshot, so a relative path lets
// a restored process resolve it to its own disk. Full mode keeps absolute
// paths.
func buildBlockDevices(vm *models.MicroVM, drives models.Drives) ([]BlockDeviceConfig, error) {
	blockDevices := []BlockDeviceConfig{}

	for _, drive := range drives {
		if !shared.IsDriveMounted(vm, drive) {
			return nil, errors.NewVolumeNotMounted(drive.VolumeID)
		}

		blockDevices = append(blockDevices, BlockDeviceConfig{
			ID:           drive.ID,
			IsReadOnly:   drive.ReadOnly,
			IsRootDevice: drive.Role == models.DriveRoleRoot,
			PathOnHost:   pathOnHost(drive),
			CacheType:    CacheTypeUnsafe,
		})
	}

	return blockDevices, nil
}

func pathOnHost(drive models.Drive) string {
	switch drive.Role {
	case models.DriveRoleRootBase:
		return shared.OverlayBasePath
	case models.DriveRoleRootRW:
		return shared.OverlayRWPath
	case models.DriveRoleRoot, models.DriveRoleCloudInit, models.DriveRoleVolume:
		return drive.Path
	}

	return drive.Path
}

// buildBootSource resolves the kernel (and optional initrd) paths within their image
// mounts, so a spec can't point the VMM at files outside the images.
func buildBootSource(vm *models.MicroVM, kernelArgs string) (*BootSourceConfig, error) {
	if vm.Status.KernelMount == nil {
		return nil, fmt.Errorf("resolving kernel path: %w", errors.ErrNoMount)
	}

	kernelPath, err := shared.ResolveImageFile(vm.Status.KernelMount.Source, vm.Spec.Kernel.Filename)
	if err != nil {
		return nil, fmt.Errorf("resolving kernel path: %w", err)
	}

	bootSource := &BootSourceConfig{
		KernelImagePage: kernelPath,
		BootArgs:        &kernelArgs,
	}

	if vm.Spec.Initrd != nil {
		if vm.Status.InitrdMount == nil {
			return nil, fmt.Errorf("resolving initrd path: %w", errors.ErrNoMount)
		}

		initrdPath, err := shared.ResolveImageFile(vm.Status.InitrdMount.Source, vm.Spec.Initrd.Filename)
		if err != nil {
			return nil, fmt.Errorf("resolving initrd path: %w", err)
		}

		bootSource.InitrdPath = &initrdPath
	}

	return bootSource, nil
}

// buildCPUConfig merges the enable/disable lists from the microvm spec into a single
// Firecracker kvm_capabilities list, prefixing disabled capabilities with "!". Returns nil
// when there's nothing to configure.
func buildCPUConfig(modelCPUConfig *models.CPUConfig) *CPUConfig {
	if modelCPUConfig == nil {
		return nil
	}

	kvmCapabilities := make(
		[]string,
		0,
		len(modelCPUConfig.FeaturesToEnable)+len(modelCPUConfig.KVMCapabilitiesToDisable),
	)
	kvmCapabilities = append(kvmCapabilities, modelCPUConfig.FeaturesToEnable...)

	for _, capability := range modelCPUConfig.KVMCapabilitiesToDisable {
		kvmCapabilities = append(kvmCapabilities, "!"+capability)
	}

	if len(kvmCapabilities) == 0 {
		return nil
	}

	return &CPUConfig{KvmCapabilities: kvmCapabilities}
}

// buildBalloon returns an empty balloon that deflates when the guest runs out of
// memory, or nil if the spec asks for no balloon.
func buildBalloon(modelBalloon *models.Balloon) *BalloonDeviceConfig {
	if modelBalloon == nil {
		return nil
	}

	return &BalloonDeviceConfig{
		AmountMib:         0,
		DeflateOnOOM:      true,
		FreePageReporting: modelBalloon.FreePageReporting,
	}
}

// DefaultKernelCmdLine is the default recommended kernel parameter list.
//
// console=ttyS0   [KLN] Output console device and options
// reboot=k        [KNL] reboot_type=kbd
// panic=1         [KNL] Kernel behaviour on panic: delay <timeout>
//
//	timeout > 0: seconds before rebooting
//	timeout = 0: wait forever
//	timeout < 0: reboot immediately
//
// pci=off         [X86] don't probe for the PCI bus
// i8042.noaux     [HW]  Don't check for auxiliary (== mouse) port
// i8042.nomux     [HW]  Don't check presence of an active multiplexing
//
//	controller
//
// i8042.nopnp     [HW]  Don't use ACPIPnP / PnPBIOS to discover KBD/AUX
//
//	controllers
//
// i8042.dumbkbd   [HW]  Pretend that controller can only read data from
//
//	keyboard and cannot control its state
//	(Don't attempt to blink the leds)
//
// Read more:
// https://www.kernel.org/doc/html/v5.15/admin-guide/kernel-parameters.html
func DefaultKernelCmdLine() config.KernelCmdLine {
	return config.KernelCmdLine{
		"console":       "ttyS0",
		"reboot":        "k",
		"panic":         "1",
		"pci":           "off",
		"i8042.noaux":   "",
		"i8042.nomux":   "",
		"i8042.nopnp":   "",
		"i8042.dumbkbd": "",
		"ds":            "nocloud-net;s=http://169.254.169.254/latest/",
	}
}

func setNetworkConfig(vm *models.MicroVM, kernelCmdLine config.KernelCmdLine, options microVMOptions) error {
	exclude := []string{}

	if _, specIP := vm.Spec.Kernel.CmdLine["ip"]; options.metadataKernelIP && !specIP {
		if device, param, ok := metadataKernelIP(vm); ok {
			kernelCmdLine.Set("ip", param)
			exclude = append(exclude, device)
		}
	}

	networkConfig, err := shared.GenerateNetworkConfig(vm, exclude...)
	if err != nil {
		return fmt.Errorf("generating kernel network-config: %w", err)
	}

	kernelCmdLine.Set("network-config", networkConfig)

	return nil
}

func metadataKernelIP(vm *models.MicroVM) (device string, param string, ok bool) {
	for i := range vm.Spec.NetworkInterfaces {
		iface := vm.Spec.NetworkInterfaces[i]
		if !iface.AllowMetadataRequests || iface.StaticAddress == nil {
			continue
		}

		ip, ipNet, err := net.ParseCIDR(string(iface.StaticAddress.Address))
		if err != nil || ip.To4() == nil {
			continue
		}

		// With an empty hostname field the kernel names the host after the
		// address, and cloud-init keeps that name if the meta-data has none.
		param = fmt.Sprintf("%s:::%s:localhost:%s:off", ip, net.IP(ipNet.Mask), iface.GuestDeviceName)

		return iface.GuestDeviceName, param, true
	}

	return "", "", false
}

// WithVsock adds a vsock device to the config when the microvm has the guest-agent enabled.
func WithVsock(vm *models.MicroVM, vmState State) ConfigOption {
	return func(cfg *VmmConfig) error {
		if vm == nil {
			return errors.ErrSpecRequired
		}

		if vm.Spec.AllowGuestAgent {
			cfg.VsockDevice = &VsockDeviceConfig{
				ID:       "guest-agent",
				GuestCID: defaults.GuestAgentVsockCID,
				UDSPath:  vmState.RelativeVSockPath(),
			}
		}

		return nil
	}
}

func WithState(vmState State) ConfigOption {
	return func(cfg *VmmConfig) error {
		cfg.Logger = loggerConfig(vmState)
		cfg.Metrics = metricsConfig(vmState)

		return nil
	}
}

// loggerConfig returns the logger configuration of a microvm. A restored
// microvm has no config file and gets the same settings on its command line.
func loggerConfig(vmState State) *LoggerConfig {
	return &LoggerConfig{
		LogPath:       vmState.LogPath(),
		Level:         LogLevelDebug,
		ShowLevel:     true,
		ShowLogOrigin: true,
	}
}

// metricsConfig returns the metrics configuration of a microvm.
func metricsConfig(vmState State) *MetricsConfig {
	return &MetricsConfig{
		Path: vmState.MetricsPath(),
	}
}

func createNetworkIface(iface *models.NetworkInterface, status *models.NetworkInterfaceStatus) *NetworkInterfaceConfig {
	macAddr := iface.GuestMAC
	hostDevName := status.HostDeviceName

	if iface.Type == models.IfaceTypeMacvtap {
		hostDevName = fmt.Sprintf("/dev/tap%d", status.Index)

		if macAddr == "" {
			macAddr = status.MACAddress
		}
	}

	netInt := &NetworkInterfaceConfig{
		IfaceID:     iface.GuestDeviceName,
		HostDevName: hostDevName,
		GuestMAC:    macAddr,
	}

	return netInt
}
