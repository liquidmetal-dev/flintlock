package flags

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/liquidmetal-dev/flintlock/infrastructure/microvm/firecracker"
	"github.com/liquidmetal-dev/flintlock/internal/config"
	"github.com/liquidmetal-dev/flintlock/pkg/defaults"
)

const (
	grpcEndpointFlag          = "grpc-endpoint"
	httpEndpointFlag          = "http-endpoint"
	parentIfaceFlag           = "parent-iface"
	bridgeNameFlag            = "bridge-name"
	disableReconcileFlag      = "disable-reconcile"
	disableAPIFlag            = "disable-api"
	firecrackerBinFlag        = "firecracker-bin"
	firecrackerDetachFlag     = "firecracker-detach"
	containerdSocketFlag      = "containerd-socket"
	kernelSnapshotterFlag     = "containerd-kernel-ss"
	containerdNamespace       = "containerd-ns"
	containerdHostsDirFlag    = "containerd-hosts-dir"
	maximumRetryFlag          = "maximum-retry"
	basicAuthTokenFlag        = "basic-auth-token" //nolint: gosec // This is a flag name
	insecureFlag              = "insecure"
	tlsCertFlag               = "tls-cert"
	tlsKeyFlag                = "tls-key"
	tlsClientValidateFlag     = "tls-client-validate"
	tlsClientCAFlag           = "tls-client-ca"
	debugEndpointFlag         = "debug-endpoint"
	cloudHypervisorBinFlag    = "cloudhypervisor-bin"
	cloudHypervisorDetachFlag = "cloudhypervisor-detach"
	virtioFSBinFlag           = "virtiofs-bin"
	enableExecAPIFlag         = "enable-exec-api"
	enableSSHProxyAPIFlag     = "enable-ssh-proxy-api"
	socketDirFlag             = "socket-dir"
	EnableGRPCReflectionFlag  = "enable-grpc-reflection"
	mkfsErofsPathFlag         = "mkfs-erofs-path"
	overlayRWSizeMBFlag       = "overlay-rw-size-mb"
	overlayBaseRetentionFlag  = "overlay-base-retention"
	overlayInitrdImageFlag    = "overlay-initrd-image"
	snapshotMaxPauseFlag      = "snapshot-max-pause"
	snapshotMaxConcurrentFlag = "snapshot-max-concurrent"

	firecrackerMetadataKernelIPFlag = "firecracker-metadata-kernel-ip"
)

// ReflectionDefaultChangeNotice tells operators about the planned change of the reflection default.
const ReflectionDefaultChangeNotice = "The default will change to false in a future release (see #1483)."

// AddGRPCServerFlagsToCommand will add gRPC server flags to the supplied command.
func AddGRPCServerFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().StringVar(&cfg.GRPCAPIEndpoint,
		grpcEndpointFlag,
		defaults.GRPCAPIEndpoint,
		"The endpoint for the gRPC server to listen on.")

	cmd.Flags().StringVar(&cfg.StateRootDir,
		"state-dir",
		defaults.StateRootDir,
		"The directory to use for the as the root for runtime state.")

	cmd.Flags().StringVar(&cfg.SocketDir,
		socketDirFlag,
		defaults.SocketRootDir,
		"The directory to use as the root for per-microvm unix sockets.")

	cmd.Flags().BoolVar(&cfg.EnableGRPCReflection,
		EnableGRPCReflectionFlag,
		true,
		"Should the gRPC server reflection service be exposed. "+ReflectionDefaultChangeNotice)

	cmd.Flags().DurationVar(&cfg.ResyncPeriod,
		"resync-period",
		defaults.ResyncPeriod,
		"Reconcile the specs to resynchronise them based on this period.")

	cmd.Flags().DurationVar(&cfg.VMMStartTimeout,
		"vmm-start-timeout",
		defaults.VMMStartTimeout,
		"How long to wait for the VMM of a microvm to run.")

	cmd.Flags().DurationVar(&cfg.GuestAgentReadyTimeout,
		"guest-agent-ready-timeout",
		defaults.GuestAgentReadyTimeout,
		"How long to wait for the guest-agent of a microvm to answer a ping.")

	cmd.Flags().DurationVar(&cfg.DeleteVMTimeout,
		"deleteMicroVM-timeout",
		defaults.DeleteVMTimeout,
		"The timeout for deleting a microvm.")
}

// AddGWServerFlagsToCommand will add gRPC HTTP gateway flags to the supplied command.
func AddGWServerFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().BoolVar(&cfg.EnableHTTPGateway,
		"enable-http",
		false,
		"Should the API be exposed via HTTP.")

	cmd.Flags().StringVar(&cfg.HTTPAPIEndpoint,
		httpEndpointFlag,
		defaults.HTTPAPIEndpoint,
		"The endpoint for the HTTP proxy to the gRPC service to listen on.")
}

// AddAuthFlagsToCommand will add various auth method flags to the command.
func AddAuthFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().StringVar(&cfg.BasicAuthToken,
		basicAuthTokenFlag,
		"",
		"The token to use for very basic token based authentication.")
}

// AddTLSFlagsToCommand will add TLS-related flags to the given command.
func AddTLSFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().BoolVar(&cfg.TLS.Insecure,
		insecureFlag,
		false,
		"Run the gRPC server insecurely (i.e. without TLS). Not recommended.")

	cmd.Flags().StringVar(&cfg.TLS.CertFile,
		tlsCertFlag,
		"",
		"Path to the certificate to use for TLS.")

	cmd.Flags().StringVar(&cfg.TLS.KeyFile,
		tlsKeyFlag,
		"",
		"Path to the key to use for TLS.")

	cmd.Flags().BoolVar(&cfg.TLS.ValidateClient,
		tlsClientValidateFlag,
		false,
		"Validate the certificates of clients calling the gRPC server.")

	cmd.Flags().StringVar(&cfg.TLS.ClientCAFile,
		tlsClientCAFlag,
		"",
		"Path to the certificate to use when validating client certificates.")
}

// AddNetworkFlagsToCommand will add various network flags to the command.
func AddNetworkFlagsToCommand(cmd *cobra.Command, cfg *config.Config) error {
	cmd.Flags().StringVar(&cfg.ParentIface,
		parentIfaceFlag,
		"",
		"The parent iface for the network interfaces. Note it could also be a bond")

	cmd.Flags().StringVar(
		&cfg.BridgeName,
		bridgeNameFlag,
		"",
		"The name of the Linux bridge to attach tap devices to by default")

	return nil
}

// AddHiddenFlagsToCommand will add hidden flags to the supplied command.
func AddHiddenFlagsToCommand(cmd *cobra.Command, cfg *config.Config) error {
	cmd.Flags().BoolVar(&cfg.DisableReconcile,
		disableReconcileFlag,
		false,
		"Set to true to stop the reconciler running")

	cmd.Flags().IntVar(&cfg.MaximumRetry,
		maximumRetryFlag,
		defaults.MaximumRetry,
		"Number of times to retry failed reconciliation")

	cmd.Flags().BoolVar(&cfg.DisableAPI,
		disableAPIFlag,
		false,
		"Set to true to stop the api server running")

	if err := cmd.Flags().MarkHidden(disableReconcileFlag); err != nil {
		return fmt.Errorf("setting %s as hidden: %w", disableReconcileFlag, err)
	}

	if err := cmd.Flags().MarkHidden(maximumRetryFlag); err != nil {
		return fmt.Errorf("setting %s as hidden: %w", maximumRetryFlag, err)
	}

	if err := cmd.Flags().MarkHidden(disableAPIFlag); err != nil {
		return fmt.Errorf("setting %s as hidden: %w", disableAPIFlag, err)
	}

	return nil
}

// AddGuestAgentAPIFlagsToCommand will add the flags gating the guest-agent-backed
// gRPC services (exec, ssh proxy) to the supplied command. Both are off by
// default: exec runs arbitrary commands inside a guest, and ssh proxying tunnels
// a client to the guest's sshd, so operators must opt in explicitly on top of a
// microvm's own AllowGuestAgent spec flag.
func AddGuestAgentAPIFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().BoolVar(&cfg.EnableExecAPI,
		enableExecAPIFlag,
		false,
		"Should the MicroVMExec gRPC API (run commands in a guest via the guest-agent) be exposed.")

	cmd.Flags().BoolVar(&cfg.EnableSSHProxyAPI,
		enableSSHProxyAPIFlag,
		false,
		"Should the MicroVMSSHProxy gRPC API (tunnel ssh to a guest via the guest-agent) be exposed.")
}

// AddMicrovmProviderFlagsToCommand will add the microvm provider flags to the supplied command.
func AddMicrovmProviderFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	addFirecrackerFlagsToCommand(cmd, cfg)
	addCloudHypervisorFlagsToCommand(cmd, cfg)

	cmd.Flags().StringVar(&cfg.DefaultVMProvider, "default-provider", firecracker.ProviderName, "The name of the microvm provider to use by default if not supplied in the create request.")
}

// AddContainerDFlagsToCommand will add the containerd specific flags to the supplied cobra command.
func AddContainerDFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().StringVar(&cfg.CtrSocketPath,
		containerdSocketFlag,
		defaults.ContainerdSocket,
		"The path to the containerd socket.")

	cmd.Flags().StringVar(&cfg.CtrSnapshotterKernel,
		kernelSnapshotterFlag,
		defaults.ContainerdKernelSnapshotter,
		"The name of the snapshotter to use with containerd for kernel/initrd images.")

	cmd.Flags().StringVar(&cfg.CtrNamespace,
		containerdNamespace,
		defaults.ContainerdNamespace,
		"The name of the containerd namespace to use.")

	cmd.Flags().StringVar(&cfg.CtrHostsDir,
		containerdHostsDirFlag,
		defaults.ContainerdHostsDir,
		"Directory of per-registry hosts.toml files (containerd certs.d layout) used for "+
			"image pull auth/mirrors. Set to an empty string to disable.")
}

func AddDebugFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().StringVar(&cfg.DebugEndpoint,
		debugEndpointFlag,
		"",
		"The endpoint for the debug web server to listen on. It must include a port (e.g. localhost:10500).  An empty string means disable the debug endpoint.")
}

func AddVirtioFSFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().StringVar(&cfg.VirtioFSBin,
		virtioFSBinFlag,
		defaults.VirtioFSBin,
		"The path to the virtiofs binary to use.")
}

func addFirecrackerFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().StringVar(&cfg.FirecrackerBin,
		firecrackerBinFlag,
		defaults.FirecrackerBin,
		"The path to the firecracker binary to use.")
	cmd.Flags().BoolVar(&cfg.FirecrackerDetatch,
		firecrackerDetachFlag,
		defaults.FirecrackerDetach,
		"If true the child firecracker processes will be detached from the parent flintlock process.")
	cmd.Flags().BoolVar(&cfg.FirecrackerMetadataKernelIP,
		firecrackerMetadataKernelIPFlag,
		defaults.FirecrackerMetadataKernelIP,
		"If true the guest kernel configures the metadata interface with the ip= parameter, which needs CONFIG_IP_PNP in the guest kernel. This removes the guest wait for IPv4 address conflict detection (about 6s, twice per boot). If false the metadata interface is in the network-config. The default will change to true in a future release.")
}

func addCloudHypervisorFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().StringVar(&cfg.CloudHypervisorBin,
		cloudHypervisorBinFlag,
		defaults.CloudHypervisorBin,
		"The path to the cloud hypervisor binary to use.")
	cmd.Flags().BoolVar(&cfg.CloudHypervisorDetatch,
		cloudHypervisorDetachFlag,
		defaults.CloudHypervisorDetach,
		"If true the child cloud hypervisor processes will be detached from the parent flintlock process.")
}

// AddOverlayFlagsToCommand will add the overlay boot flags to the supplied command.
func AddOverlayFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().StringVar(&cfg.MkfsErofsPath,
		mkfsErofsPathFlag,
		defaults.MkfsErofsPath,
		"The path to the mkfs.erofs binary to use for overlay base images. "+
			"flintlock-provision erofs-utils installs the pinned version at the default path.")

	cmd.Flags().Int32Var(&cfg.OverlayRWSizeMB,
		overlayRWSizeMBFlag,
		defaults.OverlayRWSizeMB,
		"The size in MB of the writable disk of an overlay volume when the spec gives none.")

	cmd.Flags().DurationVar(&cfg.OverlayBaseRetention,
		overlayBaseRetentionFlag,
		defaults.OverlayBaseRetention,
		"How long an overlay base that no microvm uses is kept after its last use.")

	cmd.Flags().StringVar(&cfg.OverlayInitrdImage,
		overlayInitrdImageFlag,
		"",
		"The OCI image of the initrd that boots an overlay root. "+
			"When empty, a release build uses the initrd published for its own version.")
}

// AddSnapshotFlagsToCommand will add the snapshot flags to the supplied command.
func AddSnapshotFlagsToCommand(cmd *cobra.Command, cfg *config.Config) {
	cmd.Flags().DurationVar(&cfg.SnapshotMaxPause,
		snapshotMaxPauseFlag,
		defaults.SnapshotMaxPause,
		"The longest time a snapshot capture keeps the source microvm paused. "+
			"A capture that would take longer is aborted and the source microvm resumed.")

	cmd.Flags().IntVar(&cfg.SnapshotMaxConcurrent,
		snapshotMaxConcurrentFlag,
		defaults.SnapshotMaxConcurrent,
		"The largest number of snapshot captures that run at a time.")
}
