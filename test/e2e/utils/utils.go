//go:build e2e
// +build e2e

package utils

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	g "github.com/onsi/gomega"
	"gopkg.in/yaml.v2"

	"github.com/liquidmetal-dev/flintlock/api/services/microvm/v1alpha1"
	"github.com/liquidmetal-dev/flintlock/api/types"
	"github.com/liquidmetal-dev/flintlock/client/cloudinit"
	"github.com/liquidmetal-dev/flintlock/client/cloudinit/instance"
	"github.com/liquidmetal-dev/flintlock/client/cloudinit/userdata"
)

const (
	// DefaultRootImage is the image which the test microvms use for their root volume.
	DefaultRootImage = "ghcr.io/liquidmetal-dev/capmvm-k8s-os:1.23.5"

	// GuestAgentRootImage is the root image of the test microvms with the
	// guest-agent. It runs the guest-agent as a systemd service.
	GuestAgentRootImage = "ghcr.io/liquidmetal-dev/ubuntu:24.04"

	// VirtioFSVolumeID is the id of the virtiofs volume of a test microvm.
	VirtioFSVolumeID = "share"

	// cloud-init only reads the user-data as a cloud-config if it starts with this line.
	cloudConfigHeader = "#cloud-config\n"
	metadataPlatform  = "liquid_metal"

	// flintlockd answers the requests of the tests at once, the work is done
	// when it reconciles the microvm.
	requestTimeout = 30 * time.Second
)

// requestContext returns the context for a request to flintlockd. Without a
// deadline, a request to a flintlockd which does not answer would wait until
// the timeout of the test run.
func requestContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), requestTimeout)
}

// CreateMVM creates a microvm with the provider.
func CreateMVM(
	client v1alpha1.MicroVMClient,
	provider Provider,
	name, ns string,
	runCommands ...string,
) *v1alpha1.CreateMicroVMResponse {
	createReq := v1alpha1.CreateMicroVMRequest{
		Microvm: newMicroVMSpec(provider, name, ns, runCommands...),
	}
	ctx, cancel := requestContext()
	defer cancel()

	created, err := client.CreateMicroVM(ctx, &createReq)
	g.Expect(err).NotTo(g.HaveOccurred())

	return created
}

// CreateGuestAgentMVM creates a microvm with the guest-agent vsock device attached.
func CreateGuestAgentMVM(
	client v1alpha1.MicroVMClient,
	provider Provider,
	name, ns string,
) *v1alpha1.CreateMicroVMResponse {
	spec, err := NewGuestAgentMicroVMSpec(provider, name, ns)
	g.Expect(err).NotTo(g.HaveOccurred())

	ctx, cancel := requestContext()
	defer cancel()

	created, err := client.CreateMicroVM(ctx, &v1alpha1.CreateMicroVMRequest{Microvm: spec})
	g.Expect(err).NotTo(g.HaveOccurred())

	return created
}

// CreateMVMWithSpec creates a microvm with the spec.
func CreateMVMWithSpec(client v1alpha1.MicroVMClient, spec *types.MicroVMSpec) *v1alpha1.CreateMicroVMResponse {
	ctx, cancel := requestContext()
	defer cancel()

	created, err := client.CreateMicroVM(ctx, &v1alpha1.CreateMicroVMRequest{Microvm: spec})
	g.Expect(err).NotTo(g.HaveOccurred())

	return created
}

// CreateMVMWithImages creates a microvm which uses the given images for its
// kernel and its root volume. The kernel image must have the kernel of the
// provider.
func CreateMVMWithImages(
	client v1alpha1.MicroVMClient,
	provider Provider,
	name, ns, kernelImage, rootImage string,
) *v1alpha1.CreateMicroVMResponse {
	spec := newMicroVMSpec(provider, name, ns)
	spec.Kernel.Image = kernelImage
	spec.RootVolume.Source.ContainerSource = pointyString(rootImage)

	ctx, cancel := requestContext()
	defer cancel()

	created, err := client.CreateMicroVM(ctx, &v1alpha1.CreateMicroVMRequest{Microvm: spec})
	g.Expect(err).NotTo(g.HaveOccurred())

	return created
}

func DeleteMVM(client v1alpha1.MicroVMClient, uid string) error {
	deleteReq := v1alpha1.DeleteMicroVMRequest{
		Uid: uid,
	}
	ctx, cancel := requestContext()
	defer cancel()

	_, err := client.DeleteMicroVM(ctx, &deleteReq)

	return err
}

func GetMVM(client v1alpha1.MicroVMClient, uid string) *v1alpha1.GetMicroVMResponse {
	getReq := v1alpha1.GetMicroVMRequest{
		Uid: uid,
	}
	ctx, cancel := requestContext()
	defer cancel()

	res, err := client.GetMicroVM(ctx, &getReq)
	g.Expect(err).NotTo(g.HaveOccurred())

	return res
}

func ListMVMs(client v1alpha1.MicroVMClient, ns string, name *string) *v1alpha1.ListMicroVMsResponse {
	listReq := v1alpha1.ListMicroVMsRequest{
		Namespace: ns,
		Name:      name,
	}
	ctx, cancel := requestContext()
	defer cancel()

	resp, err := client.ListMicroVMs(ctx, &listReq)
	g.Expect(err).NotTo(g.HaveOccurred())

	return resp
}

// ReadPID returns the pid of the VMM of the provider, from the pid file in the
// state directory of a microvm. It returns an error and does not fail the
// test, so that it can be used while the file is being written.
func ReadPID(stateDir string, provider Provider) (int, error) {
	return readPID(filepath.Join(stateDir, provider.PidFile))
}

func readPID(pidFile string) (int, error) {
	contents, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, fmt.Errorf("reading the pid file: %w", err)
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(contents)))
	if err != nil {
		return 0, fmt.Errorf("reading the pid from %s: %w", pidFile, err)
	}

	return pid, nil
}

// VMMPidFiles returns the pid files which are in the state directory of a
// microvm, of all of the providers which the tests know about. A pid file
// shows that a VMM was started.
func VMMPidFiles(stateDir string) []string {
	pidFiles := []string{}

	for _, provider := range KnownProviders() {
		pidFile := filepath.Join(stateDir, provider.PidFile)
		if _, err := os.Stat(pidFile); err == nil {
			pidFiles = append(pidFiles, pidFile)
		}
	}

	return pidFiles
}

func PidRunning(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}

	if err := p.Signal(syscall.SIGCONT); err != nil {
		return false
	}

	return true
}

// MicroVMMetadata returns the cloud-init data for a test microvm, in the
// encoding which the API expects. The run commands, if there are any, are
// run by cloud-init in its final stage, before it writes the boot marker.
func MicroVMMetadata(name, namespace string, runCommands ...string) (map[string]string, error) {
	instanceData, err := yaml.Marshal(instance.New(
		instance.WithLocalHostname(name),
		instance.WithPlatform(metadataPlatform),
	))
	if err != nil {
		return nil, fmt.Errorf("marshalling the instance data: %w", err)
	}

	// There are no commands which need the network, as there is no DHCP server
	// on the bridge of the tests.
	userData, err := yaml.Marshal(userdata.UserData{
		HostName:      name,
		PackageUpdate: pointyBool(false),
		FinalMessage:  fmt.Sprintf(bootMarkerFormat, namespace, name) + bootMarkerUptime,
		RunCommands:   runCommands,
	})
	if err != nil {
		return nil, fmt.Errorf("marshalling the user data: %w", err)
	}

	return map[string]string{
		cloudinit.InstanceDataKey: base64.StdEncoding.EncodeToString(instanceData),
		cloudinit.UserdataKey:     base64.StdEncoding.EncodeToString(append([]byte(cloudConfigHeader), userData...)),
	}, nil
}

// vendorDataTriesCommand returns a command which writes to the console how
// many times cloud-init tried to read the vendor-data of the metadata
// service, and how many of the tries succeeded. The counts come from the
// lines which readurl of cloudinit/url_helper.py logs at debug level:
// "[%s/%s] open '%s' with %s configuration" before each try, and
// "Read from %s (%s, %sb) after %s attempts" when a try succeeds.
func vendorDataTriesCommand() string {
	const (
		vendorDataURL = "http://169.254.169.254/latest/vendor-data"
		cloudInitLog  = "/var/log/cloud-init.log"
	)

	return fmt.Sprintf(`echo "%s tries=$(grep -cF "open '%s'" %s) ok=$(grep -cF "Read from %s (200" %s)" > /dev/console`,
		VendorDataTriesMarker, vendorDataURL, cloudInitLog, vendorDataURL, cloudInitLog)
}

// MetadataInterfaceStateCommand returns a command which writes to the console
// the systemd-networkd setup state and the IPv4 address of eth0, the metadata
// interface of a Firecracker guest.
func MetadataInterfaceStateCommand() string {
	return fmt.Sprintf(`echo "%s setup=$(networkctl list --no-legend --no-pager eth0 | awk '{print $5}')`+
		` address=$(ip -4 -o addr show dev eth0 | awk '{print $4}')" > /dev/console`, MetadataInterfaceMarker)
}

// BalloonStateCommand returns a command which writes to the console the
// virtio device that the balloon driver has bound, and bit 5 of its features,
// VIRTIO_BALLOON_F_REPORTING, which is 1 when free page reporting is on.
func BalloonStateCommand() string {
	return `d=$(ls /sys/bus/virtio/drivers/virtio_balloon 2>/dev/null | grep '^virtio' | head -n 1); r=0;` +
		` [ -n "$d" ] && r=$(cut -c6 /sys/bus/virtio/devices/$d/features);` +
		fmt.Sprintf(` echo "%s device=${d:-none} reporting=$r" > /dev/console`, BalloonMarker)
}

// BalloonFillCommand returns a command which writes sizeMiB of zeros to a
// tmpfs, writes "filled" to the console, waits for waitSeconds, then frees the
// memory and writes "freed". The guest touches the memory, so the VMM's
// resident set grows, and then frees it for free page reporting to return.
func BalloonFillCommand(sizeMiB, waitSeconds int) string {
	const (
		dir = "/mnt/flintlock-e2e-fill"
		// fillHeadroomMiB makes the tmpfs a little larger than the file.
		fillHeadroomMiB = 64
	)

	return fmt.Sprintf(`mkdir -p %[1]s && mount -t tmpfs -o size=%[2]dm tmpfs %[1]s`+
		` && dd if=/dev/zero of=%[1]s/fill bs=1M count=%[3]d 2>/dev/null`+
		` && echo "%[4]s filled" > /dev/console && sleep %[5]d`+
		` && rm %[1]s/fill && umount %[1]s && echo "%[4]s freed" > /dev/console`,
		dir, sizeMiB+fillHeadroomMiB, sizeMiB, BalloonMarker, waitSeconds)
}

// CreateBalloonMVM creates a microvm with a balloon with free page reporting.
// The guest runs the extra commands after its own checks.
func CreateBalloonMVM(
	client v1alpha1.MicroVMClient,
	provider Provider,
	name, ns string,
	runCommands ...string,
) *v1alpha1.CreateMicroVMResponse {
	spec := newMicroVMSpec(provider, name, ns, runCommands...)
	spec.Balloon = &types.Balloon{FreePageReporting: true}

	ctx, cancel := requestContext()
	defer cancel()

	created, err := client.CreateMicroVM(ctx, &v1alpha1.CreateMicroVMRequest{Microvm: spec})
	g.Expect(err).NotTo(g.HaveOccurred())

	return created
}

func newMicroVMSpec(provider Provider, name, namespace string, runCommands ...string) *types.MicroVMSpec {
	spec, err := NewMicroVMSpec(provider, name, namespace, runCommands...)
	g.Expect(err).NotTo(g.HaveOccurred())

	return spec
}

// NewMicroVMSpec returns the spec of a test microvm which is created with the
// provider. The guest runs the extra commands after its own checks.
func NewMicroVMSpec(provider Provider, name, namespace string, extraCommands ...string) (*types.MicroVMSpec, error) {
	var runCommands []string
	if provider.ReadsMetadataService {
		runCommands = append(runCommands, vendorDataTriesCommand())
	}

	runCommands = append(runCommands, extraCommands...)

	metadata, err := MicroVMMetadata(name, namespace, runCommands...)
	if err != nil {
		return nil, err
	}

	guestMAC, guestAddress := guestNetwork(name, namespace)

	return &types.MicroVMSpec{
		Id:         name,
		Namespace:  namespace,
		Provider:   pointyString(provider.Name),
		Vcpu:       2,    //nolint: gomnd
		MemoryInMb: 2048, //nolint: gomnd
		Kernel: &types.Kernel{
			Image:            provider.KernelImage,
			Filename:         pointyString(provider.KernelFilename),
			AddNetworkConfig: true,
		},
		RootVolume: &types.Volume{
			Id:         "root",
			IsReadOnly: false,
			Source: &types.VolumeSource{
				ContainerSource: pointyString(DefaultRootImage),
			},
		},
		Interfaces: []*types.NetworkInterface{
			{
				DeviceId: "eth1",
				Type:     types.NetworkInterface_TAP,
				GuestMac: pointyString(guestMAC),
				Address: &types.StaticAddress{
					Address: guestAddress,
				},
			},
		},
		Metadata: metadata,
	}, nil
}

// NewGuestAgentMicroVMSpec returns the spec of a test microvm with the
// guest-agent vsock device and a root image which runs the guest-agent.
func NewGuestAgentMicroVMSpec(provider Provider, name, namespace string) (*types.MicroVMSpec, error) {
	spec, err := NewMicroVMSpec(provider, name, namespace)
	if err != nil {
		return nil, err
	}

	spec.AllowGuestAgent = true
	spec.RootVolume.Source.ContainerSource = pointyString(GuestAgentRootImage)

	return spec, nil
}

// Condition returns the condition of the type conditionType, or nil.
func Condition(status *types.MicroVMStatus, conditionType string) *types.MicroVMCondition {
	for _, cond := range status.GetConditions() {
		if cond.GetType() == conditionType {
			return cond
		}
	}

	return nil
}

// NewVirtioFSMicroVMSpec returns the spec of a test microvm with a virtiofs
// volume: the guest has the directory sharePath of the host mounted at
// mountPoint, and writes the share marker into it when it boots.
func NewVirtioFSMicroVMSpec(
	provider Provider,
	name, namespace, sharePath, mountPoint string,
) (*types.MicroVMSpec, error) {
	spec, err := NewMicroVMSpec(provider, name, namespace)
	if err != nil {
		return nil, err
	}

	spec.AdditionalVolumes = []*types.Volume{{
		Id:         VirtioFSVolumeID,
		Source:     &types.VolumeSource{VirtiofsSource: pointyString(sharePath)},
		MountPoint: pointyString(mountPoint),
	}}

	// What is mounted goes to the console first, so that the console shows
	// why the marker is not in the share when it is not.
	spec.Metadata, err = MicroVMMetadata(name, namespace,
		mountStateCommand(mountPoint), shareMarkerCommand(mountPoint, namespace, name))
	if err != nil {
		return nil, err
	}

	return spec, nil
}

// CreateVirtioFSMVM creates a microvm with a virtiofs volume, see
// NewVirtioFSMicroVMSpec.
func CreateVirtioFSMVM(
	client v1alpha1.MicroVMClient,
	provider Provider,
	name, ns, sharePath, mountPoint string,
) *v1alpha1.CreateMicroVMResponse {
	spec, err := NewVirtioFSMicroVMSpec(provider, name, ns, sharePath, mountPoint)
	g.Expect(err).NotTo(g.HaveOccurred())

	ctx, cancel := requestContext()
	defer cancel()

	created, err := client.CreateMicroVM(ctx, &v1alpha1.CreateMicroVMRequest{Microvm: spec})
	g.Expect(err).NotTo(g.HaveOccurred())

	return created
}

// guestNetwork returns a MAC address and a static address for the interface
// of a test microvm, which are made from its name and namespace.
//
// The name of the interface in the guest is not the same with all of the
// providers, so the network config has to match it by the MAC address. The
// address is static because the bridge of the tests has no DHCP server, which
// the guest would wait for when it boots.
func guestNetwork(name, namespace string) (string, string) {
	sum := sha256.Sum256([]byte(namespace + "/" + name))

	// 02 is a unicast address which is locally administered.
	mac := net.HardwareAddr{0x02, sum[0], sum[1], sum[2], sum[3], sum[4]}

	// 198.18.0.0/15 is reserved for tests (RFC 2544). The last byte is not 0 or
	// 255, which are not the address of a host in every network.
	address := fmt.Sprintf("198.18.%d.%d/16", sum[5], 1+sum[6]%254)

	return mac.String(), address
}

func pointyString(v string) *string {
	return &v
}

func pointyBool(v bool) *bool {
	return &v
}
